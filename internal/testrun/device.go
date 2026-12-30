package testrun

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// The tests of a phone's target (docs/mobile.md) are built on this
// machine with the target's compiler (Options.CC, Options.CFlags
// carrying --target) and each runs in a process of its own on a device
// or a simulator: android through adb, as Go's go_android_exec does,
// iossimulator through `xcrun simctl spawn`.

// device runs a test binary somewhere else.
type device interface {
	// setup readies the binary and the package's directory there.
	setup(bin, dir string) error
	// run runs the binary with args, with a $TMPDIR of the test's own.
	run(ctx context.Context, test string, args ...string) ([]byte, error)
	// cleanup removes what setup made.
	cleanup()
	// batch is the command, and its environment, that runs the
	// binary's --run-batch KEY NAME... there, its arguments after these,
	// each test with a $TMPDIR of its own (DEOX_TEST_TMPBASE); and the
	// most bytes of names one launch may carry, 0 for no bound.
	batch() (argv, env []string, most int)
}

// runOnDevice builds the package's tests for opts.Target and runs them
// on the device that target's runner reaches.
func runOnDevice(opts Options, dir string, info *checker.Info, out io.Writer) (*Result, error) {
	if len(info.Tests) == 0 {
		fmt.Fprintf(out, "no tests in %s\n", dir)
		return &Result{}, nil
	}
	if (opts.Backend != "" && opts.Backend != "c") || opts.Cover || opts.Bench || opts.simulated() {
		return nil, fmt.Errorf("tests for %s are built by the C backend, without -cover, -bench or -sched", opts.Target)
	}
	var dev device
	switch opts.Target.Resolve().OS {
	case "android":
		a, err := newADB(opts)
		if err != nil {
			return nil, err
		}
		dev = a
	case "iossimulator":
		dev = &simulator{}
	default:
		return nil, fmt.Errorf("the tests for %s run on a device, which deox does not reach yet; build them for the simulator, -target iossimulator/%s", opts.Target, opts.Target.Resolve().Arch)
	}
	tmp, err := os.MkdirTemp("", "deox-devicetest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	bin, err := buildForDevice(opts, info, tmp)
	if err != nil {
		return nil, err
	}
	abs, _ := filepath.Abs(dir)
	if err := dev.setup(bin, abs); err != nil {
		return nil, err
	}
	defer dev.cleanup()
	return runDeviceTests(opts, dev, info, out)
}

// runDeviceTests lists the tests on dev and runs them there: in one
// process, a batch (batch.go), unless DEOX_TEST_BATCH=0 or the package
// keeps a process per test (batchRefusal); each in a process of its
// own then. A launch costs the simulator half a second, more than most
// tests (#2203).
func runDeviceTests(opts Options, dev device, info *checker.Info, out io.Writer) (*Result, error) {
	bg := context.Background()
	list, err := dev.run(bg, "", "--list")
	if err != nil {
		return nil, fmt.Errorf("listing tests: %v\n%s", err, list)
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	res := &Result{}
	names := strings.Fields(string(list))
	on, reverse, err := testBatch(true)
	if err != nil {
		return nil, err
	}
	if on && len(names) > 0 && batchRefusal(opts, info) == "" {
		res.Names = append(res.Names, names...)
		run := append([]string(nil), names...)
		if reverse {
			for i, j := 0, len(run)-1; i < j; i, j = i+1, j-1 {
				run[i], run[j] = run[j], run[i]
			}
		}
		argv, env, most := dev.batch()
		var results []batchResult
		for _, chunk := range chunkNames(run, most) {
			results = append(results, runBatch(argv, "", env, chunk, timeout)...)
		}
		for i := range results {
			// As a process of its own says here: adb's line ends made
			// plain, and no line on how the process died.
			results[i].output = bytes.ReplaceAll(results[i].output, []byte("\r\n"), []byte("\n"))
			results[i].died = ""
		}
		reportBatch(results, timeout, opts.Verbose, res, out)
		names = nil
	}
	for _, name := range names {
		res.Names = append(res.Names, name)
		start := time.Now()
		ctx, cancel := context.WithTimeout(bg, timeout)
		output, runErr := dev.run(ctx, name, "--run", name)
		cancel()
		elapsed := time.Since(start).Round(time.Millisecond)
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (timed out after %s)\n", name, timeout)
		case runErr != nil:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (%s)\n", name, elapsed)
		default:
			res.Passed++
			fmt.Fprintf(out, "ok   %s (%s)\n", name, elapsed)
		}
		if runErr != nil || opts.Verbose {
			for _, line := range strings.Split(strings.TrimRight(string(bytes.ReplaceAll(output, []byte("\r\n"), []byte("\n"))), "\n"), "\n") {
				if line != "" {
					fmt.Fprintf(out, "     %s\n", line)
				}
			}
		}
	}
	if res.Failed > 0 {
		fmt.Fprintf(out, "FAIL: %d passed, %d failed\n", res.Passed, res.Failed)
	} else {
		fmt.Fprintf(out, "ok: %d passed\n", res.Passed)
	}
	return res, nil
}

// deviceCFlags are the C flags a device's test binary is compiled with,
// its runtime too: opts.CFlags carry the target's compiler and its
// --target, so the runtime cached for one target is never another's.
func deviceCFlags(opts Options) []string {
	args := append(append([]string{}, opts.CFlags...), "-std=gnu11", "-O1", "-fno-omit-frame-pointer", "-DDX_FRAME_POINTERS")
	args = append(args, opts.Target.ThreadFlags()...)
	args = append(args, opts.Target.CFlags()...)
	return append(args, "-Wno-unused", "-Wno-parentheses-equality")
}

// buildForDevice compiles the package's test binary for opts.Target in
// tmp and returns its path. The runtime is the one compiled for every
// package tested with these flags, from the cache the hosted runner
// keeps (rtcache.go, #2203); its source when it cannot be cached.
func buildForDevice(opts Options, info *checker.Info, tmp string) (string, error) {
	c, err := cgen.GenerateTests(info)
	if err != nil {
		return "", err
	}
	h, rt := cgen.Runtime()
	for name, content := range map[string]string{"deox.h": h, "deox.c": rt, "prog.c": c} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
			return "", err
		}
	}
	bin := filepath.Join(tmp, "test")
	args := deviceCFlags(opts)
	// A program with inline assembly is compiled on its own, with the
	// dialect of its templates, which the runtime is not in
	// (cgen.AsmFlags).
	prog := filepath.Join(tmp, "prog.c")
	if flags := cgen.AsmFlags(opts.Target, c); len(flags) > 0 {
		obj := filepath.Join(tmp, "prog.o")
		cargs := append(append(append([]string{}, args...), flags...), "-c", "-I", tmp, "-o", obj, prog)
		if ccOut, err := exec.Command(opts.CC, cargs...).CombinedOutput(); err != nil {
			return "", fmt.Errorf("C compilation failed:\n%s", ccOut)
		}
		prog = obj
	}
	runtime := runtimeObject(opts.CC, args, tmp, h, rt)
	if runtime == "" {
		runtime = filepath.Join(tmp, "deox.c")
	}
	args = append(args, "-o", bin, prog, runtime, "-I", tmp, "-lm")
	// The link lines as a build links them: a framework: line is
	// -framework, not a library of that name.
	var libs []string
	for _, l := range cgen.Links(info) {
		if l != "m" {
			libs = append(libs, l)
		}
	}
	pkgCFlags, linkArgs, err := target.LinkFlags(libs)
	if err != nil {
		return "", err
	}
	args = append(args, pkgCFlags...)
	args = append(args, linkArgs...)
	args = append(args, opts.Target.LDFlags()...)
	if ccOut, err := exec.Command(opts.CC, args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("C compilation failed:\n%s", ccOut)
	}
	return bin, nil
}

// adb is an Android device or emulator: the binary and the package's
// directory are pushed under /data/local/tmp, each test runs in that
// copy of the directory, and the copy is removed after.
type adb struct {
	adb, remote string
}

func newADB(opts Options) (*adb, error) {
	path := os.Getenv("DEOX_ADB")
	if path == "" {
		path = "adb"
		if home := os.Getenv("ANDROID_HOME"); home != "" {
			if p := filepath.Join(home, "platform-tools", "adb"); fileExists(p) {
				path = p
			}
		}
	}
	if _, err := exec.LookPath(path); err != nil {
		return nil, fmt.Errorf("the tests for %s run through adb, on a device or an emulator, and there is no adb (set $DEOX_ADB, or $ANDROID_HOME to the SDK that has platform-tools): %v", opts.Target, err)
	}
	var id [6]byte
	rand.Read(id[:])
	return &adb{adb: path, remote: "/data/local/tmp/deox-test-" + hex.EncodeToString(id[:])}, nil
}

func (a *adb) shell(ctx context.Context, cmd string) ([]byte, error) {
	return exec.CommandContext(ctx, a.adb, "shell", cmd).CombinedOutput()
}

func (a *adb) setup(bin, dir string) error {
	if msg, err := a.shell(context.Background(), "mkdir -p "+a.remote+"/tmp"); err != nil {
		return fmt.Errorf("adb shell: %v\n%s", err, msg)
	}
	for _, push := range [][2]string{{bin, a.remote + "/test"}, {dir, a.remote + "/pkg"}} {
		if msg, err := exec.Command(a.adb, "push", push[0], push[1]).CombinedOutput(); err != nil {
			return fmt.Errorf("adb push %s: %v\n%s", push[0], err, msg)
		}
	}
	return nil
}

func (a *adb) run(ctx context.Context, test string, args ...string) ([]byte, error) {
	scratch := a.remote + "/tmp/" + test
	return a.shell(ctx, fmt.Sprintf("mkdir -p %s && cd %s/pkg && TMPDIR=%s %s/test %s", scratch, a.remote, scratch, a.remote, strings.Join(args, " ")))
}

func (a *adb) cleanup() { a.shell(context.Background(), "rm -rf "+a.remote) }

// adbNames is the most bytes of test names one adb shell carries: adb
// joins its arguments into one service request, which older adb and
// adbd versions cap at 4 KiB, the command before the names included
// (values' review of #2209; std/net's names alone are 14,796 bytes).
const adbNames = 3000

// batch is adb shell with the command line run: its arguments, the
// batch's, are joined to it by adb. The shell execs the binary, so that
// no process on the device but the binary holds the batch's key in its
// arguments, where a test could read them (#2219). The binary then
// leads the session adbd gave the shell; its opens pass O_NOCTTY
// (#2244), so a terminal a test opens does not become its controlling
// one, whose hangup at the close killed the batch before (std/os/pty's
// a_master_alone on main's Android job, #2243).
func (a *adb) batch() (argv, env []string, most int) {
	return []string{a.adb, "shell", fmt.Sprintf("mkdir -p %s/tmp/batch && cd %s/pkg && TMPDIR=%s/tmp/batch DEOX_TEST_TMPBASE=%s/tmp exec %s/test", a.remote, a.remote, a.remote, a.remote, a.remote)}, nil, adbNames
}

// simulator is the booted iOS simulator, which sees this machine's
// files: the binary runs where it was built, told the package's
// directory by $DEOX_TEST_DIR (simctl starts it elsewhere), with a
// scratch $TMPDIR of its own. simctl passes the variables it is given
// with SIMCTL_CHILD_ before their names. simctl and the device it
// spawns on are found once a process (simctlOnce).
type simulator struct {
	bin, dir, tmp  string
	simctl, device string
}

// simctlFound is simctl's path and the device a spawn names, found once
// a process: a launch of xcrun to find simctl and one of simctl to see
// that a simulator is booted, which every package paid before (#2203).
// $DEOX_SIMCTL and $DEOX_SIMULATOR give them from a run that found
// them itself, as scripts/test.sh's ios-simulator job does once for all
// its packages: simctl's path, from xcrun --find simctl, and the UDID
// of a booted simulator, which is then not asked again, so one shut
// down under the run is simctl's own error at the spawn.
type simctlFound struct {
	path, device string
	err          error
}

var (
	simctlMu   sync.Mutex
	simctlDone bool
	simctlRes  simctlFound
)

// simctlOnce finds simctl and the device, once a process.
func simctlOnce() simctlFound {
	simctlMu.Lock()
	defer simctlMu.Unlock()
	if simctlDone {
		return simctlRes
	}
	simctlDone = true
	r := simctlFound{path: os.Getenv("DEOX_SIMCTL"), device: os.Getenv("DEOX_SIMULATOR")}
	if r.path == "" {
		out, err := exec.Command("xcrun", "--find", "simctl").Output()
		r.path = strings.TrimSpace(string(out))
		if err != nil || r.path == "" {
			r.err = fmt.Errorf("the tests for iossimulator run through simctl, which xcrun --find simctl does not find: install Xcode and select it with xcode-select")
			simctlRes = r
			return r
		}
	}
	if r.device == "" {
		booted, err := exec.Command(r.path, "list", "devices", "booted").Output()
		if err != nil || !strings.Contains(string(booted), "(Booted)") {
			r.err = fmt.Errorf("the tests for iossimulator run in a booted simulator, and none is: boot one with `xcrun simctl boot NAME` (`xcrun simctl list devices available` names them) or open Simulator.app")
		}
		r.device = "booted"
	}
	simctlRes = r
	return r
}

// forgetSimctl makes the next simctlOnce look again, for a test.
func forgetSimctl() {
	simctlMu.Lock()
	simctlDone = false
	simctlMu.Unlock()
}

func (s *simulator) setup(bin, dir string) error {
	found := simctlOnce()
	if found.err != nil {
		return found.err
	}
	tmp, err := os.MkdirTemp("", "deox-simtest-")
	if err != nil {
		return err
	}
	s.bin, s.dir, s.tmp = bin, dir, tmp
	s.simctl, s.device = found.path, found.device
	return nil
}

func (s *simulator) run(ctx context.Context, test string, args ...string) ([]byte, error) {
	scratch := filepath.Join(s.tmp, test)
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, s.simctl, append([]string{"spawn", s.device, s.bin}, args...)...)
	cmd.Env = append(os.Environ(), "SIMCTL_CHILD_DEOX_TEST_DIR="+s.dir, "SIMCTL_CHILD_TMPDIR="+scratch)
	return cmd.CombinedOutput()
}

func (s *simulator) cleanup() { os.RemoveAll(s.tmp) }

// batch is simctl spawn, with the package's directory and the base of
// each test's TMPDIR passed through as SIMCTL_CHILD_ variables.
// The names are arguments of simctl and then of the binary, in a
// process's argument space (ARG_MAX, 1 MiB on macOS), and std's most
// for one package is 15 KB: no bound is needed.
func (s *simulator) batch() (argv, env []string, most int) {
	return []string{s.simctl, "spawn", s.device, s.bin}, append(os.Environ(), "SIMCTL_CHILD_DEOX_TEST_DIR="+s.dir, "SIMCTL_CHILD_TMPDIR="+s.tmp, "SIMCTL_CHILD_DEOX_TEST_TMPBASE="+s.tmp), 0
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
