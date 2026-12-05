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
set -eu

main() {
	src=/srv/deox/src
	state=/var/lib/deox-build
	bin=/opt/deox/bin
	build() {
		runuser -u deox-build -- env HOME="$state" GOPATH="$state/go" GOCACHE="$state/cache" \
			GOFLAGS=-buildvcs=false GOTOOLCHAIN=auto GOMAXPROCS=1 PATH=/usr/bin:/bin "$@"
	}

	build git -C "$src" fetch -q origin main
	new=$(build git -C "$src" rev-parse FETCH_HEAD)
	old=$(cat /opt/deox/REVISION 2>/dev/null || true)
	failed=$(cat /opt/deox/FAILED 2>/dev/null || true)
	if [ "${1:-}" != -f ]; then
		if [ "$new" = "$old" ] || [ "$new" = "$failed" ]; then
			return 0
		fi
		# What the pages, the docs, the examples, the scripts and CI
		# hold changes nothing the playground runs: the source is moved
		# on, and nothing is built.
		if [ -n "$old" ] && build git -C "$src" diff --quiet "$old" "$new" -- . \
			':!docs' ':!htdocs' ':!examples' ':!bench' ':!editors' ':!deploy' \
			':!scripts' ':!.github' ':!*.md' 2>/dev/null; then
			build git -C "$src" reset -q --hard "$new"
			echo "$new" >/opt/deox/REVISION
			echo "main moved to $new; nothing the playground is built from changed"
			return 0
		fi
	fi
	build git -C "$src" reset -q --hard "$new"
	build sh -c "cd $src && go build -o $state/out/deox ./cmd/deox && go build -o $state/out/deox-play ./cmd/deox-play"

	for f in deox deox-play; do
		[ -e "$bin/$f" ] && cp -p "$bin/$f" "$bin/$f.prev"
		install -m 0755 "$state/out/$f" "$bin/$f"
	done
	systemctl restart deox-play

	if check; then
		echo "$new" >/opt/deox/REVISION
		rm -f /opt/deox/FAILED
		echo "the playground is at main ($new)"
		return 0
	fi
	echo "update-playground.sh: the new build does not compile hello world; putting the previous one back" >&2
	for f in deox deox-play; do
		[ -e "$bin/$f.prev" ] && mv "$bin/$f.prev" "$bin/$f"
	done
	systemctl restart deox-play
	echo "$new" >/opt/deox/FAILED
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
	code=$(printf 'fn main() {\n\tprint("hello, world")\n}\n' |
		curl -s -o "$out" -w '%{http_code}' --data-binary @- -H 'Content-Type: text/plain' http://127.0.0.1:8484/api/compile)
	magic=$(head -c 4 "$out" | od -An -c | tr -d ' ')
	rm -f "$out"
	[ "$code" = 200 ] && [ "$magic" = '\0asm' ]
}

main "$@"
exit $?
