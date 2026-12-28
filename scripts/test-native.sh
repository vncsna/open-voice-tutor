#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"
prefix="$root/.build/portaudio/install"
if command -v cygpath >/dev/null 2>&1; then prefix="$(cygpath -m "$prefix")"; fi
export PKG_CONFIG_PATH="$prefix/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
export CGO_ENABLED=1
tags=portaudio_default
if [[ "$(go env GOOS)" == windows ]]; then tags="$tags,winbridge"; fi
go test -mod=readonly -tags "$tags" ./...
go vet -mod=readonly -tags "$tags" ./...
