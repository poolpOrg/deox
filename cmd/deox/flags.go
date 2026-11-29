package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/testrun"
)

// buildFlags are the flags of the commands that read a package: check,
// emit, build and test. Each command takes the ones the command table
// lists for it (help.go), in any order, before its PATH.
type buildFlags struct {
	backend   string
	target    target.Target
	targetSet bool // -target was given, or the environment names one
	sysroot   string

	out      string // build -o
	debug    bool   // build -g
	trimPath bool   // build -trimpath
	profile  bool   // build -profile
	noHarden bool   // build -hardening=off
	sandbox  bool   // build -sandbox
	gui      bool   // build -gui
	cpu      string // build -cpu: an x86-64 level, or "" for the baseline
	// buildmode is build -buildmode: "exe", or "c-archive" or
	// "c-shared" for a static or shared library C calls
	// (docs/mobile.md).
	buildmode string

	cov *coverFlags // build and test

	// mode is "fast" (-fast) or "release" (-O, -release), "" for the
	// command's own (buildMode).
	mode string

	verbose bool // test -v
	bench   bool // test -bench
	jobs    int  // test -p; 0 is the default

	fuzz     string        // test -fuzz=NAME: the @fuzz function to fuzz
	fuzzTime time.Duration // test -fuzztime=D; 0 is until it fails or is stopped

	effects bool // test -effects: the sanitizer of the declared effects (docs/effects.md)

	ct     bool          // test -ct: time the @ct_test functions
	ctTime time.Duration // test -cttime=D; 0 is the runner's 10s

	cjobs int // build -j: how many compilers at once; 0 is the default

	// sched is test -sched=seed:N or -sched=seeds:K, as written, and
	// schedSeeds the seeds it names (docs/simulation.md).
	sched      string
	schedSeeds []uint64
}

// parseBuildFlags reads the flags at the head of rest into f and
// returns what follows them, the PATH. A flag is recognised wherever it
// stands among the others: the order they are written in changes
// nothing. One that is not the command's ends the flags, and the caller
// then finds it where a PATH was wanted.
func parseBuildFlags(cmd string, rest []string, f *buildFlags) ([]string, error) {
	build, test := cmd == "build", cmd == "test"
	setMode := func(m, flag string) error {
		if f.mode != "" && f.mode != m {
			return fmt.Errorf("%s asks for a %s build and an earlier flag for a %s one; give one of -fast and -O", flag, m, f.mode)
		}
		f.mode = m
		return nil
	}
	for len(rest) > 0 {
		if v, n, ok := flagValue(rest, "-backend"); ok {
			f.backend = v
			rest = rest[n:]
		} else if v, n, ok := flagValue(rest, "-target"); ok {
			t, err := target.Parse(v)
			if err != nil {
				return rest, err
			}
			f.target, f.targetSet = t, true
			rest = rest[n:]
		} else if v, n, ok := flagValue(rest, "-sysroot"); ok {
			f.sysroot = v
			rest = rest[n:]
		} else if build && rest[0] == "-g" {
			f.debug = true
			rest = rest[1:]
		} else if build && rest[0] == "-trimpath" {
			f.trimPath = true
			rest = rest[1:]
		} else if build && rest[0] == "-gui" {
			f.gui = true
			rest = rest[1:]
		} else if build && (rest[0] == "-profile" || rest[0] == "-pg") {
			f.profile = true
			rest = rest[1:]
		} else if v, n, ok := flagValue(rest, "-o"); build && ok {
			if f.out != "" {
				return rest, fmt.Errorf("-o is given twice: %s and %s", f.out, v)
			}
			f.out = v
			rest = rest[n:]
		} else if build && rest[0] == "-sandbox" {
			f.sandbox = true
			rest = rest[1:]
		} else if v, n, ok := flagValue(rest, "-hardening"); build && ok {
			if v != "off" && v != "on" {
				return rest, fmt.Errorf("-hardening takes off, to build without the default exploit mitigations (docs/hardening.md), or on; got %q", v)
			}
			f.noHarden = v == "off"
			rest = rest[n:]
		} else if v, n, ok := flagValue(rest, "-cpu"); build && ok {
			if !target.CPULevel(v) {
				return rest, fmt.Errorf("-cpu takes an x86-64 level a program may assume, x86-64-v2, x86-64-v3 or x86-64-v4 (docs/simd.md); got %q", v)
			}
			f.cpu = v
			rest = rest[n:]
		} else if v, n, ok := flagValue(rest, "-buildmode"); build && ok {
			switch v {
			case "exe", "c-archive", "c-shared":
			default:
				return rest, fmt.Errorf("unknown -buildmode %q; use exe (a program), c-archive (a static library C calls) or c-shared (a shared one)", v)
			}
			f.buildmode = v
			rest = rest[n:]
		} else if v, n, ok := flagValue(rest, "-j"); build && ok {
			j, err := strconv.Atoi(v)
			if err != nil || j < 1 {
				return rest, fmt.Errorf("-j takes the number of C units to compile at once, 1 or more; got %q", v)
			}
			f.cjobs = j
			rest = rest[n:]
		} else if v, n, ok := flagValue(rest, "-p"); test && ok {
			// How many packages of a tree are tested at once.
			jobs, err := strconv.Atoi(v)
			if err != nil || jobs < 1 {
				return rest, fmt.Errorf("-p takes the number of packages to test at once, 1 or more; got %q", v)
			}
			f.jobs = jobs
			rest = rest[n:]
		} else if test && rest[0] == "-v" {
			f.verbose = true
			rest = rest[1:]
		} else if test && rest[0] == "-bench" {
			f.bench = true
			rest = rest[1:]
		} else if v, n, ok := flagValue(rest, "-fuzz"); test && ok {
			if v == "" {
				return rest, fmt.Errorf("-fuzz takes the name of a @fuzz function: -fuzz=NAME")
			}
			f.fuzz = v
			rest = rest[n:]
		} else if test && rest[0] == "-ct" {
			f.ct = true
			rest = rest[1:]
		} else if test && rest[0] == "-effects" {
			f.effects = true
			rest = rest[1:]
		} else if v, n, ok := flagValue(rest, "-cttime"); test && ok {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return rest, fmt.Errorf("-cttime takes a duration, as 10s or 1m; got %q", v)
			}
			f.ctTime = d
			rest = rest[n:]
		} else if v, n, ok := flagValue(rest, "-fuzztime"); test && ok {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return rest, fmt.Errorf("-fuzztime takes a duration, as 30s or 5m; got %q", v)
			}
			f.fuzzTime = d
			rest = rest[n:]
		} else if v, n, ok := flagValue(rest, "-sched"); test && ok {
			seeds, err := testrun.ParseSched(v)
			if err != nil {
				return rest, err
			}
			f.sched, f.schedSeeds = v, seeds
			rest = rest[n:]
		} else if (build || test) && rest[0] == "-fast" {
			if err := setMode("fast", rest[0]); err != nil {
				return rest, err
			}
			rest = rest[1:]
		} else if (build || test) && (rest[0] == "-O" || rest[0] == "-release") {
			if err := setMode("release", rest[0]); err != nil {
				return rest, err
			}
			rest = rest[1:]
		} else if c, n, err := f.cov.parse(rest); (build || test) && (n > 0 || err != nil) {
			if err != nil {
				return rest, err
			}
			f.cov = c
			rest = rest[n:]
		} else {
			break
		}
	}
	if f.backend != "c" && f.backend != "llvm" {
		return rest, fmt.Errorf("unknown backend %q; use c or llvm", f.backend)
	}
	return rest, nil
}
