#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"
./scripts/build-portaudio.sh
prefix="$root/.build/portaudio/install"
export PKG_CONFIG_PATH="$prefix/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
if command -v cygpath >/dev/null 2>&1; then
  export PKG_CONFIG_PATH="$(cygpath -m "$prefix")/lib/pkgconfig"
fi
export CGO_ENABLED=1
os="$(go env GOOS)"
arch="$(go env GOARCH)"
version="${VERSION:-0.1.0}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "VERSION must be a numeric x.y.z" >&2; exit 1; }
mkdir -p dist
ldflags="-s -w -X github.com/vncsna/open-voice-tutor/internal/version.Version=$version"
tags=portaudio_default
case "$os" in
 linux)
   [[ "$arch" == amd64 ]] || { echo "Unsupported Linux architecture" >&2; exit 1; }
   go build -mod=readonly -trimpath -tags "$tags" -ldflags "$ldflags" -o "dist/voice-tutor-linux-$arch" . ;;
 windows)
   [[ "$arch" == amd64 ]] || { echo "Unsupported Windows architecture" >&2; exit 1; }
   [[ -f internal/media/winbridge/capture.dll ]] || { echo "Run build-windows-bridge.ps1 first" >&2; exit 1; }
   tags="$tags,winbridge"
   go build -mod=readonly -trimpath -tags "$tags" -ldflags "$ldflags -extldflags=-static" -o "dist/voice-tutor-windows-$arch.exe" . ;;
 darwin)
   [[ "$arch" == amd64 || "$arch" == arm64 ]] || { echo "Unsupported macOS architecture" >&2; exit 1; }
   export MACOSX_DEPLOYMENT_TARGET=14.0
   app="dist/Voice Tutor.app"
   mkdir -p "$app/Contents/MacOS"
   go build -mod=readonly -trimpath -tags "$tags" -ldflags "$ldflags" -o "$app/Contents/MacOS/voice-tutor" .
   sed "s/@VERSION@/$version/g" packaging/macos/Info.plist > "$app/Contents/Info.plist"
   ditto -c -k --sequesterRsrc --keepParent "$app" "dist/voice-tutor-macos-$arch-unsigned.zip" ;;
 *) echo "Unsupported platform: $os" >&2; exit 1 ;;
esac
cp .build/portaudio/src/LICENSE.txt dist/PortAudio-LICENSE.txt

GOCACHE="${GOCACHE:-$(go env GOCACHE)}" go run ./scripts/licenses -tags "$tags" -out "dist/voice-tutor-$os-$arch-NOTICES.txt"
