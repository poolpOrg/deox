package lsp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
)

// TestBoundsAction applies the action that makes a function pub with the
// bounds its body asks (#608 step 14, part 6) and checks the file after
// it: the edit wanted, and no diagnostic, so that the action never
// leaves a file that does not check.
func TestBoundsAction(t *testing.T) {
	cases := []struct {
		name, src, marker, want string
	}{
		{"a copy asks copyable",
			"fn dup[T](x: T) -> (T, T) {\n    return (x, x)\n}\n\nfn main() {\n    let (a, b) = dup(1)\n    println(f\"{a} {b}\")\n}\n",
			"fn dup", "pub fn dup[T: copyable](x: T) -> (T, T) {"},
		{"two markers on one parameter",
			"fn same[T](x: T, y: T) -> (bool, T) {\n    return (x == y, x)\n}\n\nfn main() {\n    let (s, _) = same(1, 2)\n    println(f\"{s}\")\n}\n",
			"fn same", "pub fn same[T: "},
		{"two parameters",
			"fn pair[A, B](a: A, b: B) -> (A, A, bool) {\n    return (a, a, b == b)\n}\n\nfn main() {\n    let (x, _, s) = pair(1, \"b\")\n    println(f\"{x} {s}\")\n}\n",
			"fn pair", "pub fn pair[A: copyable, B: equatable]("},
		{"an arrow body",
			"fn dup[T](x: T) -> (T, T) => (x, x)\n\nfn main() {\n    let (a, b) = dup(1)\n    println(f\"{a} {b}\")\n}\n",
			"fn dup", "pub fn dup[T: copyable](x: T) -> (T, T) => (x, x)"},
		// G3: a function that divides keeps its written field bound,
		// which the action extends and never rewrites.
		{"a kept field bound extended",
			"fn ratio[T: field](x: T, y: T) -> string {\n    return f\"{x / y}\"\n}\n\nfn main() {\n    println(ratio(7.0, 2.0))\n}\n",
			"fn ratio", "pub fn ratio[T: field + formattable](x: T, y: T) -> string {"},
		// A bound on the receiver type's parameter narrows the method:
		// a where clause on it, since the type's [T] is not the method's.
		{"a method's receiver parameter",
			"struct Box[T] {\n    v: T\n}\n\nfn (b: Box[T]) twice() -> (T, T) {\n    return (b.v, b.v)\n}\n\nfn main() {\n    let (a, c) = Box[int]{ v: 1 }.twice()\n    println(f\"{a} {c}\")\n}\n",
			"fn (b", "pub fn (b: Box[T]) twice() -> (T, T) where T: copyable {"},
		// A bound T takes from a type in the signature is not in
		// Asked, but a pub function writes it: Box's floating, beside
		// the copyable the body asks of U.
		{"a bound from the signature",
			"struct Box[T: floating] {\n    v: T\n}\n\nfn keep[T, U](b: Box[T], u: U) -> (U, U) {\n    return (u, u)\n}\n\nfn main() {\n    let (a, c) = keep(Box[f64]{ v: 1.0 }, 2)\n    println(f\"{a} {c}\")\n}\n",
			"fn keep", "pub fn keep[T: floating, U: copyable](b: Box[T], u: U) -> (U, U) {"},
		// A function whose bounds all come from its signature asks
		// nothing, and is offered the action all the same (#608 step
		// 14's follow-up): a pub function writes its bounds.
		{"bounds from the signature alone",
			"struct Core[T: floating] {\n    v: T\n}\n\nfn core[T](x: T) -> Core[T] {\n    return Core[T]{ v: x }\n}\n\nfn main() {\n    let c = core(1.5)\n    println(f\"{c.v}\")\n}\n",
			"fn core", "pub fn core[T: floating](x: T) -> Core[T] {"},
		// pub goes before the declaration's fn keyword, found among its
		// tokens: not the word in an attribute's string, nor the fn of
		// a type in its brackets.
		{"an attribute whose string says fn",
			"@deprecated(\"call fn dup2 instead\")\nfn dup[F: fn(int) -> int, T](f: F, x: T) -> (T, T) {\n    return (x, x)\n}\n\nfn main() {\n    let (a, b) = dup(fn(n: int) -> int => n, 1)\n    println(f\"{a} {b}\")\n}\n",
			"dup[F", "@deprecated(\"call fn dup2 instead\")\npub fn dup[F: fn(int) -> int, T: copyable](f: F, x: T) -> (T, T) {"},
		// An effect attribute asks its marker of a parameter whose call
		// would break it (#1649), beside a bound written in a where.
		{"an effect's marker",
			"@noalloc\nfn run[F](f: F) -> int where F: fn() -> int {\n    return f()\n}\n\nfn main() {\n    println(f\"{run(fn() -> int => 1)}\")\n}\n",
			"fn run", "@noalloc\npub fn run[F: noalloc](f: F) -> int where F: fn() -> int {"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(write(t, map[string]string{"main.dx": tc.src}), "main.dx")
			c := start(t, stdRoot(t))
			c.initialize()
			c.open(path, tc.src)
			if ds := c.diagnostics(path); len(ds) != 0 {
				t.Fatalf("the program before the action has diagnostics: %+v", ds)
			}
			pos := at(t, tc.src, tc.marker, 0, 0)
			var actions []CodeAction
			c.must("textDocument/codeAction", map[string]any{
				"textDocument": map[string]any{"uri": uriOf(path)},
				"range":        Range{Start: pos, End: pos},
				"context":      map[string]any{"diagnostics": []any{}},
			}, &actions)
			var chosen *CodeAction
			for i := range actions {
				if actions[i].Kind == "refactor.rewrite" && strings.HasPrefix(actions[i].Title, "Make ") {
					chosen = &actions[i]
				}
			}
			if chosen == nil {
				t.Fatalf("no bounds action among %+v", actions)
			}
			fixed := applyAll(t, tc.src, chosen.Edit.Changes[uriOf(path)])
			if !strings.Contains(fixed, tc.want) {
				t.Errorf("after %q the file is:\n%s\nwant it to contain:\n%s", chosen.Title, fixed, tc.want)
			}
			// The file after the edit checks, and its body asks nothing
			// more: what it asked is written. (A file whose diagnostics
			// stay empty gets no new publish, so it is checked here.)
			info, errs := checker.Check(checker.Config{StdRoot: stdRoot(t)}, path, []byte(fixed))
			for _, e := range errs {
				t.Errorf("after %q: %s\n%s", chosen.Title, e.Msg, fixed)
			}
			for fn, asked := range info.Asked {
				if len(asked) > 0 {
					t.Errorf("after %q, %s still asks %v", chosen.Title, fn.Decl.Name, info.Asks(fn))
				}
			}
			// The program is the same program: the bounds written are
			// the set the body gave, and a parameter of a type
			// parameter is passed as that set says (a copyable T is
			// borrowed and copied where it is taken), pub or not, so
			// the C it compiles to does not change.
			if before, after := emitC(t, path, tc.src), emitC(t, path, fixed); before != after {
				t.Errorf("after %q the generated C changed (%d bytes, then %d)", chosen.Title, len(before), len(after))
			}
			c.finish()
		})
	}
}

// TestBoundsActionNotOffered: no such action for a pub function, whose
// bounds are written, nor for a private one whose body asks nothing.
func TestBoundsActionNotOffered(t *testing.T) {
	for _, src := range []string{
		"pub fn dup[T: copyable](x: T) -> (T, T) {\n    return (x, x)\n}\n\nfn main() {\n    let (a, b) = dup(1)\n    println(f\"{a} {b}\")\n}\n",
		"fn first[T](xs: List[T]) -> int {\n    return xs.len()\n}\n\nfn main() {\n    println(f\"{first([1, 2])}\")\n}\n",
	} {
		path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
		c := start(t, stdRoot(t))
		c.initialize()
		c.open(path, src)
		c.diagnostics(path)
		pos := at(t, src, "fn ", 0, 0)
		var actions []CodeAction
		c.must("textDocument/codeAction", map[string]any{
			"textDocument": map[string]any{"uri": uriOf(path)},
			"range":        Range{Start: pos, End: pos},
			"context":      map[string]any{"diagnostics": []any{}},
		}, &actions)
		for _, a := range actions {
			if a.Kind == "refactor.rewrite" && strings.HasPrefix(a.Title, "Make ") {
				t.Errorf("offered %q on\n%s", a.Title, src)
			}
		}
		c.finish()
	}
}

// TestBoundsActionOrder: with two such functions in the range, the
// actions come in the file's order, whatever the order of the map they
// are read from.
func TestBoundsActionOrder(t *testing.T) {
	src := "fn b[T](x: T) -> (T, T) {\n    return (x, x)\n}\n\nfn a[T](x: T) -> (T, T) {\n    return (x, x)\n}\n\nfn main() {\n    let (p, q) = a(1)\n    let (r, s) = b(2)\n    println(f\"{p} {q} {r} {s}\")\n}\n"
	path := filepath.Join(write(t, map[string]string{"main.dx": src}), "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	c.diagnostics(path)
	for round := 0; round < 5; round++ {
		var actions []CodeAction
		c.must("textDocument/codeAction", map[string]any{
			"textDocument": map[string]any{"uri": uriOf(path)},
			"range":        Range{Start: Position{Line: 0}, End: Position{Line: 9}},
			"context":      map[string]any{"diagnostics": []any{}, "only": []string{"refactor.rewrite"}},
		}, &actions)
		var titles []string
		for _, a := range actions {
			titles = append(titles, a.Title)
		}
		if len(titles) != 2 || !strings.HasPrefix(titles[0], "Make b ") || !strings.HasPrefix(titles[1], "Make a ") {
			t.Fatalf("round %d: actions %q, want b's then a's", round, titles)
		}
	}
	c.finish()
}

// emitC is the C the C backend makes of the program src.
func emitC(t *testing.T, path, src string) string {
	t.Helper()
	info, errs := checker.Check(checker.Config{StdRoot: stdRoot(t)}, path, []byte(src))
	if len(errs) > 0 {
		t.Fatalf("%s: %s", path, errs[0].Msg)
	}
	c, err := cgen.Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
