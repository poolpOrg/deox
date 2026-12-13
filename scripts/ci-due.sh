#!/usr/bin/env bash
# Whether a periodic workflow's work is due: run by its "is a run due"
# job (fuzz.yml, pools.yml, platforms.yml, asan-llvm.yml), which each
# push to main starts through ci.yml, since this repository's schedules
# fire late or not at all.
#
#   scripts/ci-due.sh NAME HOURS [RETRY_HOURS]
#
# Prints true or false. NAME is the work's: the workflow's, or one leg
# of it (fuzz.yml decides each of its three legs on its own, platforms.yml
# each of its five jobs). The work's
# job saves two cache entries of a few bytes on main
# (.github/actions/due-stamp):
#
#   due-NAME-start-...  when it starts;
#   due-NAME-done-...   when it has passed or failed. A job cancelled or
#                       out of time runs no more steps, and saves none.
#
# The work is due when it has not finished in the last HOURS, and has
# not started in the last RETRY_HOURS (default 6). Without that second
# bound, a leg that times out every time would start again at each
# push to main, a hundred and fifty times a day; with it, every six
# hours. Two calls to the caches API, with the read-only token. The
# entries are listed, never restored, so under the repository's 10 GB
# they are the least recently used and the first evicted, and GitHub
# evicts any after seven days unread (platforms.yml's window): a lost
# entry makes the work due, early at worst. An error from the API fails
# the check rather than starting the work. A re-run saves its own
# entries (the keys hold the run's attempt). The repository variable
# CI_PERIODIC set to off stops the periodic work before this is asked
# (the due jobs check it).
#
# Until 8 December the check took the workflow's last *successful run*,
# and a run that was not due skipped its work and ended a success: each
# one reset the window, so after the first skip none was ever due again
# (fuzz.yml had not fuzzed for a day, through a hundred runs).
set -uo pipefail

name=${1:?usage: ci-due.sh NAME HOURS [RETRY_HOURS]}
hours=${2:?usage: ci-due.sh NAME HOURS [RETRY_HOURS]}
retry=${3:-6}
repo=${GITHUB_REPOSITORY:?}
now=$(date +%s)

# newest KIND: the time of NAME's newest entry of that kind on main, or
# nothing; fails on an error from the API.
newest() {
	local at
	if ! at=$(gh api "repos/$repo/actions/caches?key=due-$name-$1-&ref=refs/heads/main&sort=created_at&direction=desc&per_page=1" \
		--jq '.actions_caches[0].created_at // empty'); then
		echo "$name: the caches API did not answer: whether it is due is not known" >&2
		return 1
	fi
	echo "$at"
}

within() { # TIME HOURS: TIME is set and under HOURS ago
	[ -n "$1" ] && [ $((now - $(date -d "$1" +%s))) -le $(($2 * 3600)) ]
}

finished=$(newest "done") || exit 1
if within "$finished" "$hours"; then
	echo "$name: not due: it last finished at $finished, under $hours hours ago" >&2
	echo false
	exit 0
fi
start_at=$(newest "start") || exit 1
if within "$start_at" "$retry"; then
	echo "$name: not due: it last finished at ${finished:-no time on record}, but started at $start_at, under $retry hours ago, and has not finished since (a timeout?)" >&2
	echo false
	exit 0
fi
echo "$name: due: it last finished at ${finished:-no time on record}, over $hours hours ago" >&2
echo true
