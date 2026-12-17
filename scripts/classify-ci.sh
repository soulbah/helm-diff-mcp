#!/usr/bin/env bash
set -euo pipefail

full=false
pages=false
seen=false
while IFS= read -r -d '' path; do
  seen=true
  case "$path" in
    scripts/install.sh|scripts/install.ps1|.github/workflows/pages.yml) pages=true ;;
  esac
  case "$path" in
    README.md|CONTRIBUTING.md|SECURITY.md|docs/*.md)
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
