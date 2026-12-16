#!/usr/bin/env bash
# The tests that scan what a secret leaves in frames, run where they
# are being ported (apple.yml's macos-frames job, on macOS arm64), and
# reported as findings: a test that fails is a row of the run's summary,
# a block under "Findings" ready to paste into an issue, and a warning
# on the commit, not a failed run, until it is named in
# MACOS_FRAMES_REQUIRED, which a port does once its test has been seen
# to pass there, with the issue that holds its port or its finding. A
# test that skips is one not yet ported, and its reason is in its row.
#
#   scripts/ci-macos-frames.sh
#   MACOS_FRAMES_REQUIRED='TestSecretWipe#1822 TestStackScrub#1822'
#
# Exits 1 when a required test did not pass, or when a package's tests
# did not build; 0 otherwise, whatever the findings.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

required=${MACOS_FRAMES_REQUIRED:-}
run_url="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-poolpOrg/deox}/actions/runs/${GITHUB_RUN_ID:-local}"
summary=${GITHUB_STEP_SUMMARY:-/dev/stderr}
status=0

# issue NAME#ISSUE: the issue of a required test, "#ISSUE", or "no issue".
issue() {
	case "$1" in
	*'#'*) echo "#${1#*#}" ;;
	*) echo "no issue" ;;
	esac
}

# The tests, by package: internal/testrun's frame tests and
# internal/cgen's scrub and secret tests, which scan the stack below a
# call (TestStackScrub's scan).
runs=(
	"internal/testrun ^(TestAesGcmFrames|TestCryptoFrames|TestConnectionTaskFrames|TestConnectionLifetimeFrames)\$"
	"internal/cgen ^(TestStackScrub|TestStackScrubWideFrame|TestScrubLeanFrames|TestSecret[A-Za-z0-9_]*)\$"
)

rows=$(mktemp)
trap 'rm -f "$rows"' EXIT
for r in "${runs[@]}"; do
	pkg=${r%% *}
	pattern=${r#* }
	log="frames-$(basename "$pkg").log"
	echo "+ go test -v ./$pkg -timeout 20m -run '$pattern'" >&2
	go test -v "./$pkg" -timeout 20m -run "$pattern" > "$log" 2>&1
	code=$?
	if ! grep -qE '^--- (PASS|FAIL|SKIP): Test' "$log"; then
		echo "::error title=macOS frames::$pkg's tests did not run (exit $code); see $log"
		tail -20 "$log" >&2
		status=1
		continue
	fi
	# Each top-level test, how it ended, and the last line it logged:
	# a skip's reason, or what a failure found.
	awk -v pkg="$pkg" '
		/^=== (RUN|NAME|CONT) / { cur = $3; sub(/\/.*/, "", cur); next }
		/^[ \t]+[A-Za-z0-9_]+\.go:[0-9]+: / { line = $0; sub(/^[ \t]+/, "", line); last[cur] = line; next }
		/^--- (PASS|FAIL|SKIP): Test[A-Za-z0-9_]+ / { gsub(/\|/, "/", last[$3]); print $2 "\t" pkg "\t" $3 "\t" last[$3] }
	' "$log" >> "$rows"
done

pass=$(grep -c '^PASS:' "$rows" || true)
fail=$(grep -c '^FAIL:' "$rows" || true)
skip=$(grep -c '^SKIP:' "$rows" || true)
{
	echo "### Frame tests on $(uname -s) $(uname -m): $pass passed, $fail failed (findings), $skip skipped (not ported)"
	echo
	echo "| test | package | result | last line |"
	echo "|---|---|---|---|"
	while IFS=$'\t' read -r res pkg name why; do
		case "$res" in
		PASS:) mark=pass ;;
		FAIL:) mark="**fail**" ;;
		*) mark="skip" ;;
		esac
		echo "| $name | $pkg | $mark | ${why:-} |"
	done < "$rows"
	if [ "$fail" -gt 0 ]; then
		echo
		echo "### Findings"
		echo
		echo "Each block below is ready to paste into an issue."
		while IFS=$'\t' read -r res pkg name why; do
			[ "$res" = FAIL: ] || continue
			echo
			echo '```'
			echo "$name fails on $(uname -s) $(uname -m) ($(cc --version 2>/dev/null | head -1))"
			echo "package: $pkg, commit ${GITHUB_SHA:-$(git rev-parse --short HEAD)}"
			echo "run: $run_url (log in the macos-frames-logs artifact, frames-$(basename "$pkg").log)"
			echo "the scan's last line: ${why:-none logged}"
			echo '```'
		done < "$rows"
	fi
} >> "$summary"

while IFS=$'\t' read -r res pkg name why; do
	if [ "$res" = FAIL: ]; then
		echo "::warning title=macOS frames::$name ($pkg) fails here, a finding: ${why:-see frames-$(basename "$pkg").log}"
	fi
	for r in $required; do
		t=${r%%#*}
		if [ "$t" = "$name" ] && [ "$res" != PASS: ]; then
			echo "::error title=macOS frames::$name is required here ($(issue "$r")) and did not pass"
			status=1
		fi
	done
done < "$rows"
for r in $required; do
	t=${r%%#*}
	case "$r" in
	*'#'[0-9]*) ;;
	*)
		echo "::error title=macOS frames::$r in MACOS_FRAMES_REQUIRED names no issue: write $t#NUMBER"
		status=1
		;;
	esac
	grep -q $'\t'"$t"$'\t' "$rows" || { echo "::error title=macOS frames::$t is required here ($(issue "$r")) and did not run"; status=1; }
done
echo "frame tests: $pass passed, $fail failed, $skip skipped" >&2
exit "$status"
