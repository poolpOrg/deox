package main

import (
	"debug/macho"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// iosTargets are the iOS targets and the platform each binary records
// in its LC_BUILD_VERSION: 2 for iOS, 7 for its simulator.
var iosTargets = map[string]uint32{"ios/arm64": 2, "iossimulator/arm64": 7}

// TestIOSExamples builds every example for the iOS device and the
// simulator with Xcode's clang (docs/mobile.md, step 5), and
// testdata/carchive/greet as a static library and
// testdata/cshared/tally as a shared one: each is arm64 Mach-O for the
// target's platform, for iOS 15. An example that imports a header the
// SDK has not (SDL3) is skipped.
func TestIOSExamples(t *testing.T) {
	slow(t, "builds every example for iOS")
	t.Parallel()
	if err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").Run(); err != nil {
		t.Skip("no iOS SDK (xcrun --sdk iphoneos)")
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
	build := func(t *testing.T, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"build"}, args...)...)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "CC=")
		msg, err := cmd.CombinedOutput()
		if err != nil {
			// examples/grid imports SDL3's headers and examples/llamacpp
			// llama.cpp's, which the iOS SDK has not.
			if strings.Contains(string(msg), ": no header ") {
				t.Skipf("imports a C header the iOS SDK has not: %s", firstLines(string(msg), 1))
			}
			t.Fatalf("deox build %s: %v\n%s", strings.Join(args, " "), err, firstLines(string(msg), 30))
		}
		return string(msg)
	}
	for tg, platform := range iosTargets {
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
					// A plug-in is a shared library, which is not built for
					// iOS: the archive of the same package, compiled.
					build(t, "-buildmode=c-archive", "-target", tg, "-o", filepath.Join(t.TempDir(), "libgain.a"), clapLibrary(t))
					built.Add(1)
					return
				}
				if name == mobileExample {
					build(t, "-buildmode=c-archive", "-target", tg, "-o", filepath.Join(t.TempDir(), "libgreet.a"), mobileLibrary(t))
					built.Add(1)
					return
				}
				out := filepath.Join(t.TempDir(), "prog")
				build(t, "-target", tg, "-o", out, src)
				checkIOSMachO(t, out, macho.TypeExec, platform)
				built.Add(1)
			})
		}
		t.Run(tg+"/libraries", func(t *testing.T) {
			t.Parallel()
			greet, _ := filepath.Abs("testdata/carchive/greet")
			tally, _ := filepath.Abs("testdata/cshared/tally")
			dir := t.TempDir()
			build(t, "-buildmode=c-archive", "-target", tg, "-o", filepath.Join(dir, "libgreet.a"), greet)
			dylib := filepath.Join(dir, "libtally.dylib")
			if msg := build(t, "-buildmode=c-shared", "-target", tg, "-o", dylib, tally); strings.Contains(msg, "warning") {
				t.Errorf("the link warned:\n%s", msg)
			}
			checkIOSMachO(t, dylib, macho.TypeDylib, platform)
		})
	}
}

// checkIOSMachO checks that path is arm64 Mach-O of the given type
// built for platform, iOS 15.0 at the least.
func checkIOSMachO(t *testing.T, path string, typ macho.Type, platform uint32) {
	t.Helper()
	f, err := macho.Open(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer f.Close()
	if f.Cpu != macho.CpuArm64 || f.Type != typ {
		t.Errorf("%s: %v %v, want arm64 %v", path, f.Cpu, f.Type, typ)
	}
	const lcBuildVersion = 0x32
	for _, l := range f.Loads {
		raw := l.Raw()
		if len(raw) >= 16 && f.ByteOrder.Uint32(raw) == lcBuildVersion {
			plat, minos := binary.LittleEndian.Uint32(raw[8:]), binary.LittleEndian.Uint32(raw[12:])
			if plat != platform || minos != 15<<16 {
				t.Errorf("%s: platform %d, minimum %d.%d, want platform %d for 15.0", path, plat, minos>>16, minos>>8&0xff, platform)
			}
			return
		}
	}
	t.Errorf("%s: no LC_BUILD_VERSION", path)
}
