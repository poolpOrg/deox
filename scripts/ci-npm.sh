#!/bin/sh
# ci-npm.sh installs npm packages globally on a CI runner: tried three
# times, a pause between, since the registry fails now and then for a
# moment, and with npm's own errors printed, which --silent would hide.
set -u
for try in 1 2 3; do
	if sudo npm install -g --no-audit --no-fund --loglevel=error "$@"; then
		exit 0
	fi
	echo "npm install $* failed (try $try of 3)" >&2
	[ "$try" = 3 ] || sleep $((try * 10))
done
echo "::error::npm install $* failed three times"
exit 1
