package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Exhaustiveness and reachability of match arms, by the usual matrix
// algorithm (Maranget, "Warnings for pattern matching"): the arms are
// rows of patterns, a column is taken apart by the constructors of its
// type, and a value no row matches is built up as the witness the error
// names. Enums, bool, tuples and structs have a closed set of
// constructors; numbers, runes and strings do not, so a column of those
// is only covered by a wildcard or a binding.

type mpatKind int

const (
	mWild mpatKind = iota
	mCtor
	mOr
)

// mpat is a pattern reduced to what coverage depends on.
type mpat struct {
	kind mpatKind
	key  string  // mCtor: which constructor
	args []*mpat // mCtor: one per field
	alts []*mpat // mOr
}

var wildPat = &mpat{kind: mWild}

// ctor is one constructor of a closed type.
type ctor struct {
	key    string
	name   string
	args   []types.Type
	fields []string // struct field names, for printing; nil otherwise
	tuple  bool
}

// show prints the constructor applied to printed arguments.
func (k *ctor) show(args []string) string {
	switch {
	case k.tuple:
		return "(" + strings.Join(args, ", ") + ")"
	case k.fields != nil:
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = k.fields[i] + ": " + a
		}
		return k.name + "{ " + strings.Join(parts, ", ") + " }"
	case len(args) > 0:
		return k.name + "(" + strings.Join(args, ", ") + ")"
	}
	return k.name
}

// maxWitnesses bounds how many missing cases one error lists.
const maxWitnesses = 6

type exhaust struct {
	c      *Checker
	bad    bool         // a pattern did not resolve; it has its own error
	ranges int          // makes each range pattern its own constructor
	nonexh *types.Named // a @nonexhaustive enum a witness went through
}

// signature returns the constructors of t. open says the list is not
// all of them, which is the case for an open domain (no constructors)
// and for another package's @nonexhaustive enum.
func (x *exhaust) signature(t types.Type) (ctors []ctor, open bool, nonexh *types.Named) {
	if n, ok := t.(*types.Named); ok {
		if en, ok := n.Underlying().(*types.Enum); ok {
			for _, v := range en.Variants {
				k := ctor{key: "v:" + v.Name, name: v.Name}
				for _, f := range v.Fields {
					k.args = append(k.args, f.Type)
				}
				ctors = append(ctors, k)
			}
			if n.Attrs["nonexhaustive"] && !x.c.sameOwner(n) {
				return ctors, true, n
			}
			return ctors, false, nil
		}
	}
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		if u.Kind == types.Bool {
			return []ctor{{key: "true", name: "true"}, {key: "false", name: "false"}}, false, nil
		}
	case *types.Tuple:
		return []ctor{{key: "()", tuple: true, args: u.Elems}}, false, nil
	case *types.Struct:
		k := ctor{key: "{}", name: shortName(t), fields: []string{}}
		for _, f := range u.Fields {
			k.args = append(k.args, f.Type)
			k.fields = append(k.fields, f.Name)
		}
		return []ctor{k}, false, nil
	}
	return nil, true, nil
}

// lower reduces a checked pattern over type t.
func (x *exhaust) lower(p ast.Pattern, t types.Type) *mpat {
	switch p := p.(type) {
	case *ast.WildcardPat:
		return wildPat
	case *ast.BindPat:
		if vi := x.c.info.Patterns[p]; vi != nil {
			if len(vi.Variant.Fields) > 0 {
				x.bad = true
				return wildPat
			}
			return &mpat{kind: mCtor, key: "v:" + vi.Variant.Name}
		}
		return wildPat
	case *ast.LitPat:
		if p.Lit.Lit == "true" || p.Lit.Lit == "false" {
			return &mpat{kind: mCtor, key: p.Lit.Lit}
		}
		key := "lit:" + p.Lit.Lit
		if p.Neg {
			key = "lit:-" + p.Lit.Lit
		}
		return &mpat{kind: mCtor, key: key}
	case *ast.RangePat:
		x.ranges++
		return &mpat{kind: mCtor, key: fmt.Sprintf("range:%d", x.ranges)}
	case *ast.TuplePat:
		tt, ok := types.Underlying(t).(*types.Tuple)
		if !ok || len(tt.Elems) != len(p.Elems) {
			x.bad = true
			return wildPat
		}
		m := &mpat{kind: mCtor, key: "()"}
		for i, el := range p.Elems {
			m.args = append(m.args, x.lower(el, tt.Elems[i]))
		}
		return m
	case *ast.StructPat:
		st, ok := types.Underlying(t).(*types.Struct)
		if !ok {
			x.bad = true
			return wildPat
		}
		m := &mpat{kind: mCtor, key: "{}"}
		for _, sf := range st.Fields {
			arg := wildPat
			for _, f := range p.Fields {
				if f.Name == sf.Name {
					arg = x.lower(f.Pat, sf.Type)
				}
			}
			m.args = append(m.args, arg)
		}
		return m
	case *ast.VariantPat:
		if x.c.info.PatConsts[p] != nil {
			// Its value is not looked at, so a constant never completes
			// a type's constructors, not even a bool's.
			return &mpat{kind: mCtor, key: "const:" + strings.Join(p.Path, ".")}
		}
		vi := x.c.info.Patterns[p]
		if vi == nil || len(p.Args) != len(vi.Variant.Fields) {
			x.bad = true
			return wildPat
		}
		fields := vi.Variant.Fields
		if inst, ok := vi.Enum.Underlying().(*types.Enum); ok {
			fields = inst.Variants[vi.Variant.Index].Fields
		}
		m := &mpat{kind: mCtor, key: "v:" + vi.Variant.Name}
		for i, a := range p.Args {
			m.args = append(m.args, x.lower(a, fields[i].Type))
		}
		return m
	case *ast.AtPat:
		return x.lower(p.Pat, t)
	case *ast.OrPat:
		m := &mpat{kind: mOr}
		for _, a := range p.Alts {
			m.alts = append(m.alts, x.lower(a, t))
		}
		return m
	}
	x.bad = true
	return wildPat
}

// expand replaces each row whose first pattern is an or-pattern by one
// row per alternative.
func expand(rows [][]*mpat) [][]*mpat {
	found := false
	for _, r := range rows {
		if r[0].kind == mOr {
			found = true
		}
	}
	if !found {
		return rows
	}
	var out [][]*mpat
	var add func(r []*mpat)
	add = func(r []*mpat) {
		if r[0].kind != mOr {
			out = append(out, r)
			return
		}
		for _, a := range r[0].alts {
			add(append([]*mpat{a}, r[1:]...))
		}
	}
	for _, r := range rows {
		add(r)
	}
	return out
}

// specializeRow is the row as seen by a value built with constructor
// key of the given arity, or false when the row cannot match one.
func specializeRow(r []*mpat, key string, arity int) ([]*mpat, bool) {
	head := r[0]
	out := make([]*mpat, 0, arity+len(r)-1)
	switch {
	case head.kind == mWild:
		for i := 0; i < arity; i++ {
			out = append(out, wildPat)
		}
	case head.key == key && len(head.args) == arity:
		out = append(out, head.args...)
	default:
		return nil, false
	}
	return append(out, r[1:]...), true
}

func specialize(rows [][]*mpat, key string, arity int) [][]*mpat {
	var out [][]*mpat
	for _, r := range rows {
		if s, ok := specializeRow(r, key, arity); ok {
			out = append(out, s)
		}
	}
	return out
}

// defaults keeps the rows that match whatever the first value is.
func defaults(rows [][]*mpat) [][]*mpat {
	var out [][]*mpat
	for _, r := range rows {
		if r[0].kind == mWild {
			out = append(out, r[1:])
		}
	}
	return out
}

// complete reports which constructors the first column of the rows
// (already expanded) names, and whether that is every one of its type.
func complete(rows [][]*mpat, ctors []ctor, open bool) (used map[string]bool, all bool) {
	used = map[string]bool{}
	for _, r := range rows {
		if r[0].kind == mCtor {
			used[r[0].key] = true
		}
	}
	if open {
		return used, false
	}
	for _, k := range ctors {
		if !used[k.key] {
			return used, false
		}
	}
	return used, true
}

func joinTypes(a, b []types.Type) []types.Type {
	out := make([]types.Type, 0, len(a)+len(b))
	return append(append(out, a...), b...)
}

// missing returns printed value vectors, one entry per column, that no
// row matches: nil when the rows are exhaustive, and a few more than
// maxWitnesses at most otherwise.
func (x *exhaust) missing(rows [][]*mpat, tys []types.Type) [][]string {
	if len(tys) == 0 {
		if len(rows) == 0 {
			return [][]string{{}}
		}
		return nil
	}
	rows = expand(rows)
	ctors, open, nonexh := x.signature(tys[0])
	used, all := complete(rows, ctors, open)
	var out [][]string
	if all {
		for i := range ctors {
			k := &ctors[i]
			n := len(k.args)
			for _, w := range x.missing(specialize(rows, k.key, n), joinTypes(k.args, tys[1:])) {
				out = append(out, append([]string{k.show(w[:n])}, w[n:]...))
			}
			if len(out) > maxWitnesses {
				break
			}
		}
		return out
	}
	rest := x.missing(defaults(rows), tys[1:])
	if rest == nil {
		return nil
	}
	// Any value the rows do not name will do as the head. With no
	// constructor named at all the wildcard says it best, unless there
	// are no arms and so nothing else to go by.
	var heads []string
	if !open && (len(used) > 0 || len(rows) == 0) {
		for i := range ctors {
			k := &ctors[i]
			if used[k.key] {
				continue
			}
			wild := make([]string, len(k.args))
			for j := range wild {
				wild[j] = "_"
			}
			heads = append(heads, k.show(wild))
		}
	}
	if len(heads) == 0 {
		heads = []string{"_"}
		if nonexh != nil {
			x.nonexh = nonexh
		}
	}
	for _, h := range heads {
		for _, w := range rest {
			out = append(out, append([]string{h}, w...))
			if len(out) > maxWitnesses {
				return out
			}
		}
	}
	return out
}

// useful reports whether some value matches q and none of the rows.
func (x *exhaust) useful(rows [][]*mpat, q []*mpat, tys []types.Type) bool {
	if len(q) == 0 {
		return len(rows) == 0
	}
	head := q[0]
	switch head.kind {
	case mOr:
		for _, a := range head.alts {
			if x.useful(rows, append([]*mpat{a}, q[1:]...), tys) {
				return true
			}
		}
		return false
	case mCtor:
		rows = expand(rows)
		n := len(head.args)
		ctors, _, _ := x.signature(tys[0])
		var args []types.Type
		for i := range ctors {
			if ctors[i].key == head.key {
				args = ctors[i].args
			}
		}
		if len(args) != n {
			return true
		}
		sq, _ := specializeRow(q, head.key, n)
		return x.useful(specialize(rows, head.key, n), sq, joinTypes(args, tys[1:]))
	}
	rows = expand(rows)
	ctors, open, _ := x.signature(tys[0])
	if _, all := complete(rows, ctors, open); all {
		for i := range ctors {
			k := &ctors[i]
			sq, _ := specializeRow(q, k.key, len(k.args))
			if x.useful(specialize(rows, k.key, len(k.args)), sq, joinTypes(k.args, tys[1:])) {
				return true
			}
		}
		return false
	}
	return x.useful(defaults(rows), q[1:], tys[1:])
}

// exhaustive checks that the arm patterns cover every value of t, and
// that each arm can be reached. An arm with a guard covers nothing: its
// guard may be false, so it neither completes the match nor hides an
// arm below it, while the arms above may still hide it.
func (c *Checker) exhaustive(pats []ast.Pattern, guarded []bool, t types.Type, pos token.Pos) {
	x := &exhaust{c: c}
	tys := []types.Type{t}
	lowered := make([][]*mpat, len(pats))
	for i, p := range pats {
		lowered[i] = []*mpat{x.lower(p, t)}
	}
	if x.bad {
		return
	}
	var rows [][]*mpat // the arms without a guard, so far
	anyGuard := false
	for i, p := range pats {
		if !x.useful(rows, lowered[i], tys) {
			c.errorf(p.Pos(), "this arm is never reached: the arms above it already match every value it does; remove it, or move it above them")
		}
		if guarded[i] {
			anyGuard = true
			continue
		}
		rows = append(rows, lowered[i])
	}
	ws := x.missing(rows, tys)
	if ws == nil {
		return
	}
	if anyGuard {
		var names []string
		for _, w := range ws {
			names = append(names, w[0])
		}
		if len(names) > maxWitnesses {
			names = append(names[:maxWitnesses], "others")
		}
		if len(names) == 1 && names[0] == "_" {
			c.errorf(pos, "match is not exhaustive: an arm with a guard covers nothing, since its guard may be false; end with a wildcard arm")
			return
		}
		c.errorf(pos, "match is not exhaustive: %s not covered; an arm with a guard covers nothing, since its guard may be false, so end with an arm for what is left, or a wildcard arm", strings.Join(names, ", "))
		return
	}
	var names []string
	for _, w := range ws {
		names = append(names, w[0])
	}
	switch {
	case len(names) == 1 && names[0] == "_" && x.nonexh != nil:
		c.errorf(pos, "%s is @nonexhaustive; add a wildcard arm", x.nonexh)
	case len(names) == 1 && names[0] == "_":
		c.errorf(pos, "match is not exhaustive; add a wildcard arm")
	case x.nonexh != nil:
		c.errorf(pos, "match is not exhaustive: %s not covered; %s is @nonexhaustive, so add a wildcard arm where it is matched", names[0], x.nonexh)
	case len(names) == 1:
		c.errorf(pos, "match is not exhaustive: %s not covered; add an arm for it, or a wildcard arm", names[0])
	case len(names) > maxWitnesses:
		c.errorf(pos, "match is not exhaustive: %s and others not covered; add an arm for each, or a wildcard arm", strings.Join(names[:maxWitnesses], ", "))
	default:
		c.errorf(pos, "match is not exhaustive: %s not covered; add an arm for each, or a wildcard arm", strings.Join(names, ", "))
	}
}
