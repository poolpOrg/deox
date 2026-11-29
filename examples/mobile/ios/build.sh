#!/usr/bin/env bash
# The iOS app (docs/mobile.md, step 6), on a Mac with Xcode:
#
#   examples/mobile/ios/build.sh DEOX          the library, the xcframework, the app for a device
#   examples/mobile/ios/build.sh DEOX test     and the app's XCTest in the booted simulator
#
# DEOX is the driver. The library is examples/mobile/greet, built as a
# static archive for ios/arm64 and iossimulator/arm64; each archive's
# header goes beside a module map that makes it the module CGreet, and
# xcodebuild -create-xcframework puts the two in build/Greet.xcframework,
# which Greet.xcodeproj links. Everything built is under build/.
set -euo pipefail

if [ $# -lt 1 ]; then
	echo "usage: $0 DEOX [test]" >&2
	exit 2
fi
deox=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
here=$(cd "$(dirname "$0")" && pwd)
build=$here/build
rm -rf "$build"
mkdir -p "$build"

args=()
for t in ios/arm64 iossimulator/arm64; do
	d=$build/${t%/*}
	mkdir -p "$d/include"
	echo "+ deox build -buildmode=c-archive -target $t" >&2
	"$deox" build -buildmode=c-archive -target "$t" -o "$d/libgreet.a" "$here/../greet"
	mv "$d/libgreet.h" "$d/include/"
	printf 'module CGreet {\n    header "libgreet.h"\n    export *\n}\n' > "$d/include/module.modulemap"
	args+=(-library "$d/libgreet.a" -headers "$d/include")
done
xcodebuild -create-xcframework "${args[@]}" -output "$build/Greet.xcframework"

cd "$here"
# A device's build is linked but not signed: no team signs it here.
xcodebuild -project Greet.xcodeproj -scheme Greet -configuration Release \
	-destination generic/platform=iOS -derivedDataPath "$build/derived" \
	CODE_SIGNING_ALLOWED=NO build

if [ "${2:-}" = test ]; then
	udid=$(xcrun simctl list devices booted | grep -m1 -oE '[0-9A-F-]{36}' || true)
	if [ -z "$udid" ]; then
		echo "no simulator is booted: xcrun simctl boot NAME, from xcrun simctl list devices" >&2
		exit 1
	fi
	xcodebuild -project Greet.xcodeproj -scheme Greet \
		-destination "id=$udid" -derivedDataPath "$build/derived" test
fi
