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

# The tests, by go test run: PACKAGE TIMEOUT PATTERN. internal/testrun's
# frame tests and internal/cgen's scrub and secret tests, which scan the
# stack below a call (TestStackScrub's scan). The frame tests are two
# runs of about equal time (TestCryptoFrames, then the other three; none
# is t.Parallel, so the split costs nothing), each with its own 25
# minutes: together they took the step from about 16 minutes to 24, and
# one run of all four sat at its 20-minute limit (#2396's 52891285583).
# The job's timeout-minutes covers 25 + 25 + 20, the setup and the upload.
runs=(
	"internal/testrun 25m ^(TestCryptoFrames)\$"
	"internal/testrun 25m ^(TestAesGcmFrames|TestConnectionTaskFrames|TestConnectionLifetimeFrames)\$"
	"internal/cgen 20m ^(TestStackScrub|TestStackScrubWideFrame|TestScrubLeanFrames|TestSecret[A-Za-z0-9_]*)\$"
)

rows=$(mktemp)
# One line per run that timed out: LOG, PATTERN, the panic's line, and
# the top-level tests it cut, space-separated.
timeouts=$(mktemp)
trap 'rm -f "$rows" "$timeouts"' EXIT
i=0
for r in "${runs[@]}"; do
	i=$((i + 1))
	pkg=${r%% *}
	rest=${r#* }
	limit=${rest%% *}
	pattern=${rest#* }
	log="frames-$i-$(basename "$pkg").log"
	echo "+ go test -v ./$pkg -timeout $limit -run '$pattern'" >&2
	go test -v "./$pkg" -timeout "$limit" -run "$pattern" > "$log" 2>&1
	code=$?
	panic=""
	if [ "$code" -ne 0 ]; then
		# go test's own ending, in the step's log and not only in the
		# artifact: a timeout's panic and the tests it cut, then the
		# FAIL and exit lines.
		echo "--- $log: go test exited $code; its last lines:" >&2
		# A test's output with no newline can put the panic mid-line.
		awk '/panic: test timed out/ { p = 1; sub(/.*panic: /, "panic: ") } p && /^$/ { exit } p' "$log" >&2
		tail -3 "$log" >&2
		panic=$(grep -m1 -o 'panic: test timed out.*' "$log")
		if [ -n "$panic" ]; then
			cut=$(awk '/panic: test timed out/ { p = 1; next } p && /^$/ { exit } p && /^[ \t]+Test[A-Za-z0-9_]*/ { n = $1; sub(/\/.*/, "", n); print n }' "$log" | sort -u | paste -sd' ' -)
			printf '%s\t%s\t%s\t%s\n' "$log" "$pattern" "$panic" "$cut" >> "$timeouts"
			echo "::error title=macOS frames::$pkg's go test timed out ${panic#panic: test timed out }, cutting ${cut:-no test it named}; its last lines are in the step's log ($log)"
			status=1
		fi
	fi
	if ! grep -qE '^--- (PASS|FAIL|SKIP): Test' "$log"; then
		if [ -z "$panic" ]; then
			echo "::error title=macOS frames::$pkg's tests did not run (exit $code); see $log"
			tail -20 "$log" >&2
			status=1
		fi
		continue
	fi
	# Each top-level test, how it ended, and the last line it logged:
	# a skip's reason, or what a failure found.
	awk -v pkg="$pkg" -v logf="$log" '
		/^=== (RUN|NAME|CONT) / { cur = $3; sub(/\/.*/, "", cur); next }
		/^[ \t]+[A-Za-z0-9_]+\.go:[0-9]+: / { line = $0; sub(/^[ \t]+/, "", line); last[cur] = line; next }
		/^--- (PASS|FAIL|SKIP): Test[A-Za-z0-9_]+ / { gsub(/\|/, "/", last[$3]); print $2 "\t" pkg "\t" $3 "\t" logf "\t" last[$3] }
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
	while IFS=$'\t' read -r res pkg name logf why; do
		case "$res" in
		PASS:) mark=pass ;;
		FAIL:) mark="**fail**" ;;
		*) mark="skip" ;;
		esac
		echo "| $name | $pkg | $mark | ${why:-} |"
	done < "$rows"
	while IFS=$'\t' read -r tlog tpattern tpanic tcut; do
		echo
		echo "**A go test timed out ${tpanic#panic: test timed out }** ($tlog, -run '$tpattern'), cutting ${tcut:-no test it named}: no row for what it cut."
	done < "$timeouts"
	if [ "$fail" -gt 0 ]; then
		echo
		echo "### Findings"
		echo
		echo "Each block below is ready to paste into an issue."
		while IFS=$'\t' read -r res pkg name logf why; do
			[ "$res" = FAIL: ] || continue
			echo
			echo '```'
			echo "$name fails on $(uname -s) $(uname -m) ($(cc --version 2>/dev/null | head -1))"
			echo "package: $pkg, commit ${GITHUB_SHA:-$(git rev-parse --short HEAD)}"
			echo "run: $run_url (log in the macos-frames-logs artifact, $logf)"
			echo "the scan's last line: ${why:-none logged}"
			echo '```'
		done < "$rows"
	fi
} >> "$summary"

while IFS=$'\t' read -r res pkg name logf why; do
	if [ "$res" = FAIL: ]; then
		echo "::warning title=macOS frames::$name ($pkg) fails here, a finding: ${why:-see $logf}"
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
	grep -q $'\t'"$t"$'\t' "$rows" && continue
	# Not in the rows: cut by a timeout, not started before one, or
	# never run.
	why="did not run"
	while IFS=$'\t' read -r tlog tpattern tpanic tcut; do
		case " $tcut " in
		*" $t "*)
			why="did not finish: its go test timed out ${tpanic#panic: test timed out } ($tlog; its last lines are in the step's log)"
			break
			;;
		esac
		if grep -qE -- "$tpattern" <<< "$t"; then
			why="did not start: its go test timed out ${tpanic#panic: test timed out } first ($tlog; its last lines are in the step's log)"
		fi
	done < "$timeouts"
	echo "::error title=macOS frames::$t is required here ($(issue "$r")) and $why"
	status=1
done
echo "frame tests: $pass passed, $fail failed, $skip skipped" >&2
exit "$status"
