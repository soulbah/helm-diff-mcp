// Command gateway-smoke checks a synthetic helm_diff target through an MCP gateway.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxResponse = 2 << 20

var removedBaseline = regexp.MustCompile(`(?m)^-\s*value:\s*baseline\s*$`)
var addedChart = regexp.MustCompile(`(?m)^\+\s*value:\s*chart\s*$`)

type boundedBody struct {
	io.ReadCloser
	remaining int64
}

func (b *boundedBody) Read(p []byte) (int, error) {
	if int64(len(p)) > b.remaining+1 {
		p = p[:b.remaining+1]
	}
	n, err := b.ReadCloser.Read(p)
	if int64(n) > b.remaining {
		return 0, errors.New("response too large")
	}
	b.remaining -= int64(n)
	return n, err
}

type transportDiagnostic struct {
	mu    sync.Mutex
	value string
}

func (d *transportDiagnostic) record(value string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.value == "" {
		d.value = value
	}
}

func (d *transportDiagnostic) message() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.value
}

type boundedTransport struct {
	base       http.RoundTripper
	diagnostic *transportDiagnostic
}

// gatewayProxy uses the sandbox proxy only for the allowed gateway hostname.
func gatewayProxy(req *http.Request) (*url.URL, error) {
	if req.URL == nil || req.URL.Scheme != "http" || req.URL.Hostname() != "mcp-gateway.docker.internal" {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

func (t boundedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(req)
	if err != nil {
		var dns *net.DNSError
		var network net.Error
		switch {
		case errors.As(err, &dns):
			t.diagnostic.record("DNS lookup failed")
		case errors.Is(err, syscall.ECONNREFUSED):
			t.diagnostic.record("connection refused")
		case errors.As(err, &network) && network.Timeout():
			t.diagnostic.record("connection timed out")
		default:
			t.diagnostic.record("network request failed")
		}
		return nil, err
	}
	t.diagnostic.record(fmt.Sprintf("HTTP %d", response.StatusCode))
	response.Body = &boundedBody{ReadCloser: response.Body, remaining: maxResponse}
	return response, nil
}

func check(ctx context.Context, endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Hostname() != "mcp-gateway.docker.internal" && u.Hostname() != "127.0.0.1") {
		return errors.New("endpoint must be a local HTTP gateway URL")
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "synthetic-gateway-smoke", Version: "1"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{},
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	diagnostic := &transportDiagnostic{}
	transport := &mcp.StreamableClientTransport{
		Endpoint: endpoint, DisableStandaloneSSE: true, MaxRetries: -1, MaxEventSize: maxResponse,
		HTTPClient: &http.Client{Transport: boundedTransport{base: &http.Transport{Proxy: gatewayProxy}, diagnostic: diagnostic}, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
	session, err := client.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("gateway initialization timed out or was cancelled")
		}
		if reason := diagnostic.message(); reason != "" {
			return fmt.Errorf("gateway initialization failed (%s)", reason)
		}
		return errors.New("gateway initialization failed")
	}
	defer session.Close()
	var tool *mcp.Tool
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 100; page++ {
		list, err := session.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil || list == nil {
			return errors.New("gateway tool discovery failed")
		}
		for _, candidate := range list.Tools {
			if candidate != nil && candidate.Name == "helm_diff" {
				if tool != nil {
					return errors.New("gateway returned duplicate helm_diff tools")
				}
				tool = candidate
			}
		}
		if list.NextCursor == "" {
			break
		}
		if seen[list.NextCursor] || page == 99 {
			return errors.New("invalid tool pagination")
		}
		seen[list.NextCursor] = true
		cursor = list.NextCursor
	}
	if tool == nil || tool.OutputSchema == nil {
		return errors.New("gateway did not advertise an output schema")
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "helm_diff", Arguments: map[string]any{"target": "synthetic"}})
	if err != nil || result == nil || result.IsError {
		return errors.New("synthetic comparison failed")
	}
	return validate(tool.OutputSchema, result)
}

func validate(rawSchema any, result *mcp.CallToolResult) error {
	if len(result.Content) != 1 {
		return errors.New("expected exactly one text content item")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !removedBaseline.MatchString(text.Text) || !addedChart.MatchString(text.Text) {
		return errors.New("synthetic diff text did not match")
	}
	output, ok := result.StructuredContent.(map[string]any)
	if !ok || output["changed"] != true {
		return errors.New("invalid structured output")
	}
	schemaJSON, err := json.Marshal(rawSchema)
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(schemaJSON)), "{") {
		return errors.New("invalid output schema")
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(schemaJSON, &schema); err != nil {
		return errors.New("invalid output schema")
	}
	resolved, err := schema.Resolve(nil) // No loader: external references are rejected.
	if err != nil {
		return errors.New("cannot resolve output schema")
	}
	outputJSON, err := json.Marshal(output)
	if err != nil {
		return errors.New("invalid structured output")
	}
	var normalized any
	if err := json.Unmarshal(outputJSON, &normalized); err != nil || resolved.Validate(normalized) != nil {
		return errors.New("structured output does not match output schema")
	}
	return nil
}

func main() {
	endpoint := flag.String("endpoint", "", "explicit synthetic MCP gateway URL")
	flag.Parse()
	if *endpoint == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "provide -endpoint for a synthetic MCP gateway")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	if err := check(ctx, *endpoint); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Synthetic gateway text and structured output checks passed")
}
