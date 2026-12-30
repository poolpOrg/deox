#!/usr/bin/env bash
# ci-dispatch-merge.sh: in a checkout of a branch, the branch merged into
# main's tip (origin/main), the merge checked out: HEAD^1 is main's tip
# and HEAD^2 the branch, as in a pull request's refs/pull/N/merge. For
# ci.yml's quick dispatch (.github/actions/dispatch-merge), which then
# runs a ready run's jobs on what a ready run would test, and on a main
# no older than the dispatch (no stale base, #2369). A conflict fails,
# naming main's tip: the branch takes main first (rule 25).
#
#   scripts/ci-dispatch-merge.sh
set -euo pipefail

head=$(git rev-parse HEAD)
# The history the merge base needs: the checkout is shallow. Without
# blobs when the server allows it; they come as the merge reads them.
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
	git fetch -q --no-tags --filter=blob:none --unshallow origin 2> /dev/null || git fetch -q --no-tags --unshallow origin
fi
git fetch -q --no-tags origin +refs/heads/main:refs/remotes/origin/main
main=$(git rev-parse origin/main)
git checkout -q --detach "$main"
if ! git -c user.name="deox CI" -c user.email="ci@deox.invalid" merge -q --no-ff --no-edit -m "Merge ${head:0:9} into main's tip ${main:0:9} (a quick dispatch)" "$head"; then
	git merge --abort 2> /dev/null || true
	echo "::error title=draft verdict (dispatch)::the branch (${head:0:9}) does not merge into main's tip ${main:0:9} without conflicts: merge origin/main into it first"
	exit 1
fi
echo "quick dispatch: ${head:0:9} merged into main's tip ${main:0:9} as $(git rev-parse --short HEAD)"
