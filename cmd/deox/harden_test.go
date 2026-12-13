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
// program built with -hardening=off still runs and binds every symbol
// at start-up.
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
			got := elfMitigations(t, bin)
			if h == "off" {
				// What is left is the system compiler's defaults, which
				// differ by distribution, and every symbol bound at
				// start-up, which secrets need (#1510).
				if !got.now {
					t.Errorf("-backend=%s -hardening=off: no BIND_NOW: the resolver's frame keeps a secret's words (#1510)", b)
				}
				continue
			}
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

// TestHardenAttrs checks what the LLVM backend reads from clang's IR
// of the probe, here clang 21's for OpenBSD arm64, and that the units
// get the stack protector for arrays.
func TestHardenAttrs(t *testing.T) {
	flags := []string{"-fPIE", "-fstack-protector-strong", "-O2", "-fstack-protector-strong"}
	if got := unitProtector(flags); !slices.Equal(got, []string{"-fPIE", "-fstack-protector", "-O2", "-fstack-protector-strong"}) {
		t.Errorf("unitProtector(%q) = %q: only the first, HardenFlags', is the one for arrays", flags, got)
	}
	const ll = `define dso_local void @dx_probe() local_unnamed_addr #0 {
  ret void
}

attributes #0 = { mustprogress nofree norecurse nosync nounwind sspstrong willreturn memory(none) uwtable "branch-target-enforcement" "frame-pointer"="non-leaf" "no-trapping-math"="true" "probe-stack"="inline-asm" "sign-return-address"="non-leaf" "sign-return-address-key"="a_key" "stack-protector-buffer-size"="8" "target-cpu"="generic" }

!llvm.module.flags = !{!0, !1, !2, !3}
!0 = !{i32 1, !"wchar_size", i32 4}
!1 = !{i32 8, !"branch-target-enforcement", i32 1}
!2 = !{i32 8, !"sign-return-address", i32 1}
!3 = !{i32 8, !"PIC Level", i32 2}
`
	attrs, mod := parseProbe(ll)
	if want := []string{"sspstrong", `"branch-target-enforcement"`, `"probe-stack"="inline-asm"`, `"sign-return-address"="non-leaf"`, `"sign-return-address-key"="a_key"`}; !slices.Equal(attrs, want) {
		t.Errorf("attributes %q, want %q", attrs, want)
	}
	if want := []string{`i32 8, !"branch-target-enforcement", i32 1`, `i32 8, !"sign-return-address", i32 1`, `i32 8, !"PIC Level", i32 2`}; !slices.Equal(mod, want) {
		t.Errorf("module flags %q, want %q", mod, want)
	}
}

// TestLandingPads checks, on Linux amd64 and arm64, that every object
// of a build under both backends says it has its landing pads: the
// GNU property note's IBT bit on amd64, its BTI bit on arm64. The
// linker gives the executable the note only when every object has it,
// the system's start files included, which depends on the distribution;
// the objects are deox's to answer for.
func TestLandingPads(t *testing.T) {
	var feature uint32
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		feature = 0xc0000002 // GNU_PROPERTY_X86_FEATURE_1_AND, bit 0 IBT
	case "linux/arm64":
		feature = 0xc0000000 // GNU_PROPERTY_AARCH64_FEATURE_1_AND, bit 0 BTI
	default:
		t.Skip("reads the GNU property notes of Linux amd64 and arm64 objects")
	}
	t.Parallel()
	src, _ := filepath.Abs("../../examples/callbacks.dx")
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, b := range backends {
		// A cache of its own: what is in it is this build's objects.
		cache, dir := t.TempDir(), t.TempDir()
		bin := filepath.Join(dir, "p")
		if _, errs, code := cli(t, cache, dir, "", "build", "-backend="+b, "-o", bin, src); code != 0 {
			t.Fatalf("build -backend=%s: %s", b, errs)
		}
		if err := exec.Command(bin).Run(); err != nil {
			t.Fatalf("-backend=%s: %v", b, err)
		}
		objs, _ := filepath.Glob(filepath.Join(cache, "obj", "*.o"))
		if len(objs) == 0 {
			t.Fatalf("-backend=%s: no object in %s", b, cache)
		}
		for _, o := range objs {
			if !hasFeature(t, o, feature) {
				t.Errorf("-backend=%s: %s has no landing-pad property", b, filepath.Base(o))
			}
		}
	}
}

// hasFeature reports whether the object's .note.gnu.property has the
// property typ with bit 0 set.
func hasFeature(t *testing.T, path string, typ uint32) bool {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := f.Section(".note.gnu.property")
	if s == nil {
		return false
	}
	data, err := s.Data()
	if err != nil {
		t.Fatal(err)
	}
	bo := f.ByteOrder
	for len(data) >= 12 {
		namesz, descsz, ntype := bo.Uint32(data), bo.Uint32(data[4:]), bo.Uint32(data[8:])
		off := 12 + (int(namesz)+3)&^3
		if off+int(descsz) > len(data) {
			return false
		}
		desc := data[off : off+int(descsz)]
		data = data[off+(int(descsz)+7)&^7:]
		if ntype != 5 { // NT_GNU_PROPERTY_TYPE_0
			continue
		}
		for len(desc) >= 8 {
			pt, sz := bo.Uint32(desc), int(bo.Uint32(desc[4:]))
			if 8+sz > len(desc) {
				break
			}
			if pt == typ && sz >= 4 && bo.Uint32(desc[8:])&1 != 0 {
				return true
			}
			desc = desc[8+(sz+7)&^7:]
		}
	}
	return false
}
