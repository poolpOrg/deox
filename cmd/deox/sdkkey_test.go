package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestSDKRootRebuilds: the SDK a compile reads the system's headers from
// is chosen by $SDKROOT, not by the compiler's file or the flags, so a
// build with another SDK must compile again where the cache holds
// objects of the SDK before (#2426: the key held neither, and a build
// after an Xcode or SDK change could link objects of the old headers).
// The compiler is a stand-in that reads a header of the SDK $SDKROOT
// names, as clang reads its system headers there, and runs cc: two SDKs,
// their headers returning 1 and 2, give programs printing 1 and 2, and
// a build again with an SDK already built takes the cache's objects;
// deox run, whose script cache keys the variables a build reads, runs
// the program of the SDK it is given.
func TestSDKRootRebuilds(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in compiler is a shell script")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skipf("no %s", "cc")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	pkg := filepath.Join(root, "prog")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "main.dx"), []byte(headerProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	sdk := func(name, version string, v int) string {
		dir := filepath.Join(root, name)
		inc := filepath.Join(dir, "usr", "include")
		if err := os.MkdirAll(inc, 0o755); err != nil {
			t.Fatal(err)
		}
		writeHeader(t, filepath.Join(inc, "deox_sdk.h"), v)
		if err := os.WriteFile(filepath.Join(dir, "SDKSettings.json"), []byte(`{"CanonicalName":"macosx","Version":"`+version+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	a, b := sdk("MacOSX15.2.sdk", "15.2", 1), sdk("MacOSX15.4.sdk", "15.4", 2)
	// The stand-in: each compile (-c) logged, the SDK's header included,
	// $SDKROOT taken from cc, which on macOS would read it again.
	log := filepath.Join(root, "compiles")
	cc := filepath.Join(root, "cc-sdk")
	script := "#!/bin/sh\nsdk=\"$SDKROOT\"\nunset SDKROOT\n" +
		"case \" $* \" in *\" -c \"*) echo c >> '" + log + "';; esac\n" +
		"if [ -n \"$sdk\" ]; then exec cc -include \"$sdk/usr/include/deox_sdk.h\" \"$@\"; fi\n" +
		"exec cc \"$@\"\n"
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
	settle()
	bin := filepath.Join(root, "prog.bin")
	env := func(sdkroot string) []string {
		return append(os.Environ(), "CC="+cc, "SDKROOT="+sdkroot, "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS=")
	}
	build := func(sdkroot string, want string) {
		t.Helper()
		cmd := exec.Command(driver(t), "build", "-backend=c", "-o", bin, pkg)
		cmd.Dir = root
		cmd.Env = env(sdkroot)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build with SDKROOT=%s: %v\n%s", sdkroot, err, out)
		}
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil || string(out) != want+"\n" {
			t.Errorf("with SDKROOT=%s the program printed %q (%v), want %q: the cache gave objects of the SDK before", filepath.Base(sdkroot), out, err, want)
		}
	}
	build(a, "1")
	afterA := compiles()
	build(b, "2")
	afterB := compiles()
	if afterB == afterA {
		t.Errorf("a build with another SDK compiled nothing")
	}
	build(b, "2")
	if again := compiles(); again != afterB {
		t.Errorf("a build again with the same SDK compiled %d times, want 0: the SDK in the key is not the same from one build to the next", again-afterB)
	}
	build(a, "1")
	// deox run: its script cache, keyed by the variables a build reads,
	// $SDKROOT among them, runs the program of the SDK named, not the
	// one it recorded first (syntax's review of #2458).
	for _, c := range []struct{ sdk, want string }{{a, "1"}, {b, "2"}, {a, "1"}, {b, "2"}} {
		cmd := exec.Command(driver(t), "run", "-backend=c", filepath.Join(pkg, "main.dx"))
		cmd.Dir = root
		cmd.Env = env(c.sdk)
		out, err := cmd.CombinedOutput()
		if err != nil || string(out) != c.want+"\n" {
			t.Errorf("deox run with SDKROOT=%s printed %q (%v), want %q: the script cache ran the program of another SDK", filepath.Base(c.sdk), out, err, c.want)
		}
	}
}
