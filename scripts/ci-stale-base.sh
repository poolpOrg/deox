#!/usr/bin/env bash
# Whether a pull request's run tests it merged into main as it is now.
#
#   scripts/ci-stale-base.sh BASE PR < FILES
#
# BASE is the commit the run's merge was made on (refs/pull/PR/merge's
# first parent), FILES the pull request's changed paths, a path a line.
# It prints one line saying how many of main's commits BASE is behind
# main's tip (the compare's ahead_by: main's merges, and the commits of
# the few merged branches it holds) and which files both sides touched,
# and exits
#   0  BASE is main's tip, or behind it with no file in common;
#   1  behind it, with a file in common: the run did not test what
#      merges, and the pull request should take main first;
#   2  it could not tell (no main, no compare): said, and not a failure
#      of the pull request's (ci.yml's step lets it pass).
#
# Why: a pull request's run tests refs/pull/PR/merge, which GitHub makes
# when the head is pushed and does not remake when main moves; a ready
# mark, which pushes nothing, reused it, and on 30 December 30 of 54
# ready runs tested a base 1 to 6 merges behind main, 8 of them with a
# file main's missed merges also changed (the CI optimizer's note,
# ci-stale-merge-base.md; a GET of the pull request does not remake it).
# ci.yml's changes job runs this on a ready pull request's run, and the
# notes folder's ready.sh before it marks one ready. Needs GH_TOKEN (or
# a gh login) for the compare, and REPO (default poolpOrg/deox).
set -uo pipefail
base=${1:?usage: scripts/ci-stale-base.sh BASE PR < FILES}
pr=${2:?usage: scripts/ci-stale-base.sh BASE PR < FILES}
repo=${REPO:-poolpOrg/deox}
pr_files=$(grep . | LC_ALL=C sort -u)

# say KIND LINE: the line on standard output, and in a GitHub run an
# annotation of KIND and a line of the step's summary.
say() {
	echo "$2"
	if [ -n "${GITHUB_ACTIONS:-}" ]; then
		echo "::$1 title=the run's base and main::$2" >&2
		[ -z "${GITHUB_STEP_SUMMARY:-}" ] || printf '%s\n\n' "$2" >> "$GITHUB_STEP_SUMMARY"
	fi
}

tip=$(git ls-remote origin refs/heads/main 2> /dev/null | cut -f1)
if [ -z "$tip" ]; then
	say warning "#$pr: main's tip could not be read: the run's base ${base:0:9} is not compared with it."
	exit 2
fi
if [ "$base" = "$tip" ]; then
	say notice "#$pr is tested merged into main's tip ${tip:0:9}."
	exit 0
fi
# The merges main took since BASE and the files they changed, in one
# call: main's history is not in a shallow checkout.
cmp=$(gh api "repos/$repo/compare/$base...$tip" --jq '"\(.status) \(.ahead_by) \(.files | length)", (.files[].filename)' 2> /dev/null)
read -r status ahead nfiles <<< "$(head -1 <<< "$cmp")"
if [ -z "$cmp" ] || [ "$status" != ahead ]; then
	say warning "#$pr: its run's base ${base:0:9} is not behind main's tip ${tip:0:9} (${status:-no compare}): not compared."
	exit 2
fi
main_files=$(tail -n +2 <<< "$cmp" | LC_ALL=C sort -u)
both=$(LC_ALL=C comm -12 <(echo "$pr_files") <(echo "$main_files") | paste -sd' ')
more=
[ "${nfiles:-0}" -lt 300 ] || more=" (main's compare lists 300 files at most: there may be more)"
commits=commits
[ "$ahead" != 1 ] || commits=commit
if [ -z "$both" ]; then
	say warning "#$pr is tested merged into ${base:0:9}, $ahead $commits behind main's tip ${tip:0:9}; files both sides touched: none$more."
	exit 0
fi
say error "#$pr is tested merged into ${base:0:9}, $ahead $commits behind main's tip ${tip:0:9}; files both sides touched: $both$more. The run did not test what would merge. Merge origin/main into the pull request and push (rule 25's reason: its ready run tested a stale base that overlaps), and the reviewers confirm the new head."
exit 1
