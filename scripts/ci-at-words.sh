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

if [ "${1:-}" = - ]; then
	cat > "$tmp/text"
elif [ -n "${1:-}" ]; then
	{
		gh api "repos/$repo/pulls/$1" --jq '.title'
		gh api --paginate "repos/$repo/pulls/$1/commits?per_page=100" --jq '.[] | .commit.message'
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
