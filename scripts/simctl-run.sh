#!/usr/bin/env bash
# Run a program built for iossimulator in the booted simulator, with its
# arguments, and exit with its status: what scripts/selftests.sh runs an
# example through for the ios job (SELFTEST_RUN). The simulator sees
# this machine's files, so the program runs where it was built.
#
#   scripts/simctl-run.sh PROGRAM [ARGS...]
set -euo pipefail

# Under $TMPDIR by a template of the script's own: without one, macOS's
# mktemp makes it in the user's temporary directory, whatever TMPDIR
# says (#2383).
dir=${TMPDIR:-/tmp}
tmp=$(mktemp -d "${dir%/}/simctl-run.XXXXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
# A TERM or an INT to the script, selftests.sh's timeout, ends the
# program too, sent TERM either way: a background command ignores INT.
# The traps come before the spawn, so that no signal falls between the
# two; until the program has its pid they only note the signal, and the
# script then does not start it, or sends it TERM as soon as it has one.
pid=
sig=0
trap 'sig=15; [ -z "$pid" ] || kill -TERM "$pid" 2> /dev/null || true' TERM
trap 'sig=2; [ -z "$pid" ] || kill -TERM "$pid" 2> /dev/null || true' INT
# DEOX_SIMCTL and DEOX_SIMULATOR, when scripts/test.sh found them once
# for the run (#2203): simctl's path and the booted simulator's UDID.
spawn=(xcrun simctl spawn booted)
if [ -n "${DEOX_SIMCTL:-}" ]; then
	spawn=("$DEOX_SIMCTL" spawn "${DEOX_SIMULATOR:-booted}")
fi
# Not exec: the shell stays, so that the trap above removes the
# program's temporary directory once it has ended, and the script
# exits with the program's status (TestSimctlRunCleans). The program
# runs in the background, its input the script's (<&0: a background
# command's is otherwise /dev/null), so that the traps above still end
# it, where it would run on in the simulator. The script then exits 128
# and its own signal's number.
if [ "$sig" -ne 0 ]; then
	exit $((128 + sig))
fi
SIMCTL_CHILD_TMPDIR=$tmp "${spawn[@]}" "$@" <&0 &
pid=$!
if [ "$sig" -ne 0 ]; then
	kill -TERM "$pid" 2> /dev/null || true
fi
# A trap's signal ends a wait early: wait again while the program is
# there, for its own status.
while :; do
	status=0
	wait "$pid" || status=$?
	kill -0 "$pid" 2> /dev/null || break
done
if [ "$sig" -ne 0 ]; then
	status=$((128 + sig))
fi
exit "$status"
