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
# cache back does not free. Then whole runs, on a checkout of a
# repository made here: one whose fetch fails on a full disk, which
# must cut the cache back before the fetch and say why it stopped, and
# one whose build fails after adding to the cache, which the run's end
# must cut back all the same. Then the commit setup.sh records for
# deploy/, and live.py's comparison of it with main's.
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
		DEOX_SRC=$s/src DEOX_ROOT=$s/root \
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
		# shellcheck source=deploy/update-playground.sh
		. "$here/update-playground.sh"
		"$@"
	)
}

# 1. Over the cap after a build: cut back to the newest entries.
make_cache "$tmp/over" 30
call "$tmp/over" 5000 trim_cache 20 >"$tmp/out" 2>&1 || fail "trim_cache failed: $(cat "$tmp/out")"
n=$(entries "$tmp/over")
if ! { [ "$n" -le 10 ] && [ "$n" -ge 9 ]; }; then
	fail "30 entries of 1M over a cap of 20M: $n are left, want 9 or 10 (10M)"
fi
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
# The module cache holds a file of 2 MiB, which du counts as 2M on a
# tmpfs and as 3M where its directories' blocks round it up (ext4).
run "$tmp/full" 300 disk >"$tmp/out" 2>&1 || fail "update-playground disk failed"
if ! { grep -q 'free on the disk' "$tmp/out" && grep -q 'the build cache' "$tmp/out" &&
	grep -q 'the module cache.*: [23]M (kept)' "$tmp/out"; }; then
	fail "update-playground disk lacks a line: $(cat "$tmp/out")"
fi
grep -q 'a build would be refused' "$tmp/out" || fail "update-playground disk does not say a build would be refused at 300M"
run "$tmp/room" 5000 disk >"$tmp/out" 2>&1
! grep -q 'refused' "$tmp/out" || fail "update-playground disk speaks of a refusal at 5000M"

# A checkout of main as the server has one: src, cloned from a
# repository of one commit, whose origin a test may take away.
make_src() {
	state=$1
	mkdir -p "$state/root/bin"
	git init -q --bare -b main "$state/origin.git"
	git init -q -b main "$state/work"
	mkdir -p "$state/work/cmd/deox"
	echo 'package main' >"$state/work/cmd/deox/main.go"
	git -C "$state/work" add cmd
	git -C "$state/work" -c user.name=t -c user.email=t@t.invalid commit -q -m one
	git -C "$state/work" push -q "$state/origin.git" main
	git clone -q "$state/origin.git" "$state/src"
}

# 7. A full disk at fetch time: the cache is cut back first, and the
# run stops on the fetch with a warning that says what is free.
make_cache "$tmp/fetch" 30
make_src "$tmp/fetch"
git -C "$tmp/fetch/src" remote set-url origin "$tmp/fetch/gone.git"
if run "$tmp/fetch" 300 >"$tmp/out" 2>&1; then st=0; else st=$?; fi
[ "$st" = 1 ] || fail "a run whose fetch fails ends with $st, want 1"
[ "$(entries "$tmp/fetch")" -le 10 ] || fail "the cache was not cut back before the fetch: $(entries "$tmp/fetch") entries"
grep -q "^<4>update-playground: the fetch of main into $tmp/fetch/src failed, with 300M free on the disk" "$tmp/out" ||
	fail "the failed fetch is not the warning expected: $(cat "$tmp/out")"

# 8. A build that fails after adding to the cache: the run's end, the
# trap, cuts the cache back, and the run fails. The go on the PATH here
# writes 15 entries of 1 MiB, newer than any, and fails.
make_cache "$tmp/build" 12
make_src "$tmp/build"
mkdir -p "$tmp/fakebin"
cat >"$tmp/fakebin/go" <<EOF2
#!/bin/sh
i=0
while [ "\$i" -lt 15 ]; do
	head -c 1048576 /dev/zero >"$tmp/build/cache/03/built-\$i-d"
	i=\$((i + 1))
done
echo "go: the build failed" >&2
exit 1
EOF2
chmod +x "$tmp/fakebin/go"
if PATH=$tmp/fakebin:$PATH run "$tmp/build" 5000 >"$tmp/out" 2>&1; then st=0; else st=$?; fi
[ "$st" = 1 ] || fail "a run whose build fails ends with $st, the build's, want 1"
grep -q 'go: the build failed' "$tmp/out" || fail "the fake build did not run: $(cat "$tmp/out")"
n=$(entries "$tmp/build")
[ "$n" -le 10 ] || fail "the cache was not cut back after the failed build: $n entries of 27"
[ -e "$tmp/build/cache/03/built-14-d" ] || fail "the newest entry, the build's, was deleted"
if [ -e "$tmp/build/root/REVISION" ] || [ -n "$(ls "$tmp/build/root/bin")" ]; then
	fail "a failed build installed something or recorded a revision"
fi

# 9. `disk` names the commit of deploy/ setup.sh installed from, or
# says it was not recorded.
run "$tmp/build" 5000 disk >"$tmp/out" 2>&1
grep -q 'installed by deploy/setup.sh from deploy/ at an unrecorded commit' "$tmp/out" ||
	fail "update-playground disk does not say DEPLOY is missing: $(cat "$tmp/out")"
echo 6b09f13b47dea39a768b56c72f79b5da5b9de827 >"$tmp/build/root/DEPLOY"
run "$tmp/build" 5000 disk >"$tmp/out" 2>&1
grep -q 'from deploy/ at 6b09f13b47dea39a768b56c72f79b5da5b9de827' "$tmp/out" ||
	fail "update-playground disk does not name DEPLOY: $(cat "$tmp/out")"

# 10. record-deploy names the checkout's HEAD, in a shallow clone too,
# where the last commit that changed deploy/ is the clone's one commit
# whatever it changed; a copy that is no checkout records nothing.
g=$tmp/deployrepo
git init -q -b main "$g"
mkdir -p "$g/deploy" "$g/htdocs"
echo one >"$g/deploy/setup.sh"
git -C "$g" add deploy
git -C "$g" -c user.name=t -c user.email=t@t.invalid commit -q -m 'deploy: one'
c1=$(git -C "$g" rev-parse HEAD)
echo page >"$g/htdocs/page.html"
git -C "$g" add htdocs
git -C "$g" -c user.name=t -c user.email=t@t.invalid commit -q -m 'htdocs: a page'
c2=$(git -C "$g" rev-parse HEAD)
git clone -q --depth 1 "file://$g" "$tmp/shallow"
mkdir -p "$tmp/rec/root"
run "$tmp/rec" 5000 record-deploy "$tmp/shallow/deploy" >"$tmp/out" 2>&1 || fail "record-deploy failed: $(cat "$tmp/out")"
[ "$(cat "$tmp/rec/root/DEPLOY" 2>/dev/null)" = "$c2" ] ||
	fail "record-deploy in a shallow clone wrote $(cat "$tmp/rec/root/DEPLOY" 2>/dev/null), want HEAD $c2"
mkdir -p "$tmp/copy/deploy"
run "$tmp/rec" 5000 record-deploy "$tmp/copy/deploy" >"$tmp/out" 2>&1 || fail "record-deploy of a copy failed: $(cat "$tmp/out")"
[ ! -e "$tmp/rec/root/DEPLOY" ] || fail "record-deploy of a copy that is no checkout left DEPLOY"

# 11. live.py's "server deploy": ok where deploy/ at the recorded commit
# is main's, though the commits differ; stale, with the changes behind,
# where it is not; and cannot tell where the checkout lacks the commit.
echo two >"$g/deploy/setup.sh"
git -C "$g" -c user.name=t -c user.email=t@t.invalid commit -q -am 'deploy: two'
c3=$(git -C "$g" rev-parse HEAD)
if command -v python3 >/dev/null 2>&1; then
	python3 -I - "$here/../htdocs" "$g" "$c1" "$c2" "$c3" >"$tmp/out" 2>&1 <<'EOF2' || fail "live.py's server deploy: $(cat "$tmp/out")"
import sys
sys.path.insert(0, sys.argv[1])
import live
live.ROOT = sys.argv[2]
c1, c2, c3 = sys.argv[3:6]
class Rep:
    def __init__(self): self.lines = []
    def ok(self, what, text): self.lines.append("ok " + text)
    def stale(self, what, text): self.lines.append("STALE " + text)
    def missing(self, what, text): self.lines.append("MISSING " + text)
def check(have, head):
    rep = Rep()
    try:
        live.server_deploy(rep, None, {"deploy": have}, head)
    except live.CannotTell as e:
        return "CANNOT " + str(e)
    return rep.lines[0]
got = check(c2, c2)
assert got.startswith("ok "), got
got = check(c2, c1)  # deploy/ the same at both, the commits not
assert got.startswith("ok "), got
got = check(c1, c3)
assert got.startswith("STALE ") and "1 change of deploy/ behind" in got, got
got = check("0123456789abcdef0123456789abcdef01234567", c3)
assert got.startswith("CANNOT "), got
got = check("", c3)
assert got.startswith("MISSING "), got
EOF2
else
	echo "no python3: live.py's server deploy is not tried"
fi

[ "$failed" = 0 ] && echo "ok: update-playground.sh's disk logic"
exit "$failed"
