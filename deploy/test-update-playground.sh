#!/bin/sh
# deploy/test-update-playground.sh: tries what update-playground.sh does
# about the disk, on a state directory made for the purpose: no server,
# no root, no build. From the repository's root:
#
#	sh deploy/test-update-playground.sh
#
# It makes a build cache of one-megabyte entries with times a minute
# apart, and checks that the cache is cut back to its newest entries
# when it is over its cap and left alone when it is not, that the module
# cache and what Go keeps beside the entries stay, and that a build is
# refused, with a warning, on a disk under the margin that cutting the
# cache back does not free.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failed=0
fail() {
	echo "FAIL: $*" >&2
	failed=1
}

# A cache of n entries of 1 MiB, the first the oldest.
make_cache() {
	state=$1
	mkdir -p "$state/cache" "$state/go/pkg/mod" "$state/out"
	echo "the cache's own notes" >"$state/cache/README"
	head -c 2097152 /dev/zero >"$state/go/pkg/mod/a-module"
	i=0
	while [ "$i" -lt "$2" ]; do
		d=$state/cache/$(printf '%02x' $((i % 4)))
		mkdir -p "$d"
		head -c 1048576 /dev/zero >"$d/entry-$i-d"
		touch -d "2026-01-01 00:00:00 UTC + $i minutes" "$d/entry-$i-d"
		i=$((i + 1))
	done
}
entries() { find "$1/cache" -mindepth 2 -type f | wc -l; }

run() { # STATE FREE_MB ARGS...: the script, as it would run on that state
	s=$1
	f=$2
	shift 2
	DEOX_BUILD_STATE=$s DEOX_BUILD_USER='' DEOX_TEST_FREE_MB=$f \
		DEOX_CACHE_CAP_MB=20 DEOX_CACHE_LOW_MB=10 DEOX_MIN_FREE_MB=1024 DEOX_WARN_FREE_MB=2048 \
		sh "$here/update-playground.sh" "$@"
}
# The functions, for the two that only a build calls.
call() { # STATE FREE_MB FUNCTION ARGS...
	s=$1
	f=$2
	shift 2
	(
		DEOX_UPDATE_SOURCED=1 DEOX_BUILD_STATE=$s DEOX_BUILD_USER='' DEOX_TEST_FREE_MB=$f
		DEOX_CACHE_CAP_MB=20 DEOX_CACHE_LOW_MB=10 DEOX_MIN_FREE_MB=1024 DEOX_WARN_FREE_MB=2048
		export DEOX_UPDATE_SOURCED DEOX_BUILD_STATE DEOX_BUILD_USER DEOX_TEST_FREE_MB
		export DEOX_CACHE_CAP_MB DEOX_CACHE_LOW_MB DEOX_MIN_FREE_MB DEOX_WARN_FREE_MB
		. "$here/update-playground.sh"
		"$@"
	)
}

# 1. Over the cap after a build: cut back to the newest entries.
make_cache "$tmp/over" 30
call "$tmp/over" 5000 trim_cache 20 >"$tmp/out" 2>&1 || fail "trim_cache failed: $(cat "$tmp/out")"
n=$(entries "$tmp/over")
[ "$n" -le 10 ] && [ "$n" -ge 9 ] || fail "30 entries of 1M over a cap of 20M: $n are left, want 9 or 10 (10M)"
[ -e "$tmp/over/cache/01/entry-29-d" ] || fail "the newest entry was deleted"
[ ! -e "$tmp/over/cache/00/entry-0-d" ] || fail "the oldest entry was kept"
[ -e "$tmp/over/cache/README" ] || fail "the cache's README was deleted"
[ -e "$tmp/over/go/pkg/mod/a-module" ] || fail "the module cache was touched"
grep -q 'cut back' "$tmp/out" || fail "trim_cache did not say what it did: $(cat "$tmp/out")"

# 2. Under the cap: left alone, and nothing said.
make_cache "$tmp/under" 12
call "$tmp/under" 5000 trim_cache 20 >"$tmp/out" 2>&1
[ "$(entries "$tmp/under")" = 12 ] || fail "a cache under its cap was trimmed: $(entries "$tmp/under") of 12 left"
[ ! -s "$tmp/out" ] || fail "trim_cache spoke of a cache under its cap: $(cat "$tmp/out")"

# 3. `trim` by hand cuts back whatever the size.
run "$tmp/under" 5000 trim >"$tmp/out" 2>&1 || fail "update-playground trim failed"
n=$(entries "$tmp/under")
[ "$n" -le 10 ] || fail "update-playground trim left $n entries of 12, want at most 10"

# 4. Room for a build: yes with room, yes without a word between the marks.
make_cache "$tmp/room" 5
call "$tmp/room" 5000 room >"$tmp/out" 2>&1 || fail "room refused a build with 5000M free"
call "$tmp/room" 1500 room >"$tmp/out" 2>&1 || fail "room refused a build with 1500M free, over the 1024M margin"

# 5. Under the margin: the cache is cut back first, then the build is
# refused with a warning the journal keeps as one, since the disk this
# test pretends to have is as full after.
make_cache "$tmp/full" 30
if call "$tmp/full" 300 room >"$tmp/out" 2>&1; then
	fail "room allowed a build with 300M free, under the 1024M margin"
fi
grep -q '^<4>update-playground: the disk has 300M free, under the 1024M a build needs: no build is started' "$tmp/out" ||
	fail "the refusal is not the warning expected: $(cat "$tmp/out")"
[ "$(entries "$tmp/full")" -le 10 ] || fail "the cache was not cut back before the build was refused"

# 6. `disk` says what holds the disk, and that a build would be refused.
run "$tmp/full" 300 disk >"$tmp/out" 2>&1 || fail "update-playground disk failed"
grep -q 'free on the disk' "$tmp/out" && grep -q 'the build cache' "$tmp/out" && grep -q 'the module cache.*: 2M (kept)' "$tmp/out" ||
	fail "update-playground disk lacks a line: $(cat "$tmp/out")"
grep -q 'a build would be refused' "$tmp/out" || fail "update-playground disk does not say a build would be refused at 300M"
run "$tmp/room" 5000 disk >"$tmp/out" 2>&1
! grep -q 'refused' "$tmp/out" || fail "update-playground disk speaks of a refusal at 5000M"

[ "$failed" = 0 ] && echo "ok: update-playground.sh's disk logic"
exit "$failed"
