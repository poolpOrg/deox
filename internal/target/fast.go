package target

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// A fast build (SPEC §10) is for the edit-and-run loop, where the C
// compiler's optimiser is most of the time a build takes and none of
// what it is for. The driver and the test runner both make one, and
// both ask here what with.

// FastLevel is the optimisation level of a fast build. At -O0 gcc
// compiles a package in a quarter of the time -O2 takes, and in half
// of -O1's (bench/RESULTS.md, 2026-11-27).
const FastLevel = "-O0"

// TCC returns the Tiny C Compiler a fast build tries first, "" for
// none: $ALJUNA_TCC when it is set, else tcc when it is on PATH and $CC
// does not name another compiler. getenv reads the environment, has
// reports whether a program is on PATH.
func TCC(getenv func(string) string, has func(string) bool) string {
	if t := getenv("ALJUNA_TCC"); t != "" {
		return t
	}
	if getenv("CC") == "" && has("tcc") {
		return "tcc"
	}
	return ""
}

// TCCTarget reports whether tcc builds for t: an ELF system on amd64 or
// arm64. It writes no Mach-O, and Windows is built with mingw.
func TCCTarget(t Target) bool {
	switch t.Resolve().OS {
	case "linux", "linux-musl", "freebsd", "netbsd", "openbsd":
		return true
	}
	return false
}

// TCCFlags keeps of cflags what tcc reads as gcc does: the macros, the
// include directories and -pthread. The rest is gcc's and clang's
// alone (-std=gnu11, the warnings, the sections) or says what tcc does
// anyway: it folds no call of libm and fuses no multiply-add (MathFlags).
func TCCFlags(cflags []string) []string {
	var out []string
	for i := 0; i < len(cflags); i++ {
		f := cflags[i]
		switch {
		case f == "-pthread":
			out = append(out, f)
		case f == "-D" || f == "-U" || f == "-I":
			if i+1 < len(cflags) {
				out = append(out, f, cflags[i+1])
				i++
			}
		case strings.HasPrefix(f, "-D"), strings.HasPrefix(f, "-U"), strings.HasPrefix(f, "-I"):
			out = append(out, f)
		}
	}
	return out
}

// TCCLibrary is tcc's support library, libtcc1.a, which its objects
// call for what it does not open-code (va_arg on amd64, among others),
// and which the system compiler must link in with them; "" when tcc
// does not say where it is installed.
func TCCLibrary(tcc string) string {
	out, err := exec.Command(tcc, "-print-search-dirs").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if dir, ok := strings.CutPrefix(line, "install: "); ok {
			return filepath.Join(strings.TrimSpace(dir), "libtcc1.a")
		}
	}
	return ""
}
