#!/usr/bin/env bash
set -euo pipefail

SRC_DIR="${1:-/opt/relay/client-src}"
OUT_DIR="${2:-/opt/relay/downloads}"
SERVER_URL="${3:-https://relay.example.com}"

mkdir -p "$OUT_DIR"

echo "Building relay CLI binaries for all platforms (default server: $SERVER_URL)..."
docker run --rm \
  -v "$SRC_DIR":/src:ro \
  -v "$OUT_DIR":/out \
  -w /src \
  golang:1.24-alpine sh -c '
    set -eu
    mkdir -p /tmp/build && cp -r /src/* /tmp/build/ && cd /tmp/build
    sed -i "s|https://relay.example.com|'"$SERVER_URL"'|g" main.go
    for target in "windows amd64 relay-windows-amd64.exe" "linux amd64 relay-linux-amd64" "linux arm64 relay-linux-arm64" "darwin amd64 relay-darwin-amd64" "darwin arm64 relay-darwin-arm64"; do
      set -- $target
      echo "  -> $1/$2 ($3)"
      CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags="-s -w" -o "/out/$3" .
    done
  '

ls -lh "$OUT_DIR"/relay-*
