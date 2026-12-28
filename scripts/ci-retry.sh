#!/usr/bin/env bash
# ci-retry.sh CMD [ARG...]: runs CMD, and again after 5 s and then 20 s
# when it fails: three tries, the last one's status. For a fetch from
# another repository that GitHub refuses now and then (the Wycheproof
# vectors' 403 in main's run at 455f37745), not for a test.
set -u
for wait in 5 20; do
	"$@" && exit 0
	echo "ci-retry: $1 failed; again in $wait s" >&2
	sleep "$wait"
done
exec "$@"
