package checker

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The compile-time heap (docs/consteval.md, step 5): strings, lists,
// maps and boxes during an evaluation. A string is its bytes in
// Value.S, which its pushes append to; a List is its items in
// Value.Elems, as an array is; a Map is Value.Map; a ref is Value.Ref, the box,
// which every copy of the handle shares. Moves are copies, as for the
// rest of the evaluator, since the checker has proven a moved value is
// not read again.
//
// A Map's layout and its order of iteration depend on the hash key,
// which is new in every process (SPEC §8.2): one may be built and read
// during an evaluation, but iterating over one, its keys() and its
// values() are refused, and so is a result that holds one.

// evalMap is a Map during an evaluation, keyed by the encoding of the
// key's value.
type evalMap struct {
	ents map[string]*mapEnt
}

type mapEnt struct {
	k, v *Value
}

func (m *evalMap) copyWith(ev *evaluator, n ast.Node) *evalMap {
	c := &evalMap{ents: make(map[string]*mapEnt, len(m.ents))}
	for key, e := range m.ents {
		k, v := ev.copyOf(n, e.k), ev.copyOf(n, e.v)
		if k == nil || v == nil {
			return nil
		}
		c.ents[key] = &mapEnt{k: k, v: v}
	}
	return c
}

// keyOf encodes a value whose type is hashable: two values have the
// same encoding exactly when they are equal.
func keyOf(v *Value) string {
	var sb strings.Builder
	var walk func(v *Value)
	walk = func(v *Value) {
		fmt.Fprintf(&sb, "%x.%x.%d.%d:", v.Bits, v.Hi, v.Tag, len(v.S))
		sb.WriteString(v.S)
		fmt.Fprintf(&sb, "[%d", len(v.Elems))
		for _, el := range v.Elems {
			walk(el)
		}
		sb.WriteByte(']')
		if v.Ref != nil {
			fmt.Fprintf(&sb, "@%p", v.Ref)
		}
	}
	walk(v)
	return sb.String()
}

// opaqueName is the name of the prelude's builtin type t is an
// instance of, "List" or "Map", "" for any other type.
func opaqueName(t types.Type) string {
	if t == nil {
		return ""
	}
	if o, ok := types.Underlying(t).(*types.Opaque); ok {
		return o.Name
	}
	return ""
}

func evalString(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && b.Kind == types.String && !types.IsSecret(t)
}

// typeArg is the i-th type argument of the instance t, nil when there
// is none.
func (ev *evaluator) typeArg(t types.Type, i int) types.Type {
	n, ok := ev.subst(t).(*types.Named)
	if !ok || i >= len(n.Args) {
		return nil
	}
	return ev.subst(n.Args[i])
}

// stringLit is a string literal.
func stringLitValue(x *ast.BasicLit) *Value {
	if x.Kind == token.RAWSTRING {
		return &Value{S: x.Lit}
	}
	return &Value{S: lexer.Unescape(x.Lit)}
}

// fstring formats f"..." for the parts the evaluator formats as the
// runtime does: strings, integers, bools and runes, without a spec.
func (ev *evaluator) fstring(x *ast.FString) *Value {
	var sb strings.Builder
	for _, part := range x.Parts {
		if part.X == nil {
			sb.WriteString(lexer.Unescape(part.Text))
			continue
		}
		t := ev.typeOf(part.X, nil)
		if b, ok := t.(*types.Basic); ok && b.IsUntyped() {
			t = types.Default(b)
		}
		if part.Spec != "" {
			return ev.fail(part.X, "a part formatted with a spec is not evaluated at build time yet")
		}
		b, ok := t.(*types.Basic)
		if !ok {
			return ev.fail(part.X, "formatting a %s is not evaluated at build time yet", t)
		}
		v := ev.expr(part.X, t)
		if v == nil {
			return nil
		}
		switch {
		case b.Kind == types.String:
			sb.WriteString(v.S)
		case b.Kind == types.Bool:
			fmt.Fprint(&sb, v.Bits != 0)
		case b.Kind == types.Rune:
			sb.WriteRune(rune(v.Bits))
		default:
			k, ok := anyIntKindOf(b)
			if !ok {
				return ev.fail(part.X, "formatting a %s is not evaluated at build time yet", t)
			}
			sb.WriteString(k.toBig(v).String())
		}
	}
	return &Value{S: sb.String()}
}

// stringCompare is a op b on strings, byte by byte.
func stringCompare(op token.Kind, a, b string) bool {
	switch op {
	case token.EQL:
		return a == b
	case token.NEQ:
		return a != b
	case token.LSS:
		return a < b
	case token.LEQ:
		return a <= b
	case token.GTR:
		return a > b
	case token.GEQ:
		return a >= b
	}
	return false
}

// indexValue reads xs[i] of a string, a List or a Map, or returns false
// for a type it leaves to place.
func (ev *evaluator) indexValue(x *ast.IndexExpr) (*Value, bool) {
	t := ev.typeOf(x.X, nil)
	switch {
	case evalString(t):
		s := ev.expr(x.X, t)
		if s == nil {
			return nil, true
		}
		if r, ok := x.Index[0].(*ast.RangeExpr); ok {
			lo, hi := uint64(0), uint64(len(s.S))
			if r.Lo != nil {
				v := ev.expr(r.Lo, types.Typ[types.Size])
				if v == nil {
					return nil, true
				}
				lo = v.Bits
			}
			if r.Hi != nil {
				v := ev.expr(r.Hi, types.Typ[types.Size])
				if v == nil {
					return nil, true
				}
				hi = v.Bits
				if r.Inclusive {
					hi++
				}
			}
			if lo > hi || hi > uint64(len(s.S)) {
				return ev.failAs(EvalTrap, x, "a slice out of bounds"), true
			}
			return &Value{S: s.S[lo:hi]}, true
		}
		i := ev.expr(x.Index[0], types.Typ[types.Size])
		if i == nil {
			return nil, true
		}
		if i.Bits >= uint64(len(s.S)) {
			return ev.failAs(EvalTrap, x, "an index out of bounds"), true
		}
		return &Value{Bits: uint64(s.S[i.Bits])}, true
	case opaqueName(t) == "Map":
		return ev.mapPlace(x, t), true
	}
	return nil, false
}

// mapPlace is the value stored under m[k], which a change through the
// index changes in place.
func (ev *evaluator) mapPlace(x *ast.IndexExpr, t types.Type) *Value {
	m := ev.place(x.X)
	if m == nil {
		return nil
	}
	k := ev.expr(x.Index[0], ev.typeArg(t, 0))
	if k == nil {
		return nil
	}
	if m.Map != nil {
		if e := m.Map.ents[keyOf(k)]; e != nil {
			return e.v
		}
	}
	return ev.failAs(EvalTrap, x, "key not found")
}

// mapAssign is m[k] = v: an insert, or a replacement.
func (ev *evaluator) mapAssign(s *ast.AssignStmt, x *ast.IndexExpr, t types.Type) {
	m := ev.place(x.X)
	if m == nil {
		return
	}
	k := ev.expr(x.Index[0], ev.typeArg(t, 0))
	if k == nil {
		return
	}
	v := ev.expr(s.RHS, ev.typeArg(t, 1))
	if v == nil {
		return
	}
	ev.mapInsert(s, m, k, v)
}

func (ev *evaluator) mapInsert(n ast.Node, m, k, v *Value) {
	if m.Map == nil {
		m.Map = &evalMap{ents: map[string]*mapEnt{}}
	}
	k, v = ev.copyOf(n, k), ev.copyOf(n, v)
	if k == nil || v == nil {
		return
	}
	if ev.alloc(n, 2) == nil {
		return
	}
	m.Map.ents[keyOf(k)] = &mapEnt{k: k, v: v}
}

// builtinCall is a CallBuiltin: len and copy.
func (ev *evaluator) builtinCall(x *ast.CallExpr, ci *CallInfo) *Value {
	if ci.Recv == nil {
		return ev.fail(x, "%s is a builtin, which is not evaluated at build time yet", ci.Builtin)
	}
	t := ev.typeOf(ci.Recv, nil)
	switch ci.Builtin {
	case "len":
		v := ev.expr(ci.Recv, t)
		if v == nil {
			return nil
		}
		if evalString(t) {
			return &Value{Bits: uint64(len(v.S))}
		}
		if evalSeq(t) {
			return &Value{Bits: uint64(len(v.Elems))}
		}
	case "copy":
		v := ev.expr(ci.Recv, t)
		if v == nil {
			return nil
		}
		return ev.copyOf(x, v)
	}
	return ev.fail(x, "%s is a builtin, which is not evaluated at build time yet", ci.Builtin)
}

// refExpr is `ref x`: a box of its own, which copies of the handle
// share.
func (ev *evaluator) refExpr(x *ast.RefExpr) *Value {
	if x.Mut {
		return ev.fail(x, "a shared handle is not evaluated at build time yet")
	}
	v := ev.expr(x.X, nil)
	if v == nil {
		return nil
	}
	c := ev.copyOf(x, v)
	if c == nil {
		return nil
	}
	return &Value{Ref: c}
}

// deref follows the handles a selector or a method call goes through.
func (ev *evaluator) deref(n ast.Node, v *Value, derefs int) *Value {
	for i := 0; i < derefs; i++ {
		if v == nil {
			return nil
		}
		if v.Ref == nil {
			return ev.fail(n, "a handle the evaluator did not make")
		}
		v = v.Ref
	}
	return v
}

// preludeMethod calls a builtin method of the prelude's List, Map or
// string, or one of their builtin constructors.
func (ev *evaluator) preludeMethod(x *ast.CallExpr, ci *CallInfo, fn *types.Func) *Value {
	kind := ""
	if fn.Recv != nil {
		kind = opaqueName(fn.Recv)
	} else if fn.Sig != nil && fn.Sig.Recv != nil {
		// A string's pushes.
		if b, ok := fn.Sig.Recv.Type.(*types.Basic); ok && b.Kind == types.String && fn.Name() != "as_bytes" {
			kind = "string"
		}
	}
	name := fn.Name()
	static := fn.Sig == nil || fn.Sig.Recv == nil
	rt := ev.typeOf(x, nil)
	if !static && ci.Recv != nil {
		rt = ev.typeOf(ci.Recv, nil)
	}
	elem := ev.typeArg(rt, 0)
	if kind == "" || (kind != "List" && kind != "Map" && kind != "string") {
		return ev.fail(x, "%s is a builtin, which is not evaluated at build time yet", evalFuncName(fn))
	}
	arg := func(i int, t types.Type) *Value {
		if i >= len(ci.Args) {
			return ev.fail(x, "a call with arguments left out")
		}
		return ev.expr(ci.Args[i], t)
	}
	size := types.Typ[types.Size]
	if static {
		switch kind + "." + name {
		case "List.with_capacity":
			if arg(0, size) == nil {
				return nil
			}
			return &Value{}
		case "List.filled":
			n := arg(0, size)
			if n == nil {
				return nil
			}
			v := arg(1, elem)
			if v == nil {
				return nil
			}
			if n.Bits > evalMaxMem {
				return ev.failAs(EvalLimit, x, "the evaluation used more than %d bytes", evalMaxMem)
			}
			l := &Value{Elems: ev.alloc(x, int(n.Bits))}
			if l.Elems == nil && n.Bits > 0 {
				return nil
			}
			for i := range l.Elems {
				if l.Elems[i] = ev.copyOf(x, v); l.Elems[i] == nil {
					return nil
				}
			}
			return l
		}
		return ev.fail(x, "%s is a builtin, which is not evaluated at build time yet", evalFuncName(fn))
	}
	mutRecv := fn.Sig.Recv.Mode == ast.Mut
	var r *Value
	if mutRecv {
		recv := ci.Recv
		if u, ok := recv.(*ast.UnaryExpr); ok && u.Op == token.AND {
			recv = u.X
		}
		r = ev.place(recv)
	} else {
		r = ev.expr(ci.Recv, rt)
	}
	r = ev.deref(x, r, ci.Derefs)
	if r == nil {
		return nil
	}
	switch kind {
	case "List":
		return ev.listMethod(x, ci, name, r, elem, arg)
	case "Map":
		return ev.mapMethod(x, ci, name, r, rt, arg)
	}
	return ev.stringMethod(x, name, r, arg)
}

func (ev *evaluator) listMethod(x *ast.CallExpr, ci *CallInfo, name string, l *Value, elem types.Type, arg func(int, types.Type) *Value) *Value {
	size := types.Typ[types.Size]
	index := func(i int) (uint64, bool) {
		n := arg(i, size)
		if n == nil {
			return 0, false
		}
		if n.Bits >= uint64(len(l.Elems)) {
			ev.failAs(EvalTrap, x, "an index out of bounds")
			return 0, false
		}
		return n.Bits, true
	}
	switch name {
	case "len":
		return &Value{Bits: uint64(len(l.Elems))}
	case "push":
		v := arg(0, elem)
		if v == nil {
			return nil
		}
		c := ev.copyOf(x, v)
		if c == nil || ev.alloc(x, 1) == nil {
			return nil
		}
		l.Elems = append(l.Elems, c)
		return &Value{}
	case "pop":
		if len(l.Elems) == 0 {
			return ev.checkedOption(x, nil, false)
		}
		last := l.Elems[len(l.Elems)-1]
		l.Elems = l.Elems[:len(l.Elems)-1]
		return ev.checkedOption(x, last, true)
	case "get":
		n := arg(0, size)
		if n == nil {
			return nil
		}
		if n.Bits >= uint64(len(l.Elems)) {
			return ev.checkedOption(x, nil, false)
		}
		return ev.checkedOption(x, l.Elems[n.Bits], true)
	case "clear":
		l.Elems = nil
		return &Value{}
	case "swap":
		i, ok := index(0)
		if !ok {
			return nil
		}
		j, ok := index(1)
		if !ok {
			return nil
		}
		l.Elems[i], l.Elems[j] = l.Elems[j], l.Elems[i]
		return &Value{}
	case "remove":
		i, ok := index(0)
		if !ok {
			return nil
		}
		v := l.Elems[i]
		l.Elems = append(l.Elems[:i:i], l.Elems[i+1:]...)
		return v
	case "extend":
		o := arg(0, nil)
		if o == nil {
			return nil
		}
		for _, el := range o.Elems {
			c := ev.copyOf(x, el)
			if c == nil || ev.alloc(x, 1) == nil {
				return nil
			}
			l.Elems = append(l.Elems, c)
		}
		return &Value{}
	case "contains", "index_of":
		if !equatableByBits(elem) {
			return ev.fail(x, "List.%s of %s is not evaluated at build time yet", name, elem)
		}
		v := arg(0, elem)
		if v == nil {
			return nil
		}
		key := keyOf(v)
		for i, el := range l.Elems {
			if keyOf(el) == key {
				if name == "contains" {
					return boolValue(true)
				}
				return ev.checkedOption(x, &Value{Bits: uint64(i)}, true)
			}
		}
		if name == "contains" {
			return boolValue(false)
		}
		return ev.checkedOption(x, nil, false)
	}
	return ev.fail(x, "List.%s is not evaluated at build time yet", name)
}

// equatableByBits reports whether two values of t are equal exactly
// when their encodings are: integers, bools, runes, strings, and the
// arrays, tuples and structs of them. A float is not (a NaN, two
// zeros).
func equatableByBits(t types.Type) bool {
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		_, isInt := anyIntKindOf(u)
		return isInt || u.Kind == types.Bool || u.Kind == types.String
	case *types.Array:
		return equatableByBits(u.Elem)
	case *types.Tuple:
		for _, e := range u.Elems {
			if !equatableByBits(e) {
				return false
			}
		}
		return true
	case *types.Struct:
		for _, f := range u.Fields {
			if !equatableByBits(f.Type) {
				return false
			}
		}
		return true
	}
	return false
}

func (ev *evaluator) mapMethod(x *ast.CallExpr, ci *CallInfo, name string, m *Value, mt types.Type, arg func(int, types.Type) *Value) *Value {
	kt, vt := ev.typeArg(mt, 0), ev.typeArg(mt, 1)
	if !equatableByBits(kt) {
		return ev.fail(x, "a Map keyed by %s is not evaluated at build time yet", kt)
	}
	lookup := func() (*mapEnt, string, bool) {
		k := arg(0, kt)
		if k == nil {
			return nil, "", false
		}
		key := keyOf(k)
		if m.Map == nil {
			return nil, key, true
		}
		return m.Map.ents[key], key, true
	}
	switch name {
	case "len":
		if m.Map == nil {
			return &Value{}
		}
		return &Value{Bits: uint64(len(m.Map.ents))}
	case "insert":
		k := arg(0, kt)
		if k == nil {
			return nil
		}
		v := arg(1, vt)
		if v == nil {
			return nil
		}
		ev.mapInsert(x, m, k, v)
		return &Value{}
	case "get":
		e, _, ok := lookup()
		if !ok {
			return nil
		}
		if e == nil {
			return ev.checkedOption(x, nil, false)
		}
		return ev.checkedOption(x, e.v, true)
	case "contains":
		e, _, ok := lookup()
		if !ok {
			return nil
		}
		return boolValue(e != nil)
	case "remove":
		e, key, ok := lookup()
		if !ok {
			return nil
		}
		if e == nil {
			return ev.checkedOption(x, nil, false)
		}
		delete(m.Map.ents, key)
		return ev.checkedOption(x, e.v, true)
	case "clear":
		m.Map = nil
		return &Value{}
	case "keys", "values":
		return ev.fail(x, "Map.%s gives the keys in the order of the table, which depends on the hash key of the process (SPEC §8.2), so it is not evaluated at build time; keep the keys in a List beside the map, or a sorted array", name)
	}
	return ev.fail(x, "Map.%s is not evaluated at build time yet", name)
}

// stringMethod runs a push of a mut string, or one of its other
// builtin methods, on the bytes in b.S.
func (ev *evaluator) stringMethod(x *ast.CallExpr, name string, b *Value, arg func(int, types.Type) *Value) *Value {
	size := types.Typ[types.Size]
	grow := func(n int) bool {
		return ev.alloc(x, (n+31)/32) != nil || n == 0
	}
	switch name {
	case "len":
		return &Value{Bits: uint64(len(b.S))}
	case "push":
		s := arg(0, types.Typ[types.String])
		if s == nil || !grow(len(s.S)) {
			return nil
		}
		b.S += s.S
		return &Value{}
	case "push_byte":
		c := arg(0, types.Typ[types.U8])
		if c == nil || !grow(1) {
			return nil
		}
		b.S += string([]byte{byte(c.Bits)})
		return &Value{}
	case "push_rune":
		r := arg(0, types.Typ[types.Rune])
		if r == nil || !grow(utf8.UTFMax) {
			return nil
		}
		b.S += string(rune(r.Bits))
		return &Value{}
	case "push_repeat":
		c := arg(0, types.Typ[types.U8])
		if c == nil {
			return nil
		}
		n := arg(1, size)
		if n == nil {
			return nil
		}
		if n.Bits > evalMaxMem || !grow(int(n.Bits)) {
			return ev.failAs(EvalLimit, x, "the evaluation used more than %d bytes", evalMaxMem)
		}
		b.S += strings.Repeat(string([]byte{byte(c.Bits)}), int(n.Bits))
		return &Value{}
	case "get":
		i := arg(0, size)
		if i == nil {
			return nil
		}
		if i.Bits >= uint64(len(b.S)) {
			return ev.checkedOption(x, nil, false)
		}
		return ev.checkedOption(x, &Value{Bits: uint64(b.S[i.Bits])}, true)
	case "truncate":
		n := arg(0, size)
		if n == nil {
			return nil
		}
		if n.Bits < uint64(len(b.S)) {
			b.S = b.S[:n.Bits]
		}
		return &Value{}
	case "reserve":
		if arg(0, size) == nil {
			return nil
		}
		return &Value{}
	case "copy_within", "remove_front":
		lo := arg(0, size)
		if lo == nil {
			return nil
		}
		if name == "remove_front" {
			if lo.Bits > uint64(len(b.S)) {
				return ev.failAs(EvalTrap, x, "an index out of bounds")
			}
			b.S = b.S[lo.Bits:]
			return &Value{}
		}
		hi := arg(1, size)
		if hi == nil {
			return nil
		}
		// As if one byte at a time: past the end, the bytes just
		// appended are read in turn (an LZ77 match).
		from, n := lo.Bits, hi.Bits
		if from > uint64(len(b.S)) || (from == uint64(len(b.S)) && n != 0) {
			return ev.failAs(EvalTrap, x, "an index out of bounds")
		}
		if n > evalMaxMem || !grow(int(n)) {
			return ev.failAs(EvalLimit, x, "the evaluation used more than %d bytes", evalMaxMem)
		}
		out := []byte(b.S)
		for i := uint64(0); i < n; i++ {
			out = append(out, out[from+i])
		}
		b.S = string(out)
		return &Value{}
	}
	return ev.fail(x, "string.%s is not evaluated at build time yet", name)
}

// heapFree reports why v, a result of type t, cannot be frozen into
// static data, "" when it can: a Map's layout is the process's.
func heapFree(t types.Type) string {
	return heapFreeSeen(t, map[types.Type]bool{})
}

func heapFreeSeen(t types.Type, seen map[types.Type]bool) string {
	if t == nil || seen[t] {
		return ""
	}
	seen[t] = true
	switch opaqueName(t) {
	case "Map":
		return "a Map, whose layout depends on the hash key of the process (SPEC §8.2), cannot be computed at build time; keep the pairs in a sorted array and find a key by binary search, as std/unicode does"
	case "List":
		if n, ok := t.(*types.Named); ok && len(n.Args) == 1 {
			return heapFreeSeen(n.Args[0], seen)
		}
	case "":
	default:
		return ""
	}
	switch u := types.Underlying(t).(type) {
	case *types.Array:
		return heapFreeSeen(u.Elem, seen)
	case *types.Tuple:
		for _, e := range u.Elems {
			if r := heapFreeSeen(e, seen); r != "" {
				return r
			}
		}
	case *types.Struct:
		for _, f := range u.Fields {
			if r := heapFreeSeen(f.Type, seen); r != "" {
				return r
			}
		}
	case *types.Enum:
		for _, vr := range u.Variants {
			for _, f := range vr.Fields {
				if r := heapFreeSeen(f.Type, seen); r != "" {
					return r
				}
			}
		}
	case *types.Ref:
		return heapFreeSeen(u.Elem, seen)
	}
	return ""
}
