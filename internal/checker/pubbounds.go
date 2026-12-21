package checker

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A pub function states its bounds (SPEC §3.1): a body that needs a
// marker its own type parameter lacks is refused, "bound it: [T:
// ordered]". The errors that say so carry the needs the inference of a
// private function would have learned (attachNeeds); for a pub
// function they are its asks, and the error's fix writes them in the
// function's brackets, as `deox fix` and the editor apply it (#608
// step 14). A receiver type's parameter is not the function's to
// bound: a method of a generic type gets no fix.

// pubBounds sets the pub function fd's own type parameters as the ones
// whose lacks are asks while its body is checked, and returns what to
// run after: the fixes of the errors recorded from index from on.
func (c *Checker) pubBounds(fd *funcDecl, from int) func() {
	saved := c.infer.pub
	if fd.decl == nil || !fd.decl.Pub || fd.obj == nil || fd.obj.Sig == nil || len(fd.obj.Sig.TypeParams) == 0 {
		// A body checked inside a pub one's, a callee's on demand,
		// asks nothing of the outer function's parameters.
		c.infer.pub = nil
		return func() { c.infer.pub = saved }
	}
	c.infer.pub = map[*types.TypeParam]bool{}
	for _, tp := range fd.obj.Sig.TypeParams {
		c.infer.pub[tp] = true
	}
	return func() {
		c.infer.pub = saved
		if from > len(c.errors) {
			return
		}
		for _, e := range c.errors[from:] {
			if e.asks == nil || e.Fix != nil {
				continue
			}
			e.Fix = c.boundFix(fd, *e.asks)
		}
	}
}

// attachAsks marks the last error as asking markers of each own type
// parameter of the pub function being checked that t holds.
func (c *Checker) attachAsks(t types.Type, markers []string) {
	if len(c.infer.pub) == 0 || len(c.errors) == 0 {
		return
	}
	var ns needs
	for tp := range c.infer.pub {
		if !holdsParam(t, tp) {
			continue
		}
		for _, m := range markers {
			ns = append(ns, need{tp: tp, marker: m})
		}
	}
	if len(ns) > 0 {
		c.errors[len(c.errors)-1].asks = &ns
	}
}

// boundFix is the fix that writes ns in fd's brackets: `: m` after a
// bare parameter, ` + m` after the bounds written, nil where the
// source does not read as the declaration says.
func (c *Checker) boundFix(fd *funcDecl, ns needs) *token.Fix {
	src := c.srcs[fd.file]
	if src == nil {
		return nil
	}
	byName := map[string]*ast.TypeParam{}
	for _, tp := range fd.decl.TypeParams {
		byName[tp.Name] = tp
	}
	var edits []token.Edit
	var said []string
	done := map[string]bool{}
	for _, n := range ns {
		key := n.tp.Name + ":" + n.marker
		if done[key] || c.hasMarker(n.tp, n.marker) {
			continue
		}
		done[key] = true
		at := byName[n.tp.Name]
		if at == nil {
			return nil
		}
		off := at.At.Offset
		if off < 0 || off+len(at.Name) > len(src) || string(src[off:off+len(at.Name)]) != at.Name {
			return nil
		}
		text := " + " + n.marker
		end, ok := boundListEnd(src, off)
		if !ok {
			return nil
		}
		if len(at.Bounds) == 0 {
			end, text = off+len(at.Name), ": "+n.marker
		}
		// Two markers for the same parameter go in one edit.
		merged := false
		for i := range edits {
			if edits[i].Off == end {
				edits[i].New += " + " + n.marker
				merged = true
			}
		}
		if !merged {
			edits = append(edits, token.Edit{File: fd.file, Off: end, End: end, New: text})
		}
		said = append(said, n.tp.Name+": "+n.marker)
	}
	if len(edits) == 0 {
		return nil
	}
	return &token.Fix{Title: "Bound it: " + strings.Join(said, ", "), Edits: edits}
}

// hasMarker reports whether tp's bounds already give marker.
func (c *Checker) hasMarker(tp *types.TypeParam, marker string) bool {
	for _, b := range tp.Bounds {
		if n, ok := b.(*types.Named); ok {
			if it, ok := n.Underlying().(*types.Interface); ok && it.Marker != "" && types.MarkerImplies(it.Marker, marker) {
				return true
			}
		}
	}
	return false
}

// boundListEnd is the offset just past a written type parameter that
// starts at from, before the comma or the bracket that ends it, with
// the spaces before those left out.
func boundListEnd(src []byte, from int) (int, bool) {
	depth := 0
	for i := from; i < len(src); i++ {
		switch src[i] {
		case '[', '(':
			depth++
		case ')':
			depth--
		case ']', ',':
			if depth == 0 {
				j := i
				for j > from && (src[j-1] == ' ' || src[j-1] == '\t') {
					j--
				}
				return j, true
			}
			if src[i] == ']' {
				depth--
			}
		case '\n':
			if depth == 0 {
				return 0, false
			}
		}
	}
	return 0, false
}

// pubSignatureBounds sets the own type parameters of every pub generic
// function of p resolved in this pass as ones whose lacks are asks,
// while the bounds their signatures ask are checked, and returns what
// to run after: the fixes of the errors recorded from index from on,
// each written in the declaration of the function whose parameter it
// asks of.
func (c *Checker) pubSignatureBounds(p *pkg, late bool) func(from int) {
	saved := c.infer.pub
	owner := map[*types.TypeParam]*funcDecl{}
	c.infer.pub = map[*types.TypeParam]bool{}
	for _, fd := range p.funcs {
		if c.deferredFile(p, fd.file) != late || fd.decl == nil || !fd.decl.Pub || fd.obj == nil || fd.obj.Sig == nil {
			continue
		}
		for _, tp := range fd.obj.Sig.TypeParams {
			owner[tp] = fd
			c.infer.pub[tp] = true
		}
	}
	return func(from int) {
		c.infer.pub = saved
		if from > len(c.errors) {
			return
		}
		for _, e := range c.errors[from:] {
			if e.asks == nil || e.Fix != nil || len(*e.asks) == 0 {
				continue
			}
			fd := owner[(*e.asks)[0].tp]
			var ns needs
			for _, n := range *e.asks {
				if owner[n.tp] == fd {
					ns = append(ns, n)
				}
			}
			if fd != nil {
				e.Fix = c.boundFix(fd, ns)
			}
		}
	}
}
