package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var serverVersion = "dev"

func Server(a *Adapter) *mcp.Server {
	// This server registers its complete tool catalog before accepting clients.
	// The SDK otherwise infers listChanged=true for every registered tool.
	s := mcp.NewServer(&mcp.Implementation{Name: "helm-diff-mcp", Version: serverVersion}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}, Logging: &mcp.LoggingCapabilities{}},
	})
	s.AddTool(&mcp.Tool{
		Name:         "helm_diff",
		Description:  "Compare host-configured charts or a deployed release, returning redacted resource actions.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{"target":{"type":"string","pattern":"^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$"},"source":{"type":"string","enum":["local","git"]},"commit":{"type":"string","pattern":"^([0-9a-f]{40}|[0-9a-f]{64})$"}},"required":["target"],"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","properties":{"changed":{"type":"boolean"},"added":{"type":"integer"},"modified":{"type":"integer"},"removed":{"type":"integer"},"release_revision":{"type":"integer"},"resources":{"type":"array","items":{"type":"object","properties":{"index":{"type":"integer"},"kind":{"type":"string"},"action":{"type":"string","enum":["add","modify","remove"]},"fields_omitted":{"type":"boolean"},"fields":{"type":"array","items":{"type":"object","properties":{"field":{"type":"string"},"action":{"type":"string","enum":["add","remove","replace"]}},"required":["field","action"],"additionalProperties":false}}},"required":["index","kind","action","fields","fields_omitted"],"additionalProperties":false}}},"required":["changed","added","modified","removed","resources"],"additionalProperties":false}`),
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		fail := func(message string) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}, nil
		}
		var input struct {
			Target string `json:"target"`
			Source string `json:"source"`
			Commit string `json:"commit"`
		}
		d := json.NewDecoder(bytes.NewReader(req.Params.Arguments))
		d.DisallowUnknownFields()
		if err := d.Decode(&input); err != nil || !targetName.MatchString(input.Target) {
			return fail("invalid tool input")
		}
		var extra any
		if err := d.Decode(&extra); err != io.EOF {
			return fail("invalid tool input")
		}
		summary, err := a.compare(ctx, input.Target, input.Source, input.Commit)
		if err != nil {
			return fail(err.Error())
		}
		text := summary.DiffText
		summary.DiffText = ""
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: text}},
			StructuredContent: summary,
		}, nil
	})
	return s
}
