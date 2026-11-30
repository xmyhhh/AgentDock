#!/usr/bin/env sh
# Build AgentDock for every release target and write checksums.
set -eu

OUT=${OUT_DIR:-dist}
mkdir -p "$OUT"

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  os=${target%/*}
  arch=${target#*/}
  name="agentdock_${os}_${arch}"
  [ "$os" = windows ] && name="$name.exe"
  printf 'building %s\n' "$name"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch \
    go build -trimpath -ldflags '-s -w' -o "$OUT/$name" ./cmd/agentdock
done

cd "$OUT"
if command -v sha256sum >/dev/null 2>&1; then
  sum_cmd="sha256sum"
else
  sum_cmd="shasum -a 256"
fi
: >SHA256SUMS
for file in agentdock_*; do
  $sum_cmd "$file" >>SHA256SUMS
done
printf 'checksums written to %s/SHA256SUMS\n' "$OUT"
