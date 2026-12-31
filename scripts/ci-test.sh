#!/usr/bin/env bash
# Run `go test -v` with the arguments given and fail when a test was
# skipped that should have run.
#
# The suite skips, saying why, where a tool it compares against is
# missing: no clang, no valgrind, no python3 with the cryptography
# module. That is right on a contributor's machine and wrong in CI,
# where a job that installs the tools must not go green because one of
# them failed to install. This wrapper reads the verbose output, lists
# every skip with its reason, and exits non-zero unless each is allowed.
#
#   ALLOW_SKIPS='regex'   an extended regular expression; a skip whose
#                         "TestName: reason" line matches it is expected
#   CI_TEST_LOG=FILE      keep the full output there (CI uploads it
#                         when the job fails)
#   CI_TEST_JSON=FILE     run go test -json, keep its events there, and
#                         print and keep their output as the log: a
#                         subtest's result is an event when it ends,
#                         where -v prints it only when its parent does
#                         (ci-quick.sh's draft check, whose cap can cut
#                         a parent; asm's probe on #2469)
#   scripts/ci-test.sh ./internal/cgen -run TestLLVMBackend
#
# The full output goes to standard output as the tests run, so the CI
# log is the usual one.
set -euo pipefail

if [ "$#" -eq 0 ]; then
	echo "usage: [ALLOW_SKIPS=regex] scripts/ci-test.sh PACKAGES [go test flags]" >&2
	exit 2
fi

if [ -n "${CI_TEST_LOG:-}" ]; then
	log=$CI_TEST_LOG
else
	log=$(mktemp)
	trap 'rm -f "$log"' EXIT
fi

status=0
# No jq here: -v, as without CI_TEST_JSON, said; never a red of its own
# (asm's and syntax's review of #2469: with jq missing, the pipe failed
# every run). The caller reads the -v log as before.
if [ -n "${CI_TEST_JSON:-}" ] && ! command -v jq > /dev/null 2>&1; then
	echo "ci-test.sh: no jq here: go test -v, not -json (CI_TEST_JSON): a subtest's failure inside a parent cut by -timeout is not seen" >&2
	CI_TEST_JSON=
fi
if [ -n "${CI_TEST_JSON:-}" ]; then
	# A line that is not an event (go's own message) is kept as it is.
	# shellcheck disable=SC2016 # $l is jq's
	go test -json "$@" 2>&1 | tee "$CI_TEST_JSON" |
		jq -R -j --unbuffered '. as $l | try (fromjson | if type == "object" then (.Output // "") else ($l + "\n") end) catch ($l + "\n")' |
		tee "$log" || status=$?
else
	go test -v "$@" 2>&1 | tee "$log" || status=$?
fi

# With -v a test's log lines are printed as they are written, under the
# "=== RUN", "=== NAME" or "=== CONT" line that names the test, and its
# "--- SKIP: Name (0.00s)" line comes when it ends. The reason is the
# last line the test logged: "    file_test.go:12: reason".
skips=$(awk '
	/^=== (RUN|NAME|CONT) / { cur = $3; next }
	/^[ \t]+[A-Za-z0-9_]+\.go:[0-9]+: / { line = $0; sub(/^[ \t]+[A-Za-z0-9_]+\.go:[0-9]+: /, "", line); why[cur] = line; next }
	/^[ \t]*--- SKIP: / { print $3 ": " why[$3] }
' "$log")

unexpected=$skips
if [ -n "${ALLOW_SKIPS:-}" ] && [ -n "$skips" ]; then
	unexpected=$(printf '%s\n' "$skips" | grep -Ev -- "$ALLOW_SKIPS" || true)
fi

if [ -n "$skips" ]; then
	echo
	echo "skipped tests:"
	printf '%s\n' "$skips" | sed 's/^/  /'
fi
# The refused skips on standard output, after the list: the runner
# reads the two streams apart and its log interleaves them, which put
# this header inside the list above and the one refused line after it
# (apple.yml's macOS step, run 52679555326), and cut the list short for
# scripts/ci-pools.sh, which reads it to its first other line.
if [ -n "$unexpected" ]; then
	echo
	echo "these skips are not allowed here (a tool the job installs is missing, or ALLOW_SKIPS needs the reason):"
	printf '%s\n' "$unexpected" | sed 's/^/  /'
	exit 1
fi
exit "$status"
