#!/usr/bin/env bash
# ci-stale-merge.sh: in a pull request's run, warns when main has changed
# CI files (scripts/, .github/) since the main this run's merge commit was
# made with. A run tests the merge commit it started on: a re-run runs
# that same commit, and GitHub remakes refs/pull/N/merge after main moves
# only at its next mergeability check, so a ready_for_review soon after
# may run the old one too. A CI change on main since is not in it. #2091's
# ready run tested a merge with main from before #2089, so the guard row
# #2089 added did not run there.
#
# A warning, never a failure: most runs are on a current enough merge,
# and only who reads the run before merging needs to know. A push to the
# pull request, or a merge of main into it, makes a new merge.
#
#   GH_TOKEN, REPO (owner/name)   for the API
#   CI_MERGE_BASE                 the merge's main parent (default: HEAD^1,
#                                 which the checkout's depth of 2 holds)
#   CI_STALE_ANY=1                warn when main has moved at all, CI files
#                                 or not: for a job that reads the whole
#                                 tree (prose.yml's: ./editors parses every
#                                 .dx; #2156's ready run tested a merge
#                                 from before #2158's fix, and went red)
set -uo pipefail

base=${CI_MERGE_BASE:-$(git rev-parse -q --verify 'HEAD^1')} || base=
if [ -z "$base" ]; then
	echo "not a merge commit: no merge base to compare with main"
	exit 0
fi
if ! head=$(gh api "repos/$REPO/commits/main" --jq .sha 2> /dev/null) || [ -z "$head" ]; then
	echo "main's head could not be read: not compared"
	exit 0
fi
if [ "$base" = "$head" ]; then
	echo "this run's merge is with main's head ($head)"
	exit 0
fi
if [ "${CI_STALE_ANY:-0}" = 1 ]; then
	echo "::warning title=Stale merge::this run tests a merge with main at ${base:0:9}; main has moved to $(printf '%.9s' "$head") since, and this job reads the whole tree: a re-run tests the same merge; push to the pull request, or merge main into it, for a run on main's head"
	exit 0
fi
# The compare lists at most 300 files: a main that changed more since
# names the CI files among those.
if ! files=$(gh api "repos/$REPO/compare/$base...$head" --jq '.files[].filename' 2> /dev/null); then
	echo "the compare of $base with main's head could not be read: not compared"
	exit 0
fi
ci=$(grep -E '^(scripts|\.github)/' <<< "$files" | LC_ALL=C sort -u | paste -sd' ')
if [ -z "$ci" ]; then
	echo "this run's merge is with main at $base; main has moved to $head since, changing no CI file"
	exit 0
fi
echo "::warning title=CI scripts::this run tests a merge with main at ${base:0:9}; main ($(printf '%.9s' "$head")) has changed CI files since ($ci): push to the pull request, or merge main into it, for a run on them"
exit 0
