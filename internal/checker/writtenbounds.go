package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A function or a method that is not pub writes no marker bound on its
// own type parameters: its body says what each needs, and the checker
// reads it (SPEC §3.1, #608 step 14b). A written one is an error whose
// fix removes it. An interface bound stays written (step 14, Q1), and
// so does a marker bound keptBound allows, with its reason.

// checkWrittenMarkers refuses the marker bounds written in the brackets
// of p's functions and methods that are not pub, once every body is
// checked: keptBound reads the body.
func (c *Checker) checkWrittenMarkers(p *pkg) {
	for _, fd := range p.funcs {
		d := fd.decl
		if d == nil || d.Pub || d.Body == nil || fd.obj == nil || fd.obj.Sig == nil || (len(d.TypeParams) == 0 && len(d.Where) == 0) {
			continue
		}
		c.writtenWhereMarkers(fd)
		tps := fd.obj.Sig.TypeParams
		src := c.srcs[fd.file]
		for i, atp := range d.TypeParams {
			if i >= len(tps) || tps[i].Name != atp.Name || tps[i].Unit != nil || tps[i].IsConst() {
				continue
			}
			tp := tps[i]
			var refused []string
			kept := 0
			for j := range atp.Bounds {
				if j >= len(tp.Bounds) {
					break
				}
				m := markerOf(tp.Bounds[j])
				if m == "" {
					continue
				}
				if _, ok := c.keptBound(fd, tp, m); ok {
					kept++
					continue
				}
				refused = append(refused, m)
			}
			if len(refused) == 0 {
				continue
			}
			_ = kept
			saved := c.file
			c.file = fd.file
			fix := c.writtenMarkersFix(fd, atp, tp, src)
			c.fixf(atp.At, fix, "%s is not pub, so it writes no marker bound: its body says what %s needs, and the checker reads it (SPEC §3.1); remove %s, or make %s pub to state it", d.Name, tp.Name, strings.Join(refused, " + "), d.Name)
			c.file = saved
		}
	}
}

// writtenWhereMarkers refuses a marker in a where clause of fd on one
// of its own type parameters (`fn larger[T](a: T, b: T) -> T where T:
// ordered`), as in its brackets. A where on a receiver type's parameter
// narrows a method (SPEC §11.8) and is not refused here. The fix
// removes the clause when it is the only one and asks markers alone.
func (c *Checker) writtenWhereMarkers(fd *funcDecl) {
	d := fd.decl
	own := map[string]*types.TypeParam{}
	for _, tp := range c.ownParams(fd) {
		own[tp.Name] = tp
	}
	src := c.srcs[fd.file]
	for _, w := range d.Where {
		nt, ok := w.Left.(*ast.NamedType)
		if !ok || len(nt.Path) != 1 || len(nt.Args) != 0 || w.Equal != nil {
			continue
		}
		tp := own[nt.Path[0]]
		if tp == nil {
			continue
		}
		var refused []string
		all := true
		for _, b := range w.Bounds {
			bn, ok := b.(*ast.NamedType)
			if !ok || len(bn.Path) != 1 || len(bn.Args) != 0 || !isMarkerName(bn.Path[0]) {
				all = false
				continue
			}
			if _, kept := c.keptBound(fd, tp, bn.Path[0]); kept {
				all = false
				continue
			}
			refused = append(refused, bn.Path[0])
		}
		if len(refused) == 0 {
			continue
		}
		var fix *token.Fix
		if all && len(d.Where) == 1 && src != nil {
			if lo, hi, ok := whereSpan(src, w.At.Offset); ok {
				fix = &token.Fix{Title: "Remove the where clause of " + tp.Name, Edits: []token.Edit{{File: fd.file, Off: lo, End: hi, New: ""}}}
			}
		}
		saved := c.file
		c.file = fd.file
		c.fixf(w.At, fix, "%s is not pub, so it writes no marker bound: its body says what %s needs, and the checker reads it (SPEC §3.1); remove %s from its where, or make %s pub to state it", d.Name, tp.Name, strings.Join(refused, " + "), d.Name)
		c.file = saved
	}
}

// isMarkerName reports whether name is one of the language's markers.
func isMarkerName(name string) bool {
	switch name {
	case "copyable", "equatable", "ordered", "hashable", "numeric", "floating", "ring", "field",
		"formattable", "shareable", "trivial", "noalloc", "nopanic", "noblock", "realtime":
		return true
	}
	return false
}

// whereSpan is the text of a sole where clause whose constraint starts
// at at: from the space before `where` to the space before the body.
func whereSpan(src []byte, at int) (int, int, bool) {
	lo := at
	for lo > 0 && src[lo-1] != 'w' {
		lo--
	}
	if lo < 5 || string(src[lo-1:lo+4]) != "where" {
		return 0, 0, false
	}
	lo--
	for lo > 0 && (src[lo-1] == ' ' || src[lo-1] == '\t') {
		lo--
	}
	hi := at
	for hi < len(src) && src[hi] != '{' && src[hi] != '\n' && !(src[hi] == '=' && hi+1 < len(src) && src[hi+1] == '>') {
		hi++
	}
	if hi >= len(src) || src[hi] == '\n' {
		return 0, 0, false
	}
	for hi > at && (src[hi-1] == ' ' || src[hi-1] == '\t') {
		hi--
	}
	return lo, hi, true
}

// markerOf is the marker a bound is, or "" for an interface that is
// not one.
func markerOf(t types.Type) string {
	if n, ok := t.(*types.Named); ok {
		if it, ok := n.Underlying().(*types.Interface); ok {
			return it.Marker
		}
	}
	return ""
}

// keptBound reports whether a marker bound written on fd's parameter
// tp stays, and why: the cases SPEC §3.1 lists.
func (c *Checker) keptBound(fd *funcDecl, tp *types.TypeParam, marker string) (string, bool) {
	switch marker {
	case "numeric", "field":
		// G3, decided: `/` on a bare T asks field, where numeric is
		// meant when each instance divides as its own type does.
		if c.dividesParam(fd, tp) {
			return "the body divides a " + tp.Name, true
		}
	case "trivial":
		// Pending the user's word (Q4): a raw copy in an unsafe body
		// sound only because T is trivial, which no operation asks.
		if hasUnsafe(fd.decl.Body) {
			return "an unsafe body relies on it", true
		}
	case "copyable":
		// Pending the user's word (Q9): a written copyable fixes how
		// a T parameter is passed (SPEC §2.9). Kept until decided.
		return "it fixes how a parameter is passed (pending)", true
	}
	return "", false
}

// dividesParam reports whether fd's body divides a value of type tp.
func (c *Checker) dividesParam(fd *funcDecl, tp *types.TypeParam) bool {
	found := false
	walkChildren(fd.decl.Body, func(n any) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if x.Op == token.QUO && (c.isParam(x.X, tp) || c.isParam(x.Y, tp)) {
				found = true
			}
		case *ast.AssignStmt:
			if x.Op == token.QUO_ASSIGN && c.isParam(x.LHS, tp) {
				found = true
			}
		}
		return !found
	})
	return found
}

func (c *Checker) isParam(e ast.Expr, tp *types.TypeParam) bool {
	t, ok := c.info.Types[e].(*types.TypeParam)
	return ok && t == tp
}

func hasUnsafe(body any) bool {
	found := false
	walkChildren(body, func(n any) bool {
		if _, ok := n.(*ast.UnsafeStmt); ok {
			found = true
		}
		return !found
	})
	return found
}

// writtenMarkersFix rewrites tp's item in fd's brackets with the bounds
// that stay: the interfaces, and the markers keptBound keeps. Nil when
// the source does not read as the declaration says.
func (c *Checker) writtenMarkersFix(fd *funcDecl, atp *ast.TypeParam, tp *types.TypeParam, src []byte) *token.Fix {
	off := atp.At.Offset
	if src == nil || off < 0 || off+len(atp.Name) > len(src) || string(src[off:off+len(atp.Name)]) != atp.Name {
		return nil
	}
	end, ok := boundListEnd(src, off)
	if !ok {
		return nil
	}
	item := string(src[off:end])
	colon := strings.Index(item, ":")
	if colon < 0 {
		return nil
	}
	parts := splitTopPlus(item[colon+1:])
	if len(parts) != len(atp.Bounds) {
		return nil
	}
	var stay []string
	for j, part := range parts {
		if j < len(tp.Bounds) {
			if m := markerOf(tp.Bounds[j]); m != "" {
				if _, ok := c.keptBound(fd, tp, m); !ok {
					continue
				}
			}
		}
		stay = append(stay, strings.TrimSpace(part))
	}
	text := atp.Name
	if len(stay) > 0 {
		text += ": " + strings.Join(stay, " + ")
	}
	return &token.Fix{Title: fmt.Sprintf("Remove the marker bounds of %s", atp.Name), Edits: []token.Edit{{File: fd.file, Off: off, End: end, New: text}}}
}

// splitTopPlus splits s at the + signs outside brackets.
func splitTopPlus(s string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
		case '+':
			if depth == 0 {
				out = append(out, s[from:i])
				from = i + 1
			}
		}
	}
	return append(out, s[from:])
}
