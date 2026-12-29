package types

import (
	"fmt"
	"strings"
)

// The memory layout of a type as the C compiler lays out the C
// definition the backends write for it (SPEC §9): sizes, alignments and
// field offsets, for a target's pointer width: 64 bits, or wasm32's 32
// (docs/targets.md, step 6). size and offset are 64 bits on every
// target. The checker reads it to hold @size(n) and @offset(n) to the truth
// (docs/layout.md), and the LLVM backend to lay out its IR, which the
// C unit beside it checks with _Static_assert.

// FieldLayout is one field of a laid-out record: its name as the C
// struct names it, its offset in bytes, and its type.
type FieldLayout struct {
	Name string
	Off  int64
	Type Type
	// Boxed marks a field kept in a counted cell of its own (BoxedField,
	// #608 step 9f): a pointer at Off, to { dx_hdr; Type }.
	Boxed bool
}

// Layout is the layout of one type.
type Layout struct {
	Size, Align int64
	Fields      []FieldLayout // structs, tuples, builtin records
	Elem        *Layout       // arrays
	ElemT       Type
	N           int64
	UnionOff    int64                    // enums with payloads: where the payload union starts
	Variants    map[string][]FieldLayout // enum variant fields, by variant name
	VariantSize map[string]int64         // the size of each variant's struct of fields
	UnionSize   int64                    // the payload union's size: the largest variant's
}

// RoundUp rounds n up to a multiple of the alignment a.
func RoundUp(n, a int64) int64 { return (n + a - 1) / a * a }

// OptionOf is t, or, for a named type over another named type (type
// Back = Option[shared T]), the type its chain of names ends at: the
// Option, the Result or the struct it names. A named type over an
// Option is that Option, laid out and passed as it is (SPEC §3.3), so
// the niche form is decided on it (#2185).
func OptionOf(t Type) Type {
	for {
		n, ok := t.(*Named)
		if !ok {
			return t
		}
		u, ok := n.Underlying().(*Named)
		if !ok {
			return t
		}
		t = u
	}
}

// IsNiche reports whether an Option of t is represented as t itself,
// with null for None: a handle, a channel or an arena pointer, none of
// which is ever null when there.
func IsNiche(t Type) bool {
	n, ok := OptionOf(t).(*Named)
	if !ok || n.Obj == nil || n.Obj.Name() != "Option" || n.Obj.Pkg == nil || n.Obj.Pkg.Name != "prelude" || len(n.Args) != 1 {
		return false
	}
	switch n.Args[0].(type) {
	case *Ref, *Chan:
		return true
	case *Ptr:
		return ArenaPtr(n.Args[0]) != nil
	}
	return IsRecordNiche(n.Args[0])
}

// IsRecordNiche reports whether t is a handle that is a struct of one
// pointer, never null while it is held, whose Option uses that pointer's
// null for None (#1687): std/sync's Frozen, Mutex, AtomicInt and
// WaitGroup, whose copy and drop go through the pointer unchecked. A
// scope's Node is not: it may be null. The package is checked as well
// as the name: a @builtin or @mmio struct of a program's own is an
// Opaque under its own name too.
func IsRecordNiche(t Type) bool {
	n, ok := t.(*Named)
	if !ok || n.Obj == nil || n.Obj.Pkg == nil || n.Obj.Pkg.Path != "sync" {
		return false
	}
	o, ok := n.Underlying().(*Opaque)
	if !ok {
		return false
	}
	switch o.Name {
	case "Frozen", "Mutex", "AtomicInt", "WaitGroup":
		return true
	}
	return false
}

// IsScalar reports whether values of t travel in registers: numbers,
// bools, runes, raw pointers, handles and C function pointers.
// Everything else is memory.
func IsScalar(t Type) bool {
	if IsNiche(t) {
		return true
	}
	// Through a name: a named handle type (type R = shared T) is a
	// handle, as a named number is a number (#2147: the LLVM backend
	// had no layout for one, and panicked).
	u := Underlying(t)
	switch x := u.(type) {
	case *Ptr, *Chan, *Ref:
		return true
	case *Signature:
		return x.Extern != ""
	}
	b, ok := u.(*Basic)
	if !ok {
		return false
	}
	switch b.Kind {
	case String, Bytes, Never, Invalid:
		return false
	}
	return true
}

// scalarSize is the size, which is also the alignment, of a scalar: a
// pointer, a handle, a channel and a C function pointer are the
// target's pointer width.
func (l *layouter) scalarSize(t Type) int64 {
	if IsNiche(t) {
		return l.ptr
	}
	switch Underlying(t).(type) {
	case *Ptr, *Chan, *Ref, *Signature:
		return l.ptr
	}
	b := Underlying(t).(*Basic)
	if b.IsUntyped() {
		return l.scalarSize(Default(b))
	}
	switch b.Kind {
	case Bool, I8, U8:
		return 1
	case I16, U16, F16, BF16:
		return 2
	case I32, U32, Rune, F32:
		return 4
	case I128, U128:
		return 16
	}
	return 8
}

// LayoutOf computes the layout of t. It fails for a type the backends
// do not lay out, and for one that holds itself by value.
// It is the 64-bit targets' layout.
func LayoutOf(t Type) (*Layout, error) { return LayoutFor(t, 64) }

// LayoutFor is LayoutOf for a target whose pointers are ptrBits wide,
// as target.PointerBits says.
func LayoutFor(t Type, ptrBits int) (*Layout, error) { return LayoutForABI(t, ptrBits, 0) }

// LayoutForABI is LayoutFor where a scalar is aligned to no more than
// maxAlign bytes inside a struct, as target.MaxScalarAlign says (4 on
// i386, for the 8-byte numbers); 0 is a scalar's own size.
func LayoutForABI(t Type, ptrBits int, maxAlign int64) (*Layout, error) {
	if ptrBits == 0 {
		ptrBits = 64
	}
	l := &layouter{done: map[Type]*Layout{}, ptr: int64(ptrBits / 8), maxAlign: maxAlign}
	return l.of(t)
}

type layouter struct {
	done     map[Type]*Layout // by type; a nil value marks one being laid out
	ptr      int64            // a pointer's size in bytes
	maxAlign int64            // the most a scalar is aligned to, or 0
}

func (l *layouter) of(t Type) (*Layout, error) {
	if IsScalar(t) {
		s := l.scalarSize(t)
		a := s
		if l.maxAlign > 0 && s == 8 && a > l.maxAlign {
			// The 8-byte numbers and handles; i128 is the runtime's
			// struct aligned to 16, as __int128 is elsewhere.
			a = l.maxAlign
		}
		return &Layout{Size: s, Align: a}, nil
	}
	if n, ok := t.(*Named); ok {
		// Instances of a generic type are shared, so the pointer is a
		// key; a struct reached again while it is laid out holds
		// itself by value.
		if lo, seen := l.done[n]; seen {
			if lo == nil {
				return nil, fmt.Errorf("%s holds itself by value", t)
			}
			return lo, nil
		}
		l.done[n] = nil
	}
	lo := &Layout{}
	if err := l.fill(t, lo); err != nil {
		return nil, err
	}
	if n, ok := t.(*Named); ok {
		l.done[n] = lo
	}
	return lo, nil
}

type nf struct {
	name string
	t    Type
}

// record lays out fields one after another, each at its alignment, as
// C lays out a struct.
func (l *layouter) record(lo *Layout, fields []nf) error {
	return l.recordBoxed(lo, fields, nil)
}

// recordBoxed is record, where boxed[i] marks field i as kept in a
// counted cell (BoxedField).
func (l *layouter) recordBoxed(lo *Layout, fields []nf, boxed []bool) error {
	var off, align int64 = 0, 1
	for i, f := range fields {
		b := boxed != nil && boxed[i]
		fl, err := l.fieldOf(f.t, b)
		if err != nil {
			return err
		}
		off = RoundUp(off, fl.Align)
		lo.Fields = append(lo.Fields, FieldLayout{Name: f.name, Off: off, Type: f.t, Boxed: b})
		off += fl.Size
		if fl.Align > align {
			align = fl.Align
		}
	}
	if len(fields) == 0 {
		off, align = 1, 1
	}
	lo.Size, lo.Align = RoundUp(off, align), align
	return nil
}

// fieldOf is a field's layout: a pointer for a boxed one, whose type is
// not laid out here, since it may be the type being laid out.
func (l *layouter) fieldOf(t Type, boxed bool) (*Layout, error) {
	if boxed {
		return &Layout{Size: l.ptr, Align: l.ptr}, nil
	}
	return l.of(t)
}

func (l *layouter) fill(t Type, lo *Layout) error {
	sizeT := Typ[Size]
	ptrT := &Ptr{Elem: Typ[U8]}
	switch x := t.(type) {
	case *Basic:
		switch x.Kind {
		case String, Bytes:
			return l.record(lo, []nf{{"buf", ptrT}, {"off", sizeT}, {"len", sizeT}})
		}
		return fmt.Errorf("no layout for %s", t)
	case *Tuple:
		var fs []nf
		for i, e := range x.Elems {
			fs = append(fs, nf{fmt.Sprintf("_%d", i), e})
		}
		return l.record(lo, fs)
	case *Array:
		el, err := l.of(x.Elem)
		if err != nil {
			return err
		}
		lo.Elem, lo.ElemT, lo.N = el, x.Elem, int64(x.Len)
		lo.Size, lo.Align = el.Size*int64(x.Len), el.Align
		return nil
	case *Slice:
		return l.record(lo, []nf{{"ptr", ptrT}, {"len", sizeT}})
	case *Signature:
		return l.record(lo, []nf{{"env", ptrT}, {"fn", ptrT}, {"desc", ptrT}})
	case *Named:
		switch u := x.Underlying().(type) {
		case *Struct:
			var fs []nf
			var boxed []bool
			for _, f := range u.Fields {
				fs = append(fs, nf{CFieldName(f.Name), f.Type})
				boxed = append(boxed, BoxedField(x, f.Type))
			}
			if err := l.recordBoxed(lo, fs, boxed); err != nil {
				return err
			}
			o := x.Origin()
			if o.Attrs["packed"] {
				// Every field at the next byte, and the struct at any.
				var off int64
				for i, f := range fs {
					lo.Fields[i].Off = off
					fl, _ := l.fieldOf(f.t, boxed[i])
					off += fl.Size
				}
				if len(fs) == 0 {
					off = 1
				}
				lo.Size, lo.Align = off, 1
			}
			if a := o.Align; a > lo.Align {
				lo.Align = a
				lo.Size = RoundUp(lo.Size, a)
			}
			return nil
		case *Enum:
			var maxSize, maxAlign int64 = 0, 1
			lo.Variants = map[string][]FieldLayout{}
			lo.VariantSize = map[string]int64{}
			for _, v := range u.Variants {
				if len(v.Fields) == 0 {
					continue
				}
				var off, align int64 = 0, 1
				var fields []FieldLayout
				for i, f := range v.Fields {
					boxed := BoxedField(x, f.Type)
					fl, err := l.fieldOf(f.Type, boxed)
					if err != nil {
						return err
					}
					off = RoundUp(off, fl.Align)
					name := CFieldName(f.Name)
					if f.Name == "" {
						name = fmt.Sprintf("_%d", i)
					}
					fields = append(fields, FieldLayout{Name: name, Off: off, Type: f.Type, Boxed: boxed})
					off += fl.Size
					if fl.Align > align {
						align = fl.Align
					}
				}
				size := RoundUp(off, align)
				lo.Variants[v.Name] = fields
				lo.VariantSize[v.Name] = size
				if size > maxSize {
					maxSize = size
				}
				if align > maxAlign {
					maxAlign = align
				}
			}
			if maxAlign < 4 {
				maxAlign = 4
			}
			if len(lo.Variants) == 0 {
				lo.Size, lo.Align = 4, 4
			} else {
				lo.UnionOff = RoundUp(4, maxAlign)
				lo.UnionSize = RoundUp(maxSize, maxAlign)
				lo.Size, lo.Align = RoundUp(lo.UnionOff+maxSize, maxAlign), maxAlign
			}
			return nil
		case *Interface:
			return l.record(lo, []nf{{"box", ptrT}, {"vt", ptrT}})
		case *Opaque:
			switch x.Obj.Name() {
			case "List":
				return l.record(lo, []nf{{"items", ptrT}, {"len", sizeT}, {"cap", sizeT}})
			case "Map":
				return l.record(lo, []nf{{"ents", ptrT}, {"used", ptrT}, {"len", sizeT}, {"cap", sizeT}})
			case "File", "Listener", "Conn", "Udp":
				return l.record(lo, []nf{{"fd", Typ[I32]}, {"stop", ptrT}})
			case "Fields":
				return l.record(lo, []nf{{"s", Typ[String]}, {"pos", sizeT}})
			case "Child":
				i32 := Typ[I32]
				return l.record(lo, []nf{{"pid", i32}, {"in_fd", i32}, {"out_fd", i32}, {"err_fd", i32}})
			case "cstring":
				return l.record(lo, []nf{{"p", ptrT}})
			case "Mutex", "AtomicInt", "WaitGroup", "Node", "Frozen":
				return l.record(lo, []nf{{"p", ptrT}})
			case "Simd", "Mask":
				// N lanes, aligned as one lane is, under either lowering
				// (docs/simd.md): the vector type is declared aligned(lane),
				// and the portable one is an array.
				lane, n, ok := SimdShape(x)
				if !ok {
					return fmt.Errorf("%s has no concrete lanes", t)
				}
				ls := LaneBits(lane) / 8
				lo.Size, lo.Align = ls*n, ls
				lo.Fields = []FieldLayout{{Name: "a", Off: 0, Type: &Array{Len: n, Elem: lane}}}
				return nil
			}
			return fmt.Errorf("the backends do not lay out %s yet", t)
		case *Basic, *Tuple, *Array, *Signature, *Named:
			// A named type over another has that type's layout.
			inner, err := l.of(u)
			if err != nil {
				return err
			}
			*lo = *inner
			return nil
		}
	}
	return fmt.Errorf("no layout for %s", t)
}

// CFieldName is the member of the C struct that holds a field: the
// backends prefix every field, so that no name clashes with C's.
func CFieldName(name string) string {
	if name == "" {
		return ""
	}
	return "m_" + CIdent(name)
}

// CIdent spells a name as a C identifier: every character that is not
// a letter, a digit or an underscore becomes an underscore.
func CIdent(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			sb.WriteRune(r)
		default:
			sb.WriteByte('_')
		}
	}
	return sb.String()
}
