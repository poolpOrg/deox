#!/bin/bash
# What differs between the two pools of runners ci.yml uses: GitHub's
# ubuntu-24.04 runners and the local ones (deox-local), job by job.
#
#   scripts/ci-pools.sh [HOSTED_RUN LOCAL_RUN]
#
# Without arguments, HOSTED_RUN is the newest completed ci.yml run of a
# push to main (whose Linux jobs run on GitHub's runners) and LOCAL_RUN
# the newest completed run of a pull request with jobs on the local
# runners. For every job that ran on GitHub's runner in one and on a
# local runner in the other, it compares, from the jobs' logs:
#
#   - the tests each skipped (scripts/ci-test.sh's "skipped tests:"):
#     a test that skips on one pool only is one the other runs, or a
#     pool where a tool the job installs is missing. Each of today's
#     three breaks of this kind (llvm-objdump, i686's C library,
#     aioquic's version) would have shown here before it broke;
#   - the Python modules' versions (scripts/ci-inventory.sh's `py`
#     lines);
#   - the commands and C libraries each had (its `tool` and `libc`
#     lines), and their versions. The local runners' image carries
#     every job's packages, so most of these are tools a job neither
#     installs nor uses: listed, never failing.
#
# It exits 1 when a skip or a Python version differs and is not listed
# in ALLOW_POOL_DIFF below, with the reason. The two runs test two
# commits, which it names: a skip of a test the other commit lacks is
# one of those. Under GitHub Actions it writes the report to the job's
# summary too (pools.yml).
set -u
repo=${GITHUB_REPOSITORY:-poolpOrg/deox}

# Known differences: one line each, a regular expression for the line
# of the report, then its reason.
ALLOW_POOL_DIFF='
^skip TestGDBCore\b	the local runners pipe cores to the host (ci.yml), so no core file is written there
'

# The logs hold color escapes, which gh prints only when told to: an
# older gh would print nothing, and every pool would look the same.
if ! gh api --help 2> /dev/null | grep -q -- --allow-escape-sequences; then
	echo "$(gh --version | head -1): no --allow-escape-sequences, so no logs to compare" >&2
	exit 2
fi

hosted=${1:-}
local_run=${2:-}
if [ -z "$hosted" ]; then
	hosted=$(gh run list -R "$repo" --workflow ci.yml --branch main --event push --status completed -L 20 \
		--json databaseId,conclusion --jq '[.[] | select(.conclusion == "success" or .conclusion == "failure")][0].databaseId')
fi
if [ -z "$local_run" ]; then
	# A pull request's run with jobs on the local runners: any job, since
	# which ones run there moves (the driver's left them for good on
	# 7 December); the jobs compared below are those that ran in both
	# pools.
	for id in $(gh run list -R "$repo" --workflow ci.yml --event pull_request --status completed -L 30 \
		--json databaseId,conclusion --jq '.[] | select(.conclusion == "success" or .conclusion == "failure") | .databaseId'); do
		if gh api "repos/$repo/actions/runs/$id/jobs?per_page=100" \
			--jq '.jobs[] | .runner_name // empty' | grep -q '^lab-deox'; then
			local_run=$id
			break
		fi
	done
fi
if [ -z "$hosted" ] || [ -z "$local_run" ]; then
	echo "no pair of runs to compare" >&2
	exit 2
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# jobs RUN: "id<TAB>job<TAB>shard<TAB>pool" for its completed jobs: the
# job's name without its shard ("1/3"), the shard ("-" for none), and
# local or hosted. A sharded job is compared whole, over the shards
# that ran on GitHub's runner in one run and on a local one in the
# other: which shard runs a test moves from one commit to the next.
jobs() {
	gh api "repos/$repo/actions/runs/$1/jobs?per_page=100" \
		--jq '.jobs[] | select(.status == "completed" and .conclusion != "skipped" and .runner_name != null) | [.id, .name, (if (.runner_name | startswith("lab-deox")) then "local" else "hosted" end)] | @tsv' |
		sed -E 's/^([^\t]*)\t(.*), ([0-9]+\/[0-9]+)\)\t/\1\t\2)\t\3\t/; t; s/^([^\t]*)\t(.*) \(([0-9]+\/[0-9]+)\)\t/\1\t\2\t\3\t/; t; s/^([^\t]*)\t([^\t]*)\t/\1\t\2\t-\t/'
}
jobs "$hosted" > "$tmp/h"
jobs "$local_run" > "$tmp/l"
sha() { gh api "repos/$repo/actions/runs/$1" --jq '"\(.head_sha[:10]) (\(.event), \(.display_title[:60]))"'; }

# facts JOB: the job's skips (by test name: a reason may name a path),
# Python modules, tools and C libraries, one per line, from its log.
facts() {
	gh api --allow-escape-sequences "repos/$repo/actions/jobs/$1/logs" < /dev/null 2> /dev/null |
		sed 's/^[0-9T:.-]*Z //; s/\x1b\[[0-9;]*m//g' |
		awk '
			/^skipped tests:$/ { inskip = 1; next }
			inskip && /^  [^ ]/ { sub(/^  /, ""); sub(/: .*/, ""); print "skip " $0; next }
			{ inskip = 0 }
			/^inventory: (py|tool|libc) / { sub(/^inventory: /, ""); print }
		' | LC_ALL=C sort -u
}

report=$tmp/report
fail=0
{
	echo "# The pools compared"
	echo
	echo "GitHub's runners: run $hosted, $(sha "$hosted")"
	echo "local runners: run $local_run, $(sha "$local_run")"
	echo
	for name in $(cut -f2 "$tmp/h" | LC_ALL=C sort -u | tr ' ' '\001'); do
		name=$(printf '%s' "$name" | tr '\001' ' ')
		# The shards of the job hosted in one run and local in the other.
		shards=$(LC_ALL=C comm -12 \
			<(awk -F'\t' -v n="$name" '$2 == n && $4 == "hosted" { print $3 }' "$tmp/h" | LC_ALL=C sort -u) \
			<(awk -F'\t' -v n="$name" '$2 == n && $4 == "local" { print $3 }' "$tmp/l" | LC_ALL=C sort -u))
		[ -n "$shards" ] || continue
		ids() { awk -F'\t' -v n="$name" -v s="$(printf '%s' "$shards" | tr '\n' ' ')" 'BEGIN { split(s, a, " "); for (i in a) want[a[i]] = 1 } $2 == n && ($3 in want) { print $1 }' "$1"; }
		for id in $(ids "$tmp/h"); do facts "$id"; done | LC_ALL=C sort -u > "$tmp/fh"
		for id in $(ids "$tmp/l"); do facts "$id"; done | LC_ALL=C sort -u > "$tmp/fl"
		{
			# Lines on one side only; for tools and modules, by name, so
			# that a version moved is one line.
			LC_ALL=C comm -23 "$tmp/fh" "$tmp/fl" | sed 's/^/hosted only: /'
			LC_ALL=C comm -13 "$tmp/fh" "$tmp/fl" | sed 's/^/local only: /'
		} > "$tmp/d"
		[ -s "$tmp/d" ] || continue
		if [ "$shards" = - ]; then echo "## $name"; else echo "## $name (shards $(printf '%s' "$shards" | tr '\n' ' '))"; fi
		echo
		python3 - "$tmp/fh" "$tmp/fl" "$ALLOW_POOL_DIFF" <<'EOF' || fail=1
import re, sys
def read(p):
    out = {}
    for l in open(p):
        l = l.rstrip("\n")
        kind, _, rest = l.partition(" ")
        if kind == "skip":
            out[("skip", rest)] = ""
        elif kind == "py":
            name, _, ver = rest.partition("==")
            out[("py", name.lower())] = ver
        else:
            name, _, val = rest.partition(" ")
            out[(kind, name)] = val
    return out
h, l = read(sys.argv[1]), read(sys.argv[2])
allow = [tuple(x.split("\t", 1)) for x in sys.argv[3].strip("\n").split("\n") if "\t" in x]
bad = []
info = []
for key in sorted(set(h) | set(l)):
    kind, name = key
    a, b = h.get(key), l.get(key)
    if a == b:
        continue
    if kind == "skip":
        line = "skip %s: on %s only" % (name, "GitHub's runner" if a is not None else "the local runner")
    elif kind == "py":
        line = "py %s: GitHub's %s, local %s" % (name, a or "absent", b or "absent")
    else:
        fmt = lambda v: "absent" if v is None or v == "-" or v == "no" else ("present" if v == "yes" else v)
        line = "%s %s: GitHub's %s; local %s" % (kind, name, fmt(a), fmt(b))
    why = next((r for p, r in allow if re.search(p, line)), None)
    if kind in ("skip", "py") and why is None:
        bad.append(line)
    else:
        info.append(line + ("  (known: %s)" % why if why else ""))
for x in bad:
    print("- **%s**" % x)
for x in info:
    print("- %s" % x)
sys.exit(1 if bad else 0)
EOF
		echo
	done
	if [ "$fail" -eq 0 ]; then
		echo "No skip or Python module differs between the pools but those known."
	else
		echo "The lines in bold differ between the pools: a test that runs on one only, or a module at two versions."
	fi
} > "$report"
cat "$report"
[ -n "${GITHUB_STEP_SUMMARY:-}" ] && cat "$report" >> "$GITHUB_STEP_SUMMARY"
exit $fail
