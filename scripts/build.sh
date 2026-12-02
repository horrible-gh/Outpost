#!/usr/bin/env bash
# Build the Outpost server for its Raspberry Pi (64-bit Linux) deployment.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

if [[ -d "$root/outpost" ]]; then
  printf '%s\n' 'Cannot replace outpost: the destination is a directory.' >&2
  exit 1
fi
tmp="$(mktemp "$root/.outpost-build.XXXXXX")"
trap 'rm -f -- "$tmp"' EXIT

CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 \
  go build -trimpath -ldflags="-s -w" -o "$tmp" ./cmd/outpost
chmod 0755 "$tmp"
mv -f -- "$tmp" "$root/outpost"
printf 'Built %s (linux/arm64)\n' "$root/outpost"
