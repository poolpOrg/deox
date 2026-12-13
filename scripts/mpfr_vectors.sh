#!/bin/sh
# Builds scripts/mpfr_vectors.c against the system's MPFR and GMP and
# writes std/math/bigfloat/testdata/mpfr.txt, the reference results of
# std/math/bigfloat's arithmetic (docs/bigfloat.md, step 2). With
# -v OP PREC MODE it prints that block's cases instead.
set -eu
cd "$(dirname "$0")/.."
bin=$(mktemp)
trap 'rm -f "$bin"' EXIT
${CC:-cc} -std=c11 -O2 -Wall -Wextra -o "$bin" scripts/mpfr_vectors.c -lmpfr -lgmp
if [ $# -gt 0 ]; then
	"$bin" "$@"
else
	mkdir -p std/math/bigfloat/testdata
	"$bin" > std/math/bigfloat/testdata/mpfr.txt
fi
