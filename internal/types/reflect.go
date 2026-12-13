package types

import "strings"

// Compile-time reflection (docs/reflection.md): the bound fields[B] and
// the handle a `for f in fields[T]` loop binds.

// FieldsBound is the bound fields[A | B + C ...] on a type parameter:
// the type is a struct, and the type of each of its fields that Pkg can
// name meets one of the alternatives, all of that alternative's
// requirements. A requirement is a type, which the field's type is, or
// an interface or a marker, which it satisfies.
type FieldsBound struct {
	Alts [][]Type
	Pkg  *Package // where the bound is written: whose fields it sees
	// Enum is variants[...]: the type is an enum, and the fields that
	// meet the alternatives are its variants' payloads.
	Enum bool
}

func (b *FieldsBound) String() string {
	if b.Enum {
		return "variants[" + AltsString(b.Alts) + "]"
	}
	return "fields[" + AltsString(b.Alts) + "]"
}

// AltsString writes alternatives as a bound writes them: A | B + C.
func AltsString(alts [][]Type) string {
	var parts []string
	for _, alt := range alts {
		var reqs []string
		for _, r := range alt {
			reqs = append(reqs, r.String())
		}
		parts = append(parts, strings.Join(reqs, " + "))
	}
	return strings.Join(parts, " | ")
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
// Of, whose type is Elem: the type the bound allows when it allows one,
// else a type parameter of its own, bounded by what every alternative
// gives. It is never a value: f is used through f.name, f.index and
// f.get(v), and code generation unrolls the loop, binding Elem to each
// field's type in turn.
type FieldHandle struct {
	Of   *TypeParam
	Elem Type
	// Variant is the handle v of `for p in fields[v]`, a loop over the
	// payload of a variant of the enum Of; nil for a struct's fields.
	Variant *Var
}

func (h *FieldHandle) String() string {
	if h.Variant != nil {
		return "a field of " + h.Variant.Name()
	}
	return "a field of " + h.Of.Name
}

// VariantHandle is the type of v in `for v in variants[T]`: one variant
// of the enum Of. Like a field handle it is never a value: v.name,
// v.index, v.is(x), fields[v] and v{ ... } are unrolled per variant.
type VariantHandle struct {
	Of *TypeParam
}

func (h *VariantHandle) String() string { return "a variant of " + h.Of.Name }

// PayloadFields returns a variant's fields, each named: as declared, or
// _0, _1 for a payload written by position.
func PayloadFields(v *Variant) []*Field {
	out := make([]*Field, len(v.Fields))
	for i, f := range v.Fields {
		if f.Name == "" {
			cp := *f
			cp.Name = "_" + itoa(i)
			f = &cp
		}
		out[i] = f
	}
	return out
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

// EnumVariants returns the variants of an enum type, or ok false.
func EnumVariants(t Type) (vs []*Variant, ok bool) {
	n, isNamed := t.(*Named)
	if !isNamed {
		return nil, false
	}
	en, isEnum := n.Underlying().(*Enum)
	if !isEnum {
		return nil, false
	}
	return en.Variants, true
}

// IsRequirement reports whether t is an interface or a marker, which a
// type satisfies, rather than a type, which a type is.
func IsRequirement(t Type) bool {
	n, ok := t.(*Named)
	if !ok {
		return false
	}
	_, ok = n.Underlying().(*Interface)
	return ok
}

// Satisfies reports whether t meets req: is it, when req is a type;
// has its property or its methods, by name, when req is a marker or an
// interface. The checker has checked the signatures already, where the
// bound is satisfied; code generation and deox expand pick the arm of a
// match type with this, and need no more.
func Satisfies(t, req Type) bool {
	if p, ok := req.(*Pattern); ok {
		return MatchPattern(t, p, nil)
	}
	if !IsRequirement(req) {
		return Identical(t, req)
	}
	n := req.(*Named)
	it := n.Underlying().(*Interface)
	switch it.Marker {
	case "":
	case "copyable":
		return IsCopyable(t)
	case "shareable":
		return IsShareable(t)
	case "trivial":
		return IsTrivial(t)
	case "equatable":
		return IsEquatable(t)
	case "hashable":
		return IsHashable(t)
	case "ordered":
		return IsOrdered(t)
	case "numeric":
		return IsNumeric(t)
	case "floating":
		return IsFloatMarker(t)
	case "formattable":
		return formattable(t)
	default:
		return false
	}
	if tn, ok := t.(*Named); ok && tn.Origin() == n.Origin() {
		return true
	}
	if tp, ok := t.(*TypeParam); ok {
		for _, b := range tp.InterfaceBounds() {
			if b.Origin() == n.Origin() {
				return true
			}
		}
		return false
	}
	tn, ok := t.(*Named)
	if !ok {
		return len(it.Methods) == 0 && len(it.Statics) == 0
	}
	for _, m := range it.Methods {
		if tn.Method(m.Name) == nil {
			return false
		}
	}
	for _, m := range it.Statics {
		if tn.AssocFunc(m.Name) == nil {
			return false
		}
	}
	return true
}

// SatisfiesAll reports whether t meets every requirement of alt.
func SatisfiesAll(t Type, alt []Type) bool {
	for _, r := range alt {
		if !Satisfies(t, r) {
			return false
		}
	}
	return true
}

// formattable is what an f-string interpolates: the built-in types but
// bytes, and a type with format() or message().
func formattable(t Type) bool {
	switch x := t.(type) {
	case *Basic:
		return x.Kind != Never && x.Kind != Bytes
	case *Ref:
		return formattable(x.Elem)
	case *TypeParam:
		for _, b := range x.InterfaceBounds() {
			if it, ok := b.Underlying().(*Interface); ok && (it.Marker == "formattable" || MarkerImplies(it.Marker, "numeric")) {
				return true
			}
		}
		return false
	case *Named:
		if x.Method("format") != nil || x.Method("message") != nil {
			return true
		}
		if b, ok := x.Underlying().(*Basic); ok {
			return formattable(b)
		}
	}
	return false
}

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

// Pattern is a generic type some of whose arguments are parameters with
// bounds, written List[E: Codec]: it is met by any List whose element
// meets Codec, and names that element E. It is an alternative of a
// fields[...] bound or the type of an arm of a match type.
type Pattern struct {
	Of   *Named // the generic type, uninstantiated
	Args []Type // a type, or a *TypeParam with its bounds
}

func (p *Pattern) String() string {
	var parts []string
	for _, a := range p.Args {
		if tp, ok := a.(*TypeParam); ok {
			var bs []string
			for _, b := range tp.Bounds {
				bs = append(bs, b.String())
			}
			parts = append(parts, tp.Name+": "+strings.Join(bs, " + "))
			continue
		}
		parts = append(parts, a.String())
	}
	return p.Of.Obj.Name() + "[" + strings.Join(parts, ", ") + "]"
}

// Instance is the type a field that meets the pattern has where the
// pattern is the only alternative: the generic type applied to the
// pattern's arguments, its parameters standing for the elements.
func (p *Pattern) Instance() *Named { return p.Of.Instantiate(p.Args) }

// MatchPattern reports whether t meets p: an instance of p's type each
// of whose arguments is the pattern's, or meets its bounds. binds, when
// not nil, receives the elements the parameters stand for.
func MatchPattern(t Type, p *Pattern, binds map[*TypeParam]Type) bool {
	n, ok := t.(*Named)
	if !ok || n.Origin() != p.Of.Origin() || len(n.Args) != len(p.Args) {
		return false
	}
	for i, a := range p.Args {
		if tp, ok := a.(*TypeParam); ok {
			if !SatisfiesAll(n.Args[i], tp.Bounds) {
				return false
			}
			if binds != nil {
				binds[tp] = n.Args[i]
			}
			continue
		}
		if !Identical(n.Args[i], a) {
			return false
		}
	}
	return true
}
