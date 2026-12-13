package types

// Portable vectors (docs/simd.md): the prelude's Simd[T, N] is N lanes
// of the number T, and Mask[T, N] one bool per lane, held in lanes of
// T's width. Both are builtin types the backends lower to vectors of
// the C compiler's, or to arrays where it has none.

// IsSimd reports whether t is an instance of the prelude's Simd.
func IsSimd(t Type) bool { return isPreludeOpaque(t, "Simd") }

// IsMask reports whether t is an instance of the prelude's Mask.
func IsMask(t Type) bool { return isPreludeOpaque(t, "Mask") }

func isPreludeOpaque(t Type, name string) bool {
	n, ok := t.(*Named)
	if !ok || n.Obj == nil || n.Obj.Name() != name || n.Obj.Pkg == nil || n.Obj.Pkg.Name != "prelude" {
		return false
	}
	_, ok = n.Underlying().(*Opaque)
	return ok
}

// SimdShape is the lane type and the number of lanes of a Simd or a
// Mask whose arguments are concrete. Secret lanes, Simd[Secret[u32], 4],
// have the shape of the lanes they wrap: a secret has its number's
// representation (docs/secrets.md).
func SimdShape(t Type) (lane *Basic, n int64, ok bool) {
	nt, isNamed := t.(*Named)
	if !isNamed || len(nt.Args) != 2 {
		return nil, 0, false
	}
	arg := nt.Args[0]
	if e := SecretElem(arg); e != nil {
		arg = e
	}
	lane, ok = arg.(*Basic)
	cv, isConst := nt.Args[1].(*ConstValue)
	if !ok || !isConst {
		return nil, 0, false
	}
	return lane, cv.Val, true
}

// IsLaneType reports whether b may be a lane: a fixed-width integer of
// 8 to 64 bits or a float. int, uint, size and offset mean an ordinary
// number, not a width a register is cut into, and no target has lanes
// of 128 bits.
func IsLaneType(b *Basic) bool {
	switch b.Kind {
	case I8, I16, I32, I64, U8, U16, U32, U64, F16, BF16, F32, F64:
		return len(b.Unit) == 0
	}
	return false
}

// LaneBits is the width of a lane type in bits.
func LaneBits(b *Basic) int64 {
	switch b.Kind {
	case I8, U8:
		return 8
	case I16, U16, F16, BF16:
		return 16
	case I32, U32, F32:
		return 32
	}
	return 64
}

// MaskLane is the signed integer of a lane type's width, which a
// Mask's lanes are held in: all ones for true, zero for false.
func MaskLane(b *Basic) *Basic {
	switch LaneBits(b) {
	case 8:
		return Typ[I8]
	case 16:
		return Typ[I16]
	case 32:
		return Typ[I32]
	}
	return Typ[I64]
}

// SecretLanes reports whether t is a Simd or a Mask of secret lanes,
// Simd[Secret[u32], 4].
func SecretLanes(t Type) bool {
	if !IsSimd(t) && !IsMask(t) {
		return false
	}
	return IsSecret(t.(*Named).Args[0])
}

// LaneType is the lane of a Simd or a Mask as written, Secret[u32] for
// Simd[Secret[u32], 4], or nil for another type.
func LaneType(t Type) Type {
	if !IsSimd(t) && !IsMask(t) {
		return nil
	}
	n := t.(*Named)
	if len(n.Args) != 2 {
		return nil
	}
	return n.Args[0]
}

// PublicLanes is t with the secrecy of its lanes taken off, when t is
// a Simd or a Mask of secret lanes, and t otherwise: what the backends
// compile, since the two have one representation.
func PublicLanes(t Type) Type {
	if !SecretLanes(t) {
		return t
	}
	n := t.(*Named)
	return n.Origin().Instantiate([]Type{SecretElem(n.Args[0]), n.Args[1]})
}
