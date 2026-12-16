package adapter

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var fullCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func allowedCommit(g *GitSource, commit string) bool {
	if g == nil || !fullCommit.MatchString(commit) {
		return false
	}
	for _, allowed := range g.AllowedCommits {
		if commit == allowed {
			return true
		}
	}
	return false
}

func gitInvocation(g *GitSource, tmp string) (string, []string, []string, error) {
	binary := g.Binary
	if binary == "" || binary == "git" {
		var err error
		binary, err = exec.LookPath("git")
		if err != nil {
			return "", nil, nil, errors.New("Git executable is unavailable")
		}
	} else if !filepath.IsAbs(binary) {
		return "", nil, nil, errors.New("invalid Git executable")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		return "", nil, nil, errors.New("invalid Git executable")
	}
	globalConfig := filepath.Join(tmp, "gitconfig")
	hooksPath := filepath.Join(tmp, "hooks")
	if err := os.WriteFile(globalConfig, nil, 0600); err != nil {
		return "", nil, nil, errors.New("cannot isolate Git configuration")
	}
	if err := os.MkdirAll(hooksPath, 0700); err != nil {
		return "", nil, nil, errors.New("cannot isolate Git hooks")
	}
	env := append(processEnvironment(tmp, filepath.Dir(binary)),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+globalConfig,
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=none",
		"GIT_TERMINAL_PROMPT=0",
	)
	common := []string{"-C", g.Repository, "-c", "core.hooksPath=" + hooksPath, "--no-replace-objects"}
	return binary, env, common, nil
}

func (a *Adapter) commitValues(ctx context.Context, g *GitSource, commit string, values []string, tmp string) ([][]byte, error) {
	if !allowedCommit(g, commit) || !validHostValues(values) {
		return nil, errors.New("invalid commit values configuration")
	}
	binary, env, common, err := gitInvocation(g, tmp)
	if err != nil {
		return nil, err
	}
	run := func(args ...string) ([]byte, error) {
		out, code, err := a.run(ctx, binary, append(common, args...), env)
		if err != nil || code != 0 {
			return nil, errors.New("cannot read authorized commit values")
		}
		return out, nil
	}
	var result [][]byte
	var total int64
	for _, file := range values {
		name, err := filepath.Rel(g.Repository, file)
		if err != nil || name == "." || !filepath.IsLocal(name) {
			return nil, errors.New("commit values must be inside the configured repository")
		}
		name = filepath.ToSlash(name)
		tree, err := run("--literal-pathspecs", "ls-tree", "-z", "--full-tree", commit, "--", name)
		if err != nil {
			return nil, err
		}
		parts := strings.SplitN(string(tree), "\t", 2)
		if len(parts) != 2 || parts[1] != name+"\x00" {
			return nil, errors.New("configured commit values file is missing or invalid")
		}
		meta := strings.Fields(parts[0])
		if len(meta) != 3 || (meta[0] != "100644" && meta[0] != "100755") || meta[1] != "blob" || !fullCommit.MatchString(meta[2]) {
			return nil, errors.New("configured commit values file is missing or invalid")
		}
		data, err := run("cat-file", "blob", meta[2])
		if err != nil {
			return nil, err
		}
		total += int64(len(data))
		if total > maxBytes {
			return nil, errors.New("commit values exceed limits")
		}
		result = append(result, data)
	}
	return result, nil
}

func (a *Adapter) snapshotCommit(ctx context.Context, g *GitSource, commit, tmp string) (sdkChart, error) {
	if !allowedCommit(g, commit) {
		return nil, errors.New("commit is not authorized")
	}
	binary, env, common, err := gitInvocation(g, tmp)
	if err != nil {
		return nil, err
	}
	run := func(args ...string) ([]byte, error) {
		out, code, err := a.run(ctx, binary, append(common, args...), env)
		if err != nil || code != 0 {
			return nil, errors.New("cannot read authorized commit")
		}
		return out, nil
	}
	typ, err := run("cat-file", "-t", commit)
	if err != nil || string(typ) != "commit\n" {
		return nil, errors.New("authorized object is not a commit")
	}
	args := []string{"--literal-pathspecs", "ls-tree", "-r", "-z", "--full-tree", commit}
	if g.Chart != "." {
		args = append(args, "--", g.Chart)
	}
	tree, err := run(args...)
	if err != nil {
		return nil, err
	}
	if len(tree) != 0 && tree[len(tree)-1] != 0 {
		return nil, errors.New("invalid commit tree")
	}
	records := strings.Split(string(tree), "\x00")
	count := 0
	directories := make(map[string]bool)
	var size int64
	files := make(sdkChart)
	for _, record := range records {
		if record == "" {
			continue
		}
		count++
		if count > maxFiles {
			return nil, errors.New("commit exceeds snapshot limits")
		}
		parts := strings.SplitN(record, "\t", 2)
		if len(parts) != 2 {
			return nil, errors.New("invalid commit tree")
		}
		meta := strings.Fields(parts[0])
		if len(meta) != 3 || (meta[0] != "100644" && meta[0] != "100755") || meta[1] != "blob" || !fullCommit.MatchString(meta[2]) {
			return nil, errors.New("commit contains unsupported entries")
		}
		name := parts[1]
		if g.Chart != "." {
			prefix := g.Chart + "/"
			if !strings.HasPrefix(name, prefix) {
				return nil, errors.New("invalid commit tree")
			}
			name = strings.TrimPrefix(name, prefix)
		}
		if name == "." || !filepath.IsLocal(name) || path.Clean(name) != name {
			return nil, errors.New("invalid commit tree")
		}
		components := strings.Split(name, "/")
		if len(components)-1 > maxDepth {
			return nil, errors.New("commit exceeds snapshot limits")
		}
		for i := 1; i < len(components); i++ {
			dir := strings.Join(components[:i], "/")
			if !directories[dir] {
				directories[dir] = true
				count++
				if count > maxFiles {
					return nil, errors.New("commit exceeds snapshot limits")
				}
			}
		}
		blob, err := run("cat-file", "blob", meta[2])
		if err != nil {
			return nil, err
		}
		size += int64(len(blob))
		if size > maxBytes {
			return nil, errors.New("commit exceeds snapshot limits")
		}
		files[name] = blob
	}
	if len(tree) == 0 {
		return nil, errors.New("chart not found in authorized commit")
	}
	return files, nil
}
