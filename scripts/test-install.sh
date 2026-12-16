#!/bin/sh
set -eu
root=$(mktemp -d)
trap 'rm -rf "$root"' 0
mkdir -p "$root/mock" "$root/release" "$root/prefix"
printf 'synthetic binary\n' > "$root/helm-diff-mcp"
tar -czf "$root/release/helm-diff-mcp_linux_amd64.tar.gz" -C "$root" helm-diff-mcp
if command -v sha256sum >/dev/null 2>&1; then
  hash=$(sha256sum "$root/release/helm-diff-mcp_linux_amd64.tar.gz" | awk '{print $1}')
else
  hash=$(shasum -a 256 "$root/release/helm-diff-mcp_linux_amd64.tar.gz" | awk '{print $1}')
fi
printf '%s  %s\n' "$hash" helm-diff-mcp_linux_amd64.tar.gz > "$root/release/SHA256SUMS"
cat > "$root/mock/uname" <<'EOF'
#!/bin/sh
case "$1" in -s) echo Linux ;; -m) echo x86_64 ;; *) exit 1 ;; esac
EOF
cat > "$root/mock/curl" <<'EOF'
#!/bin/sh
url=
out=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) out=$2; shift 2 ;;
    --proto|--proto-redir|--max-time|--max-filesize|-w) shift 2 ;;
    https://*) url=$1; shift ;;
    *) shift ;;
  esac
done
case "$url" in
  https://soulbah.github.io/helm-diff-mcp/install.sh) cat "$TEST_INSTALLER" ;;
  https://github.com/soulbah/helm-diff-mcp/releases/latest) printf '%s' 'https://github.com/soulbah/helm-diff-mcp/releases/tag/v2026.1216.1' ;;
  https://github.com/soulbah/helm-diff-mcp/releases/download/v2026.1216.1/SHA256SUMS) cp "$TEST_FIXTURE/SHA256SUMS" "$out" ;;
  https://github.com/soulbah/helm-diff-mcp/releases/download/v2026.1216.1/helm-diff-mcp_linux_amd64.tar.gz) cp "$TEST_FIXTURE/helm-diff-mcp_linux_amd64.tar.gz" "$out" ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$root/mock/curl" "$root/mock/uname"
TEST_INSTALLER=$(pwd)/scripts/install.sh
TEST_FIXTURE=$root/release
TEST_PREFIX=$root/prefix
PATH=$root/mock:$PATH
export TEST_INSTALLER TEST_FIXTURE TEST_PREFIX PATH
curl -fsSL https://soulbah.github.io/helm-diff-mcp/install.sh | sh -s -- --prefix "$TEST_PREFIX"
cmp "$root/helm-diff-mcp" "$root/prefix/bin/helm-diff-mcp"
printf '%064d  %s\n' 0 helm-diff-mcp_linux_amd64.tar.gz > "$root/release/SHA256SUMS"
if sh scripts/install.sh --version v2026.1216.1 --prefix "$TEST_PREFIX"; then
  echo "Installer accepted an invalid checksum" >&2
  exit 1
fi
cmp "$root/helm-diff-mcp" "$root/prefix/bin/helm-diff-mcp"
