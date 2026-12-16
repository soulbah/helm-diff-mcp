package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func releaseFixture(t *testing.T) (*Adapter, *Release) {
	t.Helper()
	a, _, candidate := fixture(t)
	r := &Release{Name: "demo", Namespace: "default", Context: "test-context", Kubeconfig: testHostPath(t, "credentials")}
	a.config.Targets["demo"] = Target{Candidate: candidate, Release: r}
	return a, r
}

func TestReleaseComparisonWithInjectedProcesses(t *testing.T) {
	a, release := releaseFixture(t)
	var calls []string
	a.worker = func(_ context.Context, mode string, req sdkWorkerRequest, _ string) ([]byte, error) {
		calls = append(calls, mode)
		if mode == "read" {
			if req.Release.Kubeconfig != release.Kubeconfig {
				t.Fatal("reader did not receive configured credentials")
			}
			return json.Marshal(deployedSnapshot{Revision: 3, Manifest: []byte("private manifest")})
		}
		if req.Release != nil || !req.Diff.Upgrade || req.Diff.Revision != 4 {
			t.Fatal("invalid diff worker request")
		}
		return []byte(`{"changed":true,"added":0,"modified":1,"removed":0,"resources":[{"index":1,"kind":"Deployment","action":"modify","fields":[{"field":"spec.replicas","action":"replace"}],"fields_omitted":false}]}`), nil
	}
	got, err := a.compare(context.Background(), "demo", "local", "")
	if err != nil || got.ReleaseRevision != 3 || got.Modified != 1 || len(got.Resources) != 1 || len(got.Resources[0].Fields) != 1 {
		t.Fatalf("unexpected result: %+v %v", got, err)
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "PRIVATE") || strings.Contains(string(data), "private") {
		t.Fatal("result exposes release data")
	}
	if strings.Join(calls, ",") != "read,diff,read" {
		t.Fatalf("unexpected call sequence: %v", calls)
	}
}

func TestReleaseComparisonFailsClosed(t *testing.T) {
	t.Run("release changes", func(t *testing.T) {
		a, _ := releaseFixture(t)
		historyCalls := 0
		a.worker = func(_ context.Context, mode string, _ sdkWorkerRequest, _ string) ([]byte, error) {
			if mode == "diff" {
				return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]}`), nil
			}
			historyCalls++
			if historyCalls == 1 {
				return json.Marshal(deployedSnapshot{Revision: 1, Manifest: []byte{}})
			}
			return json.Marshal(deployedSnapshot{Revision: 2, Manifest: []byte{}})
		}
		if _, err := a.compare(context.Background(), "demo", "local", ""); err == nil {
			t.Fatal("release race accepted")
		}
	})
	t.Run("diff worker failure", func(t *testing.T) {
		a, _ := releaseFixture(t)
		a.worker = func(_ context.Context, mode string, _ sdkWorkerRequest, _ string) ([]byte, error) {
			if mode == "diff" {
				return []byte("PRIVATE"), errors.New("PRIVATE")
			}
			return json.Marshal(deployedSnapshot{Revision: 1, Manifest: []byte{}})
		}
		_, err := a.compare(context.Background(), "demo", "local", "")
		if err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("unsafe or missing error: %v", err)
		}
	})
}

func TestAuthorizedGitSnapshotAndEligibility(t *testing.T) {
	a, r := releaseFixture(t)
	commit := strings.Repeat("a", 40)
	blob := strings.Repeat("b", 40)
	r.Git = &GitSource{Binary: testHostPath(t, "git"), Repository: testHostPath(t, "repo"), Chart: "charts/demo", AllowedCommits: []string{commit}}
	gitCalls := 0
	a.run = func(_ context.Context, exe string, args, env []string) ([]byte, int, error) {
		if exe != r.Git.Binary {
			t.Fatal("unexpected executable")
		}
		gitCalls++
		var hooksPath string
		for i := 1; i < len(args); i++ {
			if strings.HasPrefix(args[i], "core.hooksPath=") {
				hooksPath = strings.TrimPrefix(args[i], "core.hooksPath=")
			}
		}
		if envValue(env, "GIT_NO_REPLACE_OBJECTS") != "1" || !filepath.IsAbs(hooksPath) {
			t.Fatal("Git isolation missing")
		}
		if strings.Contains(strings.Join(args, " "), "ls-tree") {
			return []byte("100644 blob " + blob + "\tcharts/demo/Chart.yaml\x00"), 0, nil
		}
		if args[len(args)-1] == commit {
			return []byte("commit\n"), 0, nil
		}
		return []byte("name: synthetic\n"), 0, nil
	}
	tmp := t.TempDir()
	if _, err := a.snapshotCommit(context.Background(), r.Git, strings.Repeat("c", 40), tmp); err == nil || gitCalls != 0 {
		t.Fatal("unapproved commit was accessed")
	}
	snapshot, err := a.snapshotCommit(context.Background(), r.Git, commit, tmp)
	if err != nil {
		t.Fatal(err)
	}
	if string(snapshot["Chart.yaml"]) != "name: synthetic\n" || gitCalls != 3 {
		t.Fatal("authorized commit snapshot is incorrect")
	}
}

func TestStructuredOutputSuppressesUntrustedData(t *testing.T) {
	out := []byte(`[{"kind":"Deployment","name":"PRIVATE","changeType":"MODIFY","changes":[{"path":"spec","field":"replicas","change":"replace","oldValue":"PRIVATE"},{"path":"metadata.annotations","field":"PRIVATE","change":"add","newValue":"PRIVATE"},{"path":"spec.template.spec.containers[4]","field":"image","change":"replace","newValue":"PRIVATE"}]},{"kind":"Secret","changeType":"MODIFY","changes":[{"path":"spec","field":"replicas","change":"replace","newValue":"PRIVATE"}]},{"kind":"PRIVATE","changeType":"ADD"}]`)
	got, err := summarize(out, 2)
	if err != nil || len(got.Resources) != 3 || len(got.Resources[0].Fields) != 2 || !got.Resources[0].FieldsOmitted || len(got.Resources[1].Fields) != 0 || got.Resources[2].Kind != "Other" {
		t.Fatalf("unexpected filtered result: %+v %v", got, err)
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "PRIVATE") {
		t.Fatal("raw data leaked into structured result")
	}
}

func TestMCPGitReleaseComparison(t *testing.T) {
	a, r := releaseFixture(t)
	commit := strings.Repeat("a", 40)
	blob := strings.Repeat("b", 40)
	r.Git = &GitSource{Binary: testHostPath(t, "git"), Repository: testHostPath(t, "repo"), Chart: "charts/demo", AllowedCommits: []string{commit}}
	a.run = func(_ context.Context, exe string, args, _ []string) ([]byte, int, error) {
		switch exe {
		case r.Git.Binary:
			if strings.Contains(strings.Join(args, " "), "ls-tree") {
				return []byte("100644 blob " + blob + "\tcharts/demo/Chart.yaml\x00"), 0, nil
			}
			if args[len(args)-1] == commit {
				return []byte("commit\n"), 0, nil
			}
			return []byte("name: committed-chart\n"), 0, nil
		}
		t.Fatal("unexpected process invocation")
		return nil, 0, nil
	}
	a.worker = func(_ context.Context, mode string, req sdkWorkerRequest, _ string) ([]byte, error) {
		if mode == "read" {
			return json.Marshal(deployedSnapshot{Revision: 7, Manifest: []byte{}})
		}
		if string(req.Diff.Candidate["Chart.yaml"]) != "name: committed-chart\n" {
			t.Fatal("incorrect Git chart snapshot")
		}
		return []byte(`{"changed":true,"added":1,"modified":0,"removed":0,"resources":[{"index":1,"kind":"Deployment","action":"add","fields":[],"fields_omitted":true}],"diff":"native diff"}`), nil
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
	response, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "helm_diff", Arguments: map[string]any{"target": "demo", "source": "git", "commit": commit}})
	if err != nil || response.IsError || response.StructuredContent == nil {
		t.Fatalf("unexpected MCP response: %+v %v", response, err)
	}
	text := response.Content[0].(*mcp.TextContent).Text
	if text != "native diff" {
		t.Fatalf("missing release result: %s", text)
	}
	structured, err := json.Marshal(response.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var result Summary
	if err := json.Unmarshal(structured, &result); err != nil {
		t.Fatal(err)
	}
	if result.ReleaseRevision != 7 || result.Added != 1 || result.DiffText != "" {
		t.Fatalf("missing release metadata: %+v", result)
	}
	response, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "helm_diff", Arguments: map[string]any{"target": "demo", "source": "git", "commit": strings.Repeat("c", 40)}})
	if err != nil || !response.IsError {
		t.Fatal("MCP accepted an unauthorized commit")
	}
}
