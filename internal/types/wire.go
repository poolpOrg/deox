package types

// Wire structs (docs/layout.md): @wire(be|le) struct T { ... } has a
// byte form of its own, its fields in declaration order with no
// padding, each wider than a byte in the struct's byte order or the
// one its field says. In memory it is an ordinary struct; the byte
// form is what the derived T.get, T.read, v.put and v.push read and
// write.

// WireOrder is a byte order: none, for a struct whose every field is a
// byte wide, big-endian or little-endian.
type WireOrder int

const (
	WireNone WireOrder = iota
	WireBE
	WireLE
)

func (o WireOrder) String() string {
	switch o {
	case WireBE:
		return "be"
	case WireLE:
		return "le"
	}
	return ""
}

// WireField is one field of a @wire struct in its byte form.
type WireField struct {
	Name   string
	Type   Type
	Offset int64
	Size   int64
	// Order is the byte order of the field's words: the field's own
	// @be or @le, or the struct's. A field that is another @wire
	// struct keeps that struct's.
	Order WireOrder
}

// WireLayout is the byte form of a @wire struct.
type WireLayout struct {
	Order  WireOrder
	Fields []*WireField
	Size   int64
	// Derived are T.get, T.read, v.put and v.push, by name: builtins
	// whose bodies the backends generate.
	Derived map[string]*Func
}

// WireOf returns the byte form of a @wire struct, or nil for any other
// type.
func WireOf(t Type) *WireLayout {
	n, ok := t.(*Named)
	if !ok {
		return nil
	}
	return n.Origin().Wire
}

// WireDerived reports whether fn is one of the functions derived for a
// @wire struct, and returns that struct's layout.
func WireDerived(fn *Func) *WireLayout {
	if fn == nil || fn.Recv == nil {
		return nil
	}
	wl := fn.Recv.Origin().Wire
	if wl == nil || wl.Derived[fn.Name()] != fn {
		return nil
	}
	return wl
}

// WireSize is the size of a value of t in a byte form: what a field of
// a @wire struct of type t takes. It is 0 for a type that has none.
func WireSize(t Type) int64 {
	if wl := WireOf(t); wl != nil {
		return wl.Size
	}
	if bl := BitsOf(t); bl != nil {
		return int64(BitsBacking(bl.Backing) / 8)
	}
	switch x := Underlying(t).(type) {
	case *Basic:
		switch x.Kind {
		case U8, I8:
			return 1
		case U16, I16:
			return 2
		case U32, I32, F32:
			return 4
		case U64, I64, F64:
			return 8
		}
	case *Array:
		return int64(x.Len) * WireSize(x.Elem)
	}
	return 0
}
