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
if [ -n "${DEOX_SIMCTL:-}" ]; then
	SIMCTL_CHILD_TMPDIR=$tmp exec "$DEOX_SIMCTL" spawn "${DEOX_SIMULATOR:-booted}" "$@"
fi
SIMCTL_CHILD_TMPDIR=$tmp exec xcrun simctl spawn booted "$@"
