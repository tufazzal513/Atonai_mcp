#!/bin/sh
set -eu
# Build this binary inside Ubuntu 22.04 (glibc 2.35) for BotKeep's older
# glibc-based runtime. Building on Ubuntu 24.04+ can require GLIBC_2.38+.
export CGO_ENABLED=1
export GOOS=linux
: "${GOARCH:=amd64}"
export GOARCH
if [ "$(uname -m)" != "x86_64" ] && [ "$GOARCH" = "amd64" ]; then
  echo "Use an x86_64 Ubuntu 22.04 build environment for amd64." >&2
  exit 1
fi
# SQLite C library headers and compiler must be available in the build environment.
go test ./...
go build -trimpath -ldflags='-s -w' -o "atonai_mcp-linux-${GOARCH}" .
chmod +x "atonai_mcp-linux-${GOARCH}"
