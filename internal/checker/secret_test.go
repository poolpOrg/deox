package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
)

// TestSecrets holds the checker to the rules of Secret[T]
// (docs/secrets.md), one case for each: what is allowed checks clean,
// and what is refused gives exactly the one error, whose message says
// why and what to write instead.
func TestSecrets(t *testing.T) {
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	const head = `import "ffi"
struct Fe { v: [5]Secret[u64] }
extern "c" fn c_fill(p: *mut Secret[u8], n: int)
extern "c" fn c_use(p: *Secret[u8], n: int) -> u64
extern "c" fn c_bytes(p: *u8, n: int)
let mask44: u64 = 0xfffffffffff
let ks: Secret[u64] = 5
pub fn widen[T: numeric](a: T) -> bool { return true }
pub fn same[T: equatable](a: T, b: T) -> bool { return a == b }
fn take(s: Secret[u64]) -> Secret[u64] { return s }
fn fill(b: mut [4]Secret[u8]) { b[0] = 1 }
fn f(a: Secret[u64], b: Secret[u64], p: u64, q: u32, n: int, x: Secret[i32], k: [2]Secret[u8], j: [2]Secret[u8], tab: [4]u8, fe: Fe, ge: Fe) {
`
	cases := []struct {
		name, body, want string
	}{
		// Allowed: what takes the same time whatever the bits are.
		{"bitwise", `let r: Secret[u64] = (a & b) | (a ^ ~b)`, ""},
		{"public operand", `let r: Secret[u64] = a & mask44 | p`, ""},
		{"constant operand", `let r: Secret[u64] = a ^ 0xff`, ""},
		{"wrapping forms", `let r: Secret[u64] = u64.wrapping_mul(u64.wrapping_sub(u64.wrapping_add(a, p), b), 3)`, ""},
		{"shift by public count", `let r: Secret[u64] = (a >> 63) << n`, ""},
		{"comparison is a mask", `let m: Secret[u64] = a < b
    let e: Secret[u64] = a == p
    let s: Secret[i32] = x >= -1`, ""},
		{"widening", `let w: Secret[u128] = a as u128
    let v: Secret[i64] = x as i64
    let u: Secret[u64] = u32.truncate(a) as Secret[u64]`, ""},
		{"truncation", `let r: Secret[u8] = u8.truncate(a)`, ""},
		{"public becomes secret", `let s: Secret[u64] = p
    let t = take(p)
    let u = p as Secret[u64]`, ""},
		{"declassify", `let r: u64 = declassify(a) + p`, ""},
		{"public array becomes secret", `let s: [4]Secret[u8] = tab
    let g = Fe{ v: [p, p, p, p, p] }`, ""},
		{"public array, mut", `let mut t = tab
    fill(&t)`, "cannot pass &t of type [4]u8 as mut [4]Secret[u8]"},
		{"public slice", `let s: []Secret[u8] = tab[..]`, "cannot use a value of type []u8 as []Secret[u8] in let"},
		{"array of another length", `let s: [2]Secret[u8] = tab`, "cannot use a value of type [4]u8 as [2]Secret[u8] in let"},
		// A pointer to secrets still crosses as its signature says, until
		// #1793's open question is settled; a secret number does not.
		{"foreign pointer to secrets", `let mut key = k
    unsafe {
        c_fill(&key[0], 2)
        let r: Secret[u64] = c_use(&key[0], 2) as Secret[u64]
        let at: *Secret[u8] = &key[0]
        let first: Secret[u8] = *at
    }`, ""},
		{"as_void of secrets", `let mut key = k
    unsafe { let v = ffi.as_void(&key[0]) }`, "ffi.as_void(&key[0]) makes the Secret[u8] it points at readable as plain bytes; declare the C function with a *Secret[u8] parameter, which C is trusted with as its signature is, or declassify the values first, where they are meant to be seen"},
		{"as_void of a struct of secrets", `let mut g = fe
    unsafe { let v = ffi.as_void(&g) }`, "ffi.as_void(&g) makes the Fe it points at readable as plain bytes; declare the C function with a *Fe parameter, which C is trusted with as its signature is, or declassify the values first, where they are meant to be seen"},
		{"as_void of public bytes", `let mut t = tab
    unsafe { let v = ffi.as_void(&t[0]) }`, ""},
		{"secrets as public bytes to C", `let mut key = k
    unsafe { c_bytes(&key[0], 2) }`, "&key[0] points at a Secret[u8], and C reads parameter p of c_bytes, a *u8, as public data; declare it *Secret[u8], which C is trusted with as its signature is, or declassify the values into a public buffer first, where they are meant to be seen"},
		{"index by public", `let r: Secret[u8] = k[n] ^ k[0]`, ""},
		{"compound assignment", `let mut m = a
    m ^= p
    m &= b
    m >>= 3`, ""},
		{"collections hold secrets", `let mut l = [Secret[u8]][]
    l.push(k[0])
    let o: Option[Secret[u64]] = Some(a)`, ""},
		{"package-level secret", `let r: Secret[u64] = ks == 5`, ""},

		// Refused, with the fix.
		{"trapping add", `let r = a + b`, "a + b traps on overflow, and the trap is a branch on secrets; write u64.wrapping_add(a, b)"},
		{"trapping sub with public", `let r = a - p`, "a - p traps on overflow, and the trap is a branch on secrets; write u64.wrapping_sub(a, p)"},
		{"trapping mul", `let r = a * 3`, "a * 3 traps on overflow, and the trap is a branch on secrets; write u64.wrapping_mul(a, 3)"},
		{"power of a secret", `let r = u64.wrapping_pow(a, 3)`, "u64.wrapping_pow is a loop, a branch on a secret; multiply with u64.wrapping_mul"},
		{"secret exponent", `let r = u64.wrapping_pow(p, a)`, "u64.wrapping_pow is a loop, a branch on a secret; multiply with u64.wrapping_mul"},
		{"negation", `let r = -x`, "-x traps on the smallest value, and the trap is a branch on a secret; write i32.wrapping_sub(0, x)"},
		{"compound add", `let mut m = a
    m += b`, "m += b traps on overflow, and the trap is a branch on secrets; write m = u64.wrapping_add(m, b)"},
		{"division", `let r = a / 16`, "a / 16 divides a secret, and a division takes a time that depends on its operands on most processors, which is how KyberSlash read keys; a division by a constant power of two is a shift and its remainder a mask, and anything else is computed by multiplication"},
		{"remainder", `let r = p % a`, "p % a divides a secret, and a division takes a time that depends on its operands on most processors, which is how KyberSlash read keys; a division by a constant power of two is a shift and its remainder a mask, and anything else is computed by multiplication"},
		{"compound division", `let mut m = a
    m %= 2`, "m %= 2 divides a secret, and a division takes a time that depends on its operands on most processors; a division by a constant power of two is a shift and its remainder a mask"},
		{"shift by secret", `let r = p << a`, "p << a shifts by a secret count, and the check of the count is a branch on it; shift by a public count, or compute the shifts and choose with subtle.choose_secret"},
		{"if", `if a == b { }`, "if takes a bool, and a == b is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(a == b) != 0, where the outcome is public"},
		{"while", `while a < b { }`, "while takes a bool, and a < b is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(a < b) != 0, where the outcome is public"},
		{"and", `let r = a == b && true`, "&& takes a bool, and a == b is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(a == b) != 0, where the outcome is public"},
		{"not", `let r = !a`, "! takes a bool, and a is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(a) != 0, where the outcome is public"},
		{"guard", `match p {
        v if a == v => {}
        _ => {}
    }`, "a guard takes a bool, and a == v is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(a == v) != 0, where the outcome is public"},
		{"match", `match a {
        0 => {}
        _ => {}
    }`, "match on a, a Secret[u64], is a branch on a secret, and which arm runs shows in the time taken; compute each result and pick with subtle.choose_secret"},
		{"pattern", `match (p, a) {
        (_, 0) => {}
        _ => {}
    }`, "this pattern compares a Secret[u64], and which arm runs shows in the time taken; compute a mask with == and pick with subtle.choose_secret, or match on declassify(...) where the outcome is public"},
		{"for bound", `for i in 0..n as Secret[int] { }`, "a range bound of Secret[int] is a branch on a secret at every step, which shows in the time taken; loop to a public bound and keep what each step gives with subtle.choose_secret"},
		{"index by secret", `let r = tab[n as Secret[int]]`, "tab[n as Secret[int]] is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask, as subtle.lookup(table, width, i, &out) does"},
		{"array equality", `let r = k == j`, "k == j compares secrets and stops at the first difference, which shows in the time taken; write subtle.equal_secrets(a, b), a mask, and declassify it where the answer is meant to be known"},
		{"struct equality", `let r = fe != ge`, "fe != ge compares secrets and stops at the first difference, which shows in the time taken; write subtle.equal_secrets(a, b), a mask, and declassify it where the answer is meant to be known"},
		{"to public", `let r: u64 = a`, "a is a Secret[u64], and a secret is not given where a public u64 is wanted (let); declassify(a) lets it out, where that is meant"},
		{"to public argument", `assert(a)`, "cannot use a, which holds secrets, as bool in argument cond of assert; a secret becomes public only through declassify"},
		{"conversion to public", `let r = a as u64`, "a as u64 would make a public u64 of a secret; declassify(a) lets a secret out, where that is meant"},
		{"narrowing", `let r = a as u32`, "a as u32 traps when the value does not fit, and the trap is a branch on a secret; write u32.truncate(a), which keeps the low bits"},
		{"signed to unsigned", `let r = x as u64`, "x as u64 traps when the value does not fit, and the trap is a branch on a secret; write u64.truncate(x), which keeps the low bits"},
		{"saturation", `let r = u8.saturate(a)`, "u8.saturate(a) clamps by comparing, a branch on a secret; write u8.truncate(a), or pick with subtle.choose_secret"},
		{"to float", `let r = a as f64`, "cannot convert Secret[u64] to f64; a secret converts to the integer types only, and stays secret"},
		{"checked form", `let r = u64.checked_add(a, 1)`, "u64.checked_add tests the result, a branch on a secret; write u64.wrapping_add"},
		{"wrapping form of another width", `let r = u32.wrapping_add(a, q)`, "cannot use Secret[u64] as an operand of u32.wrapping_add: both operands are u32, or Secret[u32]"},
		{"other public type", `let r = a & q`, "mismatched types Secret[u64] and u32; beside a Secret[u64] only another one, a u64, which is taken as secret, or a constant can stand"},
		{"formatting", `println(f"{a}")`, "a is a Secret[u64], and formatting it writes the secret out; declassify(a) first, where it is meant to be seen"},
		{"numeric bound", `let r = widen(a)`, "Secret[u64] does not satisfy numeric: it is not numeric"},
		{"equatable bound", `let r = same(a, b)`, "Secret[u64] does not satisfy equatable: it is not equatable"},
		{"map key", `let r = [Secret[u8], int]{}`, "Secret[u8] cannot be hashed: it holds secrets, and a table finds a key by comparing it, which shows the secret in the time taken; key by a public value, or declassify where the key is meant to be public"},
		{"not an integer", `let r: Secret[string] = "k"`, "Secret takes an integer type, not string: a secret is a number whose bits the checker keeps out of the program's timing; hold other secret data in an array of them, as [32]Secret[u8]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := head + "    " + tc.body + "\n}\n"
			_, errs := Check(Config{StdRoot: stdRoot}, "secret.dx", []byte(src))
			var msgs []string
			for _, e := range errs {
				msgs = append(msgs, e.Msg)
			}
			if tc.want == "" {
				if len(msgs) > 0 {
					t.Errorf("want no error, got:\n%s", strings.Join(msgs, "\n"))
				}
				return
			}
			if len(msgs) != 1 || msgs[0] != tc.want {
				t.Errorf("want the one error\n%s\ngot:\n%s", tc.want, strings.Join(msgs, "\n"))
			}
		})
	}
}

// TestSecretsPoly1305 holds std/crypto/poly1305 to the rules: the
// package checks clean, and a copy whose last reduction picks its
// result with an if, as it would be written without secrets, is
// refused there with the one error, which names the fix.
func TestSecretsPoly1305(t *testing.T) {
	pkg := filepath.Join(stdRoot, "crypto", "poly1305")
	src, err := os.ReadFile(filepath.Join(pkg, "poly1305.dx"))
	if err != nil {
		t.Fatal(err)
	}
	// What poly1305.dx calls into beside it: other.dx, the portable
	// stand-ins for the vector kernel, built here whatever the
	// architecture, since a copy outside std may not import internal/cpu.
	other, err := os.ReadFile(filepath.Join(pkg, "other.dx"))
	if err != nil {
		t.Fatal(err)
	}
	others := map[string][]byte{"other.dx": []byte(strings.Replace(string(other), "@build(arch != \"amd64\")\n", "", 1))}
	const pick = `    let keep_g = u64.wrapping_sub(0, g2 >> 2)
    let h0 = subtle.choose_secret(keep_g, u64.truncate(g0), h[0])
    let h1 = subtle.choose_secret(keep_g, u64.truncate(g1), h[1])
`
	const branch = `    let mut h0 = h[0]
    let mut h1 = h[1]
    if g2 >> 2 != 0 {
        h0 = u64.truncate(g0)
        h1 = u64.truncate(g1)
    }
`
	if !strings.Contains(string(src), pick) {
		t.Fatalf("poly1305.dx no longer picks with subtle.choose_secret as this test expects:\n%s", pick)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"as it is", string(src), ""},
		{"with an if", strings.Replace(string(src), pick, branch, 1),
			"if takes a bool, and g2 >> 2 != 0 is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(g2 >> 2 != 0) != 0, where the outcome is public"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "poly1305.dx"), []byte(tc.text), 0o644); err != nil {
				t.Fatal(err)
			}
			for n, b := range others {
				if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
			var msgs []string
			for _, e := range errs {
				msgs = append(msgs, e.Msg)
			}
			if tc.want == "" && len(msgs) > 0 || tc.want != "" && (len(msgs) != 1 || msgs[0] != tc.want) {
				t.Errorf("want %q, got:\n%s", tc.want, strings.Join(msgs, "\n"))
			}
		})
	}
}

// The C boundary (#1793, "require declassify"): a Secret of a number
// is refused on C's side of every crossing, with the message that says
// what to write, and passes once the program writes it. Arrays, structs,
// pointers and slices of secrets wait for #1793's open question and
// cross as before; an exported value holding a secret is refused
// whatever its shape.
func TestSecretForeignSignatures(t *testing.T) {
	const rule = "a secret never crosses to C unmarked (SPEC §4.6, #1793)"
	cases := []struct {
		name, src string
		want      []string
	}{
		{"extern parameter", `extern "c" fn mix(x: Secret[u64])
fn f(s: Secret[u64]) {
    unsafe { mix(s) }
}`, []string{
			"mix's parameter x is Secret[u64], and " + rule + ": declare it u64, and pass declassify(...) where mix is called",
			"s goes to C in this call of mix: pass declassify(s), and declare parameter x u64; " + rule,
		}},
		{"extern parameter, a number passed", `extern "c" fn mix(x: Secret[u64])
fn f() {
    unsafe { mix(3) }
}`, []string{
			"mix's parameter x is Secret[u64], and " + rule + ": declare it u64, and pass declassify(...) where mix is called",
		}},
		{"extern result", `extern "c" fn get() -> Secret[u64]
fn f() -> Secret[u64] {
    unsafe { return get() }
}`, []string{
			"get returns Secret[u64], and " + rule + ": declare it -> u64, and make it a secret where it is received, get(...) as Secret[u64]",
			"the result of get comes from C: receive it as (get(...) as Secret[u64]), and declare get -> u64; " + rule,
		}},
		{"variadic part", `extern "c" fn printf(fmt: *u8, ...) -> int
fn f(fmt: *u8, s: Secret[u64], a: [2]Secret[u8]) {
    unsafe {
        discard printf(fmt, s)
        discard printf(fmt, a)
    }
}`, []string{
			"s is Secret[u64], in the variadic part of printf, and " + rule + ": pass declassify(s)",
			"a holds a secret, in the variadic part of printf, and " + rule + ": pass public values",
		}},
		{"C function type", `extern "c" fn on(f: extern "c" fn(Secret[u64]) -> Secret[u64])`, []string{
			"parameter 1 of a C function type is Secret[u64], and " + rule + ": declare it u64, and declassify what goes to C, or classify what comes from it, where the function is called or defined",
			"the result of a C function type is Secret[u64], and " + rule + ": declare it u64, and declassify what goes to C, or classify what comes from it, where the function is called or defined",
		}},
		{"export parameter and result", `@export("out") fn out(x: Secret[u64]) -> Secret[u64] => x`, []string{
			"@export: parameter x of out is Secret[u64], and " + rule + ": declare it u64, and make it a secret in the body, x as Secret[u64]",
			"@export: out returns Secret[u64], and " + rule + ": declare it -> u64, and return declassify(...)",
		}},
		{"exported value", `@c struct Key { @secret bytes: [32]u8 }
@export("secret_global") let global_key: Secret[u64] = 7
@export("secret_struct") let global_struct: Key = Key{ bytes: [32]u8{} }`, []string{
			"@export: global_key is Secret[u64], which holds a secret, and C reads and writes an exported value at any time: " + rule + ", so keep the secret in deox and export a public value",
			"@export: global_struct is Key, which holds a secret, and C reads and writes an exported value at any time: " + rule + ", so keep the secret in deox and export a public value",
		}},
		{"declassified at the crossing", `extern "c" fn mix(x: u64)
extern "c" fn get() -> u64
extern "c" fn printf(fmt: *u8, ...) -> int
@export("out") fn out(x: u64) -> u64 {
    let s = x as Secret[u64]
    return declassify(s)
}
fn f(fmt: *u8, s: Secret[u64]) -> Secret[u64] {
    unsafe {
        mix(declassify(s))
        discard printf(fmt, declassify(s))
        return get() as Secret[u64]
    }
}`, nil},
		{"a user's asm function is a crossing", `extern "c" fn k(x: Secret[u64]) -> Secret[u64] asm {
    amd64 {
        "mov rax, rdi"
        "ret"
    }
    arm64 {
        "ret"
    }
}`, []string{
			"k's parameter x is Secret[u64], and " + rule + ", into assembly too, which the checker does not read: declare it u64, and pass declassify(...) where k is called",
			"k returns Secret[u64], and " + rule + ", into assembly too, which the checker does not read: declare it -> u64, and make it a secret where it is received, k(...) as Secret[u64]",
		}},
		{"aggregates and pointers wait for the open question", `@c struct Key { @secret bytes: [32]u8 }
extern "c" fn array(x: [32]Secret[u8]) -> [32]Secret[u8]
extern "c" fn key(x: Key) -> Key
extern "c" fn view(x: []Secret[u8])
extern "c" fn fill(p: *mut Secret[u8], n: int)
fn f(a: [32]Secret[u8], k: Key) {
    let mut b = a
    unsafe {
        let y: [32]Secret[u8] = array(a)
        let z: Key = key(k)
        view(a[..])
        fill(&b[0], 32)
    }
}`, nil},
		{"public scalar refused", `extern "c" fn plain(x: u64)
fn f(s: Secret[u64]) {
    unsafe { plain(s) }
}`, []string{"declassify(s) lets it out"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := Check(Config{StdRoot: stdRoot}, "foreign.dx", []byte(tc.src+"\n"))
			var msgs []string
			for _, e := range errs {
				msgs = append(msgs, e.Msg)
			}
			ok := len(msgs) == len(tc.want)
			for i := 0; ok && i < len(msgs); i++ {
				// The whole message, but for the case that holds the
				// older refusal of a secret given as a public number.
				ok = msgs[i] == tc.want[i] || tc.name == "public scalar refused" && strings.Contains(msgs[i], tc.want[i])
			}
			if !ok {
				t.Errorf("want:\n%s\ngot:\n%s", strings.Join(tc.want, "\n"), strings.Join(msgs, "\n"))
			}
		})
	}
}

// Which asm function is the standard library's, and so no crossing, is
// decided by where its file lies, under the library's root: a path
// beside it that starts the same is not under it (#1793). Links are
// resolved: a root reached through a link is the root, and a link
// inside it that leads out leads out (asm's review of #1902).
func TestUnderStd(t *testing.T) {
	t.Parallel()
	c := newChecker(Config{StdRoot: stdRoot})
	for file, want := range map[string]bool{
		filepath.Join(stdRoot, "runtime", "switch", "entry_none_arm.dx"): true,
		filepath.Join(stdRoot, "x.dx"):                                   true,
		stdRoot + "x" + string(filepath.Separator) + "a.dx":              false,
		filepath.Join(t.TempDir(), "kern.dx"):                            false,
		"":                                                               false,
	} {
		if got := c.underStd(file); got != want {
			t.Errorf("underStd(%q) = %v, want %v", file, got, want)
		}
	}

	// A root of its own, reached through a link, with a link inside it
	// that leads out.
	root, out, links := t.TempDir(), t.TempDir(), t.TempDir()
	for _, f := range []string{filepath.Join(root, "a.dx"), filepath.Join(out, "b.dx")} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	linked := filepath.Join(links, "std")
	if err := os.Symlink(root, linked); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if err := os.Symlink(out, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	for _, cfgRoot := range []string{root, linked} {
		c := newChecker(Config{StdRoot: cfgRoot})
		for file, want := range map[string]bool{
			filepath.Join(root, "a.dx"):          true,
			filepath.Join(linked, "a.dx"):        true,
			filepath.Join(root, "out", "b.dx"):   false,
			filepath.Join(linked, "out", "b.dx"): false,
			filepath.Join(out, "b.dx"):           false,
			// A source given in memory, not on disk, under the linked
			// root: resolved as far as it exists (asm's review of #1923).
			filepath.Join(linked, "new", "c.dx"): true,
			filepath.Join(linked, "out", "d.dx"): false,
		} {
			if got := c.underStd(file); got != want {
				t.Errorf("root %s: underStd(%q) = %v, want %v", cfgRoot, file, got, want)
			}
		}
	}

	// The asm crossing rule reads a file by its directory: a file
	// linked into the library is the library's wherever it points; a
	// directory linked into it that leads out is not.
	if err := os.Symlink(filepath.Join(out, "b.dx"), filepath.Join(root, "linked.dx")); err != nil {
		t.Fatal(err)
	}
	asm := &ast.FuncDecl{Name: "k", Extern: "c", Asm: &ast.AsmStmt{}}
	c = newChecker(Config{StdRoot: root})
	for file, crosses := range map[string]bool{
		filepath.Join(root, "a.dx"):        false,
		filepath.Join(root, "linked.dx"):   false,
		filepath.Join(root, "out", "b.dx"): true,
		filepath.Join(out, "b.dx"):         true,
	} {
		c.file = file
		if got := c.crossingDecl(asm); got != crosses {
			t.Errorf("crossingDecl of an asm function in %s = %v, want %v", file, got, crosses)
		}
	}
}
