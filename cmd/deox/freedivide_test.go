package main

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// wideDivision are the compiler's library calls for a 64-bit division
// on a 32-bit target: arm's EABI names and libgcc's.
var wideDivision = map[string]bool{
	"__aeabi_uldivmod": true, "__aeabi_ldivmod": true,
	"__udivdi3": true, "__umoddi3": true, "__divdi3": true, "__moddi3": true,
}

// wideDivisionAllowed are the runtime's functions that may call libgcc
// for a 64-bit division on a 32-bit target, each with its reason; a
// host that runs them links libgcc (docs/freestanding.md). The integer
// paths take none: a division by a constant is done in 32-bit
// arithmetic (dx_digits16), and an overflow test by a checked
// multiplication (dx_list_too_big, parse_int_base).
var wideDivisionAllowed = map[string]string{
	// A float's digits (deox_float.c): a program that prints a float on
	// these cores links libgcc already, for the soft-float arithmetic
	// (__aeabi_dadd, __adddf3 and the rest) the same functions call.
	"dx_fmt_double":  "a float's digits; its soft-float arithmetic is libgcc's already",
	"dx_decimal_mul": "a float's digits; its soft-float arithmetic is libgcc's already",
	"dx_digits_of":   "a float's digits; its soft-float arithmetic is libgcc's already",
	"dx_digits_upto": "a float's digits; its soft-float arithmetic is libgcc's already",
}

// TestFreeRuntimeNoWideDivision: on a 32-bit none target the runtime
// divides 64 bits only where the divisor is a variable (#2483's reviews:
// a division by the constant 10 was a call of __aeabi_uldivmod under CI's
// clang 18 at -O2 on Thumb, where clang 23 expands it inline, in the
// digits of a printed integer, of a check's panic message and of
// strings.parse_int's overflow test, found one at a time). It builds a
// program for each 32-bit core and chip, both backends, release and -g,
// each function in a section of its own, and reads which of the
// runtime's functions (dx_) reference a 64-bit division helper: any
// that wideDivisionAllowed does not name, with its reason, fails. It
// reads the object the compiler made, so it holds whichever clang runs
// it, CI's included.
func TestFreeRuntimeNoWideDivision(t *testing.T) {
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	t.Parallel()
	src, _ := filepath.Abs("testdata/freestanding/fmtwide.dx")
	cache, dir := t.TempDir(), t.TempDir()
	for _, tg := range []string{"none/arm", "none-cortexm33/arm", "none-cortexm0p/arm", "none/riscv32", "none-esp32c3/riscv32"} {
		for _, backend := range []string{"c", "llvm"} {
			for _, mode := range []string{"release", "-g"} {
				name := strings.NewReplacer("/", "-").Replace(tg) + "-" + backend + "-" + strings.TrimPrefix(mode, "-")
				t.Run(name, func(t *testing.T) {
					obj := filepath.Join(dir, name+".o")
					args := []string{"build", "-backend=" + backend, "-target", tg, "-o", obj, src}
					if mode != "release" {
						args = append([]string{"build", mode}, args[1:]...)
					}
					cmd := exec.Command(driver(t), args...)
					cmd.Dir = dir
					cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_CFLAGS=-ffunction-sections -fdata-sections")
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
					}
					calls := wideDivisionCallers(t, obj)
					var bad []string
					for _, f := range calls {
						if wideDivisionAllowed[f] == "" {
							bad = append(bad, f)
						}
					}
					t.Logf("%s: the runtime's 64-bit divisions by a library call: %s", name, strings.Join(calls, " "))
					if len(bad) > 0 {
						t.Errorf("%s: the runtime calls libgcc for a 64-bit division in %s, which wideDivisionAllowed does not name: a division by a constant can be done in 32-bit arithmetic (dx_digits16), one by a variable is named there with its reason", name, strings.Join(bad, " "))
					}
				})
			}
		}
	}
}

// wideDivisionCallers are the runtime's functions (dx_) in obj, built
// with a section a function, whose relocations name a 64-bit division
// helper.
func wideDivisionCallers(t *testing.T, obj string) []string {
	t.Helper()
	f, err := elf.Open(obj)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, sec := range f.Sections {
		if sec.Type != elf.SHT_REL && sec.Type != elf.SHT_RELA {
			continue
		}
		if int(sec.Info) >= len(f.Sections) {
			continue
		}
		fn, ok := strings.CutPrefix(f.Sections[sec.Info].Name, ".text.")
		if !ok || !strings.HasPrefix(fn, "dx_") {
			continue
		}
		data, err := sec.Data()
		if err != nil {
			t.Fatal(err)
		}
		size, symAt := 8, func(b []byte) uint32 { return f.ByteOrder.Uint32(b[4:]) >> 8 }
		if sec.Type == elf.SHT_RELA {
			size = 12
		}
		if f.Class == elf.ELFCLASS64 {
			size, symAt = 16, func(b []byte) uint32 { return uint32(f.ByteOrder.Uint64(b[8:]) >> 32) }
			if sec.Type == elf.SHT_RELA {
				size = 24
			}
		}
		for i := 0; i+size <= len(data); i += size {
			if s := symAt(data[i:]); s > 0 && int(s) <= len(syms) && wideDivision[syms[s-1].Name] {
				found[fn] = true
			}
		}
	}
	var out []string
	for fn := range found {
		out = append(out, fn)
	}
	sort.Strings(out)
	return out
}
