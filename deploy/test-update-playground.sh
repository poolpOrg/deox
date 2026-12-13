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
# deploy/, and live.py's comparison of it with main's, and the page
# programs it copies for deox-play to warm.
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
		DEOX_SRC=$s/src DEOX_ROOT=$s/root DEOX_ETC=$s/etc DEOX_TOP_DIRS=$s/root \
		DEOX_DEPLOY_CLONE=$s/deploy-clone DEOX_REPO=$s/no-such-repo \
		DEOX_CACHE_CAP_MB=20 DEOX_CACHE_LOW_MB=10 DEOX_MIN_FREE_MB=1024 DEOX_WARN_FREE_MB=2048 \
		sh "$here/update-playground.sh" "$@"
}
# The functions, for those that only a run calls: a shell of its own
# reads the script, which runs nothing when DEOX_UPDATE_SOURCED is 1,
# and calls one of them, with what the call gives in its environment.
# shellcheck disable=SC2016 # expanded by that shell, not this one
sourced='. "$1"; shift; "$@"'

call() { # STATE FREE_MB FUNCTION ARGS...
	s=$1
	f=$2
	shift 2
	env DEOX_UPDATE_SOURCED=1 DEOX_BUILD_STATE="$s" DEOX_BUILD_USER= DEOX_TEST_FREE_MB="$f" \
		DEOX_CACHE_CAP_MB=20 DEOX_CACHE_LOW_MB=10 DEOX_MIN_FREE_MB=1024 DEOX_WARN_FREE_MB=2048 \
		sh -c "$sourced" sh "$here/update-playground.sh" "$@"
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
[ "$(cat "$tmp/rec/root/SETUP" 2>/dev/null)" = "$c2" ] ||
	fail "record-deploy wrote SETUP $(cat "$tmp/rec/root/SETUP" 2>/dev/null), want HEAD $c2"
mkdir -p "$tmp/copy/deploy"
run "$tmp/rec" 5000 record-deploy "$tmp/copy/deploy" >"$tmp/out" 2>&1 || fail "record-deploy of a copy failed: $(cat "$tmp/out")"
[ ! -e "$tmp/rec/root/DEPLOY" ] || fail "record-deploy of a copy that is no checkout left DEPLOY"
[ ! -e "$tmp/rec/root/SETUP" ] || fail "record-deploy of a copy that is no checkout left SETUP"

# 11. live.py's "server deploy": ok where deploy/ at the recorded commit
# is main's, though the commits differ. Where it is not: ok where it is
# that of CI's last green commit, or newer, or where CI passed that
# commit within the grace; stale, with the changes behind, after it;
# and cannot tell where the checkout lacks the commit or GitHub's API
# does not answer.
echo two >"$g/deploy/deox-sandbox"
git -C "$g" add deploy
git -C "$g" -c user.name=t -c user.email=t@t.invalid commit -q -m 'deploy: two'
c3=$(git -C "$g" rev-parse HEAD)
echo three >"$g/deploy/deox-sandbox"
git -C "$g" -c user.name=t -c user.email=t@t.invalid commit -q -am 'deploy: three'
c4=$(git -C "$g" rev-parse HEAD)
mkdir -p "$g/deploy/nginx"
echo gzip >"$g/deploy/nginx/site.conf"
git -C "$g" add deploy
git -C "$g" -c user.name=t -c user.email=t@t.invalid commit -q -m 'deploy: nginx'
c5=$(git -C "$g" rev-parse HEAD)
# A commit after c3 that main does not have, as a setup.sh from a branch.
git -C "$g" checkout -q -b side "$c3"
echo side >"$g/deploy/deox-sandbox"
git -C "$g" -c user.name=t -c user.email=t@t.invalid commit -q -am 'deploy: side'
cs=$(git -C "$g" rev-parse HEAD)
git -C "$g" checkout -q main
# Two checkouts one commit deep, as CI's is fifty, for live.py to deepen.
mkdir -p "$tmp/shallow-live"
git clone -q --depth 1 "file://$g" "$tmp/shallow-live/a"
git clone -q --depth 1 "file://$g" "$tmp/shallow-live/b"
if command -v python3 >/dev/null 2>&1; then
	python3 -I - "$here/../htdocs" "$g" "$c1" "$c2" "$c3" "$c4" "$c5" "$cs" "$tmp/shallow-live" >"$tmp/out" 2>&1 <<'EOF2' || fail "live.py's server deploy: $(cat "$tmp/out")"
import sys, time
sys.path.insert(0, sys.argv[1])
import live
live.ROOT = sys.argv[2]
c1, c2, c3, c4, c5, cs = sys.argv[3:9]
def green(sha, ago=3600):
    return lambda: (sha, time.time() - ago)
def no_answer():
    raise live.CannotTell("GitHub's API, asked for CI's last green commit of main: status 403")
class Rep:
    def __init__(self): self.lines = []
    def ok(self, what, text): self.lines.append("ok " + text)
    def stale(self, what, text): self.lines.append("STALE " + text)
    def missing(self, what, text): self.lines.append("MISSING " + text)
    def failed(self, what, text): self.lines.append("FAIL " + text)
def check(have, head, green=green(c4), **more):
    rep = Rep()
    try:
        live.server_deploy(rep, None, dict({"deploy": have}, **more), head, green)
    except live.CannotTell as e:
        return "CANNOT " + str(e)
    return rep.lines[0]
got = check(c2, c2, no_answer)  # the API is not asked
assert got.startswith("ok "), got
got = check(c2, c1, no_answer)  # deploy/ the same at both, the commits not
assert got.startswith("ok "), got
got = check(c1, c4, green(c4))
assert got.startswith("STALE ") and "2 changes of deploy/ behind" in got and "60 min ago" in got, got
got = check(c1, c4, green(c4, ago=120))
assert got.startswith("ok ") and "within the 10 min" in got, got
got = check(c1, c4, green(c2))  # CI has passed neither change yet
assert got.startswith("ok ") and "that of " + c2[:8] in got and "2 changes of deploy/ that CI has not passed yet" in got, got
got = check(c3, c4, green(c1))  # setup.sh from a newer checkout
assert got.startswith("ok ") and "newer than " + c1[:8] in got, got
got = check(cs, c4, green(c1))  # after c1, but not main's: replaced
assert got.startswith("STALE ") and "a deploy/ that main never had" in got, got
got = check(c4, c5, green(c5, ago=60))  # setup.sh's alone: not the self-update's to judge
assert got.startswith("ok "), got
def setup(have, head, root=None, **opts):
    rep = Rep()
    o = type("O", (), dict({"main": "origin/main"}, **opts))()
    saved = live.ROOT
    if root:
        live.ROOT = root
    try:
        live.server_setup(rep, o, {"setup": have} if have else {}, head)
    except live.CannotTell as e:
        return "CANNOT " + str(e)
    finally:
        live.ROOT = saved
    return rep.lines[0]
got = setup(None, c5)  # setup.sh has not run since it records SETUP
assert got.startswith("MISSING ") and "setup.sh" in got, got
got = setup(c4, c5)
assert got.startswith("STALE ") and "deploy/nginx/site.conf" in got and "setup.sh" in got, got
got = setup(c5, c5)
assert got.startswith("ok "), got
got = setup(c1, c4)  # deox-sandbox changed, but the self-update installs it
assert got.startswith("ok "), got
got = setup(cs, c5)  # not main's, and behind it
assert got.startswith("STALE ") and "deploy/nginx/site.conf" in got, got
# A shallow checkout, as CI's: deepened until it holds the commit.
shallow = sys.argv[9]
got = setup(c1, c5, root=shallow + "/a")
assert got.startswith("STALE ") and "deploy/nginx/site.conf" in got, got
assert live.git("rev-parse", "--is-shallow-repository") is not None
# Past the bound: cannot tell, and says how far it looked.
live.DEEPEN_STEP, live.DEEPEN_MAX = 1, 2
got = setup(c1, c5, root=shallow + "/b")
assert got.startswith("CANNOT ") and "main's last 3 commits" in got, got
got = check(c1, c4, no_answer)
assert got.startswith("CANNOT ") and "status 403" in got, got
got = check(c1, c4, green("0123456789abcdef0123456789abcdef01234567"))
assert got.startswith("CANNOT ") and "does not hold" in got, got
got = check("0123456789abcdef0123456789abcdef01234567", c3)
assert got.startswith("CANNOT "), got
got = check("", c3)
assert got.startswith("MISSING "), got
got = check(c1, c3, deploy_failed=c3)
assert got.startswith("FAIL ") and "failed its checks" in got, got
got = check(c1, c3, deploy_pinned="")
assert got.startswith("ok pinned"), got
def disk(**health):
    rep = Rep()
    live.server_disk(rep, None, health)
    return rep.lines[0]
got = disk(free_mib="5000")
assert got == "ok 5000 MiB free", got
got = disk(free_mib="5000", free_mib_day_ago="5300", disk_report="old_kernels 2 var_log_mib 310")
assert got.startswith("ok 5000 MiB free, 300 fewer than a day ago; the weekly count: 2 old kernels"), got
got = disk(free_mib="3000", free_mib_day_ago="3700")
assert got.startswith("STALE ") and "within three days" in got, got
got = disk(free_mib="1500")
assert got.startswith("STALE ") and "under 2048" in got, got
EOF2
else
	echo "no python3: live.py's server deploy is not tried"
fi

# The self-update, on a repository made here that stands for main: the
# systemctl, systemd-analyze, apt-get, journalctl, dpkg-query and uname
# on the PATH are stand-ins that say what they were asked.
mkdir -p "$tmp/sysbin"
for c in systemctl apt-get journalctl; do
	printf '#!/bin/sh\necho "%s $*" >>"%s/sys.log"\n' "$c" "$tmp" >"$tmp/sysbin/$c"
done
cat >"$tmp/sysbin/systemd-analyze" <<'EOF2'
#!/bin/sh
# verify: a unit that says BADUNIT fails, as a unit systemd refuses.
shift
! grep -q BADUNIT "$@"
EOF2
printf '#!/bin/sh\necho 6.0.0-1-generic\n' >"$tmp/sysbin/uname"
cat >"$tmp/sysbin/dpkg-query" <<'EOF2'
#!/bin/sh
echo 'install ok installed linux-image-6.0.0-1-generic'
echo 'install ok installed linux-image-5.9.0-9-generic'
echo 'install ok installed linux-image-5.8.0-8-generic'
echo 'deinstall ok config-files linux-image-5.7.0-7-generic'
EOF2
chmod +x "$tmp/sysbin/"*
# From here on the stand-ins are the commands of every run.
PATH=$tmp/sysbin:$PATH
export PATH
su=$tmp/su
mkdir -p "$su/root/bin" "$su/etc/systemd/system"
git init -q -b main "$su/main"
mkdir -p "$su/main/deploy/systemd"
cp "$here/update-playground.sh" "$su/main/deploy/update-playground.sh"
printf '#!/bin/sh\nexec "$@"\n' >"$su/main/deploy/deox-sandbox"
printf '[Timer]\nOnUnitInactiveSec=1min\n' >"$su/main/deploy/systemd/deox-site.timer"
commit() { git -C "$su/main" add -A && git -C "$su/main" -c user.name=t -c user.email=t@t.invalid commit -q -m "$1"; }
commit 'deploy: main'
# What is installed: the same updater, an older sandbox and timer.
cp "$su/main/deploy/update-playground.sh" "$su/root/bin/update-playground"
printf '#!/bin/sh\nexec "$@" # old\n' >"$su/root/bin/deox-sandbox"
printf '[Timer]\nOnUnitInactiveSec=5min\n' >"$su/etc/systemd/system/deox-site.timer"
# green prints the commit CI passed: $su/green.sha, or fails without one.
printf '#!/bin/sh\ncat "%s/green.sha" 2>/dev/null\n' "$su" >"$tmp/green"
chmod +x "$tmp/green"
selfup() { # the self-update as a run makes it, on $su
	env DEOX_UPDATE_SOURCED=1 DEOX_BUILD_STATE="$su" DEOX_BUILD_USER= DEOX_ROOT="$su/root" DEOX_ETC="$su/etc" \
		DEOX_DEPLOY_CLONE="$su/clone" DEOX_REPO="file://$su/main" DEOX_GREEN="$tmp/green" \
		DEOX_TEST_FREE_MB=5000 DEOX_TOP_DIRS="$su/root" \
		sh -c "$sourced" sh "$here/update-playground.sh" self_update
}
head=$(git -C "$su/main" rev-parse HEAD)

# 12. CI has not passed main's head: nothing moves, and the run says it
# waits; asked again within five minutes, the API is not asked.
: >"$tmp/sys.log"
selfup >"$tmp/out" 2>&1 || fail "a self-update waiting for CI failed: $(cat "$tmp/out")"
grep -q 'no run of CI on main is known to have passed' "$tmp/out" || fail "the wait for CI is not said: $(cat "$tmp/out")"
grep -q old "$su/root/bin/deox-sandbox" || fail "a self-update installed what CI had not passed"
selfup >"$tmp/out" 2>&1
[ ! -s "$tmp/out" ] || fail "CI was asked again within five minutes: $(cat "$tmp/out")"

# 13. CI passed main's head: the sandbox and the timer are installed, the
# updater, the same, is not touched; systemd is reloaded and the timer
# restarted; DEPLOY names the commit, and the journal has one line.
rm -f "$su/root/SELFUPDATE_ASKED"
echo "$head" >"$su/green.sha"
echo 6b09f13b47dea39a768b56c72f79b5da5b9de827 >"$su/root/SETUP"
selfup >"$tmp/out" 2>&1 || fail "the self-update failed: $(cat "$tmp/out")"
[ "$(cat "$su/root/SETUP")" = 6b09f13b47dea39a768b56c72f79b5da5b9de827 ] || fail "the self-update changed SETUP"
cmp -s "$su/main/deploy/deox-sandbox" "$su/root/bin/deox-sandbox" || fail "the sandbox is not main's after the self-update"
cmp -s "$su/main/deploy/systemd/deox-site.timer" "$su/etc/systemd/system/deox-site.timer" || fail "the timer is not main's"
[ "$(cat "$su/root/DEPLOY" 2>/dev/null)" = "$head" ] || fail "DEPLOY is not the commit installed from"
grep -q "^<4>update-playground: self-update: installed deox-sandbox systemd/deox-site.timer from $head" "$tmp/out" ||
	fail "the self-update's line is not the one expected: $(cat "$tmp/out")"
if ! { grep -q '^systemctl daemon-reload$' "$tmp/sys.log" && grep -q '^systemctl restart deox-site.timer$' "$tmp/sys.log"; }; then
	fail "systemd was not reloaded and the timer restarted: $(cat "$tmp/sys.log")"
fi
for f in "$su/root/bin"/*.new "$su/etc/systemd/system"/*.new; do
	[ ! -e "$f" ] || fail "a .new file was left beside what it replaced: $f"
done
: >"$tmp/sys.log"
selfup >"$tmp/out" 2>&1
if [ -s "$tmp/out" ] || [ -s "$tmp/sys.log" ]; then
	fail "a self-update with nothing to do did something: $(cat "$tmp/out" "$tmp/sys.log")"
fi

# 14. A commit whose sandbox does not parse and whose unit systemd would
# refuse: nothing moves, the commit is recorded as failed and not tried
# again, and the warning says why.
printf '#!/bin/sh\nif then (\n' >"$su/main/deploy/deox-sandbox"
printf '[Timer]\nBADUNIT\n' >"$su/main/deploy/systemd/deox-site.timer"
commit 'deploy: broken'
bad=$(git -C "$su/main" rev-parse HEAD)
echo "$bad" >"$su/green.sha"
rm -f "$su/root/SELFUPDATE_ASKED"
: >"$tmp/sys.log"
if selfup >"$tmp/out" 2>&1; then fail "a self-update that failed its checks ended well"; fi
cmp -s "$su/root/bin/deox-sandbox" "$su/main/deploy/deox-sandbox" && fail "a sandbox that does not parse was installed"
grep -q 'exec "\$@"' "$su/root/bin/deox-sandbox" || fail "the installed sandbox is not the one before"
[ "$(cat "$su/root/SELFUPDATE_FAILED" 2>/dev/null)" = "$bad" ] || fail "the failed commit is not recorded"
grep -q "^<4>update-playground: self-update: .* from $bad are not installed, and the installed files stay: deploy/deox-sandbox does not parse" "$tmp/out" ||
	fail "the failed self-update's line is not the one expected: $(cat "$tmp/out")"
[ ! -s "$tmp/sys.log" ] || fail "a failed self-update touched systemd: $(cat "$tmp/sys.log")"
rm -f "$su/root/SELFUPDATE_ASKED"
selfup >"$tmp/out" 2>&1
[ ! -s "$tmp/out" ] || fail "the failed commit was tried again: $(cat "$tmp/out")"

# 15. Pinned: nothing is fetched or moved, and the pin is said once a day.
printf '#!/bin/sh\nexec "$@" # third\n' >"$su/main/deploy/deox-sandbox"
git -C "$su/main" checkout -q "$head" -- deploy/systemd/deox-site.timer
commit 'deploy: third'
git -C "$su/main" rev-parse HEAD >"$su/green.sha"
touch "$su/root/PIN"
rm -f "$su/root/SELFUPDATE_ASKED"
selfup >"$tmp/out" 2>&1 || fail "a pinned self-update failed"
grep -q "self-update: pinned by $su/root/PIN" "$tmp/out" || fail "the pin is not said: $(cat "$tmp/out")"
grep -q third "$su/root/bin/deox-sandbox" && fail "a pinned self-update installed main's sandbox"
selfup >"$tmp/out" 2>&1
[ ! -s "$tmp/out" ] || fail "the pin was said twice in a day: $(cat "$tmp/out")"
rm -f "$su/root/PIN"
rm -f "$su/root/SELFUPDATE_ASKED"
selfup >"$tmp/out" 2>&1 || fail "the self-update after the pin failed: $(cat "$tmp/out")"
grep -q third "$su/root/bin/deox-sandbox" || fail "the self-update after the pin did not install main's sandbox"
[ ! -e "$su/root/SELFUPDATE_FAILED" ] || fail "SELFUPDATE_FAILED stays after a self-update that succeeded"

# 15b. Never backwards: setup.sh installed a newer commit than CI's last
# green one, and main moved on: the older green commit is not installed
# over it. A newer green commit is.
printf '#!/bin/sh\nexec "$@" # fourth\n' >"$su/main/deploy/deox-sandbox"
commit 'deploy: fourth'
fourth=$(git -C "$su/main" rev-parse HEAD)
cp "$su/main/deploy/deox-sandbox" "$su/root/bin/deox-sandbox"
echo "$fourth" >"$su/root/DEPLOY"
third=$(cat "$su/green.sha")
printf '#!/bin/sh\nexec "$@" # fifth\n' >"$su/main/deploy/deox-sandbox"
commit 'deploy: fifth'
fifth=$(git -C "$su/main" rev-parse HEAD)
rm -f "$su/root/SELFUPDATE_ASKED"
selfup >"$tmp/out" 2>&1 || fail "a self-update with an older green commit failed: $(cat "$tmp/out")"
grep -q "self-update: $third, CI's last green commit of main, is older than $fourth, which is installed" "$tmp/out" ||
	fail "an older green commit is not said to be older: $(cat "$tmp/out")"
grep -q fourth "$su/root/bin/deox-sandbox" || fail "an older green commit was installed over a newer one"
[ "$(cat "$su/root/DEPLOY")" = "$fourth" ] || fail "DEPLOY moved back"
echo "$fifth" >"$su/green.sha"
rm -f "$su/root/SELFUPDATE_ASKED"
selfup >"$tmp/out" 2>&1 || fail "a self-update with a newer green commit failed: $(cat "$tmp/out")"
grep -q fifth "$su/root/bin/deox-sandbox" || fail "a newer green commit was not installed: $(cat "$tmp/out")"
[ "$(cat "$su/root/DEPLOY")" = "$fifth" ] || fail "DEPLOY is not the newer green commit"

# 15c. A green commit beyond the clone's depth: which is newer cannot be
# told, so nothing moves and the journal says so. An installed commit
# that is not main's, or older than the depth, is older than any green
# one within it.
for n in sixth seventh eighth; do
	printf '#!/bin/sh\nexec "$@" # %s\n' "$n" >"$su/main/deploy/deox-sandbox"
	commit "deploy: $n"
done
git -C "$su/main" rev-parse HEAD~2 >"$su/green.sha"
rm -f "$su/root/SELFUPDATE_ASKED"
DEOX_DEPLOY_DEPTH=2
export DEOX_DEPLOY_DEPTH
selfup >"$tmp/out" 2>&1 || fail "a self-update with a green commit beyond the depth failed: $(cat "$tmp/out")"
grep -q "^<4>update-playground: self-update: .*, CI's last green commit of main, is not among main's last 2 commits" "$tmp/out" ||
	fail "a green commit beyond the depth is not said: $(cat "$tmp/out")"
grep -q fifth "$su/root/bin/deox-sandbox" || fail "a green commit beyond the depth was installed"
echo 0123456789abcdef0123456789abcdef01234567 >"$su/root/DEPLOY"
git -C "$su/main" rev-parse HEAD >"$su/green.sha"
rm -f "$su/root/SELFUPDATE_ASKED"
selfup >"$tmp/out" 2>&1 || fail "a self-update over an unknown commit failed: $(cat "$tmp/out")"
grep -q eighth "$su/root/bin/deox-sandbox" || fail "a green commit was not installed over one that is not main's: $(cat "$tmp/out")"
unset DEOX_DEPLOY_DEPTH

# 16. The disk's log: a line an hour, a week of them.
mkdir -p "$tmp/dl/root"
for t in 1000 2000 4600 8200; do
	env DEOX_ROOT="$tmp/dl/root" DEOX_TEST_NOW="$t" DEOX_UPDATE_SOURCED=1 DEOX_BUILD_USER= DEOX_BUILD_STATE="$tmp/dl" \
		sh -c "$sourced" sh "$here/update-playground.sh" log_disk "$t"
done
[ "$(cut -d ' ' -f 1 "$tmp/dl/root/DISKLOG" | tr '\n' ' ')" = "1000 4600 8200 " ] ||
	fail "the disk's log is not a line an hour: $(cat "$tmp/dl/root/DISKLOG")"
i=0
while [ "$i" -lt 200 ]; do echo "$i 1" ; i=$((i + 1)); done >"$tmp/dl/root/DISKLOG"
env DEOX_ROOT="$tmp/dl/root" DEOX_TEST_NOW=999999 DEOX_UPDATE_SOURCED=1 DEOX_BUILD_USER= DEOX_BUILD_STATE="$tmp/dl" \
	sh -c "$sourced" sh "$here/update-playground.sh" log_disk 7
if [ "$(wc -l <"$tmp/dl/root/DISKLOG")" -ne 168 ] || [ "$(tail -n 1 "$tmp/dl/root/DISKLOG")" != "999999 7" ]; then
	fail "the disk's log does not keep a week: $(wc -l <"$tmp/dl/root/DISKLOG") lines"
fi

# 17. The weekly run clears apt's cache, holds the journal, and counts
# the kernels that are not the running one and /var/log.
mkdir -p "$tmp/wk/root" "$tmp/wk/log"
head -c 2097152 /dev/zero >"$tmp/wk/log/syslog"
: >"$tmp/sys.log"
DEOX_VAR_LOG=$tmp/wk/log run "$tmp/wk" 5000 weekly >"$tmp/out" 2>&1 ||
	fail "update-playground weekly failed: $(cat "$tmp/out")"
if ! { grep -q '^apt-get clean$' "$tmp/sys.log" && grep -q '^journalctl --vacuum-size=100M$' "$tmp/sys.log"; }; then
	fail "the weekly run did not clear apt's cache and hold the journal: $(cat "$tmp/sys.log")"
fi
grep -q '^old_kernels 2 var_log_mib [23]$' "$tmp/wk/root/DISKREPORT" ||
	fail "the weekly count is not the one expected: $(cat "$tmp/wk/root/DISKREPORT" 2>/dev/null)"

# 18. The page programs deox-play warms: each directory of examples/
# with a _wasi.dx file, its .dx files but the tests, plain files only,
# swapped in whole over what was there.
mkdir -p "$tmp/warm/src/examples/web" "$tmp/warm/src/examples/hello" "$tmp/warm/src/examples/todo" "$tmp/warm/root/warm/gone"
for f in web/page.dx web/page_wasi.dx web/page_test.dx hello/hello.dx todo/todo.dx todo/page_wasi.dx; do
	echo "// $f" >"$tmp/warm/src/examples/$f"
done
ln -s "$tmp/warm/src/examples/hello/hello.dx" "$tmp/warm/src/examples/todo/linked.dx"
(
	export DEOX_SRC="$tmp/warm/src" DEOX_ROOT="$tmp/warm/root"
	call "$tmp/warm" 5000 install_warm
) >"$tmp/out" 2>&1 || fail "install_warm failed: $(cat "$tmp/out")"
got=$(cd "$tmp/warm/root/warm" && find . -type f | sort | tr '\n' ' ')
[ "$got" = "./todo/page_wasi.dx ./todo/todo.dx ./web/page.dx ./web/page_wasi.dx " ] ||
	fail "install_warm copied: $got"
if [ -e "$tmp/warm/root/warm/gone" ] || [ -e "$tmp/warm/root/warm.old" ] || [ -e "$tmp/warm/root/warm.new" ]; then
	fail "install_warm left what was there before: $(ls -R "$tmp/warm/root")"
fi

# 19. nginx's Cache-Control, as both sites map it (deploy/nginx): the
# text revalidated, the images an hour, /api/ left to the service; the
# two maps alike; no add_header inside a location, where it would drop
# the server's (HSTS, nosniff) for that location; and live.py's "server
# cache", which asks the site for what the map of setup.sh's commit says.
if command -v python3 >/dev/null 2>&1; then
	want='/ no-cache
/index.html no-cache
/style.css no-cache
/main.js no-cache
/presets.json no-cache
/examples/index.json no-cache
/examples/ray.dx.html no-cache
/assets/mascot.webp max-age=3600
/assets/ray.webp max-age=3600
/assets/logo.svg max-age=3600
/api/compile -
/api/health -'
	for conf in deox.cc.conf deox.cc-http.conf; do
		got=$(python3 -I "$here/../htdocs/live.py" --cache-of "$here/nginx/$conf" \
			/ /index.html /style.css /main.js /presets.json /examples/index.json /examples/ray.dx.html \
			/assets/mascot.webp /assets/ray.webp /assets/logo.svg /api/compile /api/health 2>&1) ||
			fail "live.py --cache-of $conf: $got"
		[ "$got" = "$want" ] || fail "$conf's Cache-Control map gives:
$got"
		grep -qxF "	add_header Cache-Control \$deox_cache;" "$here/nginx/$conf" ||
			fail "$conf: no server-level add_header Cache-Control \$deox_cache"
		if grep -n '^		[	]*add_header' "$here/nginx/$conf" >"$tmp/out"; then
			fail "$conf: an add_header inside a location drops the server's there: $(cat "$tmp/out")"
		fi
	done
	a=$(sed -n "/^map \\\$uri \\\$deox_cache {\$/,/^}\$/p" "$here/nginx/deox.cc.conf")
	b=$(sed -n "/^map \\\$uri \\\$deox_cache {\$/,/^}\$/p" "$here/nginx/deox.cc-http.conf")
	if [ -z "$a" ] || [ "$a" != "$b" ]; then
		fail "the two sites' Cache-Control maps differ"
	fi
	python3 -I - "$here/../htdocs" "$here/.." >"$tmp/out" 2>&1 <<'EOF2' || fail "live.py's server cache: $(cat "$tmp/out")"
import sys
sys.path.insert(0, sys.argv[1])
import live
live.ROOT = sys.argv[2]
head = live.git("rev-parse", "HEAD").decode().strip()
class Opts:
    site = "https://example.invalid"
    main = "origin/main"
class Rep:
    def __init__(self): self.lines = []
    def ok(self, what, text): self.lines.append("ok " + text)
    def stale(self, what, text): self.lines.append("STALE " + text)
    def missing(self, what, text): self.lines.append("MISSING " + text)
    def failed(self, what, text): self.lines.append("FAIL " + text)
rules = live.cache_rules(open(f"{sys.argv[2]}/{live.CACHE_CONF}").read())
def served(over={}):
    return lambda url, name: over.get(url[len(Opts.site):], live.cache_of(rules, url[len(Opts.site):]))
def run(have, get):
    rep = Rep()
    live.server_cache(rep, Opts, {"setup": have}, head, get)
    return rep.lines
# This checkout's HEAD has the map, unless it is older than it.
if live.cache_rules(live.git("show", f"{head}:{live.CACHE_CONF}").decode()) is None:
    print("skipped: HEAD has no map")
    sys.exit(0)
got = run(head, served())
assert len(got) == 1 and got[0].startswith("ok 6 paths"), got
got = run(head, served({"/main.js": ""}))
assert len(got) == 1 and got[0].startswith("FAIL /main.js sends none, not no-cache"), got
got = run(head, served({"/assets/mascot.webp": "max-age=31536000, immutable"}))
assert len(got) == 1 and "/assets/mascot.webp sends max-age=31536000, immutable, not max-age=3600" in got[0], got
assert run("", served()) == []
# A commit before the map: nothing asked. Made up, so that a checkout
# one commit deep, as CI's lint job's, has one: its config is HEAD's
# with the map cut out.
import re
before = "b" * 40
text = live.git("show", f"{head}:{live.CACHE_CONF}").decode()
cut = re.sub(r"^map \$uri \$deox_cache \{\n.*?^\}\n", "", text, flags=re.S | re.M)
assert cut != text and live.cache_rules(cut) is None
real_git, real_hold = live.git, live.hold
def git(*args, check=True):
    if args == ("show", f"{before}:{live.CACHE_CONF}"):
        return cut.encode()
    return real_git(*args, check=check)
live.git, live.hold = git, lambda opts, sha, what: None
got = run(before, lambda url, name: (_ for _ in ()).throw(AssertionError("asked " + url)))
live.git, live.hold = real_git, real_hold
assert len(got) == 1 and "sets no Cache-Control" in got[0], got
print("ok")
EOF2
else
	echo "no python3: nginx's Cache-Control map is not tried"
fi

[ "$failed" = 0 ] && echo "ok: update-playground.sh's disk logic"
exit "$failed"
