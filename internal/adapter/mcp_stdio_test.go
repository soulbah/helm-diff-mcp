package adapter

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpStdioHelperEnv = "HELM_DIFF_MCP_STDIO_HELPER"

type keepOpenReadCloser struct {
	io.ReadCloser
}

func (keepOpenReadCloser) Close() error { return nil }

func TestMCPStdioSubprocess(t *testing.T) {
	processCtx, stopProcess := context.WithCancel(context.Background())
	defer stopProcess()

	cmd := exec.CommandContext(processCtx, os.Args[0], "-test.run=^TestMCPStdioProcessHelper$")
	home := t.TempDir()
	cmd.Env = append([]string{mcpStdioHelperEnv + "=1"}, processEnvironment(home, filepath.Dir(os.Args[0]))...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("cannot create subprocess input")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("cannot create subprocess output")
	}
	if err := cmd.Start(); err != nil {
		t.Fatal("cannot start MCP stdio subprocess")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "stdio-contract-test"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{
		Reader: keepOpenReadCloser{ReadCloser: stdout},
		Writer: stdin,
	}, nil)
	if err != nil {
		t.Fatal("MCP initialization over stdio failed")
	}
	capabilities := session.InitializeResult().Capabilities
	if capabilities == nil || capabilities.Tools == nil || capabilities.Tools.ListChanged {
		t.Fatalf("expected static tools capability, got %+v", capabilities)
	}
	if capabilities.Logging == nil {
		t.Fatal("expected the existing logging capability")
	}

	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "helm_diff" {
		t.Fatalf("unexpected tool discovery: %v", err)
	}
	resolveSchema := func(value any) *jsonschema.Resolved {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var schema jsonschema.Schema
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		return resolved
	}
	inputSchema := resolveSchema(tools.Tools[0].InputSchema)
	if err := inputSchema.Validate(map[string]any{"target": "demo"}); err != nil {
		t.Fatalf("valid input rejected by advertised schema: %v", err)
	}
	for _, input := range []any{
		map[string]any{},
		map[string]any{"target": "demo", "extra": true},
		map[string]any{"target": "../demo"},
	} {
		if err := inputSchema.Validate(input); err == nil {
			t.Fatalf("invalid input accepted by advertised schema: %v", input)
		}
	}
	response, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "helm_diff",
		Arguments: map[string]any{"target": "demo"},
	})
	if err != nil || response.IsError || response.StructuredContent == nil {
		t.Fatalf("MCP stdio call failed: %v", err)
	}
	if _, ok := response.StructuredContent.(map[string]any); !ok {
		t.Fatalf("structured output must be an object, got %T", response.StructuredContent)
	}
	if len(response.Content) != 1 {
		t.Fatalf("expected one text content item, got %d", len(response.Content))
	}
	text, ok := response.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected text content, got %T", response.Content[0])
	}
	if text.Text != "synthetic stdio diff\n" {
		t.Fatalf("unexpected MCP stdio text: %q", text.Text)
	}
	structured, err := json.Marshal(response.StructuredContent)
	if err != nil {
		t.Fatal("cannot encode structured response")
	}
	// Normalize json.Number values from the MCP client to the JSON types used by
	// the schema validator.
	var output any
	if err := json.Unmarshal(structured, &output); err != nil {
		t.Fatal(err)
	}
	if err := resolveSchema(tools.Tools[0].OutputSchema).Validate(output); err != nil {
		t.Fatalf("structured output does not match advertised schema: %v", err)
	}
	var metadata Summary
	if err := json.Unmarshal(structured, &metadata); err != nil ||
		!metadata.Changed || metadata.Added != 1 || metadata.DiffText != "" ||
		strings.Contains(string(structured), "synthetic stdio diff") {
		t.Fatalf("unexpected structured response: %s", structured)
	}

	if err := session.Close(); err != nil {
		t.Fatal("cannot close MCP stdio session")
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	select {
	case err := <-wait:
		if err != nil {
			t.Fatalf("MCP stdio subprocess exited with an error: %v", err)
		}
	case <-time.After(3 * time.Second):
		stopProcess()
		<-wait
		t.Fatal("MCP stdio subprocess did not stop after client disconnect")
	}
}

func TestMCPStdioProcessHelper(t *testing.T) {
	if os.Getenv(mcpStdioHelperEnv) != "1" {
		return
	}

	a, _, _ := fixture(t)
	a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
		return []byte(`{"changed":true,"added":1,"modified":0,"removed":0,"resources":[{"index":1,"kind":"ConfigMap","action":"add","fields":[],"fields_omitted":true}],"diff":"synthetic stdio diff\n"}`), nil
	}
	if err := Server(a).Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		t.Fatal("MCP stdio server failed")
	}
}
