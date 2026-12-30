#!/usr/bin/env bash
# Run a program built for iossimulator in the booted simulator, with its
# arguments, and exit with its status: what scripts/selftests.sh runs an
# example through for the ios job (SELFTEST_RUN). The simulator sees
# this machine's files, so the program runs where it was built.
#
#   scripts/simctl-run.sh PROGRAM [ARGS...]
set -euo pipefail

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# DEOX_SIMCTL and DEOX_SIMULATOR, when scripts/test.sh found them once
# for the run (#2203): simctl's path and the booted simulator's UDID.
spawn=(xcrun simctl spawn booted)
if [ -n "${DEOX_SIMCTL:-}" ]; then
	spawn=("$DEOX_SIMCTL" spawn "${DEOX_SIMULATOR:-booted}")
fi
# Not exec: the shell stays, so that the trap above removes the
# program's temporary directory once it has ended, and the script
# exits with the program's status (TestSimctlRunCleans).
status=0
SIMCTL_CHILD_TMPDIR=$tmp "${spawn[@]}" "$@" || status=$?
exit "$status"
