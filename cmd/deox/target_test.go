package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// fakeEnv is a machine with the given environment and programs on PATH.
func fakeEnv(env map[string]string, path ...string) toolEnv {
	return toolEnv{
		getenv: func(k string) string { return env[k] },
		lookPath: func(name string) (string, error) {
			for _, p := range path {
				if p == name {
					return "/usr/bin/" + name, nil
				}
			}
			return "", exec.ErrNotFound
		},
	}
}

// foreign returns a target that is not this machine.
func foreign() target.Target {
	if h := target.Host(); h.OS == "linux" && h.Arch == "arm64" {
		return target.Target{OS: "linux", Arch: "amd64"}
	}
	return target.Target{OS: "linux", Arch: "arm64"}
}

// TestTriples: the C toolchain's name for every target.
func TestTriples(t *testing.T) {
	want := map[string][2]string{
		"linux/amd64":        {"x86_64-linux-gnu", "x86_64-linux-gnu"},
		"linux/arm64":        {"aarch64-linux-gnu", "aarch64-linux-gnu"},
		"linux-musl/amd64":   {"x86_64-linux-musl", "x86_64-linux-musl"},
		"linux-musl/arm64":   {"aarch64-linux-musl", "aarch64-linux-musl"},
		"linux/riscv64":      {"riscv64-linux-gnu", "riscv64-linux-gnu"},
		"linux-musl/riscv64": {"riscv64-linux-musl", "riscv64-linux-musl"},
		"linux/arm":          {"arm-linux-gnueabihf", "arm-linux-gnueabihf"},
		"linux-musl/arm":     {"arm-linux-musleabihf", "arm-linux-musleabihf"},
		"linux/386":          {"i686-linux-gnu", "x86-linux-gnu"},
		"darwin/arm64":       {"arm64-apple-macos", "aarch64-macos"},
		"darwin/amd64":       {"x86_64-apple-macos", "x86_64-macos"},
		"openbsd/amd64":      {"x86_64-unknown-openbsd", ""},
		"openbsd/arm64":      {"aarch64-unknown-openbsd", ""},
		"freebsd/amd64":      {"x86_64-unknown-freebsd", ""},
		"freebsd/arm64":      {"aarch64-unknown-freebsd", ""},
		"netbsd/amd64":       {"x86_64-unknown-netbsd", ""},
		"netbsd/arm64":       {"aarch64-unknown-netbsd", ""},
		"freebsd/riscv64":    {"riscv64-unknown-freebsd", ""},
		"openbsd/riscv64":    {"riscv64-unknown-openbsd", ""},
		"netbsd/riscv64":     {"riscv64-unknown-netbsd", ""},
		"windows/amd64":      {"x86_64-w64-mingw32", "x86_64-windows-gnu"},
		"windows/arm64":      {"aarch64-w64-mingw32", "aarch64-windows-gnu"},
		"none/amd64":         {"x86_64-unknown-none", "x86_64-freestanding-none"},
		"none/arm64":         {"aarch64-unknown-none", "aarch64-freestanding-none"},
		"none/riscv64":       {"riscv64-unknown-none", "riscv64-freestanding-none"},
		"none/arm":           {"thumbv7em-unknown-none-eabihf", "thumb-freestanding-eabihf"},
		"none/riscv32":       {"riscv32-unknown-none", "riscv32-freestanding-none"},
		// The chips of docs/microcontrollers.md, step 4: none/riscv32's
		// triples, their own ISA (TestChipFlags).
		"none-esp32c3/riscv32": {"riscv32-unknown-none", "riscv32-freestanding-none"},
		"none-esp32c6/riscv32": {"riscv32-unknown-none", "riscv32-freestanding-none"},
		"none-esp32h2/riscv32": {"riscv32-unknown-none", "riscv32-freestanding-none"},
		// The Cortex-M cores: each its own architecture, the M0+ with
		// no floating-point unit and so the soft-float EABI.
		"none-cortexm0p/arm": {"thumbv6m-unknown-none-eabi", "thumb-freestanding-eabi"},
		"none-cortexm33/arm": {"thumbv8m.main-unknown-none-eabihf", "thumb-freestanding-eabihf"},
		"wasi/wasm32":        {"wasm32-wasip1", "wasm32-wasi"},
		"android/amd64":      {"x86_64-linux-android29", ""},
		"android/arm64":      {"aarch64-linux-android29", ""},
		"ios/arm64":          {"arm64-apple-ios15.0", ""},
		"iossimulator/arm64": {"arm64-apple-ios15.0-simulator", ""},
	}
	for s, w := range want {
		tg, err := target.Parse(s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if tg.String() != s {
			t.Errorf("%s prints as %s", s, tg)
		}
		if tg.Triple() != w[0] || tg.ZigTriple() != w[1] {
			t.Errorf("%s: triples %q and %q, want %q and %q", s, tg.Triple(), tg.ZigTriple(), w[0], w[1])
		}
		if want := map[bool]int{true: 32, false: 64}[tg.Arch == "wasm32" || tg.Arch == "arm" || tg.Arch == "riscv32" || tg.Arch == "386"]; tg.PointerBits() != want || tg.SizeBits() != 64 {
			t.Errorf("%s: %d-bit pointers and a %d-bit size", s, tg.PointerBits(), tg.SizeBits())
		}
	}
	boards := 0
	for _, bs := range target.Boards {
		boards += len(bs)
	}
	if len(want) != len(target.All())+4+boards {
		t.Errorf("the table has %d targets, the compiler knows %d, four musl variants and %d chips and cores", len(want), len(target.All()), boards)
	}
	if tg, err := target.Parse("linux-gnu/arm64"); err != nil || tg.String() != "linux/arm64" {
		t.Errorf("linux-gnu/arm64: %v %v", tg, err)
	}
	for _, bad := range []string{"", "linux", "linux/", "/arm64", "linux/arm64/v8", "plan9/amd64", "windows-msvc/amd64", "windows/386", "darwin-musl/arm64", "linux-/amd64", "linux-uclibc/amd64", "darwin/riscv64", "windows/riscv64", "wasi/riscv64", "linux/riscv32", "android/riscv64", "android/wasm32", "android-musl/arm64", "ios/amd64", "iossimulator/amd64", "ios-musl/arm64", "none-esp32s3/riscv32", "none-esp32c3/arm", "none-esp32c3/riscv64", "linux-esp32c3/riscv32", "none-musl/riscv32", "none-/riscv32", "none-cortexm0p/riscv32", "none-esp32c3/arm", "none-cortexm7/arm", "linux-cortexm33/arm"} {
		if tg, err := target.Parse(bad); err == nil {
			t.Errorf("%q was accepted as %s", bad, tg)
		}
	}
}

// TestChipFlags checks that a chip or core of a freestanding target
// builds for its own ISA: the ESP32-C3 without the A extension, the C6
// and H2 with it, the Cortex-M0+ for ARMv6-M with soft floats, the M33
// for ARMv8-M Mainline with FPv5 (docs/microcontrollers.md, step 4); and
// that it keeps its own objects in the cache while its files are its
// architecture's.
func TestChipFlags(t *testing.T) {
	for _, c := range []struct{ board, arch, flag string }{
		{"esp32c3", "riscv32", "-march=rv32imc"},
		{"esp32c6", "riscv32", "-march=rv32imac"},
		{"esp32h2", "riscv32", "-march=rv32imac"},
		{"cortexm0p", "arm", "-mcpu=cortex-m0plus"},
		{"cortexm0p", "arm", "-mfloat-abi=soft"},
		{"cortexm33", "arm", "-mcpu=cortex-m33"},
		{"cortexm33", "arm", "-mfpu=fpv5-sp-d16"},
	} {
		tg, err := target.Parse("none-" + c.board + "/" + c.arch)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(target.FreeArchFlags(tg), c.flag) || !slices.Contains(tg.ArchFlags(), c.flag) {
			t.Errorf("%s: %v and %v, want %s in both", tg, target.FreeArchFlags(tg), tg.ArchFlags(), c.flag)
		}
		if !tg.IsFreestanding() || tg.OS != "none" || tg.Arch != c.arch {
			t.Errorf("%s is not none/%s for its files: %+v", tg, c.arch, tg)
		}
		if objectKey(tg, "clang", nil, "", "x") == objectKey(target.Target{OS: "none", Arch: c.arch}, "clang", nil, "", "x") {
			t.Errorf("%s shares none/%s's objects", tg, c.arch)
		}
	}
}

// TestCCIncludeDirs reads the search list of musl-gcc -v, without
// gcc's own directory.
func TestCCIncludeDirs(t *testing.T) {
	out := `ignoring nonexistent directory "/usr/lib/gcc/x86_64-linux-gnu/13/../../../../x86_64-linux-gnu/include"
#include "..." search starts here:
#include <...> search starts here:
 /usr/include/x86_64-linux-musl
 /usr/lib/gcc/x86_64-linux-gnu/13/include
End of search list.
`
	own := map[string]bool{"/usr/lib/gcc/x86_64-linux-gnu/13/include": true}
	got := strings.Join(ccIncludeDirs(out, own), " ")
	if got != "/usr/include/x86_64-linux-musl" {
		t.Errorf("got %q", got)
	}
	if got := ccIncludeDirs("no list\n", own); got != nil {
		t.Errorf("without a list: got %q", got)
	}
}

// TestSelectToolchain checks the command chosen for a target from what
// the machine has. zig is not installed where these tests were written:
// its path is tested here by the command it would run, and no further.
func TestSelectToolchain(t *testing.T) {
	h := target.Host()
	ndk := filepath.Join("/ndk", "toolchains", "llvm", "prebuilt", runtime.GOOS+"-x86_64", "bin", "clang")
	if runtime.GOOS == "windows" {
		ndk += ".exe"
	}
	type tc struct {
		name    string
		target  string
		sysroot string
		env     map[string]string
		path    []string
		kind    string
		cc      string
		ir      string
		link    string
	}
	cases := []tc{
		// cc, or on Windows, which has none, gcc.
		{name: "host", target: h.String(), kind: "native", cc: target.HostCC(func(string) bool { return false }), ir: "clang"},
		{name: "host with CC", target: h.String(), env: map[string]string{"CC": "gcc-13", "DEOX_CLANG": "clang-18"}, path: []string{"zig"}, kind: "native", cc: "gcc-13", ir: "clang-18"},
		{name: "clang, nothing else", target: "darwin/arm64", kind: "clang", cc: "clang --target=arm64-apple-macos", ir: "clang --target=arm64-apple-macos"},
		{name: "clang with lld", target: "darwin/arm64", path: []string{"ld.lld", "ld64.lld"}, kind: "clang", cc: "clang --target=arm64-apple-macos", ir: "clang --target=arm64-apple-macos", link: "-fuse-ld=lld"},
		{name: "darwin needs ld64.lld", target: "darwin/amd64", path: []string{"ld.lld"}, kind: "clang", cc: "clang --target=x86_64-apple-macos", ir: "clang --target=x86_64-apple-macos"},
		{name: "elf with lld", target: "openbsd/amd64", path: []string{"ld.lld"}, kind: "clang", cc: "clang --target=x86_64-unknown-openbsd", ir: "clang --target=x86_64-unknown-openbsd", link: "-fuse-ld=lld"},
		{name: "the target's own ld wins", target: "freebsd/arm64", path: []string{"ld.lld", "aarch64-unknown-freebsd-ld"}, kind: "clang", cc: "clang --target=aarch64-unknown-freebsd", ir: "clang --target=aarch64-unknown-freebsd"},
		{name: "sysroot", target: "netbsd/amd64", sysroot: "/srv/netbsd", kind: "clang", cc: "clang --target=x86_64-unknown-netbsd --sysroot=/srv/netbsd", ir: "clang --target=x86_64-unknown-netbsd --sysroot=/srv/netbsd"},
		{name: "zig", target: "darwin/arm64", path: []string{"zig", "ld64.lld"}, kind: "zig", cc: "zig cc -target aarch64-macos", ir: "zig cc -target aarch64-macos"},
		{name: "zig musl", target: "linux-musl/arm64", path: []string{"zig"}, kind: "zig", cc: "zig cc -target aarch64-linux-musl", ir: "zig cc -target aarch64-linux-musl"},
		{name: "zig has no openbsd", target: "openbsd/arm64", path: []string{"zig"}, kind: "clang", cc: "clang --target=aarch64-unknown-openbsd", ir: "clang --target=aarch64-unknown-openbsd"},
		{name: "a sysroot is for clang", target: "darwin/arm64", sysroot: "/sdk", path: []string{"zig"}, kind: "clang", cc: "clang --target=arm64-apple-macos --sysroot=/sdk", ir: "clang --target=arm64-apple-macos --sysroot=/sdk"},
		{name: "CC is a cross gcc", target: "linux-musl/amd64", env: map[string]string{"CC": "/opt/cross/bin/x86_64-linux-musl-gcc"}, path: []string{"zig", "ld.lld"}, kind: "cc", cc: "/opt/cross/bin/x86_64-linux-musl-gcc", ir: "clang --target=x86_64-linux-musl"},
		{name: "CC is a clang", target: "darwin/amd64", env: map[string]string{"CC": "/usr/lib/llvm-18/bin/clang"}, path: []string{"zig", "ld64.lld"}, kind: "clang", cc: "/usr/lib/llvm-18/bin/clang --target=x86_64-apple-macos", ir: "/usr/lib/llvm-18/bin/clang --target=x86_64-apple-macos", link: "-fuse-ld=lld"},
		// The NDK's clang, which zig does not replace; $CC still wins.
		{name: "ndk", target: "android/arm64", env: map[string]string{"ANDROID_NDK_HOME": "/ndk"}, path: []string{"zig", "ld.lld"}, kind: "ndk", cc: ndk + " --target=aarch64-linux-android29", ir: ndk + " --target=aarch64-linux-android29"},
		{name: "ndk with a sysroot", target: "android/amd64", sysroot: "/sr", env: map[string]string{"ANDROID_NDK_HOME": "/ndk"}, kind: "ndk", cc: ndk + " --target=x86_64-linux-android29 --sysroot=/sr", ir: ndk + " --target=x86_64-linux-android29 --sysroot=/sr"},
		{name: "no ndk", target: "android/arm64", kind: "ndk", cc: " --target=aarch64-linux-android29", ir: " --target=aarch64-linux-android29"},
		// Xcode's clang, through xcrun and the SDK of the device or the simulator.
		{name: "xcode", target: "ios/arm64", path: []string{"zig", "ld64.lld"}, kind: "xcode", cc: "xcrun --sdk iphoneos clang --target=arm64-apple-ios15.0", ir: "xcrun --sdk iphoneos clang --target=arm64-apple-ios15.0"},
		{name: "xcode simulator", target: "iossimulator/arm64", sysroot: "/sdk", kind: "xcode", cc: "xcrun --sdk iphonesimulator clang --target=arm64-apple-ios15.0-simulator --sysroot=/sdk", ir: "xcrun --sdk iphonesimulator clang --target=arm64-apple-ios15.0-simulator --sysroot=/sdk"},
		{name: "CC for android", target: "android/arm64", env: map[string]string{"ANDROID_NDK_HOME": "/ndk", "CC": "/opt/clang"}, kind: "clang", cc: "/opt/clang --target=aarch64-linux-android29", ir: "/opt/clang --target=aarch64-linux-android29"},
		{name: "CC and a sysroot", target: "freebsd/amd64", sysroot: "/fb", env: map[string]string{"CC": "mycc"}, kind: "cc", cc: "mycc --sysroot=/fb", ir: "clang --target=x86_64-unknown-freebsd --sysroot=/fb"},
	}
	for _, c := range cases {
		tg, err := target.Parse(c.target)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if c.kind != "native" && tg.IsHost() {
			continue // this case is a cross build only from another machine
		}
		got := selectToolchain(tg, c.sysroot, fakeEnv(c.env, c.path...))
		if got.kind != c.kind || strings.Join(got.cc, " ") != c.cc || strings.Join(got.ir, " ") != c.ir || strings.Join(got.link, " ") != c.link {
			t.Errorf("%s: %s: got %s: cc %q, ir %q, link %q; want %s: cc %q, ir %q, link %q", c.name, c.target,
				got.kind, strings.Join(got.cc, " "), strings.Join(got.ir, " "), strings.Join(got.link, " "), c.kind, c.cc, c.ir, c.link)
		}
		if got.cross != (c.kind != "native") {
			t.Errorf("%s: cross=%v", c.name, got.cross)
		}
	}
	// linux/arm64 and linux/amd64: one of them is foreign wherever this runs.
	f := foreign()
	got := selectToolchain(f, "", fakeEnv(nil, "ld.lld", f.Triple()+"-ld"))
	if want := "clang --target=" + f.Triple(); strings.Join(got.cc, " ") != want || len(got.link) != 0 {
		t.Errorf("%s: got %q link %q, want %q and the cross ld", f, strings.Join(got.cc, " "), got.link, want)
	}
}

// TestHostWithoutCC: for this machine with no C compiler, zig builds
// for this machine's triple, musl's on a musl system, and with neither
// the preflight says how to get one (docs/startup.md, step 3).
func TestHostWithoutCC(t *testing.T) {
	h := target.Host()
	if h.OS == "windows" {
		t.Skip("Windows has its own message, windowsCompiler's")
	}
	musl := h
	musl.Libc = "musl"
	cases := []struct {
		name    string
		env     map[string]string
		path    []string
		musl    bool
		sysroot string
		kind    string
		cc      string
		noCC    bool
	}{
		{name: "cc wins", path: []string{"cc", "zig"}, kind: "native", cc: "cc"},
		{name: "zig", path: []string{"zig"}, kind: "zig", cc: "zig cc -target " + h.ZigTriple()},
		{name: "zig on musl", path: []string{"zig"}, musl: true, kind: "zig", cc: "zig cc -target " + musl.ZigTriple()},
		{name: "CC wins", env: map[string]string{"CC": "gcc-13"}, path: []string{"zig"}, kind: "native", cc: "gcc-13"},
		{name: "a sysroot is not zig's", sysroot: "/sr", path: []string{"zig"}, kind: "native", cc: "cc --sysroot=/sr", noCC: true},
		{name: "neither", kind: "native", cc: "cc", noCC: true},
	}
	for _, c := range cases {
		e := fakeEnv(c.env, c.path...)
		e.musl = func() bool { return c.musl }
		got := selectToolchain(h, c.sysroot, e)
		if got.kind != c.kind || strings.Join(got.cc, " ") != c.cc || got.cross || got.noCC != c.noCC {
			t.Errorf("%s: got %s %q cross=%v noCC=%v; want %s %q noCC=%v", c.name, got.kind, strings.Join(got.cc, " "), got.cross, got.noCC, c.kind, c.cc, c.noCC)
		}
		if c.kind == "zig" && strings.Join(got.ir, " ") != c.cc {
			t.Errorf("%s: ir %q, want %q", c.name, got.ir, c.cc)
		}
		err := got.preflight(t.TempDir())
		if c.noCC != (err != nil) || err != nil && err != noCCError {
			t.Errorf("%s: preflight: %v", c.name, err)
		}
	}
	for _, w := range []string{"no C compiler", "$CC", "apt install gcc", "xcode-select --install", "install zig", "deox build -target linux-musl/amd64"} {
		if !strings.Contains(noCCError.Error(), w) {
			t.Errorf("the message does not mention %q", w)
		}
	}
}

// TestBuildWithoutCC builds with an empty PATH: the build fails with
// the message that says what to install. Then, where zig is installed,
// with zig alone on PATH: the program builds and runs.
func TestBuildWithoutCC(t *testing.T) {
	if target.Host().OS == "windows" {
		t.Skip("Windows has its own message, windowsCompiler's")
	}
	empty := t.TempDir()
	bin := filepath.Join(t.TempDir(), "hello")
	out, err := deox(t, t.TempDir(), []string{"PATH=" + empty, "CC="}, "build", "-o", bin, "testdata/debug.dx")
	if err == nil || !strings.Contains(out, noCCError.Error()) {
		t.Fatalf("a build with no cc and no zig: %v\n%s", err, out)
	}
	zig, err := exec.LookPath("zig")
	if err != nil {
		t.Skip("zig is not installed")
	}
	slow(t, "builds the runtime with zig")
	zdir := t.TempDir()
	if err := os.Symlink(zig, filepath.Join(zdir, "zig")); err != nil {
		t.Fatal(err)
	}
	out, err = deox(t, t.TempDir(), []string{"PATH=" + zdir, "CC="}, "build", "-o", bin, "../../examples/hello/hello.dx")
	if err != nil {
		t.Fatalf("a build with zig alone: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "hello, world\n" {
		t.Fatalf("the program zig built: %v\n%s", err, out)
	}
}

// TestTargetFromEnv: $DEOX_OS and $DEOX_ARCH are the default target,
// each standing for the host's when unset.
func TestTargetFromEnv(t *testing.T) {
	h := target.Host()
	cases := []struct {
		os, arch, want string
	}{
		{"", "", h.String()},
		{"openbsd", "", "openbsd/" + h.Arch},
		{"", "arm64", h.OS + "/arm64"},
		{"darwin", "arm64", "darwin/arm64"},
		{"linux-musl", "amd64", "linux-musl/amd64"},
	}
	for _, c := range cases {
		got, err := targetFromEnv(fakeEnv(map[string]string{"DEOX_OS": c.os, "DEOX_ARCH": c.arch}).getenv)
		if err != nil || got.String() != c.want {
			t.Errorf("DEOX_OS=%q DEOX_ARCH=%q: got %s, %v; want %s", c.os, c.arch, got, err, c.want)
		}
	}
	if _, err := targetFromEnv(fakeEnv(map[string]string{"DEOX_OS": "beos"}).getenv); err == nil || !strings.Contains(err.Error(), "DEOX_OS") {
		t.Errorf("DEOX_OS=beos: %v", err)
	}
}

// TestObjectKeySeparatesTargets: with the compiler, the flags, the
// header and the text all the same, as they are when $CC is one wrapper
// for every target, no two targets share a cache key.
// TestObjectKeyByCompiler holds the cache's key to which program the
// compiler is, not its name (#1633): two programs both called cc, one on
// PATH after the other, as gcc and clang are once cc is switched, give
// two keys, and so do two ld.lld for a link through -fuse-ld=lld. A key
// by the name had a build after the switch link what the other compiler
// made.
func TestObjectKeyByCompiler(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake tools are shell scripts")
	}
	// The process goes on with the real tools, not the fakes.
	t.Cleanup(target.ForgetCCIdentities)
	mk := func(name, says string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho '"+says+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	key := func(path string, flags ...string) string {
		t.Setenv("PATH", path)
		target.ForgetCCIdentities()
		return objectKey(target.Host(), "cc", flags, "header", "unit text")
	}
	gcc, clang := mk("cc", "gcc 13"), mk("cc", "clang version 18")
	if key(gcc) == key(clang) {
		t.Errorf("gcc and clang, both cc, have one object key")
	}
	lld1, lld2 := mk("ld.lld", "LLD 18"), mk("ld.lld", "LLD 20.1")
	link1 := key(gcc+string(os.PathListSeparator)+lld1, "-fuse-ld=lld")
	link2 := key(gcc+string(os.PathListSeparator)+lld2, "-fuse-ld=lld")
	if link1 == link2 {
		t.Errorf("two ld.lld have one key for a link through -fuse-ld=lld")
	}
	if key(gcc+string(os.PathListSeparator)+lld1) != key(gcc+string(os.PathListSeparator)+lld2) {
		t.Errorf("ld.lld counts in the key of a compile that does not link with it")
	}
}

// TestObjectKeyBehindTheShim: the driver's cached objects for the iOS
// targets are compiled through xcrun, a shim that runs the clang
// xcode-select or $DEVELOPER_DIR chose; their key holds that clang, so
// that another Xcode selected, or Xcode upgraded, compiles them again
// rather than link the old clang's objects with the new one's (#2205).
func TestObjectKeyBehindTheShim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in shim is a shell script")
	}
	t.Cleanup(target.ForgetCCIdentities)
	dir := t.TempDir()
	to := filepath.Join(dir, "to")
	shim := "#!/bin/sh\nPATH=/usr/bin:/bin\nif [ \"$1\" = --find ]; then cat '" + to + "'; exit; fi\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "xcrun"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	var clangs []string
	for _, name := range []string{"clang16", "clang17"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho "+name+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		clangs = append(clangs, p)
	}
	t.Setenv("PATH", dir)
	ios, err := target.Parse("iossimulator/arm64")
	if err != nil {
		t.Fatal(err)
	}
	flags := []string{"--sdk", "iphonesimulator", "clang", "--target=arm64-apple-ios17.0-simulator", "-O2"}
	// Each clang its own Xcode, chosen by $DEVELOPER_DIR as xcrun reads
	// it: the shim's answer is kept in the cache by that choice.
	t.Setenv("DEOX_CACHE", t.TempDir())
	key := func(clang string) string {
		if err := os.WriteFile(to, []byte(clang+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DEVELOPER_DIR", filepath.Join(dir, filepath.Base(clang)+".app"))
		target.ForgetCCIdentities() // a new process, as each build is
		return objectKey(ios, "xcrun", flags, "header", "unit text")
	}
	if a, b := key(clangs[0]), key(clangs[1]); a == b {
		t.Errorf("xcrun running another clang keeps the object key %s", a)
	}
	if a, a2 := key(clangs[0]), key(clangs[0]); a != a2 {
		t.Errorf("xcrun running one clang has two object keys")
	}
}

func TestObjectKeySeparatesTargets(t *testing.T) {
	targets := target.All()
	for _, a := range []string{"amd64", "arm64"} {
		targets = append(targets, target.Target{OS: "linux", Arch: a, Libc: "musl"})
	}
	flags := []string{"-std=gnu11", "-O2"}
	seen := map[string]string{}
	for _, tg := range targets {
		k := objectKey(tg, "mycc", flags, "header", "unit text")
		if other, dup := seen[k]; dup {
			t.Errorf("%s and %s share the object key %s", tg, other, k)
		}
		seen[k] = tg.String()
	}
	// The zero target is the host's key, and the rest of the key still counts.
	h := objectKey(target.Host(), "mycc", flags, "header", "unit text")
	if objectKey(target.Target{}, "mycc", flags, "header", "unit text") != h {
		t.Errorf("the zero target and the host have different keys")
	}
	for name, k := range map[string]string{
		"compiler": objectKey(target.Host(), "cc2", flags, "header", "unit text"),
		"flags":    objectKey(target.Host(), "mycc", []string{"-std=gnu11", "-O0"}, "header", "unit text"),
		"header":   objectKey(target.Host(), "mycc", flags, "header2", "unit text"),
		"text":     objectKey(target.Host(), "mycc", flags, "header", "unit text 2"),
	} {
		if k == h {
			t.Errorf("the key ignores the %s", name)
		}
	}
}

// deox runs the driver with a cache of its own and the tree's
// standard library.
func deox(t *testing.T, cache string, env []string, args ...string) (string, error) {
	t.Helper()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(driver(t), args...)
	cmd.Env = append(append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestHostTargetIsIdentical: naming this machine as the target builds
// the very bytes a plain build does, under both backends, each build in
// a cache of its own so that neither is the other's cached copy.
func TestHostTargetIsIdentical(t *testing.T) {
	slow(t, "eight builds, each in a cold cache")
	t.Parallel()
	h := target.Host().String()
	for _, backend := range []string{"c", "llvm"} {
		if backend == "llvm" {
			if _, err := llvmClang(); err != nil {
				continue
			}
		}
		dir := t.TempDir()
		var bins [][]byte
		for i, flags := range [][]string{nil, {"-target", h}, {"-target=" + h}} {
			bin := filepath.Join(dir, "prog"+string(rune('a'+i)))
			args := append([]string{"build", "-backend=" + backend}, flags...)
			args = append(args, "-o", bin, "testdata/debug.dx")
			if out, err := deox(t, t.TempDir(), nil, args...); err != nil {
				t.Fatalf("%v: %v\n%s", args, err, out)
			}
			data, err := os.ReadFile(bin)
			if err != nil {
				t.Fatal(err)
			}
			bins = append(bins, data)
		}
		for i := 1; i < len(bins); i++ {
			if !bytes.Equal(bins[0], bins[i]) {
				t.Errorf("backend %s: the build with the host as its target differs from the plain build (%d and %d bytes)\n%s", backend, len(bins[i]), len(bins[0]), describeDiff(bins[0], bins[i]))
			}
		}
		// And through the environment.
		bin := filepath.Join(dir, "env")
		if out, err := deox(t, t.TempDir(), []string{"DEOX_OS=" + target.Host().OS, "DEOX_ARCH=" + target.Host().Arch}, "build", "-backend="+backend, "-o", bin, "testdata/debug.dx"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if data, err := os.ReadFile(bin); err != nil || !bytes.Equal(data, bins[0]) {
			t.Errorf("backend %s: the build with DEOX_OS/DEOX_ARCH naming the host differs from the plain build", backend)
		}
	}
}

// wrapperCC writes a compiler that logs each run and then runs the
// system compiler, and returns its path and the log's. Its name says
// nothing about clang, so the driver runs it as a cross compiler: as it
// is, for any target.
func wrapperCC(t *testing.T) (cc, log string) {
	t.Helper()
	dir := t.TempDir()
	cc, log = filepath.Join(dir, "wrapcc"), filepath.Join(dir, "log")
	script := "#!/bin/sh\necho \"$@\" >> '" + log + "'\nexec cc \"$@\"\n"
	if err := os.WriteFile(cc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return cc, log
}

// countCompiles counts the logged runs that compiled a unit to an object.
func countCompiles(t *testing.T, log string) int {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		// The preflight's probe of a cross compiler is no unit.
		if strings.Contains(" "+line+" ", " -c ") && !strings.Contains(line, "probe.c") {
			n++
		}
	}
	return n
}

// TestCacheIsPerTarget builds one program for two targets in one cache,
// with one compiler that takes any target and the same flags for both:
// nothing but the target distinguishes the objects, and still the second
// build compiles every unit again and neither build disturbs the other's
// objects. Without the mitigations, whose flags are the target's own
// (-mbranch-protection for arm64), which the system compiler refuses.
func TestCacheIsPerTarget(t *testing.T) {
	t.Parallel()
	h := target.Host()
	if h.OS != "linux" {
		t.Skip("the stand-in cross compiler is the system compiler, whose headers pass for linux only")
	}
	other := target.Target{OS: "linux", Arch: "arm64"}
	if h.Arch == "arm64" {
		other.Arch = "amd64"
	}
	cc, log := wrapperCC(t)
	cache := t.TempDir()
	env := []string{"CC=" + cc}
	build := func(tg target.Target, name string) (int, []byte) {
		t.Helper()
		os.Remove(log)
		os.WriteFile(log, nil, 0o644)
		bin := filepath.Join(t.TempDir(), name)
		if out, err := deox(t, cache, env, "build", "-hardening=off", "-target", tg.String(), "-o", bin, "testdata/debug.dx"); err != nil {
			t.Fatalf("build for %s: %v\n%s", tg, err, out)
		}
		data, err := os.ReadFile(bin)
		if err != nil {
			t.Fatal(err)
		}
		return countCompiles(t, log), data
	}
	objects := func() int {
		n := 0
		for _, sub := range []string{"obj", "rt"} {
			entries, _ := os.ReadDir(filepath.Join(cache, sub))
			n += len(entries)
		}
		return n
	}
	first, _ := build(h, "host")
	if first < 2 {
		t.Fatalf("the first build compiled %d units; expected the runtime and at least one package", first)
	}
	perTarget := objects()
	if again, _ := build(h, "host2"); again != 0 {
		t.Errorf("a second build for the same target compiled %d units; the cache should have held them all", again)
	}
	second, _ := build(other, "other")
	if second != first {
		t.Errorf("the build for %s compiled %d units after a build for %s that compiled %d: objects were shared between targets", other, second, h, first)
	}
	if got := objects(); got != 2*perTarget {
		t.Errorf("the cache holds %d objects after two targets, want %d: each target its own", got, 2*perTarget)
	}
	if again, _ := build(h, "host3"); again != 0 {
		t.Errorf("building for %s made the cache forget %s: %d units compiled again", other, h, again)
	}
}

// TestTargetFlagSelectsFiles runs check and emit for other targets on
// the module testdata, whose platform() is defined in a file per system.
func TestTargetFlagSelectsFiles(t *testing.T) {
	t.Parallel()
	app := "../../internal/checker/testdata/modules/app/cmd/app"
	cache := sharedCache(t)
	for _, o := range []string{"linux", "darwin", "openbsd"} {
		for _, a := range []string{"amd64", "arm64"} {
			tg := o + "/" + a
			if out, err := deox(t, cache, nil, "check", "-target", tg, app); err != nil || strings.TrimSpace(out) != "ok" {
				t.Errorf("check -target %s: %v\n%s", tg, err, out)
			}
			out, err := deox(t, cache, nil, "emit", "-target="+tg, app)
			if err != nil {
				t.Errorf("emit -target %s: %v\n%s", tg, err, out)
				continue
			}
			for _, other := range []string{"linux", "darwin", "openbsd"} {
				if has := strings.Contains(out, `"`+other+`"`); has != (other == o) {
					t.Errorf("emit -target %s: the C mentions %q: %v", tg, other, has)
				}
			}
			// The environment is the flag's default, and the flag wins.
			viaEnv, err := deox(t, cache, []string{"DEOX_OS=" + o, "DEOX_ARCH=" + a}, "emit", app)
			if err != nil || viaEnv != out {
				t.Errorf("DEOX_OS=%s DEOX_ARCH=%s emit differs from emit -target %s (%v)", o, a, tg, err)
			}
			overridden, err := deox(t, cache, []string{"DEOX_OS=freebsd", "DEOX_ARCH=amd64"}, "emit", "-target", tg, app)
			if err != nil || overridden != out {
				t.Errorf("-target %s did not override DEOX_OS (%v)", tg, err)
			}
			if a == "arm64" && o != "linux" {
				continue
			}
			ir, err := deox(t, cache, nil, "emit", "-backend=llvm", "-target", tg, app)
			if err != nil || !strings.Contains(ir, o) {
				t.Errorf("emit -backend=llvm -target %s: %v", tg, err)
			}
		}
	}
	// No file gives FreeBSD its platform(): an error, not the host's file.
	if out, err := deox(t, cache, nil, "check", "-target", "freebsd/amd64", app); err == nil || !strings.Contains(out, "platform") {
		t.Errorf("check -target freebsd/amd64: %v\n%s", err, out)
	}
}

// TestTargetErrors: what the driver refuses, and how it says so.
func TestTargetErrors(t *testing.T) {
	cache := t.TempDir()
	f := foreign().String()
	cases := []struct {
		args []string
		env  []string
		want []string
	}{
		{args: []string{"check", "-target", "plan9/amd64", "testdata/debug.dx"}, want: []string{`unknown operating system "plan9"`, "linux"}},
		{args: []string{"build", "-target", "linux/mips", "testdata/debug.dx"}, want: []string{`unknown architecture "mips"`, "riscv64"}},
		{args: []string{"build", "-target", "linux/riscv32", "testdata/debug.dx"}, want: []string{"riscv32 is built freestanding only", "none/riscv32"}},
		{args: []string{"build", "-target", "linux", "testdata/debug.dx"}, want: []string{"is not OS/ARCH", "linux/arm64"}},
		{args: []string{"check", "testdata/debug.dx"}, env: []string{"DEOX_ARCH=mips"}, want: []string{"DEOX_ARCH", `unknown architecture "mips"`}},
		{args: []string{"test", "-target", f, "../../std/encoding/hex"}, want: []string{"deox test builds the tests and runs them", f, target.Host().String(), "android, through adb", "iossimulator, through simctl", "deox check -target " + f}},
		{args: []string{"test", "-v", "-target=" + f, "../../std/encoding/hex"}, want: []string{"deox test builds the tests and runs them"}},
		{args: []string{"test", "../../std/encoding/hex"}, env: []string{"DEOX_OS=openbsd"}, want: []string{"deox test builds the tests and runs them", "openbsd/"}},
	}
	for _, c := range cases {
		out, err := deox(t, cache, c.env, c.args...)
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 {
			t.Errorf("%v %v: want exit status 2, got %v\n%s", c.env, c.args, err, out)
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%v %v: the message does not mention %q:\n%s", c.env, c.args, w, out)
			}
		}
	}
	// The host as the target of test is a plain test run.
	if out, err := deox(t, cache, nil, "test", "-target", target.Host().String(), "../../std/encoding/hex"); err != nil {
		t.Errorf("test -target host: %v\n%s", err, out)
	}
}

// failingCC writes a compiler that prints text and fails, under a name
// with or without clang in it.
func failingCC(t *testing.T, name, text string) string {
	t.Helper()
	cc := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(cc, []byte("#!/bin/sh\ncat <<'EOF' >&2\n"+text+"\nEOF\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return cc
}

// TestCrossBuildSaysWhatIsMissing: a cross build that cannot work fails
// before compiling anything, with what is missing and how to provide it
// ahead of the compiler's own words.
func TestCrossBuildSaysWhatIsMissing(t *testing.T) {
	cache := t.TempDir()
	bin := filepath.Join(t.TempDir(), "prog")

	// A clang with no sysroot, as clang reports it.
	noHeaders := "In file included from probe.c:1:\n/usr/include/stdio.h:28:10: fatal error: 'bits/libc-header-start.h' file not found\n1 error generated."
	// For a Mac that is not this machine: on Apple silicon the target
	// named is the Intel one, or the build would be a plain build, which
	// asks the compiler nothing beforehand.
	mac := target.Target{OS: "darwin", Arch: "arm64"}
	if mac.IsHost() {
		mac.Arch = "amd64"
	}
	out, err := deox(t, cache, []string{"CC=" + failingCC(t, "fake-clang", noHeaders)}, "build", "-target", mac.String(), "-o", bin, "testdata/debug.dx")
	if err == nil {
		t.Fatalf("the build succeeded:\n%s", out)
	}
	for _, w := range []string{"cannot build for " + mac.String(), "--target=" + mac.Triple(), "does not find the C library headers of the target", "-sysroot DIR", "$DEOX_SYSROOT", "macOS SDK", "install zig", "zig cc -target " + mac.ZigTriple(), "The compiler said:", "bits/libc-header-start.h"} {
		if !strings.Contains(out, w) {
			t.Errorf("no headers: the message does not mention %q:\n%s", w, out)
		}
	}
	if i, j := strings.Index(out, "cannot build for"), strings.Index(out, "fatal error"); i < 0 || j < i {
		t.Errorf("the explanation must come before the compiler's output:\n%s", out)
	}
	if _, err := os.Stat(bin); err == nil {
		t.Errorf("a failed build left an executable")
	}

	// No such compiler.
	out, err = deox(t, cache, []string{"CC=/nonexistent/aarch64-linux-gnu-gcc"}, "build", "-target", foreign().String(), "-o", bin, "testdata/debug.dx")
	if err == nil || !strings.Contains(out, "is not installed or not on PATH") || !strings.Contains(out, "/nonexistent/aarch64-linux-gnu-gcc") {
		t.Errorf("missing compiler: %v\n%s", err, out)
	}

	// The system compiler standing in for a musl one: its headers are
	// glibc's, which the build must refuse, not link against.
	if h := target.Host(); h.OS == "linux" {
		cc, _ := wrapperCC(t)
		out, err = deox(t, cache, []string{"CC=" + cc}, "build", "-target", "linux-musl/"+h.Arch, "-o", bin, "testdata/debug.dx")
		if isMusl(t) {
			t.Log("this machine's C library is musl; the glibc refusal is not tested")
		} else if err == nil || !strings.Contains(out, "belong to another system") || !strings.Contains(out, "musl") {
			t.Errorf("glibc headers for a musl target: %v\n%s", err, out)
		}
	}
}

// isMusl reports whether the system compiler's C library is not glibc.
func isMusl(t *testing.T) bool {
	t.Helper()
	cmd := exec.Command("cc", "-E", "-x", "c", "-")
	cmd.Stdin = strings.NewReader("#include <features.h>\n#ifdef __GLIBC__\nis_glibc\n#endif\n")
	out, err := cmd.Output()
	return err == nil && !strings.Contains(string(out), "is_glibc")
}

// TestExplainLink: the linker failures of a clang without the target's
// linker or libraries, as clang 18 and lld report them, each named for
// what it is.
func TestExplainLink(t *testing.T) {
	failed := &exec.ExitError{}
	cases := []struct {
		target string
		out    string
		want   []string
	}{
		{"linux/arm64", "/usr/bin/ld: unrecognised emulation mode: aarch64linux\nSupported emulations: elf_x86_64 elf32_x86_64 elf_i386\nclang: error: linker command failed with exit code 1 (use -v to see invocation)",
			[]string{"cannot link for linux/arm64", "does not write programs for the target", "lld", "aarch64-linux-gnu-ld"}},
		{"darwin/arm64", "/usr/bin/ld: unrecognised emulation mode: llvm\nclang: error: linker command failed with exit code 1",
			[]string{"cannot link for darwin/arm64", "ld64.lld"}},
		{"linux/arm64", "ld.lld: error: cannot open Scrt1.o: No such file or directory\nld.lld: error: cannot open crti.o: No such file or directory\nld.lld: error: unable to find library -lgcc\nld.lld: error: unable to find library -lc\nclang: error: linker command failed with exit code 1",
			[]string{"cannot link for linux/arm64", "every unit compiled", "Scrt1.o, crti.o, -lgcc, -lc", "libc6-dev-arm64-cross", "-sysroot DIR"}},
		{"darwin/arm64", "ld64.lld: error: library not found for -lSystem\nclang: error: linker command failed with exit code 1",
			[]string{"cannot link for darwin/arm64", "-lSystem", "macOS SDK"}},
		{"openbsd/amd64", "ld.lld: error: cannot open crt0.o: No such file or directory\nld.lld: error: unable to find library -lcompiler_rt",
			[]string{"cannot link for openbsd/amd64", "crt0.o, -lcompiler_rt", "base and comp sets of an OpenBSD release"}},
	}
	for _, c := range cases {
		tg, err := target.Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		if tg.IsHost() {
			continue
		}
		tc := selectToolchain(tg, "", fakeEnv(nil))
		got := tc.explain("link", failed, c.out)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: the explanation does not mention %q:\n%s", c.target, w, got)
			}
		}
		if !strings.Contains(got, "The compiler said:") || !strings.Contains(got, strings.Split(c.out, "\n")[0]) {
			t.Errorf("%s: the linker's own output is not shown:\n%s", c.target, got)
		}
	}
	// An undefined symbol is the program's business, not a missing
	// toolchain: the linker's report is passed on as it is.
	tc := selectToolchain(foreign(), "", fakeEnv(nil))
	raw := "ld.lld: error: undefined symbol: frobnicate\n>>> referenced by u1.c"
	if got := tc.explain("link", failed, raw); got != raw {
		t.Errorf("an undefined symbol was explained away:\n%s", got)
	}
}

// crossRunner returns the program that runs binaries of tg here (a
// qemu user-mode emulator), or "".
func crossRunner(tg target.Target) string {
	arch := tg.CArch()
	for _, name := range []string{"qemu-" + arch + "-static", "qemu-" + arch} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// TestCrossBuildRuns builds programs for the other Linux architecture
// with whatever cross toolchain this machine has and runs them under
// qemu's user-mode emulation: the selftest of examples/sum.dx, which
// hashes in parallel tasks over channels, and the task and channel
// examples. It is skipped, saying why, where the toolchain or the
// emulator is missing; nothing else here runs the other architecture's
// context switch.
//
// The same for the other architecture's musl, linux-musl/ARCH, which
// zig cc builds with the musl it carries (statically linked, so qemu
// needs no sysroot to run it), and for linux/riscv64 and
// linux-musl/riscv64 (docs/targets.md), under both backends.
// The inline assembly of docs/asm.md runs here for the other
// architecture, as TestPrograms runs it for this one, and so does
// ok/simd.dx (docs/simd.md).
func TestCrossBuildRuns(t *testing.T) {
	slow(t, "cross-builds for the other architecture and runs the result under qemu")
	if target.Host().OS != "linux" {
		t.Skip("cross-running is tested from Linux")
	}
	glibc := foreign()
	musl := glibc
	musl.Libc = "musl"
	riscv := target.Target{OS: "linux", Arch: "riscv64"}
	riscvMusl := riscv
	riscvMusl.Libc = "musl"
	// armv7, 32-bit, under the C backend alone (docs/targets.md, step 8).
	arm := target.Target{OS: "linux", Arch: "arm"}
	// i386, natively on an x86-64 host (step 9).
	i386 := target.Target{OS: "linux", Arch: "386"}
	for _, tg := range []target.Target{glibc, musl, riscv, riscvMusl, arm, i386} {
		t.Run(tg.String(), func(t *testing.T) { crossBuildRuns(t, tg) })
	}
}

// crossRunArgs is what runs a program built for tg on this machine,
// and its arguments for a binary: qemu's user-mode emulator with the
// target's libraries, or for 386 on an x86-64 host the cross C
// library's dynamic linker. The runner is "" when none is installed.
func crossRunArgs(tg target.Target) (string, func(bin string) []string) {
	// Debian's cross packages keep the target's libraries under usr/TRIPLE.
	sysrootDir := filepath.Join("/", os.Getenv("DEOX_SYSROOT"), "usr", tg.Triple())
	runner := crossRunner(tg)
	runArgs := func(bin string) []string { return []string{"-L", sysrootDir, bin} }
	if tg.Arch == "386" {
		runner = qemuUser("i386")
		if target.Host().Arch == "amd64" {
			// x86-64 runs it itself, through the cross C library's
			// dynamic linker.
			runner = filepath.Join(sysrootDir, "lib", "ld-linux.so.2")
			if _, err := os.Stat(runner); err != nil {
				runner = ""
			}
			runArgs = func(bin string) []string {
				return []string{"--library-path", filepath.Join(sysrootDir, "lib"), bin}
			}
		}
	}
	return runner, runArgs
}

func crossBuildRuns(t *testing.T, tg target.Target) {
	cache := sharedCache(t)
	dir := t.TempDir()
	hello := filepath.Join(dir, "sum")
	out, err := deox(t, cache, nil, "build", "-target", tg.String(), "-o", hello, "../../examples/sum.dx")
	if err != nil {
		if strings.Contains(out, "cannot build for") || strings.Contains(out, "cannot link for") {
			t.Skipf("no cross toolchain for %s on this machine:\n%s", tg, firstLines(out, 2))
		}
		t.Fatalf("build for %s: %v\n%s", tg, err, out)
	}
	// The executable is the target's, whatever runs it.
	want := map[string]string{"amd64": "x86-64", "arm64": "aarch64", "riscv64": "risc-v", "arm": "arm", "386": "80386"}[tg.Arch]
	if fileOut, err := exec.Command("file", "-b", hello).Output(); err == nil && !strings.Contains(strings.ToLower(string(fileOut)), want) {
		t.Errorf("the executable built for %s is: %s", tg, fileOut)
	}
	runner, runArgs := crossRunArgs(tg)
	if runner == "" {
		t.Skipf("built for %s, but nothing is installed to run it (qemu's user-mode emulator, or the target's C library)", tg)
	}
	run := func(bin string, args ...string) (string, error) {
		cmd := exec.Command(runner, append(runArgs(bin), args...)...)
		cmd.Dir = dir
		o, err := cmd.CombinedOutput()
		return string(o), err
	}
	got, err := run(hello, "selftest")
	if err != nil || !strings.Contains(got, "one worker agrees: true") || !strings.Contains(got, "after a change and a removal: false") {
		t.Errorf("sum selftest for %s under %s: %v\n%s", tg, filepath.Base(runner), err, got)
	}
	// The same programs, built for this machine, say what the output must be.
	// The backends that build for tg: both, the LLVM backend's IR laid
	// out at the target's pointer width (docs/microcontrollers.md, step 2).
	backends := []string{"c", "llvm"}
	for _, ex := range []string{"sum", "pipe", "sim", "debug", "inlineasm", "floatstructs", "tensorkernels", "simd"} {
		if tg.Arch == "386" && (ex == "floatstructs" || ex == "tensorkernels") {
			// i386 returns C's float complex in edx:eax and a struct of two
			// floats through memory, so the one is not the other there;
			// and its libm's exp, which softmax calls, is its own, within
			// an ulp of the others, not their bits.
			continue
		}
		src := "../../examples/" + ex + ".dx"
		switch ex {
		case "debug":
			src = "testdata/debug.dx"
		case "simd":
			// docs/simd.md: NEON's vectors and RISC-V's lanes, under
			// both backends.
			src = "../../internal/checker/testdata/ok/simd.dx"
		case "inlineasm":
			// docs/asm.md: the other architecture's blocks.
			src = "../../internal/cgen/testdata/inlineasm.dx"
		case "floatstructs":
			// docs/games.md, step 3: structs of floats by value against
			// the other architecture's libm.
			src = "../../internal/checker/testdata/ok/floatstructs.dx"
		case "tensorkernels":
			// docs/tensors.md, step 4: std/tensor's vector kernels give
			// this machine's bits on the other architecture.
			src = "../../internal/checker/testdata/ok/tensorkernels.dx"
		}
		native, cross := filepath.Join(dir, ex+"-native"), filepath.Join(dir, ex+"-cross")
		if out, err := deox(t, cache, nil, "build", "-o", native, src); err != nil {
			t.Fatalf("%s: %v\n%s", ex, err, out)
		}
		for _, backend := range backends {
			if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", tg.String(), "-o", cross, src); err != nil {
				t.Errorf("%s for %s (%s backend): %v\n%s", ex, tg, backend, err, out)
				continue
			}
			if ex == "debug" {
				// It panics on purpose; the trace must name the program's
				// functions. A release build may inline inner into outer,
				// as TestPanicTrace allows: outer and worker are the frames
				// the trace cannot lose.
				got, _ := run(cross, "task")
				if !strings.Contains(got, "panic: boom") || !strings.Contains(got, "outer") || !strings.Contains(got, "worker") {
					t.Errorf("debug for %s (%s backend): the panic trace is:\n%s", tg, backend, got)
				}
				continue
			}
			wantOut, werr := exec.Command(native, "selftest").CombinedOutput()
			got, err := run(cross, "selftest")
			if (err == nil) != (werr == nil) || got != string(wantOut) {
				t.Errorf("%s for %s (%s backend) under %s: %v\n%s\nnative (%v):\n%s", ex, tg, backend, filepath.Base(runner), err, got, werr, wantOut)
			}
		}
	}
	// The 16-bit floats (docs/f16.md): the other architecture's
	// conversions, its instructions or the runtime's, give this one's
	// bits under both backends.
	// ok/simdhalf.dx is their lanes (step 3).
	for _, name := range []string{"half", "simdhalf"} {
		half := "../../internal/checker/testdata/ok/" + name + ".dx"
		native := filepath.Join(dir, name+"-native")
		if out, err := deox(t, cache, nil, "build", "-o", native, half); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		wantOut, werr := exec.Command(native).CombinedOutput()
		if werr != nil {
			t.Fatalf("%s, built for this machine: %v\n%s", name, werr, wantOut)
		}
		for _, backend := range backends {
			if backend == "llvm" && tg.Arch == "riscv64" {
				continue
			}
			cross := filepath.Join(dir, name+"-"+backend)
			if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", tg.String(), "-o", cross, half); err != nil {
				t.Errorf("%s for %s (%s backend): %v\n%s", name, tg, backend, err, out)
				continue
			}
			if got, err := run(cross); err != nil || got != string(wantOut) {
				t.Errorf("%s for %s (%s backend) under %s: %v\n%s\nnative:\n%s", name, tg, backend, filepath.Base(runner), err, got, wantOut)
			}
		}
	}
}
