package testrun

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestDeviceBuildRuntimeCache: a device's test binary links the runtime
// compiled once for every package tested with the same compiler and
// flags (rtcache.go, #2203), where it used to compile deox.c with each
// package. Linux reaches neither adb nor simctl, so the device path's
// build is run here with this machine's compiler and target, through a
// stand-in cc that logs each compile of deox.c; the binaries it makes
// are hosted test binaries, and run here.
func TestDeviceBuildRuntimeCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in compiler is a shell script")
	}
	real, err := exec.LookPath(target.HostCC(target.OnPath))
	if err != nil {
		t.Skipf("no C compiler: %v", err)
	}
	t.Setenv("DEOX_CACHE", t.TempDir())
	work := t.TempDir()
	log := filepath.Join(work, "runtime-compiles")
	cc := filepath.Join(work, "cc")
	script := "#!/bin/sh\nfor a in \"$@\"; do case $a in */deox.c) echo \"$*\" >> '" + log + "' ;; esac; done\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(cc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	compiles := func() int {
		b, err := os.ReadFile(log)
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}

	// A package with one test, built as runOnDevice builds it.
	build := func(name string, cflags []string) {
		dir := filepath.Join(work, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		src := "@test fn " + name + "_runs() { assert(1 + 1 == 2) }\n"
		if err := os.WriteFile(filepath.Join(dir, name+"_test.dx"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, dir)
		if len(errs) > 0 {
			t.Fatalf("%s: %v", name, errs)
		}
		bin, err := buildForDevice(Options{CC: cc, CFlags: cflags}, info, t.TempDir())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The binary links and runs its test.
		if out, err := exec.Command(bin, "--run", name+"_runs").CombinedOutput(); err != nil {
			t.Fatalf("%s: %s --run: %v\n%s", name, bin, err, out)
		}
	}
	build("first", nil)
	if n := compiles(); n != 1 {
		t.Fatalf("the first package compiled the runtime %d times, want 1", n)
	}
	build("second", nil)
	if n := compiles(); n != 1 {
		t.Errorf("the second package compiled the runtime again: %d compiles of deox.c for both, want 1", n)
	}
	// Other flags are another runtime, compiled once for them.
	build("third", []string{"-DDX_DEVICE_TEST_OTHER_FLAGS"})
	if n := compiles(); n != 2 {
		t.Errorf("other flags: %d compiles of deox.c in all, want 2", n)
	}
	objs, _ := filepath.Glob(filepath.Join(os.Getenv("DEOX_CACHE"), "rt-test", "*.o"))
	if len(objs) != 2 {
		t.Errorf("the cache holds %d runtimes, want 2, one per set of flags: %v", len(objs), objs)
	}
	// No cache to be had: deox.c is compiled with the program, as it
	// was before the cache, and the binary still links and runs. Its
	// own flags, so that no runtime this run remembers is taken.
	notDir := filepath.Join(work, "not-a-directory")
	if err := os.WriteFile(notDir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEOX_CACHE", notDir)
	build("uncached", []string{"-DDX_DEVICE_TEST_NO_CACHE"})
	if n := compiles(); n != 3 {
		t.Errorf("no cache: %d compiles of deox.c in all, want 3", n)
	}
}

// TestDeviceRuntimeKeyByTarget: the cached runtime's key covers the
// target. deox test passes the target's compiler and its --target in
// Options.CFlags (cmd/deox), which the key takes whole with the
// target's own C flags: android's and the simulator's runtimes, or two
// architectures', never share one.
func TestDeviceRuntimeKeyByTarget(t *testing.T) {
	key := func(tg string, cflags ...string) string {
		parsed, err := target.Parse(tg)
		if err != nil {
			t.Fatal(err)
		}
		return target.RuntimeObjectKey("clang", deviceCFlags(Options{Target: parsed, CFlags: cflags}), "h", "rt")
	}
	android := key("android/arm64", "--target=aarch64-linux-android24")
	if again := key("android/arm64", "--target=aarch64-linux-android24"); again != android {
		t.Errorf("the same target and flags gave two keys")
	}
	for name, other := range map[string]string{
		"iossimulator/arm64":   key("iossimulator/arm64", "--target=arm64-apple-ios17.0-simulator"),
		"android/amd64":        key("android/amd64", "--target=x86_64-linux-android24"),
		"android/arm64, -DX=1": key("android/arm64", "--target=aarch64-linux-android24", "-DX=1"),
	} {
		if other == android {
			t.Errorf("%s shares android/arm64's runtime key", name)
		}
	}
}

// hostDevice is a device that is this machine: the binary built as the
// device path builds it, with this machine's compiler, run through a
// logger of its launches.
type hostDevice struct {
	bin, dir, logger string
	most             int // the most bytes of names a launch carries, as adb's
}

func (h *hostDevice) setup(bin, dir string) error { h.bin, h.dir = bin, dir; return nil }

func (h *hostDevice) run(ctx context.Context, test string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, h.logger, append([]string{h.bin}, args...)...)
	cmd.Dir = h.dir
	return cmd.CombinedOutput()
}

func (h *hostDevice) cleanup() {}

func (h *hostDevice) batch() (argv, env []string, most int) {
	return []string{h.logger, h.bin}, append(os.Environ(), "DEOX_TEST_DIR="+h.dir), h.most
}

// TestDeviceBatch: on a device the package's tests run as one batch
// unless DEOX_TEST_BATCH=0 says a process each, or the package keeps a
// process per test (batchRefusal), with the verdicts of a process each
// (#2203). Linux reaches no device: the device path runs here, the
// binary built as for one, through hostDevice.
func TestDeviceBatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launch logger is a shell script")
	}
	cc, err := exec.LookPath(target.HostCC(target.OnPath))
	if err != nil {
		t.Skipf("no C compiler: %v", err)
	}
	log := filepath.Join(t.TempDir(), "launches")
	logger := launchLogger(t, log)[0]
	most := 0
	var keys []string // the last run's batch keys
	run := func(mode string, files map[string]string) (string, []string) {
		t.Helper()
		t.Setenv("DEOX_TEST_BATCH", mode)
		dir := batchFixture(t, files)
		info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, dir)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		bin, err := buildForDevice(Options{CC: cc}, info, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dev := &hostDevice{logger: logger, most: most}
		dev.setup(bin, dir)
		var out strings.Builder
		if _, err := runDeviceTests(Options{CC: cc, Verbose: true}, dev, info, &out); err != nil {
			t.Fatalf("DEOX_TEST_BATCH=%q: %v\n%s", mode, err, out.String())
		}
		got, k := keyedLaunches(t, log)
		keys = k
		return out.String(), got
	}
	plain := map[string]string{"plain_test.dx": `@test fn a_passes() {
    println("from a")
}

@test fn b_panics() {
    panic("b gives up")
}

@test fn c_passes() {
    assert(1 + 1 == 2)
}
`}
	want := map[string]string{"a_passes": "ok", "b_panics": "FAIL", "c_passes": "ok"}
	for _, tc := range []struct {
		mode     string
		launches []string
	}{
		{"", []string{"--list", "--run-batch a_passes b_panics c_passes", "--run-batch c_passes"}},
		{"1", []string{"--list", "--run-batch a_passes b_panics c_passes", "--run-batch c_passes"}},
		{"reverse", []string{"--list", "--run-batch c_passes b_panics a_passes", "--run-batch a_passes"}},
		{"0", []string{"--list", "--run a_passes", "--run b_panics", "--run c_passes"}},
	} {
		report, got := run(tc.mode, plain)
		if strings.Join(got, "\n") != strings.Join(tc.launches, "\n") {
			t.Errorf("DEOX_TEST_BATCH=%q: launches\n%s\nwant\n%s", tc.mode, strings.Join(got, "\n"), strings.Join(tc.launches, "\n"))
		}
		v := verdicts(report)
		for name, w := range want {
			if v[name] != w {
				t.Errorf("DEOX_TEST_BATCH=%q: %s is %q, want %q:\n%s", tc.mode, name, v[name], w, report)
			}
		}
		if !strings.Contains(report, "     panic: b gives up\n") || strings.Contains(report, "the test's process died") {
			t.Errorf("DEOX_TEST_BATCH=%q: the panic, as a process of its own reports it here:\n%s", tc.mode, report)
		}
	}
	// A device that carries few names a launch (adb) runs the batch in
	// runs that fit (values' review of #2209): a_passes and b_panics,
	// 18 bytes, then c_passes.
	most = 20
	if report, got := run("", plain); strings.Join(got, "\n") != "--list\n--run-batch a_passes b_panics\n--run-batch c_passes" || verdicts(report)["c_passes"] != "ok" {
		t.Errorf("at most 20 bytes of names a launch: launches %q:\n%s", got, report)
	}
	most = 0

	// A test that forges its end line fails on a device as alone, where
	// the batch is the default (#2219); in runs that fit adb too.
	for _, m := range []int{0, 40} {
		most = m
		for _, mode := range []string{"", "reverse", "0"} {
			report, _ := run(mode, forgeFixture)
			checkForged(t, fmt.Sprintf("on a device, DEOX_TEST_BATCH=%q, %d bytes of names", mode, m), report, keys)
		}
	}
	most = 0

	// A package that keeps a process per test does so on a device too.
	report, got := run("", map[string]string{"globals_test.dx": `let mut count = 0

@test fn first() {
    count += 1
    assert(count == 1)
}

@test fn second() {
    count += 1
    assert(count == 1)
}
`})
	if v := verdicts(report); v["first"] != "ok" || v["second"] != "ok" || strings.Join(got, "\n") != "--list\n--run first\n--run second" {
		t.Errorf("a package-level let mut on a device: %v, launches %q:\n%s", v, got, report)
	}
}

// TestBatchChunks: chunkNames keeps the names' order and each run's
// names within the bound; adb's command, the names joined to it, stays
// under the 4 KiB that older adb and adbd take, for as many names as
// std/net has (values' review of #2209).
func TestBatchChunks(t *testing.T) {
	for _, tc := range []struct {
		names []string
		most  int
		want  string
	}{
		{[]string{"aa", "bbb", "c"}, 0, "aa bbb c"},
		{[]string{"aa", "bbb", "c"}, 7, "aa bbb|c"},
		{[]string{"aa", "bbb", "c"}, 6, "aa|bbb c"},
		{[]string{"a_long_name", "b"}, 4, "a_long_name|b"},
		{nil, 4, ""},
	} {
		var runs []string
		for _, c := range chunkNames(tc.names, tc.most) {
			runs = append(runs, strings.Join(c, " "))
		}
		if got := strings.Join(runs, "|"); got != tc.want {
			t.Errorf("chunkNames(%q, %d) = %q, want %q", tc.names, tc.most, got, tc.want)
		}
	}
	var names []string
	for i := 0; i < 220; i++ {
		names = append(names, fmt.Sprintf("a_test_name_as_long_as_std_nets_longest_are_on_average_%03d", i))
	}
	a := &adb{adb: "adb", remote: "/data/local/tmp/deox-test-0123456789ab"}
	argv, _, most := a.batch()
	total := 0
	for _, c := range chunkNames(names, most) {
		line := strings.Join(append(append(append([]string{}, argv[2:]...), "--run-batch", strings.Repeat("k", 32)), c...), " ")
		if len(line) > 4096 {
			t.Errorf("an adb shell of %d bytes, over 4 KiB", len(line))
		}
		total += len(c)
	}
	if total != len(names) {
		t.Errorf("%d names in the runs, want %d", total, len(names))
	}
	// The shell adb starts is replaced by the test binary: no process
	// on the device but the binary's own holds the batch's key in its
	// arguments (#2219). The binary then leads adbd's session, which
	// costs nothing since its opens pass O_NOCTTY (#2244): a terminal a
	// test opens is not taken as its controlling one (#2243).
	if !strings.HasSuffix(argv[2], " exec "+a.remote+"/test") {
		t.Errorf("adb's batch command does not exec the binary: %q", argv[2])
	}
}

// adbLikeDevice runs the batch through adb's own command line
// (adb.batch) on this machine, as adbd runs it: in a shell that leads a
// session of its own (launcher, sessionLauncherSrc), the package at
// REMOTE/pkg and the binary at REMOTE/test, the batch's arguments after
// the line as adb joins them.
type adbLikeDevice struct {
	bin, dir, remote, launcher string
}

func (d *adbLikeDevice) setup(bin, dir string) error {
	d.bin, d.dir = bin, dir
	if err := os.Symlink(dir, filepath.Join(d.remote, "pkg")); err != nil {
		return err
	}
	return os.Symlink(bin, filepath.Join(d.remote, "test"))
}

func (d *adbLikeDevice) run(ctx context.Context, test string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, d.bin, args...)
	cmd.Dir = d.dir
	return cmd.CombinedOutput()
}

func (d *adbLikeDevice) cleanup() {}

func (d *adbLikeDevice) batch() (argv, env []string, most int) {
	a := &adb{adb: "adb", remote: d.remote}
	line, _, most := a.batch()
	return []string{d.launcher, "sh", "-c", line[2] + ` "$@"`, "sh"}, nil, most
}

// sessionLauncherSrc is util-linux's setsid -w, which macOS has no
// command for: it runs its arguments in a session of their own, in a
// child, since a group leader cannot call setsid, and exits as the
// command did.
const sessionLauncherSrc = `#include <errno.h>
#include <stdio.h>
#include <sys/wait.h>
#include <unistd.h>

int main(int argc, char **argv) {
	if (argc < 2) return 2;
	pid_t pid = fork();
	if (pid < 0) {
		perror("fork");
		return 127;
	}
	if (pid == 0) {
		if (setsid() < 0) {
			perror("setsid");
			_exit(127);
		}
		execvp(argv[1], argv + 1);
		perror("exec");
		_exit(127);
	}
	int st;
	while (waitpid(pid, &st, 0) < 0) {
		if (errno != EINTR) {
			perror("waitpid");
			return 127;
		}
	}
	if (WIFEXITED(st)) return WEXITSTATUS(st);
	return 128 + WTERMSIG(st);
}
`

// TestBatchSessionLeader: a batch run as adb runs it, in a shell that
// leads its session and execs the binary, passes a test that opens a
// terminal and closes it. The binary leads the session, which the test
// checks, and its open passes O_NOCTTY (#2244), so the terminal does not
// become its controlling one, whose hangup at the close killed the
// batch with the test (main's Android job after #2239, std/os/pty's
// a_master_alone; #2243 took the exec out until #2244). On Linux and
// macOS, whose session and terminal rules are the ones this covers: a
// small C launcher leads the session, as util-linux's setsid(1) did,
// and the test asks getsid(0) == getpid(). With O_NOCTTY taken off
// os.open's path the test fails on Linux, the batch hung up with its
// terminal. On macOS it does not: apple.yml's run 52700898382, on a
// probe branch with DX_NOCTTY 0, passed it, so there it holds the
// session and the pty and does not detect a missing O_NOCTTY (#2299).
// That adbd's shell runs the line so is the Android job's to show.
func TestBatchSessionLeader(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the fixture's session launcher and pty are POSIX's, run on Linux and macOS; a missing O_NOCTTY is detected on Linux only (macOS passed without it, apple run 52700898382)")
	}
	cc, err := exec.LookPath(target.HostCC(target.OnPath))
	if err != nil {
		t.Skipf("no C compiler: %v", err)
	}
	launcher := filepath.Join(t.TempDir(), "launch")
	build := exec.Command(cc, "-x", "c", "-o", launcher, "-")
	build.Stdin = strings.NewReader(sessionLauncherSrc)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the session launcher: %v\n%s", err, out)
	}
	t.Setenv("DEOX_TEST_BATCH", "")
	dir := batchFixture(t, map[string]string{"tty_test.dx": `import "ffi"
import "io"
import "os"
import "os/pty"
import "os/term"

extern "c" fn getsid(pid: ffi.c_int) -> ffi.c_int
extern "c" fn getpid() -> ffi.c_int

// The batch's binary leads its session, as an exec'd adb shell's does.
@test fn a_leads_its_session() {
    unsafe { assert(getsid(0) == getpid(), "the batch leads its session") }
}

@test fn a_opens_a_terminal() -> Result[(), io.Error] {
    let m = pty.open()?
    let tty = os.open(m.slave_name())?
    assert(term.is_terminal(tty), "the slave is a terminal")
    return Ok
}

@test fn b_after() {
    assert(1 + 1 == 2)
}
`})
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, dir)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	bin, err := buildForDevice(Options{CC: cc}, info, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dev := &adbLikeDevice{remote: t.TempDir(), launcher: launcher}
	if err := dev.setup(bin, dir); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if _, err := runDeviceTests(Options{CC: cc}, dev, info, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if v := verdicts(out.String()); v["a_leads_its_session"] != "ok" || v["a_opens_a_terminal"] != "ok" || v["b_after"] != "ok" {
		t.Errorf("a terminal opened and closed in a batch adb runs: %v\n%s", v, out.String())
	}
}

// TestRuntimeCacheBehindTheShim: the runtime the device runner and the
// hosted runner cache (rtcache.go) is kept by the compiler the xcrun
// shim runs, not by the shim, which stays the same file when another
// Xcode is selected or Xcode is upgraded (#2205). Through a stand-in
// xcrun that runs one of two copies of this machine's compiler: a
// package built twice compiles the runtime once, and again once the
// shim runs the other copy, as after xcode-select.
func TestRuntimeCacheBehindTheShim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in shim is a shell script")
	}
	real, err := exec.LookPath(target.HostCC(target.OnPath))
	if err != nil {
		t.Skipf("no C compiler: %v", err)
	}
	t.Cleanup(target.ForgetCCIdentities)
	t.Setenv("DEOX_CACHE", t.TempDir())
	work := t.TempDir()
	log := filepath.Join(work, "runtime-compiles")
	// Two copies of the compiler, two files: what two Xcodes' clangs are.
	// The test chooses between them by $DEVELOPER_DIR, a made-up path that
	// only its stand-in xcrun reads: the real compiler runs with the
	// $DEVELOPER_DIR the test was started with. On a Mac the host's cc is
	// /usr/bin/cc, itself a shim of the real xcrun, which refuses a
	// developer directory that is not there (main's apple run
	// 52570063541, after #2212).
	restore := "unset DEVELOPER_DIR\n"
	if dev, ok := os.LookupEnv("DEVELOPER_DIR"); ok {
		restore = "DEVELOPER_DIR='" + dev + "'\nexport DEVELOPER_DIR\n"
	}
	var clangs []string
	for _, name := range []string{"clang16", "clang17"} {
		p := filepath.Join(work, name)
		script := "#!/bin/sh\nfor a in \"$@\"; do case $a in */deox.c) echo \"" + name + " $*\" >> '" + log + "' ;; esac; done\n" + restore + "exec '" + real + "' \"$@\"\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		clangs = append(clangs, p)
	}
	to := filepath.Join(work, "to")
	xcrun := filepath.Join(work, "xcrun")
	shim := "#!/bin/sh\nPATH=/usr/bin:/bin\nif [ \"$1\" = --find ]; then cat '" + to + "'; exit; fi\n" +
		"while [ \"$1\" = --sdk ]; do shift 2; done\nshift\nexec \"$(cat '" + to + "')\" \"$@\"\n"
	if err := os.WriteFile(xcrun, []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	// Each clang its own Xcode, chosen by $DEVELOPER_DIR as xcrun reads
	// it: the shim's answer is kept in the cache by that choice.
	point := func(c string) {
		if err := os.WriteFile(to, []byte(c+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DEVELOPER_DIR", filepath.Join(work, filepath.Base(c)+".app"))
		target.ForgetCCIdentities() // a new process, as each run is
	}
	compiles := func() int {
		b, err := os.ReadFile(log)
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}
	dir := filepath.Join(work, "pkg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p_test.dx"), []byte("@test fn runs() { assert(1 + 1 == 2) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, dir)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	// The device runner's build, as deox test -target iossimulator
	// gives it the shim: xcrun, then --sdk and clang before the flags.
	opts := Options{CC: xcrun, CFlags: []string{"--sdk", "iphonesimulator", "clang"}}
	device := func() {
		bin, err := buildForDevice(opts, info, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "--run", "runs").CombinedOutput(); err != nil {
			t.Fatalf("%s --run: %v\n%s", bin, err, out)
		}
	}
	point(clangs[0])
	device()
	device()
	if n := compiles(); n != 1 {
		t.Fatalf("two packages through one shim and one clang compiled the runtime %d times, want 1", n)
	}
	point(clangs[1])
	device()
	if n := compiles(); n != 2 {
		t.Errorf("the shim running another clang: %d compiles of the runtime in all, want 2 (the old clang's object was linked)", n)
	}

	// The hosted runner's cache, the same function under the hosted
	// link's flags: the shim's cc on macOS runs xcrun the same way.
	h, rt := "/* h */\n", "int dx_rt_probe(void) { return 1; }\n"
	src := t.TempDir()
	for name, text := range map[string]string{"deox.h": h, "deox.c": rt} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hosted := []string{"--sdk", "macosx", "clang", "-std=gnu11", "-O1"}
	point(clangs[0])
	a, err := runtimeObjectErr(xcrun, hosted, src, h, rt, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	point(clangs[1])
	b, err := runtimeObjectErr(xcrun, hosted, src, h, rt, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Errorf("the hosted runner's runtime through the shim is one object for two clangs: %s", a)
	}
}
