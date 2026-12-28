#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
build="$root/.build/portaudio"
src="$build/src"
prefix="$build/install"
commit=147dd722548358763a8b649b3e4b41dfffbcfbb6
mkdir -p "$build"
if [[ ! -d "$src/.git" ]]; then
  git init -q "$src"
  git -C "$src" remote add origin https://github.com/PortAudio/portaudio.git
fi
if [[ "$(git -C "$src" rev-parse HEAD 2>/dev/null || true)" != "$commit" ]]; then
  git -C "$src" fetch --depth 1 origin "$commit"
  git -C "$src" checkout --detach FETCH_HEAD
fi
native_prefix="$prefix"
if command -v cygpath >/dev/null 2>&1; then native_prefix="$(cygpath -m "$prefix")"; fi
args=(-DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$native_prefix"
  -DPA_BUILD_STATIC=ON -DPA_BUILD_SHARED=OFF -DPA_BUILD_TESTS=OFF
  -DPA_BUILD_EXAMPLES=OFF -DPA_USE_JACK=OFF)
case "$(go env GOOS)" in
  windows) args+=(-G Ninja -DCMAKE_C_COMPILER=gcc -DPA_USE_ASIO=OFF -DPA_USE_DS=OFF -DPA_USE_WDMKS=OFF -DPA_USE_WASAPI=ON -DPA_USE_WMME=ON) ;;
  darwin) args+=(-DCMAKE_OSX_DEPLOYMENT_TARGET=14.0) ;;
  linux) args+=(-DPA_USE_ALSA=ON) ;;
  *) echo "Unsupported platform" >&2; exit 1 ;;
esac
cmake -S "$src" -B "$build/cmake" "${args[@]}"
cmake --build "$build/cmake" --config Release --parallel
cmake --install "$build/cmake" --config Release
# PortAudio's CMake-generated .pc file omits Windows system libraries.
# Use a local file pointing at the static-only installation.
mkdir -p "$prefix/lib/pkgconfig"
case "$(go env GOOS)" in
  windows) libs="-lole32 -luuid -lwinmm -lm -lpthread" ;;
  darwin) libs="-framework CoreAudio -framework AudioToolbox -framework AudioUnit -framework CoreFoundation -framework CoreServices -lm -lpthread" ;;
  linux) libs="-lasound -lm -lpthread" ;;
esac
cat > "$prefix/lib/pkgconfig/portaudio-2.0.pc" <<PC
prefix=$native_prefix
libdir=\${prefix}/lib
includedir=\${prefix}/include
Name: PortAudio
Description: Static PortAudio v19.7.0
Version: 19.7.0
Libs: -L\${libdir} -lportaudio $libs
Cflags: -I\${includedir}
PC
