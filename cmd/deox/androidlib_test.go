package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestAndroidLibrary runs deox shared libraries on the Android device or
// emulator adb reaches, each loaded by a C host built with the NDK's
// clang, on both backends (#2355). docs/mobile.md's claims for a library
// on Android, each a row:
//   - panic: a panic aborts the app, its words on standard error and in
//     logcat, under the tag deox. testdata/cshared/panicky panics with a
//     token of this run's, and the host never returns from the call.
//     The host is C, so this covers the abort and the log, not the
//     claim that a panic does not reach Swift or Kotlin as an exception;
//     that one is the app's (examples/mobile/android), #2355's box.
//   - sigpipe: the library leaves SIGPIPE as the host set it, and a write
//     to a closed connection fails instead of raising it: TestCArchive's
//     host, linked with greet as a shared library.
//   - signals: the library leaves every signal's action as the host set
//     it, SIGQUIT's among them, Android's thread dump (#2375):
//     TestLibrarySignals's host.
//   - nodelete: the library stays mapped after the host's dlclose, its
//     threads still running (-z nodelete): TestCSharedUnload's host.
//
// The android-emulator job runs it, where a skip is a failure
// (scripts/test.sh); without $ANDROID_NDK_HOME or a device it skips.
func TestAndroidLibrary(t *testing.T) {
	ndk := os.Getenv("ANDROID_NDK_HOME")
	if ndk == "" {
		t.Skip("no $ANDROID_NDK_HOME")
	}
	adb := androidADB(t)
	tg, err := target.Parse("android/amd64")
	if err != nil {
		t.Fatal(err)
	}
	clang := filepath.Join(ndk, "toolchains", "llvm", "prebuilt", runtime.GOOS+"-x86_64", "bin", "clang")
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	remote := "/data/local/tmp/deox-library-" + hex.EncodeToString(id[:])
	t.Cleanup(func() { _ = exec.Command(adb, "shell", "rm -rf "+remote).Run() })
	cache := sharedCache(t)
	std, _ := filepath.Abs("../../std")
	// Not parallel: the rows share the device, and the panic rows its
	// one logcat, each finding its own line by its token.
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			lib := func(pkg, name string) {
				t.Helper()
				abs, _ := filepath.Abs(pkg)
				cmd := exec.Command(driver(t), "build", "-buildmode=c-shared", "-target", "android/amd64", "-backend="+backend, "-o", filepath.Join(dir, "lib"+name+".so"), abs)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "CC=")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("deox build %s for android/amd64: %v\n%s", pkg, err, firstLines(string(out), 30))
				}
			}
			host := func(name string, args ...string) {
				t.Helper()
				cc := append([]string{"--target=" + tg.Triple(), "-o", filepath.Join(dir, name)}, args...)
				if out, err := exec.Command(clang, cc...).CombinedOutput(); err != nil {
					t.Fatalf("the NDK's clang, %s: %v\n%s", name, err, out)
				}
			}
			lib("testdata/cshared/panicky", "panicky")
			lib("testdata/carchive/greet", "greet")
			lib("testdata/cshared/churn", "churn")
			panicSrc, _ := filepath.Abs("testdata/cshared/panic.c")
			greetSrc, _ := filepath.Abs("testdata/carchive/host.c")
			unloadSrc, _ := filepath.Abs("testdata/cshared/unload.c")
			sigSrc, _ := filepath.Abs("testdata/carchive/sighost.c")
			host("panic", panicSrc, "-ldl")
			host("greethost", "-I", dir, greetSrc, "-L"+dir, "-lgreet", "-lm")
			host("unload", "-std=c11", unloadSrc, "-ldl")
			host("sighost", "-std=c11", "-I", dir, sigSrc, "-L"+dir, "-lgreet", "-lm")
			at := remote + "/" + backend
			if out, err := exec.Command(adb, "shell", "mkdir -p "+at).CombinedOutput(); err != nil {
				t.Fatalf("adb shell mkdir: %v\n%s", err, out)
			}
			for _, f := range []string{"libpanicky.so", "libgreet.so", "libchurn.so", "panic", "greethost", "unload", "sighost"} {
				if out, err := exec.Command(adb, "push", filepath.Join(dir, f), at+"/"+f).CombinedOutput(); err != nil {
					t.Fatalf("adb push %s: %v\n%s", f, err, out)
				}
			}
			// run runs cmd on the device in at, with the libraries
			// found there, and returns what it wrote and its status as
			// the shell gives it (128 and the signal's number when one
			// ended it).
			run := func(cmd string) (string, string) {
				t.Helper()
				out, err := exec.Command(adb, "shell", "cd "+at+" && LD_LIBRARY_PATH="+at+" "+cmd+" 2>&1; echo status=$?").CombinedOutput()
				if err != nil {
					t.Fatalf("adb shell %s: %v\n%s", cmd, err, out)
				}
				s := strings.ReplaceAll(string(out), "\r\n", "\n")
				i := strings.LastIndex(s, "status=")
				if i < 0 {
					t.Fatalf("adb shell %s: no status\n%s", cmd, s)
				}
				return s[:i], strings.TrimSpace(s[i+len("status="):])
			}

			t.Run("panic", func(t *testing.T) {
				n, err := rand.Int(rand.Reader, big.NewInt(1<<30))
				if err != nil {
					t.Fatal(err)
				}
				token := n.Int64() + 1
				// No logcat -c first: clearing a buffer being written fails
				// at times ("failed to clear the 'main' log", #2380's ready
				// run), and the token, new for each backend's row and each
				// run, is what tells this panic's line from an earlier one.
				out, status := run(fmt.Sprintf("./panic ./libpanicky.so %d", token))
				words := fmt.Sprintf("panic: panicky token %d", token)
				switch {
				case !strings.HasPrefix(out, "calling\n"):
					t.Errorf("the host did not reach the call:\n%s", out)
				case strings.Contains(out, "returned"):
					t.Errorf("the call returned to the host; a panic is to abort it:\n%s", out)
				case status != "134":
					t.Errorf("the host's status is %s, want 134, SIGABRT's:\n%s", status, out)
				case !strings.Contains(out, words+"\n"):
					t.Errorf("standard error lacks %q:\n%s", words, out)
				}
				log, err := exec.Command(adb, "logcat", "-d", "-s", "deox:F").CombinedOutput()
				if err != nil {
					t.Fatalf("adb logcat -d: %v\n%s", err, log)
				}
				// The whole line's end: token 12 is not 123's prefix.
				if !regexp.MustCompile(`(?m)` + regexp.QuoteMeta(words) + `\r?$`).Match(log) {
					t.Errorf("logcat's deox lines lack %q:\n%s", words, log)
				}
			})

			t.Run("sigpipe", func(t *testing.T) {
				if out, status := run("./greethost"); status != "0" || out != greetHostOutput {
					t.Errorf("the host: status %s\n%s\nwant\n%s", status, out, greetHostOutput)
				}
			})

			t.Run("signals", func(t *testing.T) {
				// SIGQUIT is Android's thread dump: the library is to
				// leave it, and every other action, to the host
				// (TestLibrarySignals, #2375).
				if out, status := run("./sighost"); status != "0" || out != librarySignalsDefault {
					t.Errorf("the host: status %s\n%s\nwant\n%s", status, out, librarySignalsDefault)
				}
			})

			t.Run("nodelete", func(t *testing.T) {
				want := ""
				for r := 1; r <= 3; r++ {
					want += fmt.Sprintf("round %d: 7890, mapped yes\n", r)
				}
				// The library's absolute path: unload.c looks for it as
				// given in /proc/self/maps, where the kernel writes the
				// mapping's own (asm's review).
				if out, status := run("./unload " + at + "/libchurn.so"); status != "0" || out != want {
					t.Errorf("the host: status %s\n%s\nwant\n%s", status, out, want)
				}
			})
		})
	}
}

// androidADB is adb's path, as testrun finds it ($DEOX_ADB, the PATH,
// then $ANDROID_HOME's platform-tools), and skips the test when there is
// none or it reaches no device.
func androidADB(t *testing.T) string {
	t.Helper()
	adb := os.Getenv("DEOX_ADB")
	if adb == "" {
		if p, err := exec.LookPath("adb"); err == nil {
			adb = p
		} else if home := os.Getenv("ANDROID_HOME"); home != "" {
			adb = filepath.Join(home, "platform-tools", "adb")
		}
	}
	if adb == "" {
		t.Skip("no adb")
	}
	out, err := exec.Command(adb, "get-state").Output()
	if err != nil || strings.TrimSpace(string(out)) != "device" {
		t.Skipf("adb reaches no device: %s", strings.TrimSpace(string(out)))
	}
	return adb
}
