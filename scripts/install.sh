#!/bin/sh
set -eu

if [ "$#" -ne 1 ]; then
  echo "Usage: sh scripts/install.sh <release-tag>" >&2
  exit 1
fi
tag=$1
case "$tag" in *[!a-zA-Z0-9._-]*|'') echo "Invalid release tag" >&2; exit 1;; esac
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "Unsupported operating system" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) echo "Unsupported architecture" >&2; exit 1 ;;
esac
archive="helm-diff-mcp_${os}_${arch}.tar.gz"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
gh release download "$tag" --repo soulbah/helm-diff-mcp --pattern "$archive" --pattern checksums.txt --dir "$tmp"
expected=$(awk -v file="$archive" '$2 == file { print $1; n++ } END { if (n != 1) exit 1 }' "$tmp/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/$archive" | awk '{print $1}')
else
  actual=$(shasum -a 256 "$tmp/$archive" | awk '{print $1}')
fi
[ "$expected" = "$actual" ] || { echo "Checksum mismatch" >&2; exit 1; }
tar -xOzf "$tmp/$archive" helm-diff-mcp > "$tmp/helm-diff-mcp"
mkdir -p "$HOME/.local/bin"
install -m 755 "$tmp/helm-diff-mcp" "$HOME/.local/bin/helm-diff-mcp"
echo "Installed to $HOME/.local/bin/helm-diff-mcp"
