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
