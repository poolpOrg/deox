package types

// Bit-field structs (docs/layout.md): @bits(uN) struct T { ... } is one
// integer, its fields bit ranges placed from the least significant bit
// up. Its underlying type is a struct of one field, the word, so every
// part of the compiler that lays out, copies, compares, hashes or
// passes a struct does so with the integer, and C's representation is
// struct { uintN_t m_bits; }, which every supported ABI passes as it
// passes the integer. The fields a program names are in Bits, and a
// read or a write of one is a shift and a mask of the word.

// BitsWord is the name of the one field a @bits struct's underlying
// struct has: the integer.
const BitsWord = "bits"

// BitField is one field of a @bits struct.
type BitField struct {
	Name string
	// Type is what a read gives: bool, a standard integer that holds
	// the width, a payload-free enum, or another @bits struct.
	Type   Type
	Offset int // from bit 0
	Width  int
	Signed bool // an iN width, read sign-extended
	Pub    bool
}

// Gap reports whether the field is `_`: bits that are kept and never
// named.
func (f *BitField) Gap() bool { return f.Name == "_" }

// BitsLayout is the layout of a @bits struct.
type BitsLayout struct {
	Backing *Basic
	Fields  []*BitField // in declaration order, the `_` ones included
}

// Field returns the named field, never a `_` one.
func (b *BitsLayout) Field(name string) *BitField {
	if name == "_" {
		return nil
	}
	for _, f := range b.Fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// BitsOf returns the layout of a @bits struct, or nil for any other
// type.
func BitsOf(t Type) *BitsLayout {
	n, ok := t.(*Named)
	if !ok {
		return nil
	}
	return n.Origin().Bits
}

// BitsBacking is the width of a backing type in bits: 8 to 128.
func BitsBacking(b *Basic) int {
	switch b.Kind {
	case U8:
		return 8
	case U16:
		return 16
	case U32:
		return 32
	case U64:
		return 64
	case U128:
		return 128
	}
	return 0
}
