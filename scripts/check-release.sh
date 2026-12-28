#!/usr/bin/env bash
set -euo pipefail
case "$(go env GOOS)" in
 linux)
   deps="$(ldd dist/voice-tutor-linux-amd64)"
   echo "$deps"
   if grep -E 'libportaudio|not found' <<<"$deps"; then exit 1; fi ;;
 darwin)
   deps="$(otool -L 'dist/Voice Tutor.app/Contents/MacOS/voice-tutor')"
   echo "$deps"
   if grep -E 'portaudio|/opt/homebrew|/usr/local' <<<"$deps"; then exit 1; fi ;;
 windows)
   deps="$(objdump -p dist/voice-tutor-windows-amd64.exe internal/media/winbridge/capture.dll)"
   grep 'DLL Name:' <<<"$deps" || true
   if grep -Ei 'DLL Name:.*(portaudio|libgcc|libstdc\+\+|libwinpthread|vcruntime|msvcp)' <<<"$deps"; then exit 1; fi ;;
 *) exit 1 ;;
esac
