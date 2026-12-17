#!/usr/bin/env bash
set -euo pipefail

check() {
  local expected=$1
  local expected_pages=$2
  shift 2
  local actual
  if (($#)); then
    actual=$(printf '%s\0' "$@" | bash scripts/classify-ci.sh)
  else
    actual=$(bash scripts/classify-ci.sh </dev/null)
  fi
  [[ "$actual" == "$(printf 'full=%s\npages=%s' "$expected" "$expected_pages")" ]] || {
    printf 'Expected full=%s pages=%s, got %s\n' "$expected" "$expected_pages" "$actual" >&2
    return 1
  }
}

check false false README.md docs/setup.md .github/ISSUE_TEMPLATE/bug.yml
check false false .github/ISSUE_TEMPLATE/config.yml
check true false README.md cmd/helm-diff-mcp/main.go
check true false .github/workflows/ci.yml
check true true scripts/install.sh
check true true scripts/install.ps1
check true true .github/workflows/pages.yml
check true false scripts/classify-ci.sh
check true false .github/ISSUE_TEMPLATE/nested/bug.yml
check true false docs/setup.sh
check true false unknown.md
check true false
