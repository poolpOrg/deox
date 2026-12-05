package expand

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// ConstLiteral writes a value the compiler computed (docs/consteval.md)
// as deoxlang source of type t: the literal that `const NAME: T = ...`
// takes, so that `deox expand PATH NAME` prints what the compiler
// made of a const and deox check accepts it back. A value of a type
// without literals, a List, or a float that is not finite, is an
// error.
func ConstLiteral(t types.Type, v *checker.Value) (string, error) {
	var sb strings.Builder
	if err := writeLit(&sb, t, v, 0); err != nil {
		return "", err
	}
	return sb.String(), nil
}

func writeLit(sb *strings.Builder, t types.Type, v *checker.Value, depth int) error {
	if v == nil {
		return fmt.Errorf("a value of type %s that was not computed", t)
	}
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		return writeBasic(sb, u, v)
	case *types.Array:
		return writeList(sb, "[", "]", depth, len(v.Elems), func(i int) (types.Type, *checker.Value) { return u.Elem, v.Elems[i] })
	case *types.Tuple:
		return writeList(sb, "(", ")", depth, len(v.Elems), func(i int) (types.Type, *checker.Value) { return u.Elems[i], v.Elems[i] })
	case *types.Struct:
		sb.WriteString(typeName(t) + "{ ")
		for i, f := range u.Fields {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(f.Name + ": ")
			if i >= len(v.Elems) {
				return fmt.Errorf("a %s whose field %s was not computed", t, f.Name)
			}
			if err := writeLit(sb, f.Type, v.Elems[i], depth+1); err != nil {
				return err
			}
		}
		sb.WriteString(" }")
		return nil
	case *types.Enum:
		if v.Tag < 0 || v.Tag >= len(u.Variants) {
			return fmt.Errorf("a %s of no variant", t)
		}
		vr := u.Variants[v.Tag]
		sb.WriteString(typeName(t) + "." + vr.Name)
		if len(vr.Fields) == 0 {
			return nil
		}
		sb.WriteByte('(')
		for i, f := range vr.Fields {
			if i > 0 {
				sb.WriteString(", ")
			}
			if f.Name != "" {
				sb.WriteString(f.Name + ": ")
			}
			if err := writeLit(sb, f.Type, v.Elems[i], depth+1); err != nil {
				return err
			}
		}
		sb.WriteByte(')')
		return nil
	case *types.Ref:
		sb.WriteString("ref ")
		return writeLit(sb, u.Elem, v.Ref, depth)
	}
	return fmt.Errorf("a %s has no literal to write it as", t)
}

// typeName is how a struct or an enum is named in its own package.
func typeName(t types.Type) string {
	if n, ok := t.(*types.Named); ok && n.Obj != nil {
		name := n.Obj.Name()
		if len(n.Args) > 0 {
			var args []string
			for _, a := range n.Args {
				args = append(args, types.LongString(a))
			}
			name += "[" + strings.Join(args, ", ") + "]"
		}
		return name
	}
	return types.LongString(t)
}

// writeList writes the elements of an array or a tuple, eight a line
// when there are many.
func writeList(sb *strings.Builder, open, close string, depth, n int, at func(int) (types.Type, *checker.Value)) error {
	sb.WriteString(open)
	long := n > 8
	indent := strings.Repeat("    ", depth+1)
	for i := 0; i < n; i++ {
		switch {
		case long && i%8 == 0:
			sb.WriteString("\n" + indent)
		case i > 0:
			sb.WriteByte(' ')
		}
		t, v := at(i)
		if err := writeLit(sb, t, v, depth+1); err != nil {
			return err
		}
		if i < n-1 || long {
			sb.WriteByte(',')
		}
	}
	if long {
		sb.WriteString("\n" + strings.Repeat("    ", depth))
	}
	sb.WriteString(close)
	return nil
}

func writeBasic(sb *strings.Builder, b *types.Basic, v *checker.Value) error {
	switch {
	case b.Kind == types.Bool:
		sb.WriteString(strconv.FormatBool(v.Bits != 0))
	case b.Kind == types.String:
		sb.WriteString(quote(v.S, '"'))
	case b.Kind == types.Rune:
		sb.WriteString(quote(string(rune(v.Bits)), '\''))
	case b.Kind == types.F32 || b.Kind == types.F64:
		f := math.Float64frombits(v.Bits)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("%v has no literal; compute it with math.nan() or math.inf() where it is used", f)
		}
		bits := 64
		if b.Kind == types.F32 {
			bits = 32
		}
		s := strconv.FormatFloat(f, 'g', -1, bits)
		if !strings.ContainsAny(s, ".eE") {
			s += ".0"
		}
		sb.WriteString(s)
	case b.Kind == types.I128 || b.Kind == types.U128:
		n := new(big.Int).SetUint64(v.Hi)
		n.Lsh(n, 64).Or(n, new(big.Int).SetUint64(v.Bits))
		if b.Kind == types.I128 && v.Hi>>63 == 1 {
			n.Sub(n, new(big.Int).Lsh(big.NewInt(1), 128))
		}
		sb.WriteString(n.String())
	case b.IsUnsigned():
		sb.WriteString(strconv.FormatUint(v.Bits, 10))
	case b.IsInteger():
		sb.WriteString(strconv.FormatInt(int64(v.Bits), 10))
	default:
		return fmt.Errorf("a %s has no literal to write it as", b)
	}
	return nil
}

// quote writes s between q's, with the escapes the lexer reads: a
// string byte by byte, \xHH for what is not printable ASCII, so that
// bytes that are not UTF-8 come back as they were; a rune as \u{X}.
func quote(s string, q byte) string {
	var sb strings.Builder
	sb.WriteByte(q)
	esc := func(c byte) bool {
		switch c {
		case '\n':
			sb.WriteString(`\n`)
		case '\t':
			sb.WriteString(`\t`)
		case '\r':
			sb.WriteString(`\r`)
		case '\\':
			sb.WriteString(`\\`)
		case q:
			sb.WriteByte('\\')
			sb.WriteByte(q)
		default:
			if c >= 0x20 && c < 0x7f {
				sb.WriteByte(c)
				return true
			}
			return false
		}
		return true
	}
	if q == '"' {
		for i := 0; i < len(s); i++ {
			if !esc(s[i]) {
				fmt.Fprintf(&sb, `\x%02x`, s[i])
			}
		}
	} else {
		for _, r := range s {
			if r >= 0x80 || !esc(byte(r)) {
				fmt.Fprintf(&sb, `\u{%x}`, r)
			}
		}
	}
	sb.WriteByte(q)
	return sb.String()
}
