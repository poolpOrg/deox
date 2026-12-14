package checker

import (
	"bytes"
	"reflect"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// io.Error is a struct since #1480: what went wrong, its kind (io.Kind,
// the enum io.Error was), and the operation and the path or address it
// went wrong on. Code written against the enum is refused with the fix
// that deox fix applies:
//
//   - a match on an io.Error whose arms name kinds matches its kind,
//     match e.kind;
//   - io.Error.NotFound, a kind used as an error, is the constructor
//     that makes one (ioCtorName);
//   - a kind named where an io.Error is matched inside another
//     pattern, Err(NotFound), is the pattern of an io.Error of that
//     kind (ioNestedPattern);
//   - == and != compare the kinds: whole, they would compare the
//     paths too, and almost never be equal.

// ioErrorKind returns io.Kind when t is io.Error.
func ioErrorKind(t types.Type) (*types.Named, bool) {
	n, ok := t.(*types.Named)
	if !ok || n.Obj == nil || n.Obj.Name() != "Error" || n.Obj.Pkg == nil || n.Obj.Pkg.Path != "io" {
		return nil, false
	}
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		return nil, false
	}
	for _, f := range st.Fields {
		if f.Name == "kind" {
			if k, ok := f.Type.(*types.Named); ok {
				if _, isEnum := k.Underlying().(*types.Enum); isEnum {
					return k, true
				}
			}
		}
	}
	return nil, false
}

// ioCtorName is the constructor of io.Error for a kind: a function of
// each, the user's choice on #1480, as the language has no constant on
// a type.
func ioCtorName(kind string) string {
	switch kind {
	case "NotFound":
		return "not_found"
	case "Permission":
		return "permission"
	case "Cancelled":
		return "cancelled"
	case "Other":
		return "other"
	case "Data":
		return "data"
	}
	var sb strings.Builder
	for i, r := range kind {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				sb.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// ioNestedPattern is the pattern of an io.Error whose kind matches
// kindPat: a struct pattern, the user's choice on #1480, which binds a
// kind's payload too, Other(code) and Data(why), as a guard could not.
func ioNestedPattern(errName, kindPat string) string {
	return errName + "{ kind: " + kindPat + ", op: _, path: _, to: _ }"
}

// ioErrName is how the current package writes io.Error.
func (c *Checker) ioErrName() string {
	if p := c.currentPkg(); p != nil && p.Path == "io" {
		return "Error"
	}
	return "io.Error"
}

// kindPattern says whether p names a kind of io.Error: NotFound, a
// variant written Other(code), or one qualified by Error or Kind,
// io.Error.Permission. It returns where the kind's own text starts.
func kindPattern(p ast.Pattern, kind *types.Named) (token.Pos, bool) {
	en := kind.Underlying().(*types.Enum)
	switch x := p.(type) {
	case *ast.BindPat:
		if en.Lookup(x.Name) != nil {
			return x.At, true
		}
	case *ast.VariantPat:
		name := x.Path[len(x.Path)-1]
		if en.Lookup(name) == nil {
			return token.Pos{}, false
		}
		if len(x.Path) > 1 && x.Path[len(x.Path)-2] != "Error" && x.Path[len(x.Path)-2] != "Kind" {
			return token.Pos{}, false
		}
		return x.At, true
	}
	return token.Pos{}, false
}

// patternText is the source of a pattern written as a name, a path or
// a variant with its arguments, from the kind's name to its end.
func (c *Checker) patternText(p ast.Pattern) (from, to int, text string, ok bool) {
	src := c.srcs[c.file]
	if src == nil {
		return 0, 0, "", false
	}
	switch x := p.(type) {
	case *ast.BindPat:
		from, to = x.At.Offset, x.At.Offset+len(x.Name)
	case *ast.VariantPat:
		from = x.At.Offset
		if x.End.IsValid() {
			to = x.End.Offset + 1
		} else {
			to = from + len(strings.Join(x.Path, "."))
		}
	default:
		return 0, 0, "", false
	}
	if from < 0 || to > len(src) || from >= to {
		return 0, 0, "", false
	}
	return from, to, string(src[from:to]), true
}

// ioKindText is the kind's own text in a pattern's: io.Error.Other(c)
// is Other(c).
func ioKindText(text string, p ast.Pattern) string {
	vp, ok := p.(*ast.VariantPat)
	if !ok || len(vp.Path) < 2 {
		return text
	}
	name := vp.Path[len(vp.Path)-1]
	if i := strings.LastIndex(text, "."+name); i >= 0 {
		return text[i+1:]
	}
	return text
}

// ioMatchSubject refuses a match on an io.Error whose arms name kinds,
// with the fix that matches its kind. It reports whether it did.
func (c *Checker) ioMatchSubject(e *ast.MatchExpr, t types.Type) bool {
	kind, ok := ioErrorKind(t)
	if !ok {
		return false
	}
	named := false
	for _, arm := range e.Arms {
		if _, ok := kindPattern(arm.Pattern, kind); ok {
			named = true
			break
		}
	}
	if !named {
		return false
	}
	end := c.exprEnd(e.Subject)
	var fix *token.Fix
	if end > 0 {
		edits := []token.Edit{{File: c.file, Off: end, End: end, New: ".kind"}}
		// An arm written io.Error.NotFound names the kind io.Kind.NotFound.
		src := c.srcs[c.file]
		for _, arm := range e.Arms {
			vp, ok := arm.Pattern.(*ast.VariantPat)
			if !ok || len(vp.Path) < 2 || vp.Path[len(vp.Path)-2] != "Error" {
				continue
			}
			name := vp.Path[len(vp.Path)-1]
			if i := bytes.Index(src[vp.At.Offset:], []byte("Error."+name)); i >= 0 {
				off := vp.At.Offset + i
				edits = append(edits, token.Edit{File: c.file, Off: off, End: off + len("Error"), New: "Kind"})
			}
		}
		fix = &token.Fix{Title: "Match its kind", Edits: edits}
	}
	c.fixf(e.Subject.Pos(), fix, "an io.Error is a struct, its kind with the operation and the path it failed on (#1480): match its kind, match %s.kind", exprString(e.Subject))
	return true
}

// ioPattern refuses a kind named where an io.Error is matched inside
// another pattern, Err(NotFound), with the fix that writes the pattern
// of an io.Error of that kind. It reports whether it did.
func (c *Checker) ioPattern(p ast.Pattern, t types.Type) bool {
	kind, ok := ioErrorKind(t)
	if !ok {
		return false
	}
	if _, ok := kindPattern(p, kind); !ok {
		return false
	}
	var fix *token.Fix
	want := ioNestedPattern(c.ioErrName(), "NotFound")
	if from, to, text, ok := c.patternText(p); ok {
		want = ioNestedPattern(c.ioErrName(), ioKindText(text, p))
		fix = c.edit("Match the kind of the io.Error", from, to, want)
	}
	c.fixf(p.Pos(), fix, "an io.Error is a struct, its kind with the operation and the path it failed on (#1480): a kind is matched as its kind field, %s", want)
	return true
}

// ioCtor refuses io.Error.NotFound, a kind used as an error, with the
// fix that calls its constructor. It reports whether it did.
func (c *Checker) ioCtor(n *types.Named, e *ast.SelectorExpr) bool {
	kind, ok := ioErrorKind(n)
	if !ok {
		return false
	}
	v := kind.Underlying().(*types.Enum).Lookup(e.Sel)
	if v == nil {
		return false
	}
	ctor := ioCtorName(e.Sel)
	var fix *token.Fix
	if src := c.srcs[c.file]; src != nil && e.At.Offset < len(src) {
		if i := bytes.Index(src[e.At.Offset:], []byte("."+e.Sel)); i >= 0 {
			from := e.At.Offset + i + 1
			text := ctor
			if len(v.Fields) == 0 {
				text += "()"
			}
			fix = c.edit("Call "+ctor, from, from+len(e.Sel), text)
		}
	}
	args := ""
	if len(v.Fields) > 0 {
		args = "..."
	}
	c.fixf(e.At, fix, "an io.Error is a struct, its kind with the operation and the path it failed on (#1480): %s is a kind, and %s.%s(%s) makes an error of it", e.Sel, c.ioErrName(), ctor, args)
	return true
}

// ioCompare refuses == and != on io.Error, with the fix that compares
// the kinds. It reports whether it did.
func (c *Checker) ioCompare(e *ast.BinaryExpr, t types.Type) bool {
	if _, ok := ioErrorKind(t); !ok {
		return false
	}
	var edits []token.Edit
	for _, side := range []ast.Expr{e.X, e.Y} {
		if call, ok := side.(*ast.CallExpr); ok && len(call.Args) == 0 {
			// io.Error.not_found() on one side: the kind itself.
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				if k := ioKindOfCtor(sel.Sel); k != "" {
					from, to := startOf(side), c.exprEnd(side)
					if src := c.srcs[c.file]; src != nil && to > from {
						text := string(src[from:to])
						if i := strings.LastIndex(text, "Error."+sel.Sel); i >= 0 {
							edits = append(edits, token.Edit{File: c.file, Off: from + i, End: to, New: "Kind." + k})
							continue
						}
					}
				}
			}
		}
		end := c.exprEnd(side)
		if end <= 0 {
			edits = nil
			break
		}
		switch side.(type) {
		case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.ParenExpr:
			edits = append(edits, token.Edit{File: c.file, Off: end, End: end, New: ".kind"})
		default:
			edits = append(edits, token.Edit{File: c.file, Off: side.Pos().Offset, End: side.Pos().Offset, New: "("}, token.Edit{File: c.file, Off: end, End: end, New: ").kind"})
		}
	}
	var fix *token.Fix
	if len(edits) > 0 {
		fix = &token.Fix{Title: "Compare the kinds", Edits: edits}
	}
	c.fixf(e.At, fix, "an io.Error is a struct, its kind with the operation and the path it failed on (#1480), and %s would compare the paths too; compare the kinds, e.kind %s io.Kind.NotFound", e.Op, e.Op)
	return true
}

// ioKindOfCtor is the kind a constructor of io.Error makes, "" for
// another name.
func ioKindOfCtor(name string) string {
	for _, k := range []string{"NotFound", "Permission", "Cancelled"} {
		if ioCtorName(k) == name {
			return k
		}
	}
	return ""
}

// exprEnd is the offset just past the last token of e in the current
// file: a call's closing parenthesis, or the token endOf finds.
func (c *Checker) exprEnd(e ast.Expr) int {
	if call, ok := e.(*ast.CallExpr); ok {
		src := c.srcs[c.file]
		if src == nil {
			return 0
		}
		// The parenthesis that closes the call: the first ) at depth 0
		// after the callee.
		at := c.exprEnd(call.Fun)
		if at <= 0 {
			return 0
		}
		depth := 0
		for i := at; i < len(src); i++ {
			switch src[i] {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
				if depth == 0 {
					return i + 1
				}
			}
		}
		return 0
	}
	if sel, ok := e.(*ast.SelectorExpr); ok {
		src := c.srcs[c.file]
		if src == nil {
			return 0
		}
		from := c.exprEnd(sel.X)
		if from <= 0 {
			return 0
		}
		if i := bytes.Index(src[from:], []byte("."+sel.Sel)); i >= 0 {
			return from + i + 1 + len(sel.Sel)
		}
		return 0
	}
	return c.tokenEnd(endOf(e, e.Pos()))
}

// startOf is the offset of the first token of e: the least position of
// what it is made of, since a call's own is its parenthesis.
func startOf(e ast.Expr) int {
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

// tokenEnd is the offset just past the token that starts at pos in the
// current file: a name, or one character. 0 when the source is not
// known.
func (c *Checker) tokenEnd(pos token.Pos) int {
	src := c.srcs[c.file]
	off := pos.Offset
	if src == nil || off < 0 || off >= len(src) {
		return 0
	}
	isName := func(b byte) bool {
		return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	if !isName(src[off]) {
		return off + 1
	}
	for off < len(src) && isName(src[off]) {
		off++
	}
	return off
}
