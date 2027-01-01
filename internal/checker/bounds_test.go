package checker

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
)

// TestBoundsProofs checks which indices the checker proves within their
// collection (bounds.go). Each line that indexes ends with a comment:
// "proven" for an index whose check goes, "checked" for one that keeps
// it. The checked lines are the ones a proof could be wrong about: a
// variable or a length that changes between the test and the index, a
// closure that changes the variable, a test on another collection, an
// int not known to be at least zero (nonneg.go). The functions that
// take an index say first that it is not below zero.
func TestBoundsProofs(t *testing.T) {
	src := `type Slot = int
fn first(xs: List[int]) -> int {
    if xs.len() > 0 { return xs[0] }            // checked
    return 0
}
fn last(xs: List[int]) -> int {
    return xs[xs.len() - 1]                     // checked
}
fn guarded(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i < xs.len() { return xs[i] }            // proven
    return 0
}
fn guarded_neg(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if !(i >= xs.len()) { return xs[i] }        // proven
    return 0
}
fn early(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i >= xs.len() { return -1 }
    return xs[i]                                // proven
}
fn early_else(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i < xs.len() { } else { return -1 }
    return xs[i]                                // proven
}
fn other(xs: List[int], ys: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i < ys.len() { return xs[i] }            // checked
    return 0
}
fn and_right(xs: List[int], i: int) -> bool {
    if i < 0 { return false }
    return i < xs.len() && xs[i] == 3           // proven
}
fn or_right(xs: List[int], i: int) -> bool {
    if i < 0 { return false }
    return i >= xs.len() || xs[i] == 3          // proven
}
fn trunc_index(a: [200]u8) -> u8 {
    return a[i8.truncate(130) as int]           // checked
}
fn trunc_mask(a: [256]u8, i: int) -> u8 {
    return a[i & (i8.truncate(200) as int)]     // checked
}
fn trunc_rem(a: [16]u8, xs: List[int]) -> u8 {
    return a[(i8.truncate(xs.len()) as int) % 16] // checked
}
fn plain_rem(a: [16]u8, xs: List[int]) -> u8 {
    return a[xs.len() % 16]                     // proven
}
fn trunc_let(a: [200]u8) -> u8 {
    let i = i8.truncate(130) as int
    return a[i]                                 // checked
}
fn trunc_past(a: [200]u8) -> u8 {
    return a[i16.truncate(70000) as int]        // checked
}
fn plain_const(a: [200]u8) -> u8 {
    return a[130 as int]                        // proven
}
fn renamed_const(a: [200]u8) -> u8 {
    return a[(130 as Slot) as int]              // proven
}
fn renamed_rem(a: [16]u8, xs: List[int]) -> u8 {
    return a[(xs.len() as Slot) as int % 16]    // proven
}
fn le_minus(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i <= xs.len() - 1 { return xs[i] }       // proven
    return 0
}
fn le_len(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i <= xs.len() { return xs[i] }           // checked
    return 0
}
fn walk(xs: List[int]) -> int {
    let mut i: int = 0
    let mut sum = 0
    while i < xs.len() {
        sum += xs[i]                            // proven
        i += 1
        sum += xs[i]                            // checked
    }
    return sum
}
fn grows(n: int) -> int {
    let mut xs = List.filled(n, 1)
    let mut sum = 0
    for i in 0..xs.len() {
        sum += xs[i]                            // checked
        xs.push(2)
    }
    return sum
}
fn shrinks(n: int) -> int {
    let mut xs = List.filled(n, 1)
    let mut i: int = 0
    if i < xs.len() {
        xs.clear()
        return xs[i]                            // checked
    }
    return 0
}
fn writes(n: int) -> int {
    let mut xs = List.filled(n, 1)
    for i in 0..xs.len() {
        xs[i] = 2                               // proven
    }
    return xs[0]                                // checked
}
fn passed(n: int) -> int {
    let mut xs = List.filled(n, 1)
    let mut i: int = 0
    if i < xs.len() {
        bump(&i)
        return xs[i]                            // checked
    }
    return 0
}
fn bump(i: mut int) { i += 1 }
fn call(f: fn()) { f() }
fn closure(xs: List[int]) -> int {
    let mut i: int = 0
    if i < xs.len() {
        call(fn() { i += 100 })
        return xs[i]                            // checked
    }
    return 0
}
fn arrays(i: int) -> int {
    if i < 0 { return 0 }
    let a: [4]int = [1, 2, 3, 4]
    let mut s = a[3]                            // proven
    s += a[i & 3]                               // proven
    s += a[i % 4]                               // proven
    s += a[i % 5]                               // checked
    if i < 4 { s += a[i] }                      // proven
    if i < 5 { s += a[i] }                      // checked
    for j in (0 as int)..4 { s += a[j] }           // proven
    return s
}
fn strings(s: string, i: int) -> u8 {
    if i < 0 { return 0 }
    if i < s.len() { return s[i] }              // proven
    return 0
}
fn slices(xs: []int, i: int) -> int {
    if i < 0 { return 0 }
    if i < xs.len() { return xs[i] }            // proven
    return 0
}
fn deferred(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i < xs.len() {
        onexit println(f"{xs[i]}")                 // checked
        return 1
    }
    return 0
}
fn and_then_changed(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    let mut j = i
    if j < xs.len() && bumped(&j) { return xs[j] }  // checked
    return 0
}
fn or_then_changed(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    let mut j = i
    if j >= xs.len() || bumped(&j) { return 0 }
    return xs[j]                                // checked
}
fn bumped(i: mut int) -> bool {
    i += 1
    return false
}
fn pairs(xs: List[int]) -> int {
    let mut i: int = 0
    let mut s = 0
    while i + 1 < xs.len() {
        s += xs[i] + xs[i + 1]                  // proven
        s += xs[i + 2]                          // checked
        i += 2
    }
    return s
}
fn minus(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i < xs.len() - 2 { return xs[i + 2] }    // proven
    if i <= xs.len() - 2 { return xs[1 + i] }   // proven
    if i <= xs.len() - 2 { return xs[i + 2] }   // checked
    return 0
}
fn windows(xs: List[int]) -> int {
    let mut s = 0
    for i in 0..xs.len() - 1 { s += xs[i + 1] - xs[i] }   // proven
    for i in 0..=xs.len() - 3 { s += xs[i + 2] }          // proven
    for i in 0..xs.len() - 1 { s += xs[i + 2] }           // checked
    return s
}
fn copied(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i < xs.len() {
        let j = i
        let mut k: int = 0
        k = j
        return xs[j] + xs[k]                    // proven
    }
    return 0
}
fn copied_then_changed(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i < xs.len() {
        let mut j = i
        j += 1
        return xs[j]                            // checked
    }
    return 0
}
fn copy_outlives(xs: List[int], i: u32) -> int {
    let mut n = i as int
    if n < xs.len() {
        let j = n
        n += 5
        return xs[j]                            // proven
    }
    return 0
}
fn offset_low(xs: List[int], i: int) -> int {
    if i < 0 { return 0 }
    if i + 3 < xs.len() { return xs[i + 4] }    // checked
    return 0
}
fn signed(xs: List[int], o: int) -> int {
    if o < xs.len() { return xs[o] }            // checked
    return 0
}
fn signed_guarded(xs: List[int], o: int) -> int {
    if o >= 0 && o < xs.len() { return xs[o] }  // proven
    return 0
}
fn unguarded(xs: List[int], i: int) -> int {
    if i < xs.len() { return xs[i] }            // checked
    return 0
}
fn counted(xs: List[int]) -> int {
    let mut i = 0
    let mut s = 0
    while i < xs.len() {
        s += xs[i]                              // proven
        i += 1
    }
    return s
}
fn down(xs: List[int]) -> int {
    let mut i = xs.len()
    let mut s = 0
    while i > 0 {
        i -= 1
        if i < xs.len() { s += xs[i] }          // proven
    }
    return s
}
fn down_past(xs: List[int]) -> int {
    let mut i = xs.len()
    let mut s = 0
    while i >= 0 {
        i -= 1
        if i < xs.len() { s += xs[i] }          // checked
    }
    return s
}
fn down_late(xs: List[int]) -> int {
    let mut i = xs.len()
    let mut s = 0
    while i > 0 {
        i += 1
        i -= 2
        if i < xs.len() { s += xs[i] }          // checked
    }
    return s
}
fn reduced(xs: List[int], b: u8, k: int) -> int {
    let mut i = xs.len() / 2
    i = i >> 1
    i %= k
    i &= k
    let j = b as int + i * 3
    if i < xs.len() && j < xs.len() { return xs[i] + xs[j] }  // proven
    return 0
}
fn subtracted(xs: List[int]) -> int {
    let mut i = 0
    i = i - 1
    if i < xs.len() { return xs[i] }            // checked
    return 0
}
fn addressed(xs: List[int]) -> int {
    let mut i = 0
    bump(&i)
    if i < xs.len() { return xs[i] }            // checked
    return 0
}
fn negated(xs: List[int], k: int) -> int {
    let i = 0 - k
    if i < xs.len() { return xs[i] }            // checked
    return 0
}
fn copied_guard(xs: List[int], n: int) -> int {
    if n < 0 { return 0 }
    let j = n
    if j < xs.len() { return xs[j] }            // proven
    return 0
}
fn stride(xs: []int) -> int {
    let mut s = 0
    for i in 0..xs.len() / 2 {
        s += xs[i * 2]                          // proven
        s += xs[1 + 2 * i]                      // proven
        s += xs[i * 2 + 2]                      // checked
    }
    return s
}
fn blocked(xs: []int) -> int {
    let mut s = 0
    for i in 0..xs.len() / 8 {
        for j in 0..8 {
            s += xs[i * 8 + j]                  // proven
            s += xs[j + 8 * i]                  // proven
        }
        for j in 0..9 {
            s += xs[i * 8 + j]                  // checked
        }
        s += xs[i * 4]                          // proven
        s += xs[i * 16]                         // checked
    }
    for i in 0..xs.len() {
        s += xs[i * 2]                          // checked
    }
    return s
}
fn blocked_grows(xs: List[int]) -> int {
    let mut ys = xs
    let mut s = 0
    for i in 0..ys.len() / 4 {
        s += ys[i * 4]                          // checked
        ys.push(1)
    }
    return s
}
fn same_len(a: []int, b: []int) -> int {
    if a.len() != b.len() { return 0 }
    let mut s = 0
    for i in 0..a.len() {
        s += b[i]                               // proven
    }
    for i in 0..a.len() / 4 {
        s += b[i * 4 + 3]                       // proven
    }
    return s
}
fn same_len_scoped(a: []int, b: []int) -> int {
    let mut s = 0
    if a.len() == b.len() {
        for i in 0..a.len() {
            s += b[i]                           // proven
        }
    }
    for i in 0..a.len() {
        s += b[i]                               // checked
    }
    return s
}
fn same_len_changed(a: List[int], b: List[int]) -> int {
    let mut c = b
    if a.len() != c.len() { return 0 }
    c.push(1)
    let mut s = 0
    for i in 0..a.len() {
        s += c[i]                               // checked
    }
    return s
}
fn same_len_itself(a: []int) -> int {
    if a.len() != a.len() { return 0 }
    let mut s = 0
    for i in 0..a.len() / 2 {
        s += a[i * 2 + 1]                       // proven
    }
    return s
}
fn same_len_view(a: []int) -> int {
    let v = a[1..]
    if a.len() != v.len() { return 0 }
    let mut s = 0
    for i in 0..a.len() {
        s += v[i]                               // proven
    }
    return s
}
fn same_len_reassigned(a: []int, b: []int) -> int {
    let mut c = b
    if a.len() != c.len() { return 0 }
    c = a[1..]
    let mut s = 0
    for i in 0..a.len() {
        s += c[i]                               // checked
    }
    return s
}
fn same_len_shrunk(a: List[int], b: List[int]) -> int {
    let mut c = b
    if a.len() != c.len() { return 0 }
    c.truncate(1)
    let mut s = 0
    for i in 0..a.len() {
        s += c[i]                               // checked
    }
    return s
}
fn same_len_in_loop(a: List[int], b: List[int]) -> int {
    let mut c = b
    if a.len() != c.len() { return 0 }
    let mut s = 0
    for i in 0..a.len() {
        s += c[i]                               // checked
        discard c.pop()
    }
    return s
}
fn call_it(f: fn()) { f() }
fn closure_shrinks(n: List[int]) -> int {
    let mut xs = n
    let mut s = 0
    for i in 0..xs.len() {
        call_it(fn() { discard xs.pop() })
        s += xs[i]                              // checked
    }
    return s
}
fn closure_shrinks_blocked(n: List[int]) -> int {
    let mut xs = n
    let mut s = 0
    for i in 0..xs.len() / 4 {
        call_it(fn() { discard xs.pop() })
        s += xs[i * 4 + 1]                      // checked
    }
    return s
}
fn closure_shrinks_same_len(a: List[int], n: List[int]) -> int {
    let mut b = n
    if a.len() != b.len() { return 0 }
    let mut s = 0
    for i in 0..a.len() {
        call_it(fn() { discard b.pop() })
        s += b[i]                               // checked
    }
    return s
}
struct HoldsList {
    xs: List[int]
}
fn (h: mut HoldsList) shrink() { discard h.xs.pop() }
fn method_shrinks(n: List[int]) -> int {
    let mut h = HoldsList{ xs: n }
    let mut s = 0
    for i in 0..h.xs.len() {
        h.shrink()
        s += h.xs[i]                            // checked
    }
    return s
}
fn main() { }
`
	info, errs := checkSource(t, src)
	for _, e := range errs {
		t.Errorf("%v", e)
	}
	lines := strings.Split(src, "\n")
	seen := map[int]bool{}
	for fd, fn := range info.Funcs {
		if fn.Pkg == nil || !fn.Pkg.IsMain {
			continue
		}
		walkAST(reflect.ValueOf(fd.Body), func(n any) {
			x, ok := n.(*ast.IndexExpr)
			if !ok || len(x.Index) != 1 {
				return
			}
			line := x.Index[0].Pos().Line
			text := lines[line-1]
			want := ""
			switch {
			case strings.HasSuffix(text, "// proven"):
				want = "proven"
			case strings.HasSuffix(text, "// checked"):
				want = "checked"
			default:
				return
			}
			seen[line] = true
			got := "checked"
			if info.InBounds[x] {
				got = "proven"
			}
			if got != want {
				t.Errorf("line %d: %s, want %s: %s", line, got, want, strings.TrimSpace(text))
			}
		})
	}
	for i, text := range lines {
		if (strings.HasSuffix(text, "// proven") || strings.HasSuffix(text, "// checked")) && !seen[i+1] {
			t.Errorf("line %d has no index: %s", i+1, strings.TrimSpace(text))
		}
	}
}

// TestLanesProofs checks which loads and stores of a Simd the checker
// proves within their slice (bounds.go), marked as TestBoundsProofs
// marks indices: a load of N lanes at i is the indices i to i + N - 1,
// proven by i + N <= xs.len() and what implies it.
func TestLanesProofs(t *testing.T) {
	src := `fn dot(xs: []f32, ys: []f32) -> Simd[f32, 8] {
    let mut acc = Simd[f32, 8].splat(0.0)
    let mut i: int = 0
    while i + 8 <= xs.len() && i + 8 <= ys.len() {
        acc += Simd[f32, 8].load(xs, i) * Simd[f32, 8].load(ys, i) // proven
        i += 8
    }
    return acc
}
fn short(xs: []f32, i: int) -> Simd[f32, 8] {
    if i < 0 { return Simd[f32, 8].splat(0.0) }
    if i + 7 <= xs.len() { return Simd[f32, 8].load(xs, i) }     // checked
    if i + 7 < xs.len() { return Simd[f32, 8].load(xs, i) }      // proven
    if i + 8 <= xs.len() { discard Simd[f32, 4].load(xs, i + 4) } // proven
    if i + 8 <= xs.len() { discard Simd[f32, 4].load(xs, i + 5) } // checked
    if i < xs.len() { discard Simd[f32, 4].load(xs, i) }          // checked
    if i + 4 <= xs.len() { discard Simd[f32, 4].load(xs, i) }     // proven
    return Simd[f32, 8].splat(0.0)
}
fn ranged(xs: []u32) -> Simd[u32, 4] {
    let mut acc = Simd[u32, 4].splat(0)
    for i in 0..xs.len() - 3 {
        acc |= Simd[u32, 4].load(xs, i)                          // proven
    }
    for i in 0..xs.len() - 2 {
        acc |= Simd[u32, 4].load(xs, i)                          // checked
    }
    return acc
}
fn other(xs: []f32, ys: []f32, i: int) -> Simd[f32, 4] {
    if i < 0 { return Simd[f32, 4].splat(0.0) }
    if i + 4 <= ys.len() { return Simd[f32, 4].load(xs, i) }     // checked
    return Simd[f32, 4].splat(0.0)
}
fn arrays(a: [8]f32, i: int) -> Simd[f32, 4] {
    if i < 0 { return Simd[f32, 4].splat(0.0) }
    discard Simd[f32, 4].load(a, 4)                             // proven
    if i < 5 { return Simd[f32, 4].load(a, i) }                 // proven
    if i < 6 { return Simd[f32, 4].load(a, i) }                 // checked
    if i + 2 < 5 { return Simd[f32, 4].load(a, i + 2) }         // proven
    if i + 2 < 6 { return Simd[f32, 4].load(a, i + 2) }         // checked
    return Simd[f32, 4].load(a, i)                              // checked
}
fn stores(xs: []f32, n: int) {
    let mut out = List.filled(n, 0.0 as f32)
    let mut buf = [16]f32{}
    let mut w: []f32 = buf[..]
    let v = Simd[f32, 4].splat(1.0)
    let mut i: int = 0
    while i + 4 <= out.len() {
        v.store(&out[..], i)                                    // proven
        i += 4
    }
    if i + 4 <= w.len() {
        v.store(&w, i)                                          // proven
        v.store(&w, i)                                          // proven
    }
    if i + 4 <= xs.len() {
        v.store(&out[..], i)                                    // checked
    }
    while i + 4 <= out.len() {
        out.push(2.0)
        v.store(&out[..], i)                                    // checked
    }
}
fn main() { }
`
	info, errs := checkSource(t, src)
	for _, e := range errs {
		t.Errorf("%v", e)
	}
	lines := strings.Split(src, "\n")
	seen := map[int]bool{}
	for fd, fn := range info.Funcs {
		if fn.Pkg == nil || !fn.Pkg.IsMain {
			continue
		}
		walkAST(reflect.ValueOf(fd.Body), func(n any) {
			x, ok := n.(*ast.CallExpr)
			if !ok || lanesCall(info.Calls[x]) == "" {
				return
			}
			line := x.At.Line
			text := lines[line-1]
			want := ""
			switch {
			case strings.HasSuffix(text, "// proven"):
				want = "proven"
			case strings.HasSuffix(text, "// checked"):
				want = "checked"
			default:
				return
			}
			seen[line] = true
			got := "checked"
			if info.LanesInBounds[x] {
				got = "proven"
			}
			if got != want {
				t.Errorf("line %d: %s, want %s: %s", line, got, want, strings.TrimSpace(text))
			}
		})
	}
	for i, text := range lines {
		if (strings.HasSuffix(text, "// proven") || strings.HasSuffix(text, "// checked")) && !seen[i+1] {
			t.Errorf("line %d has no load or store: %s", i+1, strings.TrimSpace(text))
		}
	}
}

// TestBoundsErrors checks the indices the checker proves out of range.
func TestBoundsErrors(t *testing.T) {
	src := `fn main() {
    let a: [3]int = [1, 2, 3]
    let xs = List.filled(3, 0)
    println(f"{a[3]}")
    for i in (0 as int)..5 { println(f"{a[i]}") }
    for i in 0..=xs.len() { println(f"{xs[i]}") }
    let s = a[1..5]
    let mut j: int = 0
    if j >= xs.len() { println(f"{xs[j]}") }
    if j > 3 { println(f"{a[j]}") }
    for i in (0 as int)..5 { if i < 3 { println(f"{a[i]}") } }
    for i in 0..=xs.len() { println(f"{xs.get(i) or 0}") }
    for i in (0 as int)..5 {
        if i == 4 { break }
        println(f"{a[i]}")
    }
    j = 7
}
`
	_, errs := checkSource(t, src)
	want := map[int]string{
		4:  "index 3 is out of range: a has 3 elements",
		5:  "a[i] is out of range: i goes up to 4 in the loop, and a has 3 elements",
		6:  "xs[i] is out of range on the last round: i goes up to xs.len() in 0..=xs.len(); write ..xs.len() to stop before it",
		7:  "slice 1..5 is out of range: a has 3 elements",
		9:  "xs[j] is out of range: j is at least xs.len() here",
		10: "a[j] is out of range: j is at least 4 here",
	}
	got := map[int]string{}
	for _, e := range errs {
		got[e.Pos.Line] = e.Msg
	}
	for line, msg := range want {
		if !strings.Contains(got[line], msg) {
			t.Errorf("line %d: got %q, want %q", line, got[line], msg)
		}
	}
	for line, msg := range got {
		if _, ok := want[line]; !ok {
			t.Errorf("line %d: unexpected error %q", line, msg)
		}
	}
}

func checkSource(t *testing.T, src string) (*Info, []*Error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	info, errs := Check(Config{StdRoot: stdRoot}, path, []byte(src))
	if info == nil {
		t.Fatalf("no info: %v", errs)
	}
	return info, errs
}

// TestSafeOpsWrapping: a proof carries no fact through a conversion
// that may change its operand's value or sign (#2489). T.truncate wraps,
// i8.truncate(200) being -56: a length truncated to a signed width is
// not at least zero, so its conversion to u64 is not proven, nor
// through a let; nor is a divisor truncated to zero a constant other
// than zero. The plain conversion, which traps unless the value fits,
// and saturate, which keeps the sign, are still proven. Each marked
// line holds one operation: "// safe" when Info.SafeOps has it.
func TestSafeOpsWrapping(t *testing.T) {
	src := `fn trunc8(xs: List[int]) -> u64 => i8.truncate(xs.len()) as u64      // unsafe
fn trunc16(xs: List[int]) -> u64 => i16.truncate(xs.len()) as u64    // unsafe
fn trunc32(xs: List[int]) -> u64 => i32.truncate(xs.len()) as u64    // unsafe
fn trunc_let(xs: List[int]) -> u64 {
    let k = i8.truncate(xs.len())
    return k as u64                                                  // unsafe
}
fn trunc_div(x: u32) -> u32 => x / (u8.truncate(256) as u32)         // unsafe
fn trunc_shift(x: u64) -> u64 => x >> (i8.truncate(200) as u64 & 63) // safe
fn sat8(xs: List[int]) -> u64 => i8.saturate(xs.len()) as u64        // safe
fn plain(xs: List[int]) -> u64 => xs.len() as u64                    // safe
fn plain_let(xs: List[int]) -> u64 {
    let k = xs.len()
    return k as u64                                                  // safe
}
fn plain_div(x: u32) -> u32 => x / (10 as u32)                       // safe
fn renamed(xs: List[int]) -> u64 => (xs.len() as Count) as u64       // safe
fn renamed_back(c: Count) -> u64 {
    if c < 0 {
        return 0
    }
    return (c as int) as u64                                         // safe
}
fn renamed_trunc(xs: List[int]) -> u64 => (i8.truncate(xs.len()) as Small) as u64 // unsafe
fn renamed_div(x: u32) -> u32 => x / ((10 as Wide) as u32)           // safe
type Count = int
type Small = i8
type Wide = u32
`
	info, errs := checkSource(t, src)
	for _, e := range errs {
		t.Errorf("%v", e)
	}
	safe := map[int]bool{}
	for n := range info.SafeOps {
		safe[n.Pos().Line] = true
	}
	for i, text := range strings.Split(src, "\n") {
		line := i + 1
		switch {
		case strings.HasSuffix(text, "// safe") && !safe[line]:
			t.Errorf("line %d: not proven, want it in SafeOps: %s", line, strings.TrimSpace(text))
		case strings.HasSuffix(text, "// unsafe") && safe[line]:
			t.Errorf("line %d: proven, want it out of SafeOps: %s", line, strings.TrimSpace(text))
		}
	}
}

// TestSafeOpsRules: for each rule by which bounds.go's safeOp and
// nonneg.go's safeConv prove an operation, a case built to be false at
// run time, which no proof may cover (#2473: the backends now drop the
// checks of SafeOps, so a false proof would be a wrong value or
// undefined behaviour), beside the case the rule does prove. Each
// marked line holds one operation: "// safe" when Info.SafeOps has it.
func TestSafeOpsRules(t *testing.T) {
	src := `fn opaque(v: int) -> int => v
fn div_const_ok(x: u32) -> u32 => x / 7                               // safe
fn div_const_m1(x: i32) -> i32 => x / -1                              // unsafe
fn rem_const_m1(x: i32) -> i32 => x % -1                              // safe
fn div_nonzero_signed(x: i32, d: i32) -> i32 {
    if d == 0 {
        return 0
    }
    return x / d                                                      // unsafe
}
fn div_nonzero_unsigned(x: u32, d: u32) -> u32 {
    if d == 0 {
        return 0
    }
    return x / d                                                      // safe
}
fn div_atleast1(x: i32, d: i32) -> i32 {
    if d < 1 {
        return 0
    }
    return x / d                                                      // safe
}
fn div_atleast0(x: i32, d: i32) -> i32 {
    if d < 0 {
        return 0
    }
    return x / d                                                      // unsafe
}
fn div_after_change(x: u32, d0: u32) -> u32 {
    let mut d = d0
    if d == 0 {
        return 0
    }
    d = d - 1
    return x / d                                                      // unsafe
}
fn shift_const_ok(x: u32) -> u32 => x << 31                           // safe
fn shift_mask_ok(x: u32, n: u32) -> u32 => x << (n & 31)              // safe
fn shift_mask_width(x: u32, n: u32) -> u32 => x << (n & 32)           // unsafe
fn shift_mask_neg(x: u32, n: int) -> u32 => x << (n & -1)             // unsafe
fn shift_tested_ok(x: u32, n: u64) -> u32 {
    if n >= 32 {
        return 0
    }
    return x << n                                                     // safe
}
fn shift_tested_width(x: u32, n: u64) -> u32 {
    if n > 32 {
        return 0
    }
    return x << n                                                     // unsafe
}
fn shift_tested_signed(x: u32, n: int) -> u32 {
    if n >= 32 {
        return 0
    }
    return x << n                                                     // unsafe
}
fn conv_nonneg_ok(n: int) -> u64 {
    if n < 0 {
        return 0
    }
    return n as u64                                                   // safe
}
fn conv_unknown(n: int) -> u64 => n as u64                            // unsafe
fn conv_narrow(n: int) -> u32 {
    if n < 0 {
        return 0
    }
    return n as u32                                                   // unsafe
}
fn conv_opaque_len(xs: List[int]) -> u64 => opaque(xs.len()) as u64   // unsafe
fn conv_sub(xs: List[int]) -> u64 => (xs.len() - 1) as u64            // unsafe
fn ct_shift(k: Secret[u32], n: u32) -> Secret[u32] => k >> (n & 31)  // safe
fn ct_shift_const(k: Secret[u64]) -> Secret[u64] => k << 7           // safe
fn conv_shl(xs: List[int]) -> u64 {
    let s = xs.len() << 1
    return s as u64                                                   // unsafe
}
`
	info, errs := checkSource(t, src)
	for _, e := range errs {
		t.Errorf("%v", e)
	}
	safe := map[int]bool{}
	for n := range info.SafeOps {
		safe[n.Pos().Line] = true
	}
	for i, text := range strings.Split(src, "\n") {
		line := i + 1
		switch {
		case strings.HasSuffix(text, "// safe") && !safe[line]:
			t.Errorf("line %d: not proven, want it in SafeOps: %s", line, strings.TrimSpace(text))
		case strings.HasSuffix(text, "// unsafe") && safe[line]:
			t.Errorf("line %d: proven, want it out of SafeOps: %s", line, strings.TrimSpace(text))
		}
	}
}
