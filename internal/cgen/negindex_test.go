package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestNegativeIndices holds both backends to SPEC §4.1: an index is an
// int, and one below zero is out of range as one past the end is, so it
// traps where an index past the end traps, and a get gives None; a
// length or a count below zero traps. Each case runs its body with n,
// -1, which the checker cannot see is negative.
func TestNegativeIndices(t *testing.T) {
	needCC(t)
	const oob, slice, length = "index out of range", "slice bounds out of range", "length below zero"
	cases := []struct {
		name, body string
		panic      string // "" when the body runs to the end and prints ok
	}{
		{"list", "let xs = three()\n    print(f\"{xs[n]}\")", oob},
		{"list-store", "let mut xs = three()\n    xs[n] = 4", oob},
		{"array", "let a: [3]int = [1, 2, 3]\n    print(f\"{a[n]}\")", oob},
		{"slice", "let xs = three()\n    let s = xs[..]\n    print(f\"{s[n]}\")", oob},
		{"string", "let s = \"abc\"\n    print(f\"{s[n]}\")", oob},
		{"slice-lo", "let xs = three()\n    print(f\"{xs[n..2].len()}\")", slice},
		{"slice-hi", "let xs = three()\n    print(f\"{xs[0..n].len()}\")", slice},
		{"slice-both", "let xs = three()\n    print(f\"{xs[n - 1..n].len()}\")", slice},
		{"substring", "let s = \"abc\"\n    print(s[n..])", slice},
		{"list-get", "let xs = three()\n    if xs.get(n) == None { print(\"ok\") }", ""},
		{"list-remove", "let mut xs = three()\n    print(f\"{xs.remove(n)}\")", oob},
		{"list-swap", "let mut xs = three()\n    xs.swap(0, n)", oob},
		{"with-capacity", "let xs = List[int].with_capacity(n)\n    print(f\"{xs.len()}\")", length},
		{"filled", "let xs = List.filled(n, 0)\n    print(f\"{xs.len()}\")", length},
		{"map-capacity", "let m = Map[int, int].with_capacity(n)\n    print(f\"{m.len()}\")", length},
		{"strbuf-get", "let mut b = strbuf()\n    b.push(\"abc\")\n    if b.get(n) == None { print(\"ok\") }", ""},
		{"strbuf-copy-within", "let mut b = strbuf()\n    b.push(\"abc\")\n    b.copy_within(n, 1)", oob},
		{"strbuf-copy-within-n", "let mut b = strbuf()\n    b.push(\"abc\")\n    b.copy_within(0, n)", length},
		{"strbuf-push-repeat", "let mut b = strbuf()\n    b.push_repeat(65, n)", length},
		{"strbuf-truncate", "let mut b = strbuf()\n    b.push(\"abc\")\n    b.truncate(n)", length},
		{"strbuf-reserve", "let mut b = strbuf()\n    b.reserve(n)", length},
		{"strbuf-remove-front", "let mut b = strbuf()\n    b.push(\"abc\")\n    b.remove_front(n)", length},
		{"strbuf-substring", "let mut b = strbuf()\n    b.push(\"abc\")\n    print(b.substring(n, 2))", slice},
		{"repeat", "print(strings.repeat(\"ab\", n))", length},
		{"binary-read", "print(f\"{binary.u16_le(\"abcd\", n)}\")", oob},
		{"binary-get", "let xs: [4]u8 = [1, 2, 3, 4]\n    print(f\"{binary.get_u16_le(xs[..], n)}\")", oob},
		{"binary-put", "let mut xs: [4]u8 = [1, 2, 3, 4]\n    binary.put_u16_le(&xs[..], n, 7)", oob},
		{"simd-load", "let xs = List.filled(8, 1 as u8)\n    print(f\"{Simd[u8, 4].load(xs[..], n)}\")", oob},
		{"simd-store", "let mut xs = List.filled(8, 0.0)\n    Simd[f64, 2].splat(1.0).store(&xs[..], n)", oob},
		{"wire-get", "let xs: [8]u8 = [1, 2, 3, 4, 5, 6, 7, 8]\n    match Pair.get(xs[..], n) { None => print(\"ok\"), Some(p) => print(f\"{p.a}\") }", ""},
		{"wire-read", "match Pair.read(\"abcdefgh\", n) { None => print(\"ok\"), Some(p) => print(f\"{p.a}\") }", ""},
		{"wire-put", "let mut xs: [8]u8 = [1, 2, 3, 4, 5, 6, 7, 8]\n    Pair{ a: 1, b: 2 }.put(&xs[..], n)", oob},
		{"slices-fill", "let mut xs = three()\n    slices.fill(&xs[n..], 0)", slice},
		// An index a + b with b at least zero is added without a check
		// of its own (Info.IndexAdds): past int.max it wraps below
		// zero, and the bounds check refuses it.
		{"index-add-overflow", "let big = n + 9223372036854775807 + 1\n    let xs = three()\n    print(f\"{xs[big + 1]}\")", oob},
		{"index-add-negative", "let xs = three()\n    print(f\"{xs[n + 0]}\")", oob},
		{"add-overflow", "let big = n + 9223372036854775807 + 1\n    print(f\"{big + 1}\")", "integer overflow in +"},
	}
	for _, tc := range cases {
		for _, backend := range []string{"c", "llvm"} {
			t.Run(tc.name+"/"+backend, func(t *testing.T) {
				t.Parallel()
				if _, err := exec.LookPath(clangPath()); backend == "llvm" && err != nil {
					t.Skip("no clang")
				}
				src := "import \"encoding/binary\"\nimport \"slices\"\nimport \"strings\"\n\n" +
					"fn neg(k: int) -> int { return 0 - k }\n\n" +
					"@wire(le) @size(4) struct Pair {\n    a: u16\n    b: u16\n}\n\n" +
					"fn three() -> List[int] {\n    let mut xs = List[int]()\n    for i in 1..=3 { xs.push(i) }\n    return xs\n}\n\n" +
					"fn main() {\n    let n = neg(1)\n    " + tc.body + "\n}\n"
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "neg.dx", []byte(src))
				if len(errs) > 0 {
					t.Fatalf("check: %v", errs[0])
				}
				var bin string
				if backend == "llvm" {
					c, ll, err := GenerateLLVM(info)
					if err != nil {
						t.Fatal(err)
					}
					bin = compileLLVM(t, c, ll)
				} else {
					c, err := Generate(info)
					if err != nil {
						t.Fatal(err)
					}
					bin = compileCWith(t, target.HostCC(target.OnPath), nil, c)
				}
				out, err := exec.Command(bin).CombinedOutput()
				if tc.panic == "" {
					if err != nil || strings.TrimSpace(string(out)) != "ok" {
						t.Fatalf("want ok, got %v:\n%s", err, out)
					}
					return
				}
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
