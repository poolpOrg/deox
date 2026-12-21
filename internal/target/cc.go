package target

import (
	"os"
	"os/exec"
	"strings"
)

// What the C compiler is told for a target on top of every build's
// flags. The driver and the test runner both compile the runtime, and
// both ask here.

// CFlags are the compiler flags the target needs. On every target,
// MathFlags. On Windows: mingw's own printf and scanf, which know %lld
// and %zu whatever C runtime the program is linked with, and the
// Windows 10 API (GetSystemTimePreciseAsFileTime, the flags of
// CreateSymbolicLinkW).
func (t Target) CFlags() []string {
	flags := MathFlags()
	if t.IsFreestanding() {
		return append(flags, FreestandingFlags(t)...)
	}
	if t.IsWasm() {
		// getpid is wasi-libc's emulation: WASI has no processes.
		// -msimd128: a Simd is WebAssembly's 128-bit vectors, which
		// wasmtime and the browsers have run since 2023, not lanes
		// clang scalarises (docs/simd.md).
		return append(flags, "-msimd128", "-DDX_FREESTANDING=1", "-DDX_NO_VEC=1", "-DDX_WASI=1", "-D_WASI_EMULATED_GETPID")
	}
	if t.Resolve().OS == "windows" {
		flags = append(flags, "-D__USE_MINGW_ANSI_STDIO=1", "-D_WIN32_WINNT=0x0A00")
	}
	if r := t.Resolve(); r.OS == "linux" && r.Arch == "386" {
		// i686 with SSE2's floats, not the x87's wider ones, so that a
		// double is rounded as everywhere else; 64-bit files and times.
		flags = append(flags, "-march=i686", "-msse2", "-mfpmath=sse", "-D_FILE_OFFSET_BITS=64", "-D_TIME_BITS=64")
	}
	if r := t.Resolve(); r.OS == "linux" && r.Libc == "musl" && r.Arch == "arm64" {
		// Atomics inline, as none/arm64's are (#1930): gcc on an arm64
		// machine compiles an atomic read-modify-write as a call to
		// libgcc's __aarch64_* helpers, whose initialiser asks glibc's
		// private __getauxval for the CPU's features, which musl does not
		// have (getauxval is musl's), so the link fails (#1960). Inline,
		// they are the ARMv8.0 exclusives, every arm64 core's; what is
		// given up is the helpers' choice of LSE at run time on a core
		// that has it. The runtime's atomics are mostly loads and stores,
		// the same instructions either way; its read-modify-writes and
		// compare-and-swaps (a shared handle's count, a mutex's state,
		// the scheduler's runnext, a select's fired flag) become
		// exclusives loops where LSE takes one instruction: about the
		// same uncontended, slower when many cores take the same count
		// at once. A program that wants LSE says -march=armv8.1-a through
		// $DEOX_CFLAGS, which makes them LSE unconditionally: that binary
		// dies of an illegal instruction on an ARMv8.0 core (a
		// Cortex-A53 or A72, a Raspberry Pi 3 or 4). glibc's linux/arm64
		// keeps the outline helpers.
		flags = append(flags, "-mno-outline-atomics")
	}
	if r := t.Resolve(); r.OS == "linux" && r.Arch == "arm" {
		// armv7 with VFPv3 and the hard-float convention, Thumb-2:
		// Debian's armhf, whatever level a compiler defaults to.
		flags = append(flags, "-march=armv7-a", "-mfpu=vfpv3-d16", "-mfloat-abi=hard", "-mthumb")
		// A 32-bit C library's off_t and time_t are 32 bits unless asked:
		// files past 2 GiB and times past 2038 are a size's and an
		// offset's, as SPEC 4.1 says.
		flags = append(flags, "-D_FILE_OFFSET_BITS=64", "-D_TIME_BITS=64")
	}
	return flags
}

// ArchFlags are the -m flags of CFlags: the machine and its calling
// convention (i686's SSE2 floats, armv7's VFP and hard floats, wasm's
// 128-bit vectors), which the LLVM backend's IR unit is compiled with
// too, so that its code and the C unit's agree.
func (t Target) ArchFlags() []string {
	var out []string
	for _, f := range t.CFlags() {
		if strings.HasPrefix(f, "-m") {
			out = append(out, f)
		}
	}
	return out
}

// CPULevel reports whether level is an x86-64 level that deox build
// -cpu takes: the C compiler's -march and the IR's target-cpu, which
// the runtime checks the CPU for before main (docs/simd.md, Targets).
func CPULevel(level string) bool {
	switch level {
	case "x86-64-v2", "x86-64-v3", "x86-64-v4":
		return true
	}
	return false
}

// FreestandingFlags are what a none target's code is compiled with: no
// C library and no assumption about one, no red zone below the stack
// pointer, which an interrupt would write over, frame pointers for a
// host that walks stacks itself, and no stack protector, which needs a
// guard the host may not have (docs/freestanding.md). Floats use the
// vector registers, as the ABI says: a kernel that does not save them
// on entry adds -mgeneral-regs-only through $DEOX_CFLAGS, and then a
// program that computes with floats does not compile. On riscv64, the
// hosted target's rv64gc and lp64d rather than a bare-metal compiler's
// rv64imac and soft floats, and the medany code model, since a kernel
// is linked above the 2 GiB that the default model reaches. On arm, a
// Cortex-M4 with its single-precision FPU, the hard-float convention;
// on riscv32, rv32imac with soft floats (docs/targets.md, step 7). On
// arm64, atomics inline: gcc on an arm64 Linux machine, and clang when it
// finds that machine's libgcc, call libgcc's outline helpers
// (__aarch64_ldadd8_acq_rel and the rest) by default, which choose
// between LSE and the ARMv8.0 exclusives by asking the C library for the
// CPU's features, and a freestanding host has neither (#1930). The
// exclusives are every arm64 core's; a host with LSE adds
// -march=armv8.1-a through $DEOX_CFLAGS. The IR unit gets the flag too,
// with the other -m flags (ArchFlags).
func FreestandingFlags(t Target) []string {
	flags := []string{"-ffreestanding", "-fno-builtin", "-nostdlib", "-fno-stack-protector", "-fno-omit-frame-pointer", "-DDX_FREESTANDING=1", "-DDX_NO_VEC=1"}
	switch t.Resolve().Arch {
	case "amd64":
		flags = append(flags, "-mno-red-zone")
	case "arm64":
		flags = append(flags, "-mno-outline-atomics")
	}
	return append(flags, FreeArchFlags(t)...)
}

// FreeArchFlags are what code linked with a none/ARCH object is compiled
// with, the object's own included: the architecture's level and its
// calling convention, which the linker checks object by object.
func FreeArchFlags(t Target) []string {
	switch t.Resolve().Arch {
	case "riscv64":
		return []string{"-march=rv64gc", "-mabi=lp64d", "-mcmodel=medany"}
	case "riscv32":
		if t.Board == "esp32c3" {
			// rv32imc: no A extension. Its atomics are the runtime's,
			// in a critical section (deox_free.c).
			return []string{"-march=rv32imc", "-mabi=ilp32", "-mcmodel=medany"}
		}
		// rv32imac, as the ESP32-C6's and H2's are.
		return []string{"-march=rv32imac", "-mabi=ilp32", "-mcmodel=medany"}
	case "arm":
		switch t.Board {
		case "cortexm0p":
			// ARMv6-M: no floating-point unit, no LDREX or STREX. Its
			// atomics are the runtime's, in a critical section
			// (deox_free.c).
			return []string{"-mthumb", "-mcpu=cortex-m0plus", "-mfloat-abi=soft"}
		case "cortexm33":
			// ARMv8-M Mainline, with the single-precision unit of FPv5.
			return []string{"-mthumb", "-mcpu=cortex-m33", "-mfloat-abi=hard", "-mfpu=fpv5-sp-d16"}
		}
		return []string{"-mthumb", "-mcpu=cortex-m4", "-mfloat-abi=hard", "-mfpu=fpv4-sp-d16"}
	}
	return nil
}

// libmCalls are the functions of the C library that std/math calls and
// that IEEE 754 does not require to be correctly rounded: the target's
// library is within a unit in the last place of the true result, and
// the C compiler, when it evaluates a call on constants itself, rounds
// correctly. Left alone the two disagree in the last bit, cbrt(27.0)
// being 3 folded and 3.0000000000000004 computed on glibc, and a
// program's result would depend on whether an argument is a constant,
// on the optimisation level and on the backend. sqrt, the rounding
// functions, fabs, copysign, fmin, fmax and fmod are exact or correctly rounded
// either way and stay the compiler's to fold.
var libmCalls = []string{
	"sin", "cos", "tan", "asin", "acos", "atan", "atan2",
	"sinh", "cosh", "tanh", "asinh", "acosh", "atanh",
	"exp", "exp2", "expm1", "log", "log2", "log10", "log1p",
	"pow", "powf", "cbrt", "hypot",
}

// MathFlags make every call of those functions a call of the target's
// library at run time (SPEC §4.3): the compiler is told that it knows
// nothing of them, so it neither evaluates one on constants nor
// rewrites one into another (pow(x, 0.5) into sqrt(x)). gcc and clang
// take the same flag, for C and, in clang, for the IR unit as well.
func MathFlags() []string {
	// And a*b + c is two operations, each rounded: no fused
	// multiply-add where the target has one, which gcc would otherwise
	// form in the C units. In the IR unit the flag stops clang fusing,
	// and the LLVM backend writes no `contract` on fadd, fsub or fmul,
	// which would let LLVM fuse them whatever the flag says.
	flags := make([]string, 0, len(libmCalls)+1)
	flags = append(flags, "-ffp-contract=off")
	for _, name := range libmCalls {
		flags = append(flags, "-fno-builtin-"+name)
	}
	return flags
}

// ThreadFlags is what makes the compiler build for threads: -pthread,
// except for Windows, where it would link winpthreads as a DLL the
// program then needs beside it (LDFlags links it in).
func (t Target) ThreadFlags() []string {
	if t.Resolve().OS == "windows" || t.FreeRuntime() {
		return nil
	}
	return []string{"-pthread"}
}

// LDFlags are the libraries and linker flags the runtime needs on the
// target, after the objects. On Windows: winpthreads and the
// compiler's support library linked in, so that the executable needs
// no DLL but the system's; Winsock and the system's random generator;
// and a main thread stack of 8 MiB, which is what the other systems
// give and foreign code is promised (SPEC §6.1), where Windows gives
// 1 MiB. On i386: libatomic, for the 8-byte atomics. On macOS: no
// folding of functions whose code is the same,
// which the linker there does to an optimised program. A folded
// function keeps one of its names, and a panic's trace, a profile and
// a task dump name functions by address: the pieces the compiler moves
// out of line for a stack overflow are all alike, so every overflow
// was reported in whichever function came first. On Android: liblog,
// to which a panic's message is written as well.
//
// On every ELF system, whatever the build's hardening: every symbol
// bound at start-up (-z now). Bound lazily, the first call into a
// function of the C library goes through the dynamic linker's
// resolver, which saves the vector registers in a frame of its own
// some kilobytes under the caller, a secret's words among them, where
// the stack scrub does not reach (docs/secrets.md, #1510). deox build,
// deox run, deox test's test, bench and fuzz binaries and the REPL's
// all link with these.
func (t Target) LDFlags() []string {
	switch t.Resolve().OS {
	case "windows":
		return []string{"-Wl,-Bstatic", "-lwinpthread", "-Wl,-Bdynamic", "-lws2_32", "-lbcrypt", "-static-libgcc", "-Wl,--stack,8388608"}
	case "darwin", "ios", "iossimulator":
		return []string{"-Wl,-no_deduplicate"}
	case "android":
		// A panic's message goes to logcat too (deox.c, dx_panic_log).
		return []string{"-llog", "-Wl,-z,now"}
	}
	if t.FreeRuntime() {
		return nil
	}
	if t.Resolve().Arch == "386" {
		// An 8-byte atomic on i386, whose 8-byte numbers are aligned to
		// 4 in a struct, is libatomic's call (cmpxchg8b within).
		return []string{"-latomic", "-Wl,-z,now"}
	}
	return []string{"-Wl,-z,now"}
}

// HardenFlags are the exploit mitigations every build of a hosted
// target is compiled with (docs/hardening.md): position-independent
// code, stack canaries, landing pads for indirect branches (IBT on
// amd64, BTI and signed return addresses on arm64), and on Linux amd64 and arm64 probes that keep a
// large frame from stepping over the guard page. Optimised says whether
// the build is optimised, which _FORTIFY_SOURCE needs: glibc's checked
// copies of memcpy and its kin, by the sizes the compiler knows. Not
// for Windows, whose stack protector needs a libssp that mingw-w64
// does not always ship, nor for wasi and none.
func (t Target) HardenFlags(optimised bool) []string {
	r := t.Resolve()
	if t.FreeRuntime() || r.OS == "windows" {
		return nil
	}
	if t.IsOS("darwin") {
		// PIE is the platform's.
		return []string{"-fstack-protector-strong"}
	}
	flags := []string{"-fPIE", "-fstack-protector-strong"}
	// Landing pads for indirect branches, enforced by OpenBSD and, for
	// a binary whose every object has them, by Linux on arm64; on arm64
	// return addresses signed as well. Hints that older processors run
	// as no-ops.
	switch r.Arch {
	case "amd64":
		flags = append(flags, "-fcf-protection=branch")
	case "arm64":
		flags = append(flags, "-mbranch-protection=standard")
	}
	if t.IsOS("linux") {
		if r.Arch == "amd64" || r.Arch == "arm64" {
			flags = append(flags, "-fstack-clash-protection")
		}
		if optimised {
			// Undefined first: a compiler that defines it already
			// (Ubuntu's gcc) warns of a redefinition.
			flags = append(flags, "-U_FORTIFY_SOURCE", "-D_FORTIFY_SOURCE=2")
		}
	}
	return flags
}

// HardenLDFlags are the link's half of HardenFlags: a position-
// independent executable, its relocations resolved at start-up and the
// table they live in read-only after (full RELRO), and a stack that is
// not executable. On Windows, ASLR with high entropy and DEP, which
// binutils 2.36 and later give by default.
func (t Target) HardenLDFlags() []string {
	r := t.Resolve()
	switch {
	case t.FreeRuntime(), t.IsOS("darwin"):
		return nil
	case r.OS == "windows":
		return []string{"-Wl,--dynamicbase,--high-entropy-va,--nxcompat"}
	}
	return []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}
}

// SectionFlags make the compiler put every function and every table in
// a section of its own, so that the linker can leave out what nothing
// reaches (GCFlags): a package-level table the program never reads, a
// function of the runtime it never calls. Mach-O needs none: its
// linker strips by symbol. Windows gets none either, see GCFlags.
func (t Target) SectionFlags() []string {
	switch t.Family() {
	case "darwin", "windows":
		return nil
	}
	return []string{"-ffunction-sections", "-fdata-sections"}
}

// GCFlags make the linker leave out the sections nothing reaches from
// the entry point. What a constructor registers (a coverage unit) is
// reached through the constructor, which every linker keeps. A section
// that nothing refers to and a tool reads from the file, as the debug
// description is, would go: a debug build is linked without these.
//
// Not for Windows: mingw's linker accepts --gc-sections and drops next
// to nothing, since the unwind tables (.pdata) refer to every function
// and so keep them all, while -fdata-sections moves what was .bss into
// the file. Measured with binutils 2.41, a hello that imports unicode
// lost 1% of its code and its stripped file grew by 8%.
func (t Target) GCFlags() []string {
	switch t.Family() {
	case "darwin":
		return []string{"-Wl,-dead_strip"}
	case "windows":
		return nil
	}
	return []string{"-Wl,--gc-sections"}
}

// HostCCEnv is the C compiler a host build uses, as the driver chooses
// it (cmd/deox's selectToolchain): $CC when it is set, else HostCC. The
// test harnesses take theirs from here, so that `CC=clang go test` runs
// clang and not cc (#1708).
func HostCCEnv(has func(string) bool) string {
	if cc := os.Getenv("CC"); cc != "" {
		return cc
	}
	return HostCC(has)
}

// HostCC is the C compiler of this machine when nothing names one: cc,
// which every Unix has under that name, and on Windows gcc or, failing
// that, clang, as mingw-w64 distributions install them. has reports
// whether a program is on PATH.
func HostCC(has func(string) bool) string {
	if Host().OS != "windows" {
		return "cc"
	}
	if !has("gcc") && has("clang") {
		return "clang"
	}
	return "gcc"
}

// OnPath reports whether a program is on PATH: what HostCC asks of the
// real machine.
func OnPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// LibraryFlags returns the -L flags the linker needs to find libs, for
// a program built on this machine to run on it. Only Homebrew's
// libraries on macOS need any, since Homebrew keeps them off the
// default path: OpenSSL, as macOS ships no libssl a program may link
// and the system has an older library of the same name, and the Vulkan
// loader, which macOS has only from Homebrew, with MoltenVK (docs/gpu.md,
// step 8). So when libs has ssl or crypto: the lib directory of
// $DEOX_OPENSSL_DIR when that is set, on any system; else, on macOS, of
// `brew --prefix openssl@3`, or of where Homebrew puts it when brew
// itself is not on PATH. When libs has vulkan, on macOS, that of
// `brew --prefix vulkan-loader`, found the same way.
//
// getenv reads the environment, run runs a command and returns what it
// printed, isDir reports whether a directory exists.
func LibraryFlags(libs []string, getenv func(string) string, run func(name string, args ...string) (string, error), isDir func(string) bool) []string {
	ssl, vulkan := false, false
	for _, l := range libs {
		switch l {
		case "ssl", "crypto":
			ssl = true
		case "vulkan":
			vulkan = true
		}
	}
	var out []string
	if ssl {
		if dir := getenv("DEOX_OPENSSL_DIR"); dir != "" {
			found := false
			for _, sub := range []string{"lib", "lib64"} {
				if d := dir + "/" + sub; isDir(d) {
					out = append(out, "-L"+d)
					found = true
				}
			}
			if !found {
				// Named and not there: the linker's complaint then says so.
				out = append(out, "-L"+dir+"/lib")
			}
			ssl = false
		}
	}
	if Host().OS != "darwin" {
		return out
	}
	brew := func(formula string) {
		var prefixes []string
		if p, err := run("brew", "--prefix", formula); err == nil {
			prefixes = append(prefixes, strings.TrimSpace(p))
		}
		prefixes = append(prefixes, "/opt/homebrew/opt/"+formula, "/usr/local/opt/"+formula)
		for _, p := range prefixes {
			if p != "" && isDir(p+"/lib") {
				out = append(out, "-L"+p+"/lib")
				return
			}
		}
	}
	if ssl {
		brew("openssl@3")
	}
	if vulkan {
		brew("vulkan-loader")
	}
	return out
}

// HostLibraryFlags is LibraryFlags asking the real machine.
func HostLibraryFlags(libs []string) []string {
	return LibraryFlags(libs, os.Getenv, func(name string, args ...string) (string, error) {
		out, err := exec.Command(name, args...).Output()
		return string(out), err
	}, func(dir string) bool {
		st, err := os.Stat(dir)
		return err == nil && st.IsDir()
	})
}
