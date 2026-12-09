package cgen

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestPadAsmAssembles builds the IR of a program with a pad for each
// target whose pad is inline asm (padSlotAsm), x86-64 and aarch64 on
// Linux, from whatever the host is, and holds the object clang makes
// to it: the target's machine, and the initial-exec relocations of
// dx_pads the asm asks for. Nothing runs, so no machine of the target
// is needed; what TestPadMigration runs is the host's. Without it, the
// aarch64 form was assembled by nothing until a test built that IR
// for the host and failed (#1496). With PadsCalls, what the driver
// sets for -DDX_PADS_CALLS, the same targets' IR calls dx_pad_push and
// dx_pad_pop instead, with no asm and nothing of dx_pads.
func TestPadAsmAssembles(t *testing.T) {
	clang := clangPath()
	if _, err := exec.LookPath(clang); err != nil {
		t.Skip("no clang")
	}
	t.Parallel()
	for _, c := range []struct {
		target  string
		machine elf.Machine
		marker  string   // in the IR: the asm is there
		relocs  []uint32 // in the object, against dx_pads
	}{
		{"linux/amd64", elf.EM_X86_64, "dx_pads@gottpoff", []uint32{uint32(elf.R_X86_64_GOTTPOFF)}},
		{"linux/arm64", elf.EM_AARCH64, ":gottprel:dx_pads", []uint32{
			uint32(elf.R_AARCH64_TLSIE_ADR_GOTTPREL_PAGE21),
			uint32(elf.R_AARCH64_TLSIE_LD64_GOTTPREL_LO12_NC),
		}},
	} {
		for _, calls := range []bool{false, true} {
			name := strings.ReplaceAll(c.target, "/", "_")
			if calls {
				name += "_calls"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				tg, err := target.Parse(c.target)
				if err != nil {
					t.Fatal(err)
				}
				info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "onexitleaf.dx", []byte(onexitLeafSource))
				if len(errs) > 0 {
					t.Fatalf("check: %v", errs[0])
				}
				info.PadsCalls = calls
				_, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				switch {
				case calls && (strings.Contains(ll, "dx_pads") || !strings.Contains(ll, "call void @dx_pad_push") || !strings.Contains(ll, "call void @dx_pad_pop")):
					t.Fatalf("with PadsCalls, the IR for %s does not call dx_pad_push and dx_pad_pop alone", c.target)
				case !calls && !strings.Contains(ll, c.marker):
					t.Fatalf("the IR for %s has no inline pad (%s)", c.target, c.marker)
				}
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "prog.ll"), []byte(ll), 0o644); err != nil {
					t.Fatal(err)
				}
				for _, level := range []string{"-O0", "-O2"} {
					cmd := exec.Command(clang, "--target="+tg.Triple(), level, "-Wno-override-module", "-c", "prog.ll", "-o", "prog.o")
					cmd.Dir = dir
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("%s %s: %v\n%s", c.target, level, err, out)
					}
					f, err := elf.Open(filepath.Join(dir, "prog.o"))
					if err != nil {
						t.Fatal(err)
					}
					if f.Machine != c.machine {
						t.Errorf("%s %s: the object is for %v, not %v", c.target, level, f.Machine, c.machine)
					}
					got := padRelocs(t, f)
					pushes := undefinedSym(t, f, "dx_pad_push") && undefinedSym(t, f, "dx_pad_pop")
					f.Close()
					if calls {
						if len(got) > 0 || !pushes {
							t.Errorf("%s %s with PadsCalls: relocations against dx_pads %v, calls of dx_pad_push and dx_pad_pop %v; want none and the calls", c.target, level, got, pushes)
						}
						continue
					}
					for _, r := range c.relocs {
						if got[r] == 0 {
							t.Errorf("%s %s: no relocation %d against dx_pads (have %v)", c.target, level, r, got)
						}
					}
				}
			})
		}
	}
}

// undefinedSym reports whether f refers to name without defining it:
// a call of the runtime's.
func undefinedSym(t *testing.T, f *elf.File, name string) bool {
	t.Helper()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		if s.Name == name && s.Section == elf.SHN_UNDEF {
			return true
		}
	}
	return false
}

// padRelocs counts, by type, the relocations of f's text against the
// symbol dx_pads.
func padRelocs(t *testing.T, f *elf.File) map[uint32]int {
	t.Helper()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	got := map[uint32]int{}
	for _, s := range f.Sections {
		if s.Type != elf.SHT_RELA || !strings.HasPrefix(s.Name, ".rela.text") {
			continue
		}
		data, err := s.Data()
		if err != nil {
			t.Fatal(err)
		}
		r := bytes.NewReader(data)
		for r.Len() > 0 {
			var rela elf.Rela64
			if err := binary.Read(r, f.ByteOrder, &rela); err != nil {
				t.Fatal(err)
			}
			// Symbols() leaves out the null symbol at index 0.
			if i := elf.R_SYM64(rela.Info); i > 0 && int(i) <= len(syms) && syms[i-1].Name == "dx_pads" {
				got[elf.R_TYPE64(rela.Info)]++
			}
		}
	}
	return got
}
