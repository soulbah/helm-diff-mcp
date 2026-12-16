package adapter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkerMemoryMonitorStopsOnLimitOrReadFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		exceeded bool
		err      error
	}{
		{"exceeded", true, nil},
		{"read failure", false, errors.New("PRIVATE")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ticks := make(chan time.Time, 2)
			ticks <- time.Time{}
			ticks <- time.Time{}
			close(ticks)
			calls, stopped := 0, false
			monitorWorkerMemory(func() (bool, error) {
				calls++
				if calls == 1 {
					return false, nil
				}
				return tc.exceeded, tc.err
			}, ticks, func() { stopped = true })
			if calls != 2 || !stopped {
				t.Fatal("worker monitor failed to stop")
			}
		})
	}
}

func TestCompareRejectsIncompleteOrInconsistentWorkerResults(t *testing.T) {
	for _, output := range []string{
		`{}`,
		`{"changed":false,"resources":[]}`,
		`{"changed":false,"added":0,"modified":0,"removed":0,"resources":null}`,
		`{"changed":false,"added":1,"modified":0,"removed":0,"resources":[]}`,
		`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]} {}`,
		`{"changed":true,"added":0,"modified":1,"removed":0,"resources":[{"index":1,"kind":"Deployment","action":"modify","fields":[]}]}`,
		`{"changed":true,"added":0,"modified":1,"removed":0,"resources":[{"index":1,"kind":"Deployment","action":"modify","fields":[{"field":"PRIVATE","action":"replace"}],"fields_omitted":false}]}`,
	} {
		a, _, _ := fixture(t)
		a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
			return []byte(output), nil
		}
		result, err := a.Compare(context.Background(), "demo")
		if err == nil || result.Changed || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("unsafe or incomplete worker response accepted: %v", err)
		}
	}
}

func TestWorkerLimitExitIsFailure(t *testing.T) {
	a, _, _ := fixture(t)
	a.worker = a.executeSDKWorker
	a.workerCommand = func(context.Context, string, []string, []string, []byte) ([]byte, int, error) {
		return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]}`), -1, nil
	}
	result, err := a.Compare(context.Background(), "demo")
	if err == nil || result.Changed {
		t.Fatal("terminated worker was treated as a successful comparison")
	}
}

func TestReleaseWorkerRejectsIncompleteResult(t *testing.T) {
	for _, output := range []string{
		`{"revision":1}`,
		`{"revision":1,"manifest":null}`,
		`{"revision":1,"manifest":""} {}`,
	} {
		a, release := releaseFixture(t)
		a.worker = func(context.Context, string, sdkWorkerRequest, string) ([]byte, error) {
			return []byte(output), nil
		}
		if _, err := a.readReleaseWorker(context.Background(), release, t.TempDir()); err == nil {
			t.Fatal("incomplete release response accepted")
		}
	}
}

func TestSnapshotRejectsExcessiveDepth(t *testing.T) {
	source := t.TempDir()
	dir := source
	for i := 0; i <= maxDepth; i++ {
		dir = filepath.Join(dir, "d")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := snapshotMemory(context.Background(), source); err == nil {
		t.Fatal("excessively deep chart accepted")
	}
}

func TestSuppressedFieldsStayHidden(t *testing.T) {
	out := []byte(`[{"kind":"Deployment","changeType":"MODIFY","changesSuppressed":true,"changes":[{"path":"spec","field":"replicas","change":"replace"}]}]`)
	got, err := summarize(out, 2)
	if err != nil || len(got.Resources) != 1 || !got.Resources[0].FieldsOmitted || len(got.Resources[0].Fields) != 0 {
		t.Fatalf("suppressed fields exposed: %+v %v", got, err)
	}
}

func TestGitRejectsSpecialEntries(t *testing.T) {
	for _, mode := range []string{"120000", "160000"} {
		t.Run(mode, func(t *testing.T) {
			a, r := releaseFixture(t)
			commit := strings.Repeat("a", 40)
			r.Git = &GitSource{Binary: testHostPath(t, "git"), Repository: testHostPath(t, "repo"), Chart: "chart", AllowedCommits: []string{commit}}
			a.run = func(_ context.Context, _ string, args, _ []string) ([]byte, int, error) {
				if args[len(args)-1] == commit {
					return []byte("commit\n"), 0, nil
				}
				return []byte(mode + " blob " + strings.Repeat("b", 40) + "\tchart/link\x00"), 0, nil
			}
			if _, err := a.snapshotCommit(context.Background(), r.Git, commit, t.TempDir()); err == nil {
				t.Fatal("special Git entry accepted")
			}
		})
	}
}
