package cgen

import (
	"fmt"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// narrowSrc compares integers of different types, converts them with a
// check and saturates them, all of 64 bits or fewer, at the edges where
// a wrong width or signedness would show: the minimum against the
// widest unsigned values, and conversions to each kind of narrower or
// other-signed type.
const narrowSrc = `import "strings"

fn yes(b: bool) -> string {
    if b { return "y" }
    return "n"
}

fn main() {
    let low: i64 = i64.min
    let neg: int = -1
    let small: i8 = -128
    let big: u64 = u64.max
    let n: size = 3
    let w: u32 = 4000000000
    let mid: i32 = -70000
    print(f"{yes(low < big)} {yes(big > low)} {yes(neg < n)} {yes(n > neg)} {yes(neg == big)} {yes(neg != n)}")
    print(f"{yes(small < w)} {yes(w > small)} {yes(mid < w)} {yes(small <= mid)} {yes(w >= big)} {yes(n <= w)}")
    let fits: i64 = 255
    let top: u64 = 9223372036854775807
    let pos: i64 = 65535
    print(f"{fits as u8} {top as i64} {pos as u64} {pos as u16} {neg as i8} {w as i64}")
    print(f"{u8.saturate(low)} {u8.saturate(big)} {i8.saturate(big)} {i8.saturate(low)} {u64.saturate(neg)} {i64.saturate(big)} {i16.saturate(mid)} {u32.saturate(mid)}")
    // The float parser's wide arithmetic: hexadecimal, a long decimal,
    // and a subnormal.
    let x = strings.parse_float("0x1.fffffffffffffp1023") or 0.0
    let y = strings.parse_float("3.14159265358979323846264338327950288") or 0.0
    let z = strings.parse_float("4.9406564584124654e-324") or 0.0
    print(f"{yes(x == 1.7976931348623157e308)} {yes(y == 3.141592653589793)} {yes(z == 5e-324)} {yes(z > 0.0)}")
}
`

const narrowWant = `y y y y n y
y y y n n y
255 9223372036854775807 65535 65535 -1 4000000000
0 255 127 -128 0 9223372036854775807 -32768 0
y y y y
`

// TestNarrowNeedsNo128 holds the code of mixed comparisons, checked
// conversions and saturation between integers of 64 bits or fewer to
// 64-bit arithmetic (docs/targets.md, step 5): a target whose C
// compiler has no __int128 builds them. The program prints what the
// rules of SPEC §4.3 and §4.4 say, and prints it the same when the
// runtime and the program are built with DX_NO_INT128 and __int128
// made a name nothing declares, as a 32-bit target's compiler would.
func TestNarrowNeedsNo128(t *testing.T) {
	needCC(t)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "narrow.dx", []byte(narrowSrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if m := regexp.MustCompile(`__int128|dx_[iu]128`).FindString(c); m != "" {
		t.Errorf("the generated C uses %s:\n%s", m, c)
	}
	out, err := exec.Command(compileC(t, c)).CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if string(out) != narrowWant {
		t.Errorf("got:\n%s\nwant:\n%s", out, narrowWant)
	}
	no128 := compileCWith(t, target.HostCC(target.OnPath), []string{"-DDX_NO_INT128", "-D__int128=dx_no_int128"}, c)
	out, err = exec.Command(no128).CombinedOutput()
	if err != nil || string(out) != narrowWant {
		t.Errorf("without __int128: %v\n%s\nwant:\n%s", err, out, narrowWant)
	}
}

// TestMulFold holds dx_mul_fold, the hash's product, to the same bits
// with __int128 and without it (DX_NO_INT128), against Go's own.
func TestMulFold(t *testing.T) {
	needCC(t)
	t.Parallel()
	dir := t.TempDir()
	data, err := runtimeFS.ReadFile("runtime/deox_core.h")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deox_core.h"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	vals := []uint64{0, 1, 2, 0xffffffff, 0x100000000, 0x9e3779b97f4a7c15, 0xffffffffffffffff, 0x8000000000000000, 0x123456789abcdef0, 0xfedcba9876543210}
	var src, want strings.Builder
	src.WriteString("#include <stdio.h>\n#include <inttypes.h>\n#include \"deox_core.h\"\nint main(void) {\n")
	for _, a := range vals {
		for _, b := range vals {
			fmt.Fprintf(&src, "\tprintf(\"%%\" PRIu64 \"\\n\", dx_mul_fold(UINT64_C(%d), UINT64_C(%d)));\n", a, b)
			hi, lo := bits.Mul64(a, b)
			fmt.Fprintf(&want, "%d\n", hi^lo)
		}
	}
	src.WriteString("\treturn 0;\n}\n")
	main := filepath.Join(dir, "fold.c")
	if err := os.WriteFile(main, []byte(src.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, def := range []string{"", "-DDX_NO_INT128"} {
		bin := filepath.Join(dir, "fold"+def)
		args := []string{"-std=gnu11", "-O1", "-I", dir, "-o", bin, main}
		if def != "" {
			args = append(args, def)
		}
		if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
			t.Fatalf("cc %s: %v\n%s", def, err, out)
		}
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run %s: %v\n%s", def, err, out)
		}
		if string(out) != want.String() {
			t.Errorf("dx_mul_fold %s disagrees with bits.Mul64:\n%s", def, out)
		}
	}
}
