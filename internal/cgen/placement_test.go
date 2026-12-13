package cgen

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestLayoutCode reads what @packed, @align, @section and @export make
// (docs/freestanding.md, step 4). The C backend writes C's attributes;
// a pointer it pins to a packed field has a type of alignment 1, the
// one way C has to say so. The LLVM backend lays the structs out as C
// does, which its C unit asserts, and leaves to the C unit the
// functions that reach into a packed struct or are placed or
// exported, so that no load of IR assumes an alignment a packed field
// does not have.
func TestLayoutCode(t *testing.T) {
	skipSections(t, "layout.dx")
	src, err := os.ReadFile("../checker/testdata/ok/layout.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "layout.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, re := range []string{
		`struct dxt_Gdtr \{\n\tdx_u16 m_limit;\n\tdx_u64 m_base;\n\} __attribute__\(\(packed\)\);`,
		`\} __attribute__\(\(packed, aligned\(4\)\)\);`,
		`\} __attribute__\(\(aligned\(16\)\)\);`,
		`static dxt_arr512_u64 dxg_table __attribute__\(\(aligned\(4096\)\)\) = \{ 0 \};`,
		`\ndx_u32 boot_flag __attribute__\(\(section\("\.data\.boot"\), used\)\) = 7;`,
		`\nconst dx_i32 answer __attribute__\(\(used\)\) = 42;`,
		`static __attribute__\(\(section\("\.text\.boot"\), used\)\) dxt_ffi_c_int dxe_main_f_add_one\(`,
		`\n__attribute__\(\(section\("\.text\.boot"\), used\)\) dxt_ffi_c_int add_one\(dxt_ffi_c_int a0\) \{ .*dx_callback_call\(`,
		`typedef dx_u64 dxu1_dx_u64 __attribute__\(\(aligned\(1\)\)\);`,
		`dxu1_dx_u64 \*p\w* = &g_\w*\.m_base;`,
	} {
		if !regexp.MustCompile(re).MatchString(c) {
			t.Errorf("the C has nothing like %s", re)
		}
	}
	if strings.Contains(c, "dx_u64 *p") && regexp.MustCompile(`\bdx_u64 \*p\w* = &[^;]*m_base;`).MatchString(c) {
		t.Errorf("the C takes an aligned pointer to a packed field")
	}
	if t.Failed() {
		t.Logf("C:\n%s", c)
	}

	cu, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"_Static_assert(sizeof(dxt_Gdtr) == 10,",
		"_Static_assert(_Alignof(dxt_Gdtr) == 1,",
		"_Static_assert(offsetof(dxt_Gdtr, m_base) == 2,",
		"_Static_assert(sizeof(dxt_Entry) == 14,",
		"_Static_assert(offsetof(dxt_Entry, m_tail) == 11,",
		"_Static_assert(sizeof(dxt_Hdr) == 8,",
		"_Static_assert(_Alignof(dxt_Hdr) == 4,",
		"_Static_assert(offsetof(dxt_Hdr, m_len) == 1,",
		"_Static_assert(sizeof(dxt_Pair) == 16,",
		"_Static_assert(_Alignof(dxt_Pair) == 16,",
	} {
		if !strings.Contains(cu, want) {
			t.Errorf("the LLVM backend's C unit has no %q", want)
		}
	}
	for _, f := range []string{"main", "sum", "bump", "add_one"} {
		if regexp.MustCompile(`(?m)^define .*@ll_dxe_main_f_` + f + `\(`).MatchString(ll) {
			t.Errorf("%s is in the IR; it reaches into a packed struct or is exported, and belongs to the C unit", f)
		}
	}
	if !regexp.MustCompile(`(?m)^define .*@ll_dxe_main_f_count\(`).MatchString(ll) {
		t.Errorf("count, which reads only a field of a struct that is not packed, is not in the IR")
	}
	if !strings.Contains(cu, "dxe_main_f_bump(") {
		t.Errorf("the C unit has no bump")
	}
}

// skipSections skips the program of file, layout.dx, on macOS: its
// @section names are ELF's, which the checker refuses for darwin
// (checker.TestSectionOnDarwin).
func skipSections(t *testing.T, file string) {
	t.Helper()
	if runtime.GOOS == "darwin" && filepath.Base(file) == "layout.dx" {
		t.Skip("@section is for ELF targets")
	}
}
