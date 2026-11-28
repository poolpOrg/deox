#!/bin/sh
# setup.sh: prepare EVAL_ROOT for the runs of docs/eval/agent-cdc.md.
#
#   EVAL_ROOT/ref          the Go library at v2.0.0, read only
#   EVAL_ROOT/vectors      the public test vectors, read only
#   EVAL_ROOT/.grading     the held-out vectors
#   EVAL_ROOT/deox-docs    SPEC.md, SYNTAX.md, docs/ and std/ of this tree
#   EVAL_ROOT/bin/deox     deox built from this tree
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../.." && pwd)
: "${EVAL_ROOT:=${TMPDIR:-/tmp}/deox-eval-cdc}"
mkdir -p "$EVAL_ROOT"
cd "$EVAL_ROOT"

if [ ! -d ref ]; then
	git clone -q --branch v2.0.0 --depth 1 https://github.com/PlakarKorp/go-cdc-chunkers ref
	rm -rf ref/.git
	chmod -R a-w ref
fi

if [ ! -d vectors ]; then
	tmp=$(mktemp -d)
	(cd "$here/refdump" && go run . "$tmp")
	mv "$tmp/public" vectors
	mkdir -p .grading && mv "$tmp/hidden" .grading/hidden
	cp -R vectors .grading/public
	rmdir "$tmp"
	chmod -R a-w vectors
fi

if [ ! -d deox-docs ]; then
	mkdir deox-docs
	cp -R "$repo/SPEC.md" "$repo/SYNTAX.md" "$repo/docs" "$repo/std" deox-docs/
	chmod -R a-w deox-docs
fi

mkdir -p bin
(cd "$repo" && go build -o "$EVAL_ROOT/bin/deox" ./cmd/deox)
git -C "$repo" rev-parse HEAD > bin/deox.commit
echo "EVAL_ROOT=$EVAL_ROOT"
