package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Names live in one namespace: a function, a variable and a type of
// one name in one scope cannot coexist, and an inner declaration hides
// an outer one. Where the grammar asks for a type, though, only a type
// can stand, so a name written there means the nearest type of that
// name, whatever value hides it elsewhere: `fn u64() -> u64` returns a
// u64. In an expression the nearest declaration wins as everywhere,
// and an error that comes of it says what was hidden.

// typeNamed finds what name means where a type is written: the nearest
// type of that name. hidden is the nearest declaration of the name when
// no type has it.
func typeNamed(scope *types.Scope, name string) (found, hidden types.Object) {
	for s := scope; s != nil; s = s.Parent {
		obj := s.LookupLocal(name)
		if obj == nil {
			continue
		}
		if _, ok := obj.(*types.TypeName); ok {
			return obj, nil
		}
		if hidden == nil {
			hidden = obj
		}
	}
	return nil, hidden
}

// hiddenBy returns, for a bare name e, what it means here and the
// function or the type of the same name that this declaration hides,
// or nil.
func (c *Checker) hiddenBy(e ast.Expr) (here, hidden types.Object) {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	id, ok := e.(*ast.Ident)
	if !ok || c.fn == nil {
		return nil, nil
	}
	for s := c.fn.scope; s != nil; s = s.Parent {
		obj := s.LookupLocal(id.Name)
		if obj == nil {
			continue
		}
		if here == nil {
			here = obj
			continue
		}
		switch obj.(type) {
		case *types.Func, *types.TypeName:
			return here, obj
		}
	}
	return here, nil
}

// declaredAt says where a function or a type was declared, for an
// error about another line: the file as well when it is not this one.
func (c *Checker) declaredAt(obj types.Object) string {
	pos := obj.Pos()
	if pos.Line == 0 {
		return "built in"
	}
	if f, ok := obj.(*types.Func); ok {
		for _, p := range c.pkgs {
			for _, fd := range p.funcs {
				if fd.obj == f && fd.file != c.file {
					return fmt.Sprintf("declared at %s:%d:%d", fd.file, pos.Line, pos.Col)
				}
			}
		}
	}
	return fmt.Sprintf("declared at line %d:%d", pos.Line, pos.Col)
}

// kindOf names what an object is, in an error.
func kindOf(obj types.Object) string {
	switch obj.(type) {
	case *types.Func:
		return "function"
	case *types.TypeName:
		return "type"
	case *types.Var:
		return "variable"
	case *types.UnitSym:
		return "unit"
	}
	return "name"
}

// hidesNote explains a call that failed because the name called is not
// what the writer meant: a local variable in the way of a function, or
// a function in the way of a type's conversion. It is "" when nothing
// is hidden.
func (c *Checker) hidesNote(e ast.Expr) string {
	here, hidden := c.hiddenBy(e)
	if here == nil || hidden == nil {
		return ""
	}
	name := here.Name()
	what := fmt.Sprintf("the %s %s, %s", kindOf(hidden), name, c.declaredAt(hidden))
	if _, isType := hidden.(*types.TypeName); isType {
		what = fmt.Sprintf("the type %s, whose conversion is written x as %s", name, name)
		if hidden.Pos().Line != 0 {
			what += ", " + c.declaredAt(hidden)
		}
	}
	return fmt.Sprintf("%s here is the %s %s, which hides %s; rename the %s", name, kindOf(here), c.declaredAt(here), what, kindOf(here))
}

// hidesType is hidesNote for a function called with arguments it does
// not take, when it hides a type: the call was meant as a conversion.
func (c *Checker) hidesType(e ast.Expr) string {
	if _, hidden := c.hiddenBy(e); hidden != nil {
		if _, isType := hidden.(*types.TypeName); isType {
			return ". " + c.hidesNote(e)
		}
	}
	return ""
}
