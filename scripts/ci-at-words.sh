#!/bin/bash
# A pull request's title and commit messages, held to the rule that a
# word starting with an at-sign is written in backticks: on GitHub a
# bare one notifies the account of that name, and a squash merge's
# commit is the pull request's title and its commits' messages.
#
#   scripts/ci-at-words.sh PR       a pull request of $GITHUB_REPOSITORY
#   scripts/ci-at-words.sh -        the text on standard input
#
# The rule is .claude/skills/deox-lead/ghsafe.py's, which writes the
# backticks: a line it would change is a line that breaks the rule.
# Emails (a Co-Authored-By trailer's) and words inside backticks or a
# fenced block are left alone. Exits 1, naming each line, if any does.
set -euo pipefail
cd "$(dirname "$0")/.."
repo=${GITHUB_REPOSITORY:-poolpOrg/deox}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# api ARGS...: gh api, tried three times a few seconds apart, since
# GitHub answers 5xx now and then for a moment (a 503 failed #1757's
# lint job), or a connection drops; a 4xx, such as a missing pull
# request, is not retried. Each try writes a file of its own, printed
# only when it succeeded, so a paginated call that failed after its
# first pages does not print them twice.
api() {
	local try err
	for try in 1 2 3; do
		if gh api "$@" > "$tmp/out" 2> "$tmp/err"; then
			cat "$tmp/out"
			return 0
		fi
		err=$(cat "$tmp/err")
		echo "gh api $1 failed (try $try of 3): $err" >&2
		grep -qE 'HTTP 5[0-9][0-9]|timeout|deadline|connection|EOF' <<< "$err" || return 1
		[ "$try" = 3 ] || sleep $((try * 5))
	done
	return 1
}

if [ "${1:-}" = - ]; then
	cat > "$tmp/text"
elif [ -n "${1:-}" ]; then
	{
		api "repos/$repo/pulls/$1" --jq '.title'
		api "repos/$repo/pulls/$1/commits?per_page=100" --paginate --jq '.[] | .commit.message'
	} > "$tmp/text"
else
	sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//' >&2
	exit 2
fi

python3 -I .claude/skills/deox-lead/ghsafe.py < "$tmp/text" > "$tmp/safe"
if ! cmp -s "$tmp/text" "$tmp/safe"; then
	echo "a word starting with an at-sign is not in backticks (GitHub would notify that account); write it \`like this\`:" >&2
	diff "$tmp/text" "$tmp/safe" | sed -n 's/^< /  /p' >&2
	exit 1
fi
