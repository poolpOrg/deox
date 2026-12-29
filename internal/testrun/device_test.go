package testrun

import (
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
