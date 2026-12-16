package adapter

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitReaderUsesAuthorizedCommitFromIsolatedLocalRepository(t *testing.T) {
	binary, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("git is required for the local plumbing test")
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		t.Fatal("cannot resolve git executable")
	}

	root := t.TempDir()
	home := filepath.Join(root, "home")
	repository := filepath.Join(root, "synthetic.git")
	template := filepath.Join(root, "empty-template")
	hooks := filepath.Join(home, "hooks")
	globalConfig := filepath.Join(home, "gitconfig")
	for _, directory := range []string{home, template} {
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal("cannot create isolated Git test directory")
		}
	}
	if err := os.Mkdir(hooks, 0700); err != nil {
		t.Fatal("cannot create isolated Git hooks directory")
	}
	if err := os.WriteFile(globalConfig, nil, 0600); err != nil {
		t.Fatal("cannot create isolated Git config")
	}
	gitEnv := append(processEnvironment(home, filepath.Dir(binary)),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+globalConfig,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_ALLOW_PROTOCOL=none",
		"GIT_AUTHOR_NAME=Synthetic Fixture",
		"GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_AUTHOR_DATE=@946684800 +0000",
		"GIT_COMMITTER_NAME=Synthetic Fixture",
		"GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_DATE=@946684800 +0000",
	)
	git := func(args []string, input string) string {
		t.Helper()
		command := exec.Command(binary, append([]string{"-c", "core.hooksPath=" + hooks}, args...)...)
		command.Dir = home
		command.Env = gitEnv
		command.Stdin = strings.NewReader(input)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("local Git plumbing command failed: %v", err)
		}
		return strings.TrimSpace(string(output))
	}

	git([]string{"init", "--bare", "--quiet", "--template=" + template, repository}, "")
	gitDir := "--git-dir=" + repository
	chartBlob := git([]string{gitDir, "hash-object", "-w", "--stdin"}, "apiVersion: v2\nname: synthetic\nversion: 1.0.0\n")
	valuesBlob := git([]string{gitDir, "hash-object", "-w", "--stdin"}, "replicas: 2\n")
	templateBlob := git([]string{gitDir, "hash-object", "-w", "--stdin"}, "apiVersion: v1\nkind: ConfigMap\n")
	templatesTree := git([]string{gitDir, "mktree"}, fmt.Sprintf("100644 blob %s\tresource.yaml\n", templateBlob))
	chartTree := git([]string{gitDir, "mktree"}, fmt.Sprintf(
		"100644 blob %s\tChart.yaml\n100644 blob %s\tvalues.yaml\n040000 tree %s\ttemplates\n",
		chartBlob, valuesBlob, templatesTree))
	chartsTree := git([]string{gitDir, "mktree"}, fmt.Sprintf("040000 tree %s\tdemo\n", chartTree))
	rootTree := git([]string{gitDir, "mktree"}, fmt.Sprintf("040000 tree %s\tcharts\n", chartsTree))
	commit := git([]string{gitDir, "commit-tree", rootTree, "-m", "synthetic chart fixture"}, "")
	if !fullCommit.MatchString(commit) {
		t.Fatal("local plumbing did not create a full commit ID")
	}

	source := &GitSource{
		Binary:         "git",
		Repository:     repository,
		Chart:          "charts/demo",
		AllowedCommits: []string{commit},
	}
	adapter := New(Config{})
	var calls int
	adapter.run = func(ctx context.Context, executable string, args, env []string) ([]byte, int, error) {
		if executable != binary ||
			envValue(env, "HOME") != home ||
			envValue(env, "GIT_CONFIG_NOSYSTEM") != "1" ||
			envValue(env, "GIT_CONFIG_GLOBAL") != globalConfig ||
			envValue(env, "GIT_TERMINAL_PROMPT") != "0" ||
			envValue(env, "GIT_NO_REPLACE_OBJECTS") != "1" ||
			envValue(env, "GIT_NO_LAZY_FETCH") != "1" ||
			envValue(env, "GIT_ALLOW_PROTOCOL") != "none" ||
			!strings.Contains(strings.Join(args, " "), "core.hooksPath="+hooks) {
			t.Fatal("Git reader did not isolate its invocation")
		}
		for _, arg := range args {
			switch arg {
			case "fetch", "pull", "push", "clone":
				t.Fatal("Git reader attempted a network-capable command")
			}
		}
		calls++
		isolatedEnv := append(append([]string(nil), env...), "GIT_ALLOW_PROTOCOL=none")
		return runCommand(ctx, executable, args, isolatedEnv)
	}

	unauthorized := strings.Repeat("f", 40)
	if unauthorized == commit {
		unauthorized = strings.Repeat("e", 40)
	}
	if _, err := adapter.snapshotCommit(context.Background(), source, unauthorized, home); err == nil {
		t.Fatal("Git reader accepted an unauthorized commit")
	}
	if _, err := adapter.commitValues(context.Background(), source, unauthorized,
		[]string{filepath.Join(repository, "charts/demo/values.yaml")}, home); err == nil {
		t.Fatal("Git values reader accepted an unauthorized commit")
	}
	if calls != 0 {
		t.Fatal("unauthorized commit caused Git to be invoked")
	}

	snapshot, err := adapter.snapshotCommit(context.Background(), source, commit, home)
	if err != nil {
		t.Fatalf("authorized local commit was rejected: %v", err)
	}
	for name, want := range map[string]string{
		"Chart.yaml":              "apiVersion: v2\nname: synthetic\nversion: 1.0.0\n",
		"values.yaml":             "replicas: 2\n",
		"templates/resource.yaml": "apiVersion: v1\nkind: ConfigMap\n",
	} {
		if got := snapshot[name]; string(got) != want {
			t.Fatalf("authorized commit snapshot mismatch for %s", name)
		}
	}
	values, err := adapter.commitValues(context.Background(), source, commit,
		[]string{filepath.Join(repository, "charts/demo/values.yaml")}, home)
	if err != nil || len(values) != 1 || string(values[0]) != "replicas: 2\n" {
		t.Fatal("authorized Git values were not read from the synthetic commit")
	}
	if calls == 0 {
		t.Fatal("authorized commit was not read through Git")
	}
}
