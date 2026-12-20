#!/usr/bin/env bash
set -euo pipefail

if [[ ${1-} == --check-title && $# == 2 ]]; then
  if [[ $2 =~ ^[a-z][a-z0-9-]*\([a-z0-9][a-z0-9._/-]*\):\ [^[:space:]].*$ && $2 != *$'\n'* && $2 != *$'\r'* ]]; then
    exit 0
  fi
  printf 'Pull request title must use type(scope): subject\n' >&2
  exit 1
elif (( $# != 0 )); then
  exit 2
fi

full=false
pages=false
seen=false
while IFS= read -r -d '' path; do
  seen=true
  case "$path" in
    scripts/install.sh|scripts/install.ps1|.github/workflows/pages.yml) pages=true ;;
  esac
  case "$path" in
    AGENTS.md|README.md|CONTRIBUTING.md|SECURITY.md|docs/*.md)
      ;;
    .github/ISSUE_TEMPLATE/*.yml|.github/ISSUE_TEMPLATE/*.yaml)
      name=${path#\.github/ISSUE_TEMPLATE/}
      [[ "$name" != */* ]] || full=true
      ;;
    *)
      full=true
      ;;
  esac
done

[[ "$seen" == true ]] || full=true
printf 'full=%s\n' "$full"
printf 'pages=%s\n' "$pages"
