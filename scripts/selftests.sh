#!/usr/bin/env bash
# Build every example that has a selftest and run it.
#
# An example with a `selftest` subcommand checks itself against known
# answers and prints what it found; a non-zero exit is a failure. This
# builds each with the driver given and runs `EXAMPLE selftest`, on the
# machine it is run on, whatever that is: it is how the systems the Go
# test-suite is not run on in full (macOS, Windows) are shown to run
# real programs. Everything an example prints is shown, and a summary
# at the end names what failed.
#
#   scripts/selftests.sh [./deox] [build flags...]
#   SELFTEST_SKIP='fetch|chat'   examples not to run, a regular expression
#   SELFTEST_TIMEOUT=120         seconds an example may take
#   SELFTEST_RUN=scripts/adb-run.sh  what runs each example, for a target
#                                that is not this machine
#
# An example whose build fails because a C library it links is missing
# is a failure like any other: skip it by name where that is expected.
set -uo pipefail

driver=${1:-./deox}
if [ "$#" -gt 0 ]; then
	shift
fi
skip=${SELFTEST_SKIP:-}
limit=${SELFTEST_TIMEOUT:-120}

suffix=
case "$(uname -s)" in
MINGW* | MSYS* | CYGWIN*) suffix=.exe ;;
esac

out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT

# timeout(1) is coreutils': macOS has none unless it is installed.
run_limited() {
	if command -v timeout > /dev/null 2>&1; then
		timeout "$limit" "$@"
	else
		"$@"
	fi
}

passed=0
failed=()
skipped=()
for src in examples/*.dx; do
	name=$(basename "$src" .dx)
	if ! grep -q '"selftest"' "$src"; then
		continue
	fi
	if [ -n "$skip" ] && printf '%s\n' "$name" | grep -Eq -- "^($skip)\$"; then
		skipped+=("$name")
		continue
	fi
	echo "=== $name"
	bin="$out/$name$suffix"
	if ! "$driver" build "$@" -o "$bin" "$src"; then
		echo "--- FAIL: $name (build)"
		failed+=("$name (build)")
		continue
	fi
	start=$(date +%s)
	# shellcheck disable=SC2086 # a command and its words
	run_limited ${SELFTEST_RUN:-} "$bin" selftest
	status=$?
	took=$(($(date +%s) - start))
	if [ "$status" -eq 0 ]; then
		echo "--- ok: $name (${took}s)"
		passed=$((passed + 1))
	else
		echo "--- FAIL: $name (exit status $status after ${took}s)"
		failed+=("$name (exit status $status)")
	fi
done

echo
echo "selftests: $passed passed, ${#failed[@]} failed, ${#skipped[@]} skipped"
if [ "${#skipped[@]}" -gt 0 ]; then
	printf '  skipped: %s\n' "${skipped[@]}"
fi
if [ "${#failed[@]}" -gt 0 ]; then
	printf '  failed: %s\n' "${failed[@]}"
	exit 1
fi
if [ "$passed" -eq 0 ]; then
	echo "no example was run" >&2
	exit 1
fi
