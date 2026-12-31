#!/usr/bin/env bash
# One way into the tests: what to run while working, and what CI runs.
#
#   scripts/test.sh quick           gofmt, vet and `go test -short ./...`:
#                                   every package, the quick part of each
#   scripts/test.sh full            every Linux job of CI, one after another
#   scripts/test.sh ci-job NAME     one job, as .github/workflows/ci.yml runs it
#   scripts/test.sh pkg PKG... [go test flags]
#                                   some packages, failing on a skip
#                                   CI would refuse: before pushing a t.Skip
#   scripts/test.sh list            the jobs
#   scripts/test.sh dry-run         read this file's lists and patterns,
#                                   run nothing: lint's check of it
#
# A CI job is a few steps of the workflow that install tools, and then
# `scripts/test.sh ci-job NAME`: which packages, which tests, which
# timeout and which skips are allowed are written here and nowhere
# else, so that what runs on a runner is what this runs on a desk.
#
# Skips. The suite skips, saying why, where a tool is missing. In CI
# ($CI is set) a job fails on a skip it does not list below, so that a
# tool that failed to install cannot turn a job green. On a desk every
# skip is listed and allowed; TEST_STRICT=1 holds a desk to CI's list.
#
#   TEST_STRICT=0|1       fail on skips the job does not allow (default:
#                         1 in CI, 0 elsewhere)
#   ALLOW_SKIPS_EXTRA=RE  more skips to allow, for a runner that lacks a
#                         tool by design
#   DEOX_CACHE=DIR      the driver's cache; the tests build in it when
#                         it is set, so a second run starts warm
set -euo pipefail

cd "$(dirname "$0")/.."

export GOFLAGS="${GOFLAGS:--buildvcs=false}"

# How many C units the driver compiles at once ($DEOX_JOBS, which it
# reads before the number of processors): in a container whose CPUs are
# a quota (cgroup v2's cpu.max), the quota rounded up, not the host's
# processors, which the driver would count. The local CI runners are
# such containers, 6 or 8 CPUs of a 32-core host each: every driver there
# ran 32 compilers against them, and the kernel throttled the runners 6
# to 13% of the time. Go's own GOMAXPROCS already follows the quota.
# Set, or without a quota (GitHub's runners), nothing changes.
if [ -z "${DEOX_JOBS:-}" ] && [ -r /sys/fs/cgroup/cpu.max ]; then
	read -r quota period < /sys/fs/cgroup/cpu.max || true
	if [ "${quota:-max}" != max ] && [ "${period:-0}" -gt 0 ]; then
		export DEOX_JOBS=$(((quota + period - 1) / period))
	fi
fi

# No core files from the programs the tests crash on purpose, on the
# local CI runners: their host pipes cores to systemd-coredump, which
# then ran for every panic (about 4,000 a hour). A pipe ignores the core
# limit but for exactly 1 byte, which shell's ulimit cannot say (its
# unit is 1024 bytes); prlimit can. The tests' own TestMain does the
# same (noCoreDumps); this covers what else the jobs run.
if [ "${RUNNER_ENVIRONMENT:-}" = self-hosted ] && command -v prlimit > /dev/null 2>&1; then
	prlimit --pid $$ --core=1: || true
fi

strict=${TEST_STRICT:-}
if [ -z "$strict" ]; then
	if [ -n "${CI:-}" ]; then strict=1; else strict=0; fi
fi

jobs="lint fast driver frontend windows-cross cgen-c cgen-llvm sdl"
other_jobs="cgen-asan cross-targets wasi prose site native blas ct-msan crypto-o2 crypto-frames secret-scan cpu-masks pads-calls sanitizer proven asan-pr sanitize-thread fuzz android android-emulator android-app ios ios-simulator ios-app ios-app-build"

# The tests that need the mingw-w64 cross compiler run in the
# windows-cross job and nowhere else: one pattern, given to -run there
# and to -skip in the job the package belongs to, so that every test
# runs in exactly one of the two.
driver_cross='^TestWindows|^TestCrossObjects$/^windows_'
cgen_cross='^TestWindowsRuntimeWarnings$'
# The tests that build for android with the NDK run in the android job,
# as the Windows ones do in theirs.
driver_android='^TestAndroidExamples$'
driver_ios='^TestIOSExamples$'
# The c-shared libraries run on the emulator through adb
# (TestAndroidLibrary), in the android-emulator job and nowhere else.
driver_android_device='^TestAndroidLibrary$'
# The tests that read what only a Mac builds (Mach-O executables, the
# iOS SDK's, a framework's link) run in apple.yml's macOS job, which names them in a -run of
# its own (ci-quick-test.sh holds the two equal), and skip anywhere
# else: the driver leaves them out, as it does the device jobs' tests,
# and the quick tier names them as main's (#2386).
driver_macos='^TestHardenedMachO$|^TestLinkFramework$'
# TestFixCleanTree, `deox fix -n -target all` over std and the
# examples on every target: 439 s on a runner, a third of a driver
# shard by itself, and the cross-targets job's kind of check, so it
# runs there (job_cross_targets, its fix leg) and not in the driver's
# shards.
driver_fix='^TestFixCleanTree$'
# SDL3 and llama.cpp have no Android build on the runner, so the
# examples that import their headers are not built for android.
skips_android='^TestAndroidExamples/android/(amd64|arm64)/(grid|llamacpp): imports a C header there is none of here|^TestAndroidExamples/android/(amd64|arm64)/gtk: a GTK 4 window, which android/(amd64|arm64) has no GTK for'

# The unicode tables are checked against Go's own only when both are
# the same Unicode version. The generated lists are checked on main, not
# on a pull request (internal/lists, TestListsAreCurrent).
skips_fast=': the tables are Unicode |^TestListsAreCurrent: on a pull request'
# Intel's SHA512 kernel is tested under Intel's Software Development
# Emulator, which no runner has: TestSha512UnderSDE runs where DEOX_SDE
# names sde64, on a desk (docs/hwcrypto.md, step 10).
skips_sde='^TestSha512UnderSDE: DEOX_SDE names Intel SDE'
skips_fast="$skips_fast|$skips_sde"
# gdb and lldb are installed and their tests must run. TestGDBCore
# needs the kernel to write a core file into the working directory,
# which a runner whose core_pattern pipes to a collector does not.
# TestCrossObjects compiles with a bare `clang --target=TRIPLE`, which
# finds a target's C library headers only for glibc on arm64 and
# riscv64 there (libc6-dev-arm64-cross, libc6-dev-riscv64-cross): macOS,
# iOS, Android and the BSDs have none, and musl's are found by musl-gcc,
# not by clang (for wasm32 as for the others).
# Ubuntu has no musl toolchain for arm64 or riscv64, so TestCrossBuildRuns
# cannot build linux-musl/arm64 or linux-musl/riscv64. The wasi/wasm32 tests run: the job installs
# wasmtime, a WASI sysroot, binaryen and node. No job installs zig, which
# TestBuildWithoutCC builds with when it is there, and frameworks are
# macOS's.
skips_driver='^TestGDBCore: (the kernel does not write a core file|the panic left no core file)|^TestCrossObjects/(darwin|ios|iossimulator|android|openbsd|freebsd|netbsd|linux-musl)_(amd64|arm64|riscv64|wasm32|386|arm|riscv32): clang has no usable C library headers|^TestCrossBuildRuns/linux-musl/(arm64|riscv64): no cross toolchain for linux-musl/(arm64|riscv64)|^TestBuildWithoutCC: zig is not installed|^Test(WebBrowser|UI[A-Za-z]*Browser|TodoBrowser|WebSocketBrowser)/safari: Safari runs where DEOX_SAFARI_DRIVER'
# windows/arm64 is refused by the driver, which has no context switch
# for it. There is no Windows build of OpenSSL or SQLite on the runner,
# so the examples and the std packages that bind them are compiled for
# Windows and not linked. examples/grid imports SDL3's headers and
# examples/llamacpp llama.cpp's, which no Windows toolchain there has,
# and examples/gtk is a GTK 4 window.
skips_cross='^TestCrossObjects/windows_arm64: clang has no usable C library headers|^TestWindowsExamples/(grid|llamacpp): imports a C header there is none of here|^TestWindowsExamples/gtk: a GTK 4 window, which windows/amd64 has no GTK for|^TestWindowsExamples/[A-Za-z0-9_/]+: links .* no Windows build of|^TestWindowsStdTests/[A-Za-z0-9_/]+: compiled; not linked: '
# SDL3 is not packaged for the runner's Ubuntu; docs/games.md's step 4
# builds it in a job of its own, which allows no skip. Ubuntu 24.04's
# OpenSSL is 3.0, and ML-KEM and ML-DSA came with 3.5: the tests that
# compare std/crypto/mlkem and std/crypto/mldsa with the openssl command
# run on macOS, whose OpenSSL is Homebrew's. No job installs llama.cpp,
# which examples/llama's Q8_0 model is held to when it is there
# (docs/tensors.md, step 7) and examples/llamacpp runs on (step 8):
# no job has llama.h, so none sees past examples/llamacpp's import of
# it, and an error elsewhere in the file is masked (TestFixCleanTree
# passes it over); it is checked and run by hand where llama.cpp is
# installed (its C API moves; the leader's call, #2350).
# Ubuntu's curl has no HTTP/3, so TestHTTP3Interop's curl half has none
# to talk to.
skips_cgen='^(TestSDLMainThread|TestGrid): no SDL3|^TestMLKEMOpenSSL: this openssl has no ML-KEM|^TestMLDSAOpenSSL: this openssl has no ML-DSA|^TestLlama/llama\.cpp: llama\.cpp is not installed|^TestLlamaCpp: no llama\.cpp|^TestHTTP3Interop/curl: curl with HTTP/3 is not installed|^TestCtDifferential: an audit run by hand'

usage() {
	sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//' >&2
	exit 2
}

# run_tests NAME ALLOWED PACKAGES-AND-FLAGS...: go test through
# ci-test.sh, with the log kept under the job's name in CI.
run_tests() {
	local name=$1 allowed=$2
	shift 2
	if [ "$strict" -eq 0 ]; then
		allowed='.'
	elif [ -n "${ALLOW_SKIPS_EXTRA:-}" ]; then
		allowed="${allowed:+$allowed|}$ALLOW_SKIPS_EXTRA"
	fi
	local log=
	if [ -n "${CI:-}" ]; then
		log="test-$name.log"
	fi
	echo "+ go test -v $*" >&2
	ALLOW_SKIPS=$allowed CI_TEST_LOG=$log scripts/ci-test.sh "$@"
}

# Sharding. CI runs the two longest jobs as parallel shards, SHARD=K/N
# (K from 1), each a part of what the job runs without it; together
# they run exactly that, every test in one shard. Without SHARD a job
# runs whole, as on a desk.
#
# shard_part K N: K and N from $SHARD, or nothing when it is unset.
shard_part() {
	[ -n "${SHARD:-}" ] || return 0
	case "$SHARD" in
	[1-9]/[1-9]) ;;
	*)
		echo "SHARD is K/N, not $SHARD" >&2
		exit 2
		;;
	esac
	echo "${SHARD%/*} ${SHARD#*/}"
}

# shard_pattern PKG K N WEIGHTS: a -run pattern of the top-level tests
# of PKG in the K-th of N shards. The tests go, heaviest first, to the
# shard with the least so far (ties to the lowest), by the seconds in
# WEIGHTS ("Name=s ..."), 3 for a test it does not name: a weight out
# of date only evens the shards less well, and every test is in one.
shard_pattern() {
	local pkg=$1 k=$2 n=$3 weights=$4 names
	names=$(go test -list '.*' "$pkg" | grep -E '^(Test|Example|Fuzz)[A-Za-z0-9_]*$')
	printf '%s\n' "$names" | awk -v w="$weights" '
		BEGIN { c = split(w, ws, " "); for (i = 1; i <= c; i++) { split(ws[i], kv, "="); weight[kv[1]] = kv[2] } }
		{ print (($1 in weight) ? weight[$1] : 3), $1 }' |
		sort -k1,1nr -k2,2 |
		awk -v n="$n" -v k="$k" '
			{ best = 1; for (i = 2; i <= n; i++) if (load[i] < load[best]) best = i
			  load[best] += $1; if (best == k) out = out (out == "" ? "" : "|") $2 }
			END { print "^(" out ")$" }'
}

# test_times LOG: each top-level test of a go test -v log and the
# seconds it held its shard, a line each. A test whose subtests run in
# parallel (t.Parallel) reports about 0 s on its own line, since go test
# leaves the wait for them out of it: TestCheckTrees read 0.04 s while
# its 23 subtests held shard 2 for 185 s, 717 s of work on 4 CPUs
# (run 52783184926). Its seconds are then its leaf subtests' sum over
# the number go test runs at once (-parallel, GOMAXPROCS by default:
# the CPUs), when that is more: 179 s there, and no less than its
# longest leaf, which held the shard that long whatever ran beside it
# (TestCryptoStackDepth's gcc and clang, 23 and 25 s beside each other,
# read 12 s as 48 over 4 on a42b82ca1). A test with serial subtests
# keeps its own time, which their sum does not pass.
# WEIGHTS_PARALLEL sets the number (ci-quick-test.sh).
#
# A browser starts cold in the shard's first test that runs it (its
# WebDriver process is the run's, driverProc), so a subtest named for
# chromium or firefox that took more than twice that browser's median
# over the shard's later subtests counts there as that median, its test
# the less by as much, but by no more than the browser's start-up
# (starts, below): the start-up is the shard's, not the test's, and a
# first test whose browser work is long keeps all but it. #2437:
# TestUIDropBrowser, first in its shard, took 75 s, its chromium 9.8 s
# and firefox 23 s against 0.8 and 3.7 s one test on; on 15 main shard
# logs of 31 December a first test's excess was up to 8.7 s for
# chromium and 10 to 22 s for firefox. The first is the first in the
# log, where a test prints when it ends: the first to start, as the
# driver's browser tests run one at a time (none is t.Parallel). The
# others are left whole: webkitgtk takes 8 to 29 s in every test.
test_times() {
	local par=${WEIGHTS_PARALLEL:-${GOMAXPROCS:-$(getconf _NPROCESSORS_ONLN 2> /dev/null || echo 1)}}
	local starts='chromium=10 firefox=22'
	sed -nE 's/^--- (PASS|FAIL): (Test[A-Za-z0-9_]+) \(([0-9.]+)s\)$/T \2 \3/p; s/^[[:space:]]+--- (PASS|FAIL): (Test[A-Za-z0-9_]+\/[^ ]+) \(([0-9.]+)s\)$/S \2 \3/p' "$1" |
		awk -v par="$par" -v starts="$starts" '
			BEGIN { c = split(starts, ss, " "); for (i = 1; i <= c; i++) { split(ss[i], kv, "="); start[kv[1]] = kv[2] } }
			$1 == "T" { name[++n] = $2; own[$2] = $3; next }
			{ subs[$2] = $3; order[++ns] = $2; p = $2; sub(/\/[^\/]*$/, "", p); parent[p] = 1 }
			END {
				# Each browser'\''s first leaf subtest, in the log'\''s order, and
				# its later ones'\'' times.
				for (i = 1; i <= ns; i++) {
					s = order[i]; if (s in parent) continue
					b = s; sub(/.*\//, "", b); if (!(b in start)) continue
					if (!(b in first)) first[b] = s; else later[b, ++cnt[b]] = subs[s]
				}
				for (b in first) {
					m = cnt[b]; if (m < 1) continue
					for (i = 1; i <= m; i++) r[i] = later[b, i]
					for (i = 2; i <= m; i++) { x = r[i]; for (j = i - 1; j >= 1 && r[j] > x; j--) r[j + 1] = r[j]; r[j + 1] = x }
					med = (m % 2) ? r[(m + 1) / 2] : (r[m / 2] + r[m / 2 + 1]) / 2
					s = first[b]; if (subs[s] <= 2 * med) continue; ex = subs[s] - med; if (ex > start[b]) ex = start[b]
					subs[s] -= ex; top = s; sub(/\/.*/, "", top); own[top] -= ex
				}
				for (s in subs) if (!(s in parent)) { top = s; sub(/\/.*/, "", top); leaves[top] += subs[s]; if (subs[s] > longest[top]) longest[top] = subs[s] }
				if (par < 1) par = 1
				for (i = 1; i <= n; i++) { t = own[name[i]]; l = leaves[name[i]] / par; if (longest[name[i]] > l) l = longest[name[i]]; print name[i], (l > t ? l : t) }
			}'
}

build_driver() {
	local exe=deox
	case "$(uname -s)" in MINGW* | MSYS* | CYGWIN*) exe=deox.exe ;; esac
	go build -o "$exe" ./cmd/deox
	echo "./$exe"
}

job_lint() {
	local unformatted gofmt
	# The gofmt of the toolchain go.mod pins, which go switches to: a
	# gofmt on the PATH from another release aligns some tables
	# differently (1.27's does) and would ask for changes 1.26's undoes.
	gofmt="$(go env GOROOT)/bin/gofmt"
	unformatted=$("$gofmt" -l .)
	if [ -n "$unformatted" ]; then
		echo "$gofmt -w these files:"
		echo "$unformatted"
		return 1
	fi
	go vet ./...
	# CI's shellcheck is the one the runner image carries (Ubuntu 24.04's
	# package, probably older than a desk's 0.12.0: the line below prints
	# it), not a pinned release: a script keeps to forms both pass.
	if command -v shellcheck > /dev/null 2>&1; then
		shellcheck --version | sed -n 's/^version: /shellcheck /p' >&2
		shellcheck install.sh scripts/*.sh deploy/*.sh
	elif [ "$strict" -eq 1 ]; then
		echo "shellcheck is not installed" >&2
		return 1
	else
		echo "shellcheck is not installed: the scripts are not checked" >&2
	fi
	if command -v actionlint > /dev/null 2>&1; then
		actionlint
	fi
	check_paths
	check_generated
	# The playground server's update script, on a state directory of its
	# own: offline, no root, under a second. A change to deploy/ alone
	# runs prose.yml, whose job runs this one.
	sh deploy/test-update-playground.sh
}

# The files a generator in scripts/ writes are what it would write now:
# each generator that takes -check (std/fft's, today) compares them and
# fails if one drifted. They need python3 alone, no build, and take
# hundredths of a second; nothing else ran them.
check_generated() {
	local g failed=""
	while read -r g; do
		python3 "$g" -check || failed="$failed $g"
	done < <(grep -l -F '== ["-check"]' scripts/*.py)
	if [ -n "$failed" ]; then
		echo "generated files differ from what these write (run each without -check):$failed" >&2
		return 1
	fi
}

# The pushes ci.yml ignores are the pushes prose.yml runs for, and the
# list is the one scripts/ci-changes.sh decides by: a path in one and
# not in another is a push that nothing tests. apple.yml, which runs
# main's macOS and iOS jobs, ignores the same pushes as ci.yml.
check_paths() {
	local want got f n
	want=$(scripts/ci-changes.sh --paths | LC_ALL=C sort)
	for f in .github/workflows/ci.yml:2 .github/workflows/prose.yml:2 .github/workflows/apple.yml:1; do
		# The items of every `paths:` and `paths-ignore:` list of the
		# file: on push and on pull_request, so each twice, but in
		# apple.yml, which has a push only.
		n=${f##*:}
		f=${f%:*}
		got=$(awk -v quote="'" '
			/^    paths(-ignore)?:/ { inlist = 1; next }
			inlist && /^      - / { line = $0; sub(/^      - /, "", line); gsub(quote, "", line); print line; next }
			inlist && !/^ *#/ { inlist = 0 }
		' "$f" | LC_ALL=C sort)
		if [ "$got" != "$(for _ in $(seq "$n"); do printf '%s\n' "$want"; done | LC_ALL=C sort)" ]; then
			echo "$f: its paths are not, on each of its events, those of scripts/ci-changes.sh --paths:" >&2
			diff <(printf '%s\n' "$want") <(printf '%s\n' "$got" | uniq) >&2 || true
			return 1
		fi
	done
}

# The workflows' own guards, for a change to a workflow file that the
# shared path list makes prose's (prose.yml, platforms.yml, release.yml):
# ci.yml does not run for it, so its lint job's checks of the workflows
# would wait for the ready mark. prose.yml's draft-time "prose (lint)"
# runs these instead (main's review of #2144): the shared path list held
# to itself (check_paths), every workflow parsed as YAML, and actionlint
# where the runner has it. job_lint runs them all on every other change.
job_workflows() {
	local f
	check_paths || return 1
	if python3 -c 'import yaml' 2> /dev/null; then
		# The local actions too: #2163's first push broke
		# actions/tree-sitter's YAML, which only a run then said.
		for f in .github/workflows/*.yml .github/actions/*/action.yml; do
			python3 -c 'import sys, yaml; yaml.safe_load(open(sys.argv[1]))' "$f" || {
				echo "$f: not YAML" >&2
				return 1
			}
		done
	elif [ "$strict" -eq 1 ]; then
		echo "python3 has no yaml module: the workflows are not parsed" >&2
		return 1
	fi
	if command -v actionlint > /dev/null 2>&1; then
		actionlint
	fi
}

# What a push of prose or editor support alone is checked by
# (prose.yml): the guards over the tree, the generated lists, the pages
# of docs/ against the programs they show, the grammar, and the
# formatter over every file.
# The website has its own job, site, which prose.yml runs as well.
job_prose() {
	job_lint
	run_tests prose "$skips_fast" . ./editors ./internal/tutorial ./internal/doc ./internal/format ./internal/lists
}

# The website builds from the tree: htdocs/build.py must run without an
# error, and must touch none of the hand-written pages it is given. What
# it writes is ignored by git and published from main by site.yml.
check_htdocs() {
	local driver=${1:-} tracked
	# Only the hand-written pages are committed: a generated one that a
	# merge kept tracked would be rewritten by every build.
	# An if, not `&&`: under set -e the loop must not end on the status
	# of a file that is not ignored.
	tracked=$(git ls-files -- htdocs | while read -r f; do
		if git check-ignore -q --no-index -- "$f"; then echo "$f"; fi
	done)
	if [ -n "$tracked" ]; then
		echo "htdocs/: generated pages are committed; remove them with git rm --cached:" >&2
		echo "$tracked" >&2
		return 1
	fi
	[ -n "$driver" ] || driver=$(build_driver)
	DEOX=$driver python3 -I htdocs/build.py > /dev/null
	if [ -n "$(git status --porcelain -- htdocs)" ]; then
		echo "htdocs/build.py changed files it should leave alone, or wrote files .gitignore does not cover:" >&2
		git status --short -- htdocs >&2
		return 1
	fi
}

# The website against the tree (ci.yml and prose.yml): htdocs/build.py
# as above, which fails when a page's excerpt has left its file, and
# htdocs/check.py, which holds every excerpt on a page to the file it
# names and every snippet to `deox check` and `deox fmt`. A change to
# examples/, std/ or the docs' programs moves what the pages show, and
# nothing else ran these: the site drifted (#844's sizes, the home
# page's samples) until a worker ran them by hand.
job_site() {
	local driver
	driver=$(build_driver)
	check_htdocs "$driver"
	DEOX=$driver python3 -I htdocs/check.py
}

# Everything but the driver, the backends and the front end in deox.
# internal/testrun builds and runs every std package's tests, which
# takes more than go test's default 10 minutes on a runner. In three
# shards: the std packages' tests (TestStdPackages), the same under the
# effects sanitizer (TestStdPackagesEffects), which are two thirds of
# the job, and the rest. Or in four, where the rest is split in two:
# internal/testrun's other tests and every other package. (From #945
# to #1004 a fifth shard ran TestCpuKernels's std/crypto/mldsa runs
# apart: unoptimised AVX2 builds took them to 510-670 s on GitHub's
# runners. Since #1004 the kernels' tests run in release builds, and
# those runs took 25 s.) The tests are the same either way.
std_tests='^TestStdPackages$'
std_effects='^TestStdPackagesEffects$'
# TestCtMsan runs in the ct-msan job and nowhere else.
ct_msan='^TestCtMsan$'
# TestCryptoFrames is out of the fast shards: it builds the packages
# listed in cryptoFrames under each CPU mask, backend and mode. With
# gcc as cc it runs in the crypto-frames job,
# where the ct_msan filter selects a change, and with clang as cc in the
# C half's clang-as-cc leg (frames_c_tests).
crypto_frames='^(TestCryptoFrames|TestConnectionTaskFrames|TestConnectionLifetimeFrames)$'
# TestCpuKernels, each kernel package under the masks that select its
# paths one by one (-aes, -clmul, -avx2, -bmi2 and the rest): run by the
# cpu-masks job on a local runner, which has every feature, and not by
# the fast job, whose GitHub runners may lack AVX-512 (8 minutes).
cpu_kernels='^TestCpuKernels$'
job_fast() {
	local pkgs part
	pkgs=$(go list ./... | grep -v -e '/cmd/deox$' -e '/internal/cgen$' -e '/tools/frontend')
	part=$(shard_part)
	case "$part" in
	"")
		# shellcheck disable=SC2086 # one word per package
		run_tests fast "$skips_fast" $pkgs -timeout 25m -skip "$ct_msan|$crypto_frames|$cpu_kernels"
		;;
	"1 3") run_tests fast-1 "$skips_fast" ./internal/testrun -timeout 25m -run "$std_tests" ;;
	"2 3") run_tests fast-2 "$skips_fast" ./internal/testrun -timeout 25m -run "$std_effects" ;;
	"3 3")
		# shellcheck disable=SC2086 # one word per package
		run_tests fast-3 "$skips_fast" $pkgs -timeout 25m -skip "$std_tests|$std_effects|$ct_msan|$crypto_frames|$cpu_kernels"
		;;
	"1 4") run_tests fast-1 "$skips_fast" ./internal/testrun -timeout 25m -run "$std_tests" ;;
	"2 4") run_tests fast-2 "$skips_fast" ./internal/testrun -timeout 25m -run "$std_effects" ;;
	"3 4") run_tests fast-3 "$skips_fast" ./internal/testrun -timeout 25m -skip "$std_tests|$std_effects|$ct_msan|$crypto_frames|$cpu_kernels" ;;
	"4 4")
		pkgs=$(echo "$pkgs" | grep -v '/internal/testrun$')
		# shellcheck disable=SC2086 # one word per package
		run_tests fast-4 "$skips_fast" $pkgs -timeout 25m -skip "$std_tests|$std_effects|$ct_msan|$crypto_frames"
		;;
	*)
		echo "the fast job has three or four shards, not SHARD=$SHARD" >&2
		exit 2
		;;
	esac
}

# The front end in deox against the Go one (docs/front-end-in-deox.md):
# the tree, the errors and the formatter's output compared over every
# .dx file, then dxfront's time and peak memory beside the Go parser's
# and formatter's, as the job's output and, in CI, its summary.
job_frontend() {
	run_tests frontend "" ./tools/frontend/... -timeout 15m
	local dir
	dir=$(mktemp -d)
	# shellcheck disable=SC2064 # the directory is known now
	trap "rm -rf '$dir'; trap - RETURN" RETURN
	go build -o "$dir/deox" ./cmd/deox
	"$dir/deox" build -o "$dir/dxfront" ./tools/frontend/cmd/dxfront
	go build -o "$dir/measure" ./tools/frontend/measure
	echo "+ measure -dxfront dxfront" >&2
	"$dir/measure" -dxfront "$dir/dxfront" | tee "$dir/numbers"
	if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
		{
			echo '### The front end in deox beside the Go one'
			echo
			echo '```'
			cat "$dir/numbers"
			echo '```'
		} >> "$GITHUB_STEP_SUMMARY"
	fi
}

# The driver's tests of ten seconds or more, in seconds on a GitHub
# runner: each the median, by test_times, of main's last three green
# runs of 31 December (53027710559, 53026579393, 53020944126), which
# spread its shards evenly (shard_pattern); the others count three
# (they average two). TestFreeRuntimeNoWideDivision, in one of those,
# is the median of its 34, 33 and 31 s there and on main's runs
# 53033413018 and 53034211287. Four tests added since then
# (TestDefaultLinkIsKept, TestStaticArchiveRebuilds,
# TestSwitchLeafInterrupt, TestSwitchHostHandlerOverrun) took 9, 8, 5
# and 4 s on 53034211287 and count three. These weights deal main's
# 417 driver tests at 4e7901cff into five shards of 1070 to 1073 s
# (ci.yml's driver job says why five). The last refresh, of 30
# December, weighed 94 tests, TestWebJSPI at 263 (now 169) and
# TestCheckTrees at 185 (now 260, its longest subtest the floor since
# #2443). stale_weights warns when one is off by twice or more again,
# and fails when a shard nears driver_timeout.
driver_weights='TestCheckTrees=260 TestFreestanding=245 TestThreadSanitizerSeesTasks=172 TestWebJSPI=169 TestBackendsAgreeOnExamples=156 TestCycleDropPhases=118 TestCrossBuildRuns=106 TestBootIrqSum=101 TestCortexMBlink=95 TestDebugObjectsOneContent=89 TestFreestandingQemuUser=83 TestWasmExamples=79 TestHostTargetIsIdentical=77 TestWebJSPIBrowser=73 TestClosureSharesUnderSanitizers=69 TestWeb=59 TestDropPanicOnce=51 TestUIBrowser=50 TestUITodoServedBrowser=50 TestTodoBrowser=48 TestUIOpsBrowser=48 TestDeadlock=47 TestParallelUnits=45 TestUIDropBrowser=45 TestBoardAllocFail=44 TestUIInputsBrowser=43 TestUIDefaultsBrowser=42 TestUIFocusBrowser=42 TestEditedHeaderRebuilds=41 TestUIHydrateBrowser=41 TestUILinkBrowser=40 TestUIRouteBrowser=40 TestUISVGBrowser=40 TestWebBrowser=40 TestBoot=39 TestCWords=39 TestUINestedBrowser=39 TestCrossObjects=38 TestMutexPoison=38 TestUIEventsBrowser=38 TestUIFloodBrowser=38 TestUIBurstBrowser=36 TestUILiveBrowser=36 TestWebSocketBrowser=36 TestFreeRuntimeNoWideDivision=33 TestSimStdNet=33 TestUIOrderBrowser=33 TestWasmPageNoPrintf=32 TestLibInitCallsBack=30 TestWasmTests=30 TestWebSocket=30 TestFreeAsm=29 TestCryptoStackDepth=27 TestOptionOrder=27 TestAllocSiteRows=26 TestPanicKeepsHolds=26 TestRV32VirtBlink=26 TestWasmTasks=25 TestWasmSim=24 TestCacheIsPerTarget=23 TestHandoffStress=23 TestWebPageLoadsItsJS=22 TestAllocFailure=21 TestUIBench=21 TestUnusedTablesAreDropped=21 TestAllocSites=20 TestOwnHeaderRebuilds=20 TestSDKRootRebuilds=20 TestSchedStatsThreadSanitizer=20 TestStreamNamedFields=19 TestWasmEndCollect=19 TestBuildCover=18 TestUIHydrateBench=18 TestJupyter=17 TestReproducibleBuilds=17 TestSimQuic=17 TestTypedJSON=17 TestWebPageBudget=17 TestAllocSiteRowsSim=16 TestBackendsAgree=16 TestDebugBuildKeepsRelativePaths=16 TestHTTPSender=16 TestHeaderEnvRebuilds=16 TestStackUse=16 TestCArchiveMainThread=15 TestHeaderEditedDuringCompile=15 TestSimdWasm=15 TestSpareWorkerRefused=15 TestWasmTraceNames=15 TestAudit=14 TestBuildValues=14 TestDeepCollectWasi=14 TestFastCache=14 TestAuditWeb=13 TestCPUProfileBlocked=13 TestCoverLLVMBuild=13 TestParkDropNative=13 TestShadowingHeaderRebuilds=13 TestVersion=13 TestWebJSComments=13 TestCPUProfileForeign=12 TestCSharedUnload=12 TestCacheEntryStaysUnderAnArchiver=12 TestConstHeap=12 TestDebugFlagsKeepRelativePaths=12 TestLandingPads=12 TestScrubMarkFollowsTask=12 TestStackWrap=12 TestCPUProfileDebugLines=11 TestCPUProfileHotFunction=11 TestCStrdupExport=11 TestFreeIRNoRedZone=11 TestGlobalsAtomic=11 TestSwitchIrqSum=11 TestBranchEnv=10 TestCArchive=10 TestDebugCache=10 TestSanitizerKnowsTheTaskStacks=10 TestSpareWorkerRefusedTwice=10 TestWasmMutexPoison=10'
# The driver's go test -timeout, which stale_weights measures each
# shard's time against.
driver_timeout=30m
job_driver() {
	local part run=() k n
	part=$(shard_part)
	if [ -n "$part" ]; then
		read -r k n <<< "$part"
		run=(-run "$(shard_pattern ./cmd/deox "$k" "$n" "$driver_weights")")
	fi
	# 30 minutes, the job's 40 above it with room for its setup (ci.yml),
	# so this timeout, which lists the tests still running, fires first:
	# on 2026-12-21 the second shard's job ran 947 to 1322 s across four
	# runs of main, 1097 to 1322 s on code that did not change between
	# the last three (GitHub's runners varying by a quarter), and timed
	# out at 20 minutes on 41a5709b6. A stopgap: the shards' balance
	# (driver_weights, 13 December) is its own change.
	run_tests "driver${part:+-$k}" "$skips_driver" ./cmd/deox -timeout "$driver_timeout" "${run[@]}" -skip "$driver_cross|$driver_android|$driver_android_device|$driver_ios|$driver_macos|$driver_fix"
}

# stale_weights LOG WEIGHTS TIMEOUT: the shard's time against TIMEOUT,
# go test's -timeout (driver_timeout), and each test's against WEIGHTS.
#
# It fails on the harm: a shard whose go test took three quarters of
# TIMEOUT or more (its package line, "ok  <pkg> <N>s"), when one slow
# runner more would time it out. #2319's shard, dealt on TestWebJSPI
# weighted 23 while it took 263, ran 1599 to 1670 of its 1800 s until it
# timed out; on 30 December main's 28 shard runs took 43 to 67 % of
# theirs, but one, 79 %, whose TestCheckTrees weighed 84 for 185 s
# (#2390). The red names the shard's heaviest tests against their
# weights, and the fix is the weights, or a shard more.
#
# It warns on the drift (an annotation titled "the driver's shard
# weights drift", on every run, a pull request's too): a test of 30 s or
# more with no weight, or one off its weight by twice or more and by
# 30 s or more, either way. A weighted test is measured against its
# weight times the shard's pace, the median of time over weight of the
# shard's serial tests weighted 20 s or more, three of them at least
# (else 1), and between 0.5 and 2: a shard's runner slows every test
# alike (0886093eb's shard 4 at 1.46). A top-level t.Parallel test (its
# "=== PAUSE TestX" in the log) runs beside its shard's other parallel
# tests and takes their time as well as its own (TestHostTargetIsIdentical,
# the same eight builds, 35 to 70 s on 30 December), so it is off at
# three times, not two. One excursion is no fault: a WebDriver restart
# doubled TestUIDropBrowser's 29 once (7d81b2450). ci-main-report.py
# keeps one issue, "the driver's shard weights need a refresh", while
# the same test drifts on two finished main runs in a row, and closes it
# on a run where none does; its fix is the refresh of driver_weights.
#
# ci.yml's driver job runs it after the tests, as a step of its own
# (test.sh driver-weights). A run that is not a push to main is red on
# a shard's time only when its own change is the cause (weights_own): a
# merge group's drift is main's. A main red from this step holds no
# merge (PROTOCOL.md).
stale_weights() {
	local log=$1 weights=$2 timeout=${3:-} out tests took limit heavy
	if [ ! -f "$log" ]; then
		echo "stale_weights: no log $log (the tests step left none)" >&2
		return 1
	fi
	out=$(test_times "$log" |
		awk -v w="$weights" -v p="$(sed -nE 's/^=== PAUSE (Test[A-Za-z0-9_]+)$/\1/p' "$log" | paste -sd' ' -)" '
			BEGIN {
				c = split(w, ws, " "); for (i = 1; i <= c; i++) { split(ws[i], kv, "="); weight[kv[1]] = kv[2] }
				c = split(p, ps, " "); for (i = 1; i <= c; i++) parallel[ps[i]] = 1
			}
			{ name[NR] = $1; took[NR] = $2 }
			# The shard'\''s pace: the median, over its serial tests weighted
			# 20 s or more, of time over weight.
			($1 in weight) && weight[$1] >= 20 && !($1 in parallel) { r[++m] = $2 / weight[$1] }
			END {
				for (i = 2; i <= m; i++) { x = r[i]; for (j = i - 1; j >= 1 && r[j] > x; j--) r[j + 1] = r[j]; r[j + 1] = x }
				# Three at least: with one or two, an outlier would set the
				# pace and pass itself.
				pace = 1
				if (m >= 3) pace = (m % 2) ? r[(m + 1) / 2] : (r[m / 2] + r[m / 2 + 1]) / 2
				# And within what a runner can be, half to twice as fast: a
				# stale majority would read as on time (0.126 for three
				# weights eight times too heavy).
				if (pace < 0.5) pace = 0.5
				if (pace > 2) pace = 2
				for (i = 1; i <= NR; i++) {
					n = name[i]; t = took[i]
					if (!(n in weight)) { if (t >= 30) printf "%s took %.0f s and has no weight\n", n, t; continue }
					e = weight[n] * pace
					big = (t > e) ? t : e; gap = t - e; if (gap < 0) gap = -gap
					# Twice, or three times for a parallel test.
					f = (n in parallel) ? 3 : 2
					if (big >= 30 && gap >= 30 && (t >= f * e || t <= e / f)) printf "%s took %.0f s, weighted %s (%.0f s at this shard'\''s pace of %.2f%s)\n", n, t, weight[n], e, pace, (n in parallel) ? ", a parallel test, off by three times or more" : ""
				}
			}')
	if grep -qE '^ok  	' "$log"; then
		tests="This shard's tests passed."
	else
		tests="This shard's tests did not all pass: see the step before."
	fi
	if [ -n "$out" ]; then
		printf '%s\n' "$out" | while IFS= read -r line; do
			echo "::warning title=the driver's shard weights drift::$line. A warning: the shards are dealt on figures no longer true; the refresh is driver_weights in scripts/test.sh."
		done
		echo
		echo "the driver's shard weights (scripts/test.sh, driver_weights) drift, a warning:"
		printf '%s\n' "$out" | sed 's/^/  /'
		echo "When the same test drifts on two main runs in a row, ci-main-report.py keeps the issue"
		echo "\"the driver's shard weights need a refresh\". The refresh: set driver_weights to each"
		echo "cmd/deox test's median over main's last three green runs, every test of 10 s or more,"
		echo "heaviest first, by test_times (a parent of parallel subtests counts their share or its longest, a browser's cold start the shard's)."
	fi
	# The harm: the shard's go test time, its package line's, against
	# three quarters of TIMEOUT.
	took=$(sed -nE 's/^(ok  |FAIL)	[^	]+	([0-9.]+)s.*$/\2/p' "$log" | head -n 1)
	limit=$(awk -v t="$timeout" 'BEGIN { n = t + 0; u = substr(t, length(n "") + 1); if (u == "h") n *= 3600; else if (u == "m") n *= 60; else if (u != "s" && u != "") n = 0; print n * 3 / 4 }')
	# A TIMEOUT it cannot read (1h30m, a typo) is refused, never a shard
	# left unchecked; none given (ci-quick-test.sh's drift rows) checks
	# the drift alone.
	[ -n "$timeout" ] || return 0
	if [ "${limit%.*}" -le 0 ]; then
		echo "::error title=the driver's shard nears its timeout::stale_weights cannot read the timeout '$timeout' (N followed by s, m or h): the shard's time is not checked. Fix: driver_timeout in scripts/test.sh."
		return 1
	fi
	[ -n "$took" ] && awk -v t="$took" -v l="$limit" 'BEGIN { exit !(t >= l) }' || return 0
	local level=error status=1 why=""
	if [ "${GITHUB_EVENT_NAME:-push}" != push ] && ! weights_own "$out"; then
		level=warning status=0 why=" A warning here, not a failure: the drift is main's, not this change's."
	fi
	heavy=$(test_times "$log" | sort -k2,2nr | head -n 5 |
		awk -v w="$weights" 'BEGIN { c = split(w, ws, " "); for (i = 1; i <= c; i++) { split(ws[i], kv, "="); weight[kv[1]] = kv[2] } }
			{ printf "%s%s %.0f s (weighted %s)", (NR > 1 ? ", " : ""), $1, $2, ($1 in weight) ? weight[$1] : "3, none" }')
	echo "::$level title=the driver's shard nears its timeout::this shard's go test took ${took%.*} s of its $timeout timeout, three quarters or more: one slow runner more and it times out (#2319). Its heaviest: $heavy. $tests$why Fix: driver_weights in scripts/test.sh, or a shard more."
	echo
	echo "this shard's go test took ${took%.*} s of its $timeout timeout, three quarters or more. Its heaviest tests:"
	echo "  $heavy"
	echo "$tests$why"
	echo "A main red from this step holds no merge (PROTOCOL.md)."
	return "$status"
}

# weights_diff: the change's diff from WEIGHTS_BASE (the merge group's or
# pull request's base) of scripts/test.sh and cmd/deox's test files,
# fetching the base when the checkout lacks it; nothing without one.
weights_diff() {
	[ -n "${WEIGHTS_BASE:-}" ] || return 0
	git cat-file -e "$WEIGHTS_BASE^{commit}" 2> /dev/null || git fetch -q --depth=1 origin "$WEIGHTS_BASE" 2> /dev/null || return 0
	git diff "$WEIGHTS_BASE" HEAD -- scripts/test.sh 'cmd/deox/*_test.go' 2> /dev/null
}

# weights_own LINES: whether the change itself makes stale_weights'
# LINES true: it changed driver_weights, or added a func of a test the
# lines name.
weights_own() {
	local diff name
	diff=$(weights_diff)
	[ -n "$diff" ] || return 1
	grep -qE '^[-+]driver_weights=' <<< "$diff" && return 0
	while read -r name _; do
		grep -qE "^\+func $name\(" <<< "$diff" && return 0
	done <<< "$1"
	return 1
}

# What is built for Windows on Linux: the tests that cross-compile and
# link every example and every std package's tests, and then the
# examples themselves, into cross/, for the Windows job to run.
job_windows_cross() {
	run_tests windows-cross "$skips_cross" ./cmd/deox -timeout 20m -run "$driver_cross"
	run_tests windows-cross-cgen '' ./internal/cgen -timeout 10m -run "$cgen_cross"
	local driver status=0 name
	driver=$(build_driver)
	rm -rf cross
	mkdir cross
	local probe
	if ! probe=$("$driver" build -target windows/amd64 -o cross/hello.exe examples/hello/hello.dx 2>&1); then
		echo "$probe"
		# A desk without a C compiler for Windows skips the builds, as
		# the tests above skip; CI installs one and fails without it.
		if [ "$strict" -eq 0 ] && grep -q 'cannot build for windows/amd64' <<< "$probe"; then
			echo "skipping the builds for windows/amd64: no C compiler for it here"
			return 0
		fi
		return 1
	fi
	for src in examples/*.dx; do
		name=$(basename "$src" .dx)
		grep -q '"selftest"' "$src" || continue
		# What links a C library needs a Windows build of it, which
		# the runner has none of.
		if grep -Eq '^link "' "$src"; then
			echo "skipping $name: it links a C library"
			continue
		fi
		# mk runs its recipes with sh, and what runs these has only
		# Windows' own directories on its PATH.
		if [ "$name" = mk ]; then
			echo "skipping mk: its recipes need sh"
			continue
		fi
		"$driver" build -target windows/amd64 -o "cross/$name.exe" "$src" || {
			echo "building $name for windows/amd64 failed"
			status=1
		}
	done
	if command -v file > /dev/null 2>&1; then
		file cross/*.exe
	fi
	return $status
}

# The android targets (docs/mobile.md, step 4): every example built for
# both with the NDK at $ANDROID_NDK_HOME.
job_android() {
	run_tests android "$skips_android" ./cmd/deox -timeout 20m -run "$driver_android"
}

# The std packages whose tests do not run in the emulator, and why:
# OpenSSL and SQLite have no Android build to link (net/http3 links it
# through net/quic); a shell's process
# may not make hard links under /data/local/tmp (os, archive/tar); the
# emulator's Vulkan, SwiftShader, has no 64-bit integers (gpu, and
# tensor/device over it); and its
# console gets no SIGWINCH (os/term).
android_emulator_skip='crypto/(ecdh|ecdsa|pkey|rsa|tls|x509)|database/(sql|sqlite)|net/(http3|https|quic|wss)|os|archive/tar|gpu|tensor/device|quantum/device|os/term'

# std's tests and the examples' selftests for android/amd64, run on the
# device or emulator adb reaches.
job_android_emulator() {
	local driver status=0 dir v
	if ! command -v adb > /dev/null 2>&1 || [ "$(adb get-state 2> /dev/null)" != device ]; then
		echo "adb reaches no device or emulator" >&2
		return 1
	fi
	driver=$(build_driver)
	for dir in $(find std -name '*_test.dx' -not -path '*/testdata/*' -exec dirname {} \; | LC_ALL=C sort -u); do
		if grep -Eq "^($android_emulator_skip)\$" <<< "${dir#std/}"; then
			echo "=== $dir: skipped (scripts/test.sh, android_emulator_skip)"
			continue
		fi
		echo "=== $dir"
		# std/audio under -v: an_input_stream_captures_or_says_it_may_not_record
		# passes whether the emulator's microphone captured or refused,
		# and says which on stderr, which a passing test prints only
		# under -v.
		v=
		[ "$dir" = std/audio ] && v=-v
		"$driver" test $v -target android/amd64 "$dir" || status=1
	done
	SELFTEST_RUN=scripts/adb-run.sh scripts/selftests.sh "$driver" -target android/amd64 2>&1 | tee selftests-android.log || status=1
	run_tests android-library '' ./cmd/deox -timeout 15m -run "$driver_android_device" || status=1
	return $status
}

# The iOS targets (docs/mobile.md, step 5): every example built for the
# device and the simulator with Xcode's clang.
skips_ios='^TestIOSExamples/(ios|iossimulator)/arm64/(grid|llamacpp): imports a C header|^TestIOSExamples/(ios|iossimulator)/arm64/gtk: a GTK 4 window, which (ios|iossimulator)/arm64 has no GTK for'
job_ios() {
	run_tests ios "$skips_ios" ./cmd/deox -timeout 20m -run "$driver_ios"
}

# The std packages whose tests do not run in the simulator, and why:
# iOS has no OpenSSL to link (crypto/hpke reaches it through
# crypto/ecdh, for P-256); the simulator's processes find no sh,
# echo or sleep to start (os/process, os/pty) and get no SIGWINCH
# (os/term); and iOS has no Vulkan to link (gpu, tensor/device).
ios_simulator_skip='crypto/(ecdh|ecdsa|hpke|pkey|rsa|tls|x509)|net/(http3|https|quic|wss)|os/(process|pty|term)|gpu|tensor/device|quantum/device'

# std's tests and the examples' selftests for iossimulator/arm64, run in
# the booted simulator.
job_ios_simulator() {
	local driver status=0 dir simctl udid
	# simctl and the booted simulator, found once for every package's
	# deox test (DEOX_SIMCTL, DEOX_SIMULATOR; #2203), where each found
	# them again, an xcrun and a simctl list a package. The packages
	# still run one after another: side by side on one simulator is not
	# known to work.
	simctl=$(xcrun --find simctl 2> /dev/null) || true
	if [ -z "$simctl" ]; then
		echo "xcrun --find simctl finds no simctl" >&2
		return 1
	fi
	udid=$("$simctl" list devices booted 2> /dev/null | grep '(Booted)' | grep -m1 -oE '[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}') || true
	if [ -z "$udid" ]; then
		echo "no simulator is booted" >&2
		return 1
	fi
	export DEOX_SIMCTL=$simctl DEOX_SIMULATOR=$udid
	driver=$(build_driver)
	for dir in $(find std -name '*_test.dx' -not -path '*/testdata/*' -exec dirname {} \; | LC_ALL=C sort -u); do
		if grep -Eq "^($ios_simulator_skip)\$" <<< "${dir#std/}"; then
			echo "=== $dir: skipped (scripts/test.sh, ios_simulator_skip)"
			continue
		fi
		echo "=== $dir"
		"$driver" test -target iossimulator/arm64 "$dir" || status=1
	done
	SELFTEST_RUN=scripts/simctl-run.sh scripts/selftests.sh "$driver" -target iossimulator/arm64 2>&1 | tee selftests-ios.log || status=1
	return $status
}

# The sample apps (docs/mobile.md, step 6): examples/mobile's library
# built for both of a system's targets, the app built with its own
# tools, and the app's tests run on the device or emulator adb reaches,
# or in the booted simulator.
job_android_app() {
	local driver attempt log
	driver=$(build_driver)
	"$driver" test examples/mobile/greet
	# Maven Central answers 429 Too Many Requests to the runners' shared
	# addresses at times, while Gradle resolves the build's plugins and
	# dependencies. Gradle keeps what it did fetch, so a build that failed
	# for that is tried again after a pause, three times in all; any
	# other failure is the job's.
	log=$(mktemp)
	for attempt in 1 2 3; do
		if examples/mobile/android/build.sh "$driver" test 2>&1 | tee "$log"; then
			rm -f "$log"
			return 0
		fi
		if [ "$attempt" = 3 ] || ! grep -q 'Received status code 429' "$log"; then
			rm -f "$log"
			return 1
		fi
		echo "Maven Central answered 429 Too Many Requests: trying again in $((attempt * 60)) s" >&2
		sleep $((attempt * 60))
	done
}

job_ios_app() {
	local driver
	driver=$(build_driver)
	"$driver" test examples/mobile/greet
	examples/mobile/ios/build.sh "$driver" test
}
# The app built for a device, and not tested in a simulator: what a
# pull request runs. The library's C header and the Swift that calls it
# are compiled together here, in a few minutes; the simulator's tests
# take half an hour more and run on main.
job_ios_app_build() {
	local driver
	driver=$(build_driver)
	"$driver" test examples/mobile/greet
	examples/mobile/ios/build.sh "$driver"
}

# The standard library type-checked for every target, against the
# failures scripts/cross-targets.txt expects (scripts/ci-cross-targets.sh).
# CROSS_TARGETS_PART=fix runs instead `deox fix -n -target all`, which
# finds nothing to change in std and the examples (cmd/deox's
# TestFixCleanTree, out of the driver job); unset, both run.
job_cross_targets() {
	local driver part=${CROSS_TARGETS_PART:-}
	if [ "$part" != fix ]; then
		driver=$(build_driver)
		scripts/ci-cross-targets.sh "$driver"
	fi
	if [ "$part" != check ]; then
		run_tests cross-targets-fix "$skips_driver" ./cmd/deox -timeout 22m -run "$driver_fix"
	fi
}

# The secret and scrub tests, for a pull request that changes the code
# generator, the types' layouts or the checker's rules on what a frame
# holds (ci.yml's secret-scan, an exception of the quick tier): what a
# secret leaves in frames, under gcc as cc, then under clang as the C
# half's clang-as-cc leg runs them (secret_c_clang). On main these run
# in the C half of internal/cgen's job. With them: the LLVM frame
# reuse, the kernels' secret refusals (internal/checker's kernel.go),
# and AES-GCM's frames (internal/testrun's TestAesGcmFrames, about a
# minute), the frame test of a code generator change; TestCryptoFrames,
# 4 to 6 minutes, stays in crypto-frames and on main.
secret_tests='^(TestSecret[A-Za-z0-9_]*|TestStackScrub|TestStackScrubWideFrame|TestScrubLeanFrames|TestCtKeepScrubbed|Test[A-Za-z0-9]*Heap|TestLLVMFrameReuse|TestKernelSecretArgumentRefused|TestKernelNoSecretAsserts)$'
# SECRET_PART picks ci.yml's part, the four running side by side where
# they ran one after another in one job (394 to 494 s at #1883 and
# #1886): gcc (internal/cgen's under gcc as cc, at least secret_c_min
# TestSecret* and secret_gcc_tests passing), gcc-frames
# (TestAesGcmFrames under gcc), clang (internal/cgen's under clang as
# cc: the TestSecret* C frames and the scrub tests, as secret_c_clang
# checks them), clang-frames (TestAesGcmFrames under clang) or ct-1 to
# ct-3 (TestCtBodies, std's timing tests at -O2 under both, #1896, a
# third of its packages each: ct_part). With none, all of it, one after
# another, TestCtBodies whole.
secret_gcc_tests='TestStackScrub TestStackScrubWideFrame TestScrubLeanFrames TestCtKeepScrubbed TestAesGcmHeap TestBlake2Heap TestMLDSAHeap TestLLVMFrameReuse TestKernelSecretArgumentRefused TestKernelNoSecretAsserts'
job_secret_scan() {
	local part=${SECRET_PART:-all} status=0 out n
	case "$part" in
	all | gcc | gcc-frames | clang | clang-frames | ct-[1-3]) ;;
	*)
		echo "SECRET_PART is gcc, gcc-frames, clang, clang-frames or ct-1 to ct-3, not $part" >&2
		return 2
		;;
	esac
	# One test a part, in order, all of them for all: ifs, not case's
	# fall-through terminator, which is bash 4's. macOS runs this file
	# under its /bin/bash, 3.2 (#2197: apple.yml's iOS job and SDL step
	# failed to parse it from #1894 on; ci-quick.sh's lint refuses the
	# form, bash32_lint).
	if [ "$part" = all ] || [ "$part" = gcc ]; then
		out=$(run_tests secret-gcc "$skips_cgen" ./internal/cgen -count=1 -timeout 15m -run "$secret_tests" 2>&1 | tee /dev/stderr) || status=1
		frames_run_check secret-gcc "$secret_gcc_tests" "$out" || status=1
		n=$(grep -cE -- '^--- PASS: TestSecret[A-Za-z0-9_]+ ' <<< "$out" || true)
		if [ "$n" -lt "$secret_c_min" ]; then
			echo "secret-gcc: only $n TestSecret tests passed, fewer than $secret_c_min" >&2
			status=1
		fi
	fi
	if [ "$part" = all ] || [ "$part" = gcc-frames ]; then
		frames_run secret-gcc-frames "$skips_cgen" TestAesGcmFrames '' ./internal/testrun -count=1 -timeout 15m -run '^TestAesGcmFrames$' || status=1
	fi
	if [ "$part" = all ] || [ "$part" = clang ]; then
		secret_c_clang - || status=1
	fi
	if [ "$part" = all ] || [ "$part" = clang-frames ]; then
		secret_c_clang TestAesGcmFrames frames || status=1
	fi
	case "$part" in
	all)
		# Every timing test of std built at -O2 with gcc and with clang,
		# the sink in its body and what it times present (#1896): no
		# other pull-request job runs it (the shares run -short, which
		# it skips under).
		frames_run secret-ct "$skips_cgen" TestCtBodies '' ./internal/cgen -count=1 -timeout 15m -run '^TestCtBodies$' || status=1
		;;
	ct-[1-3])
		# The same, a third of its packages, by ct_weights (ct_part).
		ct_part "${part#ct-}" 3 || status=1
		;;
	esac
	return "$status"
}

# std/crypto's frame tests beyond AES-GCM (internal/testrun's
# TestCryptoFrames): what each package's kernels leave in the frames
# below a call, under every CPU mask, backend and mode, asserted for
# measured-clean fields; findings stay logged. And the connection frame
# tests (TestConnectionTaskFrames, TestConnectionLifetimeFrames). Out
# of the fast shards (crypto_frames).
#
# One go test per test, each with its own timeout: in one go test
# -timeout 25m they outgrew it on main (12.5 to 15 minutes, then 19,
# 23.5, and the timeout at 4816e79e2 after #1842, #1852, #1854 and
# #1855). CRYPTO_FRAMES_PART picks ci.yml's share: 1, 2 or 3, a third
# of TestCryptoFrames's packages each by their time (#1855's run: 720 s
# in all), 3 being every package not in 1 or 2, so one added to the
# table runs there; or connections, the two connection tests. Unset,
# all of it, one after another. clang-1, clang-2, clang-3 and
# clang-connections run the same with clang as cc (and TestAesGcmFrames
# with the connection tests): the C half's clang-as-cc leg ran them all
# in one go test -timeout 25m, 19.4 minutes at #1854 in a job that took
# 36 of its 40; ci.yml runs them wherever it runs the gcc parts, a pull
# request's crypto exception included.
crypto_frames_1='bcrypt|blake2|ed448|hmac|mlkem|password|rsa|slhdsa|x448'
crypto_frames_2='aesgcmsiv|aeskw|blake3|chacha20poly1305|ecdh|ecdsa|hpke|pbkdf2'
job_crypto_frames() {
	local part=${CRYPTO_FRAMES_PART:-all} cc=gcc share status=0
	case "$part" in
	clang-*) cc=clang share=${part#clang-} ;;
	*) share=$part ;;
	esac
	case "$share" in 1 | 2 | 3 | connections | all) ;;
	*)
		echo "CRYPTO_FRAMES_PART is 1, 2, 3, connections or all, or one of those after clang-, not $part" >&2
		return 2
		;;
	esac
	if [ "$cc" = clang ]; then
		# With clang as cc, as the C half's clang-as-cc leg ran them
		# until they were moved here: cc on the PATH is clang, and CC.
		if ! command -v clang > /dev/null 2>&1; then
			echo "crypto-frames: $part needs clang, which is not installed" >&2
			return 1
		fi
		local dir
		dir=$(mktemp -d)
		# shellcheck disable=SC2064 # the directory is known now
		trap "rm -rf '$dir'; trap - RETURN" RETURN
		ln -s "$(command -v clang)" "$dir/cc"
		echo "+ cc is $("$dir/cc" --version | head -1)" >&2
		# shellcheck disable=SC2030,SC2031 # the subshell's PATH and CC are its own
		(
			export PATH="$dir:$PATH" CC="$dir/cc"
			crypto_frames_share clang "$skips_cgen" "$share"
		) || status=1
		return "$status"
	fi
	crypto_frames_share gcc "$skips_fast" "$share" || status=1
	case "$share" in 1 | all)
		# #1836 passed gcc here, then failed clang's C fast build on main.
		# Keep that compiler-specific regression in the crypto PR job too.
		if command -v clang >/dev/null 2>&1; then
			CC=clang frames_run crypto-frames-blake2-clang "$skips_fast" TestCryptoFrames blake2 \
				./internal/testrun -count=1 -timeout 5m -run '^TestCryptoFrames$/^blake2$/^c$' || status=1
		else
			echo "crypto-frames: clang is required for the BLAKE2 regression" >&2
			status=1
		fi
		;;
	esac
	return "$status"
}

# crypto_frames_share CC ALLOW SHARE: one share of the frame tests, each
# test its own go test with its own timeout, the logs named by CC. With
# clang, the connections share also runs TestAesGcmFrames, as the
# clang-as-cc leg did (gcc runs it in secret-scan and the C half).
crypto_frames_share() {
	local cc=$1 allow=$2 share=$3 status=0 rest
	case "$share" in 1 | all)
		frames_run "crypto-frames-$cc-1" "$allow" TestCryptoFrames "${crypto_frames_1//|/ }" \
			./internal/testrun -count=1 -timeout 15m -run "^TestCryptoFrames\$/^($crypto_frames_1)\$" || status=1
		;;
	esac
	case "$share" in 2 | all)
		frames_run "crypto-frames-$cc-2" "$allow" TestCryptoFrames "${crypto_frames_2//|/ }" \
			./internal/testrun -count=1 -timeout 15m -run "^TestCryptoFrames\$/^($crypto_frames_2)\$" || status=1
		;;
	esac
	case "$share" in 3 | all)
		# Every package of the table that 1 and 2 do not name, read from
		# the table itself: a package added there is expected here.
		rest=$(crypto_frames_table | grep -vxE "$crypto_frames_1|$crypto_frames_2" | paste -sd' ') || status=1
		frames_run "crypto-frames-$cc-3" "$allow" TestCryptoFrames "$rest" \
			./internal/testrun -count=1 -timeout 15m -run '^TestCryptoFrames$' -skip "^TestCryptoFrames\$/^($crypto_frames_1|$crypto_frames_2)\$" || status=1
		;;
	esac
	case "$share" in connections | all)
		frames_run "crypto-frames-$cc-task" "$allow" TestConnectionTaskFrames "" \
			./internal/testrun -count=1 -timeout 8m -run '^TestConnectionTaskFrames$' || status=1
		frames_run "crypto-frames-$cc-lifetime" "$allow" TestConnectionLifetimeFrames "" \
			./internal/testrun -count=1 -timeout 8m -run '^TestConnectionLifetimeFrames$' || status=1
		if [ "$cc" = clang ]; then
			frames_run "crypto-frames-$cc-aesgcm" "$allow" TestAesGcmFrames "" \
				./internal/testrun -count=1 -timeout 8m -run '^TestAesGcmFrames$' || status=1
		fi
		;;
	esac
	return "$status"
}

# crypto_frames_table: TestCryptoFrames's packages, one a line, from its
# table in internal/testrun/cryptoframes_test.go; fails when that reads
# fewer than 20, the table's form having changed under it.
crypto_frames_table() {
	local pkgs
	pkgs=$(grep -oE '^[[:space:]]*\{"[a-z0-9]+",' internal/testrun/cryptoframes_test.go | grep -oE '[a-z0-9]+')
	if [ "$(grep -c . <<< "$pkgs")" -lt 20 ]; then
		echo "crypto-frames: read $(grep -c . <<< "$pkgs") packages from cryptoframes_test.go's table, fewer than 20: its form changed" >&2
		return 1
	fi
	echo "$pkgs"
}

# frames_run NAME ALLOW TESTS PACKAGES ARGS...: run_tests NAME ALLOW
# ARGS, its output shown as it runs and kept, then each of TESTS must
# have passed, and, for TestCryptoFrames, a row of each of PACKAGES: a
# -run that matches nothing ends "ok" with no test run, which the C
# half's clang-as-cc leg caught by its "--- PASS:" lines and this keeps
# catching, for both compilers.
frames_run() {
	local name=$1 allow=$2 tests=$3 pkgs=$4 out status=0 p
	shift 4
	out=$(run_tests "$name" "$allow" "$@" 2>&1 | tee /dev/stderr) || status=1
	frames_run_check "$name" "$tests" "$out" || status=1
	for p in $pkgs; do
		grep -q -- "--- PASS: TestCryptoFrames/$p/" <<< "$out" || {
			echo "$name: no row of TestCryptoFrames/$p passed: it failed, skipped, or did not run" >&2
			status=1
		}
	done
	return "$status"
}

# ct_packages: TestCtBodies' packages, one a line, by internal/cgen's
# ctBodyPackages' rule: std's directories with a test file that has
# @ct_test( in it. ct_weights: their seconds in secret-scan's ct part
# at #1913 (run 50697621048), its subtests four at a time on GitHub's
# runner; a package it does not name counts 30.
ct_packages() {
	find std -name '*_test.dx' -exec grep -l '@ct_test(' {} + | sed 's|/[^/]*$||; s|^std/||' | LC_ALL=C sort -u
}
ct_weights='crypto/hpke=97 crypto/mldsa=58 crypto/hmac=54 crypto/mlkem=49 crypto/password=48 crypto/ed25519=41 crypto/blake2=38 crypto/slhdsa=34 crypto/x25519=33 crypto/chacha20poly1305=32 crypto/aesgcm=32 prelude=29 crypto/ed448=28 crypto/aes=28 crypto/aesgcmsiv=26 crypto/poly1305=25 crypto/aeskw=24 crypto/x448=24 crypto/bcrypt=23 crypto/curve25519=21 crypto/chacha20=9 crypto/subtle=6 crypto/curve448=5'

# ct_share K N: the K-th of N shares of ct_packages, one a line, dealt
# by ct_weights, heaviest first, to the least loaded share, and the
# fixture (which proves the check can fail) in the first: every
# package is in exactly one share, a new one too, the shares being
# dealt from ct_packages each time.
ct_share() {
	{
		[ "$1" != 1 ] || echo fixture
		ct_packages | awk -v w="$ct_weights" '
			BEGIN { c = split(w, ws, " "); for (i = 1; i <= c; i++) { split(ws[i], kv, "="); weight[kv[1]] = kv[2] } }
			{ print (($1 in weight) ? weight[$1] : 30), $1 }' |
			sort -k1,1nr -k2,2 |
			awk -v n="$2" -v k="$1" '
				{ best = 1; for (i = 2; i <= n; i++) if (load[i] < load[best]) best = i
				  load[best] += $1; if (best == k) print $2 }'
	}
}

# ct_part K N: TestCtBodies on ct_share K N; the test and each package
# of the share must have passed.
ct_part() {
	local mine pattern out status=0 p
	mine=$(ct_share "$1" "$2")
	if [ -z "$mine" ]; then
		echo "ct-$1: no package of TestCtBodies in this share: the shares need looking at" >&2
		return 1
	fi
	# go test -run matches a name level by level, split at /: crypto/hpke
	# is two levels under TestCtBodies, prelude and the fixture one. The
	# pattern of each level is the share's names' components at that
	# level, so a name of another share can match too (crypto/internal/a
	# here, crypto/b there, crypto/internal/b runs in both): run twice,
	# never missed. And every share takes gcc and clang at the first
	# level: TestCtBodies' subtest for a missing compiler, whose skip the
	# job must refuse (values, #1912), and which does not exist where
	# both are installed.
	pattern=$({ printf 'gcc\nclang\n'; cat <<< "$mine"; } | awk -F/ '
		{ for (i = 1; i <= NF; i++) if (!((i, $i) in seen)) { seen[i, $i] = 1; lv[i] = lv[i] (lv[i] == "" ? "" : "|") $i }
		  if (NF > n) n = NF }
		END { p = "^TestCtBodies$"; for (i = 1; i <= n; i++) p = p "/^(" lv[i] ")$"; print p }')
	echo "ct-$1: $(paste -sd' ' <<< "$mine")" >&2
	out=$(run_tests "secret-ct-$1" "$skips_cgen" ./internal/cgen -count=1 -timeout 15m \
		-run "$pattern" 2>&1 | tee /dev/stderr) || status=1
	frames_run_check "secret-ct-$1" TestCtBodies "$out" || status=1
	# A subtest's line is indented under its test's.
	while IFS= read -r p; do
		grep -q -- "^ *--- PASS: TestCtBodies/$p " <<< "$out" || {
			echo "secret-ct-$1: TestCtBodies/$p did not pass: it failed, skipped, or did not run" >&2
			status=1
		}
	done <<< "$mine"
	return "$status"
}

# frames_run_check NAME TESTS OUT: each of TESTS has its top-level PASS
# line in OUT, a go test -v log.
frames_run_check() {
	local t status=0
	for t in $2; do
		grep -q -- "^--- PASS: $t " <<< "$3" || {
			echo "$1: $t did not pass: it failed, skipped, or did not run" >&2
			status=1
		}
	done
	return "$status"
}

# std/crypto's tests built at -O2, as deox build compiles a program
# (deox test -release), with the backend CRYPTO_O2_BACKEND names, c (the
# default) or llvm: std's tests otherwise run in the fast build, -O0 on
# the C backend and -O1 on LLVM, so what the optimiser does to the
# kernels and the code around them is seen by no other job. #1690's
# crash, the AVX-512 kernels given their key schedule by value from the
# LLVM backend's C bridges, is the LLVM leg's: its -release is -O2
# since #1697, and the C backend passes them by address. Twice on a CPU
# with AVX-512, VAES and VPCLMULQDQ: as it is (the 512-bit kernels) and
# under DEOX_CPU=-avx512 (the 256-bit ones), with one line saying which
# ("crypto at -O2 ... widths checked:"); on one without, once, and a
# warning.
job_crypto_o2() {
	local driver flags f wide=1 backend=${CRYPTO_O2_BACKEND:-c} name
	case "$backend" in
	c) name=C ;;
	llvm) name=LLVM ;;
	*)
		echo "CRYPTO_O2_BACKEND is c or llvm, not $backend" >&2
		return 2
		;;
	esac
	driver=$(build_driver)
	flags=$(grep -m1 '^flags' /proc/cpuinfo || true)
	for f in $ct_wide; do
		grep -qw "$f" <<< "$flags" || wide=0
	done
	echo "+ $driver test -release -backend=$backend -p 4 std/crypto/..." >&2
	"$driver" test -release -backend="$backend" -p 4 std/crypto/...
	if [ "$wide" = 0 ]; then
		echo "::warning title=crypto at -O2 ($name)::this runner's CPU lacks some of $ct_wide: one pass, the kernels it runs"
		return
	fi
	echo "+ DEOX_CPU=-avx512 $driver test -release -backend=$backend -p 4 std/crypto/..." >&2
	DEOX_CPU=-avx512 "$driver" test -release -backend="$backend" -p 4 std/crypto/...
	echo "crypto at -O2, $name backend: widths checked: 512-bit (as the CPU is) and 256-bit (DEOX_CPU=-avx512)"
}

# The wasm exceptions of a pull request (ci.yml's wasm-pr job, its parts
# by path: scripts/ci-changes.sh's wasm_web, wasm_ui, ui_features and
# wasi): WASM_PART web-K (K of 4: wasm_pr_list's pr tests, for a change
# to what a page is built from, hosted by or made of: wasm_web or
# wasm_ui), ui-K (K of 4: its ui tests, std/ui's per-feature browser
# tests, for a change to std/ui's code: ui_features) or wasi (std/task
# on wasi/wasm32, LLVM, and the std packages in WASI_PKGS on both
# backends). The full tier runs them all in the driver and wasi jobs.
#
# wasm_pr_list: cmd/deox's wasm, web, UI and todo tests, one a line,
#   SET SECONDS TEST REASON
# SET is pr (before merging, for every web-path pull request: the tests
# whose misses have reached main, or the only check of the default
# path), ui (before merging for a std/ui change: one feature of std/ui
# each, the code they test; a driver or host change does not run them)
# or main (they wait for main, where the driver job runs every test of
# cmd/deox). SECONDS is the test's time in a run of all of them (#1885,
# run 50662910635), by which a set is dealt to its parts. A test of
# cmd/deox named Test{Web,Wasm,UI,Todo}*, TestPlaygroundPage or
# TestStdJSWebTests that the list does not name fails the parts, and so
# does a name the list has that the package does not: a new test is
# placed here, with its reason. The main lane's read of the set and the
# leader's call (2026-12-20).
# The list is in single quotes: a reason has no apostrophe.
wasm_pr_list='
pr 16 TestWebPageBudget the page budgets (#1586, #1851)
pr 9 TestUIChildTypeBudget the child-type budget
pr 14 TestWebJSComments the shipped host is the stripped WebHostBoth (#1851)
pr 26 TestWasmPageNoPrintf the page runtime links no stdio (#1538)
pr 52 TestWeb deox web output under node: the default build end to end
pr 38 TestWebJSPI both module kinds under node, and the refusal without JSPI
pr 8 TestWebModuleFallback runPicked falls back from app.jspi.wasm to app.wasm (#1810)
pr 23 TestWebPageLoadsItsJS the page loads its own JS
pr 69 TestWebBrowser the real-browser smoke test: examples/web in Chromium
pr 41 TestUIBrowser std/ui in a browser: inputs, keyed moves, messages
pr 46 TestTodoBrowser examples/todo selftest in a browser
pr 24 TestWasmTasks tasks parking under Asyncify
pr 30 TestWebSocket the host socket bridge under node
pr 6 TestWebTests light: deox test for the web
pr 1 TestWebTestsUsage light
pr 6 TestWasm light: a wasm build runs
pr 9 TestWasmEndCollect wasm task ends and main end collect until no cycle is left, per-task roots (#2047)
pr 3 TestWasmPanicNamesItself light
pr 5 TestWasmMutexPoison a panic under Mutex.lock poisons the lock, wasi with and without cleanups, light
pr 13 TestWasmTraceNames light
pr 10 TestWasmTraceFolded light
pr 3 TestWasmSelectWide light
pr 3 TestWasmOptWithoutFold light
pr 4 TestWasmSystem light: WASI, not the web; cheap enough to keep
pr 3 TestWasmReadsLetWritersRun light: WASI, a blocking read lets the writer task run (#2374)
pr 4 TestStdJSWebTests light: the std/js tests as wasm, the only place they run there
pr 6 TestWebDriverShared light: the shared WebDriver session, on a fake
pr 2 TestTodoExample light: examples/todo tests without a page
ui 73 TestUISVGBrowser std/ui SVG
ui 55 TestUIHydrateBrowser std/ui hydration
ui 47 TestUIRouteBrowser std/ui routes
ui 46 TestUIOpsBrowser std/ui ops
ui 42 TestUIInputsBrowser std/ui inputs
ui 40 TestUIEventsBrowser std/ui events
ui 38 TestUINestedBrowser std/ui nested views
ui 38 TestUILiveBrowser std/ui live updates
ui 37 TestUIDefaultsBrowser std/ui defaults
ui 37 TestUILinkBrowser std/ui links
ui 37 TestUIFocusBrowser std/ui focus
ui 36 TestUIDropBrowser std/ui drops
ui 36 TestUIFloodBrowser std/ui floods of messages
ui 34 TestUIOrderBrowser std/ui ordering
ui 13 TestUIBurstBrowser std/ui bursts
main 49 TestWebJSPIBrowser asks each browser for JSPI: Chromium JSPI path is in TestWebBrowser and TestUIBrowser; the only WebKitGTK and Firefox check, whose red is a browser update as often as ours
main 65 TestWasmExamples WASI under wasmtime, not the web
main 27 TestWasmTests WASI under wasmtime, not the web
main 23 TestWasmSim WASI under wasmtime, not the web
main 51 TestUITodoServedBrowser adds server-side rendering to TestTodoBrowser
main 37 TestWebSocketBrowser TestWebSocket covers the bridge under node
main 30 TestUIBench a benchmark
main 13 TestUIHydrateBench a benchmark
main 29 TestPlaygroundPage the playground
'
wasm_pr_names='^(TestWeb[A-Za-z0-9_]*|TestWasm[A-Za-z0-9_]*|TestUI[A-Za-z0-9_]*|TestTodo[A-Za-z0-9_]*|TestPlaygroundPage|TestStdJSWebTests)$'

# wasm_pr_pattern SET K N: the -run pattern of the K-th of N parts of
# wasm_pr_list's SET, its tests dealt by their seconds, heaviest first,
# to the least loaded part; fails, saying which, when the list and
# cmd/deox's tests differ.
wasm_pr_pattern() {
	local set=$1 k=$2 n=$3 names listed bad
	names=$(go test -list '.*' ./cmd/deox | grep -E -- "$wasm_pr_names" | sort)
	listed=$(awk 'NF { print $3 }' <<< "$wasm_pr_list" | sort)
	bad=$(comm -23 <(printf '%s\n' "$names") <(printf '%s\n' "$listed"))
	if [ -n "$bad" ]; then
		echo "cmd/deox tests wasm_pr_list does not place (scripts/test.sh: pr, ui or main, with a reason): $(paste -sd' ' <<< "$bad")" >&2
		return 1
	fi
	bad=$(comm -13 <(printf '%s\n' "$names") <(printf '%s\n' "$listed"))
	if [ -n "$bad" ]; then
		echo "wasm_pr_list names tests cmd/deox does not have: $(paste -sd' ' <<< "$bad")" >&2
		return 1
	fi
	awk -v s="$set" '$1 == s { print $2, $3 }' <<< "$wasm_pr_list" |
		sort -k1,1nr -k2,2 |
		awk -v n="$n" -v k="$k" '
			{ best = 1; for (i = 2; i <= n; i++) if (load[i] < load[best]) best = i
			  load[best] += $1; if (best == k) out = out (out == "" ? "" : "|") $2 }
			END { print "^(" out ")$" }'
}

# wasm_pr_summary: what a pull request's wasm parts do not run, with
# why, and where it runs; for the job's summary.
wasm_pr_summary() {
	echo "Not run on this pull request (scripts/test.sh, wasm_pr_list): the driver job runs them on main."
	echo
	awk '$1 == "main" { t = $3; $1 = $2 = $3 = ""; sub(/^ +/, ""); print "- " t ": " $0 }' <<< "$wasm_pr_list"
	echo
	echo "std/ui's per-feature browser tests (TestUI*Browser but TestUIBrowser) run here only for a change to std/ui (the ui parts); on main, always."
}

job_wasm_pr() {
	local part=${WASM_PART:-} driver status=0 pattern='' out
	case "$part" in
	web-[1-4]) pattern=$(wasm_pr_pattern pr "${part#web-}" 4) || return 1 ;;
	ui-[1-4]) pattern=$(wasm_pr_pattern ui "${part#ui-}" 4) || return 1 ;;
	esac
	if [ "$pattern" = '^()$' ]; then
		# A share with no test passes as "no tests to run": the set
		# shrank under its shares.
		echo "$part: no test of its set is left in this share; the set or its shares need looking at" >&2
		return 1
	fi
	case "$part" in
	web-[1-4] | ui-[1-4])
		if [ "$part" = web-1 ]; then
			wasm_pr_summary >&2
			[ -z "${GITHUB_STEP_SUMMARY:-}" ] || wasm_pr_summary >> "$GITHUB_STEP_SUMMARY"
		fi
		# Every test of the share must have passed: a filter that runs
		# nothing ends "ok" (as frames_run guards its parts).
		out=$(run_tests "wasm-$part" "$skips_driver" ./cmd/deox -timeout 20m -run "$pattern" 2>&1 | tee /dev/stderr) || status=1
		local t
		for t in $(sed -E 's/^\^\((.*)\)\$$/\1/' <<< "$pattern" | tr '|' ' '); do
			grep -q -- "^--- PASS: $t " <<< "$out" || {
				echo "$part: $t did not pass here" >&2
				status=1
			}
		done
		return "$status"
		;;
	wasi)
		driver=$(build_driver)
		echo "+ $driver test -target wasi/wasm32 -backend=llvm std/task" >&2
		out=$("$driver" test -target wasi/wasm32 -backend=llvm std/task 2>&1 | tee /dev/stderr) || status=1
		# deox test's line for the package: "ok: 26 passed"; none passed is
		# a run that tested nothing.
		grep -qE -- "[1-9][0-9]* passed" <<< "$out" || {
			echo "wasi: std/task ran no test" >&2
			status=1
		}
		# The std packages whose built files the change moved (WASI_PKGS,
		# scripts/ci-changes.sh's wasi_pkgs: a .dx file added or removed,
		# an @build line changed), on both backends: a file the change
		# builds for wasi that does not compile there is main's wasi job's
		# red otherwise (#2266). A package wasi does not build is passed
		# over, as the macOS job's deox check passes one over.
		local pkg backend
		for pkg in ${WASI_PKGS:-}; do
			out=$("$driver" check -target wasi/wasm32 "$pkg" 2>&1) || {
				if [ "$(grep -c . <<< "$out")" = 1 ] && grep -qE "^deox check: no \.dx files in $pkg for wasi/wasm32\$" <<< "$out"; then
					echo "wasi: $pkg is not built for wasi/wasm32" >&2
					continue
				fi
			}
			for backend in llvm c; do
				echo "+ $driver test -target wasi/wasm32 -backend=$backend $pkg" >&2
				"$driver" test -target wasi/wasm32 -backend="$backend" "$pkg" || status=1
			done
		done
		return "$status"
		;;
	*)
		echo "WASM_PART is web-1 to web-4, ui-1 to ui-4 or wasi, not $part" >&2
		return 2
		;;
	esac
}


# The standard library's own tests built for wasi/wasm32 by the LLVM
# backend and run under wasmtime (.github/actions/wasm), the packages
# that need a JavaScript host (std/js) excepted, as the driver says.
# Nothing else runs std for wasm: four packages whose errors there read
# as "no files" (std/ui, std/net/sse, std/net/quic, std/ffi) and
# std/task out of memory on wasm, reported as a deadlock (#1141), were
# found by hand. About two minutes at four at once; the C backend took
# longer and finds the same.
job_wasi() {
	local driver
	driver=$(build_driver)
	# -backend before -p: the flags of `deox test` are read in order.
	echo "+ $driver test -target wasi/wasm32 -backend=llvm -p 4 std/..." >&2
	"$driver" test -target wasi/wasm32 -backend=llvm -p 4 std/...
}

job_cgen_c() {
	run_tests cgen-c "$skips_cgen" ./internal/cgen -timeout 30m -skip "TestLLVMBackend|$cgen_cross"
	# The frame tests with clang as cc run in crypto-frames's clang parts.
	secret_c_clang -
}

# The C backend's secret tests whose -O2 subtests assert what is left
# live in a frame (TestStackScrub's scan), again with clang as the C
# compiler: the run above has gcc's. The tests compile with $CC when it
# is set, else "cc" (target.HostCCEnv, #1718), so cc is clang through a
# directory first on PATH and CC names that link, and neither a CC of
# the caller's nor PATH order can make it gcc again; the runtime object
# they share is keyed by which compiler cc is (#1637). Every TestSecret*
# test is run with its C subtests, "c-O0" and "c-O2"
# ("^TestSecret.../^c-O"), not a list: by 14 December the list named
# four of the ten that have them (TestSecretCellsWiped,
# TestSecretClosureScrubbed, TestSecretFlows, TestSecretLentLets,
# TestSecretResultABI and TestSecretResultSlot were in none).
# Each test that reports a c-O subtest must pass both levels, and at
# least secret_c_min tests must report one, so a pattern that matches
# nothing fails too.
secret_c_min=10
# Then the other tests that scan frames, whole, under the same clang:
# their C halves are not c-O0/c-O2 (TestStackScrub's are "c" and
# "llvm", TestScrubLeanFrames measures each target and backend), so a
# run of their own, each test passing at the top and, where it has one,
# its "c" subtest (#1747: TestStackScrub's control failed under clang;
# #1752: AES-GCM's frames and heap under clang, c/fast; TestCryptoFrames,
# the other crypto packages', asserting since #1773). internal/cgen's
# go in scrub_c_tests, internal/testrun's in frames_c_tests.
scrub_c_tests='TestStackScrub TestStackScrubWideFrame TestScrubLeanFrames TestCtKeepScrubbed TestAesGcmHeap TestBlake2Heap TestMLDSAHeap'
frames_c_tests='TestAesGcmFrames TestCryptoFrames TestConnectionTaskFrames TestConnectionLifetimeFrames'
scrub_c_subtests='TestStackScrub/c TestStackScrubWideFrame/c'
# secret_c_clang [FRAMES [frames]]: FRAMES, internal/testrun's frame
# tests to run, is frames_c_tests unless given (secret-scan's:
# TestAesGcmFrames), and - for none (the C half's: crypto-frames's clang
# parts run them); with "frames" after it, only FRAMES, not
# internal/cgen's (secret-scan's clang-frames part).
secret_c_clang() {
	local dir t missing="" tests n status=0 scrub=0 frames=0 frames_tests=${1:-$frames_c_tests} only=${2:-}
	[ "$frames_tests" != - ] || frames_tests=
	if ! command -v clang > /dev/null 2>&1; then
		echo "the tests with clang as cc need clang, which is not installed" >&2
		return 1
	fi
	dir=$(mktemp -d)
	# shellcheck disable=SC2064 # the directory is known now
	trap "rm -rf '$dir'; trap - RETURN" RETURN
	ln -s "$(command -v clang)" "$dir/cc"
	echo "+ cc is $("$dir/cc" --version | head -1)" >&2
	if [ "$only" != frames ]; then
		# shellcheck disable=SC2030,SC2031 # each run sets PATH and CC in its own subshell
		(
			export PATH="$dir:$PATH" CC="$dir/cc"
			run_tests cgen-c-clang "$skips_cgen" ./internal/cgen -count=1 -timeout 10m -run '^TestSecret[A-Za-z0-9_]*$/^c-O'
		) 2>&1 | tee "$dir/out" || status=$?
		# shellcheck disable=SC2030,SC2031 # each run sets PATH and CC in its own subshell
		(
			export PATH="$dir:$PATH" CC="$dir/cc"
			run_tests cgen-c-clang-scrub "$skips_cgen" ./internal/cgen -count=1 -timeout 15m -run "^($(tr ' ' '|' <<< "$scrub_c_tests"))\$"
		) 2>&1 | tee "$dir/scrub" || scrub=$?
		for t in $scrub_c_tests; do
			grep -q -- "^--- PASS: $t " "$dir/scrub" || missing="$missing $t"
		done
		for t in $scrub_c_subtests; do
			grep -q -- "--- PASS: $t " "$dir/scrub" || missing="$missing $t"
		done
	fi
	if [ -n "$frames_tests" ]; then
		# shellcheck disable=SC2030,SC2031 # each run sets PATH and CC in its own subshell
		(
			export PATH="$dir:$PATH" CC="$dir/cc"
			run_tests testrun-c-clang-frames "$skips_cgen" ./internal/testrun -count=1 -timeout 25m -run "^($(tr ' ' '|' <<< "$frames_tests"))\$"
		) 2>&1 | tee "$dir/frames" || frames=$?
		for t in $frames_tests; do
			grep -q -- "^--- PASS: $t " "$dir/frames" || missing="$missing $t"
		done
	fi
	if [ "$only" = frames ]; then
		echo "frame tests with clang as cc: $frames_tests" >&2
		if [ -n "$missing" ]; then
			echo "did not pass with clang as cc:$missing" >&2
			return 1
		fi
		return "$frames"
	fi
	echo "scrub and frame tests with clang as cc: $scrub_c_tests $frames_tests" >&2
	tests=$(sed -nE 's,^ *--- (PASS|FAIL|SKIP): (TestSecret[A-Za-z0-9_]+)/c-O[02] .*,\2,p' "$dir/out" | sort -u)
	n=$(grep -c . <<< "$tests" || true)
	for t in $tests; do
		grep -q -- "--- PASS: $t/c-O0 " "$dir/out" || missing="$missing $t/c-O0"
		grep -q -- "--- PASS: $t/c-O2 " "$dir/out" || missing="$missing $t/c-O2"
	done
	echo "secret tests' C frames with clang as cc: $n tests ($(paste -sd, <<< "$tests"))" >&2
	if [ "$n" -lt "$secret_c_min" ]; then
		echo "only $n TestSecret tests reported c-O subtests with clang as cc, fewer than $secret_c_min" >&2
		return 1
	fi
	if [ -n "$missing" ]; then
		echo "did not pass with clang as cc:$missing" >&2
		return 1
	fi
	[ "$status" = 0 ] || return "$status"
	[ "$scrub" = 0 ] || return "$scrub"
	return "$frames"
}

# The C backend's programs (TestPrograms) built with AddressSanitizer
# and UndefinedBehaviorSanitizer, the runtime's C included: the
# compiler's own tests are where a use-after-free in what it emits
# shows first. Today's two (#967) passed every other job, std's tests
# under ASan included, which never reached them; here nestedarms.dx
# fails with a heap-use-after-free without #967. About 3 minutes on
# four cores.
job_cgen_asan() {
	# Leaks fail it too (LeakSanitizer, on with ASan on Linux), but for
	# what GTK keeps of its display (scripts/lsan.supp).
	export LSAN_OPTIONS="suppressions=$PWD/scripts/lsan.supp${LSAN_OPTIONS:+ $LSAN_OPTIONS}"
	DEOX_CFLAGS="-fsanitize=address,undefined -g" run_tests cgen-asan "$skips_cgen" ./internal/cgen -run '^TestPrograms$' -timeout 20m
}

# The LLVM backend: the programs of the suite against the C backend's
# builds of them, then the standard library's own tests built by it,
# then every example and tutorial program under both backends.
job_cgen_llvm() {
	run_tests cgen-llvm "$skips_cgen" ./internal/cgen -timeout 30m -run TestLLVMBackend
	local driver
	driver=$(build_driver)
	# -backend before -p: the flags of `deox test` are read in order
	# and -backend after -p is not seen (to be fixed in the driver).
	echo "+ $driver test -backend=llvm -p 2 std/..." >&2
	"$driver" test -backend=llvm -p 2 std/...
	echo "+ scripts/backends.sh $driver" >&2
	scripts/backends.sh "$driver"
}

# SDL3, built by scripts/ci-sdl3.sh where the system has none: the
# main thread under it and docs/games.md's game played headless, the
# tests the other cgen jobs skip without SDL3. None may skip here.
job_sdl() {
	run_tests sdl '' ./internal/cgen -timeout 20m -run '^(TestSDLMainThread|TestGrid)$'
}

# The packages a build with -with blas changes, built with it on
# OpenBLAS (docs/numerics.md): std/linalg on LAPACK against its own
# deox code, std/tensor's products on BLAS, and std/ode, whose LU
# stays the deox one; under both backends.
job_blas() {
	local driver backend
	driver=$(build_driver)
	for backend in c llvm; do
		echo "+ $driver test -with blas -backend=$backend std/linalg std/linalg/blas std/tensor std/tensor/grad std/ode" >&2
		for pkg in std/linalg std/linalg/blas std/tensor std/tensor/grad std/ode; do
			"$driver" test -with blas -backend="$backend" "$pkg"
		done
	done
}

# The pads' call form on real aarch64: Android arm64 takes it (deox.h
# defines DX_PADS_INLINE on Linux but Android), and no Android arm64
# machine runs in CI, while Linux arm64, which runs natively, takes the
# inline form. -DDX_PADS_CALLS asks for the calls on Linux, from deox.h
# for the C and from the compiler for the IR (cgen.PadsCallsIn, #1503):
# internal/cgen's pad tests, which check which form each build took
# (TestPadMigration on both backends, TestPadAsmAssembles), and
# std/runtime and std/task on each backend clang is there for. A step
# of the Linux arm64 job's first shard; it runs on any host. About a
# minute.
job_pads_calls() {
	local driver b p failed=""
	export DEOX_CFLAGS="-DDX_PADS_CALLS${DEOX_CFLAGS:+ $DEOX_CFLAGS}"
	echo "+ DEOX_CFLAGS='$DEOX_CFLAGS' on $(uname -m)" >&2
	go test -count=1 ./internal/cgen -run '^(TestPadMigration|TestPadAsmAssembles|TestPadsCallsIn)$' -v 2>&1 | tee test-pads-calls.log | grep -E -- '^\s*--- |^(ok|FAIL)\s' || true
	grep -q -E '^ok\s' test-pads-calls.log || failed="$failed internal/cgen"
	driver=$(build_driver)
	for b in c llvm; do
		if [ "$b" = llvm ] && ! command -v clang > /dev/null 2>&1; then
			echo "no clang here: the LLVM backend is not run" >&2
			continue
		fi
		for p in std/runtime std/task; do
			echo "+ $driver test -backend=$b $p" >&2
			"$driver" test -backend="$b" "$p" || failed="$failed $p($b)"
		done
	done
	if [ -n "$failed" ]; then
		echo "failed with the pads' calls:$failed" >&2
		return 1
	fi
}

# The kernels the CPU's features choose, each feature taken away in
# turn (DEOX_CPU, SPEC 4261): a machine has one set of features, so the
# fallbacks run only where a runner happens to lack one (a hosted
# runner with no AVX-512 turned main red on 8 December, TestSimdFirstEdge).
# Three masks, on a runner that has them all (the local ones: avx512f,
# vaes, vpclmulqdq):
#   -avx512                the VAES and VPCLMULQDQ paths at 256 bits,
#                          what a hosted runner without AVX-512 takes;
#   -avx512,-vaes,-vclmul  the AVX2 and AES-NI paths;
#   none                   the portable code.
# Each runs, four at once, the tests of every std package with a @cpu
# function and of the packages of std/crypto and std/fft that import
# one (aesgcmsiv, chacha20, x25519 and the like, which reach a kernel
# through it), and internal/cgen's tests that run kernels;
# std/internal/cpu's own test checks that the mask took (DEOX_CPU=none
# leaves no feature). About a minute and a half a mask, two for none.
#
# CPU_MASKS_PART=kernels runs instead internal/testrun's TestCpuKernels,
# the targeted masks (-aes alone, -clmul alone, -avx2, -bmi2, -adx) the
# three whole-package masks do not reach: the job's second leg.
job_cpu_masks() {
	local driver mask p failed="" pkgs kernels
	echo "this runner has: $(grep -o -w -E 'avx2|avx512f|vaes|vpclmulqdq|aes|pclmulqdq|sha_ni|bmi2|adx' /proc/cpuinfo | sort -u | tr '\n' ' ')" >&2
	if [ "${CPU_MASKS_PART:-masks}" = kernels ]; then
		run_tests cpu-kernels '' ./internal/testrun -run "$cpu_kernels" -timeout 25m
		return
	fi
	driver=$(build_driver)
	kernels=$(git grep -l '@cpu(' -- 'std/*.dx' | xargs -n1 dirname | sort -u)
	pkgs=$({
		echo "$kernels"
		for p in $kernels; do
			grep -rl --include='*.dx' -F "import \"${p#std/}\"" std/crypto std/fft | xargs -r -n1 dirname
		done
	} | sort -u)
	for mask in -avx512 -avx512,-vaes,-vclmul none; do
		echo "== DEOX_CPU=$mask: $(echo "$pkgs" | wc -l) std packages and internal/cgen's CPU tests" >&2
		# The sh -c script is quoted for the child shell, which expands it.
		# shellcheck disable=SC2016
		for p in $(echo "$pkgs" | DEOX_CPU=$mask xargs -P 4 -I{} sh -c '"$1" test "$2" > "test-cpu-masks-$(echo "$2" | tr / _).log" 2>&1 || echo "$2"' sh "$driver" {}); do
			echo "--- $p failed under DEOX_CPU=$mask:" >&2
			cat "test-cpu-masks-$(echo "$p" | tr / _).log" >&2
			failed="$failed $p($mask)"
		done
		# What each test did, the line of a test that ran without a
		# feature included, then whether the package passed.
		if ! DEOX_CPU=$mask go test -count=1 ./internal/cgen -run '^(TestSimdFirst|TestAesKernels|TestAesGcm|TestWideKernels|TestCpu)' -v > test-cpu-masks-go.log 2>&1; then
			failed="$failed internal/cgen($mask)"
		fi
		grep -E '^\s*--- |^(ok|FAIL)\s|no avx512' test-cpu-masks-go.log || true
	done
	if [ -n "$failed" ]; then
		echo "failed with features taken away:$failed" >&2
		return 1
	fi
}

# std/crypto's memcheck_ tests under MemorySanitizer, on the real CPU
# (TestCtMsan, docs/secrets.md): what TestCtValgrind does on Valgrind's,
# which has no VAES or AVX-512. A leak planted in the CTR kernel the
# CPU runs must be reported: ctr512 where it has AVX-512 and VAES,
# ctr256 where it has VAES alone, or where DEOX_CPU=-avx512 takes
# AVX-512 away. On a CPU with every wide feature, both AES-GCM widths
# are checked on every run: TestCtMsan once as the CPU is (512-bit)
# and once under DEOX_CPU=-avx512 (256-bit), and TestAesGcmFrames,
# whose subtests run both. Each must show its PASS lines by name, and
# the job says which widths ran in one line ("AES-GCM widths checked:").
# CT_WIDE_REQUIRED (ci.yml, on the local runners, which run it for a
# push to main and whose CPUs have them) makes a CPU without them a
# failure; elsewhere (GitHub's runners, for a pull request) it is a
# warning, and the one width that CPU runs is checked.
ct_wide='avx512f avx512bw avx512vl vaes vpclmulqdq'
job_ct_msan() {
	local flags f wide=1 out allowed want missing=""
	flags=$(grep -m1 '^flags' /proc/cpuinfo || true)
	for f in $ct_wide; do
		grep -qw "$f" <<< "$flags" || wide=0
	done
	echo "+ the CPU's flags: $(echo "$flags" | tr ' ' '\n' | grep -x -E "$(echo "$ct_wide" | tr ' ' '|')" | tr '\n' ' ')" >&2
	if [ "$wide" = 0 ]; then
		if [ -n "${CT_WIDE_REQUIRED:-}" ]; then
			echo "this runner cannot check the 512-bit kernels: its CPU lacks some of $ct_wide" >&2
			return 1
		fi
		allowed='^TestCtMsan/planted: ctr512 runs only where'
		if grep -qw vaes <<< "$flags"; then
			echo "::warning title=AES-GCM widths::this runner's CPU lacks some of $ct_wide: the 512-bit kernels are not checked here, the 256-bit ones are"
		else
			echo "::warning title=AES-GCM widths::this runner's CPU has no VAES: neither the 512-bit nor the 256-bit kernels are checked here"
			allowed="$allowed|^TestCtMsan/planted256: ctr256 runs only where"
		fi
		DEOX_CT_MSAN=1 run_tests ct-msan "$allowed" ./internal/testrun -run "$ct_msan" -timeout 15m
		return
	fi
	out=$(mktemp -d)
	# shellcheck disable=SC2064 # the directory is known now
	trap "rm -rf '$out'; trap - RETURN" RETURN
	DEOX_CT_MSAN=1 run_tests ct-msan '^TestCtMsan/planted256: ctr256 runs only where' \
		./internal/testrun -run "$ct_msan|^TestAesGcmFrames\$" -timeout 15m 2>&1 | tee "$out/512"
	DEOX_CPU=-avx512 DEOX_CT_MSAN=1 run_tests ct-msan-256 '^TestCtMsan/planted: ctr512 runs only where' \
		./internal/testrun -run "$ct_msan" -timeout 15m 2>&1 | tee "$out/256"
	for want in "512 TestCtMsan/planted" "256 TestCtMsan/planted256"; do
		grep -q -- "--- PASS: ${want#* } " "$out/${want%% *}" || missing="$missing ${want#* }"
	done
	for f in c/fast c/release llvm/fast llvm/release; do
		for want in "DEOX_CPU=" "DEOX_CPU=-avx512"; do
			grep -q -- "--- PASS: TestAesGcmFrames/$f/$want " "$out/512" || missing="$missing TestAesGcmFrames/$f/$want"
		done
	done
	if [ -n "$missing" ]; then
		echo "did not pass, so a width went unchecked:$missing" >&2
		return 1
	fi
	echo "AES-GCM widths checked: 512-bit (TestCtMsan/planted; TestAesGcmFrames .../DEOX_CPU=) and 256-bit (TestCtMsan/planted256 under DEOX_CPU=-avx512; TestAesGcmFrames .../DEOX_CPU=-avx512)"
}

# The sanitizer job's run for a pull request: the std packages it
# changed and their direct dependents (scripts/ci-asan-pr.sh), the
# changed paths listed one a line in $ASAN_PR_FILES.
job_asan_pr() {
	local driver
	driver=$(build_driver)
	scripts/ci-asan-pr.sh "$driver" "${ASAN_PR_FILES:?the changed paths, one a line}"
}

# The standard library's tests under the proven-ops guard (#2473,
# #2496): both backends drop the run-time check of an operation the
# checker proves safe (Info.SafeOps: shifts, / and unsigned %, the
# nonneg conversion), so a hole in a proof is a wrong value, not a
# panic. DEOX_PROVEN_GUARD keeps each such check as a trap of its own,
# counting the ops it passes into DEOX_PROVEN_LOG, a line per test
# process. One backend a run, by the run's number (GITHUB_RUN_NUMBER):
# C on an even one, LLVM on an odd; PROVEN_BACKEND names one. The
# number counts every ci.yml run, a pull request's too, so main's runs
# take both over time rather than in turn. On main and in the merge
# queue, not on a pull request: a regression in the proofs std reaches
# shows at its merge. 489152e20's std counted 29,894,394,802 ops on C
# and 36,772,022,247 on LLVM, 0 fired (rename's run).
job_proven() {
	local driver backend=${PROVEN_BACKEND:-} log out rc=0
	if [ -z "$backend" ]; then
		backend=c
		[ $((${GITHUB_RUN_NUMBER:-0} % 2)) -eq 0 ] || backend=llvm
	fi
	driver=$(build_driver)
	log=${DEOX_PROVEN_LOG:-$(mktemp)}
	: > "$log"
	out=$(mktemp)
	echo "+ DEOX_PROVEN_GUARD=1 DEOX_PROVEN_LOG=$log $driver test -backend=$backend -p 4 std/..." >&2
	DEOX_PROVEN_GUARD=1 DEOX_PROVEN_LOG=$log "$driver" test -backend="$backend" -p 4 std/... 2>&1 | tee "$out" || rc=$?
	proven_check "$out" "$log" "$backend" || rc=1
	rm -f "$out"
	return "$rc"
}

# proven_check OUT LOG BACKEND: the guard's verdict on a run whose output
# is OUT and whose count file is LOG. It fails on a guard that fired
# (a "proven-safe op failed its check" line: a proof that does not
# hold), on a LOG line that is not a decimal (its format changed, and
# the sum would mean nothing), and on a sum of 0: the guard not built
# in, and the run checking nothing. A test process killed by a signal
# writes no line, so a failing run can count short; it fails anyway.
proven_check() {
	local out=$1 log=$2 backend=$3 fires bad sum procs status=0
	fires=$(grep -c 'proven-safe op failed its check' "$out" || true)
	bad=$(grep -cvE '^[0-9]+$' "$log" || true)
	procs=$(grep -c . "$log" || true)
	sum=$(awk '{ s += $1 } END { printf "%.0f", s }' "$log")
	echo "proven ops: $sum passed the guard's checks in $procs test processes ($backend backend); $fires fired"
	[ -z "${GITHUB_STEP_SUMMARY:-}" ] || echo "proven ops ($backend backend): $sum checked in $procs test processes, $fires fired" >> "$GITHUB_STEP_SUMMARY"
	if [ "$fires" -gt 0 ]; then
		echo "::error title=proven-safe ops::$fires proven-safe op(s) failed their check on the $backend backend: a proof the checker made does not hold for a value std's tests reach (the lines above; a wrong value without the guard)"
		status=1
	fi
	if [ "$bad" -gt 0 ]; then
		echo "::error title=proven-safe ops::$bad line(s) of $log are not a count (one decimal a line, a test process each): the guard's log format changed, and this check reads it no more"
		status=1
	fi
	if [ "$procs" -gt 0 ] && [ "$bad" -eq 0 ] && [ "$sum" = 0 ]; then
		echo "::error title=proven-safe ops::the guard counted no proven op in $procs test processes: DEOX_PROVEN_GUARD is not built in, and the job checks nothing"
		status=1
	elif [ "$procs" -eq 0 ]; then
		echo "::error title=proven-safe ops::no test process wrote $log: the guard is not built in, or no test ran"
		status=1
	fi
	return "$status"
}

# The standard library's tests under the address and undefined
# behaviour sanitizers, built by the backend $SANITIZER_BACKEND names
# (c, the default, or llvm: asan-llvm.yml's daily run).
# LeakSanitizer's limits here: deox.c, above dx_lsan_stacks (a lone
# leak can hide; nothing is checked after a panic).
job_sanitizer() {
	local driver backend=${SANITIZER_BACKEND:-c}
	driver=$(build_driver)
	echo "+ DEOX_CFLAGS='-fsanitize=address,undefined' $driver test -backend=$backend -p 4 std/..." >&2
	DEOX_CFLAGS="-fsanitize=address,undefined" "$driver" test -backend="$backend" -p 4 std/...
}

# The packages of the standard library whose tests run tasks, under
# ThreadSanitizer (#455), with each backend: the LLVM backend's IR
# carries the sanitizer's attributes (#501). Every package's tests run
# under both, and the job fails at the end, naming each that failed.
# std/runtime is left out: with_stack_makes_room recurses deeper than
# the sanitizer's shadow call stack holds (64K frames, fixed). What
# OpenSSL does under its own locks is suppressed (scripts/tsan.supp).
# TSAN_PACKAGES names other packages of std instead (ci.yml's tsan-tasks
# job: sync task context).
tsan_packages="sync task context time os os/process os/pty net net/http net/https net/http2 net/http3 net/quic net/websocket net/sse net/wss crypto/tls crypto/mldsa database/sql database/sqlite encoding/json regex peg"
job_sanitize_thread() {
	local driver b p failed=""
	driver=$(build_driver)
	export TSAN_OPTIONS="suppressions=$PWD/scripts/tsan.supp${TSAN_OPTIONS:+ $TSAN_OPTIONS}"
	for b in c llvm; do
		for p in ${TSAN_PACKAGES:-$tsan_packages}; do
			echo "+ DEOX_CFLAGS='-fsanitize=thread -g' $driver test -backend=$b std/$p" >&2
			DEOX_CFLAGS="-fsanitize=thread -g" "$driver" test -backend=$b "std/$p" || failed="$failed std/$p($b)"
		done
	done
	if [ -n "$failed" ]; then
		echo "failed under ThreadSanitizer:$failed" >&2
		return 1
	fi
}

# Every `@fuzz` function of std/crypto fuzzed for FUZZTIME
# (default 2m) after another, as .github/workflows/fuzz.yml runs them on
# a schedule (docs/assurance.md, step 8). The inputs that reach new code
# are kept in $DEOX_CACHE/fuzz, which the workflow keeps between runs;
# an input that fails is written to the package's testdata/fuzz/NAME.
# FUZZ_PACKAGES names other directories instead (std for the whole
# library's). The job goes on
# past a failure and fails at the end, naming each.
job_fuzz() {
	local driver dir name failed=
	driver=$(build_driver)
	local packages="${FUZZ_PACKAGES:-}"
	if [ -z "$packages" ]; then
		packages=std/crypto
	fi
	# The directories under them that hold a `@fuzz` function.
	# shellcheck disable=SC2086 # one word per directory
	packages=$(grep -rl --include='*_test.dx' '^@fuzz' $packages | xargs -n1 dirname | sort -u)
	if [ -z "$packages" ]; then
		echo "no fuzz function under ${FUZZ_PACKAGES:-std/crypto}" >&2
		return 1
	fi
	for dir in $packages; do
		# A `@fuzz` function is declared on the line after its attribute,
		# or on the same line.
		# The names are read on descriptor 3, so that what the loop runs
		# cannot read them from its standard input.
		while read -r name <&3; do
			echo "+ $driver test -fuzz=$name -fuzztime=${FUZZTIME:-2m} $dir" >&2
			if ! "$driver" test -fuzz="$name" -fuzztime="${FUZZTIME:-2m}" "$dir"; then
				failed="$failed $dir:$name"
			fi
		done 3< <(awk '/^@fuzz/ { if ($0 ~ /fn /) { sub(/.*fn /, ""); sub(/\(.*/, ""); print } else { f = 1 } ; next } f && /^fn / { sub(/^fn /, ""); sub(/\(.*/, ""); print; f = 0 }' "$dir"/*_test.dx)
	done
	if [ -n "$failed" ]; then
		echo "fuzzing failed:$failed" >&2
		return 1
	fi
}

# What a system the suite is not run on in full is shown to do (macOS
# and Windows in CI): the driver builds, checks the library and the
# examples, builds and runs hello, runs the library's tests and the
# examples' selftests. Every step runs whatever the one before did.
job_native() {
	local driver status=0 unit
	driver=$(build_driver)
	for unit in std/*/ examples/*.dx examples/hello; do
		"$driver" check "$unit" > /dev/null || {
			echo "deox check $unit failed"
			"$driver" check "$unit" 2>&1 | head -5
			status=1
		}
	done
	if ! "$driver" build -o hello-native examples/hello/hello.dx || [ "$(./hello-native)" != "hello, world" ]; then
		echo "hello does not build, or does not say hello"
		status=1
	fi
	run_tests native "${NATIVE_SKIPS:+$NATIVE_SKIPS|}$skips_sde" ./internal/testrun -timeout 30m || status=1
	scripts/selftests.sh "$driver" 2>&1 | tee selftests.log || status=1
	return $status
}

run_job() {
	case "$1" in
	lint) job_lint ;;
	workflows) job_workflows ;;
	prose) job_prose ;;
	site) job_site ;;
	fast) job_fast ;;
	driver) job_driver ;;
	frontend) job_frontend ;;
	windows-cross) job_windows_cross ;;
	cgen-c) job_cgen_c ;;
	cgen-asan) job_cgen_asan ;;
	cross-targets) job_cross_targets ;;
	wasi) job_wasi ;;
	wasm-pr) job_wasm_pr ;;
	cgen-llvm) job_cgen_llvm ;;
	sdl) job_sdl ;;
	blas) job_blas ;;
	ct-msan) job_ct_msan ;;
	crypto-o2) job_crypto_o2 ;;
	crypto-frames) job_crypto_frames ;;
	secret-scan) job_secret_scan ;;
	cpu-masks) job_cpu_masks ;;
	pads-calls) job_pads_calls ;;
	sanitizer) job_sanitizer ;;
	proven) job_proven ;;
	asan-pr) job_asan_pr ;;
	sanitize-thread) job_sanitize_thread ;;
	fuzz) job_fuzz ;;
	native) job_native ;;
	android) job_android ;;
	android-emulator) job_android_emulator ;;
	android-app) job_android_app ;;
	ios) job_ios ;;
	ios-simulator) job_ios_simulator ;;
	ios-app) job_ios_app ;;
	ios-app-build) job_ios_app_build ;;
	*)
		echo "no job $1; the jobs are: $jobs $other_jobs" >&2
		exit 2
		;;
	esac
}

# dry_run: what ci-quick.sh's lint runs on a change to scripts/. That
# this file ran to here is the first check: a list whose quotes a word
# broke (#1880's apostrophe) runs part of itself as a command, which
# set -e stops at, though bash -n and ShellCheck pass it (unless the
# word it runs is one that succeeds, true or echo). Then every
# top-level assignment is a regular expression grep -E takes (the
# skips, the -run patterns; a word list is one too), and wasm_pr_list
# has its shape: SET SECONDS TEST REASON, SET pr, ui or main.
dry_run() {
	local v status=0 rc
	for v in $(grep -oE '^[a-z_][a-z0-9_]*=' "$0" | tr -d = | sort -u); do
		[ -n "${!v+x}" ] || continue
		rc=0
		grep -qE -- "${!v}" <<< '' 2> /dev/null || rc=$?
		if [ "$rc" -gt 1 ]; then
			echo "scripts/test.sh: $v is not a regular expression grep -E takes" >&2
			status=1
		fi
	done
	if ! awk 'NF && !($1 ~ /^(pr|ui|main)$/ && $2 ~ /^[0-9]+$/ && $3 ~ /^Test[A-Za-z0-9_]+$/ && NF >= 4) { print "scripts/test.sh: wasm_pr_list line not SET SECONDS TEST REASON: " $0 > "/dev/stderr"; bad = 1 } END { exit bad }' <<< "$wasm_pr_list"; then
		status=1
	fi
	return "$status"
}

case "${1:-}" in
quick)
	job_lint
	echo "+ go test -short ./..." >&2
	go test -short ./...
	;;
full)
	failed=
	for j in $jobs; do
		echo "=== $j" >&2
		start=$(date +%s)
		# In a subshell of its own, and not as a condition: a job
		# stops at its first failing step only where `set -e` is in
		# force, which it is not inside an if or beside a ||.
		set +e
		(
			set -e
			run_job "$j"
		)
		status=$?
		set -e
		if [ "$status" -eq 0 ]; then
			echo "--- ok: $j ($(($(date +%s) - start)) s)" >&2
		else
			echo "--- FAIL: $j ($(($(date +%s) - start)) s)" >&2
			failed="$failed $j"
		fi
	done
	if [ -n "$failed" ]; then
		echo "failed:$failed" >&2
		exit 1
	fi
	;;
ci-job)
	[ "$#" -eq 2 ] || usage
	run_job "$2"
	;;
pkg)
	# The packages given, held to the skips of the job that runs each
	# in CI (TEST_STRICT=1): a new t.Skip whose reason that job does not
	# list fails here as it would there. A skip for a tool this desk
	# lacks fails too; the message names the tool, and CI installs it.
	shift
	[ "$#" -ge 1 ] || usage
	pkgs=() flags=()
	for a in "$@"; do
		case "$a" in -*) flags+=("$a") ;; *) [ "${#flags[@]}" -eq 0 ] && pkgs+=("$a") || flags+=("$a") ;; esac
	done
	strict=1
	status=0
	for p in $(go list "${pkgs[@]}"); do
		case "$p" in
		*/cmd/deox) allowed=$skips_driver ;;
		*/internal/cgen) allowed=$skips_cgen ;;
		*/tools/frontend | */tools/frontend/*) allowed= ;;
		*) allowed=$skips_fast ;;
		esac
		run_tests "pkg" "$allowed" "$p" "${flags[@]}" || status=1
	done
	exit "$status"
	;;
check-htdocs)
	check_htdocs
	;;
driver-weights)
	# The driver job's log, after its tests (ci.yml): stale_weights.
	[ "$#" -eq 2 ] || usage
	stale_weights "$2" "$driver_weights" "$driver_timeout"
	;;
dry-run)
	dry_run
	;;
list)
	for j in $jobs $other_jobs; do echo "$j"; done
	;;
*) usage ;;
esac
