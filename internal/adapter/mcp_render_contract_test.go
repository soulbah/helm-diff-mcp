package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databus23/helm-diff/v3/diff"
	"github.com/databus23/helm-diff/v3/manifest"
	"github.com/mgutz/ansi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPTextMatchesNativeHelmDiff(t *testing.T) {
	tests := []struct {
		name         string
		baseline     string
		candidate    string
		added        int
		modified     int
		removed      int
		secretValues []string
	}{
		{
			name: "image change",
			baseline: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout
  namespace: default
spec:
  replicas: 1
  template:
    metadata:
      labels:
        app: checkout
    spec:
      containers:
        - name: app
          image: example.invalid/checkout:v1
`,
			candidate: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout
  namespace: default
spec:
  replicas: 1
  template:
    metadata:
      labels:
        app: checkout
    spec:
      containers:
        - name: app
          image: example.invalid/checkout:v2
`,
			modified: 1,
		},
		{
			name: "addition",
			candidate: `apiVersion: v1
kind: ConfigMap
metadata:
  name: settings
  namespace: default
data:
  mode: ready
`,
			added: 1,
		},
		{
			name: "deletion",
			baseline: `apiVersion: v1
kind: ConfigMap
metadata:
  name: settings
  namespace: default
data:
  mode: ready
`,
			removed: 1,
		},
		{
			name: "secret values are natively redacted",
			baseline: `apiVersion: v1
kind: Secret
metadata:
  name: credentials
  namespace: default
type: Opaque
data:
  token: b2xk
`,
			candidate: `apiVersion: v1
kind: Secret
metadata:
  name: credentials
  namespace: default
type: Opaque
data:
  token: bmV3ZXI=
`,
			modified:     1,
			secretValues: []string{"b2xk", "bmV3ZXI="},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			request := sdkRequest{
				Name:      "release",
				Revision:  1,
				Baseline:  syntheticChart(tc.baseline),
				Candidate: syntheticChart(tc.candidate),
			}

			a, left, right := fixture(t)
			for _, chart := range []struct {
				directory string
				resource  string
			}{
				{directory: left, resource: tc.baseline},
				{directory: right, resource: tc.candidate},
			} {
				if err := os.WriteFile(filepath.Join(chart.directory, "Chart.yaml"),
					[]byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"), 0600); err != nil {
					t.Fatal(err)
				}
				if chart.resource == "" {
					continue
				}
				templateDir := filepath.Join(chart.directory, "templates")
				if err := os.Mkdir(templateDir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(templateDir, "resource.yaml"), []byte(chart.resource), 0600); err != nil {
					t.Fatal(err)
				}
			}

			oldManifest, err := renderSDK(ctx, request.Baseline, nil, request)
			if err != nil {
				t.Fatal(err)
			}
			newManifest, err := renderSDK(ctx, request.Candidate, nil, request)
			if err != nil {
				t.Fatal(err)
			}
			want := referenceHelmDiff(oldManifest, newManifest, request.Namespace)

			a.worker = func(ctx context.Context, mode string, workerRequest sdkWorkerRequest, _ string) ([]byte, error) {
				if mode != "diff" || workerRequest.Diff == nil {
					t.Fatal("unexpected worker request")
				}
				result, err := compareSDK(ctx, *workerRequest.Diff)
				if err != nil {
					return nil, err
				}
				return json.Marshal(result)
			}

			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			server, err := Server(a).Connect(ctx, serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			client, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()

			response, err := client.CallTool(ctx, &mcp.CallToolParams{
				Name:      "helm_diff",
				Arguments: map[string]any{"target": "demo"},
			})
			if err != nil || response.IsError || response.StructuredContent == nil {
				t.Fatalf("unexpected MCP response: %+v %v", response, err)
			}
			if len(response.Content) != 1 {
				t.Fatalf("expected one text content item, got %d", len(response.Content))
			}
			text, ok := response.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("expected text content, got %T", response.Content[0])
			}
			if text.Text != want {
				t.Fatalf("MCP text differs from native helm-diff output:\n got: %q\nwant: %q", text.Text, want)
			}
			if strings.Contains(text.Text, "\x1b") {
				t.Fatal("MCP text contains color escape sequences")
			}

			structured, err := json.Marshal(response.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			var metadata Summary
			if err := json.Unmarshal(structured, &metadata); err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(structured, &fields); err != nil {
				t.Fatal(err)
			}
			if _, duplicated := fields["diff"]; duplicated {
				t.Fatal("structuredContent duplicates the text diff")
			}
			if metadata.Changed != (tc.added+tc.modified+tc.removed != 0) ||
				metadata.Added != tc.added || metadata.Modified != tc.modified || metadata.Removed != tc.removed ||
				metadata.DiffText != "" {
				t.Fatalf("unexpected structured metadata: %+v", metadata)
			}
			if len(metadata.Resources) != 1 || metadata.Resources[0].Index != 1 {
				t.Fatalf("unexpected resource metadata: %+v", metadata.Resources)
			}
			resource := metadata.Resources[0]
			if tc.name == "image change" {
				if resource.Kind != "Deployment" || resource.Action != "modify" || resource.FieldsOmitted ||
					len(resource.Fields) != 1 || resource.Fields[0] != (FieldChange{Field: "spec.template.spec.containers[].image", Action: "replace"}) {
					t.Fatalf("unexpected image-change metadata: %+v", resource)
				}
			} else if !resource.FieldsOmitted || len(resource.Fields) != 0 {
				t.Fatalf("resource details were not safely omitted: %+v", resource)
			}
			for _, secret := range tc.secretValues {
				if strings.Contains(text.Text, secret) || strings.Contains(string(structured), secret) {
					t.Fatal("Secret value appeared in MCP output")
				}
			}
		})
	}
}

func syntheticChart(resource string) sdkChart {
	files := sdkChart{
		"Chart.yaml": []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"),
	}
	if resource != "" {
		files["templates/resource.yaml"] = []byte(resource)
	}
	return files
}

func referenceHelmDiff(oldManifest, newManifest []byte, namespace string) string {
	oldIndex := manifest.Parse(oldManifest, namespace, false, manifest.Helm3TestHook, manifest.Helm2TestSuccessHook)
	newIndex := manifest.Parse(newManifest, namespace, false, manifest.Helm3TestHook, manifest.Helm2TestSuccessHook)
	options := &diff.Options{
		OutputFormat:  "diff",
		OutputContext: -1,
		ShowSecrets:   false,
	}
	options.IgnoreDiffToolEnvVar()
	ansi.DisableColors(true)

	var output bytes.Buffer
	diff.Manifests(oldIndex, newIndex, options, &output)
	return output.String()
}
