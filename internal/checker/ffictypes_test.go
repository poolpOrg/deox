package checker

import (
	"bufio"
	"bytes"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

// TestFfiTypesMatchC holds std/ffi's C types to the C compiler's own
// answers, on every target the tree names, its boards included: the
// width of each, and the sign of each integer one (SPEC §9, #2278).
// clang says them as predefined macros (-E -dM), which needs no
// sysroot, no C library and no linker, so every target is asked on any
// host. c_char's sign is the target's ABI's: unsigned on Linux's arm64,
// arm and RISC-V, signed on Apple's and Windows's arm64. c_size_t and
// its kin are a pointer's width; on a 64-bit target they are int, as
// size64.dx says, so their sign is asked only where they are 32 bits.
// c_time_t and c_suseconds_t are the C library's, which no predefined
// macro says: not asked here.
func TestFfiTypesMatchC(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("no clang to ask")
	}
	var all []target.Target
	for _, tg := range target.All() {
		all = append(all, tg)
		for _, b := range target.Boards[tg.Arch] {
			if tg.OS == "none" {
				all = append(all, target.Target{OS: tg.OS, Arch: tg.Arch, Board: b})
			}
		}
	}
	src := []byte("import \"ffi\"\n\nfn main() {}\n")
	for _, tg := range all {
		name := tg.OS + "/" + tg.Arch
		if tg.Board != "" {
			name += "/" + tg.Board
		}
		t.Run(strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
			macros, err := predefined(clang, tg.Triple())
			if err != nil {
				t.Fatalf("clang --target=%s: %v", tg.Triple(), err)
			}
			info, errs := Check(Config{StdRoot: stdRoot, Target: tg}, "m.dx", src)
			if len(errs) != 0 {
				t.Fatalf("%v", errs)
			}
			var ffi *types.Package
			for _, p := range info.Packages {
				if p.Path == "ffi" {
					ffi = p
				}
			}
			if ffi == nil {
				t.Fatal("no package ffi")
			}
			size := func(m string) int64 {
				n, err := strconv.ParseInt(macros[m], 10, 64)
				if err != nil {
					t.Fatalf("clang --target=%s defines %s as %q", tg.Triple(), m, macros[m])
				}
				return n
			}
			_, charUnsigned := macros["__CHAR_UNSIGNED__"]
			ptr32 := size("__SIZEOF_POINTER__") == 4
			type want struct {
				bytes    int64
				float    bool
				unsigned bool
				sign     bool // whether the sign is asked
			}
			wants := map[string]want{
				"c_char":      {1, false, charUnsigned, true},
				"c_uchar":     {1, false, true, true},
				"c_short":     {size("__SIZEOF_SHORT__"), false, false, true},
				"c_ushort":    {size("__SIZEOF_SHORT__"), false, true, true},
				"c_int":       {size("__SIZEOF_INT__"), false, false, true},
				"c_uint":      {size("__SIZEOF_INT__"), false, true, true},
				"c_long":      {size("__SIZEOF_LONG__"), false, false, true},
				"c_ulong":     {size("__SIZEOF_LONG__"), false, true, true},
				"c_longlong":  {size("__SIZEOF_LONG_LONG__"), false, false, true},
				"c_ulonglong": {size("__SIZEOF_LONG_LONG__"), false, true, true},
				"c_float":     {size("__SIZEOF_FLOAT__"), true, false, false},
				"c_double":    {size("__SIZEOF_DOUBLE__"), true, false, false},
				"c_size_t":    {size("__SIZEOF_SIZE_T__"), false, true, ptr32},
				"c_ssize_t":   {size("__SIZEOF_SIZE_T__"), false, false, ptr32},
				"c_ptrdiff_t": {size("__SIZEOF_PTRDIFF_T__"), false, false, ptr32},
				"c_intptr_t":  {size("__INTPTR_WIDTH__") / 8, false, false, ptr32},
				"c_uintptr_t": {size("__UINTPTR_WIDTH__") / 8, false, true, ptr32},
			}
			names := make([]string, 0, len(wants))
			for n := range wants {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				w := wants[n]
				tn, ok := ffi.Scope.LookupLocal(n).(*types.TypeName)
				if !ok {
					t.Errorf("ffi.%s: not a type for %s", n, name)
					continue
				}
				b, ok := types.Underlying(tn.Type).(*types.Basic)
				if !ok {
					t.Errorf("ffi.%s is %s, not a number", n, tn.Type)
					continue
				}
				l, err := types.LayoutFor(b, tg.PointerBits())
				if err != nil {
					t.Fatal(err)
				}
				if l.Size != w.bytes {
					t.Errorf("ffi.%s is %s, %d bytes; C's is %d bytes on %s (%s)", n, b, l.Size, w.bytes, name, tg.Triple())
				}
				if b.IsFloat() != w.float {
					t.Errorf("ffi.%s is %s; C's is a float: %v", n, b, w.float)
				}
				if w.sign && b.IsUnsigned() != w.unsigned {
					t.Errorf("ffi.%s is %s; C's is unsigned on %s (%s): %v", n, b, name, tg.Triple(), w.unsigned)
				}
			}
		})
	}
}

// predefined is what clang defines before any source for the triple
// (-E -dM of an empty file): NAME to its value.
func predefined(clang, triple string) (map[string]string, error) {
	cmd := exec.Command(clang, "--target="+triple, "-E", "-dM", "-x", "c", "-")
	cmd.Stdin = strings.NewReader("")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	m := map[string]string{}
	sc := bufio.NewScanner(&out)
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), " ", 3)
		if len(f) == 3 && f[0] == "#define" {
			m[f[1]] = f[2]
		} else if len(f) == 2 && f[0] == "#define" {
			m[f[1]] = ""
		}
	}
	return m, sc.Err()
}
