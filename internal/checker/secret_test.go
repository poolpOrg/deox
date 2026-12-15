package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSecrets holds the checker to the rules of Secret[T]
// (docs/secrets.md), one case for each: what is allowed checks clean,
// and what is refused gives exactly the one error, whose message says
// why and what to write instead.
func TestSecrets(t *testing.T) {
	const head = `import "ffi"
struct Fe { v: [5]Secret[u64] }
extern "c" fn c_fill(p: *mut Secret[u8], n: int)
extern "c" fn c_use(p: *Secret[u8], n: int) -> Secret[u64]
extern "c" fn c_bytes(p: *u8, n: int)
let mask44: u64 = 0xfffffffffff
let ks: Secret[u64] = 5
fn widen[T: numeric](a: T) -> bool { return true }
fn same[T: equatable](a: T, b: T) -> bool { return a == b }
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
		// Foreign code is trusted with secrets its signature takes.
		{"foreign pointer to secrets", `let mut key = k
    unsafe {
        c_fill(&key[0], 2)
        let r: Secret[u64] = c_use(&key[0], 2)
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

// The C boundary already opts into foreign trust through unsafe calls
// and exported symbols. Secret types do not require a second marker.
func TestSecretForeignSignatures(t *testing.T) {
	const head = `@c struct Key { @secret bytes: [32]u8 }
extern "c" fn scalar(x: Secret[u64]) -> Secret[u64]
extern "c" fn array(x: [32]Secret[u8]) -> [32]Secret[u8]
extern "c" fn key(x: Key) -> Key
extern "c" fn view(x: []Secret[u8])
extern "c" fn plain(x: u64)
@export("secret_scalar") fn out_scalar(x: Secret[u64]) -> Secret[u64] => x
@export("secret_array") fn out_array(x: [32]Secret[u8]) -> [32]Secret[u8] => x
@export("secret_key") fn out_key(x: Key) -> Key => x
@export("secret_view") fn out_view(x: []Secret[u8]) { }
@export("secret_global") let global_key: Secret[u64] = 7
fn f(s: Secret[u64], a: [32]Secret[u8], k: Key) {
`
	for _, tc := range []struct{ name, body, want string }{
		{"typed calls", `unsafe {
            let x: Secret[u64] = scalar(s)
            let y: [32]Secret[u8] = array(a)
            let z: Key = key(k)
            view(a[..])
        }`, ""},
		{"unsafe required", `discard scalar(s)`, "unsafe"},
		{"public scalar refused", `unsafe { plain(s) }`, "declassify"},
		{"explicit declassification", `unsafe { plain(declassify(s)) }`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := Check(Config{StdRoot: stdRoot}, "foreign.dx", []byte(head+tc.body+"\n}"))
			var msgs []string
			for _, e := range errs {
				msgs = append(msgs, e.Msg)
			}
			got := strings.Join(msgs, "\n")
			if tc.want == "" && len(errs) != 0 || tc.want != "" && (len(errs) != 1 || !strings.Contains(got, tc.want)) {
				t.Fatalf("want %q, got %q", tc.want, got)
			}
		})
	}
}
