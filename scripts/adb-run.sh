#!/usr/bin/env bash
# Run a program built for android on the device or emulator adb reaches,
# with its arguments, and exit with its status: what scripts/selftests.sh
# runs an example through for the android job (SELFTEST_RUN).
#
#   scripts/adb-run.sh PROGRAM [ARGS...]
set -euo pipefail

adb=${DEOX_ADB:-adb}
prog=$1
shift
dir=/data/local/tmp/deox-run-$$
"$adb" shell mkdir -p "$dir/tmp" > /dev/null
trap '"$adb" shell rm -rf "$dir" > /dev/null 2>&1 || true' EXIT
"$adb" push "$prog" "$dir/prog" > /dev/null
args=
for a in "$@"; do
	args="$args '${a//\'/\'\\\'\'}'"
done
"$adb" shell "cd $dir && TMPDIR=$dir/tmp ./prog$args"
