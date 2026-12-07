package cgen

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const fstrBoundWant = "key-0 key-1 key-2\n" +
	"-9223372036854775808\n" +
	"18446744073709551615|-9223372036854775808|-128\n" +
	"340282366920938463463374607431768211455\n" +
	"-170141183460469231731687303715884105728\n" +
	"false\U0010FFFFfalse\n" +
	"-922337203685477580818446744073709551615-922337203685477580818446744073709551615\n" +
	"a name of any length: -9223372036854775808\n" +
	"ffffffffffffffff\n" +
	"1.5\n"

// TestFStringBound: an f-string of literal text, integers, bools and
// runes reserves the most bytes it can come to (f"key-{i}" is 24), so
// that its string keeps a block of that size and not a builder's first
// 64 bytes; one with a part of any length, a spec, or a bound of 64
// bytes or more reserves nothing. The values that fill each bound to
// its last byte print as they did, under both backends.
func TestFStringBound(t *testing.T) {
	t.Parallel()
	needCC(t)
	src, err := os.ReadFile("testdata/fstrbound.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "fstrbound.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	// The bounds, in the order of the program: key-{i}, {lo},
	// {hi}|{lo}|{small}, {wide}, {deep}, {yes}{r}{yes}; the four that
	// follow have none.
	bounds := []string{"24", "20", "62", "40", "40", "14"}
	check := func(backend, code, call, sep string) {
		t.Helper()
		var got []string
		for _, line := range strings.Split(code, "\n") {
			if i := strings.Index(line, call); i >= 0 {
				rest := line[i+len(call):]
				rest = rest[strings.LastIndex(rest[:strings.Index(rest, ")")], sep)+len(sep):]
				got = append(got, rest[:strings.Index(rest, ")")])
			}
		}
		if strings.Join(got, " ") != strings.Join(bounds, " ") {
			t.Errorf("%s backend: f-strings reserve %v, want %v", backend, got, bounds)
		}
	}
	run := func(backend, bin string) {
		t.Helper()
		if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != fstrBoundWant {
			t.Errorf("%s backend: got %q, %v, want %q", backend, out, err, fstrBoundWant)
		}
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	check("C", c, "dx_sb_reserve_exact(&", ", ")
	run("C", compileC(t, c))
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	check("LLVM", ll, "call void @dx_sb_reserve_exact(ptr ", ", i64 ")
	run("LLVM", compileLLVM(t, bc, ll))
}
