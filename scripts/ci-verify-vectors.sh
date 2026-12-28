#!/usr/bin/env bash
# ci-verify-vectors.sh DIR PIN: whether DIR, a git checkout restored from
# the Actions cache (ci.yml's Wycheproof and ACVP vectors), holds exactly
# PIN's files: its HEAD is PIN, its objects pass fsck (an object stored
# under another's name fails), and every file outside .git hashes to the
# blob PIN's tree has at that path, with no file PIN does not have and no
# link or device among them. A sparse checkout is fine: the files present
# are checked. Exits 1 naming the first difference. Git runs with no hooks
# and no fsmonitor: the .git/config it reads came from the cache too.
# (asm's review of #2059; the sketch is theirs.)
set -uo pipefail
d=$1 pin=$2
fail() {
	echo "ci-verify-vectors: $d: $*" >&2
	exit 1
}
g() { git -C "$d" -c core.fsmonitor=false -c core.hooksPath=/dev/null "$@"; }
[ "$(g rev-parse --verify -q HEAD)" = "$pin" ] || fail "HEAD is not $pin"
g fsck --no-dangling --no-progress > /dev/null 2>&1 || fail "git fsck fails"
odd=$(cd "$d" && find . -path ./.git -prune -o ! -type f ! -type d -print)
[ -z "$odd" ] || fail "not a plain file: ${odd%%$'\n'*}"
files=$(cd "$d" && find . -path ./.git -prune -o -type f -print | sed 's|^\./||' | LC_ALL=C sort)
[ -n "$files" ] || fail "no files"
hashes=$(g hash-object --no-filters --stdin-paths <<< "$files") || fail "git hash-object fails"
# PIN's blobs, HASH PATH a line; ls-tree's path follows a tab.
want=$(g ls-tree -r --full-tree "$pin" | awk -F'\t' '{ split($1, a, " "); print a[3] " " $2 }' | LC_ALL=C sort) || fail "git ls-tree fails"
have=$(paste -d' ' <(printf '%s\n' "$hashes") <(printf '%s\n' "$files") | LC_ALL=C sort)
extra=$(LC_ALL=C comm -23 <(printf '%s\n' "$have") <(printf '%s\n' "$want"))
[ -z "$extra" ] || fail "not ${pin}'s: ${extra%%$'\n'*}"
exit 0
