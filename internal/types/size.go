package types

// The sizes of values as the backends lay them out (internal/cgen), here
// so that the checker weighs a value as they do: whether a let reads its
// value where it lies (Info.InPlace) depends on it, and deox explain says
// so only where the backends do.

// PtrThreshold is the size, in bytes, above which the backends pass or
// read a value by its address rather than by a copy (cgen's ptrThreshold).
const PtrThreshold = 32

// SizeAtLeast is the size a value of type t takes in the generated code,
// at least: what the backends weigh against PtrThreshold to read a value
// where it lies rather than copy it (cgen's byPtr, a let in place,
// Info.InPlace).
func SizeAtLeast(t Type) int64 {
	n, _ := SizeAlign(t, 0)
	return n
}

// SizeAlign is SizeAtLeast's size and the alignment, depth levels into
// a type being sized.
func SizeAlign(t Type, depth int) (size, align int64) {
	return sizeAlignIn(t, depth, nil)
}

// sizeAlignIn is sizeAlign within the named types being sized,
// outermost first: a value type may contain itself (an enum Expr with a
// case Add(Expr, Expr)), and a type met again inside itself is not
// sized again. Without it the walk visited every path to the depth
// limit: two cases of two such fields each made four billion of them,
// and the compiler did not return.
func sizeAlignIn(t Type, depth int, within []*Named) (size, align int64) {
	if t == nil || depth > 32 {
		return 0, 1
	}
	switch u := t.(type) {
	case *Named:
		for _, w := range within {
			if w == u {
				// A value that contains itself is past the threshold,
				// as the walk to the depth limit found it to be.
				return PtrThreshold + 8, 8
			}
		}
		within = append(within[:len(within):len(within)], u)
		if u.Obj != nil {
			switch u.Obj.Name() {
			case "List":
				return 24, 8
			}
		}
		if len(u.Args) == 1 {
			if isCountedHandle(u.Args[0]) && u.Obj != nil && u.Obj.Name() == "Option" {
				return 8, 8 // the niche: a null handle is None
			}
		}
		return sizeAlignIn(u.Underlying(), depth+1, within)
	case *Basic:
		switch u.Kind {
		case Bool, I8, U8:
			return 1, 1
		case I16, U16, F16, BF16:
			return 2, 2
		case I32, U32, F32, Rune:
			return 4, 4
		case I128, U128:
			return 16, 16
		case String, Bytes:
			return 24, 8
		}
		return 8, 8
	case *Ptr, *Ref, *Chan:
		return 8, 8
	case *Signature:
		if u.Extern != "" {
			return 8, 8
		}
		return 24, 8
	case *Slice:
		return 16, 8
	case *Interface:
		return 16, 8
	case *Array:
		s, a := sizeAlignIn(u.Elem, depth+1, within)
		return s * u.Len, a
	case *Tuple:
		return recordSize(u.Elems, depth, within)
	case *Struct:
		ts := make([]Type, len(u.Fields))
		for i, f := range u.Fields {
			ts[i] = f.Type
		}
		return recordSize(ts, depth, within)
	case *Enum:
		var most, align int64 = 0, 4
		for _, v := range u.Variants {
			ts := make([]Type, len(v.Fields))
			for i, f := range v.Fields {
				ts[i] = f.Type
			}
			s, a := recordSize(ts, depth, within)
			if s > most {
				most = s
			}
			if a > align {
				align = a
			}
		}
		if most == 0 {
			return 4, 4
		}
		return (4+align-1)/align*align + most, align
	case *Opaque:
		return 24, 8
	}
	return 0, 1
}

func recordSize(ts []Type, depth int, within []*Named) (size, align int64) {
	align = 1
	for _, t := range ts {
		s, a := sizeAlignIn(t, depth+1, within)
		if a < 1 {
			a = 1
		}
		size = (size + a - 1) / a * a
		size += s
		if a > align {
			align = a
		}
	}
	return (size + align - 1) / align * align, align
}

// isCountedHandle reports whether t is a handle whose Option is one
// word, null for None.
func isCountedHandle(t Type) bool {
	switch t.(type) {
	case *Ref, *Chan:
		return true
	}
	return false
}
