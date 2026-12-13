package checker

import (
	"reflect"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// forComma refuses for i, x in xs, Go's spelling of a loop over the
// index and the element, which the parser read as the pattern (i, x)
// (#1540). deox writes the pair as one tuple: a Map's own pairs, for
// (k, v) in m; enumerate's for a list, for (i, x) in
// enumerate(xs.into_iter()), and for an iterator, enumerate(it). The
// fix writes the one the iterated type takes. A range and a Set give one
// value a step and have no index; a slice, an array and a string are
// walked by their index; the message says which. When the first name is
// _, the index is not wanted, and the fix writes the one name, for x in
// xs, where the value is walked as it is.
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
		default:
			if _, ok := iter.typ.(*types.Range); ok {
				kind = "range"
			} else if n, ok := iter.typ.(*types.Named); ok && c.isPreludeSet(n) {
				kind = "set"
			} else if types.Identical(iter.typ, types.Typ[types.String]) {
				kind = "string"
			} else if _, ok := types.Underlying(iter.typ).(*types.Array); ok || isSlice(iter.typ) {
				kind = "indexed"
			}
		}
	}
	// for _, x in xs: the index is not wanted.
	blank := false
	if tp != nil && len(tp.Elems) == 2 && kind != "map" && kind != "string" && kind != "other" {
		_, blank = tp.Elems[0].(*ast.WildcardPat)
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
			if blank {
				// The second name alone, the value walked as it is.
				second := string(src[tp.Elems[1].Pos().Offset:to])
				fix = &token.Fix{Title: "Write for " + second + " in " + of, Edits: []token.Edit{{File: c.file, Off: from, End: to, New: second}}}
			} else if kind == "map" || kind == "list" || kind == "iterator" {
				if open != "" {
					edits = append(edits, token.Edit{File: c.file, Off: iterFrom, End: iterFrom, New: open}, token.Edit{File: c.file, Off: iterTo, End: iterTo, New: closing})
				}
				fix = &token.Fix{Title: "Write for (" + names + ") in " + open + of + closing, Edits: edits}
			}
		}
	}
	if blank {
		second := names
		if i := strings.LastIndex(names, ","); i >= 0 {
			second = strings.TrimSpace(names[i+1:])
		}
		c.fixf(s.Comma, fix, "deox writes one name before in when the index is not wanted: for %s in %s", second, of)
		return
	}
	switch kind {
	case "map":
		c.fixf(s.Comma, fix, "deox writes a Map's key and value as one tuple: for (%s) in %s", names, of)
	case "list":
		c.fixf(s.Comma, fix, "deox writes the index and the element as one tuple, from enumerate over the list's iterator: for (%s) in enumerate(%s.into_iter())", names, of)
	case "iterator":
		c.fixf(s.Comma, fix, "deox writes the index and the element as one tuple, from enumerate: for (%s) in enumerate(%s)", names, of)
	case "range":
		c.errorf(s.Comma, "deox writes one name before in: a range gives one value a step and has no index, for x in %s", of)
	case "set":
		c.errorf(s.Comma, "deox writes one name before in: a Set gives one element a step, in no order, and has no index, for x in %s", of)
	case "indexed":
		c.errorf(s.Comma, "deox writes one name before in: for x in %s, or, for the index too, for i in 0..%s.len() and %s[i]", of, paren(s.Iter, of), paren(s.Iter, of))
	case "string":
		c.errorf(s.Comma, "deox walks a string by its index: for i in 0..%s.len() and %s[i]", paren(s.Iter, of), paren(s.Iter, of))
	default:
		c.errorf(s.Comma, "deox writes one name, or a tuple, before in: for (k, v) in a Map, for (i, x) in enumerate(xs.into_iter()) over a list")
	}
}

// paren is the text of e, parenthesized unless it is a name, a
// selection, a call or an index, so that a method or an index applies
// to the whole.
func paren(e ast.Expr, text string) string {
	switch e.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.ParenExpr:
		return text
	}
	return "(" + text + ")"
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
