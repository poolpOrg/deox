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
#                 split N ways and this runs the K-th share. A test the
#                 change edits (a func whose lines the diff touches) runs
#                 whole, without -short, slow or not, and must not skip
#                 but for a reason the full tier allows too; any other
#                 test may skip (the full tier runs it), and every skip
#                 is listed in the job's summary.
#   fixtures-ok   internal/checker's TestOK, when the front end or std
#                 changed
#   fixtures-err  internal/checker's TestErrors, likewise
#   edited        the share's edited tests, first, with nothing installed:
#                 for ci.yml, fast=true, driver=true, cgen=true or
#                 windows=true for the jobs whose tools those that skipped
#                 for a tool need,
#                 which unit then runs again (and only those)
# With QUICK_ARM64=1 (ci.yml's quick-arm64, on an arm64 runner), edited
# and unit take the edited tests alone, of the packages main's arm64 job
# runs (scripts/test.sh's fast job: all but cmd/deox, internal/cgen and
# tools/frontend, less its ct-msan, crypto-frames and CPU-kernel tests),
# every share at once: a test whose result hangs on the host's
# architecture fails on its own pull request (#1909), not on main.
#   heavy         the slow list's pr tests of the Go packages the change
#                 touches (as unit takes them: any .go file, test files
#                 included), in QUICK_SHARD's share (heavy in work, they
#                 ran in the unit shares until the list counted work)
#   heavy-any     run=true when heavy has a test to run in some share,
#                 run=false when none, for ci.yml, without Go: the heavy
#                 shares set up nothing on a change with no such package
#   editors-any   editors=true when the change touches editors/ (the
#                 grammar, its generated parser, its queries, their
#                 tests), parse=true when it changes a .dx the grammar's
#                 corpus holds (editors_corpus), for ci.yml, without Go
#   editors       go test ./editors whole when editors/ changed, else
#                 tree-sitter parse over the changed corpus .dx alone;
#                 no tree-sitter on PATH is a warning, not a failure
#                 (ci.yml restores it from main's cache, never fetches it
#                 on a pull request; main's full job runs ./editors)
#   all           every part, one after another
# and each prints what it runs and why, and exits non-zero on a failure.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

part=${1:-}
shift || true
# diff_base and diff_head: the range whose hunks say which test funcs a
# change edits; with none, every func of a changed _test.go counts.
diff_base='' diff_head=''
if [ "${1:-}" = - ]; then
	changed=$(cat)
	# In CI the checkout is the pull request's merge commit, two deep:
	# its first parent is main as the merge was made.
	if base=$(git rev-parse -q --verify HEAD^1) && git rev-parse -q --verify HEAD^2 > /dev/null; then
		diff_base=$base diff_head=HEAD
	fi
elif [ "$#" -eq 2 ]; then
	changed=$(git diff --name-only "$1...$2") || exit 2
	diff_base=$(git merge-base "$1" "$2") diff_head=$2
else
	sed -n '2,/^# and each prints/p' "$0" | sed 's/^# \{0,1\}//' >&2
	exit 2
fi
changed=$(grep -v '^$' <<< "$changed" || true)
status=0

# reasons: why this run fails, a line each, which its end says again
# as its last lines, and on GitHub as an error annotation each
# (say_reasons): a reason said once, mid-log, scrolls away under what
# runs after it (#2252's unit 2/8 ended "exit code 1" 80 lines below
# its only line of why). A file, not a variable: the edited part's loop
# is a pipeline's subshell, whose variables its end does not see.
reasons=$(mktemp) || exit 2
trap 'rm -f -- "$reasons"' EXIT

# fail_run REASON: REASON on standard error, kept for the end, and the
# run fails.
fail_run() {
	echo "$*" >&2
	echo "$*" >> "$reasons"
	status=1
}

# say_reasons: when the run fails, its reasons again, as its last
# lines; on GitHub (GITHUB_ACTIONS) an ::error:: annotation each, on
# standard error, since the edited and heavy-any parts' standard output
# is ci.yml's $GITHUB_OUTPUT. A failure with no reason kept is a site
# that sets status and does not say why: said as that.
say_reasons() {
	[ "$status" -ne 0 ] || return 0
	echo >&2
	if [ ! -s "$reasons" ]; then
		echo "the run failed, and no step kept why: a site that fails it does not go through fail_run (scripts/ci-quick.sh)" >> "$reasons"
	fi
	echo "scripts/ci-quick.sh $part failed:" >&2
	sed 's/^/  /' "$reasons" >&2
	if [ -n "${GITHUB_ACTIONS:-}" ]; then
		sed 's/%/%25/g; s/^/::error::/' "$reasons" >&2
	fi
}

# data_reads: the tests that read a file of the repository as data, a
# file outside their package's directory, a line each: PATTERN PACKAGE
# TESTS, PATTERN an extended regular expression over the changed path
# and TESTS the tests' names, joined by |. A change to such a file runs
# those tests, -short, in the unit shares (data_plan), dealt among them
# test by test; not the package's whole suite, and never its heavy
# share (#1951: internal/checker's TestSecretsMLKEM quotes a line of
# std/crypto/mlkem/mlkem.dx, which a pull request changed, and no
# pull-request job ran it). The tests that read the whole of std's text
# (its declarations, doc comments and capabilities) are the first rows:
# any std .dx can break them. So can a std file's @build line break
# internal/testrun's TestErrorsAreNotSkips, whose fixture rests on what
# wasi/wasm32 builds (#2285 moved it from std/runtime to os/pty when
# #2266 made std/runtime build there). A test that compiles a program
# against std, as most do, is not here: std is its library, not its
# data, and the std package changed runs its own tests (unit's deox
# test). From a go/parser sweep of every _test.go: the os and filepath
# calls that open a path under std/, docs/, htdocs/ or examples/ or a
# root .md, and every string literal naming one (a StdRoot option, a
# root constant); the pull request that added the table lists each
# site, mapped or left out, and why. data_reads_agree holds each name
# to a func of its package's tests. A package written !./pkg runs its
# row's tests whole, not -short, and even when unit_pkgs runs the
# package: internal/testrun's TestStdBatchState skips under -short, and
# reads the whole of std's package-level let muts (#2449 added one to
# std/internal/frames, and only main's full tier ran the test).
# Not here, gaps accepted: main runs them. Of internal/checker's,
# TestStdSortsForNone (the whole of std) takes 131 s -short on a
# runner, which took a pull request's longest unit share from 146 s to
# 193 s; TestConcurrent (the examples) 123 s, the share 178 s; and
# TestRecheckRecordsTheSame is the slow list's, 401 s of work. An
# examples/ change still runs internal/parser's TestExamples and
# internal/checker's TestOK (14 s -short on a runner).
data_reads='^std/.+\.dx$ ./internal/checker TestStdCaps|TestStdRootsClassified|TestStdChecksForEveryTarget|TestStdInternal|TestUnderStd|TestCtInstr|TestLentAgrees
^std/.+\.dx$ !./internal/testrun TestStdBatchState
^std/.+\.dx$ ./internal/doc TestStd|TestCtCoverage|TestCtPackageCoverage|TestCtGraph|TestDocKeepsOnce|TestDocUses|TestSecretResultSignature|TestDocAsks|TestDocKeeps|TestDocLies|TestDocLentBuiltins
^std/.+\.dx$ ./internal/tutorial TestReferenceLibrary
^std/.+\.dx$ ./internal/refeval TestTasks|TestSolutions
^std/.+\.dx$ ./internal/cgen TestOwnBuiltinsClassified
^std/.+\.dx$ ./internal/testrun TestErrorsAreNotSkips
^(std|examples|bench|tools|internal/refeval/tasks|internal/[^/]+/testdata)/.+\.dx$ ./internal/format TestTreeIsFormatted
^std/crypto/mlkem/mlkem\.dx$ ./internal/checker TestSecretsMLKEM
^std/crypto/mldsa/mldsa\.dx$ ./internal/checker TestSecretsMLDSA
^std/prelude/prelude\.dx$ ./internal/checker TestConcurrentBasicMethods
^std/crypto/(mlkem/mlkem|mlkem/lanes|mldsa/mldsa|aesgcm/aesgcm|subtle/subtle)\.dx$ ./internal/cgen TestInstanceOncePerBinding|TestIoErrorPathCopied|TestIsaClasses|TestSecretNoBranch|TestSecretOps|TestSecretScanSeesShallowDeadStack|TestSelectLikeArm64Bare|TestSelectsInOverflowRule
^std/crypto/internal/aesgcm_hw/hw_amd64\.dx$ ./internal/cgen TestAesGcmWipesAtTheOneReturn
^std/plot/testdata/ ./internal/cgen TestPlotSvg|TestPlotPng
^std/unicode/tables\.dx$ ./internal/unicodegen TestCommittedTablesAreCurrent
^std/[^/]+/[^/]+_wasi\.js$ ./internal/jsstrip TestStripServedFiles
^std/.+\.js$ ./cmd/deox TestJSImportForms
^examples/wordcount\.dx$ ./internal/cgen TestWordcount
^examples/[^/]+\.dx$ ./internal/parser TestExamples
^examples/[^/]+\.dx$ ./internal/cgen TestEmitStable
^examples/ ./internal/checker TestOK
^README\.md$ ./cmd/deox TestCommandListInSync
^SPEC\.md$ ./internal/tutorial TestSpecFragments|TestReferenceClosedSets|TestReferencePointers
^docs/course/README\.md$ ./cmd/deox TestGradeAClass
^internal/(lexer|token|parser|ast|expand|bind|types|checker|target|modget)/[^/]+\.go$ ./internal/tutorial TestBlocks'

# data_plan: plan's lines for the tests data_reads names for the changed
# files, this share's of them (every N-th, from the K-th), less those of
# a package unit_pkgs runs whole; a ! row's in a fifth field, WHOLE, run
# without -short (unit).
data_plan() {
	local re pkg tests own k=1 n=1
	if [ -n "${QUICK_SHARD:-}" ]; then
		k=${QUICK_SHARD%/*}
		n=${QUICK_SHARD#*/}
	fi
	own=$(unit_pkgs)
	while read -r re pkg tests; do
		[ -n "$re" ] || continue
		grep -qE -- "$re" <<< "$changed" || continue
		[ "${pkg#!}" = "$pkg" ] && grep -qxF -- "$pkg" <<< "$own" && continue
		tr '|' '\n' <<< "$tests" | sed "s|^|$pkg |"
	done <<< "$data_reads" | sort -u | awk -v k="$k" -v n="$n" 'NR % n == k % n' |
		awk '
			{ p = $1; f = "short"; if (substr(p, 1, 1) == "!") { p = substr(p, 2); f = "whole" }
			  pk[p] = 1; if (f == "short") s[p] = (p in s) ? s[p] "|" $2 : $2; else w[p] = (p in w) ? w[p] "|" $2 : $2 }
			END { for (p in pk) printf "%s\037%s\037\037\037%s\n", p, s[p], w[p] }' | sort
}

# data_sites: FILE DECLARATION for each top-level declaration of a
# tracked _test.go that holds a string literal naming a root outside
# its package (scripts/ci-data-sites.txt's), the scan of each line's
# quotes keeping raw strings apart.
# shellcheck disable=SC2016,SC2317 # awk's program, in single quotes; called from data_reads_agree
data_sites() {
	git ls-files -- '*_test.go' ':!:.claude/**' | xargs awk '
		FNR == 1 { decl = ""; raw = 0 }
		!raw && /^func / { d = $0; sub(/^func (\([^)]*\) )?/, "", d); sub(/[\[(].*/, "", d); decl = d }
		!raw && /^(var|const) [A-Za-z_]/ { decl = "var " $2 }
		/"[^"]*\.\.\/(std|examples|docs|htdocs|bench|tools)[\/"]|"\.\.\/[^"]*\.md"/ { if (decl != "") print FILENAME " " decl }
		{
			s = raw ? 2 : 0
			for (i = 1; i <= length($0); i++) {
				c = substr($0, i, 1)
				if (s == 2) { if (c == "`") s = 0; continue }
				if (s == 1) { if (c == "\\") i++; else if (c == "\"") s = 0; continue }
				if (s == 3) { if (c == "\\") i++; else if (c == "\x27") s = 0; continue }
				if (c == "/" && substr($0, i + 1, 1) == "/") break
				if (c == "`") s = 2; else if (c == "\"") s = 1; else if (c == "\x27") s = 3
			}
			raw = (s == 2)
		}
	' | sort -u
}

# data_reads_agree: each test data_reads names is a func of its
# package's _test.go files (a renamed test would leave its row running
# nothing: go test -run ends "no tests to run" and passes); and every
# test declaration that names a root of the tree is in
# scripts/ci-data-sites.txt, classified, and every one listed there
# still does, so the table cannot fall behind the tests. A data test
# there is one data_reads names.
# shellcheck disable=SC2317 # called through run, from lint
data_reads_agree() {
	local re pkg tests t bad=0 listed found
	while read -r re pkg tests; do
		[ -n "$re" ] || continue
		pkg=${pkg#!}
		for t in ${tests//|/ }; do
			grep -qE "^func $t\(" "$pkg"/*_test.go || { echo "data_reads: $pkg has no test $t" >&2; bad=1; }
		done
	done <<< "$data_reads"
	listed=$(grep -v '^#' scripts/ci-data-sites.txt | awk '{ $1 = ""; sub(/^ /, ""); print }' | sort -u)
	found=$(data_sites)
	while read -r site; do
		[ -n "$site" ] || continue
		echo "scripts/ci-data-sites.txt: $site names a root of the tree in a string and is not listed: add one of these lines, sorted in" >&2
		echo "    library $site    (it builds programs with std or an example as their library)" >&2
		echo "    data $site    (its tests read the file's text; name them in ci-quick.sh's data_reads too)" >&2
		echo "    left $site    (read as data, and another job runs it)" >&2
		bad=1
	done < <(comm -13 <(echo "$listed") <(echo "$found"))
	while read -r site; do
		[ -n "$site" ] || continue
		echo "scripts/ci-data-sites.txt: $site names no root any more (renamed, moved or removed): remove its line, or rename it there" >&2
		bad=1
	done < <(comm -23 <(echo "$listed") <(echo "$found"))
	tests=$(awk '{ print $3 }' <<< "$data_reads" | tr '|' '\n' | tr -d "'")
	awk '$1 == "data" && $3 ~ /^Test/ { print $3 }' scripts/ci-data-sites.txt | grep -vxF "$tests" |
		sed 's/^/scripts\/ci-data-sites.txt: a data test data_reads does not name: /' | grep . >&2 && bad=1
	return "$bad"
}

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
		# docs/threat-model.md and docs/course/README.md run ci.yml, not
		# prose.yml (ci-changes.sh's patterns): the packages prose.yml
		# would have run on them, which read them (internal/doc's
		# timing-test coverage) or check them as pages (internal/tutorial).
		if grep -qxE 'docs/(threat-model|course/README)\.md' <<< "$changed"; then
			echo ./internal/doc
			echo ./internal/tutorial
		fi
		grep -E '\.go$' <<< "$changed" | grep -v '/testdata/' | xargs -r -n1 dirname |
			while read -r d; do
				[ -d "$d" ] && ls "$d"/*.go > /dev/null 2>&1 && echo "./$d"
			done
	} | sed 's|^\./\.$|.|' | sort -u
}

# race_tests: the Go tests that run again under -race, PACKAGE TESTS
# pairs, when the change touches a Go file of race_paths: what holds
# state shared across goroutines that a plain field write would break
# and only the race detector sees (#2421's type graph memos: the runtime
# catches the instance map's concurrent writes, not an instance's
# Underlying set without its lock). TESTS is "." for the whole package,
# whose skips its run allows, or test names, |-separated, each of which
# must run and pass: a renamed test fails the step, not leaves it
# running nothing. Small and quick: a race build runs several times
# slower than a plain one.
race_tests='./internal/types . ./internal/cgen TestGenerateConcurrently'
race_paths='^internal/(types|cgen|checker)/[^/]*\.go$'

# race_runs: race_tests, in the first unit share (none on arm64, whose
# job runs only edited tests), when the change touches race_paths.
race_runs() {
	[ "$arm64" = 1 ] && return 0
	local s=${QUICK_SHARD:-1/1}
	[ "${s%/*}" = 1 ] || return 0
	grep -qE -- "$race_paths" <<< "$changed" || return 0
	# shellcheck disable=SC2086 # PACKAGE TESTS pairs, one word each
	set -- $race_tests
	while [ "$#" -ge 2 ]; do
		if [ "$2" = . ]; then
			go_test "under -race (race_tests)" . "$1" -race -count=1 -timeout 5m
		else
			go_test_expect=${2//|/ }
			go_test "under -race (race_tests)" '^$' "$1" -race -count=1 -timeout 5m -run "^($2)\$"
			go_test_expect=''
		fi
		shift 2
	done
	return 0
}

# testdata_pkgs: the Go packages whose testdata/ the change touches, at
# any depth under it (PKG/testdata/a/b.dx is PKG's), as ./dir: their
# tests read those files (#608 step 14's internal/cgen/testdata programs
# ran in no pull-request job). Not in go_pkgs: a testdata change runs
# the package's tests in the unit shares (unit_pkgs) and starts no heavy
# share (heavy_any and heavy_part read go_pkgs), as data_reads' rows do.
# internal/checker's fixtures run there too, less TestOK and TestErrors,
# which are on the slow list and run whole in the fixtures parts.
testdata_pkgs() {
	grep -E '/testdata/' <<< "$changed" | grep -v '^std/' | sed -E 's|/testdata/.*||' | sort -u |
		while read -r d; do
			[ -d "$d" ] && ls "$d"/*.go > /dev/null 2>&1 && echo "./$d"
		done | sed 's|^\./\.$|.|'
	return 0
}

# runtime_pkgs: for a change to the runtime's C (internal/cgen/runtime),
# the packages whose tests hold the runtime's properties through the
# programs they build, beside internal/cgen (go_pkgs'): internal/testrun,
# whose std-style tests assert a task's size and the drops' order
# (testdata/dropdone's tasksize_test.dx: #2016 grew the task past it,
# and no pull-request job ran it). In the unit shares only, -short and
# less the slow list: its slow-list tests (TestStdPackages and the like)
# stay main's, but for the runtime's readers, which guard_tests
# names.
runtime_pkgs() {
	grep -q '^internal/cgen/runtime/' <<< "$changed" || return 0
	echo ./internal/testrun
	# The REPL's host builds against the runtime and compiles
	# runtime/deox_repl.c itself (internal/repl/host.go).
	echo ./internal/repl
	return 0
}

# checker_readers: whether the change touches internal/checker's code
# (not its tests) and not internal/cgen's: then the unit shares test
# internal/cgen too (checker_readers_pkgs), as a reader of what the
# checker decides, and with its slow-list tests of reader_bound seconds
# or less (skips), since a break there is seen by tests of a few seconds
# that the slow list holds: #2363 changed the checker, its pull request
# ran no cgen test, and TestWideKernelsRegisters (12 s) and
# TestAesKernelsNoSelect (6 s), which build what it changed for
# none/amd64 and none/arm64, were first red on main (#2371). The longer
# ones stay main's, and each share's line names them. When internal/cgen
# changes too it is go_pkgs' already, with its pr tests in the heavy
# part, and nothing here applies. Not added, though they read the
# checker's output too: cmd/deox and internal/testrun (5512 s and 5248 s
# on the slow list: their -short runs are the quick tier's longest),
# internal/repl and internal/lsp (a REPL's or an editor's view of a
# program, whose checker cases internal/checker's own tests hold), and
# tools/frontend, which does not import the checker.
reader_bound=30
checker_readers() {
	grep -E '^internal/checker/[^/]+\.go$' <<< "$changed" | grep -qv '_test\.go$' || return 1
	! grep -qE '^internal/cgen/' <<< "$changed"
}

checker_readers_pkgs() {
	checker_readers || return 0
	echo ./internal/cgen
}

# unit_pkgs: the packages the unit shares test, go_pkgs',
# testdata_pkgs', runtime_pkgs' and checker_readers_pkgs', in one order
# for plan and edited_plan, which deal a package's edited tests to a
# share by its place here.
unit_pkgs() {
	{
		go_pkgs
		testdata_pkgs
		runtime_pkgs
		checker_readers_pkgs
	} | sort -u
}

# by_file: the tests that run each of their programs as a subtest named
# for the program's file (t.Run(tc.file) or its base name), a line each:
# PACKAGE TEST. A testdata file's reader on the slow list runs as that
# one subtest (testdata_readers), seconds, not the whole test (TestPrograms
# 975 s, TestLLVMBackend 402 s on main's CI).
by_file='./internal/cgen TestPrograms
./internal/cgen TestLLVMBackend'

# testdata_names FILE: the lines of the module's _test.go files that name
# FILE, a line each, TESTFILE:LINE. A string names FILE when, from its
# test's package directory or that directory's testdata (where
# filepath.Join("testdata", s) reads it), it is FILE's path; or when it is
# FILE's base name or stem, or the name of a directory between the
# testdata directory's first level and FILE, and a string of the same
# test file (a string, or a filepath.Join of literal segments) is, from
# there, the directory that holds that name (the
# filepath.Join(dir, name) of TestPrograms' dir: and file:, of
# acvp_test.go's "testdata" and "acvp", of cycledrop_test.go's
# "testdata/cycledrop" and "ifaceunits"). A bare name alone names
# nothing: "main.dx" in internal/cgen's tests is not
# cmd/deox/testdata/cycledrop/ifaceunits/main.dx, nor "deox.mod" in
# internal/tutorial's that module's manifest (#2041). A directory alone
# does not name each file under it: a test that walks a directory is its
# package's (testdata_pkgs) or a guard's (guard_tests).
testdata_names() {
	local f=$1 base owner d tf line rest str name want
	local -A at=()
	base=$(basename "$f")
	owner=${f%%/testdata/*}
	# NAME DIR: a name, and the directory a test must name beside it.
	local pairs
	pairs=$(
		printf '%s %s\n' "$base" "$(dirname "$f")" "${base%.*}" "$(dirname "$f")"
		d=$(dirname "$f")
		# A directory directly under testdata goes by its path
		# ("testdata/cycledrop"), never its name alone ("ok").
		while [ "$(dirname "$d")" != "$owner/testdata" ] && [ "$d" != "$owner/testdata" ] && [ "$d" != "$owner" ] && [ "$d" != . ]; do
			printf '%s %s\n' "$(basename "$d")" "$(dirname "$d")"
			d=$(dirname "$d")
		done
	)
	# resolved TF: the paths TF's strings are, from its package and its
	# testdata, a line each.
	# One realpath for all of a file's strings: a fork a string took 22 s
	# for audit/app/main.dx, whose names hit cmd/deox's tests.
	resolved() {
		local p str
		local -a args=()
		p=$(dirname "$1")
		while read -r str; do
			args+=("$p/$str" "$p/testdata/$str")
		done < <({
			grep -oE '"[^"]*"' "$1" | tr -d '"'
			# filepath.Join of literal segments, its leading literal run
			# as one path: Join("..", "checker", "testdata", "ok", name)
			# is ../checker/testdata/ok (order_test.go's orderPrograms).
			grep -oE 'Join\("[^"]*"(, *"[^"]*")*' "$1" | sed -E 's/^Join\(//; s/", *"/\//g; s/"//g'
		} | grep -v '^$' | sort -u)
		[ "${#args[@]}" -eq 0 ] || realpath -m -s --relative-to=. -- "${args[@]}" | sort -u
	}
	local -a pats=(-e "$base")
	while read -r name want; do pats+=(-e "$name"); done <<< "$pairs"
	git grep -nF "${pats[@]}" -- '*_test.go' ':!:.claude/**' 2> /dev/null |
		while IFS=: read -r tf line rest; do
			[ -n "${at[$tf]+x}" ] || at[$tf]=$(resolved "$tf")
			grep -oE '"[^"]*"' <<< "$rest" | tr -d '"' | while read -r str; do
				[ -n "$str" ] || continue
				# Only a string that ends in FILE's name can be its path.
				if [[ $str == *"$base" ]] && [[ $'\n'$(realpath -m -s --relative-to=. -- "$(dirname "$tf")/$str" "$(dirname "$tf")/testdata/$str")$'\n' == *$'\n'"$f"$'\n'* ]]; then
					echo "$tf:$line"
					continue
				fi
				while read -r name want; do
					[ "$str" = "$name" ] && [[ $'\n'${at[$tf]}$'\n' == *$'\n'"$want"$'\n'* ]] && echo "$tf:$line"
				done <<< "$pairs"
			done
		done | sort -u
}

# testdata_readers: the tests that read a testdata file the change
# touches (outside std), a line each: PACKAGE TEST [SUBTEST]. The readers
# are the Test funcs of the module's _test.go files with a line that
# names the file (testdata_names), or a helper of their file that does
# (scripts/ciedited). Those a unit share already runs (not on the slow
# list, of a package in unit_pkgs) are left out. A by_file test reads a
# file as its subtest, never whole. A slow-list reader of another test
# runs whole, as an edited test (readers_edited): with its job's tools.
testdata_readers() {
	local f base own tf lines t pkg
	own=$(unit_pkgs)
	grep -E '/testdata/' <<< "$changed" | grep -v '^std/' | while read -r f; do
		# A deleted file has no reader left to run (its case goes with
		# it, in a test file the change edits).
		[ -e "$f" ] || continue
		base=$(basename "$f")
		testdata_names "$f" | awk -F: '{ l[$1] = l[$1] " " $2 } END { for (f in l) print f l[f] }' |
			while read -r tf lines; do
				pkg=./$(dirname "$tf")
				# shellcheck disable=SC2086 # one word a line number
				go run ./scripts/ciedited "$tf" $lines < /dev/null 2> /dev/null | while read -r t; do
					if grep -qxF "$pkg $t" <<< "$by_file"; then
						echo "$pkg $t $base"
					elif awk -v p="${pkg#./}" -v t="$t" '$1 == p && $2 == t { f = 1 } END { exit !f }' scripts/ci-slow-tests.txt; then
						echo "$pkg $t"
					elif ! grep -qxF -- "$pkg" <<< "$own"; then
						echo "$pkg $t"
					fi
				done
			done
	done | sort -u
}

# testdata_runs: this share's by_file readers (every N-th, from the
# K-th), run -short by name: each by_file test with the changed files'
# subtests in one go test of its own (a file listed twice is the subtests
# x.dx#01, x.dx#02: those too). Each named test must run
# (go_test_expect). The whole readers run as edited tests
# (readers_edited), with their job's tools.
testdata_runs() {
	local k=1 n=1 pkg t subs esc mine
	[ "$arm64" = 0 ] || return 0
	if [ -n "${QUICK_SHARD:-}" ]; then
		k=${QUICK_SHARD%/*}
		n=${QUICK_SHARD#*/}
	fi
	mine=$(awk -v k="$k" -v n="$n" 'NF == 3 { key = $1 " " $2; if (!(key in seen)) seen[key] = ++i; if (seen[key] % n == k % n) print }' <<< "${readers:-}")
	[ -n "$mine" ] || return 0
	while read -r pkg; do
		while read -r t; do
			subs=$(awk -v p="$pkg" -v t="$t" '$1 == p && $2 == t { print $3 }' <<< "$mine" | sort -u | paste -sd'|')
			esc=$(tr '|' '\n' <<< "$subs" | ere_quote | paste -sd'|')
			# Each file's own subtest must pass (its #NN twins run too):
			# a case whose name drifts from its file fails here.
			go_test_expect=$(tr '|' '\n' <<< "$subs" | sed "s|^|$t/|" | paste -sd' ')
			go_test "a testdata file's subtests, -short" . "$pkg" -short -timeout 10m -run "^$t\$/^($esc)(#[0-9]+)?\$"
			go_test_expect=
		done < <(awk -v p="$pkg" '$1 == p && NF == 3 { print $2 }' <<< "$mine" | sort -u)
	done < <(awk '{ print $1 }' <<< "$mine" | sort -u)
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
	# A path under a package's testdata/ (any depth) is that package's:
	# its tests read it (std/encoding/yaml's and toml's suites).
	touched=$(grep -E '^std/' <<< "$changed" | sed -E 's|/testdata/.*||' | while read -r f; do package_of "$f"; done | sort -u)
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

# edited PKG: the tests the change edits in PKG (edited_all), less
# those only a device job runs (device_test) and a helper-reached one
# past its share's time (left_test): edited_plan names those in an
# annotation instead.
edited() {
	local t k
	edited_kinds "$1" | while read -r t k; do
		device_test "$1" "$t" && continue
		left_test "$1" "$t" "$k" && continue
		echo "$t"
	done
}

# edited_all PKG: every test the change edits in PKG, one a line.
edited_all() {
	edited_kinds "$1" | awk '{ print $1 }'
}

# left_test PKG TEST KIND: whether TEST, edited by KIND (edited_kinds),
# is left out of this share's edited run: reached through a helper, not
# in its own lines, and on the slow list at more than the share can
# hold, edited_budget's whole on amd64 and half of it on arm64, where
# the runner is slower and a tool's retry runs the test again (#2306's
# run 52704116528: TestStdPackages and TestStdPackagesEffects, a
# hostBuilds line away, ran 18.5 of arm64's 28 minutes, then timed out
# in the retry). A test whose own lines changed runs whatever its time,
# and a share it does not fit fails with the timeout's message.
left_test() {
	[ "$3" = reached ] || return 1
	local secs limit=$((edited_budget * 60))
	[ "$arm64" = 1 ] && limit=$((edited_budget * 30))
	secs=$(awk -v p="${1#./}" -v t="$2" '$1 == p && $2 == t { print $3 }' scripts/ci-slow-tests.txt)
	[ -n "$secs" ] && [ "$secs" -gt "$limit" ]
}

# left_edited PKG: an annotation on the run, and a line of the job's
# summary, for each test left_test leaves out of PKG's edited run,
# saying where on this pull request it still runs whole: on arm64, the
# amd64 share's edited run when it fits there; nowhere when it fits
# neither, and then it says so.
left_edited() {
	local t k secs where line
	edited_kinds "$1" | while read -r t k; do
		left_test "$1" "$t" "$k" || continue
		secs=$(awk -v p="${1#./}" -v t="$t" '$1 == p && $2 == t { print $3 }' scripts/ci-slow-tests.txt)
		if [ "$arm64" = 1 ] && ! arm64=0 left_test "$1" "$t" "$k"; then
			where="It runs whole on this pull request in the amd64 quick share's edited run, and on arm64 in main's arm64 job."
		else
			where="It runs nowhere on this pull request: main's run alone runs it whole."
		fi
		line="$t (${1#./}) reaches a helper this change edits, and at about $(((secs + 30) / 60)) min on main's CI it is past this share's time: not run here. $where"
		echo "::warning title=An edited test left to another run::$line" >&2
		[ -z "${GITHUB_STEP_SUMMARY:-}" ] || printf '%s\n\n' "$line" >> "$GITHUB_STEP_SUMMARY"
	done
}

# edited_kinds PKG: the tests the change edits in PKG's changed _test.go
# files, a line each, "NAME KIND": own when a changed line is in the
# test's func, or the test is a guard's or a reader's, or the file has no
# diff to read (every func of it) or does not parse; reached when only a
# helper it calls, or a declaration a name cannot follow, changed.
edited_kinds() {
	local p=${1#./} f lines
	{
	guard_edited "$p" | sed 's/$/ own/'
	readers_edited "$p" | sed 's/$/ own/'
	grep -E "^$p/[^/]+_test\.go\$" <<< "$changed" | while read -r f; do
		[ -f "$f" ] || continue
		if [ -z "$diff_base" ]; then
			grep -oE '^func (Test|Example)([^a-z(][A-Za-z0-9_]*)?\(' "$f" | sed -E 's/^func //; s/\($//' | grep -vx TestMain | sed 's/$/ own/'
			continue
		fi
		# The new file's lines each hunk touches (a deletion, the line
		# it was at), then the Test or Example func that holds them.
		lines=$(git diff -U0 "$diff_base" "$diff_head" -- "$f" |
			sed -nE 's/^@@ -[0-9,]+ \+([0-9]+)(,([0-9]+))? @@.*/\1 \3/p' |
			awk '{ n = ($2 == "") ? 1 : $2; if (n == 0) n = 1; for (i = 0; i < n; i++) print $1 + i }')
		[ -n "$lines" ] || continue
		# The test funcs that hold those lines, and the file's tests that
		# reach a changed helper through the file's helpers; every test
		# of the file when a line is in what a name cannot follow (a
		# type, var or const, TestMain, init, a method); scripts/ciedited,
		# with go/parser: a raw string's lines are the test's that holds
		# it. Every test of the file, as own, when it does not parse.
		# shellcheck disable=SC2086 # one word a line number
		if [ "$diff_head" = HEAD ]; then
			go run ./scripts/ciedited -kinds "$f" $lines < /dev/null
		else
			git show "$diff_head:$f" | go run ./scripts/ciedited -kinds - $lines
		fi || grep -oE '^func (Test|Example)([^a-z(][A-Za-z0-9_]*)?\(' "$f" | sed -E 's/^func //; s/\($//' | grep -vx TestMain | sed 's/$/ own/'
	done
	} | sort -k1,1 -k2,2 | awk '!seen[$1]++'
}

# guard_tests: PATTERN PACKAGE TESTS a line, TESTS |-separated: the
# tests a change whose paths PATTERN matches (grep -E) runs as if it
# edited them, whole, not -short, with their job's tools (edited_first's
# retry), their PASS expected. For guards the unit shares' -short run
# would leave out: slow-listed (main's report lists a test over 3 s of
# its own time, which no pull request then runs: heavy takes pr tests
# only), skipping under -short, or in a package the change does not
# otherwise test (edited_only_pkgs).
#   The runtime's C (internal/cgen/runtime/), its layout readers:
#   internal/testrun's TestConnectionLifetimeFrames (each connection's
#   stacks, references and pieces, 121 s; crypto-frames runs it on main
#   and not for a runtime change) and the slow-listed drop tests, deep
#   chains and panicking drops (22 s, 11 s); cmd/deox's collector drop
#   phases (TestCycleDropPhases, 16 s), tasks under ThreadSanitizer
#   (102 s), each allocation failing in turn (33 s), the debugger
#   scripts that read the task table through dx_debug_layout
#   (TestGDBTasks, TestGDBLLVM, TestLLDBTasks), the task dump's frames
#   and symbols (TestTaskDump, TestTaskDumpClangAliases) and the
#   deadlock report's dump under AddressSanitizer, both backends
#   (TestDeadlockDumpASan, #2053, about 10 s), and the allocation sweep:
#   each runtime allocation site a program reaches refused in turn under
#   ASan and UBSan, C and LLVM (TestAllocSites, 21 s), and a program per
#   kind of state a refusal leaves behind (TestAllocSiteRows, 21 s;
#   #2108, #2117); the simulator's rows (TestAllocSiteRowsSim, 13 s,
#   -DDX_SIM, runtime C only) run on this row and not the code
#   generator's. Figures from main's run 52296338563. A panic inside
#   an operation that holds a handle's object keeps the hold, and the
#   report's collection keeps the cycle (TestPanicKeepsHolds, 26 s on
#   main's run 52311829310, both backends, plain and under ASan; #2118):
#   a documented behaviour, which main runs on every merge; on this row
#   only, as the code generator's already runs about 42 s of these.
#   The other runtime readers (TestDropCompletes, TestDropOrder,
#   TestDropsInDrops) run with the package (runtime_pkgs).
#   The code generator, the packages it imports (go list -deps: the
#   front end, internal/target, internal/gpugen), and std, its input:
#   internal/cgen's TestOwnershipAgrees, which compares each backend's
#   ownership decision per node over internal/cgen's and the checker's
#   ok programs and std's packages and tests (#2034; the class of
#   #2019, #2026 and #2028); its programs are under those paths.
#   The code generators' Go (internal/cgen/*.go, its _test.go files
#   too: the table has no exclusion) and std/prelude, whose deox code
#   holds drop sites (OrderedMap.clear, truncate, dedup, Set over Map):
#   cmd/deox's TestAllocFailure, each allocation failing in turn (31 s),
#   and TestDropPanicOnce, a drop that panics run once (33 s), both
#   slow-listed and so run by no pull request: #2085 changed how both
#   backends emit drops and cleanups and its pull request ran neither
#   (asm ran them by hand). The runtime's row runs TestDropPanicOnce too:
#   its unwind, drop queue, cells' release and collection are C there.
#   The allocation sweep (TestAllocSites, TestAllocSiteRows) runs here
#   too: the generated calls decide which runtime sites a program
#   reaches, and each refusal unwinds through generated code (asm).
#   The checker, the packages it imports (go list -deps), and std:
#   internal/checker's TestLentAgrees, which asserts its Info.Lent fact
#   against the Borrowed reading over the checker's ok programs and
#   std's packages and tests (#2038).
#   internal/testrun's own sources, each with its tests that main's
#   measured slow list holds (ci-slow-list.sh puts main's list in place
#   of the tree's before the unit step, so the shares skip them; #2209
#   changed batch.go and ran no TestBatchPackages): batch.go,
#   TestBatchPackages (4 s) and TestBatchRunner (6 s); device.go and the
#   runtime cache it builds with (rtcache.go), TestDeviceBuildRuntimeCache
#   (8 s); the simulator's driver (sim.go), TestSimAtomicRace (4 s) and
#   TestSimForeignThread (13 s); the -ct runner and its reruns
#   (testrun.go, ctrerun.go), TestCtCycles (13 s) and TestCtTestFull
#   (8 s). Figures from main's run 52520157894, the slowest job's.
guard_tests='^internal/cgen/runtime/ internal/testrun TestConnectionLifetimeFrames|TestDeepDrops|TestDropPanics
^internal/cgen/runtime/ cmd/deox TestAllocFailure|TestAllocSiteRows|TestAllocSiteRowsSim|TestAllocSites|TestCycleDropPhases|TestDeadlockDumpASan|TestDropPanicOnce|TestGDBLLVM|TestGDBTasks|TestLLDBTasks|TestPanicKeepsHolds|TestTaskDump|TestTaskDumpClangAliases|TestThreadSanitizerSeesTasks
^(internal/cgen/|internal/(lexer|token|parser|ast|bind|types|checker|target|gpugen)/|std/.+\.dx$) internal/cgen TestOwnershipAgrees
^(internal/cgen/[^/]+\.go|std/prelude/.+\.dx)$ cmd/deox TestAllocFailure|TestAllocSiteRows|TestAllocSites|TestDropPanicOnce
^(internal/(lexer|token|parser|ast|bind|types|checker|target)/|std/.+\.dx$) internal/checker TestLentAgrees
^internal/testrun/batch\.go$ internal/testrun TestBatchPackages|TestBatchRunner
^internal/testrun/(device|rtcache)\.go$ internal/testrun TestDeviceBuildRuntimeCache
^internal/testrun/sim\.go$ internal/testrun TestSimAtomicRace|TestSimForeignThread
^internal/testrun/(testrun|ctrerun)\.go$ internal/testrun TestCtCycles|TestCtTestFull'

# guard_edited PKG: the tests guard_tests gives PKG for this change, one
# a line.
guard_edited() {
	local p=${1#./} re pkg tests
	while read -r re pkg tests; do
		[ "$pkg" = "$p" ] || continue
		grep -qE -- "$re" <<< "$changed" && tr '|' '\n' <<< "$tests"
	done <<< "$guard_tests"
	return 0
}

# guard_pkgs: the packages guard_tests gives a test for this change.
guard_pkgs() {
	local re pkg tests
	while read -r re pkg tests; do
		grep -qE -- "$re" <<< "$changed" && echo "./$pkg"
	done <<< "$guard_tests" | sort -u
	return 0
}

# edited_only_pkgs: guard_pkgs' packages the unit shares do not
# otherwise test, whose guard tests a change runs alone, with no -short
# run of the rest: cmd/deox for a runtime change (main's driver shards
# run its readers, and a runtime change starts none), internal/cgen for
# a front-end or std change.
edited_only_pkgs() {
	local own
	own=$(unit_pkgs)
	{ guard_pkgs; awk 'NF == 2 { print $1 }' <<< "${readers:-}"; } | sort -u | grep -vxF -f <(printf '%s\n' "$own")
	return 0
}

# readers_edited PKG: PKG's whole testdata readers (testdata_readers'
# lines with no subtest, in $readers), one a line: a slow-list reader, or
# one of a package the unit shares do not test, runs as an edited test,
# whole, with its job's tools on a retry and its PASS expected, as a
# guard does; a by_file test's subtests stay testdata_runs'.
readers_edited() {
	local p=./${1#./}
	awk -v p="$p" '$1 == p && NF == 2 { print $2 }' <<< "${readers:-}"
	return 0
}

# docs_link_needs: the apt list (link_tools') that a program of the docs
# links a library from which this runner lacks: internal/tutorial's
# TestOutputs and TestExercises build and run the chapters' and the
# course's programs, files and fenced blocks of the pages alike
# (docs/chapters/kernels.md's saxpy imports gpu, which links the Vulkan
# loader). Without it they fail, not skip, so they wait
# for the list (edited_first).
docs_link_needs() {
	local imp
	git ls-files -- 'docs/*.dx' 'docs/*.md' | xargs -r sed -nE 's/^import +([A-Za-z_][A-Za-z0-9_]* +)?"([^"]+)".*/\2/p' | sort -u |
		while read -r imp; do
			[ -d "std/$imp" ] && link_needs "std/$imp"
		done | sort -u
	return 0
}

# skips PKG EDITED: the -skip pattern of PKG's slow tests less EDITED,
# those the change edits (one a line), "" for none. internal/cgen as a
# reader of a checker change (checker_readers) keeps its slow tests of
# reader_bound seconds or less.
skips() {
	local p=${1#./} mine=$2 bound=0
	[ "$p" = internal/cgen ] && checker_readers && bound=$reader_bound
	awk -v p="$p" -v b="$bound" '$1 == p && $3 > b { print $2 }' scripts/ci-slow-tests.txt |
		grep -vxF "${mine:-^}" | paste -sd'|'
}

run() {
	echo "+ $*" >&2
	"$@" || fail_run "$* exited $?"
}

# What a test the change edits may skip for here: what the full tier's
# job for its package allows (scripts/test.sh's lists, as `test.sh pkg`
# picks them: the driver's for cmd/deox, the C half's for internal/cgen,
# none for tools/frontend, the fast job's otherwise, with its
# tree-sitter extra), and what this job does not install, which the full
# tier's jobs restore from their caches (python3's modules, Jupyter's):
# those run there, after the merge. The quick unit job installs the rest
# of the owning job's tools first (ci.yml, the needs step: needs below).
eval "$(grep -E '^skips_(fast|sde|driver|cgen|cross)=' scripts/test.sh)"
# The tests test.sh hands to a job of their own, out of their package's:
# the mingw-w64 ones to windows-cross, the NDK's and Xcode's to the
# android and ios jobs, a Mac's to apple.yml's macOS job, all main's.
eval "$(grep -E '^(driver_cross|cgen_cross|driver_android|driver_android_device|driver_ios|driver_macos)=' scripts/test.sh)"
# secret-scan's tests, which the heavy part leaves to it.
eval "$(grep -E '^secret_tests=' scripts/test.sh)"
# The fast job's tests that main's arm64 job leaves out (job_fast's -skip).
eval "$(grep -E '^(ct_msan|crypto_frames|cpu_kernels)=' scripts/test.sh)"
# The driver's shard weights and test.sh's reader of a go test -v log's
# times, for weights_note.
eval "$(grep -E '^driver_weights=' scripts/test.sh)"
eval "$(sed -n '/^test_times() {/,/^}/p' scripts/test.sh)"
arm64=${QUICK_ARM64:-0}

# arm64_takes PKG: whether main's arm64 job runs PKG's tests (fast's).
arm64_takes() {
	[ "$arm64" = 1 ] || return 0
	[ "$(toolset "$1")" = fast ]
}
not_here=': python3 with the [a-z0-9_]+ module is not installed|: jupyter_client and ipykernel are not installed'
# shellcheck disable=SC2154 # skips_* are set by the eval of test.sh's lists above
edited_skips() {
	case "${1#./}" in
	cmd/deox) echo "$skips_driver|$skips_cross|$not_here" ;;
	internal/cgen) echo "$skips_cgen|$not_here" ;;
	tools/frontend*) echo "^\$" ;;
	*) echo "$skips_fast|^TestTreeSitter[A-Za-z]+: tree-sitter is not installed|$not_here" ;;
	esac
}

# matches_run PATTERN NAME: whether go test's -run PATTERN takes NAME
# (T, or T/S for a subtest) as its own: each alternative split at "/"
# as go test splits it, its first part over T and its second over S. An
# alternative with a subtest part takes only those subtests, never T
# alone: test.sh gives TestCrossObjects's windows_ subtests to
# windows-cross and the rest of it to the driver. It splits at every
# "|", so a pattern with a grouped alternation (^Test(A|B)$) would be
# misread: ci-quick-test.sh holds test.sh's four lists to having none.
matches_run() {
	local alt top sub ntop=${2%%/*} nsub=
	[[ $2 == */* ]] && nsub=${2#*/}
	while IFS= read -r alt; do
		top=${alt%%/*}
		sub=
		[[ $alt == */* ]] && sub=${alt#*/}
		[[ $ntop =~ $top ]] || continue
		[ -z "$sub" ] && return 0
		[[ -n $nsub && $nsub =~ $sub ]] && return 0
	done < <(tr '|' '\n' <<< "$1")
	return 1
}

# cross_test PKG TEST: whether test.sh runs TEST of PKG in windows-cross
# (driver_cross, cgen_cross), not in PKG's job.
# shellcheck disable=SC2154 # set by the eval of test.sh's lists above
cross_test() {
	case "${1#./}" in
	cmd/deox) matches_run "$driver_cross" "$2" ;;
	internal/cgen) matches_run "$cgen_cross" "$2" ;;
	*) return 1 ;;
	esac
}

# device_test PKG TEST: whether TEST of PKG is the android, ios or
# macOS job's (driver_android, driver_ios, driver_macos): it needs the
# NDK and an emulator, Xcode, or a Mac, which no Linux runner of the
# quick tier has. A macOS test skips elsewhere, a skip the edited run
# refuses (#2386's TestHardenedMachO).
# shellcheck disable=SC2154 # set by the eval of test.sh's lists above
device_test() {
	[ "${1#./}" = cmd/deox ] || return 1
	matches_run "$driver_android|$driver_android_device|$driver_ios|$driver_macos" "$2"
}

# toolset PKG [TEST]: the full-tier job whose tools a test of PKG needs:
# for TEST (a name, T or T/S as a skip line gives it) that test.sh hands
# to windows-cross (cross_test), windows, whose one tool is the mingw-w64
# compiler.
toolset() {
	if [ -n "${2:-}" ] && cross_test "$1" "$2"; then
		echo windows
		return
	fi
	case "${1#./}" in
	cmd/deox) echo driver ;;
	internal/cgen) echo cgen ;;
	tools/frontend*) echo none ;;
	*) echo fast ;;
	esac
}

# job_wrap PKG: what the full-tier job that owns PKG runs its tests
# under (ci.yml), which the run of its edited tests with that job's
# tools uses too, or they skip there for what the job gives them:
# internal/cgen's, the C half of backends, runs under xvfb-run -a, the
# display of the programs that open a window (TestPrograms'
# gtkwindow.dx, TestGTKSample). The driver's tests start an Xvfb of
# their own where they need one (webdriver_test.go), on the xvfb its
# apt list installs, and the fast job has no wrapper. A wrapper
# ci-quick-test.sh holds to ci.yml's.
job_wrap() {
	case "$(toolset "$1")" in
	cgen) echo "xvfb-run -a" ;;
	esac
}

# ere_quote: its input, a line each, with every character an extended
# regular expression gives a meaning to taken as itself (a test or file
# name with a + or a ( matches itself, not a pattern; go test's -run and
# grep -E read the same syntax for these).
ere_quote() {
	# shellcheck disable=SC2016 # a bracket expression, not an expansion
	sed 's/[][\.*^$+?(){}|]/\\&/g'
}

# test_failure RC ALLOW LOG SKIPPED: what failed a go test run whose
# ci-test.sh exited RC, from its -v LOG: the tests that failed (their
# top-level names), go test's timeout and the tests it was running, a
# package that did not build, and the skips ALLOW does not take, as
# ci-test.sh refuses them; RC alone when the log shows none of these.
# missing_tools LOG: each failed top-level test of LOG whose output
# says a program was not found ("exec: \"ld.lld\": executable file not
# found in $PATH"), a line "TestX tool…" each: a test that wants a host
# tool and fails without it, where it should skip (t.Skipf("no %s")),
# so that the tools pass runs it (#2388, #2396, #2446). go test -v
# prints a test's output under its === RUN, NAME or CONT line. RUNNING,
# a second argument, names tests a timeout cut, which count as failed:
# go test -v prints a subtest's --- FAIL only when its parent ends, and
# a parent the timeout cut never does (asm's probe on #2469).
missing_tools() {
	awk -v running=" ${2:-} " '
		/^=== (RUN|NAME|CONT) / { cur = $3; sub(/\/.*/, "", cur); next }
		/executable file not found in \$PATH/ {
			tool = $0
			if (match(tool, /"[^"]+": executable file not found/)) { tool = substr(tool, RSTART + 1); sub(/".*/, "", tool) } else tool = "?"
			# Not tools[cur] = ... (cur in tools) ...: an awk that evaluates
			# the left side first has made the element by then.
			if (!((cur, tool) in seen)) {
				seen[cur, tool] = 1
				if (cur in tools) tools[cur] = tools[cur] ", " tool
				else tools[cur] = tool
			}
			next
		}
		/^ *--- FAIL: / { n = $3; sub(/\/.*/, "", n); failed[n] = 1 }
		END { for (t in tools) if ((t in failed) || index(running, " " t " ")) print t, tools[t] }
	' "$1" | sort
}

# missing_line MISSING: the line for missing_tools' tests.
missing_line() {
	awk '{ t = $1; $1 = ""; sub(/^ /, ""); printf "%s%s failed with a tool not found (%s)", (NR > 1 ? "; " : ""), t, $0 }' <<< "$1"
	printf '%s' ": a test that needs a tool skips without it, t.Skipf(\"no %s\", tool) when exec.LookPath finds none, and the pass with its job's tools will run it; if the tool is not why it failed, its log says what is"
}
test_failure() {
	local rc=$1 allow=$2 log=$3 skipped=$4 why=() names
	names=$(awk '/^--- FAIL: / { print $3 }' "$log" | sort -u | paste -sd' ')
	[ -z "$names" ] || why+=("failed: $names")
	if grep -q '^panic: test timed out after' "$log"; then
		names=$(awk '/^\trunning tests:/ { f = 1; next } f && /^\t\t/ { sub(/^\t\t/, ""); sub(/[ \/].*/, ""); print; next } f { exit }' "$log" | sort -u | paste -sd' ')
		why+=("$(grep -m1 -o 'timed out after [0-9a-z.]*' "$log")${names:+ in $names}")
	fi
	names=$(grep -oE '^FAIL[[:space:]]+[^[:space:]]+ \[(build|setup) failed\]' "$log" | awk '{ print $2 }' | paste -sd' ')
	[ -z "$names" ] || why+=("did not build: $names")
	if [ -n "$skipped" ]; then
		names=$(grep -Ev -- "${allow:-^\$}" <<< "$skipped" | sed 's/: .*//' | sort -u | paste -sd' ' || true)
		[ -z "$names" ] || why+=("skips not allowed here: $names")
	fi
	[ "${#why[@]}" -gt 0 ] || why=("exit $rc, with no failed test, timeout, build failure or skip in its log")
	local out='' w
	for w in "${why[@]}"; do out+=${out:+; }$w; done
	echo "$out"
}

# weights_note LOG: each driver test (cmd/deox) of an edited run's LOG
# that held its run 30 s or more (test.sh's test_times) and has no
# weight in driver_weights, the floor of stale_weights' "has no weight":
# a warning on the pull request that adds it, with the entry to add, in
# place of a warning on main's first run after the merge and the bot's
# refresh issue (#2427, #2432). An annotation, a line of the step's
# summary, and a line of QUICK_WEIGHTS ($RUNNER_TEMP/quick-weights.txt),
# which ci.yml hands to "all checks" to say again (quick's outputs
# weights_1 to 8). Not a red: this
# runner's pace is not a shard's, and main's weights step stays the
# check.
# shellcheck disable=SC2154 # driver_weights is set by the eval of test.sh's above
weights_note() {
	local name secs line out=${QUICK_WEIGHTS:-${RUNNER_TEMP:-/tmp}/quick-weights.txt}
	test_times "$1" | while read -r name secs; do
		secs=$(printf '%.0f' "$secs")
		[ "$secs" -ge 30 ] || continue
		[[ " $driver_weights " == *" $name="* ]] && continue
		grep -q "^$name took " "$out" 2> /dev/null && continue
		line="$name took $secs s in this pull request's edited run (quick unit ${QUICK_SHARD:-1/1}) and has no driver weight: add about $name=$secs (this runner's figure; main's weights step gives a shard's) to driver_weights in scripts/test.sh, in its place by weight, so the driver's shards do not deal it at 3 and main's weights step does not warn"
		echo "$line" >> "$out"
		echo "::warning title=driver weights::$line" >&2
		[ -z "${GITHUB_STEP_SUMMARY:-}" ] || printf '%s\n\n' "$line" >> "$GITHUB_STEP_SUMMARY"
	done
	return 0
}

# go_test KIND ALLOW ARGS...: go test -v ARGS through scripts/ci-test.sh,
# which fails on a skip ALLOW does not match, and every skip listed in
# the job's summary under KIND: a skipped test does not pass unseen.
# last_skipped is left with the skips, "TestName: reason" a line; each
# test named in go_test_expect must have passed. go_test_wrap, when set,
# is the command it runs under (job_wrap's).
ci_test=${QUICK_CI_TEST:-scripts/ci-test.sh}
go_test() {
	local kind=$1 allow=$2 log skipped wrap=()
	shift 2
	read -ra wrap <<< "${go_test_wrap:-}"
	if [ "${#wrap[@]}" -gt 0 ] && ! command -v "${wrap[0]}" > /dev/null; then
		fail_run "$1's job runs its tests under ${wrap[*]}, which is not installed here: its tests are not run as that job runs them"
		last_skipped=
		return
	fi
	log=$(mktemp)
	echo "+ ${wrap[*]}${wrap[*]:+ }go test -v $*" >&2
	# Its output to standard error: the edited part's standard output
	# is for ci.yml ($GITHUB_OUTPUT).
	local rc=0
	local json=''
	[ -z "${go_test_cap:-}" ] || json=$log.json
	ALLOW_SKIPS=$allow CI_TEST_LOG=$log CI_TEST_JSON=$json "${wrap[@]}" "$ci_test" "$@" < /dev/null >&2 || rc=$?
	skipped=$(awk '
		/^=== (RUN|NAME|CONT) / { cur = $3; next }
		/^[ \t]+[A-Za-z0-9_]+\.go:[0-9]+: / { line = $0; sub(/^[ \t]+[A-Za-z0-9_]+\.go:[0-9]+: /, "", line); why[cur] = line; next }
		/^[ \t]*--- SKIP: / { print $3 ": " why[$3] }
	' "$log")
	# An edited test that ran out of the step's time (go test's own
	# -timeout panic): one line, saying which did not finish and which
	# never started, and that its whole run is main's. It stays a
	# failure: the edited tests run whole, and one that did not finish
	# has not passed (#1965's helper edit ran the whole-std tests into
	# the 9 and 10 minute ends without a word of why; #2396's retry
	# said "did not pass here" of each test after the cut, one line
	# each, and the cause was in none of them).
	local t q cut=
	if [ -n "${go_test_cap:-}" ] && grep -q '^panic: test timed out after' "$log"; then
		# A draft's look ahead (draft_first) under its cap: what did not
		# finish is not checked here, never a failure; the ready run's
		# first pass runs it whole. A test that failed before the cap
		# still fails: go test -json's fail events (a subtest's, though
		# the cap cut its parent), and a test the cap cut whose output
		# says a tool was not found, named as the first pass names it.
		local late capmiss rest_late capfailed=''
		late=$(awk '/^\trunning tests:/ { f = 1; next } f && /^\t\t/ { sub(/^\t\t/, ""); sub(/[ \/].*/, ""); print; next } f { exit }' "$log" | sort -u | paste -sd' ')
		capmiss=''
		[ "$kind" = "edited by this change, before any install" ] && capmiss=$(missing_tools "$log" "$late")
		[ -z "$capmiss" ] || fail_run "$kind: go test $1: $(missing_line "$capmiss")"
		rest_late=$(tr ' ' '\n' <<< "$late" | grep -vxF -f <(cut -d' ' -f1 <<< "${capmiss:-^}") | paste -sd' ')
		[ -z "$rest_late" ] || echo "::notice title=not checked here::$rest_late did not finish in this draft check's $go_test_cap: not checked here; the ready run's first pass runs it whole"
		if [ -s "$json" ]; then
			capfailed=$(jq -r 'select(.Action == "fail" and .Test != null) | .Test' "$json" 2> /dev/null | sort -u | paste -sd' ')
		else
			capfailed=$(awk '/^ *--- FAIL: / { print $3 }' "$log" | sort -u | paste -sd' ')
		fi
		[ -n "$capfailed" ] || rc=0
	fi
	if [ -n "${go_test_cap:-}" ] && [ "$rc" -eq 0 ]; then
		:
	elif [ -z "${go_test_cap:-}" ] && [[ $kind == edited* ]] && grep -q '^panic: test timed out after' "$log"; then
		local late after='' which="the edited tests"
		late=$(awk '/^\trunning tests:/ { f = 1; next } f && /^\t\t/ { sub(/^\t\t/, ""); sub(/[ \/].*/, ""); print; next } f { exit }' "$log" | sort -u | paste -sd' ')
		[[ $kind == *"with its job's tools"* ]] && which="the edited tests' retry, with their job's tools,"
		# The expected tests go test never reached: no --- line, and
		# not the one it was in.
		for t in ${go_test_expect:-}; do
			q=$(ere_quote <<< "$t")
			grep -qE -- "^ *--- [A-Z]+: $q " "$log" && continue
			cut+=" $t "
			# A subtest whose test was running did not finish with it.
			grep -qxF -- "${t%%/*}" <<< "${late// /$'\n'}" || after+="${after:+ }$t"
		done
		fail_run "$kind: go test $1: $which ran out of time ($(grep -m1 -o 'timed out after [0-9a-z.]*' "$log" | sed 's/timed out after //')): ${late:-one of them} did not finish${after:+, and $(wc -w <<< "$after") did not start: $after}. A pull request's quick tier runs an edited test whole: one test this long is main's to run (scripts/ci-slow-tests.txt), so leave its file's change to main's run or split the change; many that add up to it are the CI lane's to share out (edited_spread)"
		# A test it cut whose output says a tool was not found: its
		# subtest's FAIL never printed (the parent did not end), and the
		# line above names only the cut. Before any install, the first
		# pass's line too.
		local cutmiss=''
		[ "$kind" = "edited by this change, before any install" ] && cutmiss=$(missing_tools "$log" "$late")
		[ -z "$cutmiss" ] || fail_run "$kind: go test $1: $(missing_line "$cutmiss")"
	elif [ -n "${go_test_cap:-}" ]; then
		# The draft check's failure: its tool line once (the cap's branch
		# may have said it), then test_failure's line less its "timed
		# out" part, which is the cap's and a notice, with every failed
		# test named, a subtest's too (the cap's fail events).
		local missing=${capmiss:-} part rest='' generic seen=0
		if [ -z "$missing" ] && [ "$kind" = "edited by this change, before any install" ]; then
			missing=$(missing_tools "$log")
			[ -z "$missing" ] || fail_run "$kind: go test $1: $(missing_line "$missing")"
		fi
		generic=$(test_failure "$rc" "$allow" "$log" "$skipped")
		while IFS= read -r part; do
			[ -n "$part" ] || continue
			[[ $part == "timed out after "* ]] && continue
			if [[ $part == "failed: "* ]] && [ -n "${capfailed:-}" ]; then
				part="failed: $capfailed"
				seen=1
			fi
			rest+=${rest:+; }$part
		done <<< "${generic//; /$'\n'}"
		[ "$seen" = 1 ] || [ -z "${capfailed:-}" ] || rest="failed: $capfailed${rest:+; }$rest"
		[ -z "$rest" ] || fail_run "$kind: go test $1: $rest"
	elif [ "$rc" -ne 0 ]; then
		# Before any install, a test that fails for a tool it cannot find
		# is told so, once: the tools pass would have run it, had it
		# skipped.
		local missing=''
		[ "$kind" = "edited by this change, before any install" ] && missing=$(missing_tools "$log")
		if [ -n "$missing" ]; then
			fail_run "$kind: go test $1: $(missing_line "$missing")"
			# The rest of test_failure's line stays: another test's
			# failure, a build failure, a timeout, a skip not allowed.
			local part rest='' generic
			generic=$(test_failure "$rc" "$allow" "$log" "$skipped")
			while IFS= read -r part; do
				if [[ $part == "failed: "* ]] && ! tr ' ' '\n' <<< "${part#failed: }" | grep -qvxF -f <(cut -d' ' -f1 <<< "$missing"); then
					continue
				fi
				rest+=${rest:+; }$part
			done <<< "${generic//; /$'\n'}"
			[ -z "$rest" ] || fail_run "$kind: go test $1: $rest"
		else
			fail_run "$kind: go test $1: $(test_failure "$rc" "$allow" "$log" "$skipped")"
		fi
	fi
	# Each of go_test_expect must have run, and passed or skipped for a
	# reason ALLOW takes (TestListsAreCurrent on a pull request): a -run
	# that matches nothing ends "ok … [no tests to run]". A name may be a
	# subtest's, T/S, whose line go test indents (testdata_runs: a parent
	# whose subtest pattern matches nothing passes having run nothing).
	# One the timeout cut is in that line, not one of its own.
	for t in ${go_test_expect:-}; do
		[[ $cut == *" $t "* ]] && continue
		q=$(ere_quote <<< "$t")
		grep -qE -- "^ *--- PASS: $q " "$log" && continue
		grep -qE -- "^ *--- SKIP: $q " "$log" && grep -qE -- "$allow" <<< "$(grep -E -- "^$q: " <<< "$skipped")" && continue
		fail_run "$kind: $t did not pass here: it failed, skipped, or did not run"
	done
	# A weightless driver test this long (weights_note); not from a
	# draft's capped look ahead, whose ready run says it.
	if [[ $kind == edited* ]] && [ "$1" = ./cmd/deox ] && [ -z "${go_test_cap:-}" ]; then
		weights_note "$log"
	fi
	# The log, for arm64_fixtures to read each subtest's line in.
	last_log=
	cp "$log" "$edited_state/last.log" 2> /dev/null && last_log=$edited_state/last.log
	rm -f "$log"
	last_skipped=$skipped
	if [ -n "$skipped" ] && [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
		{
			echo "Skipped here ($kind), in $1:"
			echo
			printf '%s\n' "$skipped" | sed 's/^/- /'
			echo
		} >> "$GITHUB_STEP_SUMMARY"
	fi
}

# wasm_list_agrees: every wasm, web, UI and todo test of cmd/deox is in
# scripts/test.sh's wasm_pr_list (pr, ui or main, with its reason), and
# every test the list names is one, read from the test files (no build):
# the wasm-pr parts check the same with go test -list, but they run only
# for a web path, and a test added in another file (free_test.go's
# TestWasm*) would fail the next web pull request, not its own.
# shellcheck disable=SC2317 # called through run, from lint
wasm_list_agrees() {
	local names_re listed names ok=0
	names_re=$(sed -nE "s/^wasm_pr_names='(.*)'\$/\1/p" scripts/test.sh)
	listed=$(sed -n "/^wasm_pr_list='/,/^'\$/p" scripts/test.sh | awk 'NF >= 3 { print $3 }' | sort -u)
	names=$(grep -ohE '^func Test[A-Za-z0-9_]*\(' cmd/deox/*_test.go | sed -E 's/^func //; s/\($//' |
		grep -E -- "$names_re" | sort -u)
	if [ -z "$names_re" ] || [ -z "$listed" ]; then
		echo "scripts/test.sh has no wasm_pr_names or wasm_pr_list to read" >&2
		return 1
	fi
	local where="scripts/test.sh's wasm_pr_list" t
	while read -r t; do
		[ -n "$t" ] || continue
		echo "$t: a wasm, web, UI or todo test of cmd/deox that $where does not place: add it there as pr (before merging, on every web-path pull request), ui (std/ui's per-feature tests) or main (waits for main), with its seconds and why" >&2
		ok=1
	done < <(comm -23 <(printf '%s\n' "$names") <(printf '%s\n' "$listed"))
	while read -r t; do
		[ -n "$t" ] || continue
		echo "$t: in $where, but no test of cmd/deox: renamed or removed? Change the list with it" >&2
		ok=1
	done < <(comm -13 <(printf '%s\n' "$names") <(printf '%s\n' "$listed"))
	return "$ok"
}

# apt_lists_agree: ci.yml's quick job installs, for an edited test,
# the apt packages of the job that owns its package under that job's
# cache name; its lists must stay those jobs' (fast, driver, and the C
# half of backends), or the caches and the tests drift apart.
# shellcheck disable=SC2317 # called through run, from lint
apt_lists_agree() {
	if ! python3 -c 'import yaml' 2> /dev/null; then
		echo "no python3 with yaml here: the quick job's apt lists are not compared" >&2
		return 0
	fi
	python3 - .github/workflows/ci.yml <<'PY'
import sys, yaml
jobs = yaml.safe_load(open(sys.argv[1]))["jobs"]
def apt(job, name):
    for st in jobs[job]["steps"]:
        w = st.get("with") or {}
        if "actions/apt" in st.get("uses", "") and w.get("name") == name:
            return w["packages"].split()
quick = {st["with"]["name"]: st["with"]["packages"].split()
         for st in jobs["quick"]["steps"] if "actions/apt" in st.get("uses", "")}
want = {"fast": apt("fast", "fast"), "driver": apt("driver", "driver"),
        "windows-cross": apt("windows-cross", "windows-cross"),
        "backends-c": [i for i in jobs["backends"]["strategy"]["matrix"]["include"] if i["half"] == "c"][0]["packages"].split()}
bad = [n for n in want if quick.get(n) != want[n]]
for n in bad:
    print(f"ci.yml: the quick job's apt list {n!r} is not its job's: copy it from there", file=sys.stderr)
# A job that installs a list under the driver's cache name installs the
# driver's list (wasm-pr has a list and a cache name of its own).
wasm = [st["with"]["packages"].split() for st in jobs.get("wasm-pr", {}).get("steps", [])
        if "actions/apt" in st.get("uses", "") and st["with"].get("name") == "driver"]
if wasm and wasm[0] != want["driver"]:
    print("ci.yml: wasm-pr's apt list 'driver' is not the driver's: copy it from there", file=sys.stderr)
    bad.append("wasm-pr")
# backends-arm64's halves install the backends job's lists, half by half.
amd = {i["half"]: i["packages"].split() for i in jobs["backends"]["strategy"]["matrix"]["include"]}
for i in jobs.get("backends-arm64", {}).get("strategy", {}).get("matrix", {}).get("include", []):
    if i["packages"].split() != amd.get(i["half"]):
        print(f"ci.yml: backends-arm64's {i['half']} half's packages are not the backends job's: copy them from there", file=sys.stderr)
        bad.append("backends-arm64")
# quick-arm64 installs main's arm64 job's list (linux-arm64's 'fast').
arm = [st["with"]["packages"].split() for st in jobs.get("quick-arm64", {}).get("steps", [])
       if "actions/apt" in st.get("uses", "") and st["with"].get("name") == "fast"]
if arm and arm[0] != apt("linux-arm64", "fast"):
    print("ci.yml: quick-arm64's apt list 'fast' is not linux-arm64's: copy it from there", file=sys.stderr)
    bad.append("quick-arm64")
# wasm-pr-apt-cache fills wasm-pr's cache from main: the same name and
# the same list, or a pull request would restore a cache of other
# packages and fetch its own again.
fill = [st["with"]["packages"].split() for st in jobs.get("wasm-pr-apt-cache", {}).get("steps", [])
        if "actions/apt" in st.get("uses", "") and st["with"].get("name") == "wasm-pr"]
if fill != [apt("wasm-pr", "wasm-pr")]:
    print("ci.yml: wasm-pr-apt-cache's apt list 'wasm-pr' is not wasm-pr's: copy it from there", file=sys.stderr)
    bad.append("wasm-pr-apt-cache")
sys.exit(1 if bad else 0)
PY
}

# quick_deox: sets deox_bin to a deox built from this tree, built once
# a run of this script and never taken from an earlier one. A local run
# reused ${RUNNER_TEMP:-/tmp}/deox-quick when it was there, whichever
# checkout built it last: every lane's lint ran one branch's checker,
# failing on refusals its own change did not make, or passing on a stale
# one (#2136). The binary goes in RUNNER_TEMP in CI, the job's own (the
# runner empties it before each job), and locally, with no RUNNER_TEMP,
# under this checkout's own git directory (.git/worktrees/NAME for a
# worktree), never a path two checkouts share. QUICK_DEOX names a binary
# to use instead, built by no one (ci-quick-test.sh's stubs).
quick_deox() {
	if [ -n "${QUICK_DEOX:-}" ]; then
		deox_bin=$QUICK_DEOX
		return 0
	fi
	[ -z "${deox_bin:-}" ] || return 0
	local dir
	dir=${RUNNER_TEMP:-$(git rev-parse --absolute-git-dir)/ci-quick} || return 1
	mkdir -p "$dir" || return 1
	echo "+ go build -o $dir/deox-quick ./cmd/deox" >&2
	go build -o "$dir/deox-quick" ./cmd/deox || return 1
	deox_bin=$dir/deox-quick
}

# checker_trees: the .dx no test of the front end's packages compiles,
# checked as their own tests would read them, for a change to the
# front end's code (the lexer, the parser, the types, the checker: a
# spelling a parser change refuses as much as a checker's new rule): a construct it newly refuses in a chapter's program,
# a bench program, tools/frontend or a refeval task otherwise first
# fails on main (#2001's 15 chapter sites). `deox check TREE/...` for
# docs, bench, tools and internal/refeval (a directory of separate
# programs is checked program by program; a test-only package, a
# grader, is not built and skipped). A file a chapter shows failing (a
# markdown block's fails=FILE, relative to the page) is meant not to
# check: its errors are expected. htdocs' snippets are checked by the
# site job's htdocs/check.py on every pull request, with its own rule
# for *_refused.dx. The chapters' code in markdown blocks themselves is
# internal/tutorial's TestBlocks', which data_reads runs by name on
# such a change.
# shellcheck disable=SC2317,SC2016 # called through run, from lint; the backquotes are a markdown fence, not a command
checker_trees() {
	local deox tree out bad expected n rc files pkg listed line
	quick_deox || return 1
	deox=$deox_bin
	# fails=FILE is relative to its page: ./x.dx and ../code/x.dx
	# resolved, as the tutorial's test reads them.
	expected=$(grep -rlE '^```dx[^`]*fails=' docs --include='*.md' | while read -r md; do
		grep -oE '^```dx[^`]*fails=[^ `]+' "$md" | sed -E 's/.*fails=//' | while read -r f; do
			realpath -m --relative-to=. "$(dirname "$md")/$f"
		done
	done | sort -u)
	bad=0
	for tree in docs bench tools internal/refeval; do
		rc=0
		out=$("$deox" check "./$tree/..." 2>&1) || rc=$?
		# A lone program a directory of programs passes over has a skip
		# line of its own, naming its .dx file ("skip  docs/chapters/code/
		# web_fetch_wasi.dx (not built for linux/amd64)", #2366), before
		# its directory's line: not a package, and the summary does not
		# count it.
		n=$(grep -E '^(ok|skip|FAIL) ' <<< "$out" | grep -cvE '^skip +[^ ]+\.dx ')
		# The count deox check's last line gives (cmd/deox/checkall.go
		# always writes it: "ok: N packages …, M not built", N built and
		# M skipped, or "FAIL: K of N packages failed …, M not built", N
		# every package, skipped ones among them): every package it lists
		# must have its line, or the check stopped part way.
		listed=$(tail -n 1 <<< "$out" | sed -nE 's/^ok: ([0-9]+) packages? .*, ([0-9]+) not built$/\1 \2/p; s/^FAIL: [0-9]+ of ([0-9]+) packages? .*, [0-9]+ not built$/\1 0/p' | awk '{ print $1 + $2 }')
		echo "deox check ./$tree/...: $n of ${listed:-?} packages reported (exit $rc)" >&2
		files=$(grep -oE '^[^ :]+\.dx:[0-9]+:[0-9]+:' <<< "$out" | sed -E 's|:[0-9]+:[0-9]+:$||; s|^.*/('"$tree"'/)|\1|' | sort -u)
		# A tree whose check stopped before its packages (a parse error
		# in a shared file, a crash) checks nothing: that fails.
		if [ "$n" = 0 ] || [ "$n" != "${listed:-x}" ] || { [ "$rc" != 0 ] && [ -z "$files" ]; }; then
			while IFS= read -r line; do printf '\t%s\n' "$line"; done <<< "$out" >&2
			echo "deox check ./$tree/... reported $n packages of ${listed:-none counted}, or failed without naming a file (exit $rc): it stopped, or checked nothing" >&2
			bad=1
			continue
		fi
		# A package that failed with no file of its own named (it cannot
		# be read, an import cycle) fails too.
		while read -r pkg; do
			[ -n "$pkg" ] || continue
			grep -q "^$pkg/" <<< "$files" && continue
			grep -E "FAIL +$pkg\$" -B3 <<< "$out" | sed 's/^/	/' >&2
			echo "$pkg failed with no file named: the checker change breaks it" >&2
			bad=1
		done < <(sed -nE 's|^FAIL +(\./)?([^ ]+)$|\2|p' <<< "$out")
		while read -r f; do
			[ -n "$f" ] || continue
			grep -qxF -- "$f" <<< "$expected" && continue
			grep -E "^(\./)?$f:|/$f:" <<< "$out" | sed 's/^/	/' >&2
			echo "$f no longer checks: the change refuses it (fix the file, or mark its block fails= in the page that shows it)" >&2
			bad=1
		done <<< "$files"
	done
	return "$bad"
}

# bash32_scripts: the scripts macOS runs, under its /bin/bash, 3.2:
# those apple.yml names (bash32_lint holds it to that list) and those
# test.sh's macOS jobs start (ios-simulator's simctl-run.sh, sdl's
# ci-sdl3.sh, ios-app's and ios-app-build's examples/mobile/ios/build.sh).
bash32_scripts='scripts/ci-changes.sh scripts/ci-macos-frames.sh scripts/ci-test.sh scripts/selftests.sh scripts/test.sh scripts/simctl-run.sh scripts/ci-sdl3.sh examples/mobile/ios/build.sh'

# bash32_parse: the forms bash 3.2 cannot parse, which fail a whole
# file there before its first line runs (#2197: #1894's ;;& took out
# apple.yml's iOS job and SDL step for nine days): case's ;& and ;;&,
# |& and &>>, coproc.
bash32_parse='(;;?&([[:space:]]|$)|\|&|&>>|(^|[[:space:];])coproc[[:space:]])' # bash32: data

# bash32_run: bash 4's that 3.2 parses and fails on when it runs them:
# associative arrays, namerefs and declare -g, mapfile and readarray,
# case conversion and @ transforms, negative subscripts and substring
# lengths, exec {fd}>, wait -n, globstar and lastpipe, [ -v ] and
# [[ -v ]] (not test -v, which go test -v would match), printf's
# %(...)T.
bash32_run='((declare|local|typeset)[[:space:]]+-[a-zA-Z]*[Ang]|(^|[[:space:];|&(])(mapfile|readarray)[[:space:]]|\$\{[A-Za-z_][A-Za-z0-9_]*(\[[^]]*\])?(,,?|\^\^?)\}|\$\{[A-Za-z_][A-Za-z0-9_]*@[QEPAaKk]\}|\$\{[A-Za-z_][A-Za-z0-9_]*\[-[0-9]|\$\{[A-Za-z_][A-Za-z0-9_]*:[^}:]*:-[0-9]|exec[[:space:]]+\{[A-Za-z_][A-Za-z0-9_]*\}[<>]|wait[[:space:]]+-n|globstar|lastpipe|\[\[?[[:space:]]+-v[[:space:]]|%\([^)]*\)T)' # bash32: data

# bash32_check PATTERN FILE: FILE's lines that match PATTERN, as
# FILE:LINE: TEXT; comment lines left out, and a line that ends in
# "# bash32: data", one that holds the forms as data (these patterns,
# ci-quick-test.sh's cases).
# shellcheck disable=SC2317 # called from bash32_lint, which lint calls through run
bash32_check() {
	grep -nE -- "$1" "$2" | grep -vE '^[0-9]+:[[:space:]]*#|# bash32: data$' | sed "s|^|$2:|"
}

# bash32_lint: every script under scripts/, and the scripts macOS runs,
# free of what bash 3.2 cannot parse; those macOS runs free of bash 4's
# run-time forms too; and bash32_scripts holding every script apple.yml
# names.
# shellcheck disable=SC2317 # called through run, from lint
bash32_lint() {
	local f bad=0 hits named
	for f in scripts/*.sh $bash32_scripts; do
		[ -f "$f" ] || continue
		hits=$(bash32_check "$bash32_parse" "$f")
		[ -z "$hits" ] || { echo "$hits" >&2; echo "$f: bash 3.2 (macOS's /bin/bash) cannot parse these lines" >&2; bad=1; }
	done
	for f in $bash32_scripts; do
		[ -f "$f" ] || { echo "bash32_scripts names $f, which is not there" >&2; bad=1; continue; }
		hits=$(bash32_check "$bash32_run" "$f")
		[ -z "$hits" ] || { echo "$hits" >&2; echo "$f runs on macOS under bash 3.2, which does not have these (bash 4's)" >&2; bad=1; }
	done
	named=$(grep -vE '^[[:space:]]*#' .github/workflows/apple.yml | grep -oE 'scripts/[A-Za-z0-9_-]+\.sh' | sort -u)
	for f in $named; do
		case " $bash32_scripts " in
		*" $f "*) ;;
		*) echo "apple.yml runs $f, which bash32_scripts (scripts/ci-quick.sh) does not list" >&2; bad=1 ;;
		esac
	done
	return "$bad"
}

lint() {
	local go sh dx
	if grep -qx '.github/workflows/ci.yml' <<< "$changed"; then
		run apt_lists_agree
	fi
	# ci-quick.sh's own test of its edited tests' skips and wrapper
	# (ci-quick-test.sh), when it, its test, ci.yml (job_wrap's
	# wrapper), internal/testrun's needsLibrary (link_tools' other
	# list), apple.yml and ci-macos-frames.sh (the frame tests' two
	# lists), or ci-main-report.py (apple.yml's verdict) changes.
	if grep -qxE 'scripts/ci-quick(-test)?\.sh|\.github/workflows/(ci|apple)\.yml|scripts/ci-macos-frames\.sh|scripts/ci-main-report\.py|internal/testrun/testrun_test\.go' <<< "$changed"; then
		run scripts/ci-quick-test.sh
	fi
	if grep -qE '^(cmd/deox/[^/]+_test\.go|scripts/test\.sh)$' <<< "$changed"; then
		run wasm_list_agrees
	fi
	# scripts/test.sh read to its end, every list and pattern taken
	# (test.sh dry-run), when anything under scripts/ changes: a broken
	# quote can leave the file valid shell, which bash -n and ShellCheck
	# pass, and only running it shows (#1880's apostrophe).
	if grep -q '^scripts/' <<< "$changed"; then
		run scripts/test.sh dry-run
	fi
	# What macOS's bash 3.2 cannot run (bash32_lint), when a script,
	# the iOS app's build.sh or apple.yml changes.
	if grep -qE '^scripts/.*\.sh$|^examples/mobile/ios/build\.sh$|^\.github/workflows/apple\.yml$' <<< "$changed"; then
		run bash32_lint
	fi
	# The workflows and the local actions parsed as YAML, the shared
	# path list held to itself, actionlint where the runner has it
	# (test.sh's workflows job, prose.yml's draft lint), when anything
	# under .github/ changes: #2163's first push broke
	# actions/tree-sitter's YAML, and only its run said so.
	if grep -q '^\.github/' <<< "$changed"; then
		run scripts/test.sh ci-job workflows
	fi
	run data_reads_agree
	# scripts/std-platforms.txt, which ci-changes.sh chooses a pull
	# request's platform jobs by, held to std's files (internal/lists),
	# when a std .dx, the list, its generator or what decides a file's
	# targets (the checker, the targets) changes: a stale line would
	# leave out the job the change needs, so a draft shows it.
	if grep -qE '^std/.+\.dx$|^scripts/std-platforms\.txt$|^internal/(lists|checker|target)/[^/]+\.go$' <<< "$changed"; then
		run go test -count=1 -run '^TestStdPlatformsAreCurrent$' ./internal/lists
	fi
	# A change to the code between a source and its diagnostic
	# (frontend_changed's packages, and target's build conditions and
	# modget's module resolution, which decide what is checked): the
	# trees' .dx it compiles. Not cmd/deox, whose check command hands
	# the path to the checker and whose own tests run on its change.
	if grep -E '^internal/(lexer|token|parser|ast|expand|bind|types|checker|target|modget)/[^/]+\.go$' <<< "$changed" | grep -qv '_test\.go$'; then
		run checker_trees
	fi
	go=$(grep -E '\.go$' <<< "$changed" | while read -r f; do [ -f "$f" ] && echo "$f"; done)
	if [ -n "$go" ]; then
		echo "+ gofmt -l (the changed Go files)" >&2
		# shellcheck disable=SC2086 # one word a file
		bad=$(gofmt -l $go)
		[ -z "$bad" ] || fail_run "not gofmt'd: $bad"
		run go vet ./...
	fi
	sh=$(grep -E '\.sh$' <<< "$changed" | while read -r f; do [ -f "$f" ] && echo "$f"; done)
	if [ -n "$sh" ] && command -v shellcheck > /dev/null; then
		# shellcheck disable=SC2086 # one word a file
		run shellcheck $sh
	fi
	dx=$(grep -E '\.dx$' <<< "$changed" | grep -v '/testdata/' | while read -r f; do [ -f "$f" ] && echo "$f"; done)
	if [ -n "$dx" ]; then
		if quick_deox; then
			echo "+ deox fmt -l (the changed .dx files)" >&2
			# shellcheck disable=SC2086 # one word a file
			bad=$("$deox_bin" fmt -l $dx)
			[ -z "$bad" ] || fail_run "not deox fmt'd: $bad"
		else
			fail_run "go build ./cmd/deox failed (above): the changed .dx files' deox fmt -l did not run"
		fi
	fi
}

# plan: this share's Go tests, a line a package, the fields separated
# by the unit separator (\037; a tab is whitespace to read, which
# merges an empty field into the next): PKG, MINE, THEIRS and SKIP,
# MINE the -run pattern of the tests to run with -short ("." for all
# but the slow and the edited, which then go to -skip: SKIP, the fourth
# field) and THEIRS that of the tests the change edits, "" for none.
plan() {
	local p s ed all names held pr held_pr held_main mine theirs k=1 n=1 slow_source
	# The slow list's run, from its first line: main's (ci-slow-list.sh)
	# or, with none taken, the tree's.
	slow_source=$(sed -nE '1s/.* run ([0-9]+) on ([0-9a-f]+).*/run \1 (\2)/p' scripts/ci-slow-tests.txt)
	if [ -n "${QUICK_SHARD:-}" ]; then
		k=${QUICK_SHARD%/*}
		n=${QUICK_SHARD#*/}
	fi
	local i=0 only
	only=$(edited_only_pkgs)
	for p in $(unit_pkgs) $only; do
		i=$((i + 1))
		# An edited_only_pkgs package: its edited tests, in their share,
		# and no -short run of the rest.
		if grep -qxF -- "$p" <<< "$only"; then
			theirs=$(edited "$p" | edited_spread "$p" "$i" "$n" "$k" | paste -sd'|')
			[ -n "$theirs" ] && printf '%s\037\037%s\037\n' "$p" "$theirs"
			continue
		fi
		ed=$(edited "$p")
		s=$(skips "$p" "$ed")
		if [ "$n" -gt 1 ]; then
			# This share's tests: every N-th of the package's tests less
			# the slow ones and the edited, from the K-th; and the
			# package's edited tests in one share, the I-th of its
			# package in turn, so that one share, not every one, installs
			# their job's tools, or over the shares when one cannot hold
			# them (edited_spread).
			all=$(go test -list '.*' "$p" 2> /dev/null | grep -E '^(Test|Example)')
			names=$(grep -vxE "${s:-^\$}" <<< "$all")
			mine=$(grep -vxF "${ed:-^}" <<< "$names" | awk -v k="$k" -v n="$n" 'NR % n == k % n' | paste -sd'|')
			theirs=$(edited_spread "$p" "$i" "$n" "$k" <<< "$ed")
			theirs=$(grep -xF "${theirs:-^}" <<< "$names" | paste -sd'|')
			# What each share leaves out and why, said in its log (#2209:
			# TestBatchPackages ran in no share, slow on main's list): the
			# slow-listed tests by name, from the list ci-slow-list.sh put
			# in place, the pr ones (the heavy part runs them) apart from
			# those only main runs. A package with no test says nothing.
			if [ -n "$all" ]; then
				held=$([ -n "$s" ] && grep -xE "$s" <<< "$all")
				pr=$(awk -v p="${p#./}" '$1 == p && $4 == "pr" { print $2 }' scripts/ci-slow-tests.txt)
				held_pr=$(grep -xF "${pr:-^}" <<< "$held" | paste -sd' ')
				held_main=$(grep -vxF "${pr:-^}" <<< "$held" | paste -sd' ')
				echo "share $k/$n, ${p#./}: $(grep -c . <<< "$all") tests; $(grep -c . <<< "$held") slow on the list of ${slow_source:-scripts/ci-slow-tests.txt}, in no share: $(wc -w <<< "$held_main") run by main only (${held_main:-none}), $(wc -w <<< "$held_pr") by the heavy part (${held_pr:-none})${ed:+; $(grep -c . <<< "$ed") edited, $(tr '|' '\n' <<< "$theirs" | grep -c .) of them run whole here (edited_spread)}; $(tr '|' '\n' <<< "$mine" | grep -c .) here, -short" >&2
			fi
			[ -n "$names" ] || continue
			[ -n "$mine$theirs" ] || continue
		else
			mine=. theirs=$(paste -sd'|' <<< "$ed")
			s=$(printf '%s\n%s\n' "$s" "$ed" | grep -v '^$' | sort -u | paste -sd'|')
		fi
		printf '%s\037%s\037%s\037%s\n' "$p" "$mine" "$theirs" "$s"
	done
	data_plan
}

# edited_spread PKG I N K: of PKG's edited tests on standard input, a
# name a line, those share K of N runs. They stay together in PKG's own
# share, the I-th in turn, so that one share installs their job's
# tools, while four times their work on the slow list (twice for a pull
# request's runner against main's, twice for a tool's retry, which runs
# a test again) is within 3/4 of the share's edited_budget. Past it one
# share cannot hold them (#2396: cmd/deox's 49 edited tests, 814 s on
# the list, ran 13 minutes before the install and ran out of the 13 left
# after it, in unit 2/8, twice): they spread over the N shares, the
# heaviest first to the share holding least, from PKG's own on, and each
# share installs what its own need. A test off the list counts 3 s, the
# list's floor. plan and edited_plan both ask it, of the same names, so
# that the retry runs where the first run did (ci-quick-test holds them
# equal). The arm64 job is one share, n = 1: nothing spreads there, and
# left_test's half-budget limit is what keeps a reached slow test out.
edited_spread() {
	awk -v p="${1#./}" -v i="$2" -v n="$3" -v k="$4" -v budget="$edited_budget" '
		FNR == NR { if ($1 == p) w[$2] = $3; next }
		NF { m++; name[m] = $1; wt[m] = ($1 in w) ? w[$1] : 3; total += wt[m] }
		END {
			if (n < 1) n = 1
			home = (i - 1) % n
			me = (k - 1) % n
			if (n == 1 || 4 * total <= 3 * budget * 60 / 4) {
				if (home == me) for (j = 1; j <= m; j++) print name[j]
				exit
			}
			for (j = 1; j <= m; j++) done[j] = 0
			for (c = 1; c <= m; c++) {
				best = 0
				for (j = 1; j <= m; j++) if (!done[j] && (best == 0 || wt[j] > wt[best])) best = j
				done[best] = 1
				low = 0
				for (o = 1; o < n; o++) if (load[o] < load[low]) low = o
				load[low] += wt[best]
				if ((home + low) % n == me) mine[best] = 1
			}
			for (j = 1; j <= m; j++) if (j in mine) print name[j]
		}' scripts/ci-slow-tests.txt -
}

# device_edited PKG: an annotation on the run, and a line of the job's
# summary, for each test the change edits in PKG that only a device job
# runs, on main (device_test): no runner of a pull request's has the NDK
# and an emulator, or Xcode, so the test is not run here, and its
# reviewer is told so by name. Once a change, from the share that holds
# PKG's edited tests.
# shellcheck disable=SC2154 # set by the eval of test.sh's lists above
device_edited() {
	local t job line
	edited_all "$1" | while IFS= read -r t; do
		device_test "$1" "$t" || continue
		job=android
		matches_run "$driver_ios" "$t" && job=ios
		matches_run "$driver_macos" "$t" && job=macOS
		line="$t (${1#./}) is edited by this change and runs on main only, in the $job job: no pull-request runner has its tools. Run it where you have them, or watch main's $job job after the merge."
		echo "::warning title=An edited test main runs alone::$line" >&2
		[ -z "${GITHUB_STEP_SUMMARY:-}" ] || printf '%s\n\n' "$line" >> "$GITHUB_STEP_SUMMARY"
	done
}

# edited_plan: plan's lines for the packages whose edited tests this
# share holds, and none other: no go test -list of a package the share
# has no edited test of (plan's, for every package, is the unit step's),
# nothing at all when the change touches no _test.go and no guard
# (guard_tests) matches.
edited_plan() {
	local p s ed names theirs k=1 n=1 i=0
	grep -qE '_test\.go$' <<< "$changed" || [ -n "$(guard_pkgs)" ] || awk 'NF == 2 { f = 1 } END { exit !f }' <<< "${readers:-}" || return 0
	if [ -n "${QUICK_SHARD:-}" ]; then
		k=${QUICK_SHARD%/*}
		n=${QUICK_SHARD#*/}
	fi
	for p in $(unit_pkgs) $(edited_only_pkgs); do
		i=$((i + 1))
		arm64_takes "$p" || continue
		# The annotations once, from the package's own share; its
		# edited tests where edited_spread puts them.
		if [ "$n" -le 1 ] || [ $((i % n)) -eq $((k % n)) ]; then
			device_edited "$p"
			left_edited "$p"
		fi
		ed=$(edited "$p" | edited_spread "$p" "$i" "$n" "$k")
		[ -n "$ed" ] || continue
		s=$(skips "$p" "$ed")
		# The edited tests go test knows (a func that does not build or
		# is not a test is not named); on arm64, less those main's arm64
		# job leaves out.
		names=$(go test -list '.*' "$p" 2> /dev/null | grep -E '^(Test|Example)' | grep -vxE "${s:-^\$}")
		# shellcheck disable=SC2154 # set by the eval of test.sh's lists above
		[ "$arm64" = 1 ] && names=$(grep -vE -- "$ct_msan|$crypto_frames|$cpu_kernels" <<< "$names")
		theirs=$(grep -xF "$ed" <<< "$names" | paste -sd'|')
		[ -n "$theirs" ] && printf '%s\037\037%s\037\n' "$p" "$theirs"
	done
	return 0
}

# The edited tests' first run, before any tool is installed (the edited
# part), leaves here which of them skipped for a reason their package's
# job does not allow, a line each, PKG\037NAME, and "failed" when one
# failed; unit then runs only those again, after ci.yml has installed
# their job's tools.
edited_state=${RUNNER_TEMP:-/tmp}/quick-edited

# state_key: what the edited part's state was made for, the commit, the
# range and the share: unit takes no state made for another (a local run
# after an earlier one).
state_key() {
	echo "$(git rev-parse -q --verify HEAD) ${diff_base:-} ${diff_head:-} ${QUICK_SHARD:-}"
}

# The share's minutes for its edited tests' runs, first and again,
# however many packages it holds: the job has 35, and the share's setup
# and -short runs take the rest. budget_left prints what is left of
# them, at least 2, from the start the edited part wrote.
edited_budget=28
budget_left() {
	local start used left
	start=$(cat "$edited_state/start" 2> /dev/null || date +%s)
	used=$((($(date +%s) - start) / 60))
	left=$((edited_budget - used))
	[ "$left" -ge 2 ] || left=2
	echo "${left}m"
}

# heavy PKG NAMES: a line for the summary for each of NAMES (a -run
# alternation) that the slow list times over a minute on main's CI: it
# runs whole here, and the author should know it.
heavy() {
	local p=${1#./} n secs
	for n in ${2//|/ }; do
		secs=$(awk -v p="$p" -v n="$n" '$1 == p && $2 == n { print $3 }' scripts/ci-slow-tests.txt)
		if [ -n "$secs" ] && [ "$secs" -gt 60 ]; then
			echo "This change edits $n ($p), which runs whole here: about $(((secs + 30) / 60)) min on main's CI."
		fi
	done
}

# edited: the share's edited tests, run first as they are. A test that
# skips for a reason its package's job allows passes, listed; one that
# skips for another, a tool missing here, is left for unit to run again
# with that job's tools, the whole test (a subtest's skip names the test
# it is in), and its job printed for ci.yml's steps: fast=true,
# driver=true, cgen=true, or windows=true for a test windows-cross runs
# (toolset). A test that edits nothing pays nothing more than its own
# run.
edited_first() {
	local p mine theirs s allow line name
	rm -rf "$edited_state"
	mkdir -p "$edited_state"
	: > "$edited_state/retry"
	state_key > "$edited_state/key"
	date +%s > "$edited_state/start"
	{
	while IFS=$'\037' read -r p mine theirs s; do
		[ -n "$theirs" ] || continue
		# The docs' programs link what this runner lacks until the list is
		# installed: TestOutputs and TestExercises run after it (unit),
		# not here, where they would fail, not skip (#2041's kernels.md).
		if [ "$p" = ./internal/tutorial ] && grep -qE '(^|[|])(TestOutputs|TestExercises)([|]|$)' <<< "$theirs"; then
			line=$(docs_link_needs)
			if [ -n "$line" ]; then
				for name in TestOutputs TestExercises; do
					grep -qE "(^|[|])$name([|]|\$)" <<< "$theirs" && printf '%s\037%s\n' "$p" "$name" >> "$edited_state/retry"
				done
				echo "$line=true"
				theirs=$(tr '|' '\n' <<< "$theirs" | grep -vxE 'TestOutputs|TestExercises' | paste -sd'|')
				[ -n "$theirs" ] || continue
			fi
		fi
		allow=$(edited_skips "$p")
		heavy "$p" "$theirs" | while IFS= read -r line; do
			echo "$line" >&2
			[ -z "${GITHUB_STEP_SUMMARY:-}" ] || printf '%s\n\n' "$line" >> "$GITHUB_STEP_SUMMARY"
		done
		go_test "edited by this change, before any install" . "$p" -timeout "$(budget_left)" -run "^($theirs)\$"
		# The loop is a pipeline's, a subshell: a failure is kept in
		# a file, for unit to fail the share with.
		[ "$status" -eq 0 ] || echo failed > "$edited_state/failed"
		while IFS= read -r line; do
			[ -n "$line" ] || continue
			grep -qE -- "$allow" <<< "$line" && continue
			# TestWeb/firefox: go test -run '^(TestWeb/firefox)$'
			# matches nothing, the slash being inside the group; the
			# whole test runs again, as strictly.
			name=${line%%:*}
			echo "$(toolset "$p" "$name")=true"
			name=${name%%/*}
			grep -qxF "$p"$'\037'"$name" "$edited_state/retry" ||
				printf '%s\037%s\n' "$p" "$name" >> "$edited_state/retry"
		done <<< "$last_skipped"
	done < <(edited_plan)
	# This share's std packages that link a library this runner lacks
	# until a job's apt list is installed (link_tools): that list, for
	# unit's deox test.
	for p in $(std_share); do
		line=$(link_needs "$p")
		[ -z "$line" ] || echo "$line=true"
	done
	} | sort -u | grep -v '^none='
	[ "$arm64" = 0 ] || arm64_fixtures
	return 0
}

# arm64_fixtures: on arm64 (QUICK_ARM64), the checker's fixtures the
# change edits, each as the subtest that reads it: testdata/ok/F.dx is
# TestOK/F.dx and testdata/err/F.dx TestErrors/F.dx. A fixture can hold
# an asm block for one architecture (err/crossing.dx, ok/asm.dx), and the
# checker checks for the host: the shape of #1909 through a fixture,
# which no test file's hunk shows. Each must pass; they need no tool.
arm64_fixtures() {
	local test dir files f
	for test in TestOK:ok TestErrors:err; do
		dir=${test#*:}
		test=${test%%:*}
		files=$(grep -E "^internal/checker/testdata/$dir/[^/]+\\.dx\$" <<< "$changed" |
			while read -r f; do [ -f "$f" ] && basename "$f"; done)
		[ -n "$files" ] || continue
		# go test -run matches level by level: the test, then the file,
		# its name taken as itself (ere_quote).
		go_test "a checker fixture this change edits" . ./internal/checker -timeout "$(budget_left)" \
			-run "^$test\$/^($(ere_quote <<< "$files" | paste -sd'|'))\$"
		while read -r f; do
			grep -qE -- "^ *--- PASS: $test/$(ere_quote <<< "$f") " "${last_log:-/dev/null}" || {
				echo failed > "$edited_state/failed"
				fail_run "$test/$f did not pass on arm64: it failed, skipped, or did not run"
			}
		done <<< "$files"
	done
}

# heavy_any: run=true when a package the change touches has a pr test
# on the slow list (or the module changed: every package, which needs
# go list), run=false otherwise. heavy's list less its exclusions,
# which can only make it shorter: a share it says true for may still
# find nothing of its own, as heavy says.
# std_layout: whether the change adds, deletes or renames a std .dx,
# or edits a std .dx's @build line: what decides which files a package
# has on a target, which internal/lsp's TestRepositorySources (226 s of
# work, on main's slow list) checks across the tree (#2294 broke main
# so). The heavy part runs it then. With no range known, it does.
std_layout() {
	grep -qE '^std/.+\.dx$' <<< "$changed" || return 1
	[ -n "$diff_base" ] || return 0
	git diff --name-status "$diff_base" "$diff_head" -- 'std/*.dx' | grep -qE '^[ADR]' && return 0
	git diff -U0 "$diff_base" "$diff_head" -- 'std/*.dx' | grep -qE '^[-+][[:space:]]*@build[[:space:](]'
}
std_layout_tests='internal/lsp TestRepositorySources'
heavy_any() {
	local p
	if grep -qxE 'go\.(mod|sum)' <<< "$changed"; then
		echo run=true
		return
	fi
	if std_layout; then
		echo "a std .dx is added, removed or renamed, or its @build line changes: the heavy part runs $std_layout_tests" >&2
		echo run=true
		return
	fi
	for p in $(go_pkgs); do
		p=${p#./}
		if awk -v p="$p" '$1 == p && $4 == "pr" { f = 1 } END { exit !f }' scripts/ci-slow-tests.txt; then
			echo run=true
			return
		fi
	done
	echo "no package the change touches has a pr test on the slow list: no heavy share runs" >&2
	echo run=false
}

# heavy_part: the slow list's pr tests (heavy in work, in subtests, and in
# the quick shares until the list counted work) of each Go package the
# change touches (go_pkgs'), run as the shares ran them (-short)
# but in shares of their own: with QUICK_SHARD=K/N, the K-th of N, the
# tests dealt by their work, heaviest first, to the least loaded share.
# A package's tests that secret-scan runs whenever its code changes
# (internal/cgen's secret and scrub tests) are left to it. Every test
# named must show that it ran.
# shellcheck disable=SC2154 # secret_tests is set by the eval of test.sh's above
heavy_part() {
	local k=1 n=1 p list mine names w q t
	if [ -n "${QUICK_SHARD:-}" ]; then
		k=${QUICK_SHARD%/*}
		n=${QUICK_SHARD#*/}
	fi
	# The packages the change touches, as the unit shares take them
	# (go_pkgs: any of their .go files, test files included, and the
	# runtime's C for internal/cgen), with pr tests on the list: those
	# tests ran in the unit shares for such a change before the list
	# counted work. Less the tests the change edits, which its edited run
	# runs whole; and less internal/cgen's secret and scrub tests when
	# secret-scan runs them (its gate: internal/cgen's non-test code or
	# its runtime changed), and only then.
	local secret_runs=0 ed
	if awk '/^internal\/cgen\/[^\/]+\.go$/ && !/_test\.go$/ { f = 1 } END { exit !f }' <<< "$changed" ||
		grep -q '^internal/cgen/runtime/' <<< "$changed"; then
		secret_runs=1
	fi
	list=$( (for p in $(go_pkgs); do
		p=${p#./}
		ed=$(edited "$p")
		awk -v p="$p" '$1 == p && $4 == "pr" { print $3, $1, $2 }' scripts/ci-slow-tests.txt |
			while read -r w q t; do
				grep -qxF "$t" <<< "$ed" && continue
				if [ "$secret_runs" = 1 ] && [ "$q" = internal/cgen ] && grep -qE -- "$secret_tests" <<< "$t"; then
					continue
				fi
				echo "$w $q $t"
			done
	done
	# What a std file's addition or @build line can break (std_layout),
	# at its slow-list work.
	if std_layout; then
		while read -r q t; do
			[ -n "$q" ] || continue
			w=$(awk -v p="$q" -v n="$t" '$1 == p && $2 == n { print $3 }' scripts/ci-slow-tests.txt)
			echo "${w:-60} $q $t"
		done <<< "$std_layout_tests"
	fi) |
		sort -k1,1nr -k3,3 |
		awk -v n="$n" -v k="$k" '
			{ best = 1; for (i = 2; i <= n; i++) if (load[i] < load[best]) best = i
			  load[best] += $1; if (best == k) print $2, $3 }')
	[ -n "$list" ] || { echo "no pr test of a changed package in this share" >&2; return 0; }
	while read -r p; do
		names=$(awk -v p="$p" '$1 == p { print $2 }' <<< "$list")
		mine=$(paste -sd'|' <<< "$names")
		go_test_expect=$(paste -sd' ' <<< "$names")
		go_test "heavy, -short" . "./$p" -short -timeout 15m -run "^($mine)\$"
		go_test_expect=
	done < <(awk '{ print $1 }' <<< "$list" | sort -u)
}

unit() {
	local p mine theirs s std line k=1 n=1 fresh=0
	# The edited part's state, if it was made for this commit, range and
	# share: then only the tests it kept run again here.
	if [ -f "$edited_state/key" ] && [ "$(cat "$edited_state/key")" = "$(state_key)" ]; then
		fresh=1
	fi
	if [ -n "${QUICK_SHARD:-}" ]; then
		k=${QUICK_SHARD%/*}
		n=${QUICK_SHARD#*/}
	fi
	local whole
	while IFS=$'\037' read -r p mine theirs s whole; do
		if [ "$arm64" = 1 ]; then
			# The edited tests only, of the packages main's arm64 job runs.
			mine='' whole=''
			arm64_takes "$p" || theirs=
		fi
		if [ -n "$whole" ]; then
			# data_reads' ! rows: tests that read std as data and skip
			# under -short, whole.
			go_test_expect=${whole//|/ }
			go_test "reads std as data, whole" . "$p" -timeout 10m -run "^($whole)\$"
			go_test_expect=''
		fi
		if [ -n "$mine" ]; then
			if [ "$mine" = . ]; then
				go_test "not edited, -short" . "$p" -short -timeout 5m ${s:+-skip "^($s)\$"}
			else
				go_test "not edited, -short" . "$p" -short -timeout 5m -run "^($mine)\$"
			fi
		fi
		if [ -n "$theirs" ] && [ "$fresh" = 1 ]; then
			# The edited part ran them: again only those that skipped for
			# a tool, now installed, and none of them may skip but for a
			# reason their job allows.
			theirs=$(awk -F'\037' -v p="$p" '$1 == p { print $2 }' "$edited_state/retry" | paste -sd'|')
		fi
		if [ -n "$theirs" ]; then
			# The tests the change edits: whole, and run, not skipped.
			# 20 minutes, under the job's 35 with the -short run before
			# it, so a slow one ends in go test's dump and the summary.
			# Under the wrapper its job runs them under (job_wrap).
			go_test_expect=${theirs//|/ } go_test_wrap=$(job_wrap "$p")
			go_test "edited by this change, with its job's tools" "$(edited_skips "$p")" "$p" -timeout "$(budget_left)" -run "^($theirs)\$"
			go_test_expect='' go_test_wrap=''
		fi
	done < <(plan)
	# The tests that read a testdata file the change touches, by name
	# (testdata_readers): the slow-list ones a share skips, and those of
	# a package the unit shares do not test.
	testdata_runs
	race_runs
	if [ "$fresh" = 1 ] && [ -f "$edited_state/failed" ]; then
		if [ -s "$edited_state/reasons" ]; then
			while IFS= read -r line; do
				fail_run "in the edited part's run (its step, above): $line"
			done < "$edited_state/reasons"
		else
			fail_run "an edited test failed in the edited part's run (above, in its step)"
		fi
	fi
	# This share's std packages (none on arm64), after ci.yml installed
	# the apt list one of them links a library from (link_needs, in
	# the edited step).
	std=$(std_share)
	if [ -n "$std" ]; then
		if quick_deox; then
			for p in $std; do
				run "$deox_bin" test "$p"
			done
		else
			fail_run "go build ./cmd/deox failed (above): this share's std packages ($std) did not run"
		fi
	fi
}

# link_tools: the system libraries a std package may link (its `link
# "X"` lines) whose development files a hosted quick runner lacks until
# a job's apt list is installed, a line each: LIBRARY TOOLSET, TOOLSET
# the job whose list has it (ci.yml's quick job installs it when the
# edited step prints TOOLSET=true). #1979 met vulkan: GitHub's
# ubuntu-24.04 image has no libvulkan.so; the fast job's list has
# libvulkan-dev and lavapipe (mesa-vulkan-drivers), a Vulkan device on
# the processor, so std/gpu's tests run on a pull request as on main. A
# library not listed here that does not link fails deox test, as one
# listed does when the install did not give it: nothing is skipped.
# ci-quick-test.sh holds it to internal/testrun's needsLibrary: each
# package listed there with a library of link_tools asks for its
# toolset. #2177 met asound: the image has no libasound.so either, and
# std/audio links it on Linux (std/sync's dependents include it); the
# fast list has libasound2-dev.
link_tools="vulkan fast
asound fast"

# link_needs P: the toolset whose apt list P's test binary needs, when P,
# or a std package it imports, directly or not, links a library of
# link_tools that this runner cannot link (a probe with $CC, else cc):
# its test binary links what its imports link (#1979:
# std/tensor/device imports gpu); nothing otherwise.
link_needs() {
	local p=$1 lib tools q imp root
	local -A seen=()
	root=${p%%std/*}std
	local queue=("$p")
	while [ "${#queue[@]}" -gt 0 ]; do
		q=${queue[0]}
		queue=("${queue[@]:1}")
		[ -z "${seen[$q]:-}" ] || continue
		seen[$q]=1
		while read -r lib tools; do
			[ -n "$lib" ] || continue
			grep -qsE "^link \"$lib\"" "$q"/*.dx || continue
			if ! "${CC:-cc}" -o /dev/null -x c - "-l$lib" <<< 'int main(void) { return 0; }' > /dev/null 2>&1; then
				echo "$tools"
				return 0
			fi
		done <<< "$link_tools"
		# Its std imports, import "x" or import name "x": std/x where
		# that is a directory, under P's own std root.
		while read -r imp; do
			[ -d "$root/$imp" ] && queue+=("$root/$imp")
		done < <(sed -nE 's/^import +([A-Za-z_][A-Za-z0-9_]* +)?"([^"]+)".*/\2/p' "$q"/*.dx 2> /dev/null | sort -u)
	done
	return 0
}

# std_share: this share's std packages, as unit tests them: every N-th,
# from the K-th; none on arm64.
std_share() {
	local k=1 n=1
	[ "$arm64" = 0 ] || return 0
	if [ -n "${QUICK_SHARD:-}" ]; then
		k=${QUICK_SHARD%/*}
		n=${QUICK_SHARD#*/}
	fi
	std_pkgs | awk -v k="$k" -v n="$n" 'NR % n == k % n'
}

# editors_corpus: the directories whose .dx files the grammar must parse,
# editors/editors_test.go's corpus (ci-quick-test.sh holds the two
# lists equal).
editors_corpus='std examples bench docs/tutorial/code internal/checker/testdata/ok'

# editors_err_corpus: the fixtures a compiler stage refuses, which the
# grammar must parse too, less editors_test.go's errSyntax, the
# deliberate syntax errors (its errCorpus; ci-quick-test.sh holds the
# two lists equal, #2165).
editors_err_corpus='internal/checker/testdata/err internal/parser/testdata/errors'

# editors_err_syntax: editors_test.go's errSyntax, a path a line, read
# from the test so that there is one list.
editors_err_syntax() {
	sed -n '/^var errSyntax = map\[string\]bool{/,/^}/p' editors/editors_test.go | grep -oE '"[^"]+"' | tr -d '"'
}

# editors_grammar: whether the change touches editors/. Its tests then
# run whole: the grammar or what reads it changed (#2160 changed
# grammar.js and its parser, and no pull-request job ran ./editors).
editors_grammar() {
	grep -q '^editors/' <<< "$changed"
}

# editors_dx: the changed .dx files under editors_corpus, or under
# editors_err_corpus and not in errSyntax, that the tree still has, a
# path a line. A fixture's own directory only: errCorpus is globbed one
# level deep, as editors_test.go does.
editors_dx() {
	local d f skip
	skip=$(editors_err_syntax)
	while IFS= read -r f; do
		case $f in *.dx) ;; *) continue ;; esac
		for d in $editors_corpus; do
			case $f in
			"$d"/*)
				[ -f "$f" ] && echo "$f"
				continue 2
				;;
			esac
		done
		for d in $editors_err_corpus; do
			case $f in
			"$d"/*/*) ;;
			"$d"/*)
				[ -f "$f" ] && ! grep -qxF -- "$f" <<< "$skip" && echo "$f"
				break
				;;
			esac
		done
	done <<< "$changed"
}

editors_any() {
	if editors_grammar; then echo editors=true; else echo editors=false; fi
	if [ -n "$(editors_dx)" ]; then echo parse=true; else echo parse=false; fi
}

# editors_part: ./editors whole when editors/ changed; else the changed
# corpus .dx, parsed by the tree's grammar (#2149's namedkinds.dx, which
# the grammar refused, reached main through a green pull request). The
# parser is built into the checkout's git directory, never tree-sitter's
# shared one, which another checkout's grammar may have built
# (editors_test.go's libDir).
editors_part() {
	local files list out lib f
	if ! command -v tree-sitter > /dev/null 2>&1; then
		echo "::warning title=tree-sitter::tree-sitter is not installed (not in main's cache): the grammar is not checked against this change here; main's full job runs ./editors"
	fi
	if editors_grammar; then
		run go test -count=1 ./editors
		return
	fi
	files=$(editors_dx)
	if [ -z "$files" ]; then
		echo "no editors/ change and no changed .dx under the grammar's corpus: nothing to parse" >&2
		return
	fi
	command -v tree-sitter > /dev/null 2>&1 || return 0
	lib="$(git rev-parse --absolute-git-dir)/tree-sitter/quick"
	mkdir -p -- "$lib" || { fail_run "mkdir $lib failed"; return; }
	list=$(mktemp) || { fail_run "mktemp failed"; return; }
	while IFS= read -r f; do echo "$PWD/$f"; done <<< "$files" > "$list"
	echo "+ tree-sitter parse --quiet --stat, $(wc -l <<< "$files") changed .dx of the grammar's corpus" >&2
	if ! out=$(cd editors/tree-sitter-deox && TREE_SITTER_LIBDIR=$lib tree-sitter parse --quiet --stat --paths "$list" 2>&1); then
		fail_run "the grammar (editors/tree-sitter-deox) does not parse a changed .dx: fix the grammar, or write the program another way"
	fi
	# Less the lines about a configuration file it does not need, as
	# editors_test.go's run drops them.
	# shellcheck disable=SC2016 # the backticks are tree-sitter's text
	grep -vE 'You have not configured any parser directories|^Please run `tree-sitter init-config`|^configuration file to indicate|^language grammars\.|^$' <<< "$out"
	rm -f -- "$list"
}

# draft_first: on a draft (ci.yml's quick-lint, before its ready run),
# the edited tests of cmd/deox as the ready run's first pass runs them:
# on the runner image's PATH, before any install, so that a test that
# fails there (a missing tool it should skip for: missing_tools) shows
# on the draft, not on the ready run (#2388, #2396, #2446, #2454). Under
# a cap of draft_cap: a test past it is not checked here, a notice, and
# never a failure. Only when the change edits a cmd/deox test file.
draft_cap=3m
draft_first() {
	local names
	if ! grep -qE '^cmd/deox/[^/]+_test\.go$' <<< "$changed"; then
		echo "no cmd/deox test file changed: no draft look at its edited tests" >&2
		return
	fi
	names=$(edited ./cmd/deox | paste -sd'|')
	if [ -z "$names" ]; then
		echo "no cmd/deox test is edited: no draft look at its edited tests" >&2
		return
	fi
	# Which source the cap reads, said: jq on the runner (GitHub's
	# ubuntu-24.04 has it) or, without, -v's FAIL lines (ci-test.sh).
	if command -v jq > /dev/null 2>&1; then
		echo "draft check: what failed before the cap is read from go test -json's events"
	else
		echo "draft check: no jq here: what failed before the cap is read from go test -v's FAIL lines, which do not show a subtest's failure inside a parent the cap cut, but for a tool not found"
	fi
	go_test_cap=$draft_cap go_test_expect='' go_test "edited by this change, before any install" . ./cmd/deox -timeout "$draft_cap" -run "^($names)\$"
}

fixtures() {
	if frontend_changed; then
		run go test -timeout 5m ./internal/checker -run "^$1\$"
	else
		echo "the front end did not change: no $1" >&2
	fi
}

# The testdata readers, once (testdata_readers: git grep and go run):
# for the parts that run tests.
readers=
case "$part" in unit | edited | draft-first | heavy | all) readers=$(testdata_readers) ;; esac

case "$part" in
lint) lint ;;
unit) unit ;;
heavy) heavy_part ;;
heavy-any) heavy_any ;;
editors-any) editors_any ;;
editors) editors_part ;;
edited) edited_first; cp -- "$reasons" "$edited_state/reasons" 2> /dev/null ;;
draft-first) draft_first ;;
fixtures-ok) fixtures TestOK ;;
fixtures-err) fixtures TestErrors ;;
all) lint; unit; fixtures TestOK; fixtures TestErrors; editors_part ;;
*)
	echo "the part is lint, edited, draft-first, unit, heavy, heavy-any, editors, editors-any, fixtures-ok, fixtures-err or all, not $part" >&2
	exit 2
	;;
esac
say_reasons
exit "$status"
