#!/usr/bin/env bash
# ci-dispatch-merge.sh: in a checkout of a branch, the branch merged into
# main's tip (origin/main), the merge checked out: HEAD^1 is main's tip
# and HEAD^2 the branch, as in a pull request's refs/pull/N/merge. For
# ci.yml's quick dispatch (.github/actions/dispatch-merge), which then
# runs a ready run's jobs on what a ready run would test, and on a main
# no older than the dispatch (no stale base, #2369). A conflict fails,
# naming main's tip: the branch takes main first (rule 25).
#
# With CI_DISPATCH_MAIN, that sha of main instead of its tip: the
# changes job merges with the tip and says which (dispatch_main), and
# every other job merges onto the same one, so the run tests one tree
# even when main moves while it runs.
#
#   [CI_DISPATCH_MAIN=SHA] scripts/ci-dispatch-merge.sh
set -euo pipefail

head=$(git rev-parse HEAD)
# The history the merge base needs: the checkout is shallow. Without
# blobs when the server allows it; they come as the merge reads them.
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
	git fetch -q --no-tags --filter=blob:none --unshallow origin 2> /dev/null || git fetch -q --no-tags --unshallow origin
fi
if [ -n "${CI_DISPATCH_MAIN:-}" ]; then
	git fetch -q --no-tags origin "$CI_DISPATCH_MAIN"
	main=$(git rev-parse "$CI_DISPATCH_MAIN^{commit}")
else
	git fetch -q --no-tags origin +refs/heads/main:refs/remotes/origin/main
	main=$(git rev-parse origin/main)
fi
git checkout -q --detach "$main"
if ! git -c user.name="deox CI" -c user.email="ci@deox.invalid" merge -q --no-ff --no-edit -m "Merge ${head:0:9} into main's tip ${main:0:9} (a quick dispatch)" "$head"; then
	git merge --abort 2> /dev/null || true
	echo "::error title=draft verdict (dispatch)::the branch (${head:0:9}) does not merge into main's ${main:0:9} without conflicts: merge origin/main into it first"
	exit 1
fi
whose="main's tip ${main:0:9}"
[ -z "${CI_DISPATCH_MAIN:-}" ] || whose="main's ${main:0:9} (the changes job's)"
echo "quick dispatch: ${head:0:9} merged into $whose as $(git rev-parse --short HEAD)"
