package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// simdWant is what ok/simd.dx prints: each operation's vector result
// beside the scalar loop's verdict, the same under every lowering.
const simdWant = "[1.5, 3, 4.5, 6] true 4.5\n" +
	"[1, 2, 3, 4] true [-1, -2, -3, -4]\n" +
	"[5, -8, 150, 2147482400] true [21, -9, 300, 0]\n" +
	"[2, 5, 68, 88] [7, -3, -18, 2147483512] [5, -8, -86, 2147483424] [-8, 2, -101, -2147483001]\n" +
	"[28, -12, 400, -2592] [3, -2, 50, 1073741500] [2, 5, -50, 600]\n" +
	"[9, 2, 50, 2147483600] [9, 2, 50, 2147483600] false\n" +
	"[5, -8, 150, 2147482400] [49, 9, 10000, 419904]\n" +
	"[true, true, false, false] true false 2 3 0\n" +
	"[1, 2, 0.5, 0.5] [0.5, 0.5, 3, 4] [false, false, false, false] [true, true, true, true] [false, false, false, false]\n" +
	"true 4 false 15 true\n" +
	"[255, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 255] true\n" +
	"[240, 247, 248, 249, 250, 251, 252, 253, 254, 255, 0, 1, 2, 3, 4, 245] [0, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 0, 0, 0, 0, 0]\n" +
	"[1, 2, 3, 4] [10, 20, 30, 40] [127, -128, 5, -5] [0, 1, 255, 65]\n" +
	"[true, true, false, false] true false\n" +
	"[2.25, 1.5625] [8, 9, 10, 77] 85\n" +
	"false [false, true] [true, false] true true\n"

// TestSimdLowerings builds ok/simd.dx with every C compiler there is,
// gcc and clang where they are both installed, once as GNU C vector
// code and once in the portable form, a loop over the lanes, which is
// what a compiler without vectors gets (docs/simd.md). Each build
// prints what the scalar loops say it must, so the two forms agree bit
// for bit with each other and with the scalars. The C of the vector
// form is checked to use vectors, and each build to be the form asked
// for.
func TestSimdLowerings(t *testing.T) {
	needCC(t)
	src, err := os.ReadFile("../checker/testdata/ok/simd.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "simd.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, "vector_size(16), aligned(4)") {
		t.Errorf("the C declares no Simd[f32, 4] as a vector aligned as its lane")
	}
	compilers := []string{target.HostCC(target.OnPath)}
	for _, cc := range []string{"gcc", "clang"} {
		if p, err := exec.LookPath(cc); err == nil && !strings.Contains(strings.Join(compilers, " "), p) {
			compilers = append(compilers, cc)
		}
	}
	for _, cc := range compilers {
		for _, form := range []struct {
			name    string
			flags   []string
			vectors int
		}{
			{"vectors", nil, 1},
			{"portable", []string{"-DDX_SIMD_PORTABLE"}, 0},
		} {
			t.Run(filepath.Base(cc)+"/"+form.name, func(t *testing.T) {
				t.Parallel()
				// The build is the form asked for, or it does not build.
				unit := c + fmt.Sprintf("\n#if DX_SIMD_VECTORS != %d\n#error \"not the %s form\"\n#endif\n", form.vectors, form.name)
				bin := compileCWith(t, cc, form.flags, unit)
				out, err := exec.Command(bin).CombinedOutput()
				if err != nil {
					t.Fatalf("run: %v\n%s", err, out)
				}
				if string(out) != simdWant {
					t.Errorf("got:\n%s\nwant:\n%s", out, simdWant)
				}
			})
		}
	}
}

// TestSimdTraps checks that an integer lane traps as a scalar does, in
// both forms: an overflowing add, a negation of the minimum, a shift
// past the lane's width and a lane index out of range.
func TestSimdTraps(t *testing.T) {
	needCC(t)
	cases := []struct {
		name, body, panic string
	}{
		{"add", "let a = [2147483647, 0, 0, 0] as Simd[i32, 4]\n    print(f\"{a + Simd[i32, 4].splat(1)}\")", "integer overflow in +"},
		{"sub", "let a = Simd[u16, 8].splat(1)\n    print(f\"{a - Simd[u16, 8].splat(2)}\")", "integer overflow in -"},
		{"mul", "let a = Simd[i8, 16].splat(16)\n    print(f\"{a * a}\")", "integer overflow in *"},
		{"neg", "let a = [0, -9223372036854775807 - 1] as Simd[i64, 2]\n    print(f\"{-a}\")", "integer overflow in -"},
		{"shift", "let a = Simd[u32, 4].splat(1)\n    let n = 32\n    print(f\"{a << n}\")", "shift count out of range"},
		{"lane", "let a = Simd[f64, 2].splat(1.0)\n    let i: size = 2\n    print(f\"{a[i]}\")", "index out of range"},
	}
	for _, tc := range cases {
		for _, form := range []struct {
			name  string
			flags []string
		}{{"vectors", nil}, {"portable", []string{"-DDX_SIMD_PORTABLE"}}} {
			t.Run(tc.name+"/"+form.name, func(t *testing.T) {
				t.Parallel()
				src := "fn main() {\n    " + tc.body + "\n}\n"
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "trap.dx", []byte(src))
				if len(errs) > 0 {
					t.Fatalf("check: %v", errs[0])
				}
				c, err := Generate(info)
				if err != nil {
					t.Fatal(err)
				}
				bin := compileCWith(t, target.HostCC(target.OnPath), form.flags, c)
				out, err := exec.Command(bin).CombinedOutput()
				if err == nil {
					t.Fatalf("ran to the end:\n%s", out)
				}
				if !strings.Contains(string(out), "panic: "+tc.panic) {
					t.Errorf("got:\n%s\nwant a panic %q", out, tc.panic)
				}
			})
		}
	}
}

// compileCWith is compileC with a C compiler of the test's choosing and
// flags of its own.
func compileCWith(t *testing.T, cc string, extra []string, c string) string {
	t.Helper()
	host := target.Host()
	flags := append([]string{"-std=gnu11", "-O1"}, host.ThreadFlags()...)
	flags = append(flags, host.CFlags()...)
	flags = append(flags, "-Wno-unused", "-Wno-parentheses-equality")
	flags = append(flags, extra...)
	key := sharedKey("c", cc, strings.Join(flags, " "), c)
	return sharedBuild(t, key, func(dir, bin string) string {
		rtObj, include, fail := sharedRuntimeObject(cc, flags)
		if fail != "" {
			return fail
		}
		src := filepath.Join(dir, "prog.c")
		if err := os.WriteFile(src, []byte(c), 0o644); err != nil {
			return err.Error()
		}
		args := append(append([]string{}, flags...), "-o", bin, src, rtObj, "-I", include, "-lm")
		args = append(args, host.LDFlags()...)
		if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			return fmt.Sprintf("%s: %v\n%s", cc, err, out)
		}
		return ""
	})
}
