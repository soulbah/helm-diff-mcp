package adapter

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type archiveEntry struct {
	name string
	kind byte
	data string
}

func testArchive(t *testing.T, entries ...archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := tar.NewWriter(&buf)
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Typeflag: entry.kind, Mode: 0777}
		if entry.kind == tar.TypeReg {
			header.Size = int64(len(entry.data))
		}
		if entry.kind == tar.TypeSymlink || entry.kind == tar.TypeLink {
			header.Linkname = "/outside"
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(entry.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSandboxSourceMCPRelease(t *testing.T) {
	a, r := releaseFixture(t)
	binary, home := testHostPath(t, "sbx"), testHostPath(t, "sbx-home")
	target := a.config.Targets["demo"]
	target.Candidate = "/workspace/chart-repo/chart"
	target.Values = []string{"/workspace/config-repo/base.yaml", "/workspace/other-repo/staging.yaml"}
	target.Sandbox = &SandboxSource{
		Binary: binary, Home: home, Name: "work",
	}
	a.config.Targets["demo"] = target
	var exports int
	a.run = func(_ context.Context, exe string, args, env []string) ([]byte, int, error) {
		if exe == binary {
			exports++
			joined := strings.Join(args, " ")
			if !strings.HasPrefix(joined, "--no-input exec --no-progress work /usr/bin/tar ") ||
				strings.Contains(joined, r.Kubeconfig) || envValue(env, "KUBECONFIG") != "" ||
				envValue(env, "HOME") != home {
				t.Fatal("unsafe sandbox invocation")
			}
			switch args[len(args)-1] {
			case "chart":
				return testArchive(t, archiveEntry{"chart", tar.TypeDir, ""}, archiveEntry{"chart/Chart.yaml", tar.TypeReg, "name: example\n"}, archiveEntry{"chart/values.yaml", tar.TypeReg, "dirty: true\n"}), 0, nil
			case "base.yaml":
				return testArchive(t, archiveEntry{"base.yaml", tar.TypeReg, "value: FIRST\n"}), 0, nil
			case "staging.yaml":
				return testArchive(t, archiveEntry{"staging.yaml", tar.TypeReg, "value: PRIVATE\n"}), 0, nil
			}
		}
		t.Fatal("unexpected process")
		return nil, 0, nil
	}
	a.worker = func(_ context.Context, mode string, req sdkWorkerRequest, tmp string) ([]byte, error) {
		if mode == "read" {
			return json.Marshal(deployedSnapshot{Revision: 7, Manifest: []byte{}})
		}
		if string(req.Diff.Candidate["values.yaml"]) != "dirty: true\n" || len(req.Diff.Values) != 2 ||
			string(req.Diff.Values[0]) != "value: FIRST\n" || string(req.Diff.Values[1]) != "value: PRIVATE\n" {
			t.Fatal("incorrect exported data or values order")
		}
		entries, err := os.ReadDir(tmp)
		if err != nil || len(entries) != 0 {
			t.Fatal("sandbox sources were written to disk")
		}
		return []byte(`{"changed":true,"added":1,"modified":0,"removed":0,"resources":[{"index":1,"kind":"Deployment","action":"add","fields":[],"fields_omitted":true}],"diff":"synthetic sandbox diff\n"}`), nil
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
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "helm_diff", Arguments: map[string]any{"target": "demo"}})
	if err != nil || result.IsError || exports != 3 {
		t.Fatalf("unexpected result: %+v %v", result, err)
	}
	if len(result.Content) != 1 || result.Content[0].(*mcp.TextContent).Text != "synthetic sandbox diff\n" {
		t.Fatal("sandbox comparison did not preserve the synthetic diff text")
	}
	structured, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var metadata Summary
	if err := json.Unmarshal(structured, &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.ReleaseRevision != 7 || metadata.Added != 1 || metadata.DiffText != "" ||
		strings.Contains(string(structured), "PRIVATE") {
		t.Fatalf("unexpected sandbox release metadata: %+v", metadata)
	}
}

func TestSandboxArchiveFailsClosed(t *testing.T) {
	root := archiveEntry{"chart", tar.TypeDir, ""}
	for name, entries := range map[string][]archiveEntry{
		"traversal":         {root, {"chart/../outside", tar.TypeReg, "PRIVATE"}},
		"absolute":          {root, {"/outside", tar.TypeReg, "PRIVATE"}},
		"duplicate":         {root, {"chart/file", tar.TypeReg, "one"}, {"chart/file", tar.TypeReg, "two"}},
		"symlink":           {root, {"chart/link", tar.TypeSymlink, ""}},
		"hardlink":          {root, {"chart/link", tar.TypeLink, ""}},
		"special":           {root, {"chart/fifo", tar.TypeFifo, ""}},
		"wrong root":        {{"other", tar.TypeDir, ""}},
		"missing directory": {root, {"chart/a/file", tar.TypeReg, "PRIVATE"}},
	} {
		t.Run(name, func(t *testing.T) {
			count, size := 0, int64(0)
			_, err := decodeSandboxArchive(context.Background(), testArchive(t, entries...), "chart", true, &count, &size)
			if err == nil || strings.Contains(err.Error(), "PRIVATE") {
				t.Fatal("unsafe archive accepted or data leaked")
			}
		})
	}
	data := testArchive(t, root, archiveEntry{"chart/file", tar.TypeReg, "content"})
	extra := append(append([]byte{}, data...), bytes.Repeat([]byte{1}, 512)...)
	extra = append(extra, make([]byte, 1024)...)
	for _, malformed := range [][]byte{data[:len(data)-512], append(data, 1), extra} {
		count, size := 0, int64(0)
		if _, err := decodeSandboxArchive(context.Background(), malformed, "chart", true, &count, &size); err == nil {
			t.Fatal("malformed archive accepted")
		}
	}
}

func TestSandboxArchiveEnforcesBounds(t *testing.T) {
	data := testArchive(t, archiveEntry{"chart", tar.TypeDir, ""}, archiveEntry{"chart/file", tar.TypeReg, "content"})
	for _, test := range []struct {
		count int
		size  int64
	}{{maxFiles, 0}, {0, maxBytes}} {
		if _, err := decodeSandboxArchive(context.Background(), data, "chart", true, &test.count, &test.size); err == nil {
			t.Fatal("archive limit not enforced")
		}
	}
}

func TestSandboxFailureDoesNotReadReleaseOrFallback(t *testing.T) {
	a, _ := releaseFixture(t)
	binary, home := testHostPath(t, "sbx"), testHostPath(t, "home")
	target := a.config.Targets["demo"]
	target.Candidate = "/workspace/chart"
	target.Sandbox = &SandboxSource{Binary: binary, Home: home, Name: "work"}
	a.config.Targets["demo"] = target
	a.run = func(_ context.Context, exe string, _ []string, _ []string) ([]byte, int, error) {
		if exe != binary {
			t.Fatal("unexpected fallback or release read")
		}
		return []byte("PRIVATE"), 1, nil
	}
	_, err := a.Compare(context.Background(), "demo")
	if err == nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatal("sandbox failure was not safely reported")
	}
}

func TestSandboxDefaultBinaryUsesHostHome(t *testing.T) {
	a, _ := releaseFixture(t)
	home := t.TempDir()
	binary := testHostPath(t, "sbx")
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	} else {
		t.Setenv("HOME", home)
	}
	a.sbxExecutable = func() string { return binary }
	target := a.config.Targets["demo"]
	target.Candidate = "/workspace/chart"
	target.Sandbox = &SandboxSource{Name: "work"}
	a.config.Targets["demo"] = target
	a.run = func(_ context.Context, exe string, _ []string, env []string) ([]byte, int, error) {
		if exe != binary || envValue(env, "HOME") != home {
			t.Fatal("incorrect sandbox defaults")
		}
		return nil, 1, nil
	}
	if _, err := a.Compare(context.Background(), "demo"); err == nil {
		t.Fatal("failed export accepted")
	}
}

func TestSandboxOversizedOutputIsRejected(t *testing.T) {
	a, _ := releaseFixture(t)
	binary, home := testHostPath(t, "sbx"), testHostPath(t, "home")
	target := a.config.Targets["demo"]
	target.Candidate = "/workspace/chart"
	target.Sandbox = &SandboxSource{Binary: binary, Home: home, Name: "work"}
	a.config.Targets["demo"] = target
	a.run = func(_ context.Context, exe string, _ []string, _ []string) ([]byte, int, error) {
		if exe != binary {
			t.Fatal("must not read the release")
		}
		return make([]byte, (4<<20)+1), 0, nil
	}
	if _, err := a.Compare(context.Background(), "demo"); err == nil {
		t.Fatal("oversized sandbox export accepted")
	}
}

func TestSandboxWorkspaceCleanup(t *testing.T) {
	for _, mode := range []string{"success", "failure", "cancel", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			a, _, _ := fixture(t)
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			t.Setenv("TEMP", tmp)
			t.Setenv("TMP", tmp)
			binary, home := testHostPath(t, "sbx"), testHostPath(t, "home")
			target := a.config.Targets["demo"]
			target.Baseline = "/workspace/baseline"
			target.Candidate = "/workspace/chart"
			target.Values = []string{"/workspace/values.yaml"}
			target.Sandbox = &SandboxSource{
				Binary: binary, Home: home, Name: "work",
			}
			a.config.Targets["demo"] = target
			a.config.TimeoutSecs = 1
			a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
				return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]}`), nil
			}
			a.run = func(ctx context.Context, exe string, args, _ []string) ([]byte, int, error) {
				if exe != binary {
					t.Fatal("unexpected process")
				}
				if args[len(args)-1] == "chart" {
					return testArchive(t, archiveEntry{"chart", tar.TypeDir, ""}, archiveEntry{"chart/Chart.yaml", tar.TypeReg, "name: example\n"}), 0, nil
				}
				if args[len(args)-1] == "baseline" {
					return testArchive(t, archiveEntry{"baseline", tar.TypeDir, ""}, archiveEntry{"baseline/Chart.yaml", tar.TypeReg, "name: example\n"}), 0, nil
				}
				switch mode {
				case "failure":
					return []byte("PRIVATE"), 1, nil
				case "cancel", "timeout":
					<-ctx.Done()
					return nil, 0, ctx.Err()
				default:
					return testArchive(t, archiveEntry{"values.yaml", tar.TypeReg, "secret: PRIVATE\n"}), 0, nil
				}
			}
			ctx := context.Background()
			if mode == "cancel" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			_, err := a.Compare(ctx, "demo")
			if (mode == "success") != (err == nil) {
				t.Fatalf("unexpected result: %v", err)
			}
			entries, err := os.ReadDir(tmp)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temporary workspace remains after %s", mode)
			}
		})
	}
}
