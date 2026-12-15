package cgen

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretMoveExprCases each move c, a resource of 480 bytes of @secret
// words (secretMoveSource's Cipher), from inside an expression that
// opens a block or a branch of its own, and end with d, where the value
// went, and miss, which a case that checks the value itself sets. The
// moves at a statement's level are TestSecretMoveLeavesNothing's.
var secretMoveExprCases = []struct{ name, body string }{
	{"or's fallback", "let none: Option[Cipher] = None\n    let d = none or c\n    let miss = 0"},
	{"or's left side", "let d = some_of(c) or mk(b)\n    let miss = 0"},
	{"a call in or's fallback", "let none: Option[Cipher] = None\n    let d = none or pass(c)\n    let miss = 0"},
	{"if's then", "let d = if b != 0 { c } else { mk(b) }\n    let miss = 0"},
	{"if's else", "let d = if b == 0 { mk(b) } else { c }\n    let miss = 0"},
	{"a call in if's then", "let d = if b != 0 { pass(c) } else { mk(b) }\n    let miss = 0"},
	{"match's first arm", "let d = match b & 1 {\n        0 => c\n        _ => mk(b)\n    }\n    let miss = 0"},
	{"match's second arm", "let d = match (b | 1) & 1 {\n        0 => mk(b)\n        _ => c\n    }\n    let miss = 0"},
	{"a call in a match arm", "let d = match b & 1 {\n        0 => pass(c)\n        _ => mk(b)\n    }\n    let miss = 0"},
	{"a => body", "let d = arrow(c)\n    let miss = 0"},
	{"a call in a => body", "let d = arrow_call(c)\n    let miss = 0"},
	{"a closure's body", "let f = fn(x: Cipher) -> Cipher { return x }\n    let d = f(c)\n    let miss = 0"},
	{"a call in a closure's body", "let f = fn(x: Cipher) -> Cipher { return pass(x) }\n    let d = f(c)\n    let miss = 0"},
	{"&&'s right side", "let mut miss = 1\n    if b != 0 && holds(c, b) { miss = 0 }\n    let d = mk(b)"},
	{"||'s right side", "let mut miss = 1\n    if b == 0 || holds(c, b) { miss = 0 }\n    let d = mk(b)"},
	{"a for loop's list", "let mut miss = 1\n    for x in [c] { if wrong(x, b) == 0 { miss = 0 } }\n    let d = mk(b)"},
	{"a struct literal's field", "let mut miss = 1\n    if holds_in(Holder{ c: c, x: 1 }, b) { miss = 0 }\n    let d = mk(b)"},
	{"a list literal's element", "let mut l = [c]\n    let d = l.pop() or panic(\"empty\")\n    let miss = 0"},
	{"a return's if", "let d = ret_if(c, b)\n    let miss = 0"},
	{"a ? operand", "let d = tried(c) or panic(\"tried\")\n    let miss = 0"},
	{"a call as a ? operand", "let d = tried_call(c) or panic(\"tried\")\n    let miss = 0"},
	{"a match in an if", "let d = if b != 0 {\n        match b & 1 {\n            0 => pass(c)\n            _ => mk(b)\n        }\n    } else { mk(b) }\n    let miss = 0"},
	{"an if in an or", "let none: Option[Cipher] = None\n    let d = none or (if b != 0 { c } else { mk(b) })\n    let miss = 0"},
	{"an or in a match arm", "let none: Option[Cipher] = None\n    let d = match b & 1 {\n        0 => none or c\n        _ => mk(b)\n    }\n    let miss = 0"},
}

// secretMoveExprHelpers are the cases' functions.
const secretMoveExprHelpers = `
fn mk(b: u64) -> Cipher {
    let mut c = Cipher{ keys: Keys{ k: [60]u64{} }, id: 1 }
    fill(&c, b)
    return c
}

fn some_of(x: Cipher) -> Option[Cipher] => Some(x)

fn arrow(x: Cipher) -> Cipher => x

fn arrow_call(x: Cipher) -> Cipher => pass(x)

fn holds(x: Cipher, b: u64) -> bool {
    let ok = wrong(x, b) == 0
    drop(x)
    return ok
}

fn holds_in(h: Holder, b: u64) -> bool {
    let ok = wrong(h.c, b) == 0
    drop(h)
    return ok
}

fn ret_if(x: Cipher, b: u64) -> Cipher {
    let y = pass(x)
    return if b != 0 { y } else { mk(b) }
}

fn ok_of(x: Cipher) -> Result[Cipher, int] => Ok(x)

fn tried(x: Cipher) -> Result[Cipher, int] {
    let r: Result[Cipher, int] = Ok(x)
    let y = r?
    return Ok(y)
}

fn tried_call(x: Cipher) -> Result[Cipher, int] {
    let y = ok_of(x)?
    return Ok(y)
}
`

// secretMoveExprSource is secretMoveSource's declarations, without its
// stage and main, with a function a case and a main that runs them all.
func secretMoveExprSource() string {
	decls := secretMoveSource[:strings.Index(secretMoveSource, "@noinline fn stage(")]
	var sb strings.Builder
	sb.WriteString(decls)
	sb.WriteString(secretMoveExprHelpers)
	for i, c := range secretMoveExprCases {
		fmt.Fprintf(&sb, "\n// %s\n@noinline fn case%d(b: u64) -> (u64, int) {\n    let mut c = mk(b)\n    discard note(&c)\n    %s\n    let src = left(b)\n    let bad = wrong(d, b) + miss\n    drop(d)\n    return (src, bad)\n}\n", c.name, i, c.body)
	}
	sb.WriteString("\nfn main() {\n    let b = seed(0xC0FFEE5E5EC00000 as u64)\n    discard scan(b)\n")
	for i := range secretMoveExprCases {
		fmt.Fprintf(&sb, "    let (s%d, w%d) = case%d(b ^ (%d << 12))\n    println(f\"case %d source {s%d} wrong {w%d}\")\n", i, i, i, i+1, i, i, i)
	}
	sb.WriteString("}\n")
	return sb.String()
}

// TestSecretMoveInExpressions holds a move of a value that holds secrets
// to its source being wiped wherever the move is written (#1509): in a
// branch of an `or`, an `if` or a `match` used as a value, a `=>` body,
// a closure's body, a short-circuit condition, a `for` loop's list, a
// struct or a list literal, a `return`, a `?` operand, and nested; and
// to the value arriving whole. Each case on both backends at -O0 and
// -O2. Linux and macOS, as TestSecretMoveLeavesNothing.
func TestSecretMoveInExpressions(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the probe's scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the probe reads the stack (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	src := secretMoveExprSource()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretmoveexpr.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v\n%s", errs, src)
	}
	line := regexp.MustCompile(`^case (\d+) source (\d+) wrong (\d+)$`)
	check := func(t *testing.T, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			m := line.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("unexpected line %q in:\n%s", l, out)
			}
			i, _ := strconv.Atoi(m[1])
			name := secretMoveExprCases[i].name
			if m[2] != "0" {
				t.Errorf("%s: right after the move, %s of the key's words are left where the value was", name, m[2])
			}
			if m[3] != "0" {
				t.Errorf("%s: %s of the key's words arrived wrong", name, m[3])
			}
			seen++
		}
		if seen != len(secretMoveExprCases) {
			t.Fatalf("%d cases of %d:\n%s", seen, len(secretMoveExprCases), out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run("c"+level, func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, secretScanFlags(level), secretMoveProbe(t, c)))
		})
		t.Run("llvm"+level, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			c, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileLLVMAt(t, level, secretScanFlags(), secretMoveProbe(t, c), ll))
		})
	}
}
