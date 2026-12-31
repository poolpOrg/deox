#!/usr/bin/env bash
# Say whether a push needs the long jobs.
#
# A push that touches only prose or editor support cannot change what
# the driver's and the backends' suites show. ci.yml ignores such a
# push and prose.yml runs for it; a push that touches prose and
# something else starts both, and prose.yml asks this script whether to
# stop at once: it stops when a path that is not prose is among the
# changed ones, and runs when it cannot tell (an unknown range, no
# list, an error), since ci.yml may not have been started.
#
#   scripts/ci-changes.sh BEFORE AFTER     two commits
#   scripts/ci-changes.sh -                the changed paths on stdin
#   scripts/ci-changes.sh --paths          the list, one pattern a line
#   scripts/ci-changes.sh --frontend BEFORE AFTER | -
#                                          whether the frontend job runs
#   scripts/ci-changes.sh --jobs BEFORE AFTER | -
#                                          which of the heavy jobs run
#
# It prints `heavy=true` (a path outside the list changed), `heavy=false`
# (none did) or `heavy=unknown`, and the reason on stderr.
# In a workflow: ... | scripts/ci-changes.sh - >> "$GITHUB_OUTPUT".
#
# With --frontend it prints `frontend=true` when a path the front end in
# deox is compared through changed (docs/front-end-in-deox.md), and
# `frontend=false` or `frontend=unknown` as above; ci.yml also runs
# that job on every push to main, where a change to the compiler that
# breaks dxfront is seen.
#
# With --jobs it prints, for a pull request, one line for each job that
# tests what differs from one platform or architecture to another:
# `android=`, `ios=`, `arm64=`, `windows_cross=`, `blas=`, `ct_msan=`,
# `cpu_masks=`, `tsan=`, and the quick tier's exceptions `crypto=`,
# `secret=`, `runtime=` and `build_path=`, each
# `true` when a path it tests changed and `false` when none did, and all
# `true` when what changed is not known. ci.yml runs every job on a push
# to main and in the merge queue, where a change that breaks one is
# seen at its merge.
set -uo pipefail

# What no test outside the short jobs reads, as the patterns of a
# workflow's `paths`: the same lines are ci.yml's paths-ignore and
# prose.yml's paths, and `scripts/test.sh ci-job lint` fails when the
# three differ. The pages under docs/ are checked by internal/tutorial
# and the grammar by ./editors. The programs under docs/
# (docs/**/code/*.dx) are inputs of the backends' suite and are not
# here, nor are README.md and SPEC.md, which the driver's and the
# backends' tests read. The website under htdocs/ is checked by
# `scripts/test.sh ci-job prose`, which rebuilds it from the tree; the
# server's scripts and configuration under deploy/ are run by no test,
# nor are the agents' skills under .claude/ (gofmt_test.go and
# mentions_test.go skip that directory, where agent worktrees live).
# docs/threat-model.md is a page, but a test reads it as data:
# internal/cgen's TestCtBodies takes its timing tests' rows from its
# tables, so an edit there runs ci.yml (and its secret exception), not
# prose.yml; the ! takes it back from docs/**/*.md, as a workflow's
# filter does. So is docs/course/README.md: cmd/deox's TestGradeAClass
# runs the command it gives (ci-quick.sh's data_reads).
# prose.yml is here so that a change to it runs it: without, prose.yml
# ran only for the paths above, never for its own file, and a new job
# of it (#2144's prose (lint)) was not seen on its own pull request.
# ci.yml, not here, runs for its own changes already.
patterns='docs/**/*.md
!docs/threat-model.md
!docs/course/README.md
editors/**
htdocs/**
deploy/**
.claude/**
CONTRIBUTING.md
SYNTAX.md
LICENSE
.gitignore
.github/workflows/platforms.yml
.github/workflows/prose.yml
.github/workflows/release.yml'

# What the frontend job compares and runs on a pull request: the front
# end in deox, the Go one it is held to, and the grammar. Not the job's
# own scripts and workflow: a change to those runs it on main, a merge
# group or by hand, where it always runs (ci.yml). A pull request that
# changes job_frontend or the frontend job runs it by hand before it is
# marked ready: gh workflow run ci.yml --ref BRANCH.
frontend_patterns='tools/**
internal/token/**
internal/lexer/**
internal/parser/**
internal/ast/**
internal/format/**
SYNTAX.md'

# What the heavy jobs test (--jobs). Each holds the shared list: the
# backends and their runtime, the targets, the test runner, the driver,
# the modules and the jobs' own scripts and workflow. The front end
# (checker, parser, types) gives every target the same program, which
# the Linux x86-64 jobs test on every pull request.
shared_patterns='internal/cgen/**
internal/target/**
internal/testrun/**
cmd/deox/**
go.mod
go.sum
scripts/test.sh
scripts/ci-changes.sh
scripts/ci-apt.sh
.github/workflows/ci.yml
.github/actions/**'

# The std files that are a system's (`_linux.dx`, `_windows_test.dx`)
# or an architecture's, by the suffixes of SPEC section 8.5.
system_suffix='linux|android|windows|posix|other|darwin|wasi|openbsd|netbsd|freebsd|none'
arch_suffix='amd64|arm64'

# std_built PATH: whether PATH changes which of std's files a target
# builds: a std .dx file added or removed (a rename is both), or one
# whose diff adds or removes an @build line. It needs the range: with
# paths on stdin there is no diff to read, and only a file no longer in
# the tree counts.
std_built() {
	[[ $1 =~ ^std/.+\.dx$ ]] || return 1
	[ -e "$1" ] || return 0
	[[ -n ${before:-} && -n ${after:-} ]] || return 1
	git cat-file -e "$before:$1" 2> /dev/null || return 0
	grep -q '^[-+].*@build(' <<< "$(git diff "$before" "$after" -- "$1" 2> /dev/null)"
}

# platform_line PATH [before]: PATH's line of scripts/std-platforms.txt,
# the platform targets a build for which takes the std file (go run
# ./internal/lists writes it, from the checker's reading of its name
# and @build lines), in the list after the change, or before it with
# "before" (empty when the list did not have it then). A file the
# change removed is read before the change. Empty: no line.
platforms_after=
platforms_before=
platforms_read=0
platform_line() {
	if [ "$platforms_read" -eq 0 ]; then
		platforms_after=$(grep '^std/' scripts/std-platforms.txt 2> /dev/null || true)
		if [[ -n ${before:-} ]]; then
			platforms_before=$(git show "$before:scripts/std-platforms.txt" 2> /dev/null | grep '^std/' || true)
		fi
		platforms_read=1
	fi
	if [ -e "$1" ] && [ "${2:-}" != before ]; then
		awk -v f="$1" '$1 == f' <<< "$platforms_after"
	else
		awk -v f="$1" '$1 == f' <<< "$platforms_before"
	fi
}

# builds LINE TARGET: whether the list's LINE names TARGET.
builds() {
	[[ " $1 " == *" $2 "* ]]
}

# platform_differs TARGET PATH: whether TARGET's job sees the std file
# at PATH otherwise than the host's tests do: a build for TARGET takes
# it and one for linux/amd64, the quick tier's host, does not, or the
# other way round, before the change or after it; or the change made
# TARGET take it or leave it, the host aside (a file newly built for
# arm64 beside another that defines the same name, as #2266's was for
# wasi). A negated condition (os != "linux") counts as the checker
# reads it.
platform_differs() {
	local now was
	now=$(platform_line "$2")
	was=$(platform_line "$2" before)
	if builds "$now" linux/amd64; then builds "$now" "$1" || return 0; else builds "$now" "$1" && return 0; fi
	[ -n "$was" ] || return 1
	if builds "$was" linux/amd64; then builds "$was" "$1" || return 0; else builds "$was" "$1" && return 0; fi
	if builds "$was" "$1"; then builds "$now" "$1" || return 0; else builds "$now" "$1" && return 0; fi
	return 1
}

# job_target JOB: the target scripts/std-platforms.txt names for the
# platform job JOB.
job_target() {
	case "$1" in
	android) echo android/arm64 ;;
	ios) echo ios/arm64 ;;
	windows_cross) echo windows/amd64 ;;
	esac
}

# job_runs JOB PATH: whether JOB tests PATH.
job_runs() {
	local path=$2
	# The exceptions of the quick tier: the heavy jobs a pull request
	# still runs, by path alone (not the shared list), because a miss
	# there is a security regression (ci.yml's crypto, secret and
	# runtime). crypto: std/crypto and constant time (ct-msan, crypto-o2,
	# crypto-frames), with the IR hardening constant time rests on (#1800)
	# and internal/testrun's harness of those jobs. secret: the code
	# generator's every file but its tests, its runtime (the scrub is
	# there), the types' layouts, and the checker's rules that decide
	# what a frame holds (#1782) or refuse a secret to a kernel (#1636):
	# the secret and scrub tests under gcc and clang, and AES-GCM's
	# frames (#1762's and #1805's misses were in body.go); and a test
	# file of internal/cgen that defines one of those tests, by what it
	# holds, not its name (TestSecretByValue is in byvalue_test.go); and
	# a timing test, std's (a test file with a @ct_test function) or the
	# harness's (internal/cgen's ct*_test.go): TestCtBodies (#1896).
	# runtime: the runtime's C and std/runtime (asan-pr). wasm_web: the
	# web command, the wasm builder and the page host, which the driver's
	# wasm and browser tests exercise (wasm-web, those tests); wasm_ui:
	# std/ui and the example page whose size TestWebPageBudget holds
	# (#1586, #1851): both run the wasm-pr web parts, wasm_pr_list's pr
	# tests (scripts/test.sh); ui_features: std/ui's own code, which its
	# per-feature browser tests test (the ui parts, the list's ui); wasi:
	# the task runtime's files and the packages on them, which only the
	# wasi job ran (wasi-pr, std/task on wasi/wasm32; #1855's deox.c
	# change broke it there), and a std package whose files a target
	# builds changed (std_built, below): its tests on wasi/wasm32 (#2266
	# made std/runtime build for wasi and its tests did not, main's red
	# until #2285). cross_check: the same std change, and the check's own
	# script and list: std type-checked for every target (cross-targets'
	# check leg).
	# testrun_device: the test runner's batches and its device runs,
	# which the Android job's emulator runs through and whose timing
	# arm64's runner shows: the Android job, and the batch tests five
	# times on quick-arm64 (#2239's two main reds). tsan_pr: the
	# packages tsan-tasks runs, the runtime under them and the
	# scheduler's C (std/task, std/sync, std/context, std/runtime,
	# deox.c): tsan-tasks. build_path: what every build goes through, the
	# runtime's C, the frame splitter, the targets' C flags and cache keys
	# (internal/target) and the driver's own code, not their tests: the
	# jobs only main ran that build every std package or every target,
	# asan (the whole of std under the sanitizers), windows-cross and the
	# driver's five shards (#2396 broke all three on main: a
	# 64 KiB frame of the Windows runtime over framesplit's limit, a
	# split wrapper's frame under ASan in std/net/quic, TestBuildCover).
	case "$1" in
	build_path)
		[[ $path == internal/cgen/runtime/* ]] && return 0
		[[ $path =~ ^(internal/framesplit|internal/target|cmd/deox)/[^/]+\.go$ && $path != *_test.go ]]
		return
		;;
	crypto)
		[[ $path == std/crypto/* || $path == std/internal/ct/* || $path == std/internal/frames/* || $path == std/net/quic/* || $path == std/net/http/* || $path == std/net/http2/* || $path == std/net/http3/* || $path == std/net/https/* ]] && return 0
		[[ $path == internal/testrun/testdata/connection_lifetimes/* ]] && return 0
		[[ $path =~ ^internal/irharden/[^/]+\.go$ && $path != *_test.go ]] && return 0
		[[ $path =~ ^internal/testrun/(ctmsan|ctvalgrind|frames|cryptoframes|connectionframes|connectionlifetimes)_test\.go$ ]]
		return
		;;
	secret)
		[[ $path =~ ^internal/cgen/[^/]+\.go$ && $path != *_test.go ]] && return 0
		[[ $path == internal/cgen/runtime/* ]] && return 0
		[[ $path =~ ^internal/types/[^/]+\.go$ && $path != *_test.go ]] && return 0
		[[ $path =~ ^internal/checker/(borrow|secret[a-z_]*|kernel|valuecopy|closurecopy|stmt|expr)\.go$ && $path != *_test.go ]] && return 0
		[[ $path =~ ^internal/cgen/(secret|scrub|ct)[a-z_]*_test\.go$ ]] && return 0
		# A timing test of std (a test file with a @ct_test function):
		# TestCtBodies holds each to the sink and to what it times
		# (#1896).
		# A removed std test file cannot be read: it may have been one; and
		# with the range at hand, a change whose diff adds or removes a
		# timing test fires too (its last one taken out, say).
		[[ $path =~ ^std/.+_test\.dx$ && ! -e $path ]] && return 0
		[[ $path =~ ^std/.+_test\.dx$ && -f $path ]] && grep -q '@ct_test(' "$path" && return 0
		[[ $path =~ ^std/.+_test\.dx$ && -n ${before:-} && -n ${after:-} ]] &&
			grep -q '^[-+].*@ct_test(' <<< "$(git diff "$before" "$after" -- "$path" 2> /dev/null)" && return 0
		# TestCtBodies reads its rows from the threat model's tables.
		[[ $path == docs/threat-model.md ]] && return 0
		[[ $path =~ ^internal/cgen/[^/]+_test\.go$ && -f $path ]] &&
			grep -qE '^func (TestSecret|TestStackScrub|TestScrubLeanFrames|TestCtKeepScrubbed|Test[A-Za-z0-9]*Heap|TestLLVMFrameReuse|TestKernel(SecretArgumentRefused|NoSecretAsserts))' "$path"
		return
		;;
	runtime)
		[[ $path == internal/cgen/runtime/* || $path == std/runtime/* ]]
		return
		;;
	wasm_web)
		# What a page is built from and loaded with: the web command and
		# what it calls (webcmd.go, freecmd.go's buildWasmInfo), the wasm
		# builder, the host stripper, the code generator's host and JS
		# glue (runtime.go's WebHost*, js.go), the page host's JS and
		# wat, the std packages pages are written in (js, dom, web) and
		# TestWebBrowser's page; and the web tests' own files.
		[[ $path =~ ^cmd/deox/(webcmd|freecmd)\.go$ ]] && return 0
		[[ $path == internal/wasmbuild/* || $path == internal/jsstrip/* ]] && return 0
		[[ $path =~ ^internal/cgen/(runtime|js)\.go$ ]] && return 0
		[[ $path =~ ^internal/cgen/runtime/(deox_host\.js|deox_test\.js|deox_park\.wat)$ ]] && return 0
		[[ $path == std/js/* || $path == std/dom/* || $path == std/web/* || $path == examples/web/* ]] && return 0
		[[ $path =~ ^cmd/deox/(web|wasm|ui_|webdriver|playground_browser|stdjs_web|browser)[a-z_]*_test\.go$ ]]
		return
		;;
	wasm_ui)
		# The pages whose size TestWebPageBudget holds and what they
		# are made of: std/ui, examples/todo, cmd/deox's uibench page,
		# and the runtime C a page links, which moves its bytes (#1538,
		# #1851): every .c and .h of the runtime but those no page
		# links: the fuzz host (deox_fuzz.c), the REPL's (deox_repl.c),
		# and Windows's (deox_os_windows.[ch], deox_os_wintext.h, under
		# _WIN32; a page takes deox_os_posix.c). The budget tests,
		# TestWasmPageNoPrintf, the UI browser tests and examples/todo's.
		[[ $path == std/ui/* || $path == examples/todo/* || $path == cmd/deox/testdata/uibench/* ]] && return 0
		[[ $path =~ ^internal/cgen/runtime/[^/]+\.[ch]$ && ! $path =~ /(deox_fuzz\.c|deox_repl\.c|deox_os_windows\.[ch]|deox_os_wintext\.h)$ ]]
		return
		;;
	ui_features)
		# std/ui's code: the per-feature browser tests (TestUISVGBrowser
		# and the like) test it, and a driver or host change does not run
		# them before merging.
		[[ $path == std/ui/* ]]
		return
		;;
	arm64_edited)
		# A Go test file of a package main's arm64 job runs (the fast
		# job's: all but cmd/deox, internal/cgen and tools/frontend): its
		# edited tests run on an arm64 runner too (ci.yml's quick-arm64,
		# #1909's red, a test whose result hung on the host). A pull
		# request that edits no such file pays nothing.
		[[ $path =~ _test\.go$ && ! $path =~ ^(cmd/deox|internal/cgen|tools/frontend)/ ]] && return 0
		# And a checker fixture, which TestOK or TestErrors reads, one
		# subtest a file: an asm block for one architecture is a
		# test's on the host (scripts/ci-quick.sh's arm64_fixtures).
		[[ $path =~ ^internal/checker/testdata/(ok|err)/[^/]+\.dx$ ]]
		return
		;;
	testrun_device)
		# #2239 changed both: adb then ran the binary by exec, and
		# std/os/pty failed in the emulator on main; and a batch's line
		# read after its process was waited re-armed the timeout, which
		# timed TestBatchRunner out on main's arm64 job (#2259). A batch
		# is also shaped by the runtime's dx_test_batch (deox.c) and the
		# test main (internal/cgen/gen.go), which #2239 changed too; they
		# are left out on purpose, since nearly every runtime or code
		# generator change would then pay the Android job's 11 minutes.
		[[ $path =~ ^internal/testrun/(device|batch)(_test)?\.go$ ]]
		return
		;;
	tsan_pr)
		# The packages tsan-tasks tests, the runtime under them, and the
		# scheduler's C (deox.c), where a task race would come from: 35
		# of main's commits touched deox.c in the 14 days to 30 December,
		# some 2.5 a day at the job's 152 s.
		[[ $path == std/task/* || $path == std/sync/* || $path == std/context/* || $path == std/runtime/* ]] && return 0
		[[ $path == internal/cgen/runtime/deox.c ]]
		return
		;;
	android_tests)
		# cmd/deox's Android tests, which only the android job's emulator
		# runs (TestAndroidLibrary, TestAndroidExamples), and the library
		# test's fixtures and hosts: an edit runs the Android job on a pull
		# request, as testrun_device does for the runner's device files
		# (#2355). Not carchive_test.go, whose greetHostOutput it shares:
		# edited often for TestCArchive, whose rows run on the host.
		[[ $path =~ ^cmd/deox/android[^/]*_test\.go$ ]] && return 0
		[[ $path == cmd/deox/testdata/cshared/* || $path == cmd/deox/testdata/carchive/greet/* || $path == cmd/deox/testdata/carchive/host.c || $path == cmd/deox/testdata/carchive/sighost.c ]]
		return
		;;
	wasi)
		# The task runtime on wasi: its C (tasks, parking, the wasi host,
		# deox.c; #1855), the wasm builder whose Asyncify pass parks a
		# wasi task, and the packages on them.
		[[ $path == std/task/* || $path == internal/wasmbuild/* ]] && return 0
		std_built "$path" && return 0
		[[ $path =~ ^internal/cgen/runtime/(deox_tasks\.c|deox_park\.wat|deox_wasi\.c|deox\.c)$ ]]
		return
		;;
	cross_check)
		std_built "$path" && return 0
		[[ $path == scripts/ci-cross-targets.sh || $path == scripts/cross-targets.txt ]]
		return
		;;
	esac
	matches "$path" "$shared_patterns" && return 0
	case "$1" in
	android | ios | windows_cross)
		[[ $path =~ ^std/.*_($system_suffix)(_test)?\.dx$ ]] && return 0
		[[ $path == examples/* ]] && return 0
		# A std file the job's target and the host build differently,
		# by an @build line as by a name (#2294's std/ffi/char_*.dx).
		[[ $path =~ ^std/.+\.dx$ ]] && platform_differs "$(job_target "$1")" "$path" && return 0
		;;
	arm64)
		# std's tests on arm64: its kernels of an architecture, and the
		# packages with SIMD and assembly paths.
		[[ $path =~ ^std/.*_($arch_suffix)(_test)?\.dx$ ]] && return 0
		[[ $path == std/crypto/* || $path == std/tensor/* || $path == std/simd/* ]] && return 0
		[[ $path =~ ^std/.+\.dx$ ]] && platform_differs linux/arm64 "$path" && return 0
		;;
	blas)
		[[ $path == std/linalg/* || $path == std/tensor/* || $path == std/ode/* ]] && return 0
		;;
	ct_msan)
		# std/crypto and what holds its secrets constant-time, and the
		# parts of the compiler outside the shared list that change what a
		# frame holds or what MemorySanitizer sees: the checker, which
		# decides which lets are bound in place (#1782), the types'
		# layouts, and the LLVM IR's hardening. ct-msan, crypto-o2 and
		# crypto-frames run on it.
		[[ $path == std/crypto/* || $path == std/internal/ct/* || $path == std/internal/frames/* || $path == std/net/quic/* || $path == std/net/http/* || $path == std/net/http2/* || $path == std/net/http3/* || $path == std/net/https/* ]] && return 0
		[[ $path == internal/checker/* || $path == internal/types/* || $path == internal/irharden/* ]] && return 0
		;;
	cpu_masks)
		# The packages with @cpu kernels and what chooses among them.
		[[ $path == std/crypto/* || $path == std/fft/* || $path == std/internal/cpu/* || $path == std/internal/ct/* || $path == std/prelude/simd.dx ]] && return 0
		;;
	tsan)
		# What tasks share: the packages that start and join them, what
		# the checker lets them share (a loosened rule would let a race
		# into these packages' tests), and what the sanitizer is told
		# (its suppressions, the LLVM IR's attributes).
		[[ $path == std/task/* || $path == std/sync/* || $path == std/context/* || $path == std/runtime/* ]] && return 0
		[[ $path == internal/checker/* || $path == scripts/tsan.supp || $path == internal/irharden/* ]] && return 0
		;;
	esac
	return 1
}

heavy_jobs='android ios arm64 arm64_edited windows_cross blas ct_msan cpu_masks tsan crypto secret runtime build_path wasm_web wasm_ui ui_features wasi testrun_device tsan_pr cross_check android_tests'

frontend=0
jobs=0
if [ "${1:-}" = "--frontend" ]; then
	frontend=1
	shift
elif [ "${1:-}" = "--jobs" ]; then
	jobs=1
	shift
fi

if [ "${1:-}" = "--paths" ]; then
	printf '%s\n' "$patterns"
	exit 0
fi

# matches PATH PATTERNS: whether PATH is one of the workflow patterns.
matches() {
	local pattern glob not hit=1
	while IFS= read -r pattern; do
		# A pattern after ! takes back what those before it matched, as
		# in a workflow's filter: the last one that matches decides.
		not=0
		if [ "${pattern#!}" != "$pattern" ]; then
			not=1
			pattern=${pattern#!}
		fi
		# A workflow's ** is any run of directories; a shell pattern's
		# * already crosses them.
		glob=${pattern//\*\*\//}
		glob=${glob//\*\*/*}
		# shellcheck disable=SC2254 # the pattern is one
		case "$1" in
		$glob) hit=$not ;;
		esac
	done <<< "$2"
	return "$hit"
}

light() {
	matches "$1" "$patterns"
}

heavy() {
	echo "the long jobs run: $1" >&2
	echo "heavy=true"
	exit 0
}

unknown() {
	echo "what changed is not known: $1" >&2
	if [ "$frontend" -eq 1 ]; then
		echo "frontend=unknown"
	elif [ "$jobs" -eq 1 ]; then
		for job in $heavy_jobs; do echo "$job=true"; done
	else
		echo "heavy=unknown"
	fi
	exit 0
}

if [ "${1:-}" = "-" ]; then
	paths=$(cat)
else
	before=${1:-}
	after=${2:-}
	if [ -z "$before" ] || [ -z "$after" ]; then
		unknown "no range was given"
	fi
	case "$before" in
	*[!0]*) ;;
	*) unknown "a new branch: there is no commit to compare with" ;;
	esac
	# The checkout is shallow: fetch the other end of the range, alone.
	if ! git cat-file -e "$before^{commit}" 2> /dev/null; then
		git fetch -q --depth=1 origin "$before" 2> /dev/null || unknown "$before cannot be fetched (a forced push?)"
	fi
	paths=$(git diff --name-only "$before" "$after" 2> /dev/null) || unknown "git diff $before $after failed"
fi

if [ -z "$paths" ]; then
	unknown "no path was listed"
fi
if [ "$jobs" -eq 1 ]; then
	# A std file scripts/std-platforms.txt has no line for (added, and
	# the list not made again): its platform jobs cannot be told, so all
	# of them run, and the list's stale check fails the draft's lint.
	while IFS= read -r path; do
		if [[ $path =~ ^std/.+\.dx$ && -z $(platform_line "$path") ]]; then
			unknown "$path has no line in scripts/std-platforms.txt (go run ./internal/lists platforms)"
		fi
	done <<< "$paths"
	for job in $heavy_jobs; do
		runs=false
		while IFS= read -r path; do
			if job_runs "$job" "$path"; then
				echo "the $job job runs: $path changed" >&2
				runs=true
				break
			fi
		done <<< "$paths"
		[ "$runs" = false ] && echo "nothing the $job job tests changed" >&2
		echo "$job=$runs"
	done
	# The std packages std_built names, still in the tree, for the wasi
	# part: one line, a space between each (empty: std/task alone).
	pkgs=$(while IFS= read -r path; do
		if std_built "$path"; then
			dir=$(dirname "$path")
			compgen -G "$dir/*.dx" > /dev/null && echo "$dir"
		fi
	done <<< "$paths" | LC_ALL=C sort -u | tr '\n' ' ')
	echo "wasi_pkgs=${pkgs% }"
	exit 0
fi
if [ "$frontend" -eq 1 ]; then
	while IFS= read -r path; do
		if matches "$path" "$frontend_patterns"; then
			echo "the frontend job runs: $path changed" >&2
			echo "frontend=true"
			exit 0
		fi
	done <<< "$paths"
	echo "nothing the frontend job compares changed" >&2
	echo "frontend=false"
	exit 0
fi
while IFS= read -r path; do
	if ! light "$path"; then
		heavy "$path changed"
	fi
done <<< "$paths"
echo "only prose and editor support changed: the long jobs are skipped" >&2
printf '%s\n' "$paths" | sed 's/^/  /' >&2
echo "heavy=false"
