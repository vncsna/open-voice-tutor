#!/usr/bin/env bash
set -euo pipefail
# Run on a macOS signing runner with a Developer ID identity and a
# notarytool keychain profile already configured.
: "${MAC_SIGN_IDENTITY:?Set MAC_SIGN_IDENTITY}"
: "${NOTARY_PROFILE:?Set NOTARY_PROFILE}"
arch="${1:?Pass amd64 or arm64}"
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
ditto -x -k "dist/voice-tutor-macos-$arch-unsigned.zip" "$work"
app="$work/Voice Tutor.app"
codesign --force --options runtime --timestamp --entitlements packaging/macos/entitlements.plist --sign "$MAC_SIGN_IDENTITY" "$app"
codesign --verify --deep --strict "$app"
ditto -c -k --sequesterRsrc --keepParent "$app" "$work/notarize.zip"
xcrun notarytool submit "$work/notarize.zip" --keychain-profile "$NOTARY_PROFILE" --wait
xcrun stapler staple "$app"
ditto -c -k --sequesterRsrc --keepParent "$app" "dist/voice-tutor-macos-$arch.zip"
