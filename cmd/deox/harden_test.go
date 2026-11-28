package main

import (
	"debug/elf"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// TestHardenedELF checks, on Linux, that a program is built with the
// mitigations of docs/hardening.md under both backends, and that a
// program built with -hardening=off still runs.
func TestHardenedELF(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads an ELF executable of this machine")
	}
	t.Parallel()
	cache, dir := sharedCache(t), t.TempDir()
	src, _ := filepath.Abs("../../examples/hello/hello.dx")
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, b := range backends {
		for _, h := range []string{"on", "off"} {
			bin := filepath.Join(dir, b+"-"+h)
			if _, errs, code := cli(t, cache, dir, "", "build", "-backend="+b, "-hardening="+h, "-o", bin, src); code != 0 {
				t.Fatalf("build -backend=%s -hardening=%s: %s", b, h, errs)
			}
			if out, err := exec.Command(bin).Output(); err != nil || string(out) != "hello, world\n" {
				t.Fatalf("-backend=%s -hardening=%s: the program printed %q, %v", b, h, out, err)
			}
			if h == "off" {
				// What is left is the system compiler's defaults, which
				// differ by distribution.
				continue
			}
			got := elfMitigations(t, bin)
			if !got.pie || !got.relro || !got.now || got.execStack || !got.canary {
				t.Errorf("-backend=%s: %+v, want a PIE with RELRO, BIND_NOW, a stack that is not executable and __stack_chk_fail", b, got)
			}
		}
	}
}

type mitigations struct{ pie, relro, now, execStack, canary bool }

func elfMitigations(t *testing.T, path string) mitigations {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m := mitigations{pie: f.Type == elf.ET_DYN}
	for _, p := range f.Progs {
		switch p.Type {
		case elf.PT_GNU_RELRO:
			m.relro = true
		case elf.PT_GNU_STACK:
			m.execStack = p.Flags&elf.PF_X != 0
		}
	}
	if v, err := f.DynValue(elf.DT_FLAGS); err == nil && len(v) > 0 && v[0]&uint64(elf.DF_BIND_NOW) != 0 {
		m.now = true
	}
	if v, err := f.DynValue(elf.DT_FLAGS_1); err == nil && len(v) > 0 && v[0]&uint64(elf.DF_1_NOW) != 0 {
		m.now = true
	}
	syms, _ := f.DynamicSymbols()
	m.canary = slices.ContainsFunc(syms, func(s elf.Symbol) bool { return s.Name == "__stack_chk_fail" })
	return m
}

// TestHardenAttrs checks the attributes the LLVM backend's functions
// get from the C flags, which clang does not apply to IR itself, and
// that the units get the stack protector for arrays.
func TestHardenAttrs(t *testing.T) {
	flags := []string{"-fPIE", "-fstack-protector-strong", "-O2", "-fstack-protector-strong"}
	if got := unitProtector(flags); !slices.Equal(got, []string{"-fPIE", "-fstack-protector", "-O2", "-fstack-protector-strong"}) {
		t.Errorf("unitProtector(%q) = %q: only the first, HardenFlags', is the one for arrays", flags, got)
	}
	for _, c := range []struct {
		flags []string
		want  []string
	}{
		{nil, nil},
		{[]string{"-fPIE", "-fstack-protector-strong", "-fstack-clash-protection"}, []string{"sspstrong", `"probe-stack"="inline-asm"`}},
		{[]string{"-fstack-protector-strong", "-O2", "-fno-stack-protector"}, nil},
		{[]string{"-fstack-protector", "-O2"}, []string{"ssp"}},
	} {
		if got := hardenAttrs(c.flags); !slices.Equal(got, c.want) {
			t.Errorf("hardenAttrs(%q) = %q, want %q", c.flags, got, c.want)
		}
	}
}
