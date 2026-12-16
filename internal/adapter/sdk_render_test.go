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
	"time"
)

func TestSDKRenderingHonorsValuesIgnoreAndUpgrade(t *testing.T) {
	files := sdkChart{
		"Chart.yaml":                []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"),
		"values.yaml":               []byte("replicas: 1\n"),
		".helmignore":               []byte("templates/ignored.yaml\n"),
		"templates/ignored.yaml":    []byte("{{ fail \"ignored\" }}"),
		"templates/deployment.yaml": []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: checkout\nspec:\n  replicas: {{ .Values.replicas }}\n  paused: {{ .Release.IsUpgrade }}\n"),
	}
	rendered, err := renderSDK(context.Background(), files, [][]byte{[]byte("replicas: 2"), []byte("replicas: 3")}, sdkRequest{Name: "checkout", Namespace: "default", Upgrade: true, Revision: 8})
	if err != nil || !strings.Contains(string(rendered), "replicas: 3") || !strings.Contains(string(rendered), "paused: true") {
		t.Fatalf("unexpected render: %s %v", rendered, err)
	}
}

func TestSDKRenderHasNoKubernetesClientOrDNS(t *testing.T) {
	files := sdkChart{
		"Chart.yaml":          []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"),
		"templates/test.yaml": []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: safe\ndata:\n  lookup: \"{{ len (lookup \"v1\" \"Secret\" \"default\" \"private\") }}\"\n  dns: \"{{ getHostByName \"example.invalid\" }}\"\n"),
	}
	output, err := renderSDK(context.Background(), files, nil, sdkRequest{Name: "release"})
	if err != nil || !strings.Contains(string(output), `lookup: "0"`) || !strings.Contains(string(output), `dns: ""`) {
		t.Fatalf("unexpected offline render: %s %v", output, err)
	}
}

func TestSDKRenderAllowsLocalSchemaReferences(t *testing.T) {
	files := sdkChart{
		"Chart.yaml":          []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"),
		"values.schema.json":  []byte(`{"$ref":"#/definitions/values","definitions":{"values":{"type":"object","properties":{"replicas":{"type":"integer"}}}}}`),
		"values.yaml":         []byte("replicas: 2\n"),
		"templates/test.yaml": []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: safe\n"),
	}
	if _, err := renderSDK(context.Background(), files, nil, sdkRequest{Name: "release"}); err != nil {
		t.Fatalf("same-document schema reference was rejected: %v", err)
	}
}

func TestSDKRenderRejectsExternalSchemaReferences(t *testing.T) {
	external := filepath.Join(t.TempDir(), "external.json")
	const marker = "synthetic external schema"
	if err := os.WriteFile(external, []byte(`{"type":"object","description":"`+marker+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	fileReference, err := json.Marshal(map[string]string{"$ref": "file://" + filepath.ToSlash(external)})
	if err != nil {
		t.Fatal(err)
	}
	for name, schema := range map[string][]byte{
		"file": fileReference,
		"http": []byte(`{"properties":{"nested":{"$ref":"https://example.invalid/schema.json"}}}`),
		"urn":  []byte(`{"$ref":"urn:example:private"}`),
	} {
		t.Run(name, func(t *testing.T) {
			files := sdkChart{
				"Chart.yaml":         []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"),
				"values.schema.json": schema,
			}
			if _, err := renderSDK(context.Background(), files, nil, sdkRequest{Name: "release"}); err == nil ||
				strings.Contains(err.Error(), marker) {
				t.Fatalf("external schema reference was accepted or leaked: %v", err)
			}
		})
	}
}

func TestSDKRenderDependencyAndIgnore(t *testing.T) {
	files := sdkChart{
		"Chart.yaml":                    []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\ndependencies:\n  - name: child\n    version: 1.0.0\n    repository: file://charts/child\n"),
		".helmignore":                   []byte("templates/ignored.yaml\n"),
		"templates/ignored.yaml":        []byte("{{ this is invalid"),
		"charts/child/Chart.yaml":       []byte("apiVersion: v2\nname: child\nversion: 1.0.0\n"),
		"charts/child/templates/x.yaml": []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: child\n"),
	}
	output, err := renderSDK(context.Background(), files, nil, sdkRequest{Name: "release"})
	if err != nil || !strings.Contains(string(output), "name: child") {
		t.Fatalf("dependency render failed: %s %v", output, err)
	}
	files["charts/child/values.schema.json"] = []byte(`{"$ref":"urn:example:private"}`)
	if _, err := renderSDK(context.Background(), files, nil, sdkRequest{Name: "release"}); err == nil {
		t.Fatal("external dependency schema reference was accepted")
	}
	delete(files, "charts/child/values.schema.json")
	delete(files, "charts/child/Chart.yaml")
	if _, err := renderSDK(context.Background(), files, nil, sdkRequest{Name: "release"}); err == nil {
		t.Fatal("missing dependency was accepted")
	}
}

func TestSDKWorkerUsesMinimalDiffProcessBoundary(t *testing.T) {
	a := New(Config{})
	home := t.TempDir()
	var called bool
	a.workerCommand = func(_ context.Context, executable string, args, env []string, input []byte) ([]byte, int, error) {
		called = true
		path := "/usr/bin:/bin"
		if runtime.GOOS == "windows" {
			path = filepath.Dir(executable)
		}
		expectedEnv := processEnvironment(home, path)
		if executable == "" || len(args) != 1 || args[0] != "--internal-diff" ||
			!reflect.DeepEqual(env, expectedEnv) {
			t.Fatal("diff worker did not use the bounded process interface")
		}
		var request sdkWorkerRequest
		if err := json.Unmarshal(input, &request); err != nil || request.Diff == nil || request.Release != nil {
			t.Fatal("diff worker received an invalid or credential-bearing request")
		}
		return []byte(`{"changed":false,"added":0,"modified":0,"removed":0,"resources":[]}`), 0, nil
	}
	if _, err := a.executeSDKWorker(context.Background(), "diff",
		sdkWorkerRequest{Diff: &sdkRequest{Name: "release"}}, home); err != nil || !called {
		t.Fatalf("diff worker was not invoked: %v", err)
	}
}

func TestSDKWorkerCancellationStopsProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	_, _, err := runWorkerCommand(ctx, os.Args[0], []string{"-test.run=^TestSDKWorkerCancellationHelper$"},
		[]string{"HOME=" + t.TempDir(), "SDK_WORKER_CANCEL_TEST=1"}, nil)
	if err == nil || err.Error() != "process cancelled" {
		t.Fatalf("worker process did not stop on cancellation: %v", err)
	}
}

func TestSDKWorkerCancellationHelper(t *testing.T) {
	if os.Getenv("SDK_WORKER_CANCEL_TEST") == "1" {
		time.Sleep(time.Minute)
	}
}

func TestSDKHooksAndCRDs(t *testing.T) {
	files := sdkChart{
		"Chart.yaml":          []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"),
		"crds/ignored.yaml":   []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: crd\n"),
		"templates/hook.yaml": []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: hook\n  annotations:\n    helm.sh/hook: pre-upgrade\n"),
		"templates/test.yaml": []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: test\n  annotations:\n    helm.sh/hook: test\n"),
	}
	result, err := compareSDK(context.Background(), sdkRequest{Candidate: files, Name: "release", Upgrade: true, Revision: 2})
	if err != nil || result.Added != 1 {
		t.Fatalf("unexpected hook or CRD handling: %+v %v", result, err)
	}
}

func TestSDKWorkerFatalStderrIsDiscarded(t *testing.T) {
	request := sdkWorkerRequest{Diff: &sdkRequest{
		Name: "release", BaselineManifest: []byte("PRIVATE: [\n"),
		Candidate: sdkChart{"Chart.yaml": []byte("apiVersion: v2\nname: safe\nversion: 1.0.0\n")},
	}}
	input, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	out, code, err := runCommandInput(context.Background(), os.Args[0], []string{"-test.run=^TestSDKWorkerHelper$"},
		[]string{"HOME=" + t.TempDir(), "SDK_WORKER_TEST=1"}, input)
	if err != nil || code == 0 || strings.Contains(string(out), "PRIVATE") {
		t.Fatalf("fatal worker failure was not contained: %d %v", code, err)
	}
}

func TestSDKWorkerDuplicateManifestIsFailure(t *testing.T) {
	request := sdkWorkerRequest{Diff: &sdkRequest{
		Name: "release",
		Candidate: sdkChart{
			"Chart.yaml":       []byte("apiVersion: v2\nname: safe\nversion: 1.0.0\n"),
			"templates/a.yaml": []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: duplicate\n"),
			"templates/b.yaml": []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: duplicate\n"),
		},
	}}
	input, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := runWorkerCommand(context.Background(), os.Args[0], []string{"-test.run=^TestSDKWorkerHelper$"},
		[]string{"HOME=" + t.TempDir(), "SDK_WORKER_TEST=1"}, input)
	if err == nil || len(out) != 0 {
		t.Fatal("duplicate resource was accepted or worker output was exposed")
	}
}

func TestSDKRejectsIncompleteManifest(t *testing.T) {
	for _, invalid := range []string{
		"data:\n  value: hidden\n",
		"apiVersion: v1\nkind: ConfigMap\nmetadata: {}\n",
		"apiVersion: v1\nkind: List\nitems:\n  - apiVersion: v1\n    kind: ConfigMap\n",
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: first\n--- # another document\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: second\n",
	} {
		if err := validateManifests([]byte(invalid)); err == nil {
			t.Fatal("incomplete or unsupported manifest accepted")
		}
	}
	if err := validateManifests([]byte("# comment only\n---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: valid\n")); err != nil {
		t.Fatal("valid manifest rejected")
	}
	if err := validateManifests([]byte("apiVersion: v1\nkind: List\nitems:\n  - apiVersion: v1\n    kind: ConfigMap\n    metadata:\n      name: valid\n")); err != nil {
		t.Fatal("valid list rejected")
	}
}

func TestSDKWorkerHelper(t *testing.T) {
	if os.Getenv("SDK_WORKER_TEST") != "1" {
		return
	}
	if err := RunSDKWorker("diff"); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestSDKDiffFiltersValues(t *testing.T) {
	files := sdkChart{
		"Chart.yaml":                []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\n"),
		"templates/deployment.yaml": []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: checkout\nspec:\n  replicas: 3\n"),
	}
	old := []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: checkout\nspec:\n  replicas: 1\n")
	result, err := compareSDK(context.Background(), sdkRequest{Candidate: files, BaselineManifest: old, Name: "checkout", Namespace: "default", Upgrade: true, Revision: 2})
	if err != nil || result.Modified != 1 || len(result.Resources) != 1 ||
		!strings.Contains(result.DiffText, "-   replicas: 1") || !strings.Contains(result.DiffText, "+   replicas: 3") {
		t.Fatalf("unexpected diff: %+v %v", result, err)
	}
}

func TestSDKRejectsMissingDependency(t *testing.T) {
	files := sdkChart{"Chart.yaml": []byte("apiVersion: v2\nname: checkout\nversion: 1.0.0\ndependencies:\n  - name: absent\n    version: 1.0.0\n")}
	if _, err := renderSDK(context.Background(), files, nil, sdkRequest{Name: "checkout"}); err == nil {
		t.Fatal("missing dependency accepted")
	}
}
