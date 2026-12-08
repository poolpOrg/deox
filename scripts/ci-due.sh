#!/usr/bin/env bash
# Whether a periodic workflow's run is due: run by its "is a run due"
# job (fuzz.yml, pools.yml, platforms.yml, asan-llvm.yml), which each
# run of ci.yml for main starts, since this repository's schedules fire
# late or not at all.
#
#   scripts/ci-due.sh NAME HOURS
#
# Due when the workflow's work last ran on main more than HOURS ago, or
# never. The work's last job, "the work ran", saves a cache entry of a
# few bytes keyed due-NAME-RUN_ID when the work passed or failed; this
# reads the newest such entry of main, one call with the read-only
# token. (A cache entry nobody reads for a week is evicted: a weekly
# workflow is then due, which is what it is.) Prints due=true or
# due=false for $GITHUB_OUTPUT.
#
# Until 8 December the check took the workflow's last *successful run*,
# and a run that was not due skipped its work and ended a success: each
# one reset the window, so after the first skip none was ever due again
# (fuzz.yml had not fuzzed for a day, through a hundred runs). Telling
# those runs apart by their jobs costs a call a run, and the runs come
# about 150 a day: thousands of calls a day per workflow, past the
# token's thousand an hour.
set -uo pipefail

name=${1:?usage: ci-due.sh NAME HOURS}
hours=${2:?usage: ci-due.sh NAME HOURS}
repo=${GITHUB_REPOSITORY:?}

last=$(gh api "repos/$repo/actions/caches?key=due-$name-&ref=refs/heads/main&sort=created_at&direction=desc&per_page=1" \
	--jq '.actions_caches[0].created_at // empty') || last=
if [ -n "$last" ] && [ $(($(date +%s) - $(date -d "$last" +%s))) -le $((hours * 3600)) ]; then
	echo "not due: its work last ran at $last, under $hours hours ago" >&2
	echo "due=false"
else
	echo "due: its work last ran at ${last:-no time on record}, over $hours hours ago" >&2
	echo "due=true"
fi
