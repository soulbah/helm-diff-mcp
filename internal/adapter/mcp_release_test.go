package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPWorkerFailureIsNotAnEmptyDiff(t *testing.T) {
	for _, worker := range []func(context.Context, string, sdkWorkerRequest, string) ([]byte, error){
		func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
			return []byte(`{"changed":false}`), nil
		},
		func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
			return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":null}`), nil
		},
		func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
			return nil, errors.New("PRIVATE")
		},
	} {
		a, _, _ := fixture(t)
		a.worker = worker
		ctx := context.Background()
		clientTransport, serverTransport := mcp.NewInMemoryTransports()
		server, err := Server(a).Connect(ctx, serverTransport, nil)
		if err != nil {
			t.Fatal(err)
		}
		client, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientTransport, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "helm_diff", Arguments: map[string]any{"target": "demo"}})
		if err != nil || !response.IsError || response.StructuredContent != nil || strings.Contains(response.Content[0].(*mcp.TextContent).Text, "PRIVATE") {
			t.Fatalf("unsafe MCP error: %+v %v", response, err)
		}
		client.Close()
		server.Close()
	}
}

func TestMCPLocalAgainstRelease(t *testing.T) {
	a, _ := releaseFixture(t)
	a.worker = func(_ context.Context, mode string, req sdkWorkerRequest, _ string) ([]byte, error) {
		if mode == "read" {
			return json.Marshal(deployedSnapshot{Revision: 5, Manifest: []byte{}})
		}
		if _, ok := req.Diff.Candidate["values.yaml"]; !ok {
			t.Fatal("local edit not included")
		}
		return []byte(`{"changed":true,"added":0,"modified":1,"removed":0,"resources":[{"index":1,"kind":"Deployment","action":"modify","fields":[{"field":"spec.replicas","action":"replace"}],"fields_omitted":false}],"diff":"native diff"}`), nil
	}
	if err := os.WriteFile(filepath.Join(a.config.Targets["demo"].Candidate, "values.yaml"), []byte("replicas: 2"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	server, err := Server(a).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	response, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "helm_diff", Arguments: map[string]any{"target": "demo"}})
	if err != nil || response.IsError {
		t.Fatalf("unexpected MCP response: %+v %v", response, err)
	}
	text := response.Content[0].(*mcp.TextContent).Text
	if text != "native diff" {
		t.Fatal("unexpected or unsafe MCP output")
	}
	structured, err := json.Marshal(response.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var result Summary
	if err := json.Unmarshal(structured, &result); err != nil {
		t.Fatal(err)
	}
	if result.ReleaseRevision != 5 || result.Modified != 1 || result.DiffText != "" {
		t.Fatalf("unexpected structured metadata: %+v", result)
	}
}

func TestMCPReleaseDiffWorkerRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name           string
		candidateValue string
		wantChanged    bool
		wantModified   int
	}{
		{name: "unchanged", candidateValue: "before"},
		{name: "modified", candidateValue: "after", wantChanged: true, wantModified: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, release := releaseFixture(t)
			candidateDir := a.config.Targets["demo"].Candidate
			if err := os.Mkdir(filepath.Join(candidateDir, "templates"), 0700); err != nil {
				t.Fatal(err)
			}
			chart := func(value string) sdkChart {
				return sdkChart{
					"Chart.yaml": []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"),
					"templates/configmap.yaml": []byte(
						"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: settings\n  namespace: default\ndata:\n  mode: " + value + "\n"),
				}
			}
			baselineChart := chart("before")
			candidateChart := chart(tc.candidateValue)
			for name, content := range candidateChart {
				path := filepath.Join(candidateDir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, content, 0600); err != nil {
					t.Fatal(err)
				}
			}
			req := sdkRequest{Name: "demo", Namespace: "default", Revision: 8, Upgrade: true}
			deployedManifest, err := renderSDK(context.Background(), baselineChart, nil, req)
			if err != nil {
				t.Fatal(err)
			}

			readCalls := 0
			a.worker = func(ctx context.Context, mode string, request sdkWorkerRequest, tmp string) ([]byte, error) {
				if mode == "read" {
					readCalls++
					return json.Marshal(deployedSnapshot{Revision: 7, Manifest: deployedManifest})
				}
				if mode != "diff" || request.Release != nil || request.Diff == nil {
					t.Fatal("invalid diff worker request")
				}
				return a.executeSDKWorker(ctx, mode, request, tmp)
			}
			a.workerCommand = func(ctx context.Context, executable string, args, env []string, input []byte) ([]byte, int, error) {
				if len(args) != 1 || args[0] != "--internal-diff" ||
					envValue(env, "KUBECONFIG") != "" || strings.Contains(string(input), release.Kubeconfig) {
					t.Fatal("diff worker received unexpected arguments or credentials")
				}
				testEnv := append(append([]string(nil), env...), "SDK_WORKER_TEST=1")
				return runWorkerCommand(ctx, executable, []string{"-test.run=^TestSDKWorkerHelper$"}, testEnv, input)
			}

			ctx := context.Background()
			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			server, err := Server(a).Connect(ctx, serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			response, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      "helm_diff",
				Arguments: map[string]any{"target": "demo"},
			})
			if err != nil || response.IsError || len(response.Content) != 1 || readCalls != 2 {
				t.Fatalf("unexpected MCP response: %+v %v (release reads: %d)", response, err, readCalls)
			}
			text, ok := response.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("unexpected MCP content: %T", response.Content[0])
			}
			if !tc.wantChanged && text.Text != "" {
				t.Fatalf("unexpected MCP text: %v", response.Content)
			}
			if tc.wantChanged && (!strings.Contains(text.Text, "-   mode: before") ||
				!strings.Contains(text.Text, "+   mode: after")) {
				t.Fatalf("modified diff is missing expected lines: %q", text.Text)
			}
			encoded, err := json.Marshal(response.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			var summary Summary
			if err := json.Unmarshal(encoded, &summary); err != nil {
				t.Fatal(err)
			}
			if summary.Changed != tc.wantChanged || summary.Added != 0 ||
				summary.Modified != tc.wantModified || summary.Removed != 0 ||
				len(summary.Resources) != tc.wantModified ||
				summary.ReleaseRevision != 7 || summary.DiffText != "" {
				t.Fatalf("unexpected structured result: %+v", summary)
			}
		})
	}
}
