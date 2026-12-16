package main

import (
	"strings"
	"testing"
)

func TestReleaseNotes(t *testing.T) {
	result := renderNotes([]string{
		"feat(mcp): add a comparison",
		"fix: reject invalid input",
		"refactor(api)!: change response\n\nBREAKING CHANGE: use the new field\nand update clients",
		"docs: update guide",
	}, "v2026.1216.1", "v2026.1217.1", "abc")
	for _, want := range []string{
		"## Features\n\n- add a comparison",
		"## Bug fixes\n\n- reject invalid input",
		"## Breaking changes\n\n- change response\n  use the new field\n  and update clients",
		"https://github.com/soulbah/helm-diff-mcp/compare/v2026.1216.1...v2026.1217.1",
	} {
		if !strings.Contains(result, want) {
			t.Errorf("missing %q in %q", want, result)
		}
	}
	if strings.Contains(result, "update guide") {
		t.Fatal("documentation change included")
	}
}

func TestReleaseNotesFirstReleaseAndBreakingMarker(t *testing.T) {
	result := renderNotes([]string{"feat!: change the interface"}, "", "v2026.1217.1", "abc")
	if strings.Contains(result, "## Features") || strings.Contains(result, "## Bug fixes") ||
		!strings.Contains(result, "## Breaking changes\n\n- change the interface") ||
		!strings.Contains(result, "/commits/abc") {
		t.Fatalf("unexpected first release notes: %s", result)
	}
}

func TestValidateNotes(t *testing.T) {
	valid := renderNotes([]string{"fix: correct output"}, "v2026.1216.1", "v2026.1217.1", "abc")
	if err := validateNotes(valid); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		"",
		"## Features\n\n**Full changelog:** https://github.com/soulbah/helm-diff-mcp/commits/0123456789012345678901234567890123456789\n",
		"## Features\n\n- example\n",
		"## Features\n\n- example\n\n**Full changelog:** https://example.com/\n",
	} {
		if validateNotes(invalid) == nil {
			t.Fatalf("invalid notes accepted: %q", invalid)
		}
	}
}
