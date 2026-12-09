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
#	update-playground weekly  deox-disk.timer's run: apt's cache, the journal,
#	                          and a count of old kernels and /var/log
#	update-playground record-deploy DIR
#	                          record the commit of DIR's checkout in DEPLOY and SETUP
#	                          (setup.sh, for live.py's "server deploy" and "server setup")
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
# build did not compile a hello world), DEPLOY (the commit of deploy/
# this script and the units were installed from, by setup.sh or the
# self-update) and SETUP (the commit setup.sh last ran from).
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

# install_warm copies the page programs of examples/ in $src (each
# directory with a _wasi.dx file, its .dx files but the tests) to
# $root/warm, which deox-play's -warm builds into its cache in the
# background, so that the menu's first click on one is a hit: the
# service's own copy, of the commit it runs, since it may not read /srv.
# It is swapped in whole; a link or anything but a plain file is left
# out.
install_warm() {
	w_new=$root/warm.new
	rm -rf "$w_new" "$root/warm.old"
	mkdir -m 0755 "$w_new" || return 1
	for w_f in "$src"/examples/*/*_wasi.dx; do
		[ -f "$w_f" ] || continue
		w_d=$(dirname "$w_f")
		w_n=$(basename "$w_d")
		[ ! -L "$w_d" ] || continue
		[ -d "$w_new/$w_n" ] || mkdir -m 0755 "$w_new/$w_n" || return 1
		for w_g in "$w_d"/*.dx; do
			case $w_g in *_test.dx) continue ;; esac
			if [ -f "$w_g" ] && [ ! -L "$w_g" ]; then
				install -m 0644 "$w_g" "$w_new/$w_n/" || return 1
			fi
		done
	done
	if [ -d "$root/warm" ]; then
		mv "$root/warm" "$root/warm.old" || return 1
	fi
	mv "$w_new" "$root/warm" && rm -rf "$root/warm.old"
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

# record_deploy writes in DEPLOY and in SETUP the commit of the checkout
# that holds dir, for /api/health to state and htdocs/live.py to compare
# with main's. The self-update moves DEPLOY when it installs the files
# it keeps, and leaves SETUP alone: what only setup.sh installs, nginx's
# sites among it, is what deploy/ held at SETUP until setup.sh runs
# again.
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
		echo "$deployed" >"$root/SETUP"
		echo "deploy/ is installed from $deployed"
	else
		rm -f "$root/DEPLOY" "$root/SETUP"
		echo "deploy/ is installed from no git checkout: DEPLOY and SETUP are removed"
	fi
}

# The self-update: what setup.sh installed of deploy/, the updater, the
# sandbox, the units and the journal's cap, follows main without anyone
# running setup.sh. Each run fetches main's last commits into a clone of
# root's own (deploy_clone; never /srv/deox/src, which deox-build owns, so
# that deox-build cannot choose what root installs) and compares the
# managed files at the head with what is installed, byte for byte. When
# one differs, the files are taken from the last commit of main whose run
# of CI's workflow `ci` passed, so that a red main never installs itself,
# unless that commit is older than the one installed (newer); each
# is checked (`sh -n` for the scripts and a dry `disk` run of the new
# updater, `systemd-analyze verify` for the units), and only when every
# one passes are they moved into place, each by a rename in its own
# directory, so that what runs is the old file or the new one, never a
# part. A run that is under way keeps the old script; the next run,
# a minute later, is the new one's. systemd is reloaded only when a unit
# changed. A file that fails its check moves nothing: the commit goes to
# SELFUPDATE_FAILED, is not tried again, and /api/health and live.py say
# so. Nothing else of setup.sh is done here: the packages, the firewall,
# nginx, the certificate and the users stay with setup.sh, by hand.
#
#	$root/PIN             present: no self-update at all
#	$root/SELFUPDATE_ANY  present: main's head, whatever CI said of it
deploy_clone=${DEOX_DEPLOY_CLONE:-/var/lib/deox-deploy}
repo=${DEOX_REPO:-https://github.com/poolpOrg/deox.git}
etc=${DEOX_ETC:-/etc}
green=${DEOX_GREEN:-green_commit}
# How many of main's commits the clone holds: enough to hold CI's last
# green commit, which a day of 156 merges put 20 behind the head at most
# (deploy/README.md, The self-update). 50 costs about 0.5 MiB more than
# 1.
depth=${DEOX_DEPLOY_DEPTH:-50}

now() { echo "${DEOX_TEST_NOW:-$(date +%s)}"; }

# managed lists what a self-update keeps: the path in the repository,
# where it is installed, and its mode.
managed() {
	echo "deploy/update-playground.sh $bin/update-playground 0755"
	echo "deploy/deox-sandbox $bin/deox-sandbox 0755"
	for u in deox-play.service deox-site.service deox-site.timer deox-play-update.service \
		deox-play-update.timer deox-disk.service deox-disk.timer; do
		echo "deploy/systemd/$u $etc/systemd/system/$u 0644"
	done
	echo "deploy/systemd/journald-deox.conf $etc/systemd/journald.conf.d/deox.conf 0644"
}

# green_commit prints the last commit of main whose run of the workflow
# ci, for its push, passed: one request to GitHub's API, unauthenticated,
# made only when main's files differ from the installed ones, and at most
# every five minutes (the API allows sixty an hour). It asks for the
# runs of ci.yml alone: the runs of every workflow, twenty at a time,
# could all be other workflows' on a busy night, and then no run of ci
# was seen to have passed.
green_commit() {
	curl -sf --max-time 20 -H 'Accept: application/vnd.github+json' \
		'https://api.github.com/repos/poolpOrg/deox/actions/workflows/ci.yml/runs?branch=main&event=push&status=success&per_page=1' |
		python3 -I -c 'import json, re, sys
for r in json.load(sys.stdin).get("workflow_runs", []):
    if r.get("conclusion") == "success" and re.fullmatch("[0-9a-f]{40}", r.get("head_sha", "")):
        print(r["head_sha"])
        break
else:
    sys.exit(1)'
}

# newer says whether commit $1, CI's last green one, may be installed:
# never one older than the commit DEPLOY names, so that what setup.sh
# installed from a newer checkout, or a later green commit, is not put
# back. The clone holds main's last $depth commits, one line of them;
# their order is the answer. The commit installed is older when it is
# not among them (or not main's at all), as $1 is among them: a commit
# newer than $1 is between $1 and the head, which are both there. When
# $1 is not among them, CI has passed nothing in the last $depth commits
# of main, and which is newer cannot be told: nothing moves, and the
# run says so.
newer() {
	window=$(git -C "$deploy_clone" rev-list --first-parent --max-count="$depth" FETCH_HEAD)
	at() { echo "$window" | grep -n -x "$1" | cut -d : -f 1; }
	g=$(at "$1")
	if [ -z "$g" ]; then
		warn "self-update: $1, CI's last green commit of main, is not among main's last $depth commits, so whether it is newer than what is installed cannot be told; the installed files stay"
		return 1
	fi
	installed=$(cat "$root/DEPLOY" 2>/dev/null || true)
	[ -n "$installed" ] || return 0
	d=$(at "$installed")
	if [ -n "$d" ] && [ "$d" -lt "$g" ]; then
		echo "self-update: $1, CI's last green commit of main, is older than $installed, which is installed: it waits for CI to pass a newer one"
		return 1
	fi
	return 0
}

# differing writes to $1/changed the managed files whose content at
# commit $2 of deploy_clone is not what is installed, each staged in $1.
differing() {
	: >"$1/changed"
	managed >"$1/list"
	while read -r path dst mode; do
		f=$1/$(basename "$dst")
		# A file main no longer has stays as it is installed.
		git -C "$deploy_clone" show "$2:$path" >"$f" 2>/dev/null || { rm -f "$f"; continue; }
		cmp -s "$f" "$dst" || echo "$path $dst $mode" >>"$1/changed"
	done <"$1/list"
}

# self_update brings the managed files to main's, as above. It returns
# 1 when it tried and failed, and leaves what is installed as it was.
self_update() {
	if [ -e "$root/PIN" ]; then
		# Said once a day, not once a minute.
		if [ ! -e "$root/PIN.said" ] || [ $(($(now) - $(stat -c %Y "$root/PIN.said"))) -ge 86400 ]; then
			warn "self-update: pinned by $root/PIN; main's deploy/ is not installed"
			touch "$root/PIN.said"
		fi
		return 0
	fi
	if [ ! -d "$deploy_clone" ]; then
		git init -q --bare "$deploy_clone" || { warn "self-update: $deploy_clone cannot be made"; return 1; }
	fi
	if ! git -C "$deploy_clone" fetch -q --depth "$depth" "$repo" main 2>/dev/null; then
		warn "self-update: the fetch of main from $repo failed; the installed files stay"
		return 1
	fi
	head=$(git -C "$deploy_clone" rev-parse FETCH_HEAD)
	stage=$(mktemp -d)
	differing "$stage" "$head"
	if [ ! -s "$stage/changed" ]; then
		rm -rf "$stage"
		return 0
	fi
	target=$head
	if [ ! -e "$root/SELFUPDATE_ANY" ]; then
		if [ -e "$root/SELFUPDATE_ASKED" ] && [ $(($(now) - $(stat -c %Y "$root/SELFUPDATE_ASKED"))) -lt 300 ]; then
			rm -rf "$stage"
			return 0
		fi
		touch "$root/SELFUPDATE_ASKED"
		if ! target=$("$green") || [ -z "$target" ]; then
			echo "self-update: main's deploy/ differs from what is installed, and no run of CI on main is known to have passed"
			rm -rf "$stage"
			return 0
		fi
		if ! newer "$target"; then
			rm -rf "$stage"
			return 0
		fi
		differing "$stage" "$target"
		if [ ! -s "$stage/changed" ]; then
			echo "self-update: main's deploy/ differs from what is installed, but not at $target, the last commit CI passed: it waits for CI"
			rm -rf "$stage"
			return 0
		fi
	fi
	if [ "$target" = "$(cat "$root/SELFUPDATE_FAILED" 2>/dev/null || true)" ]; then
		rm -rf "$stage"
		return 0
	fi
	names=$(sed 's|^deploy/||; s| .*||' "$stage/changed" | tr '\n' ' ' | sed 's/ $//')

	# Every file is checked before any is moved.
	why=
	while read -r path dst mode; do
		f=$stage/$(basename "$dst")
		case "$path" in
		*.sh | deploy/deox-sandbox)
			sh -n "$f" 2>"$stage/err" || why="$path does not parse: $(head -n 1 "$stage/err")"
			;;
		*.service | *.timer)
			systemd-analyze verify "$f" >"$stage/err" 2>&1 || why="$path: $(head -n 1 "$stage/err")"
			;;
		esac
		[ -z "$why" ] || break
	done <"$stage/changed"
	if [ -z "$why" ] && grep -q '^deploy/update-playground.sh ' "$stage/changed" &&
		! sh "$stage/update-playground" disk >"$stage/err" 2>&1; then
		why="the new update-playground's disk run fails: $(tail -n 1 "$stage/err")"
	fi
	if [ -n "$why" ]; then
		echo "$target" >"$root/SELFUPDATE_FAILED"
		warn "self-update: $names from $target are not installed, and the installed files stay: $why"
		rm -rf "$stage"
		return 1
	fi

	reload=
	start=
	while read -r path dst mode; do
		f=$stage/$(basename "$dst")
		existed=1
		[ -e "$dst" ] || existed=
		mkdir -p "$(dirname "$dst")"
		if ! install -m "$mode" "$f" "$dst.new" || ! mv -f "$dst.new" "$dst"; then
			rm -f "$dst.new"
			echo "$target" >"$root/SELFUPDATE_FAILED"
			warn "self-update: $dst could not be written; what was moved before it stays, the rest is as it was"
			rm -rf "$stage"
			return 1
		fi
		n=$(basename "$dst")
		case "$n" in
		*.timer)
			reload=1
			if [ -n "$existed" ]; then start="$start restart:$n"; else start="$start enable:$n"; fi
			;;
		deox-play.service)
			reload=1
			start="$start restart:$n"
			;;
		*.service) reload=1 ;;
		deox.conf) start="$start restart:systemd-journald" ;;
		esac
	done <"$stage/changed"
	[ -z "$reload" ] || systemctl daemon-reload
	for s in $start; do
		case "$s" in
		enable:*) systemctl enable --now "${s#enable:}" ;;
		restart:*) systemctl restart "${s#restart:}" ;;
		esac
	done
	echo "$target" >"$root/DEPLOY"
	rm -f "$root/SELFUPDATE_FAILED"
	warn "self-update: installed $names from $target"
	rm -rf "$stage"
}

# log_disk keeps what is free, once an hour, for a week: $root/DISKLOG,
# a line "time MiB" each, which /api/health reads for a day's change.
log_disk() {
	t=$(now)
	last=$(tail -n 1 "$root/DISKLOG" 2>/dev/null | cut -d ' ' -f 1)
	if [ -n "$last" ] && [ $((t - last)) -lt 3600 ]; then
		return 0
	fi
	{
		tail -n 167 "$root/DISKLOG" 2>/dev/null || true
		echo "$t $1"
	} >"$root/DISKLOG.new" && mv -f "$root/DISKLOG.new" "$root/DISKLOG"
}

# weekly is deox-disk.timer's run: what grows on the disk beyond the
# build cache. apt's cache of downloaded packages is cleared and the
# journal is held to its cap; old kernels and /var/log are counted, not
# removed, since removing a kernel unattended is not a job for this
# script. The count goes to the journal and to $root/DISKREPORT, which
# /api/health states.
weekly() {
	apt-get clean
	journalctl --vacuum-size=100M >/dev/null 2>&1 || true
	running=$(uname -r)
	# shellcheck disable=SC2016 # dpkg-query's own fields
	kernels=$(dpkg-query -W -f='${Status} ${Package}\n' 'linux-image-[0-9]*' 2>/dev/null |
		grep '^install ok installed' | grep -vc -- "$running" || true)
	report="old_kernels ${kernels:-0} var_log_mib $(dir_mb "${DEOX_VAR_LOG:-/var/log}")"
	echo "$report" >"$root/DISKREPORT"
	echo "the disk, weekly: $report"
}

# disk_report says what the disk holds and what a run would do with it.
disk_report() {
	free=$(free_mb "$state")
	echo "free on the disk of $state: ${free}M (a warning under ${warn_free_mb}M, no build under ${min_free_mb}M)"
	echo "the build cache, $state/cache: $(dir_mb "$state/cache")M (cut to ${cache_low_mb}M when over ${cache_cap_mb}M)"
	echo "the module cache, $state/go: $(dir_mb "$state/go")M (kept)"
	echo "the source, $src: $(dir_mb "$src")M"
	echo "installed by deploy/setup.sh from deploy/ at $(cat "$root/DEPLOY" 2>/dev/null || echo 'an unrecorded commit: setup.sh before it wrote DEPLOY')"
	echo "setup.sh last ran from $(cat "$root/SETUP" 2>/dev/null || echo 'an unrecorded commit: before it wrote SETUP')"
	if [ -e "$root/PIN" ]; then
		echo "the self-update is pinned by $root/PIN"
	fi
	if [ -s "$root/SELFUPDATE_FAILED" ]; then
		echo "the self-update of $(cat "$root/SELFUPDATE_FAILED") failed its checks: journalctl -p warning -u deox-play-update"
	fi
	if [ -s "$root/DISKREPORT" ]; then
		echo "the last weekly count: $(cat "$root/DISKREPORT")"
	fi
	if [ "$free" -lt "$min_free_mb" ]; then
		echo "a build would be refused: see deploy/README.md, \"When the disk fills\""
	fi
	echo "the largest directories, in MiB:"
	# shellcheck disable=SC2086 # the globs are meant to expand
	du -xsm ${DEOX_TOP_DIRS:-/var/* /srv/* /opt/* /tmp /home /root} 2>/dev/null | sort -rn | head -n 10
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
	weekly)
		weekly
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
	# Every run says when the disk is low, whether or not it builds, and
	# keeps what is free once an hour.
	if [ "$free" -lt "$warn_free_mb" ]; then
		warn "the disk has ${free}M free, under ${warn_free_mb}M: \`update-playground disk\` says what holds it"
	fi
	log_disk "$free"

	# What setup.sh installed follows main's deploy/, before the build;
	# a failure leaves the installed files as they are and the build goes
	# on.
	self_update || true

	if ! build git -C "$src" fetch -q origin main; then
		warn "the fetch of main into $src failed, with ${free}M free on the disk of $state: nothing is built; \`update-playground disk\` says what holds the disk"
		return 1
	fi
	new=$(build git -C "$src" rev-parse FETCH_HEAD)
	# Only a commit id goes on: it is written into REVISION and into the
	# build's -ldflags, so it is held to hex here rather than trusted to
	# be rev-parse's output.
	case $new in
	*[!0-9a-f]* | '')
		warn "the fetch of main gave \"$new\", not a commit id: nothing is built"
		return 1
		;;
	esac
	old=$(cat "$root/REVISION" 2>/dev/null || true)
	# The page programs deox-play warms, for a service installed before
	# there were any: from the commit it runs, which src holds.
	if [ ! -d "$root/warm" ]; then
		install_warm || warn "the page programs could not be copied to $root/warm: the first click on one compiles"
	fi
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
			# examples/ may have moved: deox-play looks at what it
			# warms every few minutes and builds what changed.
			install_warm || warn "the page programs could not be copied to $root/warm: the first click on one compiles"
			echo "$new" >"$root/REVISION"
			echo "main moved to $new; nothing the playground is built from changed"
			return 0
		fi
	fi
	# From here on a build is due: not on a disk that cannot hold it.
	room || return 1
	build git -C "$src" reset -q --hard "$new"
	# Both carry the commit they are built from (-X main.commit), which
	# -buildvcs=false leaves out: \`deox version\` says it, and deox-play
	# states its own and its compiler's in /api/health, so live.py can
	# tell that they are one build.
	build sh -c "cd $src && go build -ldflags '-X main.commit=$new' -o $state/out/deox ./cmd/deox && go build -ldflags '-X main.commit=$new' -o $state/out/deox-play ./cmd/deox-play"
	trim_cache "$cache_cap_mb"

	for f in deox deox-play; do
		[ -e "$bin/$f" ] && cp -p "$bin/$f" "$bin/$f.prev"
		install -m 0755 "$state/out/$f" "$bin/$f"
	done
	install_warm || warn "the page programs could not be copied to $root/warm: the first click on one compiles"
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
