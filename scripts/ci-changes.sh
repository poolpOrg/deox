#!/usr/bin/env bash
# Say whether a push needs the long jobs.
#
# A push that touches only prose or editor support cannot change what
# the driver's and the backends' suites show. ci.yml ignores such a
# push and prose.yml runs for it; a push that touches prose and
# something else starts both, and prose.yml asks this script whether to
# stop at once: it stops when a path that is not prose is among the
# changed ones, and runs when it cannot tell (an unknown range, no
# list, an error), since ci.yml may not have been started.
#
#   scripts/ci-changes.sh BEFORE AFTER     two commits
#   scripts/ci-changes.sh -                the changed paths on stdin
#   scripts/ci-changes.sh --paths          the list, one pattern a line
#
# It prints `heavy=true` (a path outside the list changed), `heavy=false`
# (none did) or `heavy=unknown`, and the reason on stderr.
# In a workflow: ... | scripts/ci-changes.sh - >> "$GITHUB_OUTPUT".
set -uo pipefail

# What no test outside the short jobs reads, as the patterns of a
# workflow's `paths`: the same lines are ci.yml's paths-ignore and
# prose.yml's paths, and `scripts/test.sh ci-job lint` fails when the
# three differ. The pages under docs/ are checked by internal/tutorial
# and the grammar by ./editors. The programs under docs/
# (docs/**/code/*.dx) are inputs of the backends' suite and are not
# here, nor are README.md and SPEC.md, which the driver's and the
# backends' tests read. The website under htdocs/ is checked by
# `scripts/test.sh ci-job prose`, which rebuilds it from the tree.
patterns='docs/**/*.md
editors/**
htdocs/**
CONTRIBUTING.md
SYNTAX.md
LICENSE
.gitignore
.github/workflows/platforms.yml
.github/workflows/release.yml'

if [ "${1:-}" = "--paths" ]; then
	printf '%s\n' "$patterns"
	exit 0
fi

light() {
	local pattern glob
	while IFS= read -r pattern; do
		# A workflow's ** is any run of directories; a shell pattern's
		# * already crosses them.
		glob=${pattern//\*\*\//}
		glob=${glob//\*\*/*}
		# shellcheck disable=SC2254 # the pattern is one
		case "$1" in
		$glob) return 0 ;;
		esac
	done <<< "$patterns"
	return 1
}

heavy() {
	echo "the long jobs run: $1" >&2
	echo "heavy=true"
	exit 0
}

unknown() {
	echo "what changed is not known: $1" >&2
	echo "heavy=unknown"
	exit 0
}

if [ "${1:-}" = "-" ]; then
	paths=$(cat)
else
	before=${1:-}
	after=${2:-}
	if [ -z "$before" ] || [ -z "$after" ]; then
		unknown "no range was given"
	fi
	case "$before" in
	*[!0]*) ;;
	*) unknown "a new branch: there is no commit to compare with" ;;
	esac
	# The checkout is shallow: fetch the other end of the range, alone.
	if ! git cat-file -e "$before^{commit}" 2> /dev/null; then
		git fetch -q --depth=1 origin "$before" 2> /dev/null || unknown "$before cannot be fetched (a forced push?)"
	fi
	paths=$(git diff --name-only "$before" "$after" 2> /dev/null) || unknown "git diff $before $after failed"
fi

if [ -z "$paths" ]; then
	unknown "no path was listed"
fi
while IFS= read -r path; do
	if ! light "$path"; then
		heavy "$path changed"
	fi
done <<< "$paths"
echo "only prose and editor support changed: the long jobs are skipped" >&2
printf '%s\n' "$paths" | sed 's/^/  /' >&2
echo "heavy=false"
