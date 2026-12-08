#!/usr/bin/env bash
# The tests of the std packages a pull request touches, and of the
# packages that import one of them directly, built with
# -fsanitize=address,undefined (LeakSanitizer on, as ASan has it on
# Linux), on the C backend and on LLVM: what the asan jobs run over all
# of std on main, for the part of std a pull request can have changed.
# #1322 passed its pull request's checks and turned main red with a
# 97-byte leak that only the main job saw; a leak in std/net/quic's
# client channels showed on LLVM alone and reached main unseen (#1363).
#
# On LLVM this covers less than on C: `deox test` hands clang the
# backend's IR without the sanitize_address attribute (`deox build`
# adds it, cmd/deox/irharden.go), so only the runtime's C and its
# allocations are instrumented: leaks and double frees, not an overflow
# or a use after free in the generated code, and UBSan never applies to
# IR. The asm lane's driver change puts the attributes on; nothing here
# changes then.
#
#   scripts/ci-asan-pr.sh DEOX FILE
#
# FILE lists the pull request's changed paths, one a line. A package is
# a directory of std with .dx files; a changed path under std/ belongs
# to the nearest such directory at or above it. When the packages and
# their direct dependents number more than $ASAN_PR_MAX (default 20),
# a change to a package most of std imports, the whole of std runs, as
# on main. With no std path changed it runs nothing and passes.
set -uo pipefail

driver=${1:?usage: ci-asan-pr.sh DEOX FILE}
files=${2:?usage: ci-asan-pr.sh DEOX FILE}
max=${ASAN_PR_MAX:-20}
export DEOX_CFLAGS="-fsanitize=address,undefined"

package_of() { # PATH: the nearest directory at or above it with .dx files
	local d=$1
	[ -d "$d" ] || d=$(dirname "$d")
	while [ "$d" != std ] && [ "$d" != . ]; do
		if compgen -G "$d/*.dx" > /dev/null; then
			echo "$d"
			return
		fi
		d=$(dirname "$d")
	done
}

declare -A pkgs=()
while read -r f; do
	case "$f" in std/*) ;; *) continue ;; esac
	p=$(package_of "$f")
	[ -n "$p" ] && pkgs[$p]=1
done < "$files"

if [ ${#pkgs[@]} -eq 0 ]; then
	echo "no std package changed: nothing to run under ASan"
	exit 0
fi
echo "changed: ${!pkgs[*]}"

# Their direct dependents: the packages with an `import "P"` of one.
declare -A run=()
for p in "${!pkgs[@]}"; do
	run[$p]=1
	while read -r f; do
		run[$(dirname "$f")]=1
	done < <(grep -rl --include='*.dx' -F "import \"${p#std/}\"" std)
done

if [ ${#run[@]} -gt "$max" ]; then
	echo "${#run[@]} packages with their direct dependents, over $max: all of std, as on main"
	failed=""
	for b in c llvm; do
		echo "+ DEOX_CFLAGS='$DEOX_CFLAGS' $driver test -backend=$b -p 4 std/..." >&2
		"$driver" test -backend="$b" -p 4 std/... || failed="$failed $b"
	done
	if [ -n "$failed" ]; then
		echo "std failed under ASan and UBSan on:$failed" >&2
		exit 1
	fi
	exit 0
fi

failed=""
for p in $(printf '%s\n' "${!run[@]}" | sort); do
	for b in c llvm; do
		echo "+ DEOX_CFLAGS='$DEOX_CFLAGS' $driver test -backend=$b $p" >&2
		"$driver" test -backend="$b" "$p" || failed="$failed $p($b)"
	done
done
if [ -n "$failed" ]; then
	echo "failed under ASan and UBSan:$failed" >&2
	exit 1
fi
echo "${#run[@]} packages passed under ASan and UBSan, on C and on LLVM"
