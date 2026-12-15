#!/usr/bin/env bash
# The quick tier of a pull request's checks: what the change touches,
# in about a minute, on GitHub's runners with warm caches. The full
# tier, every package's whole suite on every backend and platform, runs
# on main after the merge (ci.yml).
#
#   scripts/ci-quick.sh PART BASE HEAD   the files changed from BASE to HEAD
#   scripts/ci-quick.sh PART -           the changed files on stdin
#
# PART is one of
#   lint          gofmt and go vet, shellcheck, deox fmt, on what changed
#   unit          the changed Go packages' tests less the slow ones
#                 (scripts/ci-slow-tests.txt), -short, and the tests of
#                 the changed std packages and of those that import one
#                 directly (deox test, the C backend, fast); with
#                 QUICK_SHARD=K/N, the Go tests and the std packages are
#                 split N ways and this runs the K-th share. A slow test
#                 the change edits (its func in a changed _test.go) runs.
#   fixtures-ok   internal/checker's TestOK, when the front end or std
#                 changed
#   fixtures-err  internal/checker's TestErrors, likewise
#   all           every part, one after another
# and each prints what it runs and why, and exits non-zero on a failure.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

part=${1:-}
shift || true
if [ "${1:-}" = - ]; then
	changed=$(cat)
elif [ "$#" -eq 2 ]; then
	changed=$(git diff --name-only "$1...$2") || exit 2
else
	sed -n '2,23p' "$0" | sed 's/^# \{0,1\}//' >&2
	exit 2
fi
changed=$(grep -v '^$' <<< "$changed" || true)
status=0

# The Go packages whose files changed, as ./dir; all of them when the
# module did. The runtime's C is internal/cgen's (it embeds it), and the
# root package (TestMarkdownMentions, the at-words of every .md) and
# internal/lists (the generated lists of README.md, SPEC.md and the
# design docs) run always, in seconds: they read prose and std, which
# no Go file of theirs follows.
go_pkgs() {
	if grep -qxE 'go\.(mod|sum)' <<< "$changed"; then
		go list ./... | sed 's|^github.com/poolpOrg/deox|.|'
		return
	fi
	{
		echo .
		echo ./internal/lists
		grep -q '^internal/cgen/runtime/' <<< "$changed" && echo ./internal/cgen
		grep -E '\.go$' <<< "$changed" | grep -v '/testdata/' | xargs -r -n1 dirname |
			while read -r d; do
				[ -d "$d" ] && ls "$d"/*.go > /dev/null 2>&1 && echo "./$d"
			done
	} | sed 's|^\./\.$|.|' | sort -u
}

# package_of PATH: the nearest directory at or above PATH with .dx
# files (scripts/ci-asan-pr.sh's).
package_of() {
	local d=$1
	[ -d "$d" ] || d=$(dirname "$d")
	while [ "$d" != std ] && [ "$d" != . ]; do
		if compgen -G "$d/*.dx" > /dev/null; then
			echo "$d"
			return
		fi
		d=$(dirname "$d")
	done
}

# The std packages a change touched, and those that import one of them
# directly; only the touched ones when that makes more than 20 (a change
# to a package most of std imports, which the full tier runs whole).
std_pkgs() {
	local f p q d all touched
	touched=$(grep -E '^std/' <<< "$changed" | grep -v '/testdata/' | while read -r f; do package_of "$f"; done | sort -u)
	[ -n "$touched" ] || return 0
	all=$(for p in $touched; do
		echo "$p"
		# import "p", or import name "p"; the path's dots escaped.
		q=${p#std/}
		q=${q//./\\.}
		grep -rlE --include='*.dx' "import +([A-Za-z_][A-Za-z0-9_]* +)?\"$q\"" std |
			while read -r d; do dirname "$d"; done
	done | sort -u)
	if [ "$(grep -c . <<< "$all")" -gt 20 ]; then
		echo "$touched"
	else
		echo "$all"
	fi
}

# The front end, which internal/checker's fixtures exercise, and std,
# which they import.
frontend_changed() {
	grep -qE '^(internal/(lexer|token|parser|ast|expand|bind|types|checker)|std)/' <<< "$changed"
}

# edited PKG: the tests the change defines in PKG's changed _test.go
# files, one a line: a slow test a pull request edits is run.
edited() {
	local p=${1#./} f
	grep -E "^$p/[^/]+_test\.go\$" <<< "$changed" | while read -r f; do
		[ -f "$f" ] && grep -oE '^func (Test|Example)[A-Za-z0-9_]*' "$f" | cut -d' ' -f2
	done
}

# skips PKG: the -skip pattern of PKG's slow tests less those the change
# edits, "" for none.
skips() {
	local p=${1#./} mine
	mine=$(edited "$p")
	awk -v p="$p" '$1 == p { print $2 }' scripts/ci-slow-tests.txt |
		grep -vxF "${mine:-^}" | paste -sd'|'
}

run() {
	echo "+ $*" >&2
	"$@" || status=1
}

lint() {
	local go sh dx
	go=$(grep -E '\.go$' <<< "$changed" | while read -r f; do [ -f "$f" ] && echo "$f"; done)
	if [ -n "$go" ]; then
		echo "+ gofmt -l (the changed Go files)" >&2
		# shellcheck disable=SC2086 # one word a file
		bad=$(gofmt -l $go)
		[ -z "$bad" ] || { echo "not gofmt'd: $bad" >&2; status=1; }
		run go vet ./...
	fi
	sh=$(grep -E '\.sh$' <<< "$changed" | while read -r f; do [ -f "$f" ] && echo "$f"; done)
	if [ -n "$sh" ] && command -v shellcheck > /dev/null; then
		# shellcheck disable=SC2086 # one word a file
		run shellcheck $sh
	fi
	dx=$(grep -E '\.dx$' <<< "$changed" | grep -v '/testdata/' | while read -r f; do [ -f "$f" ] && echo "$f"; done)
	if [ -n "$dx" ]; then
		run go build -o "${RUNNER_TEMP:-/tmp}/deox-quick" ./cmd/deox
		echo "+ deox fmt -l (the changed .dx files)" >&2
		# shellcheck disable=SC2086 # one word a file
		bad=$("${RUNNER_TEMP:-/tmp}/deox-quick" fmt -l $dx)
		[ -z "$bad" ] || { echo "not deox fmt'd: $bad" >&2; status=1; }
	fi
}

unit() {
	local p s std names k=1 n=1 mine
	if [ -n "${QUICK_SHARD:-}" ]; then
		k=${QUICK_SHARD%/*}
		n=${QUICK_SHARD#*/}
	fi
	for p in $(go_pkgs); do
		s=$(skips "$p")
		if [ "$n" -gt 1 ]; then
			# This share's tests: every N-th of the package's tests less
			# the slow ones, from the K-th.
			names=$(go test -list '.*' "$p" 2> /dev/null | grep -E '^(Test|Example)' |
				grep -vxE "${s:-^\$}" | awk -v k="$k" -v n="$n" 'NR % n == k % n')
			[ -n "$names" ] || continue
			mine=$(paste -sd'|' <<< "$names")
			run go test -short -timeout 5m "$p" -run "^($mine)\$"
		else
			run go test -short -timeout 5m "$p" ${s:+-skip "^($s)\$"}
		fi
	done
	# This share's std packages: every N-th, from the K-th.
	std=$(std_pkgs | awk -v k="$k" -v n="$n" 'NR % n == k % n')
	if [ -n "$std" ]; then
		run go build -o "${RUNNER_TEMP:-/tmp}/deox-quick" ./cmd/deox
		for p in $std; do
			run "${RUNNER_TEMP:-/tmp}/deox-quick" test "$p"
		done
	fi
}

fixtures() {
	if frontend_changed; then
		run go test -timeout 5m ./internal/checker -run "^$1\$"
	else
		echo "the front end did not change: no $1" >&2
	fi
}

case "$part" in
lint) lint ;;
unit) unit ;;
fixtures-ok) fixtures TestOK ;;
fixtures-err) fixtures TestErrors ;;
all) lint; unit; fixtures TestOK; fixtures TestErrors ;;
*)
	echo "the part is lint, unit, fixtures-ok, fixtures-err or all, not $part" >&2
	exit 2
	;;
esac
exit "$status"
