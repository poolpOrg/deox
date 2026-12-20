package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The handles of #608 step 12, part 9c-2, as the user decided them on
// 2026-12-14: a mutable handle is `shared T`, made by `shared x`, and
// the immutable `ref T` stays. `ref mut` was the mutable handle's old
// spelling and `weak` its non-owning one; both are refused here, each
// with the edit `deox fix` makes.
//
// A former weak link is a `shared T` (or a `ref T` for a `weak T`) that
// keeps its object alive. A cycle it closes is freed by the cycle
// collector: at its threshold, at runtime.collect_cycles(), or when the
// task ends; a drop of an object in it runs then, not at the last
// strong handle's drop (docs/shared.md, Decisions).

// spellingEnd returns the offset just after words, written one after
// the other from off with blanks between them, in the file being
// checked; 0 where the source does not read so, and no edit is made.
func (c *Checker) spellingEnd(off int, words ...string) int {
	src := c.srcs[c.file]
	if src == nil || off < 0 || off > len(src) {
		return 0
	}
	i := off
	for n, w := range words {
		if n > 0 {
			j := i
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n' || src[j] == '\r') {
				j++
			}
			if j == i {
				return 0
			}
			i = j
		}
		if i+len(w) > len(src) || string(src[i:i+len(w)]) != w {
			return 0
		}
		i += len(w)
	}
	// A word ends where an identifier would not go on.
	if i < len(src) {
		if b := src[i]; b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' {
			return 0
		}
	}
	return i
}

// spellFix is the fix that replaces words written at at with new, or
// nil where the source does not read so.
func (c *Checker) spellFix(at token.Pos, title, new string, words ...string) *token.Fix {
	end := c.spellingEnd(at.Offset, words...)
	if end == 0 {
		return nil
	}
	return &token.Fix{Title: title, Edits: []token.Edit{{File: c.file, Off: at.Offset, End: end, New: new}}}
}

// refuseRefMut refuses `ref mut T` and `ref mut x`: the spelling of a
// mutable handle is `shared`.
func (c *Checker) refuseRefMut(at token.Pos) {
	c.fixf(at, c.spellFix(at, "Write shared", "shared", "ref", "mut"),
		"ref mut is spelled shared: a mutable handle is a shared T, made by shared x (#608 step 12)")
}

// refuseWeakType refuses `weak T` and `weak mut T`: the link becomes the
// handle it pointed through, which keeps its object alive.
func (c *Checker) refuseWeakType(t *ast.WeakType) {
	var fix *token.Fix
	instead := "ref"
	if t.Mut {
		instead = "shared"
		fix = c.spellFix(t.At, "Write shared", "shared", "weak", "mut")
	} else {
		fix = c.spellFix(t.At, "Write ref", "ref", "weak")
	}
	c.fixf(t.At, fix, "weak handles are removed: write %s, which keeps its object alive; a cycle it closes is freed by the cycle collector, at its threshold, at runtime.collect_cycles() or when the task ends, and a drop in it runs then (#608 step 12)", instead)
}

// refuseWeakExpr refuses `weak x`: the handle itself is the link. x of
// a `shared T` is copied where it is taken, so x alone; an immutable
// `ref T` is copied by .copy(), so x.copy(), or x would move.
func (c *Checker) refuseWeakExpr(e *ast.WeakExpr, x *operand) {
	var fix *token.Fix
	if end := c.spellingEnd(e.At.Offset, "weak"); end > 0 {
		src := c.srcs[c.file]
		for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
			end++
		}
		edits := []token.Edit{{File: c.file, Off: e.At.Offset, End: end, New: ""}}
		if immutableRef(x.typ) {
			if copied := c.copyEdits(e.X); copied == nil {
				edits = nil
			} else {
				edits = append(edits, copied...)
			}
		}
		if edits != nil {
			fix = &token.Fix{Title: "Use the handle", Edits: edits}
		}
	}
	c.fixf(e.At, fix, "weak is removed: use the handle itself, which keeps its object alive (#608 step 12)")
}

// immutableRef says whether t is an immutable `ref T`, which a former
// `weak T` is read as: a use of it as a value moves it, where .copy()
// keeps it.
func immutableRef(t types.Type) bool {
	switch r := t.(type) {
	case *types.Ref:
		return !r.Mut
	case *types.Weak:
		return !r.Mut
	}
	return false
}

// primary says whether e binds tighter than a selector after it, so
// that e.copy() copies e: an operator, a unary one included, or a
// conversion written x as T, needs parentheses first.
func primary(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.ParenExpr:
		return true
	case *ast.CallExpr:
		return !e.As
	}
	return false
}

// copyEdits are the edits that write x as x.copy(), in parentheses
// first where x is no primary expression; nil where x's end is not
// known.
func (c *Checker) copyEdits(x ast.Expr) []token.Edit {
	end := c.exprEnd(x)
	if end <= 0 {
		return nil
	}
	if primary(x) {
		return []token.Edit{{File: c.file, Off: end, End: end, New: ".copy()"}}
	}
	start := x.Pos().Offset
	return []token.Edit{
		{File: c.file, Off: start, End: start, New: "("},
		{File: c.file, Off: end, End: end, New: ").copy()"},
	}
}

// refuseUpgrade refuses w.upgrade(), whose handle is now a strong one:
// Some(w), and a branch for None no longer runs. A w that is an
// immutable ref, a former `weak T`, is Some(w.copy()), or Some(w) would
// move it; one written `weak x` is left to that fix's own .copy().
func (c *Checker) refuseUpgrade(e *ast.CallExpr, recv *operand) {
	var fix *token.Fix
	if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
		start, recvEnd, end := sel.X.Pos().Offset, c.exprEnd(sel.X), c.exprEnd(e)
		if recvEnd > start && end > recvEnd {
			closing := ")"
			if immutableRef(recv.typ) && !writtenWeak(sel.X) {
				closing = ".copy())"
			}
			fix = &token.Fix{Title: "Write Some(...)", Edits: []token.Edit{
				{File: c.file, Off: start, End: start, New: "Some("},
				{File: c.file, Off: recvEnd, End: end, New: closing},
			}}
		}
	}
	c.fixf(e.At, fix, "upgrade() is removed with weak: the handle keeps its object alive, so it is Some(handle), and a branch for None no longer runs (#608 step 12)")
}

// writtenWeak says whether e is `weak x`, in parentheses or not.
func writtenWeak(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.WeakExpr:
			return true
		default:
			return false
		}
	}
}
