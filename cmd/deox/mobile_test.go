package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// mobileExample is examples/mobile: not a program but the library under
// its two apps, examples/mobile/greet (docs/mobile.md, step 6), which a
// test that builds every example for a target builds as a library.
const mobileExample = "mobile"

// mobileLibrary is the package examples/mobile's apps link.
func mobileLibrary(t *testing.T) string {
	t.Helper()
	pkg, err := filepath.Abs("../../examples/mobile/greet")
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

// TestMobileLibrary builds examples/mobile/greet as a static library
// under both backends and has testdata/mobile/host.c call it as the
// apps do: the C exports as Swift calls them, a greeting longer than
// the buffer given included, and on Linux the JNI exports as Android's
// runtime calls them, with a JNIEnv of the host's whose functions count
// the calls made on another thread than the native method's, from the
// main thread and from one of the host's. The apps themselves are built
// and tested by the android-app and ios-app jobs of scripts/test.sh.
func TestMobileLibrary(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the apps' library is built for Android and iOS, and the host here for Linux and macOS")
	}
	want := "add=5 sum=4950\nhello=12 hello, Swift\nhello=12 hello, world\nshort=12\n"
	if runtime.GOOS == "linux" {
		want += "jni add=5 sum=4950\njni hello=hello, Kotlin\njni hello=hello, Kotlin\njni wrong thread=0 released=2\n"
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang for the LLVM backend")
				}
			}
			cache := sharedCache(t)
			std, _ := filepath.Abs("../../std")
			host, _ := filepath.Abs("testdata/mobile/host.c")
			dir := t.TempDir()
			lib := filepath.Join(dir, "libgreet.a")
			cmd := exec.Command(driver(t), "build", "-buildmode=c-archive", "-backend="+backend, "-o", lib, mobileLibrary(t))
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("deox build: %v\n%s", err, out)
			}
			bin := filepath.Join(dir, "host")
			cc := exec.Command("cc", "-Wall", "-Werror", "-pedantic", "-std=c11", "-I", dir, "-o", bin, host, lib, "-lm", "-lpthread")
			if out, err := cc.CombinedOutput(); err != nil {
				t.Fatalf("linking the host: %v\n%s", err, out)
			}
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(out) != want {
				t.Errorf("the host: %v\n%s\nwant\n%s", err, out, want)
			}
		})
	}
}
