#!/usr/bin/env bash
# Whether a periodic workflow's run is due: run by its "is a run due"
# job (fuzz.yml, pools.yml, platforms.yml, asan-llvm.yml), which each
# run of ci.yml for main starts, since this repository's schedules fire
# late or not at all.
#
#   scripts/ci-due.sh WORKFLOW_FILE HOURS
#
# Due when the workflow's last real run, one whose work ran and passed
# or failed, is older than HOURS, or there is none. Prints due=true or
# due=false for $GITHUB_OUTPUT.
#
# Until 8 December the check took the last *successful run*, and a run
# that was not due skipped its work and ended a success: each one reset
# the window, so after the first skip none was ever due again (fuzz.yml
# had not fuzzed for a day, through a hundred runs). Now a run that is
# not due cancels itself (the job does it, after this), so it never
# reads as a run of the workflow; and the runs before the change that
# did nothing are passed over here by their jobs. A pull request's run
# is not counted either.
set -uo pipefail

file=${1:?usage: ci-due.sh WORKFLOW_FILE HOURS}
hours=${2:?usage: ci-due.sh WORKFLOW_FILE HOURS}
repo=${GITHUB_REPOSITORY:?}
self=${GITHUB_RUN_ID:-0}
now=$(date +%s)

last=
while read -r id at; do
	[ "$id" = "$self" ] && continue
	# Older than the window: due whatever that run did.
	if [ $((now - $(date -d "$at" +%s))) -gt $((hours * 3600)) ]; then
		break
	fi
	worked=$(gh api "repos/$repo/actions/runs/$id/jobs" \
		--jq '[.jobs[] | select(.name != "is a run due") | select(.conclusion == "success" or .conclusion == "failure")] | length') || worked=0
	if [ "${worked:-0}" -gt 0 ]; then
		last=$at
		break
	fi
done < <(gh api "repos/$repo/actions/workflows/$file/runs?status=completed&per_page=100" \
	--jq '.workflow_runs[] | select(.event != "pull_request") | select(.conclusion != "cancelled") | "\(.id) \(.created_at)"')

if [ -n "$last" ]; then
	echo "not due: its work last ran at $last, under $hours hours ago" >&2
	echo "due=false"
else
	echo "due: its work has not run in the last $hours hours" >&2
	echo "due=true"
fi
