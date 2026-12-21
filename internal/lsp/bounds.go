package lsp

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
)

// fnWord is the keyword a declaration's `pub` goes before.
var fnWord = regexp.MustCompile(`\bfn\b`)

// boundsActions are the actions that make a function pub, writing the
// marker bounds its body asks (#608 step 14, part 6; SPEC §3.1: the
// edit "is how a function becomes pub"). A function that is not pub
// has its bounds read from its body (checker.Info.Asked) and writes
// none, and once 14b refuses a written marker bound there, an action
// that wrote them and left the function private would make an error;
// so the one edit does both. One is offered for each such function in
// the file at path whose declaration, from fn to its body, the range
// r touches. A bound already written stays as it is, extended by what
// is asked (a kept numeric or field on a function that divides, G3,
// is never rewritten); a bound on a receiver type's parameter narrows
// the method, so it is written as a where clause on it. What else a
// function made pub might write needs nothing: its parameters' modes
// and its result are inferred for a pub function too, from its body
// (SPEC §2.9), and kept in the package's export data.
func boundsActions(path string, src []byte, info *checker.Info, r Range) []fixAction {
	var out []fixAction
	for fn, asked := range info.Asked {
		d := fn.Decl
		if d == nil || d.Pub || d.Body == nil || len(asked) == 0 || !samePath(asked[0].File, path) {
			continue
		}
		first, last := d.At.Line-1, d.Body.At.Line-1
		if d.Arrow.IsValid() {
			last = d.Arrow.Line - 1
		}
		if r.End.Line < first || r.Start.Line > last {
			continue
		}
		edits, ok := boundEdits(d, asked, src)
		if !ok {
			continue
		}
		title := "Make " + d.Name + " pub, writing the bounds its body asks: " + strings.Join(info.Asks(fn), ", ")
		out = append(out, fixAction{title: title, line: first, edits: edits})
	}
	return out
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// boundEdits are the edits of boundsActions for the function d: `pub`
// before its fn, each own type parameter's asked markers in its
// brackets, and a receiver type's in a where clause. It reports false
// when d's positions do not match src, which is then not edited.
func boundEdits(d *ast.FuncDecl, asked []checker.AskedBound, src []byte) ([]edit, bool) {
	at := d.At.Offset
	if at < 0 || at > len(src) {
		return nil, false
	}
	loc := fnWord.FindIndex(src[at:])
	if loc == nil {
		return nil, false
	}
	edits := []edit{{lo: at + loc[0], hi: at + loc[0], text: "pub "}}

	// The markers asked of each parameter, in the order asked.
	var order []string
	recv := map[string]bool{}
	markers := map[string][]string{}
	for _, a := range asked {
		if markers[a.Param] == nil {
			order = append(order, a.Param)
		}
		if !contains(markers[a.Param], a.Marker) {
			markers[a.Param] = append(markers[a.Param], a.Marker)
		}
		recv[a.Param] = recv[a.Param] || a.Recv
	}
	var where []string
	for _, p := range order {
		ms := strings.Join(markers[p], " + ")
		if recv[p] {
			where = append(where, p+": "+ms)
			continue
		}
		var tp *ast.TypeParam
		for _, t := range d.TypeParams {
			if t.Name == p {
				tp = t
			}
		}
		if tp == nil {
			return nil, false
		}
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
