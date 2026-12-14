#!/usr/bin/env bash
# Build every example and every program of the tutorial with both
# backends and compare what the two executables print.
#
# A program the C backend builds must build under the LLVM backend, and
# the two must print the same and end the same when run with no
# argument and no input: most examples then print their usage, the
# tutorial's programs do what their page shows. Addresses and durations
# are taken out of the output first. A program still running after
# $BACKENDS_TIMEOUT seconds is stopped, and that is a failure, "timed
# out", naming the backend or both: two stopped runs print the same and
# compare nothing (examples/ray.dx passed so on a loaded runner and
# failed on a quiet one, #1635, #1674). The exception is a program that
# waits by design, a server for a connection, named in waits: there
# both stopped with the same output is agreement. A program that
# computes for long with no argument is compared on the smaller run it
# already takes (args_for), so its default run is not exercised here.
# One that took over half the limit is a warning, and the slowest are
# listed with their seconds under each backend, the margin the limit
# has. cmd/deox's TestBackendsAgreeOnExamples holds the same lists.
#
#   scripts/backends.sh [./deox]
#   BACKENDS_SKIP='chat|fetch'   programs not to compare, a regular
#                                expression on the name without .dx
#   BACKENDS_TIMEOUT=10
set -uo pipefail

driver=${1:-./deox}
skip=${BACKENDS_SKIP:-}
limit=${BACKENDS_TIMEOUT:-10}
# The programs that wait by design, by name without .dx, as a regular
# expression of names joined by |. None today: run with no argument,
# every example that serves (http, chat, kv, fetch, todo and the rest)
# prints its usage and ends (14 December, both backends, none stopped).
waits=${BACKENDS_WAITS:-}

out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT

# What differs from run to run in a correct program: addresses, and how
# long something took. The end of a unit is spelled out, not \b, which
# BSD sed (macOS's) does not read as a word boundary.
normal() {
	sed -E 's/0x[0-9a-f]+/0x/g; s/[0-9]+(\.[0-9]+)? ?(ns|µs|us|ms|s)([^[:alnum:]_]|$)/T\3/g' | head -200
}

# args_for SRC: the arguments SRC is compared with: a smaller run it
# already takes, for a program that computes for long; none for the
# others. examples/ray.dx renders 1200 by 675 at 64 samples by default,
# 7.2 s with the C backend on an idle 32-thread machine, and 160 by 90
# at 8 in 20 ms.
args_for() {
	case "$1" in
	examples/ray.dx) echo "160 90 8" ;;
	esac
}

# run BIN ARGS...: the first lines of what it prints, and how it ended;
# how many seconds it took goes to BIN.secs.
run() {
	local status bin=$1 start=$SECONDS
	shift
	(cd "$out" && exec timeout "$limit" "$bin" "$@" < /dev/null 2>&1) | normal
	status=${PIPESTATUS[0]}
	echo "exit status $status"
	echo $((SECONDS - start)) > "$bin.secs"
}

# timed_out OUT: whether the run whose output is OUT ran out of the limit.
timed_out() {
	[ "$(tail -1 "$1")" = "exit status 124" ]
}

built_c=0
built_llvm=0
same=0
failed=()
for src in examples/*.dx examples/*/ docs/tutorial/code/*.dx; do
	name=$(basename "$src" .dx)
	if [ -n "$skip" ] && grep -Eq -- "^($skip)\$" <<< "$name"; then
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
	read -r -a args <<< "$(args_for "$src")"
	run "$out/$tag.c" ${args[@]+"${args[@]}"} > "$out/$tag.cout"
	run "$out/$tag.l" ${args[@]+"${args[@]}"} > "$out/$tag.lout"
	csecs=$(cat "$out/$tag.c.secs") lsecs=$(cat "$out/$tag.l.secs")
	if ! timed_out "$out/$tag.cout" || ! timed_out "$out/$tag.lout"; then
		echo "$((csecs > lsecs ? csecs : lsecs)) $src C ${csecs} s, LLVM ${lsecs} s" >> "$out/times"
	fi
	waiting=0
	if [ -n "$waits" ] && grep -Eq -- "^($waits)\$" <<< "$name"; then
		waiting=1
	fi
	if { timed_out "$out/$tag.cout" || timed_out "$out/$tag.lout"; } &&
		! { [ "$waiting" = 1 ] && timed_out "$out/$tag.cout" && timed_out "$out/$tag.lout"; }; then
		which=C
		timed_out "$out/$tag.cout" || which=LLVM
		timed_out "$out/$tag.cout" && timed_out "$out/$tag.lout" && which="C and the LLVM"
		echo "--- FAIL: $src: timed out after ${limit} s under the $which backend (C ${csecs} s, LLVM ${lsecs} s)"
		failed+=("$src (timed out)")
	elif cmp -s "$out/$tag.cout" "$out/$tag.lout"; then
		same=$((same + 1))
		if ! timed_out "$out/$tag.cout" && { [ $((csecs * 2)) -gt "$limit" ] || [ $((lsecs * 2)) -gt "$limit" ]; }; then
			echo "::warning title=backends.sh::$src took ${csecs} s (C) and ${lsecs} s (LLVM) of the ${limit} s limit"
		fi
	else
		echo "--- FAIL: $src: the backends' programs print differently (C, then LLVM):"
		diff "$out/$tag.cout" "$out/$tag.lout" | head -20 | sed 's/^/    /'
		failed+=("$src (output)")
	fi
	rm -f "$out/$tag.c" "$out/$tag.l" "$out/$tag.c.secs" "$out/$tag.l.secs"
done

echo
if [ -s "$out/times" ]; then
	echo "slowest, of the ${limit} s limit (whole seconds; a program that waits, stopped under both, not counted):"
	sort -rn "$out/times" | head -5 | cut -d' ' -f2- | sed 's/^/  /'
fi
echo "backends: $built_c programs built by the C backend, $built_llvm of them by the LLVM backend, $same print the same"
if [ "${#failed[@]}" -gt 0 ]; then
	printf '  failed: %s\n' "${failed[@]}"
	exit 1
fi
if [ "$built_c" -eq 0 ]; then
	echo "no program was built" >&2
	exit 1
fi
