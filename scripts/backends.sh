#!/usr/bin/env bash
# Build every example and every program of the tutorial with both
# backends and compare what the two executables print.
#
# A program the C backend builds must build under the LLVM backend, and
# the two must print the same and end the same when run with no
# argument and no input: most examples then print their usage, the
# tutorial's programs do what their page shows. Addresses and durations
# are taken out of the output first, and a program still running after
# $BACKENDS_TIMEOUT seconds (a server waiting for a connection) is
# stopped under both.
#
#   scripts/backends.sh [./aljuna]
#   BACKENDS_SKIP='chat|fetch'   programs not to compare, a regular
#                                expression on the name without .aj
#   BACKENDS_TIMEOUT=10
set -uo pipefail

driver=${1:-./aljuna}
skip=${BACKENDS_SKIP:-}
limit=${BACKENDS_TIMEOUT:-10}

out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT

# What differs from run to run in a correct program: addresses, and how
# long something took. The end of a unit is spelled out, not \b, which
# BSD sed (macOS's) does not read as a word boundary.
normal() {
	sed -E 's/0x[0-9a-f]+/0x/g; s/[0-9]+(\.[0-9]+)? ?(ns|µs|us|ms|s)([^[:alnum:]_]|$)/T\3/g' | head -200
}

# run BIN: the first lines of what it prints, and how it ended.
run() {
	local status
	(cd "$out" && exec timeout "$limit" "$1" < /dev/null 2>&1) | normal
	status=${PIPESTATUS[0]}
	echo "exit status $status"
}

built_c=0
built_llvm=0
same=0
failed=()
for src in examples/*.aj examples/*/ docs/tutorial/code/*.aj; do
	name=$(basename "$src" .aj)
	if [ -n "$skip" ] && printf '%s\n' "$name" | grep -Eq -- "^($skip)\$"; then
		echo "skipped: $src"
		continue
	fi
	tag=$(printf '%s' "$src" | tr '/.' '__')
	if ! "$driver" build -o "$out/$tag.c" "$src" > "$out/$tag.cerr" 2>&1; then
		# Not this script's business: a program that needs a library
		# this machine lacks, or a page's example of an error.
		echo "not built by the C backend: $src: $(head -1 "$out/$tag.cerr" | cut -c1-120)"
		continue
	fi
	built_c=$((built_c + 1))
	if ! "$driver" build -backend=llvm -o "$out/$tag.l" "$src" > "$out/$tag.lerr" 2>&1; then
		echo "--- FAIL: $src: the LLVM backend does not build it:"
		head -5 "$out/$tag.lerr" | cut -c1-200 | sed 's/^/    /'
		failed+=("$src (build)")
		continue
	fi
	built_llvm=$((built_llvm + 1))
	run "$out/$tag.c" > "$out/$tag.cout"
	run "$out/$tag.l" > "$out/$tag.lout"
	if cmp -s "$out/$tag.cout" "$out/$tag.lout"; then
		same=$((same + 1))
	else
		echo "--- FAIL: $src: the backends' programs print differently (C, then LLVM):"
		diff "$out/$tag.cout" "$out/$tag.lout" | head -20 | sed 's/^/    /'
		failed+=("$src (output)")
	fi
	rm -f "$out/$tag.c" "$out/$tag.l"
done

echo
echo "backends: $built_c programs built by the C backend, $built_llvm of them by the LLVM backend, $same print the same"
if [ "${#failed[@]}" -gt 0 ]; then
	printf '  failed: %s\n' "${failed[@]}"
	exit 1
fi
if [ "$built_c" -eq 0 ]; then
	echo "no program was built" >&2
	exit 1
fi
