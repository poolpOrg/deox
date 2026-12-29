#!/usr/bin/env bash
# The open pull requests whose "all checks" failed, one a line:
#
#   scripts/ci-red-prs.sh [BRANCH]
#
# With BRANCH, only the pull request of that head branch. A lane runs
# it with its own branch at every pause, and the leader without one at
# each tick (lanes.md, rule 20): on 8 December four pull requests sat
# red for up to two hours with auto-merge set, and nothing said so.
# Prints nothing when none is red; one call to GitHub.
#
# Without BRANCH it also prints each workflow whose newest finished run
# on main (a push, not cancelled) did not succeed, one a line, "main:
# WORKFLOW CONCLUSION at SHA (run ID)", as "main: apple failure at
# d88949a12 (run 52459514084)": a second call. The leader's tick read ci.yml's
# runs alone, and apple.yml's macOS and iOS jobs stayed red on main from
# 8 December to the triage of #2197, three weeks, unseen.
set -euo pipefail

branch=${1:-}
# A draft is left out: its "all checks" fails by design until it is
# marked ready.
gh pr list --state open -L 200 --json number,title,headRefName,isDraft,statusCheckRollup \
	--jq '.[]
		| select(.isDraft | not)
		| select([.statusCheckRollup[]? | select(.name == "all checks" and .conclusion == "FAILURE")] | length > 0)
		| "\(.headRefName)\t#\(.number) \(.title)"' |
	while IFS=$'\t' read -r head line; do
		if [ -z "$branch" ] || [ "$head" = "$branch" ]; then
			echo "$line ($head)"
		fi
	done

if [ -z "$branch" ]; then
	# The newest 200 pushes to main: every workflow that runs on one has
	# a finished run among them, unless it has not run for that long.
	gh run list --branch main --event push -L 200 --json workflowName,status,conclusion,headSha,databaseId \
		--jq '[.[] | select(.status == "completed" and .conclusion != "cancelled" and .conclusion != "skipped")]
			| group_by(.workflowName)[]
			| first
			| select(.conclusion != "success")
			| "main: \(.workflowName) \(.conclusion) at \(.headSha[0:9]) (run \(.databaseId))"'
fi
