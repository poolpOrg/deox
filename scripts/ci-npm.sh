#!/bin/sh
# ci-npm.sh installs npm packages globally on a CI runner: tried three
# times, a pause between, since the registry fails now and then for a
# moment, and with npm's own errors printed, which --silent would hide.
#
# With setup-node, npm's global prefix is the runner's own and needs no
# sudo; with a Node of the system's it is not, and sudo needs PATH
# passed on, since its secure_path may not hold the directory of the npm
# that was found (the self-hosted runners' container).
set -u
as=
if ! [ -w "$(npm prefix -g)" ]; then
	as="sudo env PATH=$PATH"
fi
for try in 1 2 3; do
	# shellcheck disable=SC2086 # as is a command and its arguments, or empty
	if $as npm install -g --no-audit --no-fund --loglevel=error "$@"; then
		exit 0
	fi
	echo "npm install $* failed (try $try of 3)" >&2
	[ "$try" = 3 ] || sleep $((try * 10))
done
echo "::error::npm install $* failed three times"
exit 1
