#!/usr/bin/env sh
# Install a prebuilt AgentDock binary from GitHub Releases.
#
#   curl -fsSL https://raw.githubusercontent.com/xmyhhh/AgentDock/main/install.sh | sh
#
# Optional environment variables:
#   AGENTDOCK_VERSION      release tag to install (default: latest)
#   AGENTDOCK_INSTALL_DIR  install directory (default: ~/.local/bin)
set -eu

REPO="xmyhhh/AgentDock"

say() { printf '%s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

os=$(uname -s)
case "$os" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) die "unsupported OS: $os (Windows users: use install.ps1)" ;;
esac

arch=$(uname -m)
case "$arch" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) die "unsupported architecture: $arch" ;;
esac

version=${AGENTDOCK_VERSION:-}
if [ -z "$version" ]; then
  version=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" |
    sed -nE 's/.*"tag_name": *"([^"]+)".*/\1/p' | head -n 1)
  [ -n "$version" ] || die "no published release found; set AGENTDOCK_VERSION"
fi

asset="agentdock_${os}_${arch}"
url="https://github.com/$REPO/releases/download/$version/$asset"
dir=${AGENTDOCK_INSTALL_DIR:-$HOME/.local/bin}
mkdir -p "$dir"

tmp=$(mktemp 2>/dev/null || mktemp -t agentdock)
trap 'rm -f "$tmp"' EXIT

say "downloading $asset ($version)"
curl -fsSL "$url" -o "$tmp" || die "download failed: $url"

sum_cmd=""
if command -v sha256sum >/dev/null 2>&1; then
  sum_cmd="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  sum_cmd="shasum -a 256"
fi
if [ -n "$sum_cmd" ]; then
  sums=$(curl -fsSL "https://github.com/$REPO/releases/download/$version/SHA256SUMS" 2>/dev/null || true)
  if [ -n "$sums" ]; then
    expected=$(printf '%s\n' "$sums" | awk -v a="$asset" '$2 == a { print $1 }')
    if [ -n "$expected" ]; then
      actual=$($sum_cmd "$tmp" | awk '{ print $1 }')
      [ "$actual" = "$expected" ] || die "checksum mismatch for $asset"
      say "checksum ok"
    fi
  fi
fi

chmod +x "$tmp"
mv "$tmp" "$dir/agentdock"
trap - EXIT
if [ "$os" = darwin ]; then
  xattr -d com.apple.quarantine "$dir/agentdock" 2>/dev/null || true
fi

say "installed: $dir/agentdock"
say ""
say 'OpenCode MCP config (opencode.json / V1):'
say '  "agentdock": { "type": "local", "command": ["'"$dir"'/agentdock"], "enabled": true }'
say ""
say "If $dir is not on PATH, add it to your shell profile:"
say "  export PATH=\"$dir:\$PATH\""
