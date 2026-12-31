package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/poolpOrg/deox/internal/target"
)

// toolEnv is what choosing a C toolchain reads from the machine: the
// environment and what is on PATH. A test supplies its own.
type toolEnv struct {
	getenv   func(string) string
	lookPath func(string) (string, error)
	// musl reports whether this machine's C library is musl, which
	// zig is then told to build for; nil is no.
	musl func() bool
}

// hostEnv reads the real environment.
func hostEnv() toolEnv {
	return toolEnv{getenv: os.Getenv, lookPath: exec.LookPath, musl: muslHost}
}

// muslHost reports whether this machine runs on musl: whether musl's
// dynamic loader is where it always is. It is asked only when there is
// no C compiler to ask.
func muslHost() bool {
	if target.Host().OS != "linux" {
		return false
	}
	m, _ := filepath.Glob("/lib/ld-musl-*.so.1")
	return len(m) > 0
}

// has reports whether a program is on PATH.
func (e toolEnv) has(name string) bool {
	_, err := e.lookPath(name)
	return err == nil
}

// toolchain is the C compiler that builds for one target (SPEC §10).
type toolchain struct {
	target target.Target
	// cross is false for a build for this machine, which uses the system
	// compiler exactly as a build with no target named does.
	cross bool
	// kind says how the compiler was chosen: "native", "cc" ($CC taken
	// as a cross compiler for the target), "mingw" (the mingw-w64 gcc
	// for a Windows target), "ndk" (the Android NDK's clang), "xcode"
	// (Xcode's clang and an iOS SDK, through xcrun), "clang"
	// or "zig" (for this machine too, when it has no C compiler).
	kind string
	// cc is the compiler and the arguments that make it build for the
	// target; they lead every compile and the link.
	cc []string
	// ir compiles the LLVM backend's IR unit for the target.
	ir []string
	// link is added to the link alone.
	link []string
	// noCC is set for this machine when there is neither a C compiler
	// nor zig: the preflight then says how to get one.
	noCC bool
}

// noCCError is the build's error when this machine has no C compiler
// and no zig.
var noCCError = errors.New("cannot build: no C compiler: cc is not on PATH and $CC is not set. Install one (Debian and Ubuntu: apt install gcc libc6-dev; Fedora: dnf install gcc; Alpine: apk add build-base; macOS: xcode-select --install), or install zig (https://ziglang.org/download/), which deox uses when there is no cc; or build on another machine with deox build -target linux-musl/amd64 and copy the executable here")

// targetFromEnv is the default target: the host, or what $DEOX_OS and
// $DEOX_ARCH name, each standing for the host's when unset.
func targetFromEnv(getenv func(string) string) (target.Target, error) {
	o, a := getenv("DEOX_OS"), getenv("DEOX_ARCH")
	if o == "" && a == "" {
		return target.Host(), nil
	}
	h := target.Host()
	if o == "" {
		o = h.OS
	}
	if a == "" {
		a = h.Arch
	}
	t, err := target.Parse(o + "/" + a)
	if err != nil {
		return target.Target{}, fmt.Errorf("$DEOX_OS/$DEOX_ARCH: %w", err)
	}
	return t, nil
}

// selectToolchain chooses the C compiler for t.
//
// For this machine it is $CC, else cc, else `zig cc -target` this
// machine's triple when zig is on PATH and no sysroot was given, so that
// a machine with zig and no compiler builds; with none of them the
// preflight fails and says how to get one. For another
// target: $CC when set, which gets --target only if it is a clang (a
// cross gcc such as aarch64-linux-gnu-gcc is its target already); else
// `zig cc -target` when zig is on PATH and no sysroot was given, because
// zig brings the C library of the target with it; else `clang
// --target=TRIPLE`, which needs the target's headers and libraries from
// a sysroot or from the system's cross packages, and a linker that
// writes the target's format (lld when it is installed).
//
// Windows is built with mingw-w64 either way: on Windows itself $CC,
// else gcc, else clang, whichever is on PATH (MSYS2, WinLibs and
// LLVM-MinGW all provide one), since there is no cc there; for Windows
// from another system the cross gcc (x86_64-w64-mingw32-gcc) when it is
// installed, before zig and clang.
//
// Android is built with the NDK's clang, from $ANDROID_NDK_HOME, which
// carries the target's sysroot, and iOS with Xcode's, through xcrun and
// the SDK it names; zig carries neither.
func selectToolchain(t target.Target, sysroot string, e toolEnv) toolchain {
	t = t.Resolve()
	clang := e.getenv("DEOX_CLANG")
	if clang == "" {
		clang = "clang"
	}
	tc := toolchain{target: t, cross: !t.IsHost(), kind: "native"}
	userCC := e.getenv("CC")
	if !tc.cross {
		hostCC := target.HostCC(e.has)
		tc.cc = []string{hostCC}
		if userCC != "" {
			tc.cc = []string{userCC}
		} else if !e.has(hostCC) {
			zt := t
			if e.musl != nil && e.musl() {
				zt.Libc = "musl"
			}
			if z := zt.ZigTriple(); sysroot == "" && z != "" && e.has("zig") {
				tc.kind = "zig"
				tc.cc = []string{"zig", "cc", "-target", z}
				tc.ir = tc.cc
				return tc
			}
			tc.noCC = true
		}
		tc.ir = []string{clang}
		if sysroot != "" {
			tc.cc = append(tc.cc, "--sysroot="+sysroot)
			tc.ir = append(tc.ir, "--sysroot="+sysroot)
		}
		return tc
	}
	triple := t.Triple()
	clangFor := func(name string) []string {
		args := []string{name, "--target=" + triple}
		if sysroot != "" {
			args = append(args, "--sysroot="+sysroot)
		}
		return args
	}
	tc.ir = clangFor(clang)
	zt := t.ZigTriple()
	switch {
	case userCC != "":
		tc.kind = "cc"
		tc.cc = []string{userCC}
		if strings.Contains(filepath.Base(userCC), "clang") {
			tc.kind = "clang"
			tc.cc = clangFor(userCC)
			tc.ir = tc.cc
			tc.link = lldFor(t, e)
		} else if sysroot != "" {
			tc.cc = append(tc.cc, "--sysroot="+sysroot)
		}
	case t.IsOS("ios"):
		tc.kind = "xcode"
		tc.cc = append([]string{"xcrun", "--sdk", iosSDK(t)}, clangFor("clang")...)
		tc.ir = tc.cc
	case t.OS == "android":
		tc.kind = "ndk"
		tc.cc = clangFor(ndkClang(e))
		tc.ir = tc.cc
	case t.OS == "windows" && sysroot == "" && e.has(t.Triple()+"-gcc"):
		tc.kind = "mingw"
		tc.cc = []string{t.Triple() + "-gcc"}
	case sysroot == "" && zt != "" && e.has("zig"):
		tc.kind = "zig"
		tc.cc = []string{"zig", "cc", "-target", zt}
		tc.ir = tc.cc
	default:
		tc.kind = "clang"
		tc.cc = clangFor(clang)
		tc.link = lldFor(t, e)
	}
	return tc
}

// iosSDK is the SDK xcrun builds for t with: the device's or the
// simulator's.
func iosSDK(t target.Target) string {
	if t.Resolve().OS == "iossimulator" {
		return "iphonesimulator"
	}
	return "iphoneos"
}

// ndkClang is the clang of the NDK at $ANDROID_NDK_HOME, which links
// with lld by itself; "" when the variable is not set, which the
// preflight reports.
func ndkClang(e toolEnv) string {
	ndk := e.getenv("ANDROID_NDK_HOME")
	if ndk == "" {
		return ""
	}
	// The NDK has one prebuilt host, x86-64, which Apple silicon runs
	// under Rosetta; on Windows clang.exe.
	host, exe := runtime.GOOS+"-x86_64", ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	return filepath.Join(ndk, "toolchains", "llvm", "prebuilt", host, "bin", "clang"+exe)
}

// lldFor returns the flag that makes clang link with lld, when lld is
// installed and the target's own linker is not: the system linker writes
// only the system's format.
func lldFor(t target.Target, e toolEnv) []string {
	if t.OS == "darwin" {
		if e.has("ld64.lld") {
			return []string{"-fuse-ld=lld"}
		}
		return nil
	}
	if t.OS == "windows" && !e.has(t.Triple()+"-ld") && !e.has("ld.lld") && e.has("lld") {
		return []string{"-fuse-ld=lld"}
	}
	if e.has(t.Triple()+"-ld") || !e.has("ld.lld") {
		return nil
	}
	return []string{"-fuse-ld=lld"}
}

// needsFramePointers reports whether a release build for the target
// must keep frame pointers for a panic to print its frames (SPEC §7.6).
// arm64 and macOS keep them anyway, and with glibc the runtime uses
// libgcc's unwinder, which costs nothing until a panic. Everywhere else
// on x86-64 (musl, the BSDs) there is no unwinder the runtime can count
// on, so the frame-pointer chain is the only record of the callers; it
// costs about 2% of the instructions of call-heavy code
// (bench/RESULTS.md).
func (tc toolchain) needsFramePointers() bool {
	t := tc.target
	if t.Arch == "riscv64" || t.Arch == "arm" || t.Arch == "386" {
		// The C compiler omits them there at -O2, and the runtime walks
		// the frame records: RISC-V's, clang's in Thumb code, r7 at the
		// saved r7 and the return address, and i386's ebp chain
		// (docs/targets.md).
		return true
	}
	if t.Arch != "amd64" || t.OS == "darwin" {
		return false
	}
	if t.OS == "windows" {
		// The system's unwinder reads the tables every x64 function has.
		return false
	}
	if t.OS != "linux" || t.Libc == "musl" {
		return true
	}
	if tc.cross {
		// The preflight has checked that the headers are glibc's.
		return false
	}
	return !tc.isGlibc()
}

// isGlibc asks the native compiler whether its C library is glibc: on
// a musl system, or with CC=musl-gcc, the target is still "this
// machine". A compiler that cannot be asked is taken to be the usual
// one.
func (tc toolchain) isGlibc() bool {
	args := append(append([]string{}, tc.cc[1:]...), "-E", "-P", "-x", "c", "-")
	cmd := exec.Command(tc.cc[0], args...)
	cmd.Stdin = strings.NewReader("#include <features.h>\n#ifndef __GLIBC__\ndx_not_glibc\n#endif\n")
	out, err := cmd.Output()
	return err != nil || !strings.Contains(string(out), "dx_not_glibc")
}

// withCCHeaders gives the IR's clang the C library headers of a $CC
// that is a gcc, which the LLVM backend's C unit is compiled against as
// the C backend's is: clang for linux-musl reads the host's glibc
// headers unless told otherwise, and with musl-gcc the unit then calls
// glibc's __fprintf_chk. They are the directories the gcc searches but
// its own, whose intrinsics clang does not read. Unchanged when $CC is
// a clang, or when the gcc cannot be asked.
func (tc toolchain) withCCHeaders() toolchain {
	if tc.kind != "cc" {
		return tc
	}
	own := map[string]bool{}
	for _, d := range []string{"include", "include-fixed"} {
		out, err := exec.Command(tc.cc[0], append(append([]string{}, tc.cc[1:]...), "-print-file-name="+d)...).Output()
		if err == nil {
			own[filepath.Clean(strings.TrimSpace(string(out)))] = true
		}
	}
	cmd := exec.Command(tc.cc[0], append(append([]string{}, tc.cc[1:]...), "-E", "-v", "-x", "c", "-")...)
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return tc
	}
	dirs := ccIncludeDirs(string(out), own)
	if len(dirs) == 0 {
		return tc
	}
	// Unused, and said so, where it compiles the IR itself.
	tc.ir = append(append([]string{}, tc.ir...), "-Wno-unused-command-line-argument", "-nostdlibinc")
	for _, d := range dirs {
		tc.ir = append(tc.ir, "-isystem", d)
	}
	return tc
}

// ccIncludeDirs reads the #include <...> search list that gcc -v
// prints, without the directories in own.
func ccIncludeDirs(out string, own map[string]bool) []string {
	_, list, ok := strings.Cut(out, "#include <...> search starts here:\n")
	if !ok {
		return nil
	}
	list, _, _ = strings.Cut(list, "End of search list.")
	var dirs []string
	for _, line := range strings.Split(list, "\n") {
		d := strings.TrimSpace(line)
		if d == "" || own[filepath.Clean(d)] {
			continue
		}
		dirs = append(dirs, filepath.Clean(d))
	}
	return dirs
}

// headerProbe is a C file that compiles only against the C library
// headers of t: the ones the runtime needs must exist, and they must be
// the target's own. A clang with no sysroot reads the host's
// /usr/include for any target, which fails by luck for some targets and
// silently succeeds for others (musl on a glibc machine).
func headerProbe(t target.Target) string {
	var b strings.Builder
	if t.OS == "windows" {
		b.WriteString("#include <stdio.h>\n#include <pthread.h>\n#include <winsock2.h>\n#include <windows.h>\n")
	} else {
		b.WriteString("#include <stdio.h>\n#include <pthread.h>\n#include <sys/mman.h>\n#include <sys/param.h>\n")
	}
	want := func(cond, what string) {
		fmt.Fprintf(&b, "#if !(%s)\n#error \"deox-probe: these are not the C headers of %s\"\n#endif\n", cond, what)
	}
	switch t.OS {
	case "ios":
		b.WriteString("#include <TargetConditionals.h>\n")
		want("TARGET_OS_IOS && !TARGET_OS_SIMULATOR", "iOS")
	case "iossimulator":
		b.WriteString("#include <TargetConditionals.h>\n")
		want("TARGET_OS_IOS && TARGET_OS_SIMULATOR", "the iOS simulator")
	case "android":
		want(fmt.Sprintf("defined(__BIONIC__) && __ANDROID_API__ == %d", target.AndroidAPI), fmt.Sprintf("Android API %d", target.AndroidAPI))
	case "linux":
		if t.Libc == "musl" {
			want("!defined(__GLIBC__) && defined(__linux__)", "musl")
		} else {
			want("defined(__GLIBC__)", "glibc")
		}
	case "darwin":
		b.WriteString("#include <TargetConditionals.h>\n")
		want("defined(__APPLE__) && defined(TARGET_OS_MAC)", "macOS")
	case "openbsd":
		want("defined(OpenBSD)", "OpenBSD")
	case "freebsd":
		want("defined(__FreeBSD_version)", "FreeBSD")
	case "netbsd":
		want("defined(__NetBSD_Version__)", "NetBSD")
	case "windows":
		want("defined(__MINGW64_VERSION_MAJOR)", "mingw-w64")
	}
	b.WriteString("int dx_probe;\n")
	return b.String()
}

// preflight checks, before anything is compiled for another target,
// that the compiler exists and reads the target's C headers. dir is a
// scratch directory.
func (tc toolchain) preflight(dir string) error {
	if err := tc.windowsCompiler(); err != nil {
		return err
	}
	if tc.noCC {
		return noCCError
	}
	if !tc.cross {
		return nil
	}
	if tc.kind == "xcode" {
		sdk := iosSDK(tc.target)
		if err := exec.Command("xcrun", "--sdk", sdk, "--show-sdk-path").Run(); err != nil {
			return fmt.Errorf("cannot build for %s: it is built with Xcode's clang and its %s SDK, which `xcrun --sdk %s --show-sdk-path` does not find (%v); install Xcode, since the Command Line Tools have no iOS SDK, and its iOS platform (`xcodebuild -downloadPlatform iOS`), and select it (`sudo xcode-select -s /Applications/Xcode.app`)", tc.target, sdk, sdk, err)
		}
	}
	if tc.kind == "ndk" && tc.cc[0] == "" {
		return fmt.Errorf("cannot build for %s: it is built with the Android NDK's clang, and $ANDROID_NDK_HOME is not set; set it to the NDK's directory (Android Studio's SDK Manager installs it as ndk/VERSION under the SDK, ~/Library/Android/sdk on macOS and ~/Android/Sdk on Linux; or `sdkmanager \"ndk;27.2.12479018\"`)", tc.target)
	}
	src := filepath.Join(dir, "probe.c")
	if err := os.WriteFile(src, []byte(headerProbe(tc.target)), 0o644); err != nil {
		return fmt.Errorf("probing the C toolchain: %w", err)
	}
	// Compiled to an object rather than -fsyntax-only, which zig cc
	// (0.17) turns into a compile whose object it then fails to move.
	args := append(append([]string{}, tc.cc[1:]...), "-c", "-o", filepath.Join(dir, "probe.o"), src)
	out, err := exec.Command(tc.cc[0], args...).CombinedOutput()
	if err == nil {
		return nil
	}
	return errors.New(tc.explain("headers", err, string(out)))
}

// windowsCompiler refuses, for a Windows target, what cannot build the
// generated C: Microsoft's compiler under either of its names, and no
// compiler at all, which on Windows is the usual state of a machine.
func (tc toolchain) windowsCompiler() error {
	if tc.target.OS != "windows" {
		return nil
	}
	if tc.target.Arch != "amd64" {
		return fmt.Errorf("cannot build for %s: the runtime's context switch is written for x86-64 Windows only; check works for this target, build does not yet", tc.target)
	}
	const gnu = "The generated C is GNU C (statement expressions, __auto_type, __int128, inline assembly), which Microsoft's compiler does not read; build with mingw-w64's gcc or clang instead (MSYS2: pacman -S mingw-w64-ucrt-x86_64-gcc; or WinLibs; or LLVM-MinGW), with its bin directory on PATH, or name it with $CC. See docs/windows.md."
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(tc.cc[0]), ".exe"))
	if base == "cl" || base == "clang-cl" {
		return fmt.Errorf("cannot build for %s with %s. %s", tc.target, tc.cc[0], gnu)
	}
	if tc.cross {
		return nil
	}
	if _, err := exec.LookPath(tc.cc[0]); err != nil {
		return fmt.Errorf("cannot build: no C compiler (%s) on PATH. %s", tc.cc[0], gnu)
	}
	return nil
}

// run runs the compiler. A native build shows the compiler's own words
// as they come; a cross build keeps them, and when the step fails says
// first what is missing for the target and how to provide it.
func (tc toolchain) run(stage, dir string, argv []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if !tc.cross {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err == nil {
		os.Stderr.Write(out.Bytes())
		return nil
	}
	fmt.Fprintln(os.Stderr, tc.explain(stage, err, out.String()))
	return err
}

// runBuffered is run for a compile among others: what the compiler says
// is returned, not written, for the caller to print in an order of its
// own, and a failed step of a cross build is explained as run explains
// it.
func (tc toolchain) runBuffered(stage, dir string, argv []string) (string, error) {
	return tc.runBufferedIn(stage, dir, argv, nil)
}

// runBufferedIn is runBuffered with in as the compiler's standard input.
func (tc toolchain) runBufferedIn(stage, dir string, argv []string, in io.Reader) (string, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin = in
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err != nil && tc.cross {
		return tc.explain(stage, err, out.String()) + "\n", err
	}
	if _, notRun := err.(*exec.Error); notRun {
		fmt.Fprintf(&out, "%v\n", err)
	}
	return out.String(), err
}

// explain turns a failed step of a cross build into what is missing and
// how to provide it, followed by the compiler's own output. stage is
// "headers" (the preflight), "compile" or "link".
func (tc toolchain) explain(stage string, runErr error, out string) string {
	t := tc.target
	cmdline := strings.Join(tc.cc, " ")
	var b strings.Builder
	var exited *exec.ExitError
	switch {
	case !errors.As(runErr, &exited):
		// It did not run at all.
		fmt.Fprintf(&b, "cannot build for %s: the C compiler %q is not installed or not on PATH (%v).\n", t, tc.cc[0], runErr)
		b.WriteString(tc.howTo())
		return b.String()
	case stage == "headers" && strings.Contains(out, "deox-probe:"):
		fmt.Fprintf(&b, "cannot build for %s: `%s` finds C library headers, but they belong to another system (this machine's, most likely), so the program would be compiled against the wrong C library.\n", t, cmdline)
		b.WriteString(tc.howTo())
	case stage == "headers" && (strings.Contains(out, "file not found") || strings.Contains(out, "No such file")):
		fmt.Fprintf(&b, "cannot build for %s: `%s` does not find the C library headers of the target (no sysroot).\n", t, cmdline)
		b.WriteString(tc.howTo())
	case stage == "headers":
		fmt.Fprintf(&b, "cannot build for %s: `%s` cannot compile a file that includes <stdio.h>, <pthread.h> and <sys/mman.h> for the target.\n", t, cmdline)
		b.WriteString(tc.howTo())
	case stage == "link" && containsAny(out, "unrecognised emulation mode", "unrecognized emulation mode", "unknown emulation", "invalid linker name", "unable to execute command", "unknown argument", "is incompatible with", "file format not recognized", "file in wrong format"):
		fmt.Fprintf(&b, "cannot link for %s: the linker `%s` runs does not write programs for the target.\n", t, cmdline)
		if t.OS == "darwin" {
			b.WriteString("Install lld (it provides ld64.lld, which clang then uses through -fuse-ld=lld), or install zig.\n")
		} else {
			fmt.Fprintf(&b, "Install lld (clang then links with -fuse-ld=lld) or the target's binutils (%s-ld), or install zig.\n", t.Triple())
		}
	case stage == "link" && containsAny(out, "crt1.o", "crti.o", "crt0.o", "crtbegin", "-lc", "-lgcc", "-lSystem", "-lcompiler_rt", "-lm", "-lpthread"):
		fmt.Fprintf(&b, "cannot link for %s: every unit compiled, but `%s` does not find the target's startup files and libraries (%s).\n", t, cmdline, missingLibs(out))
		b.WriteString(tc.howTo())
	default:
		// Not a missing piece of the toolchain: the compiler's own
		// report is the answer.
		return strings.TrimRight(out, "\n")
	}
	b.WriteString("The compiler said:\n")
	b.WriteString(indent(firstLines(out, 12)))
	return strings.TrimRight(b.String(), "\n")
}

// howTo says how to give the toolchain what the target needs.
func (tc toolchain) howTo() string {
	t := tc.target
	var b strings.Builder
	if t.IsOS("ios") {
		fmt.Fprintf(&b, "%s is built on macOS with Xcode's clang and its %s SDK, through xcrun: install Xcode (the Command Line Tools have no iOS SDK) and its iOS platform (`xcodebuild -downloadPlatform iOS`).\n", t, iosSDK(t))
		return b.String()
	}
	if t.OS == "android" {
		fmt.Fprintf(&b, "Android is built with the NDK's clang, at $ANDROID_NDK_HOME/toolchains/llvm/prebuilt/%s-x86_64/bin: set $ANDROID_NDK_HOME to an NDK of r23 or later (Android Studio's SDK Manager installs one as ndk/VERSION under the SDK), or $CC to a clang that carries the NDK's sysroot.\n", runtime.GOOS)
		return b.String()
	}
	b.WriteString("One of these provides what is missing:\n")
	if t.ZigTriple() != "" {
		fmt.Fprintf(&b, "  - install zig: with zig on PATH the build uses `zig cc -target %s`, which carries the target's C library;\n", t.ZigTriple())
	}
	fmt.Fprintf(&b, "  - pass -sysroot DIR (or set $DEOX_SYSROOT) to a directory holding the target's headers and libraries: %s;\n", sysrootHint(t))
	switch {
	case t.OS == "linux" && t.Libc == "":
		deb := "arm64"
		if t.Arch == "amd64" || t.Arch == "riscv64" {
			deb = t.Arch
		}
		if t.Arch == "arm" {
			deb = "armhf"
		}
		fmt.Fprintf(&b, "  - on Debian or Ubuntu, install the cross packages clang looks for by itself: gcc-%s, or only its libc6-dev-%s-cross and libgcc-13-dev-%s-cross, and lld to link;\n", strings.ReplaceAll(t.Triple(), "_", "-"), deb, deb)
		fmt.Fprintf(&b, "  - set $CC to a cross compiler for the target, such as %s-gcc.\n", t.Triple())
	case t.OS == "linux" && t.Libc == "musl" && t.Arch == target.Host().Arch:
		b.WriteString("  - on Debian or Ubuntu, install musl-tools and set CC=musl-gcc.\n")
	case t.OS == "windows":
		fmt.Fprintf(&b, "  - install the mingw-w64 cross compiler, which is then used by itself: on Debian or Ubuntu the package gcc-mingw-w64-x86-64 (%s-gcc), on macOS `brew install mingw-w64`;\n", t.Triple())
		fmt.Fprintf(&b, "  - set $CC to a mingw-w64 compiler for the target (one whose name contains clang is given --target=%s). Microsoft's cl is not one: the generated C is GNU C.\n", t.Triple())
	default:
		fmt.Fprintf(&b, "  - set $CC to a cross compiler for the target (a compiler whose name contains clang is given --target=%s; any other is run as it is).\n", t.Triple())
	}
	return b.String()
}

// sysrootHint says what a sysroot of t is made of.
func sysrootHint(t target.Target) string {
	switch t.OS {
	case "darwin":
		return "a macOS SDK (MacOSX.sdk, from Xcode or the Command Line Tools)"
	case "openbsd":
		return "the base and comp sets of an OpenBSD release, unpacked"
	case "freebsd":
		return "base.txz of a FreeBSD release, unpacked"
	case "netbsd":
		return "the base and comp sets of a NetBSD release, unpacked"
	case "windows":
		return "a mingw-w64 tree (the include and lib of " + t.Triple() + ")"
	}
	if t.Libc == "musl" {
		return "the root of a musl system or of a musl cross toolchain (usr/include and usr/lib of " + t.Triple() + ")"
	}
	return "the root of a " + t.String() + " system (its usr/include and usr/lib)"
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// missingLibs lists what a failed link named as not found, in the
// order the linker named it.
func missingLibs(out string) string {
	var names []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(out, func(r rune) bool { return r == ' ' || r == '\n' || r == ':' || r == '\t' }) {
		ok := strings.HasPrefix(f, "-l") && len(f) > 2
		if strings.HasSuffix(f, ".o") && strings.Contains(f, "crt") && !strings.Contains(f, "/") {
			ok = true
		}
		if ok && !seen[f] {
			seen[f] = true
			names = append(names, f)
		}
	}
	if len(names) == 0 {
		return "see below"
	}
	return strings.Join(names, ", ")
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append(lines[:n], fmt.Sprintf("... (%d more lines)", len(lines)-n))
	}
	return strings.Join(lines, "\n") + "\n"
}

func indent(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString("  " + line + "\n")
	}
	return b.String()
}
