package checker

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// TestUnifySelfBindCells are the calls that overflowed the Go stack in
// types.Unify (#2172): a type parameter that an untyped closure, or a
// generic function's call of itself, bound to itself, then unified
// with a type. Each is checked, and must give its outcome: "ok" and
// what each call of the generic function bound, so that the order of
// typing changes no T main inferred; or the start of the first error,
// "one: " before it where that error must be the only one. A typed
// closure says T wherever it stands among the closures (SPEC's
// Inference paragraph); a value that says another T than the one bound
// is refused, never chased.
func TestUnifySelfBindCells(t *testing.T) {
	const two = "fn use_[T](f: fn(T) -> T, g: fn(T) -> T) -> T => g(f(1))\n\n"
	const three = "fn use_[T](f: fn(T) -> T, g: fn(T) -> T, h: fn(T) -> T) -> T => h(g(f(1)))\n\n"
	const kt = "type KT[T] = fn(T) -> T\n\nfn use_[T](f: KT[T], g: KT[T]) -> int => 0\n\n"
	main := func(call string) string { return "fn main() {\n    println(f\"{" + call + "}\")\n}\n" }
	rec := func(body string) string {
		return "fn f[T](x: T, y: T, n: int) -> int {\n    if n == 0 {\n        return 0\n    }\n    return " + body + "\n}\n\n" + main("f(1, 2, 3)")
	}
	for _, c := range []struct{ name, src, want string }{
		// The issue's program, and the arguments swapped.
		{"untyped, typed", two + main("use_(fn(x) => x + 1, fn(x: int) -> int => x)"), "ok T=int"},
		{"typed, untyped", two + main("use_(fn(x: int) -> int => x, fn(x) => x + 1)"), "ok T=int"},
		// Three closures, the typed one in each position.
		{"typed first of three", three + main("use_(fn(x: int) -> int => x, fn(x) => x + 1, fn(x) => x * 2)"), "ok T=int"},
		{"typed second of three", three + main("use_(fn(x) => x + 1, fn(x: int) -> int => x, fn(x) => x * 2)"), "ok T=int"},
		{"typed last of three", three + main("use_(fn(x) => x + 1, fn(x) => x * 2, fn(x: int) -> int => x)"), "ok T=int"},
		// Two typed closures that disagree, after an untyped one.
		{"typed ones disagree", three + main("use_(fn(x) => x, fn(x: int) -> int => x, fn(x: bool) -> bool => x)"), "one: cannot use a value of type fn(bool) -> bool as fn(int) -> int in argument h of use_"},
		// One parameter bound through another: U to T, T to itself.
		{"through a second parameter", "fn use_[T, U](f: fn(T) -> U, g: fn(U) -> T, h: fn(T) -> int) -> int => h(g(f(1)))\n\n" + main("use_(fn(x) => x, fn(y) => y, fn(z: int) -> int => z)"), "ok T=int,U=int"},
		// The bind reached through a tuple and through an Option the
		// closure returns.
		{"through a tuple", "fn use_[T](f: fn(T) -> (T, int), g: fn(T) -> T) -> T => g(f(1).0)\n\n" + main("use_(fn(x) => (x, 1), fn(x: int) -> int => x)"), "ok T=int"},
		{"through an Option", "fn use_[T](f: fn(T) -> Option[T], g: fn(T) -> T) -> T {\n    return match f(1) {\n        Some(v) => g(v),\n        None => g(1),\n    }\n}\n\n" + main("use_(fn(x) => Some(x), fn(x: int) -> int => x)"), "ok T=int"},
		// The same through a named KT[T] parameter: the typed closure
		// literal says T through the name, as for an fn(T) -> T, in
		// either order (#2169's (b), the user's answer of 2026-12-29).
		{"KT[T], untyped, typed", kt + main("use_(fn(x) => x + 1, fn(x: int) -> int => x)"), "ok T=int"},
		{"KT[T], typed, untyped", kt + main("use_(fn(x: int) -> int => x, fn(x) => x + 1)"), "ok T=int"},
		// A generic function's call of itself binds its T to T: another
		// type there is refused, the same T is not, and a larger type is
		// refused as an instantiation without end.
		{"own call, another type", rec("f(x, true, n - 1)"), "cannot use a value of type bool as T for parameter y of f"},
		{"own call, the same T", rec("f(x, y, n - 1)"), "ok T=T T=int"},
		{"own call, a tuple of T", rec("f((x, 1), x, n - 1)"), "f[T] instantiates itself with ever larger types"},
		{"own call, an Option of T", rec("f(Some(x), x, n - 1)"), "f[T] instantiates itself with ever larger types"},
		// An argument refused against a parameter type with no type
		// parameter left in it gets one message, the argument check's,
		// as the same call of a function that is not generic does: the
		// hint it carries stays (rename's review).
		{"one message, a unit to rescale", "unit m\nunit km = 1000 * m\n\nfn h[T](d: f64[m], x: T) -> int => 3\n\nfn main() {\n    let d: f64[km] = 2.0\n    println(f\"{h(d, 1)}\")\n}\n", "one: cannot use a value of type f64[km] as f64[m] in argument d of h: 1 km is 1000 m; rescale one side, f64[m].rescale(x)"},
		{"one message, a unit with no rescale", "unit m\nunit s\n\nfn h[T](d: f64[m], x: T) -> int => 3\n\nfn main() {\n    let d: f64[s] = 2.0\n    println(f\"{h(d, 1)}\")\n}\n", "one: cannot use a value of type f64[s] as f64[m] in argument d of h"},
		{"one message, a missing as", "fn g[T](x: u8, y: T) -> int => 0\n\nfn main() {\n    let n: int = 3\n    println(f\"{g(n, 1)}\")\n}\n", "one: cannot use a value of type int as u8 in argument x of g"},
		{"one message, a constant that does not fit", "fn g[T](x: u8, y: T) -> int => 0\n\n" + main("g(300, 1)"), "one: the constant 300 does not fit in u8, which holds 0 to 255; use u16, which holds it"},
		{"one message, a List for a slice", "fn g[T](xs: []u8, y: T) -> int => 0\n\nfn main() {\n    let l = [1, 2]\n    println(f\"{g(l, 1)}\")\n}\n", "one: cannot use a value of type List[int] as []u8 in argument xs of g"},
		{"one message, a borrow passed with &", "fn g[T](x: int, y: T) -> int => 0\n\nfn main() {\n    let mut n = 3\n    println(f\"{g(&n, 1)}\")\n}\n", "one: parameter x of g is a borrow; pass n without &"},
	} {
		info, errs := Check(Config{StdRoot: stdRoot}, "cell.dx", []byte(c.src))
		var got string
		switch {
		case len(errs) == 0:
			got = "ok " + selfBindCalls(info)
		case strings.HasPrefix(c.want, "one: ") && len(errs) == 1:
			got = "one: " + errs[0].Msg
		default:
			got = errs[0].Msg
		}
		ok := got == c.want
		if !strings.HasPrefix(c.want, "ok") {
			ok = strings.HasPrefix(got, c.want)
		}
		if !ok {
			var all []string
			for _, e := range errs {
				all = append(all, e.Msg)
			}
			t.Errorf("%s: got %q, want %q\n%s\nerrors: %q", c.name, got, c.want, c.src, all)
		}
	}
}

// selfBindCalls is what each call of use_ or f in info bound, T=int or
// T=int,U=int a call, the calls sorted.
func selfBindCalls(info *Info) string {
	var calls []string
	for _, ci := range info.Calls {
		if ci == nil || ci.Fn == nil || (ci.Fn.Name() != "use_" && ci.Fn.Name() != "f") {
			continue
		}
		var bs []string
		for tp, b := range ci.Binds {
			bs = append(bs, fmt.Sprintf("%s=%s", tp.Name, b))
		}
		sort.Strings(bs)
		calls = append(calls, strings.Join(bs, ","))
	}
	sort.Strings(calls)
	return strings.Join(calls, " ")
}
