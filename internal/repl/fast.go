package repl

import (
	"math"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// The fast path (docs/repl.md): an input that the compile-time
// evaluator computes is answered without a C compiler. An expression is
// shown; the values of an input of immutable lets are kept by the
// driver, and handed to the host as literals by the next input that is
// compiled. The text shown is the compiled path's, written here.

// fastSteps is the evaluator's budget for an input, about a tenth of a
// second: an input that needs more is compiled. A variable so that a
// test can spend it sooner.
var fastSteps int64 = 1_000_000

// fastValue is a value of the session that the evaluator computed and
// the host does not hold yet.
type fastValue struct {
	name string
	typ  types.Type
	val  *checker.Value
	lit  string // the value as deox writes it
}

// fast answers st, which the session check has accepted with info, when
// the evaluator computes it: its lines and true, or false to compile it.
func (s *Session) fast(st *stmt, info *checker.Info) ([]string, bool) {
	if s.noFast {
		return nil, false
	}
	locals := s.fastLocals(info)
	if st.show {
		e := shownExpr(info, st.input, s)
		if e == nil {
			return nil, false
		}
		t := info.Types[e]
		if !fastType(t, false) {
			return nil, false
		}
		v, err := checker.EvalExpr(info, e, locals, fastSteps)
		if err != nil || hasNaN(t, v) {
			return nil, false
		}
		s.fastHits++
		return []string{t.String() + " = " + shownText(t, v, 0)}, true
	}
	var lets []*ast.LetStmt
	ok := true
	walkInput(info, s, st.input, func(x ast.Stmt) {
		l, isLet := x.(*ast.LetStmt)
		if !isLet || l.Mutable || l.Value == nil {
			ok = false
			return
		}
		lets = append(lets, l)
	})
	if !ok || len(lets) == 0 || len(lets) != len(st.names) {
		return nil, false
	}
	var vals []fastValue
	seen := map[string]bool{}
	for _, l := range lets {
		b, isBind := l.Pattern.(*ast.BindPat)
		if !isBind || b.Name == "_" || seen[b.Name] {
			return nil, false
		}
		seen[b.Name] = true
		v := info.Defs[b]
		if v == nil || v.Mutable || !fastType(v.Type, true) {
			return nil, false
		}
		x, err := checker.EvalExpr(info, l.Value, locals, fastSteps)
		if err != nil {
			return nil, false
		}
		lit, ok := literal(v.Type, x)
		if !ok {
			return nil, false
		}
		locals[v] = x
		vals = append(vals, fastValue{name: b.Name, typ: v.Type, val: x, lit: lit})
	}
	st.fast = vals
	r := s.run
	for _, fv := range vals {
		// The value it hides stays in its slot, gone: the host's frame
		// holds it, and the next input reads that frame by position
		// (#2253).
		for i := range r.live {
			if r.live[i].name == fv.name && !r.live[i].gone {
				r.live[i].gone = true
			}
		}
		for i := range r.consts {
			if r.consts[i].name == fv.name {
				r.consts = append(r.consts[:i], r.consts[i+1:]...)
				break
			}
		}
		r.consts = append(r.consts, fv)
	}
	s.fastHits++
	var lines []string
	for _, fv := range vals {
		lines = append(lines, fv.name+": "+fv.typ.String()+" = "+shownText(fv.typ, fv.val, 0))
	}
	return lines, true
}

// fastLocals is the values the evaluator computed for the session's
// lets, by the variables of info.
func (s *Session) fastLocals(info *checker.Info) map[*types.Var]*checker.Value {
	locals := map[*types.Var]*checker.Value{}
	for _, st := range s.stmts {
		if len(st.fast) == 0 {
			continue
		}
		byName := map[string]*checker.Value{}
		for _, fv := range st.fast {
			byName[fv.name] = fv.val
		}
		walkInput(info, s, st.input, func(x ast.Stmt) {
			if l, ok := x.(*ast.LetStmt); ok {
				if b, ok := l.Pattern.(*ast.BindPat); ok && info.Defs[b] != nil && byName[b.Name] != nil {
					locals[info.Defs[b]] = byName[b.Name]
				}
			}
		})
	}
	return locals
}

// shownExpr is the expression input shows.
func shownExpr(info *checker.Info, input int, s *Session) ast.Expr {
	var e ast.Expr
	walkInput(info, s, input, func(x ast.Stmt) {
		if es, ok := x.(*ast.ExprStmt); ok {
			if call, ok := es.X.(*ast.CallExpr); ok && len(call.Args) == 1 {
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == showFunc {
					e = call.Args[0].Value
				}
			}
		}
	})
	return e
}

// fastType reports whether the fast path holds values of t: integers
// of up to 64 bits, bool, rune and floats, and tuples, arrays and the
// session's own structs of them, with no drop of their own. A let's
// value is also written as a literal for the host, which leaves out
// runes and numbers with units. A type with mime_bundle is not held:
// only the compiled path calls it, for a notebook's display data.
func fastType(t types.Type, let bool) bool {
	switch u := t.(type) {
	case *types.Basic:
		switch {
		case u.IsUntyped():
			return false
		case u.Kind == types.Bool:
			return true
		case u.Kind == types.Rune:
			return !let
		case u.Kind == types.F32 || u.IsDouble():
			return !let || u.Unit == nil
		case u.Kind == types.I128 || u.Kind == types.U128 || u.Unit != nil:
			return false
		case u.IsInteger():
			return true
		}
		return false
	case *types.Tuple:
		if len(u.Elems) < 2 {
			return false
		}
		for _, e := range u.Elems {
			if !fastType(e, let) {
				return false
			}
		}
		return true
	case *types.Array:
		return u.Len > 0 && fastType(u.Elem, let)
	case *types.Named:
		st, ok := u.Underlying().(*types.Struct)
		o := u.Origin()
		if !ok || o.Obj.Pkg == nil || !o.Obj.Pkg.IsMain || len(u.Args) > 0 || o.Bits != nil || u.Method("format") != nil || u.Method("message") != nil || u.Method("drop") != nil || u.Method("mime_bundle") != nil || len(st.Fields) == 0 {
			return false
		}
		for _, f := range st.Fields {
			// A secret field (SPEC §3.8) is shown as "…" by the compiled
			// path, which a struct holding one takes.
			if f.Secret || !fastType(f.Type, let) {
				return false
			}
		}
		return true
	}
	return false
}

// hasNaN reports whether v holds a NaN, whose text is the C library's.
func hasNaN(t types.Type, v *checker.Value) bool {
	switch u := t.(type) {
	case *types.Basic:
		return u.IsFloat() && math.IsNaN(math.Float64frombits(v.Bits))
	case *types.Tuple:
		for i, e := range u.Elems {
			if hasNaN(e, v.Elems[i]) {
				return true
			}
		}
	case *types.Array:
		for _, e := range v.Elems {
			if hasNaN(u.Elem, e) {
				return true
			}
		}
	case *types.Named:
		for i, f := range u.Underlying().(*types.Struct).Fields {
			if hasNaN(f.Type, v.Elems[i]) {
				return true
			}
		}
	}
	return false
}

// shownText is what the session shows for v, a value of t: what
// cgen's pushShown writes for it.
func shownText(t types.Type, v *checker.Value, depth int) string {
	if depth > cgen.ShowDepth {
		return "..."
	}
	if types.IsSecret(t) || types.SecretLanes(t) {
		// As pushShown: a secret is shown as there, never as what it
		// holds (SPEC §4.6, #2261). fastType keeps one off this path.
		return "…"
	}
	join := func(n int, each func(i int) string) string {
		var parts []string
		for i := 0; i < n; i++ {
			if i == cgen.ShowItems {
				parts = append(parts, "...")
				break
			}
			parts = append(parts, each(i))
		}
		return strings.Join(parts, ", ")
	}
	switch u := t.(type) {
	case *types.Basic:
		switch {
		case u.Kind == types.Bool:
			return strconv.FormatBool(v.Bits != 0)
		case u.Kind == types.Rune:
			return string(rune(v.Bits))
		case u.IsFloat():
			return cFloat(math.Float64frombits(v.Bits))
		case u.IsUnsigned():
			return strconv.FormatUint(v.Bits, 10)
		}
		return strconv.FormatInt(int64(v.Bits), 10)
	case *types.Tuple:
		return "(" + join(len(u.Elems), func(i int) string { return shownText(u.Elems[i], v.Elems[i], depth+1) }) + ")"
	case *types.Array:
		return "[" + join(len(v.Elems), func(i int) string { return shownText(u.Elem, v.Elems[i], depth+1) }) + "]"
	case *types.Named:
		fs := u.Underlying().(*types.Struct).Fields
		var parts []string
		for i, f := range fs {
			parts = append(parts, f.Name+": "+shownText(f.Type, v.Elems[i], depth+1))
		}
		return u.Obj.Name() + "{" + strings.Join(parts, ", ") + "}"
	}
	return "<" + t.String() + ">"
}

// cFloat is f as C's printf writes it with %g, as the runtime's f-strings
// do: six significant digits, an exponent below 1e-4 and from 1e6, and
// no trailing zeros.
func cFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	const p = 6
	e := strconv.FormatFloat(f, 'e', p-1, 64)
	exp, _ := strconv.Atoi(e[strings.IndexByte(e, 'e')+1:])
	var out string
	if exp >= -4 && exp < p {
		out = strconv.FormatFloat(f, 'f', p-1-exp, 64)
		if strings.IndexByte(out, '.') >= 0 {
			out = strings.TrimRight(strings.TrimRight(out, "0"), ".")
		}
		return out
	}
	mant, tail, _ := strings.Cut(e, "e")
	if strings.IndexByte(mant, '.') >= 0 {
		mant = strings.TrimRight(strings.TrimRight(mant, "0"), ".")
	}
	return mant + "e" + tail
}

// literal is v, a value of t, as deox writes it, or false when it
// has no literal the host can read back as the same value: a negative
// zero, an infinity or a NaN.
func literal(t types.Type, v *checker.Value) (string, bool) {
	each := func(n int, typ func(i int) types.Type) (string, bool) {
		var parts []string
		for i := 0; i < n; i++ {
			s, ok := literal(typ(i), v.Elems[i])
			if !ok {
				return "", false
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, ", "), true
	}
	switch u := t.(type) {
	case *types.Basic:
		switch {
		case u.Kind == types.Bool:
			return strconv.FormatBool(v.Bits != 0), true
		case u.IsFloat():
			f := math.Float64frombits(v.Bits)
			if math.IsInf(f, 0) || math.IsNaN(f) || f == 0 && math.Signbit(f) {
				return "", false
			}
			bits := 64
			if u.Kind == types.F32 {
				bits = 32
			}
			return strconv.FormatFloat(f, 'g', -1, bits), true
		case u.IsUnsigned():
			return strconv.FormatUint(v.Bits, 10), true
		case u.IsInteger():
			return strconv.FormatInt(int64(v.Bits), 10), true
		}
	case *types.Tuple:
		s, ok := each(len(u.Elems), func(i int) types.Type { return u.Elems[i] })
		return "(" + s + ")", ok
	case *types.Array:
		s, ok := each(len(v.Elems), func(int) types.Type { return u.Elem })
		return "[" + s + "]", ok
	case *types.Named:
		fs := u.Underlying().(*types.Struct).Fields
		var parts []string
		for i, f := range fs {
			s, ok := literal(f.Type, v.Elems[i])
			if !ok {
				return "", false
			}
			parts = append(parts, f.Name+": "+s)
		}
		return u.Obj.Name() + "{" + strings.Join(parts, ", ") + "}", true
	}
	return "", false
}
