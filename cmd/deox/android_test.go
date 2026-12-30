package main

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// androidTargets are the android targets and the ELF machine of each.
var androidTargets = map[string]elf.Machine{"android/arm64": elf.EM_AARCH64, "android/amd64": elf.EM_X86_64}

// TestAndroidExamples builds every example for both android targets
// with the NDK at $ANDROID_NDK_HOME (docs/mobile.md, step 4), and
// testdata/carchive/greet as a shared and a static library: each
// executable is a position-independent ELF for the target's machine
// that Android's linker loads. An example that links a library the NDK
// has no build of (OpenSSL) is skipped.
func TestAndroidExamples(t *testing.T) {
	slow(t, "builds every example for Android")
	t.Parallel()
	if os.Getenv("ANDROID_NDK_HOME") == "" {
		t.Skip("no $ANDROID_NDK_HOME")
	}
	bin := driver(t)
	std, _ := filepath.Abs("../../std")
	entries, err := os.ReadDir("../../examples")
	if err != nil {
		t.Fatal(err)
	}
	cache := sharedCache(t)
	var built atomic.Int32
	t.Cleanup(func() {
		if built.Load() == 0 && !t.Failed() {
			t.Error("no example was built")
		}
	})
	build := func(t *testing.T, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"build"}, args...)...)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "CC=")
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("deox build %s: %v\n%s", strings.Join(args, " "), err, firstLines(string(msg), 30))
		}
	}
	for tg, machine := range androidTargets {
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() && !strings.HasSuffix(name, ".dx") {
				continue
			}
			t.Run(tg+"/"+strings.TrimSuffix(name, ".dx"), func(t *testing.T) {
				t.Parallel()
				skipGTKExample(t, name, tg)
				src, _ := filepath.Abs(filepath.Join("../../examples", name))
				if name == clapExample {
					so := filepath.Join(t.TempDir(), "gain.clap")
					build(t, "-buildmode=c-shared", "-target", tg, "-o", so, clapLibrary(t))
					checkAndroidELF(t, so, machine, elf.ET_DYN, false)
					built.Add(1)
					return
				}
				if name == mobileExample {
					so := filepath.Join(t.TempDir(), "libgreet.so")
					build(t, "-buildmode=c-shared", "-target", tg, "-o", so, mobileLibrary(t))
					checkAndroidELF(t, so, machine, elf.ET_DYN, false)
					built.Add(1)
					return
				}
				for _, l := range exampleLibs(t, std, src) {
					if l != "m" && l != "z" && l != "dl" {
						t.Skipf("links %s, which the NDK has no build of", l)
					}
				}
				out := filepath.Join(t.TempDir(), "prog")
				build(t, "-target", tg, "-o", out, src)
				checkAndroidELF(t, out, machine, elf.ET_DYN, true)
				built.Add(1)
			})
		}
		// The mitigations docs/hardening.md says a Linux target gets,
		// Android's included, under both backends (#2355): a PIE with
		// RELRO and BIND_NOW, a stack that is not executable, and the
		// stack canaries, ___stack_chk_fail from bionic.
		t.Run(tg+"/hardened", func(t *testing.T) {
			t.Parallel()
			src, _ := filepath.Abs("../../examples/hello/hello.dx")
			for _, b := range []string{"c", "llvm"} {
				out := filepath.Join(t.TempDir(), "hello-"+b)
				build(t, "-backend="+b, "-target", tg, "-o", out, src)
				checkAndroidELF(t, out, machine, elf.ET_DYN, true)
				if got := elfMitigations(t, out); !got.pie || !got.relro || !got.now || got.execStack || !got.canary {
					t.Errorf("-backend=%s: %+v, want a PIE with RELRO, BIND_NOW, a stack that is not executable and __stack_chk_fail", b, got)
				}
			}
		})
		t.Run(tg+"/libraries", func(t *testing.T) {
			t.Parallel()
			pkg, _ := filepath.Abs("testdata/carchive/greet")
			dir := t.TempDir()
			so := filepath.Join(dir, "libgreet.so")
			build(t, "-buildmode=c-shared", "-target", tg, "-o", so, pkg)
			checkAndroidELF(t, so, machine, elf.ET_DYN, false)
			build(t, "-buildmode=c-archive", "-target", tg, "-o", filepath.Join(dir, "libgreet.a"), pkg)
		})
	}
}

// checkAndroidELF checks that path is an ELF file of the given machine
// and type, and that an executable asks for Android's linker.
func checkAndroidELF(t *testing.T, path string, machine elf.Machine, typ elf.Type, exe bool) {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer f.Close()
	if f.Machine != machine || f.Type != typ {
		t.Errorf("%s: %s %s, want %s %s", path, f.Machine, f.Type, machine, typ)
	}
	if !exe {
		return
	}
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			b := make([]byte, p.Filesz)
			p.ReadAt(b, 0)
			if interp := strings.TrimRight(string(b), "\x00"); !strings.HasPrefix(interp, "/system/bin/linker") {
				t.Errorf("%s: interpreter %q, want Android's linker", path, interp)
			}
			return
		}
	}
	t.Errorf("%s: no interpreter", path)
}

// TestAndroidWithoutNDK: a build for android with no NDK says what to
// set before anything is compiled.
func TestAndroidWithoutNDK(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	for _, cmd := range []string{"build", "test"} {
		args := []string{cmd, "-target", "android/arm64", "testdata/debug.dx"}
		if cmd == "test" {
			args[3] = "../../std/encoding/hex"
		}
		out, err := deox(t, cache, []string{"ANDROID_NDK_HOME=", "CC="}, args...)
		want := "cannot build for android/arm64: it is built with the Android NDK's clang, and $ANDROID_NDK_HOME is not set; set it to the NDK's directory (Android Studio's SDK Manager installs it as ndk/VERSION under the SDK, ~/Library/Android/sdk on macOS and ~/Android/Sdk on Linux; or `sdkmanager \"ndk;27.2.12479018\"`)\n"
		if err == nil || out != want {
			t.Errorf("deox %s: %v\n%s\nwant\n%s", strings.Join(args, " "), err, out, want)
		}
	}
	// Nor does it need one to be checked.
	if out, err := deox(t, cache, []string{"ANDROID_NDK_HOME="}, "check", "-target", "android/amd64", "../../examples/sum.dx"); err != nil || strings.TrimSpace(out) != "ok" {
		t.Errorf("check -target android/amd64: %v\n%s", err, out)
	}
}
