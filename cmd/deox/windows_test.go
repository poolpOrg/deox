package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

var windows = target.Target{OS: "windows", Arch: "amd64"}

// TestWindowsToolchain: which compiler builds for Windows, from where.
func TestWindowsToolchain(t *testing.T) {
	if target.Host().OS == "windows" {
		t.Skip("the cases are of a build for Windows from another system")
	}
	cases := []struct {
		name string
		env  map[string]string
		path []string
		kind string
		cc   string
	}{
		{"the cross gcc when it is installed", nil, []string{"x86_64-w64-mingw32-gcc", "zig", "clang"}, "mingw", "x86_64-w64-mingw32-gcc"},
		{"zig without it", nil, []string{"zig", "clang"}, "zig", "zig cc -target x86_64-windows-gnu"},
		{"clang with neither", nil, []string{"clang"}, "clang", "clang --target=x86_64-w64-mingw32"},
		{"$CC first", map[string]string{"CC": "my-gcc"}, []string{"x86_64-w64-mingw32-gcc"}, "cc", "my-gcc"},
		{"a clang in $CC is given the target", map[string]string{"CC": "clang-18"}, nil, "clang", "clang-18 --target=x86_64-w64-mingw32"},
	}
	for _, c := range cases {
		tc := selectToolchain(windows, "", fakeEnv(c.env, c.path...))
		if got := strings.Join(tc.cc, " "); tc.kind != c.kind || got != c.cc {
			t.Errorf("%s: %s %q, want %s %q", c.name, tc.kind, got, c.kind, c.cc)
		}
		if tc.needsFramePointers() {
			t.Errorf("%s: a panic on Windows walks the unwind tables; frame pointers are not needed", c.name)
		}
	}
}

// TestWindowsRefusals: what cannot build for Windows says why, and what
// can instead, before any compiler runs.
func TestWindowsRefusals(t *testing.T) {
	for _, cc := range []string{"cl", "cl.exe", `C:\VS\bin\CL.EXE`, "clang-cl"} {
		tc := selectToolchain(windows, "", fakeEnv(map[string]string{"CC": cc}))
		// A path with backslashes is one name to a Unix filepath.Base.
		if strings.Contains(cc, `\`) && target.Host().OS != "windows" {
			continue
		}
		err := tc.windowsCompiler()
		if err == nil || !strings.Contains(err.Error(), "GNU C") || !strings.Contains(err.Error(), "mingw-w64") {
			t.Errorf("CC=%s: %v; want a refusal that names GNU C and mingw-w64", cc, err)
		}
	}
	arm := selectToolchain(target.Target{OS: "windows", Arch: "arm64"}, "", fakeEnv(nil, "clang"))
	if err := arm.windowsCompiler(); err == nil || !strings.Contains(err.Error(), "x86-64") {
		t.Errorf("windows/arm64: %v; want a refusal that says only x86-64 is written", err)
	}
	if err := selectToolchain(foreign(), "", fakeEnv(nil, "clang")).windowsCompiler(); err != nil {
		t.Errorf("a target that is not Windows: %v", err)
	}
}

// TestWindowsFlags: the flags of a Windows build link no DLL but the
// system's and ask for the main stack every other system gives.
func TestWindowsFlags(t *testing.T) {
	ld := strings.Join(windows.LDFlags(), " ")
	for _, want := range []string{"-Wl,-Bstatic -lwinpthread -Wl,-Bdynamic", "-lws2_32", "-lbcrypt", "-static-libgcc", "--stack,8388608"} {
		if !strings.Contains(ld, want) {
			t.Errorf("the link flags %q lack %q", ld, want)
		}
	}
	if len(windows.ThreadFlags()) != 0 {
		t.Errorf("-pthread would link winpthreads as a DLL: %v", windows.ThreadFlags())
	}
	if windows.ExeSuffix() != ".exe" || foreignUnix().ExeSuffix() != "" {
		t.Errorf("executables are named .exe on Windows and nowhere else")
	}
	if got := windows.Triple(); got != "x86_64-w64-mingw32" {
		t.Errorf("triple %q", got)
	}
}

func foreignUnix() target.Target { return target.Target{OS: "openbsd", Arch: "amd64"} }

// TestLibraryFlags: where OpenSSL is looked for when the default path
// does not have it.
func TestLibraryFlags(t *testing.T) {
	dirs := map[string]bool{"/x/ssl/lib": true, "/brew/opt/openssl@3/lib": true, "/brew/opt/vulkan-loader/lib": true}
	isDir := func(d string) bool { return dirs[d] }
	noBrew := func(string, ...string) (string, error) { return "", errors.New("no brew") }
	brew := func(name string, args ...string) (string, error) {
		if name == "brew" && len(args) == 2 && args[0] == "--prefix" && (args[1] == "openssl@3" || args[1] == "vulkan-loader") {
			return "/brew/opt/" + args[1] + "\n", nil
		}
		return "", errors.New("unexpected command")
	}
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got := target.LibraryFlags([]string{"m", "sqlite3"}, env(map[string]string{"DEOX_OPENSSL_DIR": "/x/ssl"}), brew, isDir); got != nil {
		t.Errorf("a program that links no OpenSSL got %v", got)
	}
	if got := target.LibraryFlags([]string{"crypto"}, env(map[string]string{"DEOX_OPENSSL_DIR": "/x/ssl"}), noBrew, isDir); !slices.Equal(got, []string{"-L/x/ssl/lib"}) {
		t.Errorf("$DEOX_OPENSSL_DIR: %v", got)
	}
	if got := target.LibraryFlags([]string{"ssl"}, env(map[string]string{"DEOX_OPENSSL_DIR": "/nowhere"}), noBrew, isDir); !slices.Equal(got, []string{"-L/nowhere/lib"}) {
		t.Errorf("a directory that is not there is still passed on, for the linker to name: %v", got)
	}
	got := target.LibraryFlags([]string{"ssl", "crypto"}, env(nil), brew, isDir)
	if target.Host().OS == "darwin" {
		if !slices.Equal(got, []string{"-L/brew/opt/openssl@3/lib"}) {
			t.Errorf("Homebrew's prefix: %v", got)
		}
	} else if got != nil {
		t.Errorf("only macOS asks Homebrew: %v", got)
	}
	// The Vulkan loader, which macOS has from Homebrew alone, beside
	// OpenSSL from $DEOX_OPENSSL_DIR.
	got = target.LibraryFlags([]string{"vulkan", "ssl"}, env(map[string]string{"DEOX_OPENSSL_DIR": "/x/ssl"}), brew, isDir)
	if target.Host().OS == "darwin" {
		if !slices.Equal(got, []string{"-L/x/ssl/lib", "-L/brew/opt/vulkan-loader/lib"}) {
			t.Errorf("Homebrew's vulkan-loader: %v", got)
		}
	} else if !slices.Equal(got, []string{"-L/x/ssl/lib"}) {
		t.Errorf("only macOS asks Homebrew for the Vulkan loader: %v", got)
	}
}

// mingwGCC is the cross compiler for Windows, or a skip.
func mingwGCC(t *testing.T) string {
	t.Helper()
	cc := windows.Triple() + "-gcc"
	if _, err := exec.LookPath(cc); err != nil {
		t.Skipf("no %s on PATH: nothing is linked for Windows here (Debian and Ubuntu: gcc-mingw-w64-x86-64)", cc)
	}
	return cc
}

// isPE reports whether the file is a Windows executable for x86-64: the
// MZ and PE signatures and the machine word.
func isPE(t *testing.T, path string) bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return false
	}
	off := int(data[0x3c]) | int(data[0x3d])<<8 | int(data[0x3e])<<16 | int(data[0x3f])<<24
	if off < 0 || off+6 > len(data) || string(data[off:off+4]) != "PE\x00\x00" {
		return false
	}
	return data[off+4] == 0x64 && data[off+5] == 0x86
}

// mingwLinks reports whether the cross compiler can link the libraries,
// which have to be Windows builds of them.
func mingwLinks(t *testing.T, cc string, libs []string) bool {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "probe.c")
	if err := os.WriteFile(src, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"-o", filepath.Join(dir, "probe.exe"), src}
	for _, l := range libs {
		args = append(args, "-l"+l)
	}
	return exec.Command(cc, args...).Run() == nil
}

// TestWindowsExamples builds every example for windows/amd64 with the
// driver and the mingw-w64 cross compiler, as a user shipping a program
// to Windows from Linux does: each must compile and link into a Windows
// executable. Nothing is run; a Windows machine does that (the CI job).
func TestWindowsExamples(t *testing.T) {
	slow(t, "builds every example for Windows")
	t.Parallel()
	if target.Host().OS == "windows" {
		t.Skip("on Windows the examples are built and run natively")
	}
	cc := mingwGCC(t)
	bin := driver(t)
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("../../examples")
	if err != nil {
		t.Fatal(err)
	}
	cache := sharedCache(t)
	// The examples are built side by side; the count is looked at when
	// the last of them is done.
	var built atomic.Int32
	t.Cleanup(func() {
		if built.Load() == 0 && !t.Failed() {
			t.Error("no example was built")
		}
	})
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && !strings.HasSuffix(name, ".dx") {
			continue
		}
		t.Run(strings.TrimSuffix(name, ".dx"), func(t *testing.T) {
			t.Parallel()
			skipGTKExample(t, name, "windows/amd64")
			src, err := filepath.Abs(filepath.Join("../../examples", name))
			if err != nil {
				t.Fatal(err)
			}
			if name == clapExample {
				// A plug-in is a DLL there, which is not built yet: the
				// archive of the same package, compiled.
				cmd := exec.Command(bin, "build", "-buildmode=c-archive", "-target", "windows/amd64", "-o", filepath.Join(t.TempDir(), "libgain.a"), clapLibrary(t))
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "CC=")
				if msg, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("deox build -buildmode=c-archive -target windows/amd64 %s: %v\n%s", name, err, firstLines(string(msg), 30))
				}
				built.Add(1)
				return
			}
			if name == mobileExample {
				// A phone's library, which a Windows host links as an archive.
				cmd := exec.Command(bin, "build", "-buildmode=c-archive", "-target", "windows/amd64", "-o", filepath.Join(t.TempDir(), "libgreet.a"), mobileLibrary(t))
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "CC=")
				if msg, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("deox build -buildmode=c-archive -target windows/amd64 %s: %v\n%s", name, err, firstLines(string(msg), 30))
				}
				built.Add(1)
				return
			}
			libs := exampleLibs(t, std, src)
			if len(libs) > 0 && !mingwLinks(t, cc, libs) {
				t.Skipf("links %v, which this machine has no Windows build of", libs)
			}
			out := filepath.Join(t.TempDir(), "prog.exe")
			cmd := exec.Command(bin, "build", "-target", "windows/amd64", "-o", out, src)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "CC=")
			if msg, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("deox build -target windows/amd64 %s: %v\n%s", name, err, firstLines(string(msg), 30))
			}
			if !isPE(t, out) {
				t.Errorf("%s is not a Windows x86-64 executable", out)
			}
			built.Add(1)
		})
	}
}

// exampleLibs is what the program at path asks to link against.
func exampleLibs(t *testing.T, std, path string) []string {
	t.Helper()
	cfg := checker.Config{StdRoot: std, Target: windows}
	var info *checker.Info
	var errs []*checker.Error
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		info, errs = checker.CheckDir(cfg, path)
	} else {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, errs = checker.Check(cfg, path, src)
	}
	if len(errs) > 0 {
		// examples/grid imports SDL3's headers, which no Windows
		// toolchain here has.
		if strings.Contains(errs[0].Msg, ": no header ") {
			t.Skipf("imports a C header there is none of here: %v", errs[0])
		}
		t.Fatalf("%s does not check for %s: %v", path, windows, errs[0])
	}
	return cgen.Links(info)
}

// TestWindowsStdTests compiles and links, for windows/amd64, the test
// binary of every standard library package: every line of the library
// and of its tests goes through the C compiler against the Windows
// headers, and every runtime function they call must be there for the
// linker. A package that binds a C library (OpenSSL) is skipped where
// there is no Windows build of the library to link.
func TestWindowsStdTests(t *testing.T) {
	slow(t, "compiles and links every std package's tests for Windows")
	t.Parallel()
	if target.Host().OS == "windows" {
		t.Skip("on Windows the tests are built and run natively")
	}
	cc := mingwGCC(t)
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	pkgs := stdDirs(t, std)
	// The runtime once, for all of them.
	rtDir := t.TempDir()
	h, rt := cgen.Runtime()
	for name, content := range map[string]string{"deox.h": h, "deox.c": rt} {
		if err := os.WriteFile(filepath.Join(rtDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flags := append([]string{"-std=gnu11", "-O1", "-Wno-unused", "-Wno-parentheses-equality"}, windows.CFlags()...)
	rtObj := filepath.Join(rtDir, "deox.o")
	if out, err := exec.Command(cc, append(append([]string{}, flags...), "-c", "-o", rtObj, filepath.Join(rtDir, "deox.c"))...).CombinedOutput(); err != nil {
		t.Fatalf("the runtime does not compile for %s: %v\n%s", windows, err, firstLines(string(out), 40))
	}
	var linked atomic.Int32
	t.Cleanup(func() {
		if n := linked.Load(); n < 40 && !t.Failed() {
			t.Errorf("only %d packages' tests were linked for %s", n, windows)
		}
	})
	for _, pkg := range pkgs {
		if !builtFor(t, filepath.Join(std, filepath.FromSlash(pkg)), windows) {
			// Not a Windows package at all (std/runtime/switch, a
			// freestanding target's alone, #1455): not a test to skip.
			continue
		}
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()
			info, errs := checker.CheckDir(checker.Config{StdRoot: std, Test: true, Target: windows}, filepath.Join(std, filepath.FromSlash(pkg)))
			if len(errs) > 0 {
				t.Fatalf("std/%s does not check for %s: %v", pkg, windows, errs[0])
			}
			if len(info.Tests) == 0 {
				t.Skip("no tests")
			}
			c, err := cgen.GenerateTests(info)
			if err != nil {
				t.Fatal(err)
			}
			libs := cgen.Links(info)
			if len(libs) > 0 && !mingwLinks(t, cc, libs) {
				// Still compiled: only the link needs the library.
				libs = nil
			}
			dir := t.TempDir()
			src := filepath.Join(dir, "prog.c")
			if err := os.WriteFile(src, []byte(c), 0o644); err != nil {
				t.Fatal(err)
			}
			obj := filepath.Join(dir, "prog.o")
			// The dialect of its inline assembly, as deox build gives it
			// (cgen.AsmFlags).
			cflags := append(append([]string{}, flags...), cgen.AsmFlags(windows, c)...)
			if out, err := exec.Command(cc, append(cflags, "-c", "-I", rtDir, "-o", obj, src)...).CombinedOutput(); err != nil {
				t.Fatalf("std/%s: the tests do not compile for %s: %v\n%s", pkg, windows, err, firstLines(string(out), 30))
			}
			if libs == nil && len(cgen.Links(info)) > 0 {
				t.Skipf("compiled; not linked: it links %v, which this machine has no Windows build of", cgen.Links(info))
			}
			exe := filepath.Join(dir, "test.exe")
			args := []string{"-o", exe, obj, rtObj}
			for _, l := range libs {
				args = append(args, "-l"+l)
			}
			args = append(append(args, "-lm"), windows.LDFlags()...)
			if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
				t.Fatalf("std/%s: the tests do not link for %s: %v\n%s", pkg, windows, err, firstLines(string(out), 30))
			}
			if !isPE(t, exe) {
				t.Errorf("%s is not a Windows x86-64 executable", exe)
			}
			linked.Add(1)
		})
	}
}

// peHarness reads a Windows executable with the runtime's own reader
// (deox_os_wintext.h) and prints what it found: the base, the three debug
// sections, the head of the line table, and every function with its
// address.
const peHarness = `
#include <stdio.h>
#include <stdlib.h>
#include "deox_os_wintext.h"

static bool read_at(void *ctx, uint64_t off, void *buf, size_t n) {
	FILE *f = ctx;
	return fseek(f, (long)off, SEEK_SET) == 0 && fread(buf, 1, n, f) == n;
}

int main(int argc, char **argv) {
	FILE *f = argc > 1 ? fopen(argv[1], "rb") : NULL;
	dx_wt_pe pe;
	if (f == NULL || !dx_wt_pe_load(read_at, f, &pe)) return 1;
	printf("base %llx size %u\n", (unsigned long long)pe.image_base, pe.image_size);
	printf("line %u line_str %u debug_str %u\n", pe.line.size, pe.line_str.size, pe.debug_str.size);
	unsigned char head[6] = {0};
	if (pe.line.size >= 6 && read_at(f, pe.line.off, head, 6)) printf("unit %u version %u\n", dx_wt_le32(head), dx_wt_le16(head + 4));
	for (size_t i = 0; i < pe.nsyms; i++) {
		uint32_t start = 0;
		const char *name = dx_wt_pe_symbol(&pe, (uint64_t)pe.syms[i].rva + 1, &start);
		printf("sym %llx %s\n", (unsigned long long)(pe.image_base + start), name ? name : "?");
	}
	printf("outside %d\n", dx_wt_pe_symbol(&pe, (uint64_t)pe.image_size + 16, NULL) == NULL);
	return 0;
}
`

// TestWindowsExecutableIsRead: a panic on Windows names its frames from
// the executable's own symbol table and, in a -g build, gives files and
// lines from its DWARF line table, both read from the file by the
// runtime. The reader is built here and pointed at a program built for
// Windows with -g: it must find every function nm finds, at nm's
// address, and a line table that is one.
func TestWindowsExecutableIsRead(t *testing.T) {
	t.Parallel()
	if target.Host().OS == "windows" {
		t.Skip("the reader is tried from another system; on Windows a panic's trace tries it")
	}
	mingwGCC(t)
	nm := windows.Triple() + "-nm"
	if _, err := exec.LookPath(nm); err != nil {
		t.Skipf("no %s to compare with", nm)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs("../../examples/sum.dx")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "sum.exe")
	cmd := exec.Command(driver(t), "build", "-g", "-target", "windows/amd64", "-o", exe, src)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "CC=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deox build -g -target windows/amd64: %v\n%s", err, firstLines(string(out), 30))
	}
	for name, content := range map[string]string{"deox_os_wintext.h": cgen.WindowsTextHeader(), "harness.c": peHarness} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	harness := filepath.Join(dir, "harness")
	if out, err := exec.Command("cc", "-std=gnu11", "-O1", "-Wall", "-Wextra", "-Wno-unused-function", "-Werror", "-o", harness, filepath.Join(dir, "harness.c")).CombinedOutput(); err != nil {
		t.Fatalf("the reader does not compile here: %v\n%s", err, out)
	}
	out, err := exec.Command(harness, exe).Output()
	if err != nil {
		t.Fatalf("the reader refuses %s: %v", exe, err)
	}
	got := map[string]string{} // address -> name
	var unit, version, lineSize, lineStr uint64
	outside := false
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		switch {
		case len(f) == 3 && f[0] == "sym":
			got[f[1]] = f[2]
		case len(f) == 4 && f[0] == "unit":
			fmt.Sscan(f[1], &unit)
			fmt.Sscan(f[3], &version)
		case len(f) == 6 && f[0] == "line":
			fmt.Sscan(f[1], &lineSize)
			fmt.Sscan(f[3], &lineStr)
		case l == "outside 1":
			outside = true
		}
	}
	if !outside {
		t.Error("an address past the image was given a name")
	}
	// A line table: a unit that fits its section, of a DWARF version
	// the runtime reads, and (from version 5) the strings beside it.
	if lineSize == 0 || unit == 0 || unit > lineSize || version < 2 || version > 5 {
		t.Errorf(".debug_line: %d bytes, first unit %d bytes, version %d", lineSize, unit, version)
	}
	if version == 5 && lineStr == 0 {
		t.Error("a version 5 line table and no .debug_line_str")
	}
	// Every function nm lists in the text section is found at the same
	// address under the same name.
	nmOut, err := exec.Command(nm, exe).Output()
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, l := range strings.Split(string(nmOut), "\n") {
		f := strings.Fields(l)
		if len(f) != 3 || (f[1] != "T" && f[1] != "t") || !strings.HasPrefix(f[2], "dxf_") {
			continue
		}
		addr := strings.TrimLeft(f[0], "0")
		if got[addr] == "" {
			t.Errorf("nm has %s at %s; the reader has nothing there", f[2], addr)
		} else if got[addr] != f[2] {
			// Two names at one address are one function folded.
			continue
		}
		checked++
	}
	if checked < 20 {
		t.Errorf("only %d functions compared with nm", checked)
	}
	t.Logf("%d functions at nm's addresses; line table of %d bytes, DWARF %d", checked, lineSize, version)
}

// stdDirs returns the packages under root, as paths relative to it
// written with slashes, crypto/sha256: the directories that hold .dx
// files, but testdata.
func stdDirs(t *testing.T, root string) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if !d.IsDir() || path == root {
			return nil
		}
		if dx, _ := filepath.Glob(filepath.Join(path, "*.dx")); len(dx) > 0 {
			rel, _ := filepath.Rel(root, path)
			dirs = append(dirs, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading the standard library: %v", err)
	}
	return dirs
}

// builtFor reports whether a file of dir that is not a test's is built
// for tg, by its name's suffixes and its @build conditions, as the
// build reads them (checker.FileBuiltFor).
func builtFor(t *testing.T, dir string, tg target.Target) bool {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".dx") || strings.HasSuffix(n, "_test.dx") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		if checker.FileBuiltFor(tg, filepath.Join(dir, n), src) {
			return true
		}
	}
	return false
}
