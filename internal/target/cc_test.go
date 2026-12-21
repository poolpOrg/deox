package target

import (
	"slices"
	"strings"
	"testing"
)

// TestHardenFlags holds the table of docs/hardening.md.
func TestHardenFlags(t *testing.T) {
	cases := []struct {
		target  string
		opt     bool
		cflags  []string
		ldflags []string
	}{
		{"linux/amd64", true, []string{"-fPIE", "-fstack-protector-strong", "-fcf-protection=branch", "-fstack-clash-protection", "-U_FORTIFY_SOURCE", "-D_FORTIFY_SOURCE=2"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"linux/arm64", false, []string{"-fPIE", "-fstack-protector-strong", "-mbranch-protection=standard", "-fstack-clash-protection"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"linux/riscv64", true, []string{"-fPIE", "-fstack-protector-strong", "-U_FORTIFY_SOURCE", "-D_FORTIFY_SOURCE=2"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"openbsd/amd64", true, []string{"-fPIE", "-fstack-protector-strong", "-fcf-protection=branch"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"freebsd/arm64", true, []string{"-fPIE", "-fstack-protector-strong", "-mbranch-protection=standard"}, []string{"-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack"}},
		{"darwin/arm64", true, []string{"-fstack-protector-strong"}, nil},
		{"windows/amd64", true, nil, []string{"-Wl,--dynamicbase,--high-entropy-va,--nxcompat"}},
		{"wasi/wasm32", true, nil, nil},
		{"none/amd64", true, nil, nil},
	}
	for _, c := range cases {
		tg, err := Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		if got := tg.HardenFlags(c.opt); !slices.Equal(got, c.cflags) {
			t.Errorf("%s HardenFlags(%v) = %q, want %q", c.target, c.opt, got, c.cflags)
		}
		if got := tg.HardenLDFlags(); !slices.Equal(got, c.ldflags) {
			t.Errorf("%s HardenLDFlags() = %q, want %q", c.target, got, c.ldflags)
		}
	}
}

// TestSimdFlags checks that a wasm build is given WebAssembly's 128-bit
// vectors, which a Simd is there (docs/simd.md), and that -cpu takes
// the x86-64 levels and nothing else.
func TestSimdFlags(t *testing.T) {
	if !slices.Contains(Target{OS: "wasi", Arch: "wasm32"}.CFlags(), "-msimd128") {
		t.Errorf("wasi/wasm32 is compiled without -msimd128")
	}
	if slices.Contains(Target{OS: "linux", Arch: "amd64"}.CFlags(), "-msimd128") {
		t.Errorf("linux/amd64 is compiled with -msimd128")
	}
	for level, ok := range map[string]bool{"x86-64-v2": true, "x86-64-v3": true, "x86-64-v4": true, "x86-64": false, "v3": false, "haswell": false} {
		if CPULevel(level) != ok {
			t.Errorf("CPULevel(%q) = %v", level, !ok)
		}
	}
}

// TestOutlineAtomics: arm64 code built without glibc has its atomics
// inline, -mno-outline-atomics, in the C flags and so in the LLVM
// unit's -m flags: libgcc's outline helpers ask glibc's __getauxval
// for the CPU's features (#1930 for none/arm64, #1960 for musl). A
// glibc build keeps them, and other architectures have no such flag.
func TestOutlineAtomics(t *testing.T) {
	for target, want := range map[string]bool{
		"linux-musl/arm64": true,
		"none/arm64":       true,
		"linux/arm64":      false,
		"linux-musl/amd64": false,
		"linux/amd64":      false,
	} {
		tg, err := Parse(target)
		if err != nil {
			t.Fatal(err)
		}
		for name, flags := range map[string][]string{"CFlags": tg.CFlags(), "ArchFlags": tg.ArchFlags()} {
			if got := slices.Contains(flags, "-mno-outline-atomics"); got != want {
				t.Errorf("%s %s has -mno-outline-atomics: %v, want %v", target, name, got, want)
			}
		}
	}
}

// TestOpenBSDFlags checks that nothing deox gives the compiler or the
// linker for OpenBSD turns off what OpenBSD enforces: -z nobtcfi lifts
// the landing pads' enforcement, -z wxneeded W^X, -z execstack the
// stack's (docs/hardening.md, step 3).
func TestOpenBSDFlags(t *testing.T) {
	for _, a := range []string{"amd64", "arm64"} {
		tg := Target{OS: "openbsd", Arch: a}
		var all []string
		for _, f := range [][]string{tg.CFlags(), tg.ThreadFlags(), tg.LDFlags(), tg.SectionFlags(), tg.GCFlags(), tg.HardenFlags(true), tg.HardenLDFlags()} {
			all = append(all, f...)
		}
		for _, f := range all {
			// -Wl,-z,nobtcfi is three words of the linker's.
			for _, w := range strings.Split(f, ",") {
				switch w {
				case "nobtcfi", "wxneeded", "execstack", "-fcf-protection=none", "-mbranch-protection=none":
					t.Errorf("openbsd/%s is built with %s", a, f)
				}
			}
		}
	}
}
