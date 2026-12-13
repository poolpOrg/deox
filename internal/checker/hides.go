package checker

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A local may not hide another local of the same function (#1479,
// SPEC §8): a `let`, a loop variable, a pattern's binding or a
// closure's parameter may not take the name of a local or a parameter
// that is still in scope, the enclosing functions' included when it is
// written in a closure. A package-level or a prelude name may be
// hidden. A binding of an `if let`, a `while let` or a `match` may take
// the name of the local its subject is, narrowing it: `if let Some(x)
// = x`, `match x.next() { Some(x) => ... }`. The compiler's own names,
// which have a `·`, are not looked at.

// hide is a local that hides another, kept until its package is
// checked so that the fix renames every use of it.
type hide struct {
	v         *types.Var
	file      string
	hidden    *types.Var
	near      string // the subject of a pattern that names it otherwise
	letNarrow bool   // a let whose value names it, written as if to narrow
}

// hidesState is what the check keeps of a package being checked.
type hidesState struct {
	found []hide
	seen  map[string]bool
	// narrows is the local a pattern being checked narrows, the root of
	// its subject; near is a subject that mentions a name otherwise.
	narrows string
	near    ast.Expr
	// letValue is the value of a let whose names are being declared.
	letValue ast.Expr
}

// noteHide looks for a local of the same function that v, being
// declared in scope, hides.
func (c *Checker) noteHide(scope *types.Scope, name string, v *types.Var, pos token.Pos) {
	if c.fn == nil || name == "" || strings.Contains(name, "·") || !pos.IsValid() {
		return
	}
	if c.cfg.Session {
		root := c.fn
		for root.outer != nil {
			root = root.outer
		}
		if root.fn != nil && (root.fn.Name() == "main" || root.fn.Name() == "__repl_input") {
			// The REPL's inputs, checked as one main and run as one
			// function given the earlier inputs' values: a later
			// one's let hides an earlier one's.
			return
		}
	}
	for s := scope.Parent; s != nil && s != c.universe; s = s.Parent {
		if c.isPkgScope(s) {
			return
		}
		o := s.LookupLocal(name)
		if o == nil {
			continue
		}
		hidden, ok := o.(*types.Var)
		if !ok || hidden == v {
			return
		}
		if c.hides.narrows == name {
			c.info.Narrows[v] = hidden
			return
		}
		key := c.file + ":" + pos.String()
		if c.hides.seen == nil {
			c.hides.seen = map[string]bool{}
		}
		if c.hides.seen[key] {
			return
		}
		c.hides.seen[key] = true
		h := hide{v: v, file: c.file, hidden: hidden}
		if c.hides.near != nil && mentions(c.hides.near, name) {
			h.near = subjectText(c.hides.near)
		} else if c.hides.letValue != nil && mentions(c.hides.letValue, name) {
			h.letNarrow = true
		}
		c.hides.found = append(c.hides.found, h)
		return
	}
}

func (c *Checker) isPkgScope(s *types.Scope) bool {
	for _, p := range c.pkgs {
		if p.Scope == s {
			return true
		}
	}
	return false
}

// narrowing returns the local a pattern's subject is, written as its
// name alone or followed only by field reads, method calls, `?` and
// `as T`: the name a binding of the pattern may take.
func narrowing(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.TryExpr:
			e = x.X
		case *ast.CallExpr:
			if x.As {
				if len(x.Args) != 1 {
					return ""
				}
				e = x.Args[0].Value
				continue
			}
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok {
				return ""
			}
			e = sel.X
		default:
			return ""
		}
	}
}

// mentions says whether name is read in e, in the expressions a
// pattern's subject is made of.
func mentions(e ast.Expr, name string) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == name
	case *ast.ParenExpr:
		return mentions(x.X, name)
	case *ast.SelectorExpr:
		// other.x names x too, as a field: a near-miss of the exception.
		return x.Sel == name || mentions(x.X, name)
	case *ast.TryExpr:
		return mentions(x.X, name)
	case *ast.UnaryExpr:
		return mentions(x.X, name)
	case *ast.BinaryExpr:
		return mentions(x.X, name) || mentions(x.Y, name)
	case *ast.IndexExpr:
		if mentions(x.X, name) {
			return true
		}
		for _, ix := range x.Index {
			if mentions(ix, name) {
				return true
			}
		}
	case *ast.OrExpr:
		// let x = x or 0: the value and its fallback.
		return mentions(x.X, name) || mentions(x.Fallback, name)
	case *ast.IfExpr:
		return x.If != nil && mentions(x.If.Cond, name)
	case *ast.MatchExpr:
		return mentions(x.Subject, name)
	case *ast.CallExpr:
		if !x.As && mentions(x.Fun, name) {
			return true
		}
		for _, a := range x.Args {
			if mentions(a.Value, name) {
				return true
			}
		}
	}
	return false
}

// subjectText writes a pattern's subject for a message, short.
func subjectText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.ParenExpr:
		return "(" + subjectText(x.X) + ")"
	case *ast.SelectorExpr:
		return subjectText(x.X) + "." + x.Sel
	case *ast.TryExpr:
		return subjectText(x.X) + "?"
	case *ast.CallExpr:
		if x.As {
			break
		}
		var args []string
		for _, a := range x.Args {
			args = append(args, subjectText(a.Value))
		}
		return subjectText(x.Fun) + "(" + strings.Join(args, ", ") + ")"
	case *ast.IndexExpr:
		return subjectText(x.X) + "[...]"
	}
	return "the subject"
}

// sayHides reports the package's hidden locals, each with the fix that
// renames the inner one and its uses.
func (c *Checker) sayHides() {
	found := c.hides.found
	c.hides = hidesState{}
	if len(found) == 0 {
		return
	}
	// A body is checked more than once, each time with variables of
	// its own: a use is found by where its variable was declared.
	type decl struct {
		name string
		at   token.Pos
	}
	// A local's uses are in its own file, and a position names no
	// file: each file's identifiers are its own. A body is checked
	// more than once, each time with variables of its own: a use is
	// found by where its variable was declared.
	idents := map[string][]*ast.Ident{}
	identsOf := func(file string) []*ast.Ident {
		if ids, ok := idents[file]; ok {
			return ids
		}
		var ids []*ast.Ident
		for _, p := range c.pkgs {
			for _, f := range p.files {
				if f.Name != file {
					continue
				}
				walkChildren(f, func(n any) bool {
					if id, ok := n.(*ast.Ident); ok {
						ids = append(ids, id)
					}
					return true
				})
			}
		}
		idents[file] = ids
		return ids
	}
	// The new name is one no identifier the checker resolved has.
	names := map[string]bool{}
	for id := range c.info.Uses {
		names[id.Name] = true
	}
	saved := c.file
	defer func() { c.file = saved }()
	for _, h := range found {
		c.file = h.file
		name := h.v.Name()
		fresh := name
		for i := 2; ; i++ {
			fresh = name + strconv.Itoa(i)
			if !names[fresh] {
				break
			}
		}
		at := h.v.Pos()
		edits := []token.Edit{{File: h.file, Off: at.Offset, End: at.Offset + len(name), New: fresh}}
		var ids []*ast.Ident
		for _, id := range identsOf(h.file) {
			if v, ok := c.info.Uses[id].(*types.Var); ok && v.Name() == name && v.Pos() == at {
				ids = append(ids, id)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i].At.Offset < ids[j].At.Offset })
		for _, id := range ids {
			if id.At.Offset == at.Offset {
				continue
			}
			edits = append(edits, token.Edit{File: h.file, Off: id.At.Offset, End: id.At.Offset + len(name), New: fresh})
		}
		fix := &token.Fix{Title: fmt.Sprintf("Rename it %s (a name that says what it holds is better)", fresh), Edits: edits}
		what := "local"
		if h.hidden.IsParam {
			what = "parameter"
		}
		msg := fmt.Sprintf("%s hides the %s %s declared at line %d of the same function; give it a name of its own", name, what, name, h.hidden.Pos().Line)
		switch {
		case h.near != "":
			msg += fmt.Sprintf(". A pattern's binding may take the name of the local it narrows, when the subject is that local alone or followed only by field reads, method calls, ? or as T, and %s is not", h.near)
		case h.letNarrow:
			msg += ". A let does not narrow: only an if let, a while let or a match binding may take the name of its subject"
		}
		c.fixf(at, fix, "%s", msg)
	}
}
