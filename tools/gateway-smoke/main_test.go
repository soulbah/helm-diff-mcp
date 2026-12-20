package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestGatewayContract(t *testing.T) {
	const validSchema = `{"type":"object","properties":{"changed":{"type":"boolean"},"modified":{"type":"integer"}},"required":["changed","modified"],"additionalProperties":false}`
	const remoteSchema = `{"$ref":"https://example.invalid/schema"}`
	for _, tc := range []struct {
		name      string
		schema    string
		content   []mcp.Content
		output    any
		isError   bool
		wantError bool
	}{
		{name: "valid", schema: validSchema, content: textItems(1), output: map[string]any{"changed": true, "modified": 1}},
		{name: "multiple text items", schema: validSchema, content: textItems(2), output: map[string]any{"changed": true, "modified": 1}, wantError: true},
		{name: "no text items", schema: validSchema, output: map[string]any{"changed": true, "modified": 1}, wantError: true},
		{name: "invalid schema output", schema: validSchema, content: textItems(1), output: map[string]any{"changed": true, "modified": "one"}, wantError: true},
		{name: "missing schema", content: textItems(1), output: map[string]any{"changed": true, "modified": 1}, wantError: true},
		{name: "remote schema", schema: remoteSchema, content: textItems(1), output: map[string]any{"changed": true, "modified": 1}, wantError: true},
		{name: "tool error", schema: validSchema, content: textItems(1), output: map[string]any{"changed": true, "modified": 1}, isError: true, wantError: true},
		{name: "unchanged", schema: validSchema, content: textItems(1), output: map[string]any{"changed": false, "modified": 1}, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := mcp.NewServer(&mcp.Implementation{Name: "synthetic-gateway", Version: "1"}, &mcp.ServerOptions{PageSize: 1})
			handler := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: tc.content, StructuredContent: tc.output, IsError: tc.isError}, nil
			}
			server.AddTool(&mcp.Tool{Name: "aaa", InputSchema: json.RawMessage(`{"type":"object"}`)}, handler)
			tool := &mcp.Tool{Name: "helm_diff", InputSchema: json.RawMessage(`{"type":"object"}`)}
			if tc.schema != "" {
				tool.OutputSchema = json.RawMessage(tc.schema)
			}
			server.AddTool(tool, handler)
			httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
			defer httpServer.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := check(ctx, httpServer.URL)
			if (err != nil) != tc.wantError {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
}

func TestGatewayLegacyInitialization(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "synthetic-gateway", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "helm_diff", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object","required":["changed"]}`)},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: textItems(1), StructuredContent: map[string]any{"changed": true}}, nil
		})
	upstream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err != nil {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			var request struct {
				Method string `json:"method"`
				Params struct {
					ProtocolVersion string         `json:"protocolVersion"`
					Capabilities    map[string]any `json:"capabilities"`
				} `json:"params"`
			}
			if json.Unmarshal(body, &request) != nil || request.Method == "server/discover" ||
				(request.Method == "initialize" && (request.Params.ProtocolVersion != "2025-06-18" || len(request.Params.Capabilities) != 0)) {
				http.Error(w, "unsupported request", http.StatusBadRequest)
				return
			}
		}
		upstream.ServeHTTP(w, r)
	}))
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := check(ctx, gateway.URL); err != nil {
		t.Fatalf("legacy gateway exchange failed: %v", err)
	}
}

func TestGatewayProxyAndLoopback(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "synthetic-gateway", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "helm_diff", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object","required":["changed"]}`)},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: textItems(1), StructuredContent: map[string]any{"changed": true}}, nil
		})
	upstream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	direct := httptest.NewServer(upstream)
	defer direct.Close()
	var proxyCalls atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalls.Add(1)
		r.Host = "127.0.0.1"
		upstream.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	for _, tc := range []struct {
		name      string
		endpoint  string
		wantProxy bool
	}{
		{"gateway uses proxy", "http://mcp-gateway.docker.internal/mcp", true},
		{"loopback bypasses proxy", direct.URL, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := proxyCalls.Load()
			cmd := exec.Command(os.Args[0], "-test.run=^TestGatewayProxyHelper$")
			for _, entry := range os.Environ() {
				key, _, _ := strings.Cut(entry, "=")
				switch strings.ToLower(key) {
				case "http_proxy", "https_proxy", "no_proxy", "request_method", "gateway_proxy_test", "gateway_proxy_endpoint":
					continue
				}
				cmd.Env = append(cmd.Env, entry)
			}
			cmd.Env = append(cmd.Env, "HTTP_PROXY="+proxy.URL, "NO_PROXY=", "GATEWAY_PROXY_TEST=1", "GATEWAY_PROXY_ENDPOINT="+tc.endpoint)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("gateway proxy helper failed: %v: %s", err, output)
			}
			if used := proxyCalls.Load() > before; used != tc.wantProxy {
				t.Fatalf("proxy use = %v, want %v", used, tc.wantProxy)
			}
		})
	}
}

func TestGatewayProxyHelper(t *testing.T) {
	if os.Getenv("GATEWAY_PROXY_TEST") != "1" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := check(ctx, os.Getenv("GATEWAY_PROXY_ENDPOINT")); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayProxyScope(t *testing.T) {
	for _, tc := range []struct {
		name      string
		endpoint  string
		noProxy   string
		wantProxy bool
	}{
		{"gateway uses configured proxy", "http://mcp-gateway.docker.internal/mcp", "", true},
		{"gateway respects no proxy", "http://mcp-gateway.docker.internal/mcp", "mcp-gateway.docker.internal", false},
		{"loopback bypasses proxy", "http://127.0.0.1/mcp", "", false},
		{"other host bypasses proxy", "http://example.invalid/mcp", "", false},
		{"other scheme bypasses proxy", "https://mcp-gateway.docker.internal/mcp", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestGatewayProxyScopeHelper$")
			for _, entry := range os.Environ() {
				key, _, _ := strings.Cut(entry, "=")
				switch strings.ToLower(key) {
				case "http_proxy", "https_proxy", "no_proxy", "request_method", "gateway_scope_test", "gateway_scope_endpoint", "gateway_scope_expected":
					continue
				}
				cmd.Env = append(cmd.Env, entry)
			}
			want := "0"
			if tc.wantProxy {
				want = "1"
			}
			cmd.Env = append(cmd.Env, "HTTP_PROXY=http://127.0.0.1:8080", "NO_PROXY="+tc.noProxy,
				"GATEWAY_SCOPE_TEST=1", "GATEWAY_SCOPE_ENDPOINT="+tc.endpoint, "GATEWAY_SCOPE_EXPECTED="+want)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("gateway proxy scope helper failed: %v: %s", err, output)
			}
		})
	}
}

func TestGatewayProxyScopeHelper(t *testing.T) {
	if os.Getenv("GATEWAY_SCOPE_TEST") != "1" {
		return
	}
	u, err := url.Parse(os.Getenv("GATEWAY_SCOPE_ENDPOINT"))
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := gatewayProxy(&http.Request{URL: u})
	if err != nil || (proxy != nil) != (os.Getenv("GATEWAY_SCOPE_EXPECTED") == "1") {
		t.Fatalf("unexpected proxy selection: %v", err)
	}
}

func TestInitializationErrorDoesNotExposeResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "synthetic-private-response", http.StatusBadRequest)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := check(ctx, server.URL)
	if err == nil || !strings.Contains(err.Error(), "HTTP 400") || strings.Contains(err.Error(), "synthetic-private-response") {
		t.Fatalf("initialization diagnostics did not safely classify the failure: %v", err)
	}
}

func textItems(count int) []mcp.Content {
	items := make([]mcp.Content, count)
	for i := range items {
		items[i] = &mcp.TextContent{Text: "-   value: baseline\n+   value: chart\n"}
	}
	return items
}
