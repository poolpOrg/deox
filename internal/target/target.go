// Package target names the platform a program is compiled for: an
// operating system and an architecture, as Go's GOOS/GOARCH do (SPEC
// §8.5, §10). The zero Target is the host, so everything that takes one
// builds for the machine it runs on unless told otherwise.
package target

import (
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
)

// Target is an operating system, an architecture and, on Linux, an
// optional C library. An empty OS or Arch stands for the host's.
type Target struct {
	OS   string // darwin, ios, iossimulator, linux, android, openbsd, freebsd, netbsd, windows, wasi, or none
	Arch string // amd64, arm64, riscv64 (with linux, the BSDs and none), arm (with linux and none), 386 (with linux alone), riscv32 (with none alone), or wasm32 (with wasi alone)
	// Libc is "" for the system's usual C library (glibc on Linux) or
	// "musl". It chooses the C toolchain's triple and separates the
	// object cache; file selection and @build do not see it, because no
	// source file differs by C library: the runtime asks the C
	// preprocessor, which knows.
	Libc string
	// Board is "" or a chip or core of a freestanding target whose ISA,
	// and for a chip its memory map and image, the build follows: for
	// none/riscv32 "esp32c3", "esp32c6" or "esp32h2", for none/arm the
	// cores "cortexm0p" and "cortexm33" (docs/microcontrollers.md, step
	// 4). Like Libc it is a qualifier of the OS, written
	// none-esp32c6/riscv32, and file selection and @build do not see it:
	// a chip's program is none/riscv32's.
	Board string
}

// Boards are the chips and cores a freestanding target may name, by
// architecture. none/arm alone is the Cortex-M4.
var Boards = map[string][]string{
	"riscv32": {"esp32c3", "esp32c6", "esp32h2"},
	"arm":     {"cortexm0p", "cortexm33"},
}

var knownOS = map[string]bool{"darwin": true, "linux": true, "android": true, "ios": true, "iossimulator": true, "openbsd": true, "freebsd": true, "netbsd": true, "windows": true, "none": true, "wasi": true}
var knownArch = map[string]bool{"amd64": true, "arm64": true, "riscv64": true, "wasm32": true, "arm": true, "riscv32": true, "386": true}

// Pairs says whether an OS and an architecture make a target: WASI is
// WebAssembly's, and WebAssembly has no other system here; riscv64 is
// Linux's, the BSDs' and freestanding's, not macOS's or Windows', which
// have no port to it (docs/targets.md).
func Pairs(os, arch string) bool {
	if os == "android" {
		// The NDK's ABIs that deox has a context switch for.
		return arch == "amd64" || arch == "arm64"
	}
	if os == "ios" || os == "iossimulator" {
		// Every device Apple still updates, and the simulator of an
		// Apple silicon Mac.
		return arch == "arm64"
	}
	if arch == "riscv64" {
		return os == "linux" || os == "freebsd" || os == "openbsd" || os == "netbsd" || os == "none"
	}
	if arch == "arm" {
		// An armv7 Linux, and freestanding a Cortex-M4.
		return os == "linux" || os == "none"
	}
	if arch == "riscv32" {
		// rv32imac, a microcontroller's, freestanding.
		return os == "none"
	}
	if arch == "386" {
		// i686 Linux with SSE2 (docs/targets.md, step 9).
		return os == "linux"
	}
	return (os == "wasi") == (arch == "wasm32")
}

// AndroidAPI is the Android API level every android target is built
// for (docs/mobile.md): 29, Android 10, the first with ELF thread-local
// storage, which the runtime's __thread variables want in a shared
// library. Fixed, as the iOS minimum is.
const AndroidAPI = 29

// IOSVersion is the iOS release every ios and iossimulator target is
// built for (docs/mobile.md): 15, which covers every device Apple
// still updates. Fixed, as the Android level is.
const IOSVersion = "15.0"

// Implies is what an operating system also is, for file selection and
// @build, as in Go: Android is Linux with another C library, so a
// _linux file builds for it and os == "linux" holds there; iOS is
// Darwin with another SDK, and its simulator is iOS.
func Implies(os string) string {
	switch os {
	case "android":
		return "linux"
	case "ios":
		return "darwin"
	case "iossimulator":
		return "ios"
	}
	return ""
}

// IsOS reports whether t is the operating system name, itself or by
// what it implies: an android target is linux too, an iossimulator one
// ios and darwin.
func (t Target) IsOS(name string) bool {
	if name == "" {
		return false
	}
	for o := t.Resolve().OS; o != ""; o = Implies(o) {
		if o == name {
			return true
		}
	}
	return false
}

// Family is the system t is at the end of what it implies: linux for
// android, darwin for ios and iossimulator, the system itself for the
// others. What the toolchain and the object format follow.
func (t Target) Family() string {
	o := t.Resolve().OS
	for Implies(o) != "" {
		o = Implies(o)
	}
	return o
}

// KnownOS reports whether name is an operating system a file suffix or
// a build condition may name.
func KnownOS(name string) bool { return knownOS[name] }

// KnownArch reports whether name is an architecture a file suffix or a
// build condition may name.
func KnownArch(name string) bool { return knownArch[name] }

// OSNames returns the known operating systems, sorted.
func OSNames() []string { return sortedKeys(knownOS) }

// ArchNames returns the known architectures, sorted.
func ArchNames() []string { return sortedKeys(knownArch) }

func sortedKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// All returns every known OS/architecture pair, sorted, without the C
// library variants.
func All() []Target {
	var out []Target
	for _, o := range OSNames() {
		for _, a := range ArchNames() {
			if Pairs(o, a) {
				out = append(out, Target{OS: o, Arch: a})
			}
		}
	}
	return out
}

// Host is the platform this compiler runs on.
func Host() Target {
	return Target{OS: runtime.GOOS, Arch: runtime.GOARCH}
}

// Resolve fills an empty OS or Arch with the host's.
func (t Target) Resolve() Target {
	if t.OS == "" {
		t.OS = runtime.GOOS
	}
	if t.Arch == "" {
		t.Arch = runtime.GOARCH
	}
	return t
}

// IsFreestanding reports whether t is none/ARCH: no operating system
// and no C library under the program, which is built as an object for
// a host to link in (docs/freestanding.md).
func (t Target) IsFreestanding() bool { return t.OS == "none" }

// IsWasm reports whether t is wasi/wasm32: WebAssembly with WASI as its
// host, run by wasmtime or another runtime (docs/freestanding.md).
func (t Target) IsWasm() bool { return t.OS == "wasi" }

// FreeRuntime reports whether t is built on the freestanding runtime
// (deox_free.h): none/ARCH, and wasi/wasm32, which adds the system WASI
// gives and tasks on one thread over it. The host calls dx_start; the
// system's packages a target does not have have no file there.
func (t Target) FreeRuntime() bool { return t.IsFreestanding() || t.IsWasm() }

// NoTasks reports whether t has no tasks: none/ARCH, where the checker
// refuses spawn and channels.
func (t Target) NoTasks() bool { return t.IsFreestanding() }

// IsHost reports whether a program built for t runs on this machine as
// a plain build's does: same system, same architecture, the system's
// own C library.
func (t Target) IsHost() bool {
	return t.Resolve() == Host()
}

// String is the form Parse reads: OS/ARCH, OS-LIBC/ARCH, or
// none-BOARD/ARCH.
func (t Target) String() string {
	t = t.Resolve()
	if t.Libc != "" {
		return t.OS + "-" + t.Libc + "/" + t.Arch
	}
	if t.Board != "" {
		return t.OS + "-" + t.Board + "/" + t.Arch
	}
	return t.OS + "/" + t.Arch
}

// Parse reads OS/ARCH, where OS may carry a C library as in
// linux-musl, or a chip as in none-esp32c6. linux-gnu is linux.
func Parse(s string) (Target, error) {
	osPart, arch, ok := strings.Cut(s, "/")
	if !ok || osPart == "" || arch == "" || strings.Contains(arch, "/") {
		return Target{}, fmt.Errorf("target %q is not OS/ARCH, as in linux/arm64 (known: %s)", s, knownList())
	}
	osName, libc, hasLibc := strings.Cut(osPart, "-")
	if !knownOS[osName] {
		return Target{}, fmt.Errorf("target %q: unknown operating system %q%s (known: %s)", s, osName, meant(osName, OSNames()), strings.Join(OSNames(), ", "))
	}
	if !knownArch[arch] {
		return Target{}, fmt.Errorf("target %q: unknown architecture %q%s (known: %s)", s, arch, meant(arch, ArchNames()), strings.Join(ArchNames(), ", "))
	}
	if !Pairs(osName, arch) {
		if arch == "riscv64" {
			return Target{}, fmt.Errorf("target %q: riscv64 is built for linux, freebsd, openbsd, netbsd and none only (as in linux/riscv64)", s)
		}
		if arch == "arm" {
			return Target{}, fmt.Errorf("target %q: arm is built for linux (armv7) and none (a Cortex-M4) only: linux/arm, none/arm", s)
		}
		if arch == "riscv32" {
			return Target{}, fmt.Errorf("target %q: %s is built freestanding only, for a microcontroller: none/%s", s, arch, arch)
		}
		if arch == "386" {
			return Target{}, fmt.Errorf("target %q: 386 is built for linux only: linux/386", s)
		}
		return Target{}, fmt.Errorf("target %q: %s does not run on %s (WebAssembly is wasi/wasm32)", s, osName, arch)
	}
	board := ""
	switch {
	case !hasLibc:
	case osName == "linux" && libc == "gnu":
		libc = ""
	case osName == "linux" && libc == "musl":
	case osName == "none":
		if !slices.Contains(Boards[arch], libc) {
			if len(Boards[arch]) == 0 {
				return Target{}, fmt.Errorf("target %q: no chip is known for none/%s; build for none/%s", s, arch, arch)
			}
			return Target{}, fmt.Errorf("target %q: unknown chip %q for none/%s (known: %s)", s, libc, arch, boardList(arch))
		}
		board, libc = libc, ""
	default:
		return Target{}, fmt.Errorf("target %q: unknown C library %q for %s (only linux has a choice: linux/%s or linux-musl/%s)", s, libc, osName, arch, arch)
	}
	return Target{OS: osName, Arch: arch, Libc: libc, Board: board}, nil
}

// boardList names arch's chips as targets.
func boardList(arch string) string {
	var out []string
	for _, b := range Boards[arch] {
		out = append(out, "none-"+b+"/"+arch)
	}
	return strings.Join(out, ", ")
}

func knownList() string {
	var names []string
	for _, t := range All() {
		names = append(names, t.String())
	}
	return strings.Join(names, ", ") + ", linux-musl/ARCH, the chips " + boardList("riscv32") + ", and the cores " + boardList("arm")
}

// MaxScalarAlign is the most a scalar is aligned to inside a struct, or
// 0 for its own size: the i386 System V ABI aligns the 8-byte numbers
// to 4 there.
func (t Target) MaxScalarAlign() int64 {
	if t.Resolve().Arch == "386" {
		return 4
	}
	return 0
}

// PointerBits is the width of a pointer on the target: 64, but for
// wasm32's 32. Every architecture is little-endian.
func (t Target) PointerBits() int {
	switch t.Resolve().Arch {
	case "amd64", "arm64", "riscv64":
		return 64
	case "wasm32", "arm", "riscv32", "386":
		return 32
	}
	return 0
}

// SizeBits is the width of `size` on the target: 64 on every one, the
// 32-bit wasm32 included, where the runtime keeps it a uint64_t wider
// than C's size_t, so that a program means the same everywhere. The
// code generators assume it and check it here rather than silently.
func (t Target) SizeBits() int {
	if t.PointerBits() == 0 {
		return 0
	}
	return 64
}

// CArch is the architecture as a C toolchain's triple spells it, which
// is also how clang names its runtime libraries.
func (t Target) CArch() string { return t.cArch() }

// cArch is the architecture as a C toolchain's triple spells it.
func (t Target) cArch() string {
	if t.Arch == "arm64" {
		return "aarch64"
	}
	if t.Arch == "wasm32" || t.Arch == "riscv64" || t.Arch == "riscv32" {
		return t.Arch
	}
	if t.Arch == "arm" && t.OS == "none" {
		// A Cortex-M runs Thumb alone: the M4's ARMv7E-M, the M0+'s
		// ARMv6-M and the M33's ARMv8-M Mainline.
		switch t.Board {
		case "cortexm0p":
			return "thumbv6m"
		case "cortexm33":
			return "thumbv8m.main"
		}
		return "thumbv7em"
	}
	if t.Arch == "arm" {
		return "arm"
	}
	if t.Arch == "386" {
		return "i686"
	}
	return "x86_64"
}

// Triple is the target as clang's --target wants it.
func (t Target) Triple() string {
	t = t.Resolve()
	switch t.OS {
	case "linux":
		if t.Arch == "arm" {
			// The hard-float EABI's, as Debian names its armhf.
			if t.Libc == "musl" {
				return "arm-linux-musleabihf"
			}
			return "arm-linux-gnueabihf"
		}
		if t.Libc == "musl" {
			return t.cArch() + "-linux-musl"
		}
		return t.cArch() + "-linux-gnu"
	case "android":
		return fmt.Sprintf("%s-linux-android%d", t.cArch(), AndroidAPI)
	case "darwin":
		// Apple spells the architecture arm64, and clang follows.
		if t.Arch == "arm64" {
			return "arm64-apple-macos"
		}
		return "x86_64-apple-macos"
	case "ios":
		return "arm64-apple-ios" + IOSVersion
	case "iossimulator":
		return "arm64-apple-ios" + IOSVersion + "-simulator"
	case "windows":
		// The mingw-w64 toolchain: the generated C is GNU C, which
		// Microsoft's compiler does not read.
		return t.cArch() + "-w64-mingw32"
	case "none":
		if t.Arch == "arm" {
			if t.Board == "cortexm0p" {
				// No floating-point unit: the soft-float EABI.
				return t.cArch() + "-unknown-none-eabi"
			}
			return t.cArch() + "-unknown-none-eabihf"
		}
		return t.cArch() + "-unknown-none"
	case "wasi":
		return "wasm32-wasip1"
	}
	return t.cArch() + "-unknown-" + t.OS
}

// ExeSuffix is what the target's executables are named with: ".exe" on
// Windows, nothing elsewhere.
func (t Target) ExeSuffix() string {
	switch t.Resolve().OS {
	case "windows":
		return ".exe"
	case "wasi":
		return ".wasm"
	}
	return ""
}

// ZigTriple is the target as `zig cc -target` wants it, or "" for a
// system zig is not relied on to carry a C library for.
func (t Target) ZigTriple() string {
	t = t.Resolve()
	switch t.OS {
	case "linux":
		if t.Arch == "arm" {
			if t.Libc == "musl" {
				return "arm-linux-musleabihf"
			}
			return "arm-linux-gnueabihf"
		}
		if t.Arch == "386" {
			// zig spells i386 x86.
			if t.Libc == "musl" {
				return "x86-linux-musl"
			}
			return "x86-linux-gnu"
		}
		if t.Libc == "musl" {
			return t.cArch() + "-linux-musl"
		}
		return t.cArch() + "-linux-gnu"
	case "darwin":
		return t.cArch() + "-macos"
	case "windows":
		return t.cArch() + "-windows-gnu"
	case "none":
		if t.Arch == "arm" {
			if t.Board == "cortexm0p" {
				return "thumb-freestanding-eabi"
			}
			return "thumb-freestanding-eabihf"
		}
		return t.cArch() + "-freestanding-none"
	case "wasi":
		return "wasm32-wasi"
	}
	return ""
}

// meant is "; did you mean NAME?" for the one of names a single edit
// from word (amd65, linx), or "".
func meant(word string, names []string) string {
	found := ""
	for _, n := range names {
		if oneEdit(word, n) {
			if found != "" {
				return ""
			}
			found = n
		}
	}
	if found == "" {
		return ""
	}
	return "; did you mean " + found + "?"
}

// oneEdit reports whether a and b differ by one insertion, deletion,
// substitution or swap of neighbours.
func oneEdit(a, b string) bool {
	if a == b {
		return false
	}
	if len(a) == len(b) {
		diff := []int{}
		for i := range a {
			if a[i] != b[i] {
				diff = append(diff, i)
			}
		}
		return len(diff) == 1 || len(diff) == 2 && diff[1] == diff[0]+1 && a[diff[0]] == b[diff[1]] && a[diff[1]] == b[diff[0]]
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) != 1 {
		return false
	}
	for i := 0; i < len(b); i++ {
		if b[:i]+b[i+1:] == a {
			return true
		}
	}
	return false
}
