#!/bin/bash
# The standard library type-checked for every target the driver builds
# for: `deox check -target T DIR` for each target and each directory of
# std that holds .dx files. No compiler or system for the target is
# needed. A file built only for another target (an @build condition, a
# _linux.dx) is checked by nobody's own machine: a change to std that
# misses one passes every other job (seven lines in four files escaped
# #608 step 9d, #1020).
#
#   scripts/ci-cross-targets.sh [DEOX] [TARGET...]
#
# DEOX is the driver (default: deox on the PATH); the targets default to
# all of them. Four checks at once ($JOBS). A package that is not
# built for a target ("no .dx files in DIR for T": its files' @build
# lines leave that target out, as std/os's do none/*) is not checked
# there, and counted. Any other failure must be listed in
# scripts/cross-targets.txt, one "target dir reason" a line, with its
# issue. It exits 1 on a failure the list does not hold, printing its
# first errors, and on a listed one that no longer fails, so that the
# list stays what is true. -update rewrites the list's lines for the targets
# checked, keeping the reasons of the lines that stay.
set -euo pipefail
cd "$(dirname "$0")/.."
update=0
[ "${1:-}" = -update ] && { update=1; shift; }
deox=${1:-deox}
[ $# -gt 0 ] && shift
if [ $# -gt 0 ]; then
	targets=("$@")
else
	targets=(none/arm none/riscv32 none/riscv64 linux/arm64 linux/386 linux/arm linux/riscv64 linux-musl/amd64 darwin/arm64 darwin/amd64 windows/amd64 wasi/wasm32 android/arm64 ios/arm64 freebsd/amd64 openbsd/amd64 netbsd/amd64)
fi
list=scripts/cross-targets.txt
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export DEOX="$deox" TMPD="$tmp"

find std -name '*.dx' -printf '%h\n' | LC_ALL=C sort -u > "$tmp/dirs"
# shellcheck disable=SC2016 # the script expands in sh, from its arguments
for t in "${targets[@]}"; do
	sed "s|^|$t |" "$tmp/dirs"
done | xargs -P "${JOBS:-4}" -L 1 sh -c '
	out="$TMPD/$(printf "%s_%s" "$0" "$1" | tr / _).err"
	if timeout 300 "$DEOX" check -target "$0" "$1" > "$out" 2>&1; then
		rm -f "$out"
	elif head -1 "$out" | grep -q ": no \.dx files in .* for $0\$"; then
		echo "skip $0 $1"
	else
		echo "fail $0 $1"
	fi
' > "$tmp/results"
sed -n 's/^fail //p' "$tmp/results" | LC_ALL=C sort > "$tmp/failed"
skipped=$(grep -c '^skip ' "$tmp/results" || true)

{ grep -v '^#' "$list" || true; } | { grep . || true; } | cut -d' ' -f1,2 | LC_ALL=C sort > "$tmp/listed"
# Only the lines of the targets checked.
printf '%s \n' "${targets[@]}" > "$tmp/tpat"
grep -F -f "$tmp/tpat" "$tmp/listed" > "$tmp/want" || true

if [ "$update" -eq 1 ]; then
	{
		grep -v -F -f "$tmp/tpat" "$list" || true
		while read -r t d; do
			r=$(awk -v t="$t" -v d="$d" '$1 == t && $2 == d { $1 = ""; $2 = ""; sub(/^  /, ""); print; exit }' "$list")
			echo "$t $d ${r:-REASON}"
		done < "$tmp/failed"
	} > "$tmp/new"
	mv "$tmp/new" "$list"
	echo "$list rewritten for: ${targets[*]}" >&2
	exit 0
fi

status=0
new=$(LC_ALL=C comm -23 "$tmp/failed" "$tmp/want")
if [ -n "$new" ]; then
	echo "std does not type-check for these targets (scripts/cross-targets.txt does not expect it):"
	while read -r t d; do
		echo "== deox check -target $t $d"
		head -5 "$tmp/$(printf '%s_%s' "$t" "$d" | tr / _).err" | sed "s|$PWD/||g"
	done <<< "$new"
	status=1
fi
stale=$(LC_ALL=C comm -13 "$tmp/failed" "$tmp/want")
if [ -n "$stale" ]; then
	echo "these now type-check: take them off scripts/cross-targets.txt:"
	while read -r line; do echo "  $line"; done <<< "$stale"
	status=1
fi
[ "$status" -eq 0 ] && echo "std type-checks for ${#targets[@]} targets: $(wc -l < "$tmp/dirs") directories each, $skipped not built for their target, $(wc -l < "$tmp/want") failing as scripts/cross-targets.txt lists"
exit "$status"
