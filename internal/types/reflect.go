package types

import "strings"

// Compile-time reflection (docs/reflection.md): the bound fields[B] and
// the handle a `for f in fields[T]` loop binds.

// FieldsBound is the bound fields[B + ...] on a type parameter: the
// type is a struct, and the type of each of its fields that Pkg can
// name satisfies every one of Bounds.
type FieldsBound struct {
	Bounds []Type
	Pkg    *Package // where the bound is written: whose fields it sees
}

func (b *FieldsBound) String() string {
	var parts []string
	for _, x := range b.Bounds {
		parts = append(parts, x.String())
	}
	return "fields[" + strings.Join(parts, " + ") + "]"
}

// FieldsBound returns the parameter's fields[...] bound, or nil.
func (tp *TypeParam) FieldsBound() *FieldsBound {
	for _, b := range tp.Bounds {
		if fb, ok := b.(*FieldsBound); ok {
			return fb
		}
	}
	return nil
}

// FieldHandle is the type of f in `for f in fields[T]`: one field of
// Of, whose type is Elem, a type parameter bounded as the fields[...]
// bound says. It is never a value: f is used through f.name, f.index
// and f.get(v), and code generation unrolls the loop, binding Elem to
// each field's type in turn.
type FieldHandle struct {
	Of   *TypeParam
	Elem *TypeParam
}

func (h *FieldHandle) String() string { return "a field of " + h.Of.Name }

// VisibleFields returns the fields of a struct type that code in pkg
// can name: all of them in the struct's own package, the pub ones
// elsewhere. ok is false when t is not a struct.
func VisibleFields(t Type, pkg *Package) (fields []*Field, ok bool) {
	n, isNamed := t.(*Named)
	if !isNamed {
		return nil, false
	}
	st, isStruct := n.Underlying().(*Struct)
	if !isStruct {
		return nil, false
	}
	own := n.Obj != nil && n.Obj.Pkg == pkg
	for _, f := range st.Fields {
		if own || f.Pub {
			fields = append(fields, f)
		}
	}
	return fields, true
}
