package adapter

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"go.yaml.in/yaml/v3"
)

var targetName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

type Target struct {
	Baseline  string         `yaml:"baseline"`
	Candidate string         `yaml:"chart"`
	Values    []string       `yaml:"values"`
	Sandbox   *SandboxSource `yaml:"docker_sandbox"`
	Release   *Release       `yaml:"release"`
}

type SandboxSource struct {
	Binary string `yaml:"binary"`
	Home   string `yaml:"home"`
	Name   string `yaml:"name"`
}

type Release struct {
	Name       string     `yaml:"name"`
	Namespace  string     `yaml:"namespace"`
	Context    string     `yaml:"context"`
	Kubeconfig string     `yaml:"kubeconfig"`
	Git        *GitSource `yaml:"git"`
}

type GitSource struct {
	Binary         string   `yaml:"binary"`
	Repository     string   `yaml:"repository"`
	Chart          string   `yaml:"chart"`
	AllowedCommits []string `yaml:"allowed_commits"`
}

type Config struct {
	TimeoutSecs int               `yaml:"timeout_seconds"`
	Targets     map[string]Target `yaml:"targets"`
}

func LoadConfig(path string) (Config, error) {
	c := Config{TimeoutSecs: 30}
	f, err := os.Open(path)
	if err != nil {
		return c, errors.New("cannot open configuration")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return c, errors.New("invalid configuration")
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		return c, errors.New("invalid configuration")
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return c, errors.New("configuration must contain one document")
	}
	if len(c.Targets) == 0 || c.TimeoutSecs < 1 || c.TimeoutSecs > 120 {
		return c, errors.New("invalid host configuration")
	}
	for name, target := range c.Targets {
		if !targetName.MatchString(name) {
			return c, errors.New("invalid target configuration")
		}
		if target.Sandbox != nil {
			s := target.Sandbox
			if !validSandboxPath(target.Candidate) || !validSandboxValues(target.Values) {
				return c, errors.New("invalid sandbox source configuration")
			}
			if (s.Binary != "" && !filepath.IsAbs(s.Binary)) || (s.Home != "" && !filepath.IsAbs(s.Home)) ||
				!targetName.MatchString(s.Name) {
				return c, errors.New("invalid sandbox source configuration")
			}
		} else if !validHostPath(target.Candidate) || !validHostValues(target.Values) {
			return c, errors.New("invalid target configuration")
		}
		if target.Release == nil {
			if target.Sandbox != nil && !validSandboxPath(target.Baseline) ||
				target.Sandbox == nil && !validHostPath(target.Baseline) {
				return c, errors.New("invalid target configuration")
			}
			continue
		}
		r := target.Release
		if target.Baseline != "" || !targetName.MatchString(r.Name) || !targetName.MatchString(r.Namespace) || r.Context == "" || !validHostPath(r.Kubeconfig) {
			return c, errors.New("invalid release configuration")
		}
		if r.Git == nil {
			continue
		}
		if target.Sandbox != nil {
			return c, errors.New("invalid Git configuration")
		}
		g := r.Git
		if g.Binary == "" {
			g.Binary = "git"
		}
		if g.Binary != "git" && !filepath.IsAbs(g.Binary) || !validHostPath(g.Repository) ||
			!fs.ValidPath(g.Chart) || len(g.AllowedCommits) == 0 {
			return c, errors.New("invalid Git configuration")
		}
		for _, commit := range g.AllowedCommits {
			if !fullCommit.MatchString(commit) {
				return c, errors.New("invalid Git configuration")
			}
		}
	}
	return c, nil
}

func (c Config) timeout() time.Duration { return time.Duration(c.TimeoutSecs) * time.Second }
