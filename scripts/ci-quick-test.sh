#!/usr/bin/env bash
# A test of scripts/ci-quick.sh's edited tests on a skip for what their
# job gives them, a display (#1881): the edited part runs
# internal/cgen's TestGTKSample with nothing installed and keeps it for
# unit, which runs it again under the wrapper its job runs it under
# (ci.yml: xvfb-run -a, the C half of backends) and must fail when it
# still skips there. go test, ci-test.sh and xvfb-run are stubs: no
# test of the package runs, only ci-quick.sh's own steps.
#
#   scripts/ci-quick-test.sh
#
# ci-quick.sh's lint runs it when ci-quick.sh, this file or ci.yml
# changes.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
status=0
real_git=$(command -v git)
real_go=$(command -v go)

mkdir -p "$tmp/bin" "$tmp/xvfb" "$tmp/nodisplay"
# git: no merge commit, so every test of the changed file counts as
# edited (as in a checkout of a branch), whatever this checkout is.
cat > "$tmp/bin/git" <<EOF
#!/usr/bin/env bash
case "\$*" in
"rev-parse -q --verify HEAD^"*) exit 1 ;;
esac
exec "$real_git" "\$@"
EOF
# go: the package's test list, without building it.
cat > "$tmp/bin/go" <<EOF
#!/usr/bin/env bash
if [ "\${1:-}" = test ] && [ "\${2:-}" = -list ]; then
	printf '%s\n' TestGTKSample TestPrograms "ok  \$4 0.1s"
	exit 0
fi
exec "$real_go" "\$@"
EOF
# ci-test.sh: TestGTKSample skips for gtk4 before the install
# ($tmp/installed), for a display after it unless there is one, and
# passes with one; any other test passes. A skip ALLOW_SKIPS does not
# take fails, as in the real one. $tmp/mode makes TestGTKSample fail
# (fail) or run into go test's -timeout (timeout) instead.
cat > "$tmp/ci-test" <<EOF
#!/usr/bin/env bash
names=\$(printf '%s\n' "\$@" | sed -nE 's/^\\^\\((.*)\\)\\\$\$/\1/p' | tr '|' '\n')
mode=\$(cat "$tmp/mode" 2> /dev/null)
{
	for n in \$names; do
		echo "=== RUN   \$n"
		if [ "\$n" = TestGTKSample ] && [ "\$mode" = fail ]; then
			echo "    gtk_test.go:40: the window did not open"
			echo "--- FAIL: \$n (0.00s)"
			echo FAIL
			exit 1
		fi
		if [ "\$n" = TestGTKSample ] && [ "\$mode" = timeout ]; then
			printf 'panic: test timed out after 20m0s\n\trunning tests:\n\t\t%s (20m0s)\n' "\$n"
			exit 2
		fi
		why=
		if [ "\$n" = TestGTKSample ]; then
			if [ ! -f "$tmp/installed" ]; then
				why="the sample imports gtk/gtk.h, and pkg-config knows no gtk4 here"
			elif [ -z "\${DISPLAY:-}" ]; then
				why="the sample opens a window, and there is no display (run it under xvfb-run)"
			fi
		fi
		if [ -n "\$why" ]; then
			echo "    gtk_test.go:33: \$why"
			echo "--- SKIP: \$n (0.00s)"
			printf '%s: %s\n' "\$n" "\$why" >> "$tmp/skips"
		else
			echo "--- PASS: \$n (0.00s)"
		fi
	done
	echo ok
} | tee "\${CI_TEST_LOG:-/dev/null}"
[ "\${PIPESTATUS[0]}" = 0 ] || exit 1
[ -f "$tmp/skips" ] || exit 0
while IFS= read -r l; do
	grep -qE -- "\${ALLOW_SKIPS:-^\\\$}" <<< "\$l" || { rm -f "$tmp/skips"; exit 1; }
done < "$tmp/skips"
rm -f "$tmp/skips"
EOF
# xvfb-run: one that gives a display, and one that does not.
cat > "$tmp/xvfb/xvfb-run" <<EOF
#!/usr/bin/env bash
[ "\$1" = -a ] || { echo "xvfb-run: not ci.yml's -a" >&2; exit 2; }
shift
echo "\$*" >> "$tmp/wrapped"
DISPLAY=:99 exec "\$@"
EOF
cat > "$tmp/nodisplay/xvfb-run" <<EOF
#!/usr/bin/env bash
shift
DISPLAY= exec "\$@"
EOF
chmod +x "$tmp/bin/git" "$tmp/bin/go" "$tmp/ci-test" "$tmp/xvfb/xvfb-run" "$tmp/nodisplay/xvfb-run"

# quick PART [PATH-PREFIX]: ci-quick.sh's PART on a change to
# internal/cgen/gtk_test.go, its output in $tmp/out, as on GitHub
# (GITHUB_ACTIONS: the reasons' annotations).
quick() {
	rm -f "$tmp/wrapped"
	echo internal/cgen/gtk_test.go |
		env -u DISPLAY -u WAYLAND_DISPLAY PATH="${2:+$2:}$tmp/bin:$PATH" RUNNER_TEMP="$tmp" \
			QUICK_CI_TEST="$tmp/ci-test" GITHUB_STEP_SUMMARY= GITHUB_ACTIONS=true scripts/ci-quick.sh "$1" - > "$tmp/out" 2>&1
}

# ends_with REASON: the failed run's last lines say REASON (its
# reasons, after "failed:"), and an ::error:: annotation does (#2252:
# a reason said once, mid-log, scrolled away). No grep -q at a pipe's
# end: under pipefail the writer's broken pipe would read as no match.
ends_with() {
	local tail
	tail=$(sed -n '/^scripts\/ci-quick\.sh [a-z-]* failed:$/,$p' "$tmp/out")
	if ! awk -v s="$1" 'index($0, "  ") == 1 && index($0, s) { f = 1 } END { exit !f }' <<< "$tail"; then
		fail "the run's last lines do not say '$1'"
	elif ! awk -v s="$1" 'index($0, "::error::") == 1 && index($0, s) { f = 1 } END { exit !f }' <<< "$tail"; then
		fail "no ::error:: annotation says '$1'"
	elif grep -qvE '^(  |::error::|scripts/ci-quick\.sh [a-z-]* failed:$)' <<< "$tail"; then
		fail "lines follow the reasons at the run's end"
	fi
}

fail() {
	echo "FAIL: $*" >&2
	sed 's/^/	/' "$tmp/out" >&2
	status=1
}

# The edited part keeps TestGTKSample, and asks for cgen's tools.
rm -f "$tmp/installed"
if ! quick edited "$tmp/xvfb"; then
	fail "the edited part failed on a skip for a tool"
elif ! grep -qx cgen=true "$tmp/out"; then
	fail "the edited part did not ask for cgen's tools"
fi
touch "$tmp/installed"

# Under ci.yml's wrapper, with a display, it passes, and it ran there.
if ! quick unit "$tmp/xvfb"; then
	fail "unit failed with the wrapper giving a display"
elif ! grep -q 'TestGTKSample' "$tmp/wrapped" 2> /dev/null; then
	fail "unit ran TestGTKSample again, but not under xvfb-run -a"
fi

# Under a wrapper that gives no display, its skip fails the share: the
# skip is not one the job allows.
rm -f "$tmp/installed"
quick edited "$tmp/nodisplay"
touch "$tmp/installed"
if quick unit "$tmp/nodisplay"; then
	fail "unit passed with TestGTKSample skipped for no display"
elif ! grep -q 'TestGTKSample did not pass here' "$tmp/out"; then
	fail "unit failed, but not on TestGTKSample's skip"
else
	ends_with "go test ./internal/cgen: skips not allowed here: TestGTKSample"
	ends_with "TestGTKSample did not pass here"
fi

# A test that fails in the edited part's run fails unit, which names it
# at its end; one that times out with its job's tools, the same.
echo fail > "$tmp/mode"
quick edited "$tmp/xvfb"
rm -f "$tmp/mode"
if quick unit "$tmp/xvfb"; then
	fail "unit passed with TestGTKSample failed in the edited part"
else
	ends_with "in the edited part's run (its step, above): edited by this change, before any install: go test ./internal/cgen: failed: TestGTKSample"
fi
rm -f "$tmp/installed"
quick edited "$tmp/xvfb"
touch "$tmp/installed"
echo timeout > "$tmp/mode"
if quick unit "$tmp/xvfb"; then
	fail "unit passed with TestGTKSample timed out"
else
	# One line, the retry's, naming the test it was in; none of "did
	# not pass here" for a test the cut stopped (#2396's).
	ends_with "go test ./internal/cgen: the edited tests' retry, with their job's tools, ran out of time (20m0s): TestGTKSample did not finish"
	if grep -q 'did not pass here' "$tmp/out"; then
		fail "a timed-out retry also said 'did not pass here' of the test it cut"
	fi
fi
rm -f "$tmp/mode"
# A run that passes says no reasons.
quick unit "$tmp/xvfb"
if grep -qE '^scripts/ci-quick\.sh [a-z-]* failed:$|^::error::' "$tmp/out"; then
	fail "a passing unit printed reasons"
fi

# With no xvfb-run at all, it fails, saying so (only where the machine
# has none: a PATH cannot hide an installed one).
if ! command -v xvfb-run > /dev/null; then
	rm -f "$tmp/installed"
	quick edited
	touch "$tmp/installed"
	if quick unit; then
		fail "unit passed with no xvfb-run to run cgen's tests under"
	elif ! grep -q 'which is not installed here' "$tmp/out"; then
		fail "unit failed, but not on the missing xvfb-run"
	fi
else
	echo "xvfb-run is installed here: the case of none is not run" >&2
fi

# The wrapper is the one ci.yml's cgen job runs its tests under.
if ! grep -qF 'xvfb-run -a scripts/test.sh ci-job "cgen-' .github/workflows/ci.yml; then
	echo "FAIL: ci.yml's cgen job no longer runs under xvfb-run -a: change job_wrap in scripts/ci-quick.sh to its wrapper" >&2
	status=1
fi

# The std packages' apt list (#1979): a package that links a library of
# link_tools that the runner cannot link, itself or through a std
# package it imports, asks for that library's toolset (fast); one that
# links a library not on the list asks for nothing, and its deox test
# fails on the link. cc is a stub that links nothing.
mkdir -p "$tmp/cc" "$tmp/std/gpu" "$tmp/std/sql" "$tmp/std/tensor/device"
printf '#!/bin/sh\nexit 1\n' > "$tmp/cc/cc"
chmod +x "$tmp/cc/cc"
printf 'package gpu\n\nlink "vulkan"\n' > "$tmp/std/gpu/vk.dx"
printf 'package sql\n\nlink "sqlite3"\n' > "$tmp/std/sql/sql.dx"
printf 'package device\n\nimport "gpu"\n' > "$tmp/std/tensor/device/device.dx"
eval "$(sed -n '/^link_tools=/,/^}/p' scripts/ci-quick.sh)"
for pkg in gpu tensor/device; do
	got=$(CC="$tmp/cc/cc" link_needs "$tmp/std/$pkg")
	[ "$got" = fast ] || { echo "FAIL: std/$pkg links vulkan (itself or through gpu), which does not link here, and asks for '$got', not fast" >&2; status=1; }
done
mkdir -p "$tmp/std/audio"
printf 'package audio\n\nlink "asound"\n' > "$tmp/std/audio/alsa_linux.dx"
got=$(CC="$tmp/cc/cc" link_needs "$tmp/std/audio")
[ "$got" = fast ] || { echo "FAIL: std/audio links asound, which does not link here, and asks for '$got', not fast" >&2; status=1; }
# The tree's std/audio too: needsLibrary adds it in an init (Linux
# only), out of the map literal the loop below reads (#2177).
got=$(CC="$tmp/cc/cc" link_needs std/audio)
[ "$got" = fast ] || { echo "FAIL: the tree's std/audio asks for '$got', not fast, where asound does not link" >&2; status=1; }
got=$(CC="$tmp/cc/cc" link_needs "$tmp/std/sql")
[ -z "$got" ] || { echo "FAIL: a package linking sqlite3, which is not on link_tools, asks for '$got'" >&2; status=1; }
# On the tree: every package internal/testrun's needsLibrary lists with
# a library of link_tools (gpu, tensor/device, quantum/device for
# vulkan) asks for that library's toolset, so the two lists cannot
# drift.
# shellcheck disable=SC2154 # link_tools is set by the eval of ci-quick.sh's lines above
while read -r lib tools; do
	[ -n "$lib" ] || continue
	while read -r pkg; do
		[ -n "$pkg" ] || continue
		got=$(CC="$tmp/cc/cc" link_needs "std/$pkg")
		[ "$got" = "$tools" ] ||
			{ echo "FAIL: needsLibrary lists std/$pkg with $lib, and link_needs asks for '$got', not $tools" >&2; status=1; }
	done < <(grep -ohE '"[a-z0-9/]+": *\{[^}]*"'"$lib"'"' internal/testrun/testrun_test.go | sed -E 's/^"([^"]+)".*/\1/')
done <<< "$link_tools"
# ci.yml's quick job installs the fast list on the edited step's
# fast=true, before the unit step.
if ! grep -qF "if: \${{ steps.edited.outputs.fast == 'true' }}" .github/workflows/ci.yml; then
	echo "FAIL: ci.yml's quick job no longer installs the fast apt list on the edited step's fast=true, which link_needs prints" >&2
	status=1
fi

# A change under a package's testdata/, at any depth, tests that
# package in the unit shares and starts no heavy share; a std package's
# testdata is that package's (step 14's internal/cgen/testdata programs,
# std/encoding/yaml's suite).
td_check() {
	local want=$1 fn=$2 got
	shift 2
	# shellcheck disable=SC2034,SC2317 # changed is read by the functions eval'd from ci-quick.sh; the stub is called through $fn
	got=$(printf '%s\n' "$@" | (changed=$(cat); eval "$(sed -n '/^package_of()/,/^}/p; /^std_pkgs()/,/^}/p; /^go_pkgs()/,/^}/p; /^testdata_pkgs()/,/^}/p; /^runtime_pkgs()/,/^}/p; /^guard_tests=/,/^$/p; /^guard_edited()/,/^}/p; /^guard_pkgs()/,/^}/p; /^edited_only_pkgs()/,/^}/p; /^reader_bound=/p; /^checker_readers()/,/^}/p; /^checker_readers_pkgs()/,/^}/p; /^unit_pkgs()/,/^}/p' scripts/ci-quick.sh)"; guard_testrun() { guard_edited internal/testrun; }; guard_cmd() { guard_edited cmd/deox; }; guard_cgen() { guard_edited internal/cgen; }; guard_checker() { guard_edited internal/checker; }; unit_pkgs_cgen() { unit_pkgs | grep -x ./internal/cgen; }; "$fn") | paste -sd' ')
	[ "$got" = "$want" ] || { echo "FAIL: $fn on $*: '$got', want '$want'" >&2; status=1; }
}
td_check './internal/cgen' testdata_pkgs internal/cgen/testdata/acvp.dx
td_check './internal/checker' testdata_pkgs internal/checker/testdata/ok/sub/f.dx
td_check '' testdata_pkgs std/encoding/yaml/testdata/a/b.yaml
td_check 'std/encoding/yaml' std_pkgs std/encoding/yaml/testdata/a/b.yaml
td_check '. ./internal/cgen ./internal/lists' unit_pkgs internal/cgen/testdata/acvp.dx
# A change to the runtime's C tests internal/testrun too (#2016's task
# size), in the unit shares, beside internal/cgen.
td_check '. ./internal/cgen ./internal/lists ./internal/repl ./internal/testrun' unit_pkgs internal/cgen/runtime/deox_tasks.c
# And runs its layout readers, slow-listed or skipped under -short,
# whole as edited tests (guard_tests); a test file's change does not.
td_check 'TestConnectionLifetimeFrames TestDeepDrops TestDropPanics' guard_testrun internal/cgen/runtime/deox_tasks.c
td_check '' guard_testrun internal/testrun/x_test.go
# internal/testrun's sources run their own tests that main's slow list
# holds; a source with none (json.go) runs none, and #2209's change
# runs batch.go's, device.go's and testrun.go's together.
td_check 'TestBatchPackages TestBatchRunner' guard_testrun internal/testrun/batch.go
td_check 'TestDeviceBuildRuntimeCache' guard_testrun internal/testrun/rtcache.go
td_check 'TestSimAtomicRace TestSimForeignThread' guard_testrun internal/testrun/sim.go
td_check 'TestCtCycles TestCtTestFull' guard_testrun internal/testrun/ctrerun.go
td_check '' guard_testrun internal/testrun/json.go
td_check 'TestConnectionLifetimeFrames TestDeepDrops TestDropPanics TestBatchPackages TestBatchRunner TestDeviceBuildRuntimeCache TestCtCycles TestCtTestFull' guard_testrun internal/cgen/runtime/deox.c internal/testrun/batch.go internal/testrun/batch_test.go internal/testrun/device.go internal/testrun/testrun.go
# And cmd/deox's runtime readers (the collector's drop phases, TSan,
# allocation failure, the debuggers' task table, the task dump), alone:
# cmd/deox is not otherwise tested, unless the change touches its Go.
td_check 'TestAllocFailure TestAllocSiteRows TestAllocSiteRowsSim TestAllocSites TestCycleDropPhases TestDeadlockDumpASan TestDropPanicOnce TestGDBLLVM TestGDBTasks TestLLDBTasks TestPanicKeepsHolds TestTaskDump TestTaskDumpClangAliases TestThreadSanitizerSeesTasks' guard_cmd internal/cgen/runtime/deox_cycle.c
td_check ./cmd/deox edited_only_pkgs internal/cgen/runtime/deox_cycle.c
td_check '' edited_only_pkgs internal/cgen/runtime/deox_cycle.c cmd/deox/main.go
td_check '' edited_only_pkgs cmd/deox/main.go
# TestOwnershipAgrees (#2034) runs whole for a change to the code
# generator (its Go, its runtime, its programs), a package it imports, or a
# std .dx; alone when the change gives internal/cgen no other test.
td_check TestOwnershipAgrees guard_cgen internal/cgen/own.go
td_check TestOwnershipAgrees guard_cgen internal/cgen/testdata/x.dx
td_check TestOwnershipAgrees guard_cgen internal/checker/testdata/ok/x.dx
td_check TestOwnershipAgrees guard_cgen internal/types/types.go
td_check TestOwnershipAgrees guard_cgen internal/target/target.go
td_check TestOwnershipAgrees guard_cgen internal/gpugen/gen.go
td_check TestOwnershipAgrees guard_cgen std/strings/strings.dx
td_check TestOwnershipAgrees guard_cgen std/strings/strings_test.dx
td_check '' guard_cgen std/strings/README.md
# The code generators' Go runs cmd/deox's TestAllocFailure and
# TestDropPanicOnce whole (#2085's miss), and the allocation sweep
# (TestAllocSites, TestAllocSiteRows; asm's review of #2114), and so does
# std/prelude, whose deox code holds drop sites; other std packages do not.
td_check 'TestAllocFailure TestAllocSiteRows TestAllocSites TestDropPanicOnce' guard_cmd internal/cgen/body.go
td_check '' guard_cmd internal/cgen/testdata/x.dx
td_check 'TestAllocFailure TestAllocSiteRows TestAllocSites TestDropPanicOnce' guard_cmd std/prelude/prelude.dx
# #2091's exact files: its ready run tested an older main's rows and ran
# TestDropPanicOnce only for its own edit (ci-stale-merge.sh).
td_check 'TestAllocFailure TestAllocSiteRows TestAllocSites TestDropPanicOnce' guard_cmd cmd/deox/droppanic_test.go cmd/deox/testdata/droppanic/droppanic.dx internal/cgen/builtins.go std/prelude/prelude.dx
td_check '' guard_cmd std/strings/strings.dx
td_check ./cmd/deox edited_only_pkgs internal/cgen/llvm.go
# TestLentAgrees (#2038) runs whole for a change to the checker, a
# package it imports, its ok programs, or a std .dx; alone when the
# change gives internal/checker no other test.
td_check TestLentAgrees guard_checker internal/checker/expr.go
td_check TestLentAgrees guard_checker internal/checker/testdata/ok/x.dx
td_check TestLentAgrees guard_checker internal/target/target.go
td_check TestLentAgrees guard_checker std/strings/strings_test.dx
td_check '' guard_checker internal/cgen/own.go
td_check '' guard_checker internal/gpugen/gen.go
# A checker change's internal/cgen is a unit package now (checker_readers),
# so it is no longer edited-only: its guard test runs in its share.
td_check '' edited_only_pkgs internal/checker/expr.go
td_check ./internal/cgen unit_pkgs_cgen internal/checker/expr.go
# Every package of the module a deps-held row's package imports, as go
# list -deps says, is a trigger of that row: a new import is covered, or
# this fails (#2037: internal/target and internal/gpugen). PACKAGE TEST
# SENTINEL, the sentinel a dependency go list must name, so that a failed
# or empty go list does not pass.
while read -r pkg test sentinel; do
	deps=$(go list -deps "./$pkg" | sed -n 's|^github.com/poolpOrg/deox/||p')
	grep -qx "$sentinel" <<< "$deps" || { echo "FAIL: go list -deps ./$pkg gave no $sentinel: '$deps'" >&2; status=1; }
	for d in $deps; do
		# shellcheck disable=SC2034 # changed is read by the function eval'd from ci-quick.sh
		got=$(printf '%s/x.go\n' "$d" | (changed=$(cat); eval "$(sed -n '/^guard_tests=/,/^$/p; /^guard_edited()/,/^}/p' scripts/ci-quick.sh)"; guard_edited "$pkg"))
		grep -qx "$test" <<< "$got" || { echo "FAIL: $pkg imports $d, which $test's row does not trigger on" >&2; status=1; }
	done
done <<< 'internal/cgen TestOwnershipAgrees internal/checker
internal/checker TestLentAgrees internal/types'
td_check '' guard_cgen internal/format/format.go
td_check '' guard_cgen docs/x.md
td_check './internal/cgen ./internal/checker' edited_only_pkgs std/strings/strings.dx
td_check './internal/cgen ./internal/checker' edited_only_pkgs internal/parser/parser.go
td_check ./cmd/deox edited_only_pkgs internal/cgen/own.go
td_check './cmd/deox ./internal/checker' edited_only_pkgs std/strings/strings.dx internal/cgen/runtime/deox.c
# Each name guard_tests gives is a test of its package: a rename would
# drop it without a word (edited_plan keeps only what go test -list
# knows, and the unit step runs again only what the edited part kept).
eval "$(sed -n '/^guard_tests=/,/^$/p' scripts/ci-quick.sh)"
# shellcheck disable=SC2154 # guard_tests is set by the eval of ci-quick.sh's lines above
while read -r _ pkg tests; do
	for t in ${tests//|/ }; do
		grep -qE "^func $t\(" "$pkg"/*_test.go || { echo "FAIL: guard_tests names $t, no test of $pkg" >&2; status=1; }
	done
done <<< "$guard_tests"
# A testdata file's readers by name: a slow-list reader of by_file as
# the file's subtest (refcycles.dx: TestPrograms and TestLLVMBackend,
# 975 s and 402 s whole), another slow-list reader whole (acvp.dx's
# TestACVP, through its "acvp" driver name), and a checker fixture's
# reader in internal/cgen, a package a fixture change does not test.
td_readers() {
	local want=$1 got
	shift
	# shellcheck disable=SC2034 # changed is read by the functions eval'd from ci-quick.sh
	got=$(printf '%s\n' "$@" | (changed=$(cat); eval "$(sed -n '/^go_pkgs()/,/^}/p; /^testdata_pkgs()/,/^}/p; /^runtime_pkgs()/,/^}/p; /^reader_bound=/p; /^checker_readers()/,/^}/p; /^checker_readers_pkgs()/,/^}/p; /^unit_pkgs()/,/^}/p; /^by_file=/,/^$/p; /^testdata_names()/,/^}/p; /^testdata_readers()/,/^}/p' scripts/ci-quick.sh)"; testdata_readers) | paste -sd';')
	grep -qF -- "$want" <<< "$got" || { echo "FAIL: testdata_readers on $*: '$got', no '$want'" >&2; status=1; }
}
td_readers './internal/cgen TestPrograms refcycles.dx' internal/cgen/testdata/refcycles.dx
td_readers './internal/cgen TestLLVMBackend refcycles.dx' internal/cgen/testdata/refcycles.dx
td_readers './internal/cgen TestACVP' internal/cgen/testdata/acvp.dx
td_readers './internal/cgen TestPrograms adapterfn.dx' internal/checker/testdata/ok/adapterfn.dx
# A reader resolves to the changed path from its own package, never by a
# bare name (#2041): a nested testdata module's main.dx and deox.mod are
# its package's tests' (cmd/deox's TestAudit), not internal/cgen's
# TestPrograms/main.dx (no such subtest) nor internal/tutorial's
# TestOutputs, whose "deox.mod" is another manifest.
td_not_readers() {
	local unwanted=$1 got
	shift
	# shellcheck disable=SC2034 # changed is read by the functions eval'd from ci-quick.sh
	got=$(printf '%s\n' "$@" | (changed=$(cat); eval "$(sed -n '/^go_pkgs()/,/^}/p; /^testdata_pkgs()/,/^}/p; /^runtime_pkgs()/,/^}/p; /^reader_bound=/p; /^checker_readers()/,/^}/p; /^checker_readers_pkgs()/,/^}/p; /^unit_pkgs()/,/^}/p; /^by_file=/,/^$/p; /^testdata_names()/,/^}/p; /^testdata_readers()/,/^}/p' scripts/ci-quick.sh)"; testdata_readers) | paste -sd';')
	! grep -qF -- "$unwanted" <<< "$got" || { echo "FAIL: testdata_readers on $*: '$got' has '$unwanted'" >&2; status=1; }
}
td_readers './cmd/deox TestAudit' cmd/deox/testdata/audit/app/main.dx
# #2108's allocation tests name their programs by path: sweep.dx exactly,
# the rows' through Join("testdata/allocsites", name) and a table of names.
# Held at the line, by the test each named line is in (testdata_names,
# then scripts/ciedited): what testdata_readers then keeps depends on the
# slow list, which quick-lint takes from main's latest run (#2114).
td_named() {
	local want=$1 f=$2 got
	got=$(eval "$(sed -n '/^testdata_names()/,/^}/p' scripts/ci-quick.sh)"
		testdata_names "$f" | awk -F: '{ l[$1] = l[$1] " " $2 } END { for (t in l) print t l[t] }' |
			while read -r tf lines; do
				# shellcheck disable=SC2086 # one word a line number
				go run ./scripts/ciedited "$tf" $lines < /dev/null 2> /dev/null | sed "s|^|$tf |"
			done)
	grep -qxF -- "$want" <<< "$got" || { echo "FAIL: testdata_names on $f: '$got', no '$want'" >&2; status=1; }
}
td_named 'cmd/deox/allocsites_test.go TestAllocSites' cmd/deox/testdata/allocsites/sweep.dx
td_named 'cmd/deox/allocsites_test.go TestAllocSiteRows' cmd/deox/testdata/allocsites/timer.dx
td_named 'cmd/deox/allocsites_test.go TestAllocSiteRowsSim' cmd/deox/testdata/allocsites/simqueue.dx
td_named 'cmd/deox/cycledrop_test.go TestPanicKeepsHolds' cmd/deox/testdata/cycledrop/holds.dx
# A name beside a filepath.Join of literal segments (order_test.go's
# orderPrograms, read through Join("..", "checker", "testdata", "ok",
# name)): the slow-listed TestEvalOrderCompilers reads ok/evalorder.dx.
td_readers './internal/cgen TestEvalOrderCompilers' internal/checker/testdata/ok/evalorder.dx
td_not_readers 'main.dx' cmd/deox/testdata/audit/app/main.dx
td_not_readers './internal/' cmd/deox/testdata/audit/app/main.dx
td_not_readers './internal/tutorial' cmd/deox/testdata/audit/app/deox.mod
# A testdata file's subtest is expected by name: a parent that passes
# with no subtest run (a case whose name drifted from its file) fails,
# a #01 twin alone does not stand for the file's own subtest, and the
# file's subtest passing does.
sub_check() {
	local want=$1 out=$2 got
	# shellcheck disable=SC2016 # the stub's own variable, expanded when it runs
	printf '#!/bin/sh\nprintf %%b "%s" | tee "${CI_TEST_LOG:-/dev/null}"\n' "$out" > "$tmp/ci-sub"
	chmod +x "$tmp/ci-sub"
	got=$(
		eval "$(sed -n '/^ere_quote() {/,/^}/p; /^fail_run() {/,/^}/p; /^test_failure() {/,/^}/p; /^go_test() {/,/^}/p' scripts/ci-quick.sh)"
		# shellcheck disable=SC2034 # read by the eval'd go_test
		ci_test=$tmp/ci-sub edited_state=$tmp status=0 GITHUB_STEP_SUMMARY='' reasons=$tmp/sub-reasons''
		# shellcheck disable=SC2034 # read by the eval'd go_test
		go_test_expect=TestPrograms/x.dx
		go_test "a testdata file's subtests" . ./internal/cgen > /dev/null 2>&1
		echo "$status"
	)
	[ "$got" = "$want" ] || { echo "FAIL: go_test on '$out' gave status $got, want $want" >&2; status=1; }
}
sub_check 1 '--- PASS: TestPrograms (0.00s)\nok\n'
sub_check 1 '    --- PASS: TestPrograms/x.dx#01 (0.10s)\n--- PASS: TestPrograms (0.10s)\nok\n'
sub_check 0 '    --- PASS: TestPrograms/x.dx (0.10s)\n    --- PASS: TestPrograms/x.dx#01 (0.10s)\n--- PASS: TestPrograms (0.20s)\nok\n'
# A checker change checks the trees no checker test compiles: an error
# in a file a page shows failing (fails=) is expected; one in any other
# file fails lint, naming it. deox is a stub that reports one error.
mkdir -p "$tmp/trees"
tree_check() {
	local want=$1 file=$2 got
	# shellcheck disable=SC2016 # the stub's own $2, read when it runs
	printf '#!/bin/sh\ncase "$2" in ./docs/...) echo "ok    z"; echo "%s:3:1: refused"; echo "FAIL  %s"; echo "FAIL: 1 of 2 packages failed for linux/amd64, 0 not built"; exit 1 ;; esac\necho "ok    y"\necho "ok: 1 packages for linux/amd64, 0 not built"\n' "$file" "$(dirname "$file")" > "$tmp/trees/deox-quick"
	chmod +x "$tmp/trees/deox-quick"
	got=$(eval "$(sed -n '/^checker_trees() {/,/^}/p; /^quick_deox() {/,/^}/p' scripts/ci-quick.sh)"; QUICK_DEOX=$tmp/trees/deox-quick checker_trees > /dev/null 2>&1; echo $?)
	[ "$got" = "$want" ] || { echo "FAIL: checker_trees with an error in $file gave $got, want $want" >&2; status=1; }
}
tree_check 0 docs/chapters/code/arenas_outside.dx
tree_check 1 docs/chapters/code/arenas_tree.dx
# A tree whose check names no file and checks no package fails.
printf '#!/bin/sh\necho "panic: something"\nexit 2\n' > "$tmp/trees/deox-quick"
got=$(eval "$(sed -n '/^checker_trees() {/,/^}/p; /^quick_deox() {/,/^}/p' scripts/ci-quick.sh)"; QUICK_DEOX=$tmp/trees/deox-quick checker_trees > /dev/null 2>&1; echo $?)
[ "$got" = 1 ] || { echo "FAIL: checker_trees passed a deox check that checked nothing and named no file" >&2; status=1; }
# A check that stops part way (fewer package lines than its count) fails.
printf '#!/bin/sh\necho "ok    a"\necho "ok: 3 packages for linux/amd64, 0 not built"\n' > "$tmp/trees/deox-quick"
got=$(eval "$(sed -n '/^checker_trees() {/,/^}/p; /^quick_deox() {/,/^}/p' scripts/ci-quick.sh)"; QUICK_DEOX=$tmp/trees/deox-quick checker_trees > /dev/null 2>&1; echo $?)
[ "$got" = 1 ] || { echo "FAIL: checker_trees passed a check that reported 1 of 3 packages" >&2; status=1; }
# A failing check's count includes its skipped packages (FAIL: K of N, M
# not built: N is every package): an expected failure beside a skip passes.
# shellcheck disable=SC2016 # the stub's own $2, read when it runs
printf '#!/bin/sh\ncase "$2" in ./docs/...) echo "ok    z"; echo "skip  w (not built for linux/amd64)"; echo "docs/chapters/code/arenas_outside.dx:3:1: refused"; echo "FAIL  docs/chapters/code"; echo "FAIL: 1 of 3 packages failed for linux/amd64, 1 not built"; exit 1 ;; esac\necho "ok    y"\necho "ok: 1 packages for linux/amd64, 0 not built"\n' > "$tmp/trees/deox-quick"
got=$(eval "$(sed -n '/^checker_trees() {/,/^}/p; /^quick_deox() {/,/^}/p' scripts/ci-quick.sh)"; QUICK_DEOX=$tmp/trees/deox-quick checker_trees > /dev/null 2>&1; echo $?)
[ "$got" = 0 ] || { echo "FAIL: checker_trees miscounted a failing tree with a skipped package" >&2; status=1; }
# A lone program passed over in a directory of programs has a skip line
# naming its .dx file (#2366): not a package, so 2 of 2, not 3.
printf '#!/bin/sh\necho "ok    z"\necho "skip  docs/chapters/code/web_fetch_wasi.dx (not built for linux/amd64)"\necho "ok    docs/chapters/code"\necho "ok: 2 packages for linux/amd64, 0 not built"\n' > "$tmp/trees/deox-quick"
got=$(eval "$(sed -n '/^checker_trees() {/,/^}/p; /^quick_deox() {/,/^}/p' scripts/ci-quick.sh)"; QUICK_DEOX=$tmp/trees/deox-quick checker_trees > /dev/null 2>&1; echo $?)
[ "$got" = 0 ] || { echo "FAIL: checker_trees counted a lone program's skip line as a package" >&2; status=1; }
# A package that fails with no file named (an import cycle) fails.
printf '#!/bin/sh\necho "ok    a"\necho "import cycle"\necho "FAIL  docs/x/code"\necho "FAIL: 1 of 2 packages failed for linux/amd64, 0 not built"\nexit 1\n' > "$tmp/trees/deox-quick"
got=$(eval "$(sed -n '/^checker_trees() {/,/^}/p; /^quick_deox() {/,/^}/p' scripts/ci-quick.sh)"; QUICK_DEOX=$tmp/trees/deox-quick checker_trees > /dev/null 2>&1; echo $?)
[ "$got" = 1 ] || { echo "FAIL: checker_trees passed a package that failed with no file named" >&2; status=1; }
# quick_deox builds from this tree each run, never taking a binary that
# is there (#2136: a shared /tmp/deox-quick ran another checkout's
# checker), once a run, and locally under this checkout's git directory.
# go is a stub, a function, that counts its builds.
mkdir -p "$tmp/qd/temp"
echo stale > "$tmp/qd/temp/deox-quick"
# shellcheck disable=SC2154,SC2317 # deox_bin is set by quick_deox, eval'd from ci-quick.sh; go is called by it
got=$(eval "$(sed -n '/^quick_deox() {/,/^}/p' scripts/ci-quick.sh)"
	go() { echo build >> "$tmp/qd/builds"; echo fresh > "$3"; }
	unset QUICK_DEOX deox_bin
	RUNNER_TEMP=$tmp/qd/temp
	quick_deox 2> /dev/null && quick_deox 2> /dev/null && echo "$deox_bin $(cat "$deox_bin") $(wc -l < "$tmp/qd/builds")")
[ "$got" = "$tmp/qd/temp/deox-quick fresh 1" ] || { echo "FAIL: quick_deox gave '$got', want a fresh build, once, in RUNNER_TEMP" >&2; status=1; }
# shellcheck disable=SC2154,SC2317 # deox_bin is set by quick_deox, eval'd from ci-quick.sh; go is called by it
got=$(eval "$(sed -n '/^quick_deox() {/,/^}/p' scripts/ci-quick.sh)"
	go() { echo fresh > "$3"; }
	unset QUICK_DEOX deox_bin RUNNER_TEMP
	quick_deox 2> /dev/null && echo "$deox_bin")
want="$(git rev-parse --absolute-git-dir)/ci-quick/deox-quick"
[ "$got" = "$want" ] || { echo "FAIL: quick_deox without RUNNER_TEMP built at '$got', want '$want'" >&2; status=1; }
rm -f -- "$want"
# A std testdata change whose package links a library the runner lacks
# (std/gpu, vulkan) asks for that library's apt list through the edited
# step, as a change to the package's .dx does (#1990's fast=true).
if ! printf 'std/gpu/testdata/kernel.spv\n' | CC="$tmp/cc/cc" QUICK_SHARD=1/1 RUNNER_TEMP="$tmp" GITHUB_STEP_SUMMARY='' \
	scripts/ci-quick.sh edited - 2> /dev/null | grep -qx fast=true; then
	echo "FAIL: a change under std/gpu/testdata did not ask for the fast apt list" >&2
	status=1
fi
if printf 'internal/checker/testdata/ok/f.dx\n' | scripts/ci-quick.sh heavy-any - 2> /dev/null | grep -qx run=true; then
	echo "FAIL: a checker fixture change alone starts a heavy share" >&2
	status=1
fi

# A .dx the formatter's tree test walks, a checker fixture among them
# (#2015's boundmuthandle.dx), runs TestTreeIsFormatted by name.
# shellcheck disable=SC2034 # changed is read by the functions eval'd from ci-quick.sh
got=$(printf 'internal/checker/testdata/ok/x.dx\n' | (changed=$(cat); eval "$(sed -n '/^data_reads=/,/^}/p; /^go_pkgs()/,/^}/p; /^testdata_pkgs()/,/^}/p; /^runtime_pkgs()/,/^}/p; /^reader_bound=/p; /^checker_readers()/,/^}/p; /^checker_readers_pkgs()/,/^}/p; /^unit_pkgs()/,/^}/p' scripts/ci-quick.sh)"; data_plan) | tr '\037' ' ')
grep -q 'internal/format TestTreeIsFormatted' <<< "$got" || { echo "FAIL: a checker fixture change does not run TestTreeIsFormatted: $got" >&2; status=1; }

# A std .dx edit runs the tests that read std's declarations as data
# (#2449): internal/checker's TestLentAgrees -short among its row, and
# internal/testrun's TestStdBatchState whole (a ! row: it skips under
# -short), in data_plan's fifth field, even when the change also edits
# internal/testrun's code and unit_pkgs runs that package -short.
dp() { (changed=$(cat); eval "$(sed -n '/^data_reads=/,/^}/p; /^go_pkgs()/,/^}/p; /^testdata_pkgs()/,/^}/p; /^runtime_pkgs()/,/^}/p; /^reader_bound=/p; /^checker_readers()/,/^}/p; /^checker_readers_pkgs()/,/^}/p; /^unit_pkgs()/,/^}/p' scripts/ci-quick.sh)"; data_plan) | tr '\037' '#'; }
for c in 'std/internal/frames/frames.dx' $'std/internal/frames/frames.dx\ninternal/testrun/batch.go'; do
	got=$(printf '%s\n' "$c" | dp)
	grep -qE '^\./internal/testrun#[^#]*###TestStdBatchState$' <<< "$got" || { echo "FAIL: a std .dx edit ($c) does not run TestStdBatchState whole: $got" >&2; status=1; }
	grep -qE '^\./internal/checker#[^#]*TestLentAgrees' <<< "$got" || { echo "FAIL: a std .dx edit ($c) does not run TestLentAgrees: $got" >&2; status=1; }
done
got=$(printf 'internal/testrun/batch.go\n' | dp)
grep -q 'TestStdBatchState' <<< "$got" && { echo "FAIL: a change with no std .dx runs TestStdBatchState as data: $got" >&2; status=1; }
# unit runs the fifth field whole, not -short.
# shellcheck disable=SC2034,SC2317 # read by and called from the eval'd unit
got=$( (eval "$(sed -n '/^unit() {/,/^}/p' scripts/ci-quick.sh)"
	plan() { printf '%s\037%s\037%s\037%s\037%s\n' ./internal/testrun '' '' '' TestStdBatchState; }
	go_test() { echo "RAN $*"; }
	state_key() { echo k; }; testdata_runs() { :; }; std_share() { :; }; job_wrap() { :; }; edited_skips() { :; }; budget_left() { echo 1m; }
	arm64=0 edited_state=$tmp/sd-state QUICK_SHARD='' unit 2>&1) )
grep -qx 'RAN reads std as data, whole \. \./internal/testrun -timeout 10m -run ^(TestStdBatchState)\$' <<< "$got" || { echo "FAIL: unit does not run a ! row's tests whole: $got" >&2; status=1; }

# std_layout, on a repository of its own: a std .dx added, removed or
# renamed, or an @build line changed, runs internal/lsp's
# TestRepositorySources in the heavy part (#2294); an edit of a std
# .dx's body does not, nor a change outside std, and no known range
# does.
sl=$tmp/std-layout
mkdir -p "$sl/std/a"
printf '@build(os != "none")\npub fn f() -> int { return 1 }\n' > "$sl/std/a/a.dx"
printf 'pub fn g() -> int { return 2 }\n' > "$sl/std/a/b.dx"
git -C "$sl" init -q && git -C "$sl" add -A && git -C "$sl" -c user.name=t -c user.email=t@t commit -qm base
# shellcheck disable=SC2034 # diff_base and diff_head are read by the eval'd std_layout
slc() { # NAME CHANGED: commit the work tree, std_layout on base..HEAD, reset
	git -C "$sl" add -A && git -C "$sl" -c user.name=t -c user.email=t@t commit -qm "$1" --allow-empty
	if (cd "$sl" && eval "$(sed -n '/^std_layout() {/,/^}/p' "$OLDPWD/scripts/ci-quick.sh")"
		changed=$2 diff_base=$(git rev-parse HEAD^) diff_head=HEAD std_layout); then echo "$1 yes"; else echo "$1 no"; fi
	git -C "$sl" reset -q --hard HEAD^
}
got=$(
	sed -i 's/return 1/return 3/' "$sl/std/a/a.dx"; slc body std/a/a.dx
	printf 'pub fn h() -> int { return 4 }\n' > "$sl/std/a/c.dx"; slc add std/a/c.dx
	rm "$sl/std/a/b.dx"; slc delete std/a/b.dx
	git -C "$sl" mv std/a/b.dx std/a/d.dx; slc rename $'std/a/b.dx\nstd/a/d.dx'
	sed -i 's/os != "none"/os != "wasi"/' "$sl/std/a/a.dx"; slc build std/a/a.dx
	slc outside internal/x/x.go)
want='body no
add yes
delete yes
rename yes
build yes
outside no'
[ "$got" = "$want" ] || { echo "FAIL: std_layout: $(paste -sd' ' <<< "$got"), not $(paste -sd' ' <<< "$want")" >&2; status=1; }
# shellcheck disable=SC2034 # read by the eval'd std_layout
got=$( (eval "$(sed -n '/^std_layout() {/,/^}/p' scripts/ci-quick.sh)"; changed=std/a/a.dx diff_base='' diff_head=''; std_layout && echo yes) )
[ "$got" = yes ] || { echo "FAIL: std_layout with no range known does not run the test" >&2; status=1; }
# The heavy part: TestRepositorySources at its slow-list work when
# std_layout says so, and heavy_any's run=true; neither otherwise.
# shellcheck disable=SC2034,SC2317 # read by and called from the eval'd heavy_part and heavy_any
hp() { (eval "$(sed -n '/^std_layout_tests=/p; /^heavy_any() {/,/^}/p; /^heavy_part() {/,/^}/p' scripts/ci-quick.sh)"
	go_pkgs() { :; }; edited() { :; }
	go_test() { echo "RAN $*"; }
	changed=std/a/a.dx
	if [ "$1" = yes ]; then std_layout() { return 0; }; else std_layout() { return 1; }; fi
	QUICK_SHARD='' heavy_any 2> /dev/null; QUICK_SHARD='' heavy_part 2>&1); }
got=$(hp yes)
{ grep -qx 'run=true' <<< "$got" && grep -qx 'RAN heavy, -short \. \./internal/lsp -short -timeout 15m -run ^(TestRepositorySources)\$' <<< "$got"; } ||
	{ echo "FAIL: a std layout change does not run TestRepositorySources in the heavy part: $got" >&2; status=1; }
got=$(hp no)
{ grep -qx 'run=false' <<< "$got" && ! grep -q 'TestRepositorySources' <<< "$got"; } ||
	{ echo "FAIL: a std .dx body edit runs TestRepositorySources: $got" >&2; status=1; }

# ere_quote: a name with an extended regular expression's characters
# matches itself only.
eval "$(sed -n '/^ere_quote() {/,/^}/p' scripts/ci-quick.sh)"
for name in 'x+y(1).dx' 'a[2]{b}|c?.dx' 'plain.dx'; do
	q=$(ere_quote <<< "$name")
	grep -qE -- "^$q\$" <<< "$name" || { echo "FAIL: ere_quote's $q does not match $name" >&2; status=1; }
	! grep -qE -- "^$q\$" <<< "${name/./X}" || { echo "FAIL: ere_quote's $q matches ${name/./X}" >&2; status=1; }
done
# A + quoted is a plus, not a quantifier: x+y(1).dx's pattern, unquoted,
# would match xxy1.dx.
! grep -qE -- "^$(ere_quote <<< 'x+y(1).dx')\$" <<< 'xxy1.dx' || { echo "FAIL: ere_quote leaves + a quantifier" >&2; status=1; }
# ere_quote takes guard_tests' names as themselves, as go_test's
# PASS-line check reads them (go_test_expect), and the format row's
# TestTreeIsFormatted. Each matches its own PASS line and not a longer
# name's.
# shellcheck disable=SC2154 # guard_tests is set by the eval of ci-quick.sh's lines
names=$(eval "$(sed -n '/^guard_tests=/,/^$/p' scripts/ci-quick.sh)"; awk '{ print $3 }' <<< "$guard_tests" | tr '|' '\n')
for t in $names TestTreeIsFormatted; do
	q=$(ere_quote <<< "$t")
	grep -qE -- "^ *--- PASS: $q " <<< "--- PASS: $t (1.00s)" || { echo "FAIL: ere_quote's $q does not match $t's PASS line" >&2; status=1; }
	! grep -qE -- "^ *--- PASS: $q " <<< "--- PASS: ${t}X (1.00s)" || { echo "FAIL: ere_quote's $q matches ${t}X's PASS line" >&2; status=1; }
done

# internal/tutorial's TestOutputs and TestExercises build the docs'
# programs, which link the Vulkan loader through gpu (kernels.md's
# saxpy): without it they fail, not skip (#2041's unit 1/8), so the edited
# part names the fast list and leaves them to unit's run after it.
# shellcheck disable=SC2034,SC2317 # read by the functions eval'd from ci-quick.sh; the stubs are called by them
got=$( (eval "$(sed -n '/^docs_link_needs()/,/^}/p' scripts/ci-quick.sh)"; link_needs() { [ "$1" = std/gpu ] && echo fast; }; docs_link_needs) )
[ "$got" = fast ] || { echo "FAIL: docs_link_needs with gpu's library missing: '$got', want 'fast'" >&2; status=1; }
# And the pages' fenced programs: crypto/mlkem is imported only in
# docs/*.md's blocks (no docs/*.dx imports it).
# shellcheck disable=SC2317 # the stub is called by the function eval'd from ci-quick.sh
got=$( (eval "$(sed -n '/^docs_link_needs()/,/^}/p' scripts/ci-quick.sh)"; link_needs() { [ "$1" = std/crypto/mlkem ] && echo fast; }; docs_link_needs) )
[ "$got" = fast ] || { echo "FAIL: docs_link_needs does not read the pages' fenced imports: '$got', want 'fast'" >&2; status=1; }
# shellcheck disable=SC2034,SC2317 # read by the functions eval'd from ci-quick.sh; the stubs are called by them
got=$( (changed=internal/x/testdata/y.dx; RUNNER_TEMP=$tmp; arm64=0; status=0
	eval "$(sed -n '/^edited_state=/p; /^state_key()/,/^}/p; /^edited_first()/,/^}/p' scripts/ci-quick.sh)"
	edited_plan() { printf './internal/tutorial\037\037TestOutputs|TestBlocks\037\n'; }
	docs_link_needs() { echo fast; }
	heavy() { :; }; edited_skips() { echo '^$'; }; toolset() { echo fast; }; std_share() { :; }
	go_test() { echo "ran: $*" >&2; last_skipped=; }
	edited_first 2>&1; echo "retry: $(tr '\037' ' ' < "$RUNNER_TEMP/quick-edited/retry")") )
grep -qx 'fast=true' <<< "$got" || { echo "FAIL: edited_first with TestOutputs and the docs' library missing does not ask for the fast list: $got" >&2; status=1; }
grep -q 'retry: ./internal/tutorial TestOutputs' <<< "$got" || { echo "FAIL: edited_first does not leave TestOutputs to unit's run: $got" >&2; status=1; }
grep -q 'ran: .*TestOutputs' <<< "$got" && { echo "FAIL: edited_first ran TestOutputs before the fast list: $got" >&2; status=1; }
grep -q 'ran: .*TestBlocks' <<< "$got" || { echo "FAIL: edited_first did not run TestBlocks: $got" >&2; status=1; }

# A package's edited tests stay in its own share while a share holds
# them, and spread over the shares, each test in one, when four times
# their slow-list work passes 3/4 of edited_budget (#2396: cmd/deox's 49
# edited tests ran out of unit 2/8's time twice).
# shellcheck disable=SC2034 # read by the function eval'd from ci-quick.sh
got=$( (eval "$(sed -n '/^edited_budget=/p; /^edited_spread()/,/^}/p' scripts/ci-quick.sh)"
	few=$(printf '%s\n' TestFreeAsm TestWasm TestNotListed)
	for k in 1 2 3 4; do echo "few $k: $(edited_spread ./cmd/deox 2 4 "$k" <<< "$few" | paste -sd' ')"; done
	many=$(awk '$1 == "cmd/deox" { print $2 }' scripts/ci-slow-tests.txt | head -40)
	for k in 1 2 3 4; do edited_spread ./cmd/deox 2 4 "$k" <<< "$many" | sed "s/^/$k /"; done) )
want_few=$(printf 'few 1: \nfew 2: TestFreeAsm TestWasm TestNotListed\nfew 3: \nfew 4: ')
[ "$(grep '^few' <<< "$got")" = "$want_few" ] || { echo "FAIL: edited_spread moved a light package's edited tests out of its share:" >&2; grep '^few' <<< "$got" >&2; status=1; }
spread=$(grep -v '^few' <<< "$got")
[ "$(awk '{ print $2 }' <<< "$spread" | sort | uniq -d)" = "" ] || { echo "FAIL: edited_spread put a test in two shares" >&2; status=1; }
[ "$(wc -l <<< "$spread")" -eq 40 ] || { echo "FAIL: edited_spread left a test in no share: $(wc -l <<< "$spread") of 40" >&2; status=1; }
[ "$(awk '{ print $1 }' <<< "$spread" | sort -u | wc -l)" -eq 4 ] || { echo "FAIL: edited_spread did not use the four shares for 40 slow tests" >&2; status=1; }

# plan and edited_plan put each edited test of a spread package in the
# same share: the retry (unit, from plan's names when the edited part's
# state is stale, from the edited part's when not) runs where the first
# run did, and with plan's tests left out of the -short run there.
# shellcheck disable=SC2030,SC2034,SC2317 # QUICK_SHARD is the subshell's own; read by the functions eval'd from ci-quick.sh; the stubs are called by them
got=$( (eval "$(sed -n '/^edited_budget=/p; /^edited_spread()/,/^}/p; /^plan()/,/^}/p; /^edited_plan()/,/^}/p' scripts/ci-quick.sh)"
	many=$(awk '$1 == "cmd/deox" { print $2 }' scripts/ci-slow-tests.txt | head -40)
	changed=cmd/deox/x_test.go readers='' arm64=0
	unit_pkgs() { printf '%s\n' ./internal/a ./cmd/deox ./internal/b; }
	edited_only_pkgs() { :; }; guard_pkgs() { :; }; data_plan() { :; }
	arm64_takes() { :; }; device_edited() { :; }; left_edited() { :; }; skips() { :; }
	edited() { [ "$1" = ./cmd/deox ] && printf '%s\n' "$many"; }
	go() { printf '%s\n' TestOther "$many" "ok ./cmd/deox 0.1s"; }
	for k in 1 2 3 4; do
		export QUICK_SHARD=$k/4
		a=$(plan 2> /dev/null | awk -F'\037' '$1 == "./cmd/deox" { print $3 }')
		b=$(edited_plan 2> /dev/null | awk -F'\037' '$1 == "./cmd/deox" { print $3 }')
		echo "$k ${a:--} ${b:--}"
	done) )
while read -r k a b; do
	[ "$a" = "$b" ] || { echo "FAIL: share $k/4: plan's edited tests of cmd/deox ($a) are not edited_plan's ($b)" >&2; status=1; }
done <<< "$got"
[ "$(awk '$2 != "-" { n++ } END { print n + 0 }' <<< "$got")" -eq 4 ] || { echo "FAIL: 40 slow edited tests of one package did not spread over plan's four shares: $got" >&2; status=1; }

# A timed-out edited run says, in its one line, which test it was in and
# which expected tests never started: a subtest of the running test is
# not one of those.
# shellcheck disable=SC2030,SC2034,SC2317 # go_test_expect is the subshell's own; read by the functions eval'd from ci-quick.sh; the stubs are called by them
got=$( (eval "$(sed -n '/^ere_quote()/,/^}/p; /^test_failure()/,/^}/p; /^go_test()/,/^}/p' scripts/ci-quick.sh)"
	cat > "$tmp/cut-test" <<'EOF'
#!/usr/bin/env bash
printf '=== RUN   TestA\n--- PASS: TestA (1.00s)\n=== RUN   TestB\npanic: test timed out after 13m0s\n\trunning tests:\n\t\tTestB (2s)\n\n' | tee "$CI_TEST_LOG"
exit 2
EOF
	chmod +x "$tmp/cut-test"
	ci_test=$tmp/cut-test edited_state=$tmp/cut-state
	mkdir -p "$edited_state"
	fail_run() { echo "FAIL_RUN: $*"; }
	go_test_expect="TestA TestB TestB/sub TestC TestD"
	go_test "edited by this change, with its job's tools" '^$' ./cmd/deox -run x 2> /dev/null) )
grep -q "FAIL_RUN: .*the edited tests' retry, with their job's tools, ran out of time (13m0s): TestB did not finish, and 2 did not start: TestC TestD\." <<< "$got" || { echo "FAIL: the timed-out retry's line does not name TestB and the two that did not start: $got" >&2; status=1; }
[ "$(grep -c '^FAIL_RUN' <<< "$got")" -eq 1 ] || { echo "FAIL: a timed-out retry failed with more than one line: $got" >&2; status=1; }

# race_runs: a change to a Go file of internal/types, cgen or checker
# runs race_tests under -race, once, in share 1 (#2421): internal/types
# whole, and cgen's TestGenerateConcurrently by name, expected to pass
# (go_test_expect: a renamed test fails the step); a testdata change,
# another package's, or the arm64 job runs none.
# shellcheck disable=SC2031,SC2034,SC2317 # QUICK_SHARD and go_test_expect are this subshell's, not another row's; read by the function eval'd from ci-quick.sh; the stubs are called by it
got=$( (eval "$(sed -n '/^race_tests=/p; /^race_paths=/p; /^race_runs()/,/^}/p' scripts/ci-quick.sh)"
	go_test() { echo "ran $QUICK_SHARD allow=$2 ${*:3} expect=${go_test_expect:-}"; }
	for c in internal/types/instance.go internal/checker/check.go internal/types/testdata/x.dx internal/lists/lists.go; do
		changed=$c
		for a in 0 1; do
			arm64=$a
			for k in 1 2 3; do QUICK_SHARD=$k/3 race_runs | sed "s|^|$c arm64=$a |"; done
		done
	done) )
types='ran 1/3 allow=. ./internal/types -race -count=1 -timeout 5m expect='
cgen='ran 1/3 allow=^$ ./internal/cgen -race -count=1 -timeout 5m -run ^(TestGenerateConcurrently)$ expect=TestGenerateConcurrently'
want=$(printf '%s arm64=0 %s\n' internal/types/instance.go "$types" internal/types/instance.go "$cgen" internal/checker/check.go "$types" internal/checker/check.go "$cgen")
[ "$got" = "$want" ] || { echo "FAIL: race_runs:" >&2; echo "  got:  $got" >&2; echo "  want: $want" >&2; status=1; }

# And unit calls it (asm's mutation on #2424: the row above holds the
# function, not its call).
sed -n '/^unit() {/,/^}/p' scripts/ci-quick.sh | grep -qx $'\trace_runs' || { echo "FAIL: ci-quick.sh's unit does not call race_runs" >&2; status=1; }

# An edited test that fails before any install for a tool it cannot
# find (exec.LookPath's "executable file not found in $PATH") is named
# with the tool, once, in place of the bare failure (#2388, #2396,
# #2446); the rest of the failure keeps its own line (TestSkips, a skip
# this job does not allow, and another test's failure), a test that
# skipped is not in the tool's line, and the pass with the job's tools
# says nothing of the kind.
# shellcheck disable=SC2016,SC2034,SC2317 # the stub's $CI_TEST_LOG is its own; read by the functions eval'd from ci-quick.sh; the stubs are called by them
mt() { (eval "$(sed -n '/^ere_quote()/,/^}/p; /^missing_tools()/,/^}/p; /^missing_line()/,/^}/p; /^test_failure()/,/^}/p; /^go_test()/,/^}/p' scripts/ci-quick.sh)"
	printf '#!/usr/bin/env bash\ncat "%s" | tee "$CI_TEST_LOG"\nexit 1\n' "$tmp/mt.log" > "$tmp/mt-test"
	chmod +x "$tmp/mt-test"
	ci_test=$tmp/mt-test edited_state=$tmp/mt-state
	mkdir -p "$edited_state"
	fail_run() { echo "FAIL_RUN: $*"; }
	go_test_expect=''
	go_test "$1" '^$' ./internal/x -run x 2> /dev/null > "$tmp/mt.out"
	cat "$tmp/mt.out"); }
# shellcheck disable=SC2016 # $PATH is go test's text
printf '=== RUN   TestLLD\n    lld_test.go:20: exec: "ld.lld": executable file not found in $PATH\n--- FAIL: TestLLD (0.01s)\n=== RUN   TestBoth\n=== RUN   TestBoth/x\n    b_test.go:9: exec: "clang": executable file not found in $PATH\n    b_test.go:9: exec: "riscv64-linux-gnu-gcc": executable file not found in $PATH\n    --- FAIL: TestBoth/x (0.00s)\n--- FAIL: TestBoth (0.00s)\n=== RUN   TestSkips\n    s_test.go:3: exec: "zig": executable file not found in $PATH\n--- SKIP: TestSkips (0.00s)\nFAIL\n' > "$tmp/mt.log"
got=$(mt "edited by this change, before any install")
grep -qF 'FAIL_RUN: edited by this change, before any install: go test ./internal/x: TestBoth failed with a tool not found (clang, riscv64-linux-gnu-gcc); TestLLD failed with a tool not found (ld.lld): a test that needs a tool skips without it, t.Skipf("no %s", tool) when exec.LookPath finds none, and the pass with its job'"'"'s tools will run it; if the tool is not why it failed, its log says what is' <<< "$got" ||
	{ echo "FAIL: a first-pass failure for missing tools does not name them: $got" >&2; status=1; }
{ [ "$(grep -c '^FAIL_RUN' <<< "$got")" -eq 2 ] && grep -qx 'FAIL_RUN: edited by this change, before any install: go test ./internal/x: skips not allowed here: TestSkips' <<< "$got"; } ||
	{ echo "FAIL: a first-pass failure for missing tools drops the rest of its failure, or repeats the tests: $got" >&2; status=1; }
grep -qE 'tool not found.*(TestSkips|zig)' <<< "$got" && { echo "FAIL: a test that skipped is named as failing for a missing tool: $got" >&2; status=1; }
printf '=== RUN   TestOther\n    o_test.go:3: wrong\n--- FAIL: TestOther (0.00s)\n' >> "$tmp/mt.log"
got=$(mt "edited by this change, before any install")
{ [ "$(grep -c '^FAIL_RUN' <<< "$got")" -eq 2 ] && grep -qx 'FAIL_RUN: edited by this change, before any install: go test ./internal/x: failed: TestBoth TestLLD TestOther; skips not allowed here: TestSkips' <<< "$got"; } ||
	{ echo "FAIL: another failure beside the missing tools loses its own line: $got" >&2; status=1; }
got=$(mt "edited by this change, with its job's tools")
grep -q 'tool not found' <<< "$got" && { echo "FAIL: the pass with the job's tools says a tool is missing: $got" >&2; status=1; }

# A draft's look ahead (draft_first, go_test_cap): a run cut by its cap
# is a notice and no failure; a test that failed before the cap still
# fails; a missing tool reads as the first pass's line. ci.yml runs it
# on a draft only, and it runs nothing when no cmd/deox test file
# changed.
printf '=== RUN   TestA\n--- PASS: TestA (1.00s)\n=== RUN   TestB\npanic: test timed out after 3m0s\n\trunning tests:\n\t\tTestB (3m0s)\n\n' > "$tmp/mt.log"
got=$(go_test_cap=3m mt "edited by this change, before any install")
{ ! grep -q '^FAIL_RUN' <<< "$got" && grep -qF '::notice title=not checked here::TestB did not finish in this draft check'"'"'s 3m: not checked here' <<< "$got"; } ||
	{ echo "FAIL: a draft check cut by its cap fails, or says nothing: $got" >&2; status=1; }
printf '=== RUN   TestF\n    f_test.go:1: wrong\n--- FAIL: TestF (0.10s)\n=== RUN   TestB\npanic: test timed out after 3m0s\n\trunning tests:\n\t\tTestB (3m0s)\n\n' > "$tmp/mt.log"
got=$(go_test_cap=3m mt "edited by this change, before any install")
grep -q '^FAIL_RUN: .*failed: TestF' <<< "$got" || { echo "FAIL: a draft check cut by its cap hides a test that failed before it: $got" >&2; status=1; }
# A parent the cap cut, whose subtest failed for a tool not found: go
# test -v prints no --- FAIL for it, and it still fails, as the first
# pass's line (asm's probe on #2469); and a cut parent with a subtest's
# --- FAIL printed fails too.
# shellcheck disable=SC2016 # $PATH is go test's text
printf '=== RUN   TestRows\n=== RUN   TestRows/needs-tool\n    rows_test.go:9: exec: "ld.lld": executable file not found in $PATH\n=== RUN   TestRows/long\npanic: test timed out after 3m0s\n\trunning tests:\n\t\tTestRows (3m0s)\n\t\tTestRows/long (2m59s)\n\n' > "$tmp/mt.log"
got=$(go_test_cap=3m mt "edited by this change, before any install")
{ grep -qF 'FAIL_RUN: edited by this change, before any install: go test ./internal/x: TestRows failed with a tool not found (ld.lld)' <<< "$got" && ! grep -q 'not checked here' <<< "$got"; } ||
	{ echo "FAIL: a draft check cut by its cap hides a subtest that failed for a tool not found: $got" >&2; status=1; }
printf '=== RUN   TestRows\n=== RUN   TestRows/a\n    a_test.go:3: wrong\n    --- FAIL: TestRows/a (0.10s)\n=== RUN   TestRows/long\npanic: test timed out after 3m0s\n\trunning tests:\n\t\tTestRows (3m0s)\n\n' > "$tmp/mt.log"
got=$(go_test_cap=3m mt "edited by this change, before any install")
grep -q '^FAIL_RUN' <<< "$got" || { echo "FAIL: a draft check cut by its cap hides a subtest's printed failure: $got" >&2; status=1; }
# asm's probe on #2469, run for real: go test through ci-test.sh under
# a 3 s cap, a parent whose subtest Fatalfs on a tool not found and
# another's Errorf, beside one that sleeps past the cap. -v prints
# neither subtest's FAIL (the parent never ends); the draft check's
# -json events do, and the run fails, naming the tool. The same run
# with no cap, as the ready run's first pass, fails as ran out of time
# and names the tool too.
pj=$tmp/probe-json
mkdir -p "$pj"
printf 'module probe\n\ngo 1.22\n' > "$pj/go.mod"
cat > "$pj/rows_test.go" <<'EOF'
package probe

import (
	"os/exec"
	"testing"
	"time"
)

func TestRows(t *testing.T) {
	t.Run("needs-tool", func(t *testing.T) {
		if _, err := exec.LookPath("no-such-ld.lld"); err != nil {
			t.Fatalf("%v", err)
		}
	})
	t.Run("other", func(t *testing.T) { t.Errorf("wrong") })
	t.Run("long", func(t *testing.T) { time.Sleep(10 * time.Second) })
}
EOF
# shellcheck disable=SC2034,SC2317 # read by the functions eval'd from ci-quick.sh; the stub is called by them
pr() { (eval "$(sed -n '/^ere_quote()/,/^}/p; /^missing_tools()/,/^}/p; /^missing_line()/,/^}/p; /^test_failure()/,/^}/p; /^go_test()/,/^}/p' scripts/ci-quick.sh)"
	ci_test=$PWD/scripts/ci-test.sh edited_state=$tmp/pj-state
	mkdir -p "$edited_state"
	fail_run() { echo "FAIL_RUN: $*"; }
	cd "$pj" && GOFLAGS='' go_test_expect='' go_test "edited by this change, before any install" . . -timeout 3s -run '^(TestRows)$' 2> /dev/null); }
if command -v go > /dev/null && command -v jq > /dev/null; then
	got=$(go_test_cap=3s pr)
	{ [ "$(grep -cF 'TestRows failed with a tool not found (no-such-ld.lld)' <<< "$got")" = 1 ] && grep -q '^FAIL_RUN: .*failed: .*TestRows/other' <<< "$got" && ! grep -q '^FAIL_RUN: .*timed out' <<< "$got"; } ||
		{ echo "FAIL: the draft check, cut by its cap, loses a subtest that failed before it, names its tool twice, or calls the cap a timeout (asm's probe): $got" >&2; status=1; }
	got=$(pr)
	{ grep -qF 'ran out of time (3s): TestRows did not finish' <<< "$got" && grep -qF 'TestRows failed with a tool not found (no-such-ld.lld)' <<< "$got"; } ||
		{ echo "FAIL: the first pass, cut by its timeout, does not name the tool a subtest did not find: $got" >&2; status=1; }
else
	echo "no go or jq here: the probe of a cut parent is not run" >&2
	[ -z "${GITHUB_ACTIONS:-}" ] || { echo "FAIL: CI's lint runner has no go or jq for the probe of a cut parent" >&2; status=1; }
fi
# ci-test.sh with CI_TEST_JSON on a runner without jq: go test -v, a
# line saying so, and a passing test passes (asm's review of #2469:
# the pipe failed with jq missing, red on every capped draft check).
if command -v go > /dev/null; then
	po=$tmp/probe-ok nojq=$tmp/nojq
	mkdir -p "$po" "$nojq"
	printf 'module probeok\n\ngo 1.22\n' > "$po/go.mod"
	printf 'package probeok\n\nimport "testing"\n\nfunc TestOK(t *testing.T) {}\n' > "$po/ok_test.go"
	for c in go bash env tee awk grep sed mktemp rm cat cp cut paste sort tr wc mkdir; do ln -sf "$(command -v "$c")" "$nojq/$c"; done
	got=$( (cd "$po" && GOFLAGS='' PATH=$nojq CI_TEST_JSON=$tmp/nojq.json CI_TEST_LOG=$tmp/nojq.log ALLOW_SKIPS=. "$OLDPWD/scripts/ci-test.sh" . 2>&1); echo "rc=$?")
	{ grep -qx 'rc=0' <<< "$got" && grep -q 'ci-test.sh: no jq here: go test -v' <<< "$got" && grep -q '^--- PASS: TestOK' "$tmp/nojq.log"; } ||
		{ echo "FAIL: ci-test.sh with CI_TEST_JSON and no jq does not fall back to -v: $got" >&2; status=1; }
	# asm's probe, capped, without jq: -v shows no subtest's FAIL in the
	# cut parent, and the tool line still fails the run (missing_tools'
	# RUNNING); TestRows/other's Errorf is not seen, as draft_first's
	# line says.
	got=$(PATH=$nojq go_test_cap=3s pr)
	grep -qF 'TestRows failed with a tool not found (no-such-ld.lld)' <<< "$got" ||
		{ echo "FAIL: the draft check without jq loses a cut parent's tool not found: $got" >&2; status=1; }
fi
# shellcheck disable=SC2016 # $PATH is go test's text
printf '=== RUN   TestLLD\n    lld_test.go:20: exec: "ld.lld": executable file not found in $PATH\n--- FAIL: TestLLD (0.01s)\nFAIL\n' > "$tmp/mt.log"
got=$(go_test_cap=3m mt "edited by this change, before any install")
grep -qF 'TestLLD failed with a tool not found (ld.lld): a test that needs a tool skips' <<< "$got" || { echo "FAIL: a draft check's missing tool does not read as the first pass's line: $got" >&2; status=1; }
# shellcheck disable=SC2034,SC2317 # read by and called from the eval'd draft_first
got=$( (eval "$(sed -n '/^draft_first()/,/^}/p' scripts/ci-quick.sh)"
	changed=$'cmd/deox/main.go\ninternal/checker/x_test.go'
	go_test() { echo "RAN $*"; }
	edited() { echo TestX; }
	draft_first 2>&1) )
grep -q 'RAN' <<< "$got" && { echo "FAIL: draft_first runs with no cmd/deox test file changed: $got" >&2; status=1; }
step=$(sed -n '/^  quick-lint:$/,/^  [a-z0-9-]*:$/p' .github/workflows/ci.yml | grep -A1 -F "name: The edited driver tests, as the ready run's first pass runs them")
# shellcheck disable=SC2016 # the text grepped for is the workflow's
grep -qF "if: \${{ !cancelled() && needs.changes.outputs.ready != 'true' }}" <<< "$step" ||
	{ echo "FAIL: ci.yml's quick-lint does not run draft-first on a draft only" >&2; status=1; }

# The tests test.sh hands to a job of their own (#2306's red): an
# edited TestWindows… of cmd/deox, or TestCrossObjects's windows_
# subtest, asks for windows-cross's list, not the driver's; TestCrossObjects
# alone stays the driver's; the android and ios jobs' tests are left out
# of the edited run and named in an annotation as main's.
# shellcheck disable=SC2034,SC2154,SC2317 # read by, set by or called from what is eval'd from ci-quick.sh and test.sh
got=$( (eval "$(grep -E '^(driver_cross|cgen_cross|driver_android|driver_android_device|driver_ios|driver_macos)=' scripts/test.sh)"
	eval "$(sed -n '/^matches_run()/,/^}/p; /^cross_test()/,/^}/p; /^device_test()/,/^}/p; /^toolset()/,/^}/p' scripts/ci-quick.sh)"
	for t in './cmd/deox TestWindowsStdTests' './cmd/deox TestWindowsExamples/grid' './cmd/deox TestCrossObjects/windows_amd64' './cmd/deox TestCrossObjects' './cmd/deox TestCrossObjects/linux_arm64' './cmd/deox TestBuild' './internal/cgen TestWindowsRuntimeWarnings' './internal/cgen TestPrograms' './internal/x TestWindowsY'; do
		read -r p n <<< "$t"
		echo "$n=$(toolset "$p" "$n")"
	done
	for t in TestAndroidExamples TestAndroidExamples/greet TestAndroidLibrary TestIOSExamples TestHardenedMachO TestLinkFramework TestWindowsStdTests; do
		device_test ./cmd/deox "$t" && echo "$t=device"
	done
	device_test ./internal/cgen TestAndroidExamples && echo cgen=device) | paste -sd' ')
# matches_run splits a pattern at every "|": none of the six lists
# may group an alternation, which it would misread.
# shellcheck disable=SC2154 # set by the eval of test.sh's lines
for v in $(eval "$(grep -E '^(driver_cross|cgen_cross|driver_android|driver_android_device|driver_ios|driver_macos)=' scripts/test.sh)"; printf '%s\n' "$driver_cross" "$cgen_cross" "$driver_android" "$driver_android_device" "$driver_ios" "$driver_macos"); do
	case "$v" in *'('*) echo "FAIL: test.sh's list '$v' groups an alternation, which ci-quick.sh's matches_run splits at every |" >&2; status=1 ;; esac
done
want='TestWindowsStdTests=windows TestWindowsExamples/grid=windows TestCrossObjects/windows_amd64=windows TestCrossObjects=driver TestCrossObjects/linux_arm64=driver TestBuild=driver TestWindowsRuntimeWarnings=windows TestPrograms=cgen TestWindowsY=fast TestAndroidExamples=device TestAndroidExamples/greet=device TestAndroidLibrary=device TestIOSExamples=device TestHardenedMachO=device TestLinkFramework=device'
[ "$got" = "$want" ] || { echo "FAIL: toolset and device_test by test:" >&2; echo "  got:  $got" >&2; echo "  want: $want" >&2; status=1; }
# shellcheck disable=SC2034,SC2154,SC2317 # read by, set by or called from what is eval'd from ci-quick.sh and test.sh
got=$( (eval "$(grep -E '^(driver_cross|cgen_cross|driver_android|driver_android_device|driver_ios|driver_macos)=' scripts/test.sh)"
	eval "$(sed -n '/^matches_run()/,/^}/p; /^device_test()/,/^}/p; /^edited()/,/^}/p; /^edited_all()/,/^}/p; /^device_edited()/,/^}/p' scripts/ci-quick.sh)"
	edited_kinds() { printf '%s own\n' TestAndroidExamples TestBuild TestIOSExamples TestHardenedMachO; }
	left_test() { return 1; }
	GITHUB_STEP_SUMMARY=
	echo "edited: $(edited ./cmd/deox | paste -sd' ')"
	device_edited ./cmd/deox 2>&1) )
grep -qx 'edited: TestBuild' <<< "$got" || { echo "FAIL: edited keeps a device job's test: $got" >&2; status=1; }
grep -qxF "::warning title=An edited test main runs alone::TestAndroidExamples (cmd/deox) is edited by this change and runs on main only, in the android job: no pull-request runner has its tools. Run it where you have them, or watch main's android job after the merge." <<< "$got" ||
	{ echo "FAIL: device_edited's annotation for TestAndroidExamples: $got" >&2; status=1; }
grep -qF 'TestIOSExamples (cmd/deox) is edited by this change and runs on main only, in the ios job' <<< "$got" || { echo "FAIL: device_edited names no ios job for TestIOSExamples: $got" >&2; status=1; }
grep -qF 'TestHardenedMachO (cmd/deox) is edited by this change and runs on main only, in the macOS job' <<< "$got" || { echo "FAIL: device_edited names no macOS job for TestHardenedMachO: $got" >&2; status=1; }
# apple.yml's macOS job runs exactly test.sh's driver_macos, the tests
# the driver and the quick tier leave to it.
# shellcheck disable=SC2016 # the text grepped for is the workflow's
mac_run=$(grep -oE "ci-test\.sh \./cmd/deox -timeout [0-9]+m -run '[^']*'" .github/workflows/apple.yml | sed -E "s/.*-run '//; s/'\$//" | grep -xF "$(eval "$(grep -E '^driver_macos=' scripts/test.sh)"; echo "$driver_macos")")
[ -n "$mac_run" ] || { echo "FAIL: apple.yml's macOS job has no ./cmd/deox step whose -run is test.sh's driver_macos" >&2; status=1; }
grep -qF 'TestBuild' <<< "$(grep '^::warning' <<< "$got")" && { echo "FAIL: device_edited annotates TestBuild: $got" >&2; status=1; }

# A helper-reached edited test past its share's time is left out of the
# edited run and named (left_test, left_edited; #2306's arm64 timeout);
# one whose own lines changed runs whatever its time; a reached one that
# fits runs. On arm64 the limit is half the budget, and the annotation
# says the amd64 share runs it; past amd64's limit too, that it runs
# nowhere on the pull request.
# shellcheck disable=SC2034,SC2317 # read by, or called from, what is eval'd from ci-quick.sh
left_rows() { (eval "$(sed -n '/^matches_run()/,/^}/p; /^device_test()/,/^}/p; /^edited()/,/^}/p; /^left_test()/,/^}/p; /^left_edited()/,/^}/p' scripts/ci-quick.sh)"
	eval "$(grep -E '^(driver_cross|cgen_cross|driver_android|driver_android_device|driver_ios|driver_macos)=' scripts/test.sh)"
	edited_budget=28 arm64=$1 GITHUB_STEP_SUMMARY=
	edited_kinds() { printf '%s\n' 'TestOwnBig own' 'TestOwnSmall own' 'TestReachedBig reached' 'TestReachedSmall reached' 'TestReachedHuge reached'; }
	cd "$tmp/left" || exit 1
	echo "edited: $(edited ./internal/x | paste -sd' ')"
	left_edited ./internal/x 2>&1) }
mkdir -p "$tmp/left/scripts"
printf '%s\n' 'internal/x TestOwnBig 1328' 'internal/x TestOwnSmall 40' 'internal/x TestReachedBig 1328 pr' 'internal/x TestReachedSmall 300' 'internal/x TestReachedHuge 2000' > "$tmp/left/scripts/ci-slow-tests.txt"
got=$(left_rows 0)
grep -qx 'edited: TestOwnBig TestOwnSmall TestReachedBig TestReachedSmall' <<< "$got" || { echo "FAIL: amd64's edited run with the four kinds and a huge reached test: $got" >&2; status=1; }
{ grep -qF 'TestReachedHuge (internal/x) reaches a helper this change edits, and at about 33 min on main' <<< "$got" && grep -qF 'It runs nowhere on this pull request: main' <<< "$got"; } ||
	{ echo "FAIL: amd64's annotation for a reached test past its limit: $got" >&2; status=1; }
got=$(left_rows 1)
grep -qx 'edited: TestOwnBig TestOwnSmall TestReachedSmall' <<< "$got" || { echo "FAIL: arm64's edited run keeps a reached test past half the budget, or drops an own one: $got" >&2; status=1; }
{ grep -qF 'TestReachedBig (internal/x) reaches a helper this change edits, and at about 22 min on main' <<< "$got" && grep -qF "It runs whole on this pull request in the amd64 quick share's edited run, and on arm64 in main's arm64 job." <<< "$got"; } ||
	{ echo "FAIL: arm64's annotation for a reached test amd64 runs: $got" >&2; status=1; }
grep -qE '::warning.*TestReachedHuge.*runs nowhere on this pull request' <<< "$got" || { echo "FAIL: arm64's annotation for a reached test neither runs: $got" >&2; status=1; }
grep -qE '::warning.*(TestOwnBig|TestOwnSmall|TestReachedSmall)' <<< "$got" && { echo "FAIL: an annotation for a test that runs: $got" >&2; status=1; }

# test.sh's stale_weights (the driver job's shard weights, #2327, #2400):
# a stale weight either way is a warning, never a failure, the 30 s
# floor on the larger of time and weight; a shard whose go test took
# three quarters of its timeout or more fails a push, and a run that is
# not a push only when its own change changed driver_weights or added
# the test a warning names.
printf -- '--- PASS: TestSlow (70.00s)\n--- PASS: TestFast (20.00s)\n--- PASS: TestNew (31.00s)\n--- PASS: TestOK (25.00s)\n--- PASS: TestNear (43.00s)\n--- PASS: TestP1 (40.00s)\n--- PASS: TestP2 (40.00s)\n--- PASS: TestP3 (40.00s)\n--- PASS: TestP4 (40.00s)\n--- PASS: TestP5 (40.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
# shellcheck disable=SC2034,SC2317 # read by, or called from, what is eval'd from test.sh
sw() { (eval "$(sed -n '/^test_times() {/,/^}/p; /^stale_weights() {/,/^}/p; /^weights_own() {/,/^}/p' scripts/test.sh)"
	weights_diff() { printf '%s' "${diff:-}"; }
	GITHUB_EVENT_NAME=$1 diff=$2 stale_weights "$tmp/weights.log" "$3" "${4:-}" > "$tmp/sw.out" 2>&1; echo "rc=$?"; cat "$tmp/sw.out"); }
w='TestSlow=30 TestFast=263 TestOK=24 TestNear=21 TestP1=40 TestP2=40 TestP3=40 TestP4=40 TestP5=40'
got=$(sw push '' "$w")
for want in 'rc=0' '::warning title=the driver.s shard weights drift::TestSlow took 70 s, weighted 30' 'TestFast took 20 s, weighted 263' 'TestNew took 31 s and has no weight' 'the driver.s shard weights need a refresh'; do
	grep -qE -- "$want" <<< "$got" || { echo "FAIL: stale_weights' drift on a push lacks '$want':" >&2; echo "$got" >&2; status=1; }
done
grep -q '^::error' <<< "$got" && { echo "FAIL: stale_weights fails on a drift alone: $got" >&2; status=1; }
grep -qE 'TestOK|TestNear' <<< "$got" && { echo "FAIL: stale_weights flags TestOK (25 s, 24) or TestNear (43 s, 21: under 30 s apart): $got" >&2; status=1; }
# ci-quick.sh's weights_note: an edited driver test of 30 s or more
# with no weight is a warning, a summary line and a QUICK_WEIGHTS line
# naming the entry to add, once; a weighted or short one is none; a
# parallel test counts its subtests over the CPUs, 160 s over 4
# (test_times).
printf -- '--- PASS: TestNewSlow (41.40s)\n--- PASS: TestWebJSPI (300.00s)\n--- PASS: TestShort (29.00s)\n--- PASS: TestPar (0.01s)\n    --- PASS: TestPar/a (20.00s)\n    --- PASS: TestPar/b (20.00s)\n    --- PASS: TestPar/c (20.00s)\n    --- PASS: TestPar/d (20.00s)\n    --- PASS: TestPar/e (20.00s)\n    --- PASS: TestPar/f (20.00s)\n    --- PASS: TestPar/g (20.00s)\n    --- PASS: TestPar/h (20.00s)\nok  \tx\t1s\n' > "$tmp/wn.log"
rm -f "$tmp/wn.txt" "$tmp/wn.sum"
# shellcheck disable=SC2034 # driver_weights is read by the eval'd weights_note
got=$( (eval "$(sed -n '/^test_times() {/,/^}/p' scripts/test.sh)"
	eval "$(sed -n '/^weights_note() {/,/^}/p' scripts/ci-quick.sh)"
	driver_weights='TestWebJSPI=263 TestCWords=32'
	for _ in 1 2; do
		WEIGHTS_PARALLEL=4 QUICK_WEIGHTS=$tmp/wn.txt GITHUB_STEP_SUMMARY=$tmp/wn.sum QUICK_SHARD=3/8 weights_note "$tmp/wn.log"
	done) 2>&1)
for want in "::warning title=driver weights::TestNewSlow took 41 s in this pull request's edited run (quick unit 3/8) and has no driver weight: add about TestNewSlow=41 (this runner's figure" \
	"::warning title=driver weights::TestPar took 40 s"; do
	grep -qF -- "$want" <<< "$got" || { echo "FAIL: weights_note lacks '$want': $got" >&2; status=1; }
done
if [ "$(grep -c . "$tmp/wn.txt" 2> /dev/null)" != 2 ] || ! grep -q '^TestNewSlow took 41 s' "$tmp/wn.txt" || ! grep -q '^TestPar took 40 s' "$tmp/wn.txt"; then
	echo "FAIL: weights_note's QUICK_WEIGHTS is not one line each for TestNewSlow and TestPar: $(cat "$tmp/wn.txt" 2> /dev/null)" >&2
	status=1
fi
grep -qF 'add about TestNewSlow=41 (' "$tmp/wn.sum" 2> /dev/null || { echo "FAIL: weights_note's line is not in the step's summary" >&2; status=1; }
if grep -qE 'TestWebJSPI|TestShort' <<< "$got"; then
	echo "FAIL: weights_note names a weighted test or one under 30 s: $got" >&2
	status=1
fi
# go_test notes the edited runs of cmd/deox, and ci.yml carries the
# notes to "all checks".
# shellcheck disable=SC2016 # the text grepped for is ci-quick.sh's code
sed -n '/^go_test() {/,/^}/p' scripts/ci-quick.sh | grep -qF 'weights_note "$log"' || { echo "FAIL: go_test does not call weights_note" >&2; status=1; }
# shellcheck disable=SC2016 # the text grepped for is the workflow's
if [ "$(sed -n '/^  quick:/,/^    steps:/p' .github/workflows/ci.yml | grep -cE '^      weights_[1-8]: \$\{\{ steps\.weights\.outputs\.weights_[1-8] \}\}$')" != 8 ] ||
	! grep -qF 'echo "weights_${QUICK_SHARD%/*}=' .github/workflows/ci.yml || ! grep -qF "WEIGHTS: \"\${{ join(needs.quick.outputs.*, ' ## ') }}\"" .github/workflows/ci.yml; then
	echo "FAIL: ci.yml does not carry quick's weights_1 to 8 outputs to all checks" >&2
	status=1
fi
# A workflow file GitHub will not load is no run at all, not a red one
# (#2435's 6648f0632: run 52903915184, "a workflow file issue", no job).
# The cheap part of that class, with what the runners have:
# - every .github workflow and action file loads as YAML;
# - each ${{ }} in a loaded string is closed in that string, which
#   catches an expression YAML cut short (an unquoted " #" begins a
#   comment: that run's WEIGHTS value);
# - each ${{ }} is closed on its own line.
# What GitHub's own checker adds (its schema, an expression's names and
# functions, a job's needs) is actionlint's, which no runner here has;
# a pull request touching these files shows it by its run having jobs.
gh_yml=$(git ls-files .github | grep -E '\.ya?ml$')
# shellcheck disable=SC2086 # the files, one word each
bad=$(awk '{ o = gsub(/\$\{\{/, "&"); c = gsub(/\}\}/, "&"); if (o != c) print FILENAME ":" FNR ": " $0 }' $gh_yml)
[ -z "$bad" ] || { echo "FAIL: a .github file's \${{ }} is not closed on its line: $bad" >&2; status=1; }
if python3 -c 'import yaml' 2> /dev/null; then
	# shellcheck disable=SC2086 # the files, one word each
	bad=$(python3 - $gh_yml <<'PY'
import re, sys, yaml
whole = re.compile(r"\$\{\{.*?\}\}", re.S)
def walk(x, f, path):
    if isinstance(x, dict):
        for k, v in x.items():
            walk(k, f, path)
            walk(v, f, path + [str(k)])
    elif isinstance(x, list):
        for i, v in enumerate(x):
            walk(v, f, path + [str(i)])
    elif isinstance(x, str) and "${{" in whole.sub("", x):
        print(f"{f}: {'.'.join(path)}: an expression not closed in its value: {x[:80]!r}")
for f in sys.argv[1:]:
    try:
        walk(yaml.safe_load(open(f)), f, [])
    except yaml.YAMLError as e:
        print(f"{f}: does not load as YAML: {str(e).splitlines()[0]}")
PY
)
	[ -z "$bad" ] || { echo "FAIL: a .github file GitHub would not load: $bad" >&2; status=1; }
else
	# A failure in CI, where the lint runner (GitHub's ubuntu-24.04 image)
	# has it, as run 52905618594 showed: only the YAML half catches a value
	# YAML cut short, and the guard must not vanish unseen. A desk without
	# it gets a line.
	msg="python3 has no yaml module here: the .github files' YAML load is not checked, and only it catches an expression YAML cut short (the line check above ran)"
	if [ -n "${GITHUB_ACTIONS:-}" ]; then
		echo "FAIL: $msg" >&2
		status=1
	else
		echo "ci-quick-test: $msg" >&2
	fi
fi
# The shard's pace: every test half again as slow, and one at 2.05
# times its weight raw (0886093eb's TestUIFocusBrowser, 76 s against 37
# on a shard at 1.46), passes; the same test with the shard at pace 1
# fails.
printf -- '--- PASS: TestFocus (76.00s)\n--- PASS: TestQ1 (60.00s)\n--- PASS: TestQ2 (60.00s)\n--- PASS: TestQ3 (60.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(sw push '' 'TestFocus=37 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'TestFocus took' <<< "$got" && { echo "FAIL: stale_weights flags a test at 2.05x on a shard 1.5x slow: $got" >&2; status=1; }
printf -- '--- PASS: TestFocus (76.00s)\n--- PASS: TestQ1 (40.00s)\n--- PASS: TestQ2 (40.00s)\n--- PASS: TestQ3 (40.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(sw push '' 'TestFocus=37 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'TestFocus took 76 s, weighted 37' <<< "$got" || { echo "FAIL: stale_weights passes a test at 2.05x on a shard at its weights' pace: $got" >&2; status=1; }
# Fewer than three tests weighted 20 s or more: no pace (1), so an
# outlier cannot set it and pass itself; one test at 3x, and two at 4x
# and 1x, fail.
printf -- '--- PASS: TestOne (90.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(sw push '' 'TestOne=30')
grep -q 'TestOne took 90 s, weighted 30 (30 s at this shard.s pace of 1.00)' <<< "$got" || { echo "FAIL: stale_weights with one weighted test at 3x: $got" >&2; status=1; }
printf -- '--- PASS: TestFour (160.00s)\n--- PASS: TestEven (40.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(sw push '' 'TestFour=40 TestEven=40')
grep -q 'TestFour took 160 s, weighted 40 (40 s at this shard.s pace of 1.00)' <<< "$got" || { echo "FAIL: stale_weights with two weighted tests, 4x and 1x: $got" >&2; status=1; }
# The pace is held between 0.5 and 2. rename's case: three weights, two
# of them about eight times too heavy, whose median of 0.126 would pass
# all three, fails them at 0.5. A shard at 4x is held to 2, so its tests
# at 4x fail.
printf -- '--- PASS: TestWebJSPI (30.00s)\n--- PASS: TestFreestanding (25.00s)\n--- PASS: TestCWords (32.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(sw push '' 'TestWebJSPI=263 TestFreestanding=198 TestCWords=32')
{ grep -q 'TestWebJSPI took 30 s, weighted 263 (132 s at this shard.s pace of 0.50)' <<< "$got" && grep -q 'TestFreestanding took 25 s, weighted 198' <<< "$got"; } ||
	{ echo "FAIL: stale_weights does not hold the pace at 0.5 for a stale majority: $got" >&2; status=1; }
printf -- '--- PASS: TestR1 (160.00s)\n--- PASS: TestR2 (160.00s)\n--- PASS: TestR3 (160.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(sw push '' 'TestR1=40 TestR2=40 TestR3=40')
grep -q 'TestR1 took 160 s, weighted 40 (80 s at this shard.s pace of 2.00)' <<< "$got" || { echo "FAIL: stale_weights does not hold the pace at 2 for a shard at 4x: $got" >&2; status=1; }
printf -- '--- PASS: TestSlow (70.00s)\n--- PASS: TestFast (20.00s)\n--- PASS: TestNew (31.00s)\n--- PASS: TestOK (25.00s)\n--- PASS: TestNear (43.00s)\n--- PASS: TestP1 (40.00s)\n--- PASS: TestP2 (40.00s)\n--- PASS: TestP3 (40.00s)\n--- PASS: TestP4 (40.00s)\n--- PASS: TestP5 (40.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
# The harm: a shard at three quarters of its timeout (1350 s of 30m)
# fails a push, naming its heaviest tests; at 1349 s it passes; a shard
# whose go test timed out (FAIL) fails, saying its tests did not all
# pass. Off main it warns, unless the change edited driver_weights or
# added a test a warning names.
sed -i 's/^ok  \tx\t1s$/ok  \tx\t1350.2s/' "$tmp/weights.log"
got=$(sw push '' "$w" 30m)
{ grep -qx 'rc=1' <<< "$got" && grep -q "^::error title=the driver.s shard nears its timeout::this shard.s go test took 1350 s of its 30m timeout, three quarters or more.*Its heaviest: TestSlow 70 s (weighted 30), " <<< "$got" && grep -q "This shard's tests passed" <<< "$got"; } ||
	{ echo "FAIL: stale_weights passes a shard at 75% of its timeout: $got" >&2; status=1; }
sed -i 's/^ok  \tx\t1350.2s$/ok  \tx\t1349s/' "$tmp/weights.log"
got=$(sw push '' "$w" 30m)
{ grep -qx 'rc=0' <<< "$got" && ! grep -q '^::error' <<< "$got"; } || { echo "FAIL: stale_weights fails a shard under 75% of its timeout: $got" >&2; status=1; }
sed -i 's/^ok  \tx\t1349s$/FAIL\tx\t1800.3s/' "$tmp/weights.log"
got=$(sw push '' "$w" 30m)
{ grep -qx 'rc=1' <<< "$got" && grep -q "did not all pass" <<< "$got"; } || { echo "FAIL: stale_weights on a shard that timed out: $got" >&2; status=1; }
sed -i 's/^FAIL\tx\t1800.3s$/ok  \tx\t1400s/' "$tmp/weights.log"
got=$(sw merge_group '+func TestOther(t *testing.T) {' "$w" 30m)
{ grep -qx 'rc=0' <<< "$got" && grep -q '^::warning title=the driver.s shard nears its timeout::' <<< "$got" && ! grep -q '^::error' <<< "$got" && grep -q "not this change's" <<< "$got"; } ||
	{ echo "FAIL: stale_weights off main, the change not the cause, does not warn and pass: $got" >&2; status=1; }
got=$(sw merge_group '+func TestNew(t *testing.T) {' "$w" 30m)
{ grep -qx 'rc=1' <<< "$got" && grep -q '^::error title=the driver.s shard nears its timeout' <<< "$got"; } || { echo "FAIL: stale_weights off main, the change adding TestNew, does not fail: $got" >&2; status=1; }
got=$(sw merge_group "+driver_weights='TestSlow=30'" "$w" 30m)
grep -qx 'rc=1' <<< "$got" || { echo "FAIL: stale_weights off main, the change editing driver_weights, does not fail: $got" >&2; status=1; }
# A timeout it cannot read is refused, not a shard left unchecked.
got=$(sw push '' "$w" 1h30m)
{ grep -qx 'rc=1' <<< "$got" && grep -q "cannot read the timeout '1h30m'" <<< "$got"; } || { echo "FAIL: stale_weights passes a timeout it cannot read: $got" >&2; status=1; }
# A test whose subtests run in parallel reads about 0 s on its own line
# (TestCheckTrees, 0.04 s, #2389): it counts its leaf subtests' sum over
# the tests run at once, 160 s over 4 here, so at its weight of 40 it
# passes, and weighted 100 it fails as 40 s against it. A test with
# serial subtests keeps its own time (TestSerial, 50 s, its subtests'
# sum of 48 over 4 being less), and a parent's own subtest that has
# subtests is not counted beside them.
printf -- '=== RUN   TestTrees\n--- PASS: TestTrees (0.04s)\n    --- PASS: TestTrees/a (40.00s)\n    --- PASS: TestTrees/b (40.00s)\n    --- PASS: TestTrees/c (40.00s)\n    --- PASS: TestTrees/d (20.00s)\n        --- PASS: TestTrees/d/x (20.00s)\n        --- PASS: TestTrees/d/y (20.00s)\n--- PASS: TestSerial (50.00s)\n    --- PASS: TestSerial/a (48.00s)\n--- PASS: TestQ1 (40.00s)\n--- PASS: TestQ2 (40.00s)\n--- PASS: TestQ3 (40.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(WEIGHTS_PARALLEL=4 sw push '' 'TestTrees=40 TestSerial=50 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'TestTrees took' <<< "$got" && { echo "FAIL: stale_weights flags a parallel parent at its subtests' share (160 s over 4, weighted 40): $got" >&2; status=1; }
got=$(WEIGHTS_PARALLEL=4 sw push '' 'TestTrees=100 TestSerial=50 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'TestTrees took 40 s, weighted 100' <<< "$got" || { echo "FAIL: stale_weights does not read a parallel parent as its subtests' share: $got" >&2; status=1; }
got=$(WEIGHTS_PARALLEL=4 sw push '' 'TestTrees=40 TestSerial=200 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'TestSerial took 50 s, weighted 200' <<< "$got" || { echo "FAIL: stale_weights does not keep a serial parent's own time: $got" >&2; status=1; }
# A top-level parallel test (=== PAUSE) fails at three times off, not
# two (TestHostTargetIsIdentical, 35 s against 80 beside other parallel
# tests, #2389), and does not set the pace: at 35 s against 80 it
# passes, at 25 s against 80 it fails, and a serial test at 35 against
# 80 still fails. Three parallel tests at a third of their weight leave
# the serial tests' pace of 1 as it is.
printf -- '=== RUN   TestHost\n=== PAUSE TestHost\n=== RUN   TestP1\n=== PAUSE TestP1\n=== RUN   TestP2\n=== PAUSE TestP2\n--- PASS: TestQ1 (40.00s)\n--- PASS: TestQ2 (40.00s)\n--- PASS: TestQ3 (40.00s)\n=== CONT  TestHost\n--- PASS: TestHost (35.00s)\n--- PASS: TestP1 (14.00s)\n--- PASS: TestP2 (14.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(sw push '' 'TestHost=80 TestP1=40 TestP2=40 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'took' <<< "$got" && { echo "FAIL: stale_weights flags a parallel test at 2.3 times off, or lets parallel tests set the pace: $got" >&2; status=1; }
sed -i 's/TestHost (35.00s)/TestHost (25.00s)/' "$tmp/weights.log"
got=$(sw push '' 'TestHost=80 TestP1=40 TestP2=40 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'TestHost took 25 s, weighted 80 (80 s at this shard.s pace of 1.00, a parallel test, off by three times or more)' <<< "$got" || { echo "FAIL: stale_weights passes a parallel test at 3.2 times off: $got" >&2; status=1; }
printf -- '--- PASS: TestHost (35.00s)\n--- PASS: TestQ1 (40.00s)\n--- PASS: TestQ2 (40.00s)\n--- PASS: TestQ3 (40.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$(sw push '' 'TestHost=80 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'TestHost took 35 s, weighted 80 (80 s at this shard.s pace of 1.00)$' <<< "$got" || { echo "FAIL: stale_weights passes a serial test at 2.3 times off: $got" >&2; status=1; }
# A shard's first browser test pays the browsers' cold start (#2437):
# its chromium (9.8 s) and firefox (23 s), more than twice their median
# over the shard's later browser subtests (1.1 and 3.75), count as that
# median, so TestFirst reads 75 - 8.7 - 19.25 = 47.05 s and its weight
# of 29 passes; its webkitgtk (29 s) and its c subtest count in full, as
# does TestOnce's safari: only chromium and firefox have a start-up. Without the rule TestFirst drifts as 75 s.
printf -- '--- PASS: TestFirst (75.00s)\n    --- PASS: TestFirst/chromium (9.80s)\n    --- PASS: TestFirst/webkitgtk (29.00s)\n    --- PASS: TestFirst/firefox (23.00s)\n    --- PASS: TestFirst/c (5.00s)\n--- PASS: TestNext (41.00s)\n    --- PASS: TestNext/chromium (0.80s)\n    --- PASS: TestNext/webkitgtk (26.00s)\n    --- PASS: TestNext/firefox (3.70s)\n--- PASS: TestLast (35.00s)\n    --- PASS: TestLast/chromium (1.40s)\n    --- PASS: TestLast/webkitgtk (12.00s)\n    --- PASS: TestLast/firefox (3.80s)\n--- PASS: TestOnce (20.00s)\n    --- PASS: TestOnce/safari (18.00s)\n--- PASS: TestQ1 (40.00s)\n--- PASS: TestQ2 (40.00s)\n--- PASS: TestQ3 (40.00s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$( (eval "$(sed -n '/^test_times() {/,/^}/p' scripts/test.sh)"
	WEIGHTS_PARALLEL=1 test_times "$tmp/weights.log") 2>&1)
for want in 'TestFirst 47.05' 'TestNext 41.00' 'TestLast 35.00' 'TestOnce 20.00'; do
	grep -qx -- "$want" <<< "$got" || { echo "FAIL: test_times with a shard's first browser test lacks '$want': $got" >&2; status=1; }
done
got=$(WEIGHTS_PARALLEL=1 sw push '' 'TestFirst=29 TestNext=37 TestLast=36 TestQ1=40 TestQ2=40 TestQ3=40')
grep -q 'TestFirst took' <<< "$got" && { echo "FAIL: stale_weights flags a shard's first browser test for its browsers' cold start: $got" >&2; status=1; }
# A first test whose browser work is long keeps all but the start-up:
# TestHeavy's chromium 30 s and firefox 28 s, against medians of 1.1 and
# 1.9, lose at most 10 and 22 s (asm's probe on #2443), and it reads 28 s
# of 60, not 5.
printf -- '--- PASS: TestHeavy (60.00s)\n    --- PASS: TestHeavy/chromium (30.00s)\n    --- PASS: TestHeavy/firefox (28.00s)\n--- PASS: TestLight1 (5.00s)\n    --- PASS: TestLight1/chromium (1.00s)\n    --- PASS: TestLight1/firefox (2.00s)\n--- PASS: TestLight2 (5.00s)\n    --- PASS: TestLight2/chromium (1.20s)\n    --- PASS: TestLight2/firefox (1.80s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$( (eval "$(sed -n '/^test_times() {/,/^}/p' scripts/test.sh)"
	WEIGHTS_PARALLEL=1 test_times "$tmp/weights.log") 2>&1)
grep -qx 'TestHeavy 28' <<< "$got" || { echo "FAIL: test_times takes more than the browsers' start-up from a first test whose browser work is long (TestHeavy, 60 s, wants 28): $got" >&2; status=1; }
# A test of two parallel subtests holds its shard as long as the longer
# of them, not their sum over the CPUs (TestCryptoStackDepth, gcc and
# clang, 23 and 25 s side by side, read 12 s as 48 over 4 on a42b82ca1).
printf -- '--- PASS: TestPair (0.01s)\n    --- PASS: TestPair/gcc (23.46s)\n    --- PASS: TestPair/clang (24.54s)\nok  \tx\t1s\n' > "$tmp/weights.log"
got=$( (eval "$(sed -n '/^test_times() {/,/^}/p' scripts/test.sh)"
	WEIGHTS_PARALLEL=4 test_times "$tmp/weights.log") 2>&1)
grep -qx 'TestPair 24.54' <<< "$got" || { echo "FAIL: test_times reads a test of two parallel subtests below its longer one (24.54 s): $got" >&2; status=1; }

# scripts/ci-changes.sh's build_path (#2396's three main reds): the
# runtime's C, internal/framesplit's, internal/target's and cmd/deox's
# own Go run asan, windows-cross and the driver's six shards on a ready
# run; their tests, testdata and the rest of internal/cgen do not.
# ci.yml gates those three jobs on it, and windows-cross runs on it
# whatever windows_cross says (internal/framesplit is not in the shared
# list). Only on a pull request's run: a quick dispatch, which the
# changes job reads as one (EVENT=pull_request), prints build_path too,
# and must run none of the three (#2434's quick dispatch 52905499702 ran
# none).
for row in 'internal/cgen/runtime/deox.c true' 'internal/framesplit/framesplit.go true' 'cmd/deox/main.go true' 'internal/target/cachedir.go true' \
	'internal/target/cachedir_test.go false' 'cmd/deox/stackwrap_test.go false' 'internal/framesplit/framesplit_test.go false' 'cmd/deox/testdata/stackwrap/wide.dx false' 'internal/cgen/llvm.go false'; do
	got=$(printf '%s\n' "${row% *}" | scripts/ci-changes.sh --jobs - 2> /dev/null | grep '^build_path=')
	[ "$got" = "build_path=${row##* }" ] || { echo "FAIL: ci-changes.sh --jobs for ${row% *} says '$got', not build_path=${row##* }" >&2; status=1; }
done
# shellcheck disable=SC2016 # the text grepped for is the workflow's
for job in '  driver:' '  asan:' '  windows-cross:'; do
	line=$(sed -n "/^$job\$/,/^    if:/p" .github/workflows/ci.yml | tail -n 1)
	all=$(grep -o "needs.changes.outputs.build_path == 'true'" <<< "$line" | grep -c .)
	pr=$(grep -oE "github.event_name == 'pull_request' && (needs.changes.outputs.ready == 'true' && )?needs.changes.outputs.build_path == 'true'" <<< "$line" | grep -c .)
	if [ "$all" -lt 1 ] || [ "$all" != "$pr" ]; then
		echo "FAIL: ci.yml's ${job//[ :]/} job does not run on build_path, or runs on it off a pull request (a quick dispatch): $line" >&2
		status=1
	fi
done
# shellcheck disable=SC2016 # the text grepped for is the workflow's
grep -qxF '      build_path: ${{ steps.jobs.outputs.build_path }}' .github/workflows/ci.yml || { echo "FAIL: ci.yml's changes job has no build_path output" >&2; status=1; }
sed -n '/^  windows-cross:$/,/^    if:/p' .github/workflows/ci.yml | tail -n 1 | grep -qF "needs.changes.outputs.full == 'true' || github.event_name == 'pull_request' && needs.changes.outputs.build_path == 'true')" ||
	{ echo "FAIL: ci.yml's windows-cross does not run on build_path whatever windows_cross says" >&2; status=1; }

# The driver's apt list, and the quick tools retry's copy of it, carry
# gdb-multiarch: #2512's TestFreestandingDebugger, once it lands, debugs
# a freestanding program under qemu, which Ubuntu's gdb cannot, and the
# driver will allow no skip for it. Without python3's yaml, a failure on CI, a line on a
# desk, as the .github YAML check above.
if python3 -c 'import yaml' 2> /dev/null; then
	python3 - .github/workflows/ci.yml <<'PY' || status=1
import sys, yaml
jobs = yaml.safe_load(open(sys.argv[1]))['jobs']
bad = []
for job in ('driver', 'quick'):
    lists = [st['with']['packages'].split() for st in jobs[job]['steps']
             if 'actions/apt' in st.get('uses', '') and (st.get('with') or {}).get('name') == 'driver']
    if not lists or 'gdb-multiarch' not in lists[0]:
        bad.append(job)
for j in bad:
    print(f"FAIL: ci.yml's {j} job's apt list 'driver' has no gdb-multiarch", file=sys.stderr)
sys.exit(1 if bad else 0)
PY
elif [ -n "${GITHUB_ACTIONS:-}" ]; then
	echo "FAIL: no python3 with yaml on this runner: the driver's apt lists are not checked for gdb-multiarch" >&2
	status=1
else
	echo "no python3 with yaml here: the driver's apt lists are not checked for gdb-multiarch" >&2
fi

# test.sh's proven_check, the proven-ops guard job's verdict (#2496):
# a run that counted ops and fired none passes; a "proven-safe op failed
# its check" line fails it, as do a sum of 0 (the guard not built in), a
# log no test process wrote, and a line that is not a count. ci.yml runs
# the job on main, not on a pull request, and "all checks" waits for it.
pc() { (eval "$(sed -n '/^proven_check() {/,/^}/p' scripts/test.sh)"; GITHUB_STEP_SUMMARY='' proven_check "$tmp/pc.out" "$tmp/pc.log" c 2>&1; echo "rc=$?"); }
printf 'ok   a (1ms)\nok: 3 passed\n' > "$tmp/pc.out"
printf '0\n41\n82062\n' > "$tmp/pc.log"
got=$(pc)
{ grep -qx 'rc=0' <<< "$got" && grep -q '^proven ops: 82103 passed the guard.s checks in 3 test processes (c backend); 0 fired$' <<< "$got"; } ||
	{ echo "FAIL: proven_check does not pass a run that counted ops and fired none: $got" >&2; status=1; }
printf 'ok   a (1ms)\nshift.dx:9: proven-safe op failed its check: x << n\n' > "$tmp/pc.out"
got=$(pc)
{ grep -qx 'rc=1' <<< "$got" && grep -q '1 proven-safe op(s) failed their check' <<< "$got"; } || { echo "FAIL: proven_check passes a guard that fired: $got" >&2; status=1; }
printf 'ok: 3 passed\n' > "$tmp/pc.out"
printf '0\n0\n' > "$tmp/pc.log"
got=$(pc)
{ grep -qx 'rc=1' <<< "$got" && grep -q 'counted no proven op in 2 test processes' <<< "$got"; } || { echo "FAIL: proven_check passes a run whose guard counted nothing: $got" >&2; status=1; }
: > "$tmp/pc.log"
got=$(pc)
{ grep -qx 'rc=1' <<< "$got" && grep -q 'no test process wrote' <<< "$got"; } || { echo "FAIL: proven_check passes a log no test process wrote: $got" >&2; status=1; }
printf '12\nproven: 30\n' > "$tmp/pc.log"
got=$(pc)
{ grep -qx 'rc=1' <<< "$got" && grep -q '1 line(s) of .* are not a count' <<< "$got"; } || { echo "FAIL: proven_check reads a log whose format changed: $got" >&2; status=1; }
python3 - .github/workflows/ci.yml <<'PY' || status=1
import sys, yaml
j = yaml.safe_load(open(sys.argv[1]))['jobs']
bad = []
p = j.get('proven')
if not p:
    bad.append('ci.yml has no proven job')
else:
    if 'pull_request' in p['if'] or "refs/heads/main'" not in p['if']:
        bad.append("the proven job is not main's alone: " + p['if'])
    if not any('ci-job proven' in st.get('run', '') for st in p['steps']):
        bad.append('the proven job does not run scripts/test.sh ci-job proven')
    if 'proven' not in j['all']['needs']:
        bad.append('"all checks" does not wait for the proven job')
for b in bad:
    print('FAIL: ' + b, file=sys.stderr)
sys.exit(1 if bad else 0)
PY
grep -qE '^other_jobs=".* proven( |")' scripts/test.sh || { echo "FAIL: test.sh's other_jobs does not name proven" >&2; status=1; }

# scripts/ci-stale-base.sh: a run whose merge is on main's tip passes; one
# behind it passes with a warning when no file is in common, and fails
# naming the files and what to do when one is; one it cannot compare
# exits 2. git ls-remote and gh's compare are stand-ins.
mkdir -p "$tmp/stale"
# shellcheck disable=SC2016 # the stand-ins' own code, expanded when they run
printf '#!/bin/sh\nif [ "$1" = ls-remote ]; then printf "%%s\\trefs/heads/main\\n" "$STALE_TIP"; exit 0; fi\nexec "$REAL_GIT" "$@"\n' > "$tmp/stale/git"
# shellcheck disable=SC2016 # the same
printf '#!/bin/sh\n[ -n "$STALE_CMP" ] || exit 1\nprintf "%%b" "$STALE_CMP"\n' > "$tmp/stale/gh"
chmod +x "$tmp/stale/git" "$tmp/stale/gh"
real_git=$(command -v git)
stale() { printf '%s\n' a.go SPEC.md | REAL_GIT=$real_git PATH="$tmp/stale:$PATH" STALE_TIP=$1 STALE_CMP=$2 GITHUB_ACTIONS='' bash scripts/ci-stale-base.sh "$3" 7; echo "rc=$?"; }
got=$(stale aaa '' aaa)
{ grep -qx 'rc=0' <<< "$got" && grep -q "tested merged into main's tip aaa" <<< "$got"; } || { echo "FAIL: ci-stale-base on main's tip: $got" >&2; status=1; }
got=$(stale ccc 'ahead 2 2\nb.go\nREADME.md\n' bbb)
{ grep -qx 'rc=0' <<< "$got" && grep -q '2 commits behind main.s tip ccc; files both sides touched: none' <<< "$got"; } || { echo "FAIL: ci-stale-base behind, no file in common: $got" >&2; status=1; }
got=$(stale ccc 'ahead 1 2\nSPEC.md\nb.go\n' bbb)
{ grep -qx 'rc=1' <<< "$got" && grep -q '1 commit behind main.s tip ccc; files both sides touched: SPEC.md' <<< "$got" && grep -q 'Merge origin/main into the pull request and push' <<< "$got"; } ||
	{ echo "FAIL: ci-stale-base behind, a file in common: $got" >&2; status=1; }
got=$(stale ccc '' bbb)
grep -qx 'rc=2' <<< "$got" || { echo "FAIL: ci-stale-base with no compare: $got" >&2; status=1; }

# A change to internal/checker's code, not internal/cgen's, adds
# internal/cgen to the unit shares with its slow tests of reader_bound
# seconds or less: #2363's files take TestAesKernelsNoSelect (6 s) and
# TestWideKernelsRegisters (12 s) and leave TestPrograms to main. A
# checker test alone, or a change to internal/cgen too, adds nothing.
# A slow list of its own, not the tree's or main's (ci-slow-list.sh puts
# main's in place in CI, and a test's row may come and go there).
mkdir -p "$tmp/readers/scripts"
printf '%s\n' 'internal/cgen TestPrograms 975 pr' 'internal/cgen TestAesKernelsNoSelect 6' 'internal/cgen TestWideKernelsRegisters 12' > "$tmp/readers/scripts/ci-slow-tests.txt"
# shellcheck disable=SC2034,SC2317 # read by, or called from, what is eval'd from ci-quick.sh
readers() { (changed=$(printf '%s\n' "$@"); eval "$(sed -n '/^reader_bound=/p; /^checker_readers() {/,/^}/p; /^checker_readers_pkgs() {/,/^}/p; /^skips() {/,/^}/p' scripts/ci-quick.sh)"
	cd "$tmp/readers" || exit 1
	echo "pkgs=$(checker_readers_pkgs | paste -sd' ')"
	echo "skips=$(skips ./internal/cgen '')"); }
got=$(readers internal/checker/module.go internal/checker/target_test.go SPEC.md)
grep -qx 'pkgs=./internal/cgen' <<< "$got" || { echo "FAIL: a checker change does not add internal/cgen: $got" >&2; status=1; }
grep -qx 'skips=TestPrograms' <<< "$got" || { echo "FAIL: a checker change's internal/cgen skips: $got" >&2; status=1; }
got=$(readers internal/checker/target_test.go)
grep -qx 'pkgs=' <<< "$got" || { echo "FAIL: a checker test alone adds internal/cgen: $got" >&2; status=1; }
got=$(readers internal/checker/module.go internal/cgen/body.go)
{ grep -qx 'pkgs=' <<< "$got" && grep -qx 'skips=TestPrograms|TestAesKernelsNoSelect|TestWideKernelsRegisters' <<< "$got"; } ||
	{ echo "FAIL: a checker and cgen change goes through readers too: $got" >&2; status=1; }

# The grammar's rows (editors-any): editors/ runs ./editors whole; a
# changed .dx under each of the grammar's corpus directories, and an err
# fixture the grammar parses, is parsed; an err fixture in errSyntax,
# one outside the corpus, a deleted one and none are not.
editors_any() { printf '%s' "$1" | scripts/ci-quick.sh editors-any - 2> /dev/null | paste -sd' '; }
err_syntax=$(sed -n '/^var errSyntax = map\[string\]bool{/,/^}/p' editors/editors_test.go | grep -oE '"[^"]+"' | tr -d '"')
[ -n "$err_syntax" ] || { echo "FAIL: editors_test.go has no errSyntax entries to try the parse row with" >&2; status=1; }
for d in std examples bench docs/tutorial/code internal/checker/testdata/ok internal/checker/testdata/err internal/parser/testdata/errors; do
	f=$(git ls-files -- "$d/*.dx" | grep -vxF -- "$err_syntax" | head -1)
	[ -n "$f" ] || { echo "FAIL: no .dx under $d to try the parse row with" >&2; status=1; continue; }
	got=$(editors_any "$f")
	[ "$got" = 'editors=false parse=true' ] || { echo "FAIL: editors-any on $f: '$got', want 'editors=false parse=true'" >&2; status=1; }
done
syn_checker=$(grep '^internal/checker/' <<< "$err_syntax" | head -1)
syn_parser=$(grep '^internal/parser/' <<< "$err_syntax" | head -1)
for c in "$syn_checker" "$syn_parser" internal/checker/testdata/err/sub/x.dx internal/checker/testdata/err/no-such-file.dx internal/cgen/testdata/x.dx std/no-such-file.dx docs/chapters/x.md ''; do
	got=$(editors_any "$c")
	[ "$got" = 'editors=false parse=false' ] || { echo "FAIL: editors-any on '$c': '$got', want 'editors=false parse=false'" >&2; status=1; }
done
got=$(editors_any 'editors/tree-sitter-deox/grammar.js')
[ "$got" = 'editors=true parse=false' ] || { echo "FAIL: editors-any on grammar.js: '$got', want 'editors=true parse=false'" >&2; status=1; }
# The corpus is editors_test.go's.
want=$(sed -n '/^var corpus = \[\]string{/,/^}/p' editors/editors_test.go | grep -oE '"[^"]+"' | tr -d '"' | paste -sd' ')
# shellcheck disable=SC2154 # editors_corpus is set by the eval of ci-quick.sh's line
got=$(eval "$(grep -E '^editors_corpus=' scripts/ci-quick.sh)"; echo "$editors_corpus")
{ [ -n "$want" ] && [ "$got" = "$want" ]; } || { echo "FAIL: ci-quick.sh's editors_corpus '$got' is not editors_test.go's corpus '$want'" >&2; status=1; }
# The err corpus is editors_test.go's errCorpus.
want=$(sed -n '/^var errCorpus = \[\]string{/,/^}/p' editors/editors_test.go | grep -oE '"[^"]+"' | tr -d '"' | paste -sd' ')
# shellcheck disable=SC2154 # editors_err_corpus is set by the eval of ci-quick.sh's line
got=$(eval "$(grep -E '^editors_err_corpus=' scripts/ci-quick.sh)"; echo "$editors_err_corpus")
{ [ -n "$want" ] && [ "$got" = "$want" ]; } || { echo "FAIL: ci-quick.sh's editors_err_corpus '$got' is not editors_test.go's errCorpus '$want'" >&2; status=1; }
# The parse row fails on a .dx the grammar refuses (a stub tree-sitter
# that refuses every file), and only warns without tree-sitter.
mkdir -p "$tmp/ts-refuses"
printf '#!/bin/sh\necho "x.dx\tParse: 0.1 ms\t(ERROR [1, 0] - [1, 4])"\nexit 1\n' > "$tmp/ts-refuses/tree-sitter"
chmod +x "$tmp/ts-refuses/tree-sitter"
f=$(git ls-files -- 'std/*.dx' | head -1)
if echo "$f" | PATH="$tmp/ts-refuses:$PATH" scripts/ci-quick.sh editors - > "$tmp/out" 2>&1; then
	fail "the parse row passed with a grammar that refuses $f"
fi
nots=$(tr ':' '\n' <<< "$PATH" | while IFS= read -r d; do [ -x "$d/tree-sitter" ] || printf '%s:' "$d"; done)
if ! echo "$f" | PATH="${nots%:}" scripts/ci-quick.sh editors - > "$tmp/out" 2>&1; then
	fail "the parse row failed without tree-sitter"
elif ! grep -q '^::warning title=tree-sitter::' "$tmp/out"; then
	fail "the parse row did not warn without tree-sitter"
fi

# What macOS's bash 3.2 cannot run (bash32_lint, #2197): each form is
# found, in code and not in a comment; bash 3.2's own forms are not;
# and the tree passes.
eval "$(sed -n '/^bash32_scripts=/,/^bash32_lint() {/p' scripts/ci-quick.sh | sed '$d')"
eval "$(sed -n '/^bash32_lint() {/,/^}/p' scripts/ci-quick.sh)"
bash32_try() {
	local want=$1 pattern=$2 line=$3 got
	printf '%s\n' "$line" > "$tmp/bash32.sh"
	got=$(bash32_check "$pattern" "$tmp/bash32.sh")
	if [ "$want" = hit ] && [ -z "$got" ]; then
		fail "bash32_check does not find bash 4's '$line'"
	elif [ "$want" = none ] && [ -n "$got" ]; then
		fail "bash32_check refuses bash 3.2's '$line': $got"
	fi
}
# shellcheck disable=SC2154 # bash32_parse and bash32_run are set by the eval of ci-quick.sh's lines above
{
	for l in '		;;&' '		;&' '	x) y ;;& ' 'make |& tee log' 'make &>> log' 'coproc cat'; do # bash32: data
		bash32_try hit "$bash32_parse" "$l"
	done
	for l in '		;;' '	# ;;& in a comment' 'a && b' 'x 2>&1 | tee y' 'x &> y' 'echo a; b &' 'y ;;& # bash32: data'; do # bash32: data
		bash32_try none "$bash32_parse" "$l"
	done
	# shellcheck disable=SC2016 # the lines are code to grep, not to expand
	for l in 'local -A seen=()' 'declare -A m' 'local -n ref=x' 'mapfile -t a < f' 'readarray a' 'echo "${x,,}"' 'echo "${x^^}"' 'echo "${x@Q}"' 'wait -n' 'shopt -s globstar' '[[ -v x ]]' 'declare -g x=1' 'local -ag a' 'exec {fd}> f' 'echo "${a[-1]}"' 'echo "${s:0:-1}"' '[ -v x ]' 'printf "%(%F)T" -1' 'shopt -s lastpipe'; do
		bash32_try hit "$bash32_run" "$l"
	done
	# shellcheck disable=SC2016 # the lines are code to grep, not to expand
	for l in 'local -a x=()' 'local -i n=0' 'echo "${x:-,}"' 'echo "${#a[@]}"' 'echo "${a[@]}"' '	# local -A in a comment' 'wait "$pid"' 'echo "${x:-1}"' 'echo "${s:0:3}"' 'echo "${a[1]}"' 'exec 3> f' '[ -n x ]' 'printf "%s" x' 'local -r y=1' 'go test -v ./x'; do
		bash32_try none "$bash32_run" "$l"
	done
}
bash32_lint 2> "$tmp/bash32.out" || { cat "$tmp/bash32.out" >&2; fail "bash32_lint fails on the tree"; }

# apple.yml's internal/testrun step leaves out the frame scans, which
# macos-frames runs (scripts/ci-macos-frames.sh): the same names (#2197).
want=$(grep -oE '"internal/testrun [0-9]+m \^\([^)]*\)' scripts/ci-macos-frames.sh | sed -E 's/.*\^\(//; s/\)$//' | tr '|' '\n' | sort)
got=$(grep -E 'ci-test\.sh \./internal/testrun .*-skip ' .github/workflows/apple.yml | sed -E "s/.*-skip '\^\(//; s/\)\\$'.*//" | tr '|' '\n' | grep -vxE 'TestCtMsan|TestStdPackagesEffects' | sort)
{ [ -n "$want" ] && [ "$got" = "$want" ]; } || { echo "FAIL: apple.yml's internal/testrun step skips '$(paste -sd' ' <<< "$got")', not ci-macos-frames.sh's frame tests '$(paste -sd' ' <<< "$want")'" >&2; status=1; }

# ci-macos-frames.sh with a go whose TestCryptoFrames run times out:
# the step's log holds go test's panic and the tests it cut, the cut
# required test "did not finish", and the other runs still report.
mkdir -p "$tmp/frames/repo/scripts" "$tmp/frames/bin"
cp scripts/ci-macos-frames.sh "$tmp/frames/repo/scripts/"
cat > "$tmp/frames/bin/go" <<'GO'
#!/usr/bin/env bash
case "${FRAMES_STUB:-crypto} $*" in
'three '*TestAesGcmFrames*)
	printf -- '--- PASS: TestConnectionTaskFrames (1.00s)\n=== RUN   TestAesGcmFrames\npanic: test timed out after 25m0s\n\trunning tests:\n\t\tTestAesGcmFrames (24m59s)\n\ngoroutine 1 [running]:\nFAIL\tdeox/internal/testrun\t1500.123s\nFAIL\n'
	exit 1
	;;
'three '*TestCryptoFrames*) printf -- '--- PASS: TestCryptoFrames (1.00s)\nPASS\n' ;;
'crypto '*'^(TestCryptoFrames)$'*)
	printf '=== RUN   TestCryptoFrames\n=== RUN   TestCryptoFrames/blake2\npartial, no newlinepanic: test timed out after 25m0s\n\trunning tests:\n\t\tTestCryptoFrames (25m0s)\n\t\tTestCryptoFrames/blake2 (3m1s)\n\ngoroutine 1 [running]:\nFAIL\tdeox/internal/testrun\t1500.123s\nFAIL\n'
	exit 1
	;;
*internal/testrun*) printf -- '--- PASS: TestAesGcmFrames (1.00s)\n--- PASS: TestConnectionTaskFrames (1.00s)\n--- PASS: TestConnectionLifetimeFrames (1.00s)\nPASS\n' ;;
*) printf -- '--- PASS: TestStackScrub (1.00s)\nPASS\n' ;;
esac
GO
chmod +x "$tmp/frames/bin/go"
frames_code=0
PATH="$tmp/frames/bin:$PATH" GITHUB_STEP_SUMMARY="$tmp/frames/summary" MACOS_FRAMES_REQUIRED='TestCryptoFrames#1836 TestAesGcmFrames#1822 TestStackScrub#1822' \
	bash "$tmp/frames/repo/scripts/ci-macos-frames.sh" > "$tmp/frames/out" 2>&1 || frames_code=$?
for frames_want in $'\t\tTestCryptoFrames (25m0s)' $'FAIL\tdeox/internal/testrun\t1500.123s' \
	"::error title=macOS frames::internal/testrun's go test timed out after 25m0s, cutting TestCryptoFrames;" \
	'::error title=macOS frames::TestCryptoFrames is required here (#1836) and did not finish: its go test timed out after 25m0s (frames-1-testrun.log;' \
	'frame tests: 4 passed, 0 failed, 0 skipped'; do
	grep -qF -- "$frames_want" "$tmp/frames/out" || { cat "$tmp/frames/out" >&2; fail "ci-macos-frames.sh's timeout output lacks '$frames_want'"; }
done
[ "$frames_code" = 1 ] || fail "ci-macos-frames.sh exits $frames_code, not 1, when a required test's go test times out"
# The stub's panic follows output with no newline: the step's log
# shows it from "panic: " on, a line of its own.
grep -qxF 'panic: test timed out after 25m0s' "$tmp/frames/out" || { cat "$tmp/frames/out" >&2; fail "ci-macos-frames.sh misses a timeout's panic that follows output with no newline"; }
grep -qF "**A go test timed out after 25m0s** (frames-1-testrun.log, -run '^(TestCryptoFrames)\$'), cutting TestCryptoFrames" "$tmp/frames/summary" || { cat "$tmp/frames/summary" >&2; fail "ci-macos-frames.sh's summary does not name the timed-out run"; }
if grep -qE 'did not run|TestAesGcmFrames is required|TestStackScrub is required' "$tmp/frames/out"; then
	cat "$tmp/frames/out" >&2
	fail "ci-macos-frames.sh reports a timeout as not run, or a passing test as failed"
fi
# The three-test run cut in TestAesGcmFrames: it "did not finish", and
# TestConnectionLifetimeFrames, matched by that run but never begun,
# "did not start"; TestConnectionTaskFrames passed before the cut.
frames_code=0
FRAMES_STUB=three PATH="$tmp/frames/bin:$PATH" GITHUB_STEP_SUMMARY="$tmp/frames/summary3" MACOS_FRAMES_REQUIRED='TestAesGcmFrames#1822 TestConnectionLifetimeFrames#1828 TestConnectionTaskFrames#1828 TestCryptoFrames#1836' \
	bash "$tmp/frames/repo/scripts/ci-macos-frames.sh" > "$tmp/frames/out3" 2>&1 || frames_code=$?
for frames_want in '::error title=macOS frames::TestAesGcmFrames is required here (#1822) and did not finish: its go test timed out after 25m0s (frames-2-testrun.log;' \
	'::error title=macOS frames::TestConnectionLifetimeFrames is required here (#1828) and did not start: its go test timed out after 25m0s first (frames-2-testrun.log;' \
	'frame tests: 3 passed, 0 failed, 0 skipped'; do
	grep -qF -- "$frames_want" "$tmp/frames/out3" || { cat "$tmp/frames/out3" >&2; fail "ci-macos-frames.sh's cut-run output lacks '$frames_want'"; }
done
[ "$frames_code" = 1 ] || fail "ci-macos-frames.sh exits $frames_code, not 1, when the three-test run times out"
if grep -qE 'did not run|(TestConnectionTaskFrames|TestCryptoFrames) is required' "$tmp/frames/out3"; then
	cat "$tmp/frames/out3" >&2
	fail "ci-macos-frames.sh reports a cut run's tests as not run, or a passing test as failed"
fi

# apple.yml's macOS job runs internal/target whole and the driver's
# cache and key tests (#2480's dispatches ran none of them), and a
# dispatch's tests input runs that go test in macos-tests alone: every
# other Mac job is off when it is set, and the input reaches the shell
# through env, never ${{ }} in a run.
python3 - .github/workflows/apple.yml <<'PY' || status=1
import sys, yaml
w = yaml.safe_load(open(sys.argv[1]))
jobs, bad = w['jobs'], []
runs = ' '.join(st.get('run', '') for st in jobs['macos']['steps'])
if 'ci-test.sh ./internal/target -timeout' not in runs:
    bad.append("the macos job does not run ./internal/target")
for t in ('TestEditedHeaderRebuilds', 'TestSDKRootRebuilds', 'TestScriptCache', 'TestObjectKey', 'TestDebugObjectsOneContent', 'TestReproducibleBuilds', 'TestReproducibleCacheInside'):
    if not any('ci-test.sh ./cmd/deox' in st.get('run', '') and t in st.get('run', '') for st in jobs['macos']['steps']):
        bad.append("the macos job does not run cmd/deox's " + t)
# Each allowed skip of the cache step is a skip its test has.
import re, subprocess
for st in jobs['macos']['steps']:
    if 'the build cache and its keys' in st.get('name', ''):
        for alt in st.get('env', {}).get('ALLOW_SKIPS', '').split('|'):
            m = re.match(r'\^(Test\w+): (.*)\$$', alt)
            if not m:
                bad.append('the cache step allows a skip not of the form ^TestX: reason$: ' + alt)
                continue
            src = subprocess.run(['git', 'grep', '-hF', m.group(2), '--', 'cmd/deox/*_test.go'], capture_output=True, text=True).stdout
            if 't.Skip' not in src:
                bad.append('the cache step allows a skip no cmd/deox test has: ' + alt)
on = w.get('on', w.get(True))
if 'tests' not in on['workflow_dispatch']['inputs']:
    bad.append('apple.yml has no tests input')
for j in ('macos', 'macos-frames', 'ios'):
    if '!inputs.tests' not in jobs[j]['if']:
        bad.append(j + ' runs when a dispatch names tests')
mt = jobs.get('macos-tests', {})
if "inputs.tests != ''" not in mt.get('if', ''):
    bad.append('macos-tests does not run on a dispatch with tests')
for st in mt.get('steps', []):
    if '${{' in st.get('run', ''):
        bad.append('macos-tests puts an expression in a run: ' + st.get('name', ''))
if not any(st.get('env', {}).get('TESTS') == '${{ inputs.tests }}' for st in mt.get('steps', [])):
    bad.append('macos-tests does not take the input through env')
for b in bad:
    print('FAIL: ' + b, file=sys.stderr)
sys.exit(1 if bad else 0)
PY

# macos-tests' own script, run here with its go test replaced: "PKG
# REGEX" runs; an input with a newline is refused with one ::error line
# and starts no other workflow command (syntax's review of #2486); a
# bare package or one outside ./ is refused.
# shellcheck disable=SC2016 # $pkg and $re are the step script's own
python3 -c "import yaml; print(yaml.safe_load(open('.github/workflows/apple.yml'))['jobs']['macos-tests']['steps'][2]['run'])" |
	sed -E 's|^PATH=.*scripts/ci-test\.sh .*$|echo "RUN $pkg $re"|' > "$tmp/macos-tests.sh"
for c in $'ok\037./cmd/deox ^TestX' $'nl\037./cmd/deox ^TestX\n::warning::boom' $'cr\037./cmd/deox ^TestX\r::warning::boom' $'bare\037./cmd/deox' $'out\037../x ^T'; do
	name=${c%%$'\037'*} inp=${c#*$'\037'}
	got=$(TESTS=$inp bash "$tmp/macos-tests.sh" 2>&1)
	case $name in
	ok) [ "$got" = 'RUN ./cmd/deox ^TestX' ] || { echo "FAIL: macos-tests does not run a good tests input: $got" >&2; status=1; } ;;
	*)
		{ [ "$(grep -c '^::' <<< "$got")" = 1 ] && grep -q '^::error title=tests::' <<< "$got" && ! grep -q '^RUN' <<< "$got"; } ||
			{ echo "FAIL: macos-tests' $name input is not refused on one ::error line: $got" >&2; status=1; }
		;;
	esac
done

# apple.yml's report on a push to main: red from macOS and frames by
# name, never from iOS, which reports without failing the run
# (scripts/ci-main-report.py's apple_result). One row a line: the
# macos, macos-frames and ios results in needs, and the verdict.
apple_result() {
	NEEDS="{\"macos\": {\"result\": \"$1\"}, \"macos-frames\": {\"result\": \"$2\"}, \"ios\": {\"result\": \"$3\"}}" python3 scripts/ci-main-report.py --apple-result
}
while read -r macos frames ios want; do
	got=$(apple_result "$macos" "$frames" "$ios")
	[ "$got" = "$want" ] || { echo "FAIL: apple.yml's verdict for macos $macos, frames $frames, ios $ios is '$got', not $want" >&2; status=1; }
done << 'ROWS'
success success failure success
success success success success
failure success success failure
success failure failure failure
cancelled success failure cancelled
failure cancelled success failure
skipped success success cancelled
ROWS
# shellcheck disable=SC2016 # the text grepped for is a workflow's, not the shell's
grep -qF 'NEEDS: ${{ toJSON(needs) }}' .github/workflows/apple.yml || { echo "FAIL: apple.yml's report does not pass toJSON(needs) as NEEDS" >&2; status=1; }

# ci.yml's dispatch never reports the required check's name: its
# verdict job is "draft verdict (dispatch)" on a dispatch, either tier,
# and no other job of ci.yml is named "all checks". Every checkout in
# ci.yml is followed by dispatch-merge, so a quick dispatch's every job
# tests the branch merged into main's tip.
grep -qxF "    name: \${{ github.event_name == 'workflow_dispatch' && 'draft verdict (dispatch)' || 'all checks' }}" .github/workflows/ci.yml ||
	{ echo "FAIL: ci.yml's verdict job is not named 'draft verdict (dispatch)' on a dispatch" >&2; status=1; }
grep -nE '^    name: all checks$' .github/workflows/ci.yml && { echo "FAIL: a job of ci.yml is named 'all checks' on every event, a dispatch's too" >&2; status=1; }
got=$(awk '/uses: actions\/checkout@/ { want = 1; next } want && /^ *- (if: .*)?$|^ *- uses: |^ *uses: / { if ($0 !~ /dispatch-merge/ && $0 ~ /uses:/) { print "checkout at line " NR - 1 " is followed by " $0 } ; if ($0 ~ /uses:/) want = 0 }' .github/workflows/ci.yml)
[ -z "$got" ] || { echo "FAIL: a checkout in ci.yml without dispatch-merge after it: $got" >&2; status=1; }
[ "$(grep -c 'uses: actions/checkout@' .github/workflows/ci.yml)" = "$(grep -c 'uses: ./.github/actions/dispatch-merge' .github/workflows/ci.yml)" ] ||
	{ echo "FAIL: ci.yml has $(grep -c 'uses: actions/checkout@' .github/workflows/ci.yml) checkouts and $(grep -c 'uses: ./.github/actions/dispatch-merge' .github/workflows/ci.yml) dispatch-merge steps" >&2; status=1; }
# scripts/ci-dispatch-merge.sh, on a shallow clone of a branch: main's
# tip is HEAD^1 and the branch HEAD^2; a branch that conflicts with main
# fails, naming main's tip.
mkdir -p "$tmp/dm"
(
	cd "$tmp/dm" || exit 1
	git init -q -b main src && cd src || exit 1
	git config user.email t@x && git config user.name t
	echo a > a && echo s > shared && git add a shared && git commit -qm base
	git checkout -qb topic && echo t > t && git add t && git commit -qm topic
	git checkout -qb clash && echo clash > shared && git commit -qam clash
	git checkout -q main && echo m > m && echo main > shared && git add m shared && git commit -qm main
) > /dev/null 2>&1
dm() { rm -rf "$tmp/dm/clone"; git clone -q --depth 1 --branch "$1" "file://$tmp/dm/src" "$tmp/dm/clone" 2> /dev/null; (cd "$tmp/dm/clone" && bash "$OLDPWD/scripts/ci-dispatch-merge.sh" 2>&1; echo "rc=$?"); }
got=$(dm topic)
{ grep -qx 'rc=0' <<< "$got" && [ "$(git -C "$tmp/dm/clone" rev-parse HEAD^1)" = "$(git -C "$tmp/dm/src" rev-parse main)" ] && [ "$(git -C "$tmp/dm/clone" rev-parse HEAD^2)" = "$(git -C "$tmp/dm/src" rev-parse topic)" ]; } ||
	{ echo "FAIL: ci-dispatch-merge.sh does not merge the branch into main's tip: $got" >&2; status=1; }
got=$(dm clash)
{ grep -qx 'rc=1' <<< "$got" && grep -q "does not merge into main's $(git -C "$tmp/dm/src" rev-parse --short=9 main)" <<< "$got"; } ||
	{ echo "FAIL: ci-dispatch-merge.sh on a conflict: $got" >&2; status=1; }
# One main for the whole run: with CI_DISPATCH_MAIN, the merge is onto
# that sha even after main has moved on.
old=$(git -C "$tmp/dm/src" rev-parse main)
(cd "$tmp/dm/src" && git checkout -q main && echo later > later && git add later && git -c user.email=t@x -c user.name=t commit -qm later) > /dev/null 2>&1
rm -rf "$tmp/dm/clone"; git clone -q --depth 1 --branch topic "file://$tmp/dm/src" "$tmp/dm/clone" 2> /dev/null
got=$(cd "$tmp/dm/clone" && CI_DISPATCH_MAIN=$old bash "$OLDPWD/scripts/ci-dispatch-merge.sh" 2>&1; echo "rc=$?")
{ grep -qx 'rc=0' <<< "$got" && [ "$(git -C "$tmp/dm/clone" rev-parse HEAD^1)" = "$old" ] && grep -q "(the changes job's)" <<< "$got"; } ||
	{ echo "FAIL: ci-dispatch-merge.sh with CI_DISPATCH_MAIN does not merge onto that sha: $got" >&2; status=1; }
# Every dispatch-merge in a job that needs changes merges onto the
# changes job's main (a job without it cannot name its outputs), and a
# quick dispatch starts no Safari or Mac job.
got=$(awk 'FNR == NR { if ($0 ~ /^  [a-z0-9-]+:$/) job = $1; if ($0 ~ /^    needs: .*changes/) needs[job] = 1; next } /^  [a-z0-9-]+:$/ { job = $1 } /uses: \.\/\.github\/actions\/dispatch-merge/ { want = (job in needs); next } want { if ($0 !~ /^ *with:$/ && $0 !~ /main: \$\{\{ needs\.changes\.outputs\.dispatch_main \}\}/) print job " line " NR ": " $0; if ($0 ~ /main:/) want = 0 }' .github/workflows/ci.yml .github/workflows/ci.yml)
[ -z "$got" ] || { echo "FAIL: a dispatch-merge that does not take the changes job's main: $got" >&2; status=1; }
if [ "$(grep -c "workflow_dispatch' && inputs.platforms && inputs.tier != 'quick')" .github/workflows/ci.yml)" != 3 ] || grep -q "workflow_dispatch' && inputs.platforms)" .github/workflows/ci.yml; then
	echo "FAIL: a quick dispatch may start safari, macos or ios (their platforms arm lacks tier != 'quick')" >&2
	status=1
fi
# Nor with the repository variable CI_PLATFORMS on: every arm that reads
# it carries the tier check too, but the Windows job's, which is no Mac's.
got=$(grep -n "vars.CI_PLATFORMS == 'on'" .github/workflows/ci.yml | grep -v "vars.CI_PLATFORMS == 'on' && inputs.tier != 'quick'" | grep -v "github.ref_name == 'platforms' || vars.CI_PLATFORMS == 'on')) && needs.changes.outputs.windows_cross")
[ -z "$got" ] || { echo "FAIL: an arm on CI_PLATFORMS without tier != 'quick': $got" >&2; status=1; }
# And no job names the changes job's outputs without needing it.
got=$(awk 'FNR == NR { if ($0 ~ /^  [a-z0-9-]+:$/) job = $1; if ($0 ~ /^    needs: .*changes/) needs[job] = 1; next } /^  [a-z0-9-]+:$/ { job = $1 } /needs\.changes\./ && !(job in needs) { print job " line " FNR }' .github/workflows/ci.yml .github/workflows/ci.yml)
[ -z "$got" ] || { echo "FAIL: a job reads needs.changes without needing changes: $got" >&2; status=1; }

[ "$status" = 0 ] && echo "ci-quick-test: ok" >&2
exit "$status"
