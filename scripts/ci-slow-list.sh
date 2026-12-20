#!/usr/bin/env bash
# Puts the newest slow list into scripts/ci-slow-tests.txt: the one the
# report job of ci.yml's latest full run made from that run's times (the
# artifact slow-tests), on main or, under a merge queue, a merge group
# for main (gh-readonly-queue/main/..., whose push to main is not run
# again), else the file in the tree stays. The quick
# tier skips the tests it lists; the report names them under the merges
# its run covers. Needs GH_TOKEN with actions: read and GITHUB_REPOSITORY.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2
repo=${GITHUB_REPOSITORY:-poolpOrg/deox}
dir=${RUNNER_TEMP:-/tmp}/slow-list.$$
run=$(gh api "repos/$repo/actions/artifacts?name=slow-tests&per_page=20" \
	--jq '[.artifacts[] | select(.expired | not) | select(.workflow_run.head_branch == "main" or (.workflow_run.head_branch | startswith("gh-readonly-queue/main/")))][0].workflow_run.id // empty' 2> /dev/null)
# The list's format, its "One test a line:" line: main's list is taken
# only in the format the tree reads. A change of format (#1882's pr
# column) keeps the tree's list on its pull request, and on main until
# main's report has made one in it; main's would read as another.
format() { grep -m1 '^# One test a line:' "$1"; }
if [ -n "$run" ] && gh run download "$run" -R "$repo" -n slow-tests -D "$dir" > /dev/null 2>&1 &&
	[ -s "$dir/slow-tests.txt" ] &&
	[ "$(format "$dir/slow-tests.txt")" = "$(format scripts/ci-slow-tests.txt)" ]; then
	cp "$dir/slow-tests.txt" scripts/ci-slow-tests.txt
	echo "the slow list of run $run on main: $(grep -vc '^#' scripts/ci-slow-tests.txt) tests" >&2
elif [ -s "$dir/slow-tests.txt" ]; then
	echo "the slow list of run $run on main is in another format than the tree's: the tree's, $(grep -vc '^#' scripts/ci-slow-tests.txt) tests" >&2
else
	echo "no slow list from main: the tree's, $(grep -vc '^#' scripts/ci-slow-tests.txt) tests" >&2
fi
exit 0
