package checker

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The C boundary (#1793, the user's decision of 2026-12-15 and
// 2026-12-20, "require declassify"): a secret never crosses to C
// unmarked. C's side of a crossing is public: the parameters and the
// result of an extern "c" function with no asm body, of an @export
// function and of a C function type, the variadic part of a C call,
// and an exported value. A Secret of a number written there is
// refused, and the program writes declassify where a secret goes to C
// and `as Secret[T]` where one comes back. `unsafe` and @export alone
// no longer admit it.
//
// What a pointer, a slice or an aggregate of secrets becomes is the
// user's to decide (#1793's open question: a marked pointer, or a
// public copy): those stay as they were until then, the exported value
// apart, which is refused whatever it holds. A @builtin function, the
// compiler's own runtime, is not a crossing, nor is an asm function of
// the standard library's (crossingDecl); a user's asm function is.

const crossingRule = "a secret never crosses to C unmarked (SPEC §4.6, #1793)"

// cSide reports whether a call through sig, of fn when it is known,
// hands its arguments to code the checker does not hold to the secret
// rules: an extern "c" function written in C, or a C function pointer,
// or one with an asm body outside the standard library (c.stdAsm).
func (c *Checker) cSide(fn *types.Func, sig *types.Signature) bool {
	if fn != nil {
		// A declared function says it on the function, its signature
		// being the one a deox function would have.
		if fn.Extern != "c" {
			return false
		}
		return fn.Decl == nil || fn.Decl.Asm == nil || fn.Pkg == nil || !c.inStd(fn.Pkg.Path)
	}
	return sig != nil && sig.Extern == "c"
}

// crossingDecl reports whether the extern "c" function d, declared in
// the current file, is C's side of a crossing: written in C, or in
// assembly outside the standard library. The checker does not read
// assembly (asmSecrets holds an inline asm statement's operands, and a
// function in assembly has none), so a user's asm function is held to
// the secret rules no more than C is; std's are reviewed and held by
// their packages' frames and timing tests. Which is std's is decided by
// where the file lies, under the standard library's root, not by how
// its package path is spelled.
func (c *Checker) crossingDecl(d *ast.FuncDecl) bool {
	if d.Extern != "c" {
		return false
	}
	return d.Asm == nil || !c.underStdRoot(c.file)
}

// underStdRoot reports whether a file lies under the standard library's
// root, as inStd decides it for a package.
func (c *Checker) underStdRoot(file string) bool {
	if c.cfg.StdRoot == "" || file == "" {
		return false
	}
	root, err := filepath.Abs(c.cfg.StdRoot)
	if err != nil {
		return false
	}
	f, err := filepath.Abs(file)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, f)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// secretTypeText is the X of `Secret[X]` written at off in the current
// file, and the offset just past its ], or "" where the source does not
// read so (an alias, a qualified name): the edit is then not offered.
func (c *Checker) secretTypeText(off int) (string, int) {
	src := c.srcs[c.file]
	const open = "Secret["
	if src == nil || off < 0 || off+len(open) > len(src) || string(src[off:off+len(open)]) != open {
		return "", 0
	}
	depth := 0
	for i := off + len(open) - 1; i < len(src); i++ {
		switch src[i] {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
			if depth == 0 {
				return string(src[off+len(open) : i]), i + 1
			}
		case '\n':
			return "", 0
		}
	}
	return "", 0
}

// publicTypeFix writes the public type in place of a Secret[X] written
// at at.
func (c *Checker) publicTypeFix(at token.Pos) *token.Fix {
	inner, end := c.secretTypeText(at.Offset)
	if inner == "" {
		return nil
	}
	return c.edit("Declare it public", at.Offset, end, inner)
}

// crossingFixf records a refusal of the C boundary, in the secrets
// chapter, with the edit that keeps the program's meaning, if any.
func (c *Checker) crossingFixf(pos token.Pos, fix *token.Fix, format string, args ...any) {
	c.fixf(pos, fix, format, args...)
	c.errors[len(c.errors)-1].Chapter = chapterSecrets
}

// externParamCrossing refuses a Secret of a number as a parameter of an
// extern "c" function: C's side is public, and the call declassifies.
func (c *Checker) externParamCrossing(d *ast.FuncDecl, prm *ast.Param, t types.Type) {
	elem := types.SecretElem(t)
	if elem == nil {
		return
	}
	c.crossingFixf(prm.Type.Pos(), c.publicTypeFix(prm.Type.Pos()),
		"%s's parameter %s is %s, and %s%s: declare it %s, and pass declassify(...) where %s is called",
		d.Name, prm.Name, t, crossingRule, asmReason(d), elem, d.Name)
}

// asmReason says why a function in assembly is a crossing, where it is.
func asmReason(d *ast.FuncDecl) string {
	if d.Asm == nil {
		return ""
	}
	return ", into assembly too, which the checker does not read"
}

// externResultCrossing refuses a Secret of a number as the result of an
// extern "c" function: C gives a public value, which the call classifies.
func (c *Checker) externResultCrossing(d *ast.FuncDecl, at token.Pos, t types.Type) {
	elem := types.SecretElem(t)
	if elem == nil {
		return
	}
	c.crossingFixf(at, c.publicTypeFix(at),
		"%s returns %s, and %s%s: declare it -> %s, and make it a secret where it is received, %s(...) as %s",
		d.Name, t, crossingRule, asmReason(d), elem, d.Name, t)
}

// callbackCrossing refuses a Secret of a number in a C function type,
// a parameter's or the result's.
func (c *Checker) callbackCrossing(what string, at token.Pos, t types.Type) {
	elem := types.SecretElem(t)
	if elem == nil {
		return
	}
	c.crossingFixf(at, nil,
		"%s of a C function type is %s, and %s: declare it %s, and declassify what goes to C, or classify what comes from it, where the function is called or defined",
		what, t, crossingRule, elem)
}

// exportCrossing refuses a Secret of a number as a parameter or the
// result of an @export function: C hands deox public values, and takes
// them back.
func (c *Checker) exportCrossing(d *ast.FuncDecl, sig *types.Signature) {
	for i, p := range sig.Params {
		elem := types.SecretElem(p.Type)
		if elem == nil || i >= len(d.Params) {
			continue
		}
		c.crossingFixf(d.Params[i].Type.Pos(), nil,
			"@export: parameter %s of %s is %s, and %s: declare it %s, and make it a secret in the body, %s as %s",
			p.Name, d.Name, p.Type, crossingRule, elem, p.Name, p.Type)
	}
	if sig.Result != nil && d.Result != nil {
		if elem := types.SecretElem(sig.Result); elem != nil {
			c.crossingFixf(d.Result.Pos(), nil,
				"@export: %s returns %s, and %s: declare it -> %s, and return declassify(...)",
				d.Name, sig.Result, crossingRule, elem)
		}
	}
}

// exportValueCrossing refuses an exported value that holds a secret,
// whatever its shape: C reads and writes it at any time, where nothing
// marks a crossing.
func (c *Checker) exportValueCrossing(a *ast.Attr, name string, t types.Type) {
	if !types.StoresSecret(t) {
		return
	}
	c.chapterf(chapterSecrets, a.At,
		"@export: %s is %s, which holds a secret, and C reads and writes an exported value at any time: %s, so keep the secret in deox and export a public value",
		name, t, crossingRule)
}

// callCrossing refuses, at a call that hands its arguments to C, a
// secret given for a parameter declared a Secret of a number, which its
// declaration is refused for: the edit declassifies it here, so that a
// run of deox fix leaves the call and the declaration in agreement. And
// a call whose result is declared a Secret of a number is made a secret
// where it is received.
func (c *Checker) callCrossing(fn *types.Func, sig *types.Signature, name string, e *ast.CallExpr, bound []ast.Expr, ops []*operand) {
	if !c.cSide(fn, sig) {
		return
	}
	for i, p := range sig.Params {
		if i >= len(bound) || i >= len(ops) || bound[i] == nil || ops[i] == nil || types.SecretElem(p.Type) == nil || !types.HoldsSecret(ops[i].typ) || literalArg(bound[i]) {
			continue
		}
		c.crossingFixf(bound[i].Pos(), c.declassifyFix(bound[i]),
			"%s goes to C in this call of %s: pass declassify(%s), and declare parameter %s %s; %s",
			exprString(bound[i]), name, exprString(bound[i]), p.Name, types.SecretElem(p.Type), crossingRule)
	}
	if elem := types.SecretElem(sig.Result); elem != nil {
		var fix *token.Fix
		if end := c.exprEnd(e); end > 0 {
			start := e.Fun.Pos().Offset
			fix = &token.Fix{Title: "Make it a secret here", Edits: []token.Edit{
				{File: c.file, Off: start, End: start, New: "("},
				{File: c.file, Off: end, End: end, New: fmt.Sprintf(" as %s)", sig.Result)},
			}}
		}
		c.crossingFixf(e.Pos(), fix,
			"the result of %s comes from C: receive it as (%s(...) as %s), and declare %s -> %s; %s",
			name, name, sig.Result, name, elem, crossingRule)
	}
}

// variadicCrossing refuses a secret in the variadic part of a C call,
// which has no declaration to refuse: a Secret of a number is
// declassified there, and anything else holding one is not passed.
func (c *Checker) variadicCrossing(x ast.Expr, t types.Type, name string) {
	if !types.HoldsSecret(t) {
		return
	}
	if types.IsSecret(t) {
		c.crossingFixf(x.Pos(), c.declassifyFix(x),
			"%s is %s, in the variadic part of %s, and %s: pass declassify(%s)",
			exprString(x), t, name, crossingRule, exprString(x))
		return
	}
	c.chapterf(chapterSecrets, x.Pos(),
		"%s holds a secret, in the variadic part of %s, and %s: pass public values",
		exprString(x), name, crossingRule)
}

// literalArg reports whether x is a number written in the call, 3 or
// -3, which a Secret parameter makes a secret and its public
// declaration takes as it is: no secret goes to C.
func literalArg(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.BasicLit:
		return true
	case *ast.UnaryExpr:
		return literalArg(x.X)
	case *ast.ParenExpr:
		return literalArg(x.X)
	}
	return false
}

// declassifyFix wraps x in declassify(...).
func (c *Checker) declassifyFix(x ast.Expr) *token.Fix {
	end := c.exprEnd(x)
	if end <= 0 {
		return nil
	}
	start := x.Pos().Offset
	return &token.Fix{Title: "Declassify it", Edits: []token.Edit{
		{File: c.file, Off: start, End: start, New: "declassify("},
		{File: c.file, Off: end, End: end, New: ")"},
	}}
}
