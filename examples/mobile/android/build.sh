#!/usr/bin/env bash
# The Android app (docs/mobile.md, step 6), with the NDK at
# $ANDROID_NDK_HOME, the SDK at $ANDROID_HOME and Gradle on the PATH:
#
#   examples/mobile/android/build.sh DEOX          the library and the app
#   examples/mobile/android/build.sh DEOX test     and the app's instrumented test, on the device adb reaches
#
# DEOX is the driver. The library is examples/mobile/greet, built as a
# shared library for android/arm64 and android/amd64 into
# app/src/main/jniLibs/{arm64-v8a,x86_64}, where Gradle packages it.
set -euo pipefail

if [ $# -lt 1 ]; then
	echo "usage: $0 DEOX [test]" >&2
	exit 2
fi
deox=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
here=$(cd "$(dirname "$0")" && pwd)
jni=$here/app/src/main/jniLibs
rm -rf "$jni"
for t in arm64:arm64-v8a amd64:x86_64; do
	mkdir -p "$jni/${t#*:}"
	echo "+ deox build -buildmode=c-shared -target android/${t%%:*}" >&2
	"$deox" build -buildmode=c-shared -target "android/${t%%:*}" -o "$jni/${t#*:}/libgreet.so" "$here/../greet"
	rm -f "$jni/${t#*:}/libgreet.h"
done

cd "$here"
gradle --no-daemon assembleDebug assembleDebugAndroidTest
if [ "${2:-}" = test ]; then
	gradle --no-daemon connectedDebugAndroidTest
fi
