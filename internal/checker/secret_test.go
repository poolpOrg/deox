package checker

import (
	"strings"
	"testing"
)

// TestSecrets holds the checker to the rules of Secret[T]
// (docs/secrets.md), one case for each: what is allowed checks clean,
// and what is refused gives exactly the one error, whose message says
// why and what to write instead.
func TestSecrets(t *testing.T) {
	const head = `import "crypto/subtle"
struct Fe { v: [5]Secret[u64] }
let mask44: u64 = 0xfffffffffff
let ks: Secret[u64] = 5
fn widen[T: numeric](a: T) -> bool { return true }
fn same[T: equatable](a: T, b: T) -> bool { return a == b }
fn take(s: Secret[u64]) -> Secret[u64] { return s }
fn f(a: Secret[u64], b: Secret[u64], p: u64, q: u32, n: size, x: Secret[i32], k: [2]Secret[u8], j: [2]Secret[u8], tab: [4]u8, fe: Fe, ge: Fe) {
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
		{"index by public", `let r: Secret[u8] = k[n] ^ k[0]`, ""},
		{"compound assignment", `let mut m = a
    m ^= p
    m &= b
    m >>= 3`, ""},
		{"collections hold secrets", `let mut l = List[Secret[u8]]()
    l.push(k[0])
    let o: Option[Secret[u64]] = Some(a)`, ""},
		{"package-level secret", `let r: Secret[u64] = ks == 5`, ""},
		{"subtle's forms", `let r: Secret[u64] = subtle.pick(a < b, a, b)
    let e: Secret[u8] = subtle.equal_secrets(k, j)
    let l: Secret[u8] = subtle.lookup(k, a as Secret[size])`, ""},
		{"public and constant arguments to a generic secret", `let r: Secret[u64] = subtle.pick(a == p, p, 0)
    let s: Secret[u64] = subtle.pick(a, 1, b)
    let l: Secret[u8] = subtle.lookup(k, n)
    let e: Secret[u8] = subtle.equal_secrets(k[..1], j[1..])`, ""},

		// Refused, with the fix.
		{"trapping add", `let r = a + b`, "a + b traps on overflow, and the trap is a branch on secrets; write u64.wrapping_add(a, b)"},
		{"trapping sub with public", `let r = a - p`, "a - p traps on overflow, and the trap is a branch on secrets; write u64.wrapping_sub(a, p)"},
		{"trapping mul", `let r = a * 3`, "a * 3 traps on overflow, and the trap is a branch on secrets; write u64.wrapping_mul(a, 3)"},
		{"negation", `let r = -x`, "-x traps on the smallest value, and the trap is a branch on a secret; write i32.wrapping_sub(0, x)"},
		{"compound add", `let mut m = a
    m += b`, "m += b traps on overflow, and the trap is a branch on secrets; write m = u64.wrapping_add(m, b)"},
		{"division", `let r = a / 16`, "a / 16 divides a secret, and a division takes a time that depends on its operands on most processors, which is how KyberSlash read keys; a division by a constant power of two is a shift and its remainder a mask, and anything else is computed by multiplication"},
		{"remainder", `let r = p % a`, "p % a divides a secret, and a division takes a time that depends on its operands on most processors, which is how KyberSlash read keys; a division by a constant power of two is a shift and its remainder a mask, and anything else is computed by multiplication"},
		{"compound division", `let mut m = a
    m %= 2`, "m %= 2 divides a secret, and a division takes a time that depends on its operands on most processors; a division by a constant power of two is a shift and its remainder a mask"},
		{"shift by secret", `let r = p << a`, "p << a shifts by a secret count, and the check of the count is a branch on it; shift by a public count, or select between the shifts by a mask"},
		{"if", `if a == b { }`, "if takes a bool, and a == b is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one by a mask, subtle.pick(m, a, b), where m is the comparison itself; or declassify(a == b) != 0, where the outcome is public"},
		{"while", `while a < b { }`, "while takes a bool, and a < b is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one by a mask, subtle.pick(m, a, b), where m is the comparison itself; or declassify(a < b) != 0, where the outcome is public"},
		{"and", `let r = a == b && true`, "&& takes a bool, and a == b is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one by a mask, subtle.pick(m, a, b), where m is the comparison itself; or declassify(a == b) != 0, where the outcome is public"},
		{"not", `let r = !a`, "! takes a bool, and a is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one by a mask, subtle.pick(m, a, b), where m is the comparison itself; or declassify(a) != 0, where the outcome is public"},
		{"guard", `match p {
        v if a == v => {}
        _ => {}
    }`, "a guard takes a bool, and a == v is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one by a mask, subtle.pick(m, a, b), where m is the comparison itself; or declassify(a == v) != 0, where the outcome is public"},
		{"match", `match a {
        0 => {}
        _ => {}
    }`, "match on a, a Secret[u64], is a branch on a secret, and which arm runs shows in the time taken; compute each result and pick by a mask"},
		{"pattern", `match (p, a) {
        (_, 0) => {}
        _ => {}
    }`, "this pattern compares a Secret[u64], and which arm runs shows in the time taken; compute a mask with == and pick by it, or match on declassify(...) where the outcome is public"},
		{"for bound", `for i in 0..n as Secret[size] { }`, "a range bound of Secret[size] is a branch on a secret at every step, which shows in the time taken; loop to a public bound and keep what each step gives by a mask"},
		{"index by secret", `let r = tab[n as Secret[size]]`, "tab[n as Secret[size]] is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask: declare the table of Secret[u8], public as it may be, and write subtle.lookup(tab, n as Secret[size])"},
		{"secret table by secret", `let r = k[a as Secret[size]]`, "k[a as Secret[size]] is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask: subtle.lookup(k, a as Secret[size])"},
		{"table of structs by secret", `let fs: [2]Fe = [fe, ge]
    let r = fs[a as Secret[size]]`, "fs[a as Secret[size]] is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask, (m & e) | (~m & acc), where m is the comparison i == k"},
		{"array equality", `let r = k == j`, "k == j compares secrets and stops at the first difference, which shows in the time taken; write subtle.equal_secrets(k, j), a mask, and declassify it where the outcome is public"},
		{"struct equality", `let r = fe != ge`, "fe != ge compares secrets and stops at the first difference, which shows in the time taken; fold the difference over the fields, d = d | (a.f ^ b.f), and compare d with 0 as a mask"},
		{"to public", `let r: u64 = a`, "a is a Secret[u64], and a secret is not given where a public u64 is wanted (let); declassify(a) lets it out, where that is meant"},
		{"to public argument", `assert(a)`, "cannot use a, which holds secrets, as bool in argument cond of assert; a secret becomes public only through declassify"},
		{"conversion to public", `let r = a as u64`, "a as u64 would make a public u64 of a secret; declassify(a) lets a secret out, where that is meant"},
		{"narrowing", `let r = a as u32`, "a as u32 traps when the value does not fit, and the trap is a branch on a secret; write u32.truncate(a), which keeps the low bits"},
		{"signed to unsigned", `let r = x as u64`, "x as u64 traps when the value does not fit, and the trap is a branch on a secret; write u64.truncate(x), which keeps the low bits"},
		{"saturation", `let r = u8.saturate(a)`, "u8.saturate(a) clamps by comparing, a branch on a secret; write u8.truncate(a), or pick by a mask"},
		{"to float", `let r = a as f64`, "cannot convert Secret[u64] to f64; a secret converts to the integer types only, and stays secret"},
		{"checked form", `let r = u64.checked_add(a, 1)`, "u64.checked_add tests the result, a branch on a secret; write u64.wrapping_add"},
		{"wrapping form of another width", `let r = u32.wrapping_add(a, q)`, "cannot use Secret[u64] as an operand of u32.wrapping_add: both operands are u32, or Secret[u32]"},
		{"other public type", `let r = a & q`, "mismatched types Secret[u64] and u32; beside a Secret[u64] only another one, a u64, which is taken as secret, or a constant can stand"},
		{"formatting", `print(f"{a}")`, "a is a Secret[u64], and formatting it writes the secret out; declassify(a) first, where it is meant to be seen"},
		{"numeric bound", `let r = widen(a)`, "Secret[u64] does not satisfy numeric: it is not numeric"},
		{"equatable bound", `let r = same(a, b)`, "Secret[u64] does not satisfy equatable: it is not equatable"},
		{"map key", `let r = Map[Secret[u8], int]()`, "Secret[u8] cannot be hashed: it holds secrets, and a table finds a key by comparing it, which shows the secret in the time taken; key by a public value, or declassify where the key is meant to be public"},
		{"nothing to infer from", `let r = subtle.pick(1, 2, 3)`, "cannot infer T for pick; write pick[...](...)"},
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
