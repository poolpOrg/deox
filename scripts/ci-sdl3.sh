#!/usr/bin/env bash
# Build SDL3 from a pinned release into PREFIX, for the games job
# (docs/games.md, step 4): Ubuntu 24.04 does not package SDL3. A PREFIX
# that already holds this version, from the job's cache, is left as it is.
#
#   scripts/ci-sdl3.sh PREFIX
#
# Then CPATH=PREFIX/include, LIBRARY_PATH=PREFIX/lib and
# LD_LIBRARY_PATH=PREFIX/lib let clang, the linker and the programs find
# it. It is built without X11 or Wayland (SDL_UNIX_CONSOLE_BUILD), with
# SDL's offscreen and dummy video drivers: what a runner without a
# screen can use.
set -euo pipefail

if [ "$#" -ne 1 ]; then
	echo "usage: scripts/ci-sdl3.sh PREFIX" >&2
	exit 2
fi
prefix=$1
version=3.4.20
sha256=f3bb06f55bed9557227a700af2ea62e49497ebdf58037732a731a5fb3ef8581f

if [ -f "$prefix/include/SDL3/SDL.h" ] && [ "$(cat "$prefix/sdl3-version" 2> /dev/null)" = "$version" ]; then
	echo "SDL3 $version is in $prefix"
	exit 0
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --retry 4 --max-time 300 -o "$tmp/sdl.tar.gz" \
	"https://github.com/libsdl-org/SDL/releases/download/release-$version/SDL3-$version.tar.gz"
echo "$sha256  $tmp/sdl.tar.gz" | sha256sum -c -
tar -C "$tmp" -xzf "$tmp/sdl.tar.gz"
cmake -S "$tmp/SDL3-$version" -B "$tmp/build" -DCMAKE_BUILD_TYPE=Release \
	-DCMAKE_INSTALL_PREFIX="$prefix" -DSDL_TESTS=OFF -DSDL_EXAMPLES=OFF -DSDL_STATIC=OFF \
	-DSDL_UNIX_CONSOLE_BUILD=ON
cmake --build "$tmp/build" --parallel "$(nproc)"
cmake --install "$tmp/build"
echo "$version" > "$prefix/sdl3-version"
echo "built SDL3 $version into $prefix"
