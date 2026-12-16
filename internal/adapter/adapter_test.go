package adapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func testHostPath(t *testing.T, elements ...string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join(append([]string{t.TempDir()}, elements...)...))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func fixture(t *testing.T) (*Adapter, string, string) {
	t.Helper()
	base := t.TempDir()
	left, right := filepath.Join(base, "left"), filepath.Join(base, "right")
	for _, path := range []string{left, right} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "Chart.yaml"), []byte("name: example\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := New(Config{TimeoutSecs: 2, Targets: map[string]Target{"demo": {Baseline: left, Candidate: right}}})
	a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
		return nil, errors.New("worker double not configured")
	}
	return a, left, right
}

func TestHostPathValidationUsesNativeAbsolutePaths(t *testing.T) {
	if !validHostPath(testHostPath(t, "chart")) || validHostPath("relative/chart") {
		t.Fatal("host path validation does not require a native absolute path")
	}
	root := filepath.VolumeName(testHostPath(t, "chart")) + string(filepath.Separator)
	if validHostPath(root) {
		t.Fatal("filesystem root accepted as a chart path")
	}
}

func TestCompareSnapshotsAndRedacts(t *testing.T) {
	a, _, right := fixture(t)
	if err := os.WriteFile(filepath.Join(right, "values.yaml"), []byte("uncommitted: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a.worker = func(_ context.Context, mode string, req sdkWorkerRequest, tmp string) ([]byte, error) {
		if mode != "diff" || string(req.Diff.Candidate["values.yaml"]) != "uncommitted: true\n" {
			t.Fatal("candidate snapshot missing local change")
		}
		if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
			t.Fatal("chart snapshot was written to disk")
		}
		return []byte(`{"changed":true,"added":1,"modified":1,"removed":0,"resources":[{"index":1,"kind":"Secret","action":"modify","fields":[],"fields_omitted":true},{"index":2,"kind":"Other","action":"add","fields":[],"fields_omitted":true}]}`), nil
	}
	got, err := a.Compare(context.Background(), "demo")
	if err != nil || !got.Changed || got.Added != 1 || got.Modified != 1 || got.Removed != 0 || len(got.Resources) != 2 {
		t.Fatalf("unexpected result: %+v %v", got, err)
	}
}

func TestCompareErrorsAreSafe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		output string
		code   int
		err    error
	}{
		{"failed", "PRIVATE", 1, nil},
		{"runner error", "PRIVATE", 0, errors.New("PRIVATE")},
		{"invalid output", "PRIVATE", 0, nil},
		{"unknown change", `[{"changeType":"PRIVATE"}]`, 2, nil},
		{"inconsistent", `[{"changeType":"ADD"}]`, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, _ := fixture(t)
			a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
				if tc.err != nil || tc.code != 0 {
					return nil, errors.New("PRIVATE")
				}
				return []byte(tc.output), nil
			}
			_, err := a.Compare(context.Background(), "demo")
			if err == nil || strings.Contains(err.Error(), "PRIVATE") {
				t.Fatalf("unsafe or missing error: %v", err)
			}
		})
	}
}

func TestSnapshotRejectsLinksAndCancellation(t *testing.T) {
	a, left, _ := fixture(t)
	if err := os.Symlink(filepath.Dir(left), filepath.Join(left, "link")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
	} else {
		a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
			return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]}`), nil
		}
		if _, err := a.Compare(context.Background(), "demo"); err == nil {
			t.Fatal("symbolic link accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.Compare(ctx, "demo"); err == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestMCPClosedInputAndStructuredResult(t *testing.T) {
	a, _, _ := fixture(t)
	a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
		return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]}`), nil
	}
	ctx := context.Background()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := Server(a).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "helm_diff", Arguments: map[string]any{"target": "demo"}})
	if err != nil || result.IsError || result.StructuredContent == nil {
		t.Fatalf("unexpected response: %+v %v", result, err)
	}
	if len(result.Content) != 1 || result.Content[0].(*mcp.TextContent).Text != "" {
		t.Fatal("unexpected response shape")
	}
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "helm_diff", Arguments: map[string]any{"target": "demo", "path": "/etc"}})
	if err == nil && !result.IsError {
		t.Fatal("unexpected extra parameter accepted")
	}
}

func TestConfigStrict(t *testing.T) {
	if runtime.GOOS != "windows" {
		for _, path := range []string{"../../config.example.yaml", "../../config.sandbox.example.yaml"} {
			if _, err := LoadConfig(path); err != nil {
				t.Fatalf("example configuration is invalid: %v", err)
			}
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	baseline := strconv.Quote(testHostPath(t, "baseline"))
	candidate := strconv.Quote(testHostPath(t, "candidate"))
	local := fmt.Sprintf("timeout_seconds: 10\ntargets:\n  demo:\n    baseline: %s\n    chart: %s\n", baseline, candidate)
	for _, data := range []string{
		local + "extra: true\n",
		local + "---\nother: true\n",
		"sandbox: /sandbox\n" + local,
		"timeout_seconds: 10\ntargets:\n  demo:\n    baseline: " + baseline + "\n    candidate: " + candidate + "\n",
		local + "    sandbox_source:\n      name: test\n",
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}

}

func TestConfigDefaults(t *testing.T) {
	baseline := strconv.Quote(testHostPath(t, "baseline"))
	candidate := strconv.Quote(testHostPath(t, "candidate"))
	local := fmt.Sprintf("targets:\n  demo:\n    baseline: %s\n    chart: %s\n", baseline, candidate)
	gitBinary := testHostPath(t, "git")
	repo := testHostPath(t, "repo")
	release := fmt.Sprintf("targets:\n  demo:\n    chart: %s\n    release:\n      name: demo\n      namespace: staging\n      context: example\n      kubeconfig: %s\n      git:\n        repository: %s\n        chart: charts/demo\n        allowed_commits:\n          - '0123456789abcdef0123456789abcdef01234567'\n",
		candidate, strconv.Quote(testHostPath(t, "kubeconfig")), strconv.Quote(repo))
	for _, tc := range []struct {
		name        string
		data        string
		timeout     int
		gitBinary   string
		wantInvalid bool
	}{
		{name: "local defaults", data: local, timeout: 30},
		{name: "explicit timeout", data: "timeout_seconds: 120\n" + local, timeout: 120},
		{name: "zero timeout", data: "timeout_seconds: 0\n" + local, wantInvalid: true},
		{name: "negative timeout", data: "timeout_seconds: -1\n" + local, wantInvalid: true},
		{name: "excessive timeout", data: "timeout_seconds: 121\n" + local, wantInvalid: true},
		{name: "default git", data: release, timeout: 30, gitBinary: "git"},
		{name: "explicit git", data: release + "        binary: " + strconv.Quote(gitBinary) + "\n", timeout: 30, gitBinary: gitBinary},
		{name: "relative git", data: release + "        binary: bin/git\n", wantInvalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadConfig(path)
			if tc.wantInvalid {
				if err == nil {
					t.Fatal("invalid configuration accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TimeoutSecs != tc.timeout {
				t.Fatalf("timeout = %d, want %d", cfg.TimeoutSecs, tc.timeout)
			}
			target := cfg.Targets["demo"]
			if tc.gitBinary == "" {
				if target.Release != nil && target.Release.Git != nil {
					t.Fatal("unexpected Git configuration")
				}
			} else if target.Release == nil || target.Release.Git == nil || target.Release.Git.Binary != tc.gitBinary {
				t.Fatalf("unexpected Git configuration: %+v", target.Release)
			}
		})
	}
}

func TestConfigExamplesUseOneSourceSchema(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("configuration examples contain POSIX host paths")
	}
	host, err := LoadConfig("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sandbox, err := LoadConfig("../../config.sandbox.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if host.Targets["checkout_staging"].Sandbox != nil || len(host.Targets["checkout_staging"].Values) == 0 {
		t.Fatal("host example does not use host files by default")
	}
	target := sandbox.Targets["checkout_staging"]
	if target.Sandbox == nil || target.Sandbox.Name != "checkout-sandbox" || target.Sandbox.Binary != "" || target.Sandbox.Home != "" || target.Candidate == "" || len(target.Values) == 0 {
		t.Fatal("sandbox example does not use the unified schema and defaults")
	}
}

func TestCompareUnknownAndBusy(t *testing.T) {
	a, _, _ := fixture(t)
	a.run = func(context.Context, string, []string, []string) ([]byte, int, error) {
		t.Fatal("runner must not be called")
		return nil, 0, nil
	}
	if _, err := a.Compare(context.Background(), "../demo"); err == nil {
		t.Fatal("unknown target accepted")
	}
	a.slot <- struct{}{}
	defer func() { <-a.slot }()
	if _, err := a.Compare(context.Background(), "demo"); err == nil {
		t.Fatal("concurrent comparison accepted")
	}
}

func TestOutputLimit(t *testing.T) {
	var b limitedBuffer
	if _, err := b.Write(make([]byte, (4<<20)+1)); err == nil || !b.overflow {
		t.Fatal("oversized output accepted")
	}
}
