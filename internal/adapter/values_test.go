package adapter

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestLocalValuesAreOrderedAndPrivate(t *testing.T) {
	a, _, candidate := fixture(t)
	external := t.TempDir()
	for _, file := range []string{"common.yaml", "staging.yaml"} {
		dir := candidate
		if file == "staging.yaml" {
			dir = external
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("secret: PRIVATE\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	target := a.config.Targets["demo"]
	target.Values = []string{filepath.Join(candidate, "common.yaml"), filepath.Join(external, "staging.yaml")}
	a.config.Targets["demo"] = target
	a.worker = func(_ context.Context, mode string, req sdkWorkerRequest, _ string) ([]byte, error) {
		if mode != "diff" || !reflect.DeepEqual(req.Diff.Values, [][]byte{[]byte("secret: PRIVATE\n"), []byte("secret: PRIVATE\n")}) {
			t.Fatal("incorrect values")
		}
		return []byte(`{"changed":true,"added":0,"modified":1,"removed":0,"resources":[{"index":1,"kind":"Deployment","action":"modify","fields":[],"fields_omitted":true}]}`), nil
	}
	result, err := a.Compare(context.Background(), "demo")
	data, _ := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "PRIVATE") || result.Modified != 1 {
		t.Fatalf("unexpected result: %s %v", data, err)
	}
}

func TestGitValuesRejectOtherRepositories(t *testing.T) {
	a, r := releaseFixture(t)
	commit := strings.Repeat("a", 40)
	r.Git = &GitSource{Binary: testHostPath(t, "git"), Repository: testHostPath(t, "repo"), Chart: "charts/demo", AllowedCommits: []string{commit}}
	a.run = func(context.Context, string, []string, []string) ([]byte, int, error) {
		t.Fatal("must not read a values file outside the repository")
		return nil, 0, nil
	}
	if _, err := a.commitValues(context.Background(), r.Git, commit, []string{testHostPath(t, "values.yaml")}, t.TempDir()); err == nil {
		t.Fatal("accepted values outside the Git repository")
	}
}

func TestValuesRejectInvalidOrMissingFiles(t *testing.T) {
	for _, name := range []string{"../secret", "/private/../file", "dir/../private", ".", `a\b`, ""} {
		if validSandboxValues([]string{name}) {
			t.Fatalf("invalid path accepted: %q", name)
		}
	}
	a, _, candidate := fixture(t)
	target := a.config.Targets["demo"]
	target.Values = []string{filepath.Join(candidate, "missing.yaml")}
	a.config.Targets["demo"] = target
	a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
		return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]}`), nil
	}
	if _, err := a.Compare(context.Background(), "demo"); err == nil || !strings.Contains(err.Error(), "values file") {
		t.Fatalf("missing values not reported: %v", err)
	}
	external := filepath.Join(t.TempDir(), "private.yaml")
	if err := os.WriteFile(external, []byte("secret: synthetic\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(candidate, "missing.yaml")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
	} else if _, err := a.Compare(context.Background(), "demo"); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestGitValuesComeFromAuthorizedCommit(t *testing.T) {
	a, r := releaseFixture(t)
	commit := strings.Repeat("a", 40)
	chartBlob, valueBlob := strings.Repeat("b", 40), strings.Repeat("c", 40)
	r.Git = &GitSource{Binary: testHostPath(t, "git"), Repository: testHostPath(t, "repo"), Chart: "charts/demo", AllowedCommits: []string{commit}}
	target := a.config.Targets["demo"]
	target.Values = []string{filepath.Join(r.Git.Repository, "config", "staging.yaml")}
	a.config.Targets["demo"] = target
	a.run = func(_ context.Context, exe string, args, _ []string) ([]byte, int, error) {
		if exe == r.Git.Binary {
			if strings.Contains(strings.Join(args, " "), "ls-tree") {
				if !strings.Contains(strings.Join(args, " "), commit) {
					t.Fatal("tree read from a different commit")
				}
				if args[len(args)-1] == "config/staging.yaml" {
					return []byte("100644 blob " + valueBlob + "\tconfig/staging.yaml\x00"), 0, nil
				}
				return []byte("100644 blob " + chartBlob + "\tcharts/demo/Chart.yaml\x00"), 0, nil
			}
			switch args[len(args)-1] {
			case commit:
				return []byte("commit\n"), 0, nil
			case chartBlob:
				return []byte("name: demo\n"), 0, nil
			case valueBlob:
				return []byte("secret: COMMITTED\n"), 0, nil
			}
		}
		t.Fatal("unexpected invocation")
		return nil, 0, nil
	}
	a.worker = func(_ context.Context, mode string, req sdkWorkerRequest, _ string) ([]byte, error) {
		if mode == "read" {
			return json.Marshal(deployedSnapshot{Revision: 1, Manifest: []byte{}})
		}
		if !reflect.DeepEqual(req.Diff.Values, [][]byte{[]byte("secret: COMMITTED\n")}) {
			t.Fatal("commit values not captured")
		}
		return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]}`), nil
	}
	if _, err := a.compare(context.Background(), "demo", "git", commit); err != nil {
		t.Fatal(err)
	}
}
