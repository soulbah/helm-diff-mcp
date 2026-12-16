#!/bin/sh
set -eu

version=
prefix=${HOME:+$HOME/.local}
while [ "$#" -gt 0 ]; do
  case "$1" in
    --version) [ "$#" -ge 2 ] || exit 1; version=$2; shift 2 ;;
    --prefix) [ "$#" -ge 2 ] || exit 1; prefix=$2; shift 2 ;;
    *) echo "Usage: install.sh [--version TAG] [--prefix DIR]" >&2; exit 1 ;;
  esac
done
[ -n "$prefix" ] || { echo "A prefix is required" >&2; exit 1; }
release=https://github.com/soulbah/helm-diff-mcp/releases
if [ -z "$version" ]; then
  resolved=$(curl -q -fsSLI --proto '=https' --proto-redir '=https' -o /dev/null -w '%{url_effective}' "$release/latest")
  case "$resolved" in
    "$release"/tag/*) version=${resolved#"$release"/tag/} ;;
    *) echo "Unexpected release URL" >&2; exit 1 ;;
  esac
fi
printf '%s\n' "$version" | LC_ALL=C grep -Eq '^v[0-9]{4}\.(1[0-2]|[1-9])(0[1-9]|[12][0-9]|3[01])\.[1-9][0-9]*$' || {
  echo "Invalid release tag" >&2; exit 1;
}
case "$(uname -s)/$(uname -m)" in
  Darwin/arm64|Darwin/aarch64) target=darwin_arm64 ;;
  Darwin/x86_64) target=darwin_amd64 ;;
  Linux/x86_64|Linux/amd64) target=linux_amd64 ;;
  Linux/aarch64|Linux/arm64) target=linux_arm64 ;;
  *) echo "Unsupported platform" >&2; exit 1 ;;
esac
archive="helm-diff-mcp_${target}.tar.gz"
tmp=$(mktemp -d)
binary_tmp=
cleanup() {
  [ -z "$binary_tmp" ] || rm -f "$binary_tmp"
  rm -rf "$tmp"
}
trap cleanup 0
trap 'exit 1' 1 2 15
for asset in SHA256SUMS "$archive"; do
  curl -q -fsSL --proto '=https' --proto-redir '=https' --max-time 120 --max-filesize 134217728 \
    "$release/download/$version/$asset" -o "$tmp/$asset"
done
expected=$(awk -v file="$archive" '$2 == file { n++; hash=$1 } END { if (n != 1 || length(hash) != 64 || hash !~ /^[[:xdigit:]]+$/) exit 1; print tolower(hash) }' "$tmp/SHA256SUMS")
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/$archive" | awk '{print $1}')
else
  actual=$(shasum -a 256 "$tmp/$archive" | awk '{print $1}')
fi
[ "$expected" = "$actual" ] || { echo "Checksum mismatch" >&2; exit 1; }
(ulimit -f 262144 && tar -tzf "$tmp/$archive" > "$tmp/entries")
[ "$(grep -cx 'helm-diff-mcp' "$tmp/entries")" -eq 1 ] || { echo "Invalid archive" >&2; exit 1; }
mkdir -p "$prefix/bin"
binary_tmp=$(mktemp "$prefix/bin/.helm-diff-mcp.XXXXXXXX")
(ulimit -f 262144 && tar -xOzf "$tmp/$archive" helm-diff-mcp > "$binary_tmp")
[ -s "$binary_tmp" ] || { echo "Empty binary" >&2; exit 1; }
chmod 755 "$binary_tmp"
mv -f "$binary_tmp" "$prefix/bin/helm-diff-mcp"
binary_tmp=
echo "Installed to $prefix/bin/helm-diff-mcp"
