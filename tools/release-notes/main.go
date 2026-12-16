package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var (
	versionPattern = regexp.MustCompile(`^v[0-9]{4}\.(1[0-2]|[1-9])(0[1-9]|[12][0-9]|3[01])\.[1-9][0-9]*$`)
	subjectPattern = regexp.MustCompile(`^([a-z]+)(?:\([^)\r\n]+\))?(!)?: (.+)$`)
)

type change struct {
	kind, subject, migration string
}

func parseChange(message string) (change, bool) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(message), "\r\n", "\n"), "\n")
	match := subjectPattern.FindStringSubmatch(lines[0])
	if match == nil {
		return change{}, false
	}
	c := change{kind: match[1], subject: match[3]}
	for i, line := range lines[1:] {
		if strings.HasPrefix(line, "BREAKING CHANGE:") || strings.HasPrefix(line, "BREAKING-CHANGE:") {
			_, detail, _ := strings.Cut(line, ":")
			c.migration = strings.TrimSpace(strings.Join(append([]string{detail}, lines[i+2:]...), "\n"))
			c.kind = "breaking"
			return c, true
		}
	}
	if match[2] == "!" {
		c.kind = "breaking"
	}
	return c, c.kind == "breaking" || c.kind == "feat" || c.kind == "fix"
}

func renderNotes(messages []string, previous, version, head string) string {
	groups := map[string][]change{}
	for _, message := range messages {
		if c, ok := parseChange(message); ok {
			groups[c.kind] = append(groups[c.kind], c)
		}
	}
	var out strings.Builder
	for _, section := range []struct{ kind, title string }{
		{"feat", "Features"}, {"fix", "Bug fixes"}, {"breaking", "Breaking changes"},
	} {
		if len(groups[section.kind]) == 0 {
			continue
		}
		fmt.Fprintf(&out, "## %s\n\n", section.title)
		for _, c := range groups[section.kind] {
			fmt.Fprintf(&out, "- %s\n", c.subject)
			if c.migration != "" {
				for _, line := range strings.Split(c.migration, "\n") {
					fmt.Fprintf(&out, "  %s\n", line)
				}
			}
		}
		out.WriteByte('\n')
	}
	base := "https://github.com/soulbah/helm-diff-mcp/"
	if previous == "" {
		fmt.Fprintf(&out, "**Full changelog:** %scommits/%s\n", base, head)
	} else {
		fmt.Fprintf(&out, "**Full changelog:** %scompare/%s...%s\n", base, previous, version)
	}
	return out.String()
}

func git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func validateNotes(notes string) error {
	lines := strings.Split(strings.ReplaceAll(notes, "\r\n", "\n"), "\n")
	sections := map[string]int{"## Features": 0, "## Bug fixes": 1, "## Breaking changes": 2}
	current, bullets, last := false, 0, -1
	changelog := regexp.MustCompile(`^\*\*Full changelog:\*\* https://github\.com/soulbah/helm-diff-mcp/(compare/v[0-9.]+\.\.\.v[0-9.]+|commits/[0-9a-f]{40,64})$`)
	foundLink := false
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if foundLink {
			return errors.New("release notes contain text after the changelog")
		}
		if order, ok := sections[line]; ok {
			if order <= last || current && bullets == 0 {
				return errors.New("invalid or empty release notes section")
			}
			current, bullets, last = true, 0, order
			continue
		}
		if changelog.MatchString(line) {
			if current && bullets == 0 {
				return errors.New("empty release notes section")
			}
			foundLink = true
			continue
		}
		if !current {
			return errors.New("unexpected release notes content")
		}
		if strings.HasPrefix(line, "- ") && strings.TrimSpace(strings.TrimPrefix(line, "- ")) != "" {
			bullets++
		} else if !strings.HasPrefix(line, "  ") || bullets == 0 {
			return errors.New("invalid release notes entry")
		}
	}
	if !foundLink {
		return errors.New("release notes must include the full changelog")
	}
	return nil
}

func run(args []string) error {
	if len(args) == 2 && args[0] == "--check" {
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		return validateNotes(string(data))
	}
	if len(args) != 1 || !versionPattern.MatchString(args[0]) {
		return errors.New("usage: release-notes vYYYY.MDD.N | --check FILE")
	}
	version := args[0]
	tags, err := git("for-each-ref", "--merged=HEAD", "--sort=-version:refname", "--format=%(refname:strip=2)", "refs/tags/v*")
	if err != nil {
		return err
	}
	previous := ""
	for _, tag := range strings.Split(tags, "\n") {
		if tag != version && versionPattern.MatchString(tag) {
			previous = tag
			break
		}
	}
	head, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	revision := "HEAD"
	if previous != "" {
		revision = previous + "..HEAD"
	}
	log, err := git("log", "--format=%B%x00", revision)
	if err != nil {
		return err
	}
	fmt.Print(renderNotes(strings.Split(log, "\x00"), previous, version, strings.TrimSpace(head)))
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
