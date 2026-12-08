#!/bin/sh
# deploy/update-playground.sh: builds deox and deox-play from main into
# /opt/deox/bin and restarts the playground, when main has moved since
# the last build in what the compiler is built from (or always, with
# -f). deox-play-update.timer runs it every minute; by hand:
#
#	/opt/deox/bin/update-playground
#
# setup.sh installs it there, with deox-sandbox: both are of the
# checkout setup.sh ran from, not of the main this builds.
#
# The build runs as deox-build in /srv/deox/src, a checkout of main. It
# then compiles a hello world through the running service, and puts the
# previous binaries back if that fails; that commit is not built again,
# only the next one.
#
# The disk is the server's scarce thing, and the Go build cache under
# /var/lib/deox-build/cache is what fills it: every build of a new main
# adds to it and Go trims nothing younger than five days. So each run
# warns when the disk is low, each build is refused when it is too low
# to finish, and the cache is cut back to its newest entries at the
# start of each run, before anything is fetched, and at its end, however
# it ends: a build that fails, or a fetch that a full disk refuses,
# leaves a cache the next run, a minute later, cuts back. The module
# cache, /var/lib/deox-build/go, is kept: it is what a build would
# otherwise download again.
#
#	update-playground disk    what the disk holds, and what a run would do
#	update-playground trim    cut the build cache back now
#	update-playground record-deploy DIR
#	                          record the commit of DIR's checkout in DEPLOY
#	                          (setup.sh, for live.py's "server deploy")
#
# deploy/README.md, "When the disk fills", says what to read and clear.
set -eu

# The limits, in MiB. A build is refused under min_free; a warning is
# logged under warn_free; the build cache is cut to cache_low when it
# is over cache_cap.
min_free_mb=${DEOX_MIN_FREE_MB:-1024}
warn_free_mb=${DEOX_WARN_FREE_MB:-2048}
cache_cap_mb=${DEOX_CACHE_CAP_MB:-1024}
cache_low_mb=${DEOX_CACHE_LOW_MB:-768}

src=${DEOX_SRC:-/srv/deox/src}
state=${DEOX_BUILD_STATE:-/var/lib/deox-build}
# What the playground runs: the binaries under bin, and beside them
# REVISION (the commit they are built from), FAILED (a commit whose
# build did not compile a hello world) and DEPLOY (the commit of
# deploy/ that setup.sh installed this script from).
root=${DEOX_ROOT:-/opt/deox}
bin=${DEOX_BIN:-$root/bin}
# The user the build runs as; empty runs it as whoever runs this, which
# is how the script is tried away from the server.
build_user=${DEOX_BUILD_USER-deox-build}

build() {
	if [ -n "$build_user" ]; then
		runuser -u "$build_user" -- env HOME="$state" GOPATH="$state/go" GOCACHE="$state/cache" \
			GOFLAGS=-buildvcs=false GOTOOLCHAIN=auto GOMAXPROCS=1 PATH=/usr/bin:/bin "$@"
	else
		"$@"
	fi
}

# warn writes a line the journal keeps as a warning, so that
# `journalctl -p warning -u deox-play-update` shows these and no others.
warn() { printf '<4>update-playground: %s\n' "$*" >&2; }

# free_mb is what is free, in MiB, on the filesystem that holds a path.
free_mb() {
	if [ -n "${DEOX_TEST_FREE_MB:-}" ]; then
		echo "$DEOX_TEST_FREE_MB"
		return 0
	fi
	df -Pm "$1" | awk 'NR == 2 { print $4 }'
}

# dir_mb is the size of a directory, in MiB; 0 when it is not there.
dir_mb() {
	[ -d "$1" ] || { echo 0; return 0; }
	du -sm "$1" 2>/dev/null | cut -f1
}

# trim_cache cuts the Go build cache back to cache_low_mb when it is
# over the cap given, keeping its newest entries: Go sets an entry's
# time when a build uses it, so the oldest are those no recent build
# needed. Only the entries are deleted, the files of the cache's
# two-character directories; what Go keeps beside them stays.
trim_cache() {
	cache=$state/cache
	was=$(dir_mb "$cache")
	[ "$was" -gt "$1" ] || return 0
	build find "$cache" -mindepth 2 -maxdepth 2 -type f -printf '%T@ %s %p\n' |
		sort -rn |
		awk -v cap="$cache_low_mb" 'BEGIN { cap *= 1048576 } { t += $2; if (t > cap) { sub(/^[^ ]+ [^ ]+ /, ""); print } }' |
		build xargs -r -d '\n' rm -f
	echo "the build cache was ${was}M, over ${1}M: cut back to $(dir_mb "$cache")M"
}

# record_deploy writes in DEPLOY the commit of the checkout that holds
# dir, for /api/health to state and htdocs/live.py to compare with
# main's: nothing but setup.sh installs the updater, the sandbox and the
# units, so what deploy/ held at that commit stays until it runs again.
# HEAD, and not the last commit that changed deploy/: in a shallow
# clone, as deploy/README.md has it, that is the clone's one commit
# whatever it changed. Git refuses a checkout another user owns
# ("dubious ownership"), so it is asked as that owner. A copy of deploy/
# that is not in a git checkout records nothing, and DEPLOY goes.
record_deploy() {
	owner=$(stat -c %U "$1")
	if [ "$owner" = "$(id -un)" ]; then
		deployed=$(git -C "$1" rev-parse -q --verify HEAD 2>/dev/null) || deployed=
	else
		deployed=$(runuser -u "$owner" -- git -C "$1" rev-parse -q --verify HEAD 2>/dev/null) || deployed=
	fi
	if [ -n "$deployed" ]; then
		echo "$deployed" >"$root/DEPLOY"
		echo "deploy/ is installed from $deployed"
	else
		rm -f "$root/DEPLOY"
		echo "deploy/ is installed from no git checkout: DEPLOY is removed"
	fi
}

# disk_report says what the disk holds and what a run would do with it.
disk_report() {
	free=$(free_mb "$state")
	echo "free on the disk of $state: ${free}M (a warning under ${warn_free_mb}M, no build under ${min_free_mb}M)"
	echo "the build cache, $state/cache: $(dir_mb "$state/cache")M (cut to ${cache_low_mb}M when over ${cache_cap_mb}M)"
	echo "the module cache, $state/go: $(dir_mb "$state/go")M (kept)"
	echo "the source, $src: $(dir_mb "$src")M"
	echo "installed by deploy/setup.sh from deploy/ at $(cat "$root/DEPLOY" 2>/dev/null || echo 'an unrecorded commit: setup.sh before it wrote DEPLOY')"
	if [ "$free" -lt "$min_free_mb" ]; then
		echo "a build would be refused: see deploy/README.md, \"When the disk fills\""
	fi
}

# room is true when a build has the room it needs. Under the margin it
# first cuts the build cache back, whatever its size, and says why no
# build is started if that was not enough.
room() {
	free=$(free_mb "$state")
	if [ "$free" -ge "$min_free_mb" ]; then
		return 0
	fi
	trim_cache 0
	free=$(free_mb "$state")
	if [ "$free" -ge "$min_free_mb" ]; then
		warn "the disk was under ${min_free_mb}M free; the build cache was cut back, and it has ${free}M"
		return 0
	fi
	warn "the disk has ${free}M free, under the ${min_free_mb}M a build needs: no build is started; see deploy/README.md, \"When the disk fills\""
	return 1
}

# on_exit is the trap of a run's end: it cuts the cache back to its
# cap and ends with the status the run ended with.
on_exit() {
	st=$?
	trim_cache "$cache_cap_mb" || true
	exit "$st"
}

main() {
	case "${1:-}" in
	disk)
		disk_report
		return 0
		;;
	trim)
		trim_cache 0
		return 0
		;;
	record-deploy)
		record_deploy "${2:?usage: update-playground record-deploy DIR}"
		return 0
		;;
	esac
	# One run at a time: a build is long, and the cache is not cut back
	# under one.
	exec 9>"$state/update.lock"
	if ! flock -n 9; then
		echo "another update-playground is running"
		return 0
	fi

	# However the run ends, a failed build or a refused fetch included,
	# the cache is left under its cap; the status is the run's.
	trap on_exit EXIT

	# The cache is cut back first, before anything can need the disk:
	# to its cap, and further when the disk is under the margin a build
	# needs. A run on a full disk then frees what it can, whatever
	# stops it after.
	trim_cache "$cache_cap_mb"
	free=$(free_mb "$state")
	if [ "$free" -lt "$min_free_mb" ]; then
		trim_cache 0
		free=$(free_mb "$state")
	fi
	# Every run says when the disk is low, whether or not it builds.
	if [ "$free" -lt "$warn_free_mb" ]; then
		warn "the disk has ${free}M free, under ${warn_free_mb}M: \`update-playground disk\` says what holds it"
	fi

	if ! build git -C "$src" fetch -q origin main; then
		warn "the fetch of main into $src failed, with ${free}M free on the disk of $state: nothing is built; \`update-playground disk\` says what holds the disk"
		return 1
	fi
	new=$(build git -C "$src" rev-parse FETCH_HEAD)
	old=$(cat "$root/REVISION" 2>/dev/null || true)
	failed_rev=$(cat "$root/FAILED" 2>/dev/null || true)
	if [ "${1:-}" != -f ]; then
		if [ "$new" = "$old" ] || [ "$new" = "$failed_rev" ]; then
			return 0
		fi
		# What the pages, the docs, the examples, the scripts and CI
		# hold changes nothing the playground runs: the source is moved
		# on, and nothing is built.
		if [ -n "$old" ] && build git -C "$src" diff --quiet "$old" "$new" -- . \
			':!docs' ':!htdocs' ':!examples' ':!bench' ':!editors' ':!deploy' \
			':!scripts' ':!.github' ':!*.md' 2>/dev/null; then
			build git -C "$src" reset -q --hard "$new"
			echo "$new" >"$root/REVISION"
			echo "main moved to $new; nothing the playground is built from changed"
			return 0
		fi
	fi
	# From here on a build is due: not on a disk that cannot hold it.
	room || return 1
	build git -C "$src" reset -q --hard "$new"
	build sh -c "cd $src && go build -o $state/out/deox ./cmd/deox && go build -o $state/out/deox-play ./cmd/deox-play"
	trim_cache "$cache_cap_mb"

	for f in deox deox-play; do
		[ -e "$bin/$f" ] && cp -p "$bin/$f" "$bin/$f.prev"
		install -m 0755 "$state/out/$f" "$bin/$f"
	done
	systemctl restart deox-play

	if check; then
		echo "$new" >"$root/REVISION"
		rm -f "$root/FAILED"
		echo "the playground is at main ($new)"
		return 0
	fi
	echo "update-playground.sh: the new build does not compile hello world; putting the previous one back" >&2
	for f in deox deox-play; do
		[ -e "$bin/$f.prev" ] && mv "$bin/$f.prev" "$bin/$f"
	done
	systemctl restart deox-play
	echo "$new" >"$root/FAILED"
	return 1
}

# check compiles a hello world through the service, as the page would,
# and wants a WebAssembly module back.
check() {
	i=0
	until curl -sf http://127.0.0.1:8484/api/health >/dev/null; do
		i=$((i + 1))
		[ $i -lt 20 ] || return 1
		sleep 0.5
	done
	out=$(mktemp)
	code=$(printf 'fn main() {\n\tprintln("hello, world")\n}\n' |
		curl -s -o "$out" -w '%{http_code}' --data-binary @- -H 'Content-Type: text/plain' http://127.0.0.1:8484/api/compile)
	magic=$(head -c 4 "$out" | od -An -c | tr -d ' ')
	rm -f "$out"
	[ "$code" = 200 ] && [ "$magic" = '\0asm' ]
}

# A test reads the functions above without running anything
# (deploy/test-update-playground.sh).
if [ "${DEOX_UPDATE_SOURCED:-}" != 1 ]; then
	main "$@"
	exit $?
fi
