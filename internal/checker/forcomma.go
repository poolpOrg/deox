package checker

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
)

// forComma refuses for i, x in xs, Go's spelling of a loop over the
// index and the element, which the parser read as the pattern (i, x)
// (#1540). deox writes the pair as one tuple: a Map's own pairs, for
// (k, v) in m; enumerate's for a list, for (i, x) in
// enumerate(xs.into_iter()), and for an iterator, enumerate(it). The
// fix writes the one the iterated type takes; a slice, an array, a set
// or a range is walked by its index, which the message says.
func (c *Checker) forComma(s *ast.ForStmt, iter *operand) {
	tp, _ := s.Pattern.(*ast.TuplePat)
	kind := "other"
	if iter.mode != invalid {
		switch {
		case c.isMap(iter.typ):
			kind = "map"
		case c.isList(iter.typ):
			kind = "list"
		case c.lookupMethod(iter.typ, "next") != nil:
			kind = "iterator"
		}
	}
	src := c.srcs[c.file]
	var fix *token.Fix
	names, of := "i, x", "xs"
	if tp != nil && src != nil && s.Body != nil {
		// The header's parts, from the source: the pattern from its
		// first name to the word in, the iterated value from there to
		// the body's { or =>.
		from := tp.At.Offset
		iterFrom := forStart(s.Iter)
		iterTo := s.Body.At.Offset
		for iterTo > iterFrom && isSpace(src[iterTo-1]) {
			iterTo--
		}
		to := iterFrom
		for to > from && isSpace(src[to-1]) {
			to--
		}
		if to-2 > from && string(src[to-2:to]) == "in" {
			to -= 2
		}
		for to > from && isSpace(src[to-1]) {
			to--
		}
		if from < to && iterFrom < iterTo && to <= iterFrom && iterTo <= len(src) {
			names, of = string(src[from:to]), string(src[iterFrom:iterTo])
			edits := []token.Edit{
				{File: c.file, Off: from, End: from, New: "("},
				{File: c.file, Off: to, End: to, New: ")"},
			}
			open, closing := "enumerate(", ")"
			switch kind {
			case "list":
				open, closing = "enumerate(", ".into_iter())"
				switch s.Iter.(type) {
				case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.ParenExpr:
				default:
					open, closing = "enumerate((", ").into_iter())"
				}
			case "map":
				open, closing = "", ""
			}
			if kind != "other" {
				if open != "" {
					edits = append(edits, token.Edit{File: c.file, Off: iterFrom, End: iterFrom, New: open}, token.Edit{File: c.file, Off: iterTo, End: iterTo, New: closing})
				}
				fix = &token.Fix{Title: "Write for (" + names + ") in " + open + of + closing, Edits: edits}
			}
		}
	}
	switch kind {
	case "map":
		c.fixf(s.Comma, fix, "deox writes a Map's key and value as one tuple: for (%s) in %s", names, of)
	case "list":
		c.fixf(s.Comma, fix, "deox writes the index and the element as one tuple, from enumerate over the list's iterator: for (%s) in enumerate(%s.into_iter())", names, of)
	case "iterator":
		c.fixf(s.Comma, fix, "deox writes the index and the element as one tuple, from enumerate: for (%s) in enumerate(%s)", names, of)
	default:
		c.errorf(s.Comma, "deox writes one name, or a tuple, before in: for (k, v) in a Map, for (i, x) in enumerate(xs.into_iter()) over a list; %s is walked by its index, for i in 0..%s.len() and %s[i]", of, of, of)
	}
}

// forStart is the offset of the first token of e: the least position of
// what it is made of, since a call's own is its parenthesis.
func forStart(e ast.Expr) int {
	start := e.Pos().Offset
	walkAST(reflect.ValueOf(e), func(n any) {
		if x, ok := n.(interface{ Pos() token.Pos }); ok {
			if p := x.Pos(); p.IsValid() && p.Offset < start {
				start = p.Offset
			}
		}
	})
	return start
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }
