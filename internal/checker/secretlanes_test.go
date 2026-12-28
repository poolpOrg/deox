package checker

import (
	"strings"
	"testing"
)

// TestSecretLanes holds the checker to the rules of secret lanes,
// Simd[Secret[T], N] (docs/secrets.md, "Secrets in vectors"): the
// operations that are straight-line code check clean, and every other
// gives exactly the one error, which says why and what to write.
func TestSecretLanes(t *testing.T) {
	// V stands for Simd[Secret[u32], 4], in the source and the messages.
	const head = `struct Holds { v: V }
pub fn same[T: equatable](a: T, b: T) -> bool { return a == b }
fn f(a: V, b: V, p: Simd[u32, 4], s: Secret[u32], q: u32, n: int, ks: [4]Secret[u32], ps: [4]u32, buf: mut [8]Secret[u32], m: Mask[Secret[u32], 4]) {
`
	cases := []struct {
		name, body, want string
	}{
		// Allowed: the lanes of the scalar rules.
		{"bitwise", `let r: V = (a & b) | (a ^ ~b)`, ""},
		{"wrapping forms", `let r: V = V.wrapping_mul(V.wrapping_sub(V.wrapping_add(a, b), b), a)`, ""},
		{"shift by public count", `let r: V = (a << 7) | (b >> n)`, ""},
		{"splat of a secret", `let r = V.splat(s)`, ""},
		{"public becomes secret", `let r: V = p
    let t = V.wrapping_add(a, p)
    let u: V = V.splat(q)
    let w: V = [1, 2, 3, 4]`, ""},
		{"a lane is a secret", `let l: Secret[u32] = a[2]
    let mut r = a
    r[0] = s
    r[1] = q`, ""},
		{"array of secrets", `let r = ks as V
    let back: [4]Secret[u32] = a as [4]Secret[u32]
    let up = ps as V`, ""},
		{"shuffle and bits", `let r = a.shuffle([3, 2, 1, 0])
    let w = a.shuffle_with(b, [0, 4, 1, 5])
    let x = Simd[Secret[u8], 16].from_bits(a)`, ""},
		{"load and store", `let r = V.load(buf[..], 0)
    r.store(&buf[..], 4)`, ""},
		{"truncate and reverse", `let r = Simd[Secret[u8], 4].truncate(a).reverse()`, ""},
		{"mask choose", `let r: V = m.choose(a, b)`, ""},
		{"declassify", `let r: Simd[u32, 4] = declassify(a)
    let l: u32 = declassify(a[0])`, ""},
		{"public beside secret", `let r: V = p ^ a
    let t: V = (a & p) | p`, ""},
		{"compound", `let mut r = a
    r ^= b
    r <<= 3`, ""},
		// Refused.
		{"add traps", `let r = a + b`, "a.add(b) traps when a lane overflows, a branch on a secret; write V.wrapping_add(a, b)"},
		{"mul traps", `let r = a * b`, "a.mul(b) traps when a lane overflows, a branch on a secret; write V.wrapping_mul(a, b)"},
		{"neg", `let r = -Simd[Secret[i32], 4].splat(1)`, "Simd[Secret[i32], 4].splat(1).neg() traps on the smallest value, a branch on a secret; write Simd[Secret[i32], 4].wrapping_sub(Simd[Secret[i32], 4].splat(0), Simd[Secret[i32], 4].splat(1))"},
		{"equality", `let r = a == b`, "a == b compares secret lanes and gives a bool, which shows in the time taken; XOR them and declassify where the answer is meant to be known"},
		{"lane comparison", `let r = a.lt(b)`, "a.lt(b) compares secret lanes, which is not built yet (docs/secrets.md, \"Secrets in vectors\"); XOR them, and declassify where the answer is meant to be known"},
		{"min", `let r = a.min(b)`, "a.min(b) picks by the value of a secret lane, which a compiler may do with a branch; use the wrapping forms and masks"},
		{"saturating", `let r = V.saturating_add(a, b)`, "V.saturating_add(a, b) picks by the value of a secret lane, which a compiler may do with a branch; use the wrapping forms and masks"},
		{"checked", `let r = V.checked_add(a, b)`, "V.checked_add(a, b) picks by the value of a secret lane, which a compiler may do with a branch; use the wrapping forms and masks"},
		{"reduce", `let r = a.reduce_sum()`, "a.reduce_sum() lets out what the secret lanes of a hold; declassify(a) gives them, where they are meant to be seen"},
		{"format", `let r = f"{a}"`, "a is a V, and formatting it writes the secret out; declassify(a) first, where it is meant to be seen"},
		{"mask any", `let r = m.any()`, "m.any() lets out what the secret lanes of m hold; declassify(m) gives them, where they are meant to be seen"},
		{"shift by secret", `let r = a << s`, "a.shl(s) shifts by a secret count, which may take time that depends on it; shift by a public amount"},
		{"secret to public", `let r: Simd[u32, 4] = a`, "cannot use a, which holds secrets, as Simd[u32, 4] in let; a secret becomes public only through declassify"},
		{"convert to public", `let r = a as Simd[u32, 4]`, "cannot convert V to Simd[u32, 4]: its lanes are secret; declassify(a) gives them, where they are meant to be seen"},
		{"secret array to public", `let r = ks as Simd[u32, 4]`, "cannot convert [4]Secret[u32] to Simd[u32, 4]: its lanes are secret; declassify(ks) gives them, where they are meant to be seen"},
		{"lanes conversion", `let r = a as Simd[Secret[u64], 4]`, "cannot convert V to Simd[Secret[u64], 4]: a lane converted as a number is checked, a branch on each secret; truncate with Simd[Secret[u64], 4].truncate(a), or widen lane by lane"},
		{"lane to public", `let r: u32 = a[0]`, "a[0] is a Secret[u32], and a secret is not given where a public u32 is wanted (let); declassify(a[0]) lets it out, where that is meant"},
		{"index by a secret", `let r = a[s]`, "a[s] is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask, as subtle.lookup(table, width, i, &out) does"},
		{"equatable", `let r = same(a, b)`, "V does not satisfy equatable: it is not equatable"},
		{"branch on a lane", `if a[0] == 0 { return }`, "if takes a bool, and a[0] == 0 is a Secret[u32]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(a[0] == 0) != 0, where the outcome is public"},
		{"float lanes", `let r: Simd[Secret[f32], 4] = Simd[Secret[f32], 4].splat(1.0)`, "Secret takes an integer type, not f32: a secret is a number whose bits the checker keeps out of the program's timing; hold other secret data in an array of them, as [32]Secret[u8]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.ReplaceAll(head+"    "+tc.body+"\n}\n", "V", "Simd[Secret[u32], 4]")
			_, errs := Check(Config{StdRoot: stdRoot}, "lanes.dx", []byte(src))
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
			want := strings.ReplaceAll(tc.want, "V", "Simd[Secret[u32], 4]")
			if len(msgs) != 1 || msgs[0] != want {
				t.Errorf("want the one error\n%s\ngot:\n%s", want, strings.Join(msgs, "\n"))
			}
		})
	}
}
