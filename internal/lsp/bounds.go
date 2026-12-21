package lsp

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// boundsActions are the actions that make a function pub, writing the
// marker bounds its body asks (#608 step 14, part 6; SPEC §3.1: the
// edit "is how a function becomes pub"). A function that is not pub
// has its bounds read from its body (checker.Info.Asked) and writes
// none, and once 14b refuses a written marker bound there, an action
// that wrote them and left the function private would make an error;
// so the one edit does both. One is offered for each function of the
// file at path that is not pub and has a bound its declaration does
// not write, whether its body asked it or a type in its signature
// gave it, when the range r touches its declaration, from fn to its
// body. A bound already written stays as it is, extended by what
// is asked (a kept numeric or field on a function that divides, G3,
// is never rewritten); a bound on a receiver type's parameter narrows
// the method, so it is written as a where clause on it. The markers
// written are each type parameter's final bounds, less what is
// written already: Asked lists what the body asked, but a bound a
// parameter takes from a type in the signature (`b: Box[T]` with
// `struct Box[T: floating]`) is not in it, and a pub function writes
// all of its bounds. What else a function made pub might write needs
// nothing: its parameters' modes and its result are inferred for a
// pub function too, from its body (SPEC §2.9), which the build checks
// with its callers.
func boundsActions(path string, src []byte, info *checker.Info, r Range) []fixAction {
	var out []fixAction
	var at []int
	// Every function of the file, not only those whose body asked a
	// bound: one whose bounds all come from a type in its signature
	// (`fn core[T](n: int) -> Core[T]` with `Core[T: floating]`) asks
	// nothing, and a pub function still writes them.
	for fn, file := range info.FuncFiles {
		d := fn.Decl
		if d == nil || d.Pub || d.Body == nil || fn.Sig == nil || !samePath(file, path) {
			continue
		}
		first, last := d.At.Line-1, d.Body.At.Line-1
		if d.Arrow.IsValid() {
			last = d.Arrow.Line - 1
		}
		if r.End.Line < first || r.Start.Line > last {
			continue
		}
		groups := missingBounds(fn)
		if len(groups) == 0 {
			continue
		}
		edits, ok := boundEdits(d, groups, src)
		if !ok {
			continue
		}
		var said []string
		for _, g := range groups {
			said = append(said, g.param+": "+strings.Join(g.markers, " + "))
		}
		title := "Make " + d.Name + " pub, writing its bounds: " + strings.Join(said, ", ")
		out = append(out, fixAction{title: title, line: first, edits: edits})
		at = append(at, d.At.Offset)
	}
	// FuncFiles is a map: the menu is in the file's order.
	sort.Sort(byOffset{out, at})
	return out
}

type byOffset struct {
	actions []fixAction
	at      []int
}

func (b byOffset) Len() int           { return len(b.actions) }
func (b byOffset) Less(i, j int) bool { return b.at[i] < b.at[j] }
func (b byOffset) Swap(i, j int) {
	b.actions[i], b.actions[j] = b.actions[j], b.actions[i]
	b.at[i], b.at[j] = b.at[j], b.at[i]
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// boundGroup is a type parameter's markers to write.
type boundGroup struct {
	param   string
	recv    bool
	markers []string
}

// missingBounds are, for each type parameter of fn that is its own or
// its receiver type's, the marker bounds it ends with that its
// declaration does not write or imply, in the order of its bounds.
func missingBounds(fn *types.Func) []boundGroup {
	d := fn.Decl
	var out []boundGroup
	add := func(name string, recv bool, final []types.Type) {
		written := writtenMarkers(d, name)
		var all []string
		for _, b := range final {
			if n, ok := b.(*types.Named); ok {
				if it, ok := n.Underlying().(*types.Interface); ok && it.Marker != "" && !contains(all, it.Marker) {
					all = append(all, it.Marker)
				}
			}
		}
		var want []string
		for _, m := range all {
			if implied(m, written) {
				continue
			}
			others := false
			for _, o := range all {
				if o != m && types.MarkerImplies(o, m) && !implied(o, written) {
					others = true
				}
			}
			if !others {
				want = append(want, m)
			}
		}
		if len(want) > 0 {
			out = append(out, boundGroup{param: name, recv: recv, markers: want})
		}
	}
	for _, tp := range fn.Sig.TypeParams {
		add(tp.Name, false, tp.Bounds)
	}
	for _, rb := range fn.RecvWhere {
		add(rb.Param.Name, true, rb.Bounds)
	}
	return out
}

// writtenMarkers are the bounds d writes on its type parameter name,
// in its brackets or its where clause, by their names.
func writtenMarkers(d *ast.FuncDecl, name string) []string {
	var out []string
	names := func(ts []ast.Type) {
		for _, t := range ts {
			if nt, ok := t.(*ast.NamedType); ok && len(nt.Path) > 0 {
				out = append(out, nt.Path[len(nt.Path)-1])
			}
		}
	}
	for _, tp := range d.TypeParams {
		if tp.Name == name {
			names(tp.Bounds)
		}
	}
	for _, c := range d.Where {
		if nt, ok := c.Left.(*ast.NamedType); ok && len(nt.Path) == 1 && nt.Path[0] == name {
			names(c.Bounds)
		}
	}
	return out
}

// implied reports whether a written bound has marker m.
func implied(m string, written []string) bool {
	for _, w := range written {
		if types.MarkerImplies(w, m) {
			return true
		}
	}
	return false
}

// boundEdits are the edits of boundsActions for the function d: `pub`
// before its fn, each own type parameter's markers in its brackets,
// and a receiver type's in a where clause. It reports false when d's
// positions do not match src, which is then not edited.
func boundEdits(d *ast.FuncDecl, groups []boundGroup, src []byte) ([]edit, bool) {
	// The fn of the declaration, from its tokens: the first fn keyword
	// from where the declaration starts that is outside the parentheses
	// of its attributes' arguments. A string or a comment that says fn
	// is one token of another kind, so it is never taken for it.
	fnAt := -1
	toks, _ := lexer.All(src)
	depth := 0
	for _, tk := range toks {
		if tk.Pos.Offset < d.At.Offset {
			continue
		}
		switch tk.Kind {
		case token.LPAREN:
			depth++
		case token.RPAREN:
			depth--
		case token.FN:
			if depth == 0 && fnAt < 0 {
				fnAt = tk.Pos.Offset
			}
		}
		if fnAt >= 0 {
			break
		}
	}
	if fnAt < 0 || fnAt+2 > len(src) || string(src[fnAt:fnAt+2]) != "fn" {
		return nil, false
	}
	edits := []edit{{lo: fnAt, hi: fnAt, text: "pub "}}
	var where []string
	for _, g := range groups {
		ms := strings.Join(g.markers, " + ")
		if g.recv {
			where = append(where, g.param+": "+ms)
			continue
		}
		var tp *ast.TypeParam
		for _, t := range d.TypeParams {
			if t.Name == g.param {
				tp = t
			}
		}
		if tp == nil {
			return nil, false
		}
		p := g.param
		name := tp.At.Offset
		if name+len(p) > len(src) || string(src[name:name+len(p)]) != p {
			return nil, false
		}
		if len(tp.Bounds) == 0 {
			edits = append(edits, edit{lo: name + len(p), hi: name + len(p), text: ": " + ms})
			continue
		}
		end, ok := paramEnd(src, name)
		if !ok {
			return nil, false
		}
		edits = append(edits, edit{lo: end, hi: end, text: " + " + ms})
	}
	if len(where) > 0 {
		body := d.Body.At.Offset
		if d.Arrow.IsValid() {
			body = d.Arrow.Offset
		}
		if body <= 0 || body > len(src) {
			return nil, false
		}
		end := body
		for end > 0 && (src[end-1] == ' ' || src[end-1] == '\t' || src[end-1] == '\n' || src[end-1] == '\r') {
			end--
		}
		text := " where " + strings.Join(where, ", ")
		if len(d.Where) > 0 {
			text = ", " + strings.Join(where, ", ")
		}
		edits = append(edits, edit{lo: end, hi: end, text: text})
	}
	return edits, true
}

// paramEnd is the offset just past a written type parameter that
// starts at from, before the comma or the bracket that ends it, with
// the spaces before those left out.
func paramEnd(src []byte, from int) (int, bool) {
	depth := 0
	for i := from; i < len(src); i++ {
		switch src[i] {
		case '[', '(':
			depth++
		case ')':
			depth--
		case ']':
			if depth == 0 {
				return trimBack(src, from, i), true
			}
			depth--
		case ',':
			if depth == 0 {
				return trimBack(src, from, i), true
			}
		case '\n':
			if depth == 0 {
				return trimBack(src, from, i), true
			}
		}
	}
	return 0, false
}

func trimBack(src []byte, lo, i int) int {
	for i > lo && (src[i-1] == ' ' || src[i-1] == '\t') {
		i--
	}
	return i
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
