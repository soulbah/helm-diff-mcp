package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProductionBinaryMCPAndStoredManifestRoundTrip(t *testing.T) {
	_, testFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate repository source")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(testFile), "../.."))
	root := t.TempDir()
	binaryName := "helm-diff-mcp"
	if runtime.GOOS == "windows" {
		binaryName += ".exe"
	}
	binary := filepath.Join(root, binaryName)
	buildCtx, cancelBuild := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancelBuild()
	build := exec.CommandContext(buildCtx, "go", "build", "-o", binary, "./cmd/helm-diff-mcp")
	build.Dir = repoRoot
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GOPROXY=") && !strings.HasPrefix(entry, "GOSUMDB=") &&
			!strings.HasPrefix(entry, "GOTOOLCHAIN=") {
			build.Env = append(build.Env, entry)
		}
	}
	build.Env = append(build.Env, "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("cannot build production CLI: %v (%s)", err, output)
	}

	rootChart := filepath.Join(root, "chart")
	baseline := filepath.Join(rootChart, "baseline")
	candidate := filepath.Join(rootChart, "candidate")
	writeChart := func(directory, mode string) {
		if err := os.MkdirAll(filepath.Join(directory, "templates"), 0700); err != nil {
			t.Fatal("cannot create synthetic chart")
		}
		if err := os.WriteFile(filepath.Join(directory, "Chart.yaml"),
			[]byte("apiVersion: v2\nname: synthetic-configmap\nversion: 1.0.0\n"), 0600); err != nil {
			t.Fatal("cannot write synthetic chart metadata")
		}
		template := []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: settings\n  namespace: default\ndata:\n  mode: " + mode + "\n")
		if err := os.WriteFile(filepath.Join(directory, "templates", "configmap.yaml"), template, 0600); err != nil {
			t.Fatal("cannot write synthetic chart template")
		}
	}
	writeChart(baseline, "before")
	writeChart(candidate, "before")

	config := filepath.Join(root, "config.yaml")
	configData := []byte("timeout_seconds: 30\ntargets:\n  synthetic:\n    baseline: " +
		strconv.Quote(baseline) + "\n    chart: " + strconv.Quote(candidate) + "\n")
	if err := os.WriteFile(config, configData, 0600); err != nil {
		t.Fatal("cannot write synthetic host configuration")
	}
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal("cannot create isolated home")
	}
	processEnv := processEnvironment(home, filepath.Dir(binary))

	processCtx, stopProcess := context.WithCancel(context.Background())
	serverCmd := exec.CommandContext(processCtx, binary, "-config", config)
	serverCmd.Env = processEnv
	serverCmd.Stderr = io.Discard
	stdin, err := serverCmd.StdinPipe()
	if err != nil {
		t.Fatal("cannot create production CLI input")
	}
	stdout, err := serverCmd.StdoutPipe()
	if err != nil {
		t.Fatal("cannot create production CLI output")
	}
	if err := serverCmd.Start(); err != nil {
		t.Fatal("cannot start production CLI")
	}
	waited := false
	defer func() {
		stopProcess()
		if !waited {
			_ = serverCmd.Wait()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "production-cli-test"}, nil).Connect(ctx, &mcp.IOTransport{
		Reader: keepOpenReadCloser{ReadCloser: stdout},
		Writer: stdin,
	}, nil)
	if err != nil {
		t.Fatal("production CLI failed MCP stdio initialization")
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "helm_diff" {
		t.Fatalf("unexpected production tool discovery: %v", err)
	}
	call := func() (string, Summary) {
		response, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "helm_diff",
			Arguments: map[string]any{"target": "synthetic"},
		})
		if err != nil || response.IsError || response.StructuredContent == nil || len(response.Content) != 1 {
			t.Fatalf("production MCP call failed: %v", err)
		}
		text, ok := response.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("unexpected production MCP content: %T", response.Content[0])
		}
		raw, err := json.Marshal(response.StructuredContent)
		if err != nil {
			t.Fatal("cannot encode production structured result")
		}
		var summary Summary
		if err := json.Unmarshal(raw, &summary); err != nil {
			t.Fatal("cannot decode production structured result")
		}
		return text.Text, summary
	}

	unchangedText, unchanged := call()
	if unchanged.Changed || unchanged.Added != 0 || unchanged.Modified != 0 || unchanged.Removed != 0 ||
		unchanged.Resources == nil || len(unchanged.Resources) != 0 || unchanged.DiffText != "" || unchangedText != "" {
		t.Fatalf("unexpected production no-op response: %+v, text %q", unchanged, unchangedText)
	}
	writeChart(candidate, "after")
	changedText, changed := call()
	if !changed.Changed || changed.Added != 0 || changed.Modified != 1 || changed.Removed != 0 ||
		len(changed.Resources) != 1 || !strings.Contains(changedText, "-   mode: before") ||
		!strings.Contains(changedText, "+   mode: after") {
		t.Fatalf("unexpected production changed response: %+v, text %q", changed, changedText)
	}
	if err := session.Close(); err != nil {
		t.Fatal("cannot close production MCP session")
	}
	if err := serverCmd.Wait(); err != nil {
		t.Fatalf("production CLI exited with an error: %v", err)
	}
	waited = true
	stopProcess()

	chart := sdkChart{
		"Chart.yaml": []byte("apiVersion: v2\nname: synthetic-configmap\nversion: 1.0.0\n"),
		"templates/configmap.yaml": []byte(
			"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: settings\n  namespace: default\ndata:\n  mode: before\n"),
	}
	releaseManifest := []byte("---\n# Source: synthetic-configmap/templates/configmap.yaml\n" +
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: settings\n  namespace: default\ndata:\n  mode: before\n")
	for _, tc := range []struct {
		name        string
		wantChanged bool
	}{
		{name: "release source comment and separator"},
		{name: "release source comment with real change", wantChanged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidateChart := chart
			if tc.wantChanged {
				candidateChart = sdkChart{
					"Chart.yaml": chart["Chart.yaml"],
					"templates/configmap.yaml": []byte(
						"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: settings\n  namespace: default\ndata:\n  mode: after\n"),
				}
			}
			request := sdkWorkerRequest{Diff: &sdkRequest{
				BaselineManifest: releaseManifest,
				Candidate:        candidateChart,
				Name:             "synthetic",
				Namespace:        "default",
				Revision:         8,
				Upgrade:          true,
			}}
			input, err := json.Marshal(request)
			if err != nil {
				t.Fatal("cannot encode production worker request")
			}
			workerCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			worker := exec.CommandContext(workerCtx, binary, "--internal-diff")
			worker.Env = processEnv
			worker.Stdin = bytes.NewReader(input)
			worker.Stderr = io.Discard
			output, err := worker.Output()
			if err != nil {
				t.Fatalf("production worker failed: %v", err)
			}
			summary, err := decodeWorkerSummary(output)
			if err != nil {
				t.Fatal("production worker returned an invalid comparison result")
			}
			if summary.Changed != tc.wantChanged || summary.Resources == nil ||
				len(summary.Resources) != boolToInt(tc.wantChanged) {
				t.Fatalf("unexpected production worker result: %+v", summary)
			}
			if tc.wantChanged {
				if summary.Modified != 1 || summary.Added != 0 || summary.Removed != 0 ||
					!strings.Contains(summary.DiffText, "-   mode: before") ||
					!strings.Contains(summary.DiffText, "+   mode: after") {
					t.Fatalf("real release change was not preserved: %+v", summary)
				}
			} else if summary.Added != 0 || summary.Modified != 0 || summary.Removed != 0 || summary.DiffText != "" {
				t.Fatalf("source metadata caused a no-op diff: %+v", summary)
			}
		})
	}
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
