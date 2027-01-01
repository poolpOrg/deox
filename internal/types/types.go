// Package types defines the semantic types of deox and the
// predicates the checker needs over them: identity, assignability,
// instantiation of generics, unification for inference, and the ownership
// properties from SPEC.md (trivial, copyable, shareable).
package types

import (
	"fmt"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
)

// Type is any semantic type.
type Type interface {
	String() string
}

// ---------------------------------------------------------------------------
// Basic types

// BasicKind enumerates the predeclared scalar types and the untyped
// constant kinds.
type BasicKind int

const (
	Invalid BasicKind = iota
	Bool
	Int
	Uint
	Size
	Offset
	I8
	I16
	I32
	I64
	I128
	U8
	U16
	U32
	U64
	U128
	F32
	F64
	F16  // IEEE 754 binary16
	BF16 // bfloat16: an f32's sign, exponent and top 7 bits of fraction
	// Float is float, the default float (#608 step 5): IEEE 754
	// binary64 as f64 is, and a type of its own, as int is beside i64.
	Float
	Rune
	String
	Bytes
	Never // the type of panic() and of control expressions

	UntypedInt
	UntypedFloat
	UntypedNil
	UntypedRune // a rune literal in ASCII, which may also be a u8
)

// Basic is a predeclared scalar type. A number may carry a unit
// (docs/units.md): f64[m/s] is the Basic of kind F64 with Unit set, a
// type of its own that both backends lay out and compile as its
// number, since units are erased.
type Basic struct {
	Kind BasicKind
	Name string
	Unit UnitVec // nil for a plain number
}

func (b *Basic) String() string {
	if len(b.Unit) > 0 {
		return b.Name + "[" + b.Unit.String() + "]"
	}
	return b.Name
}

// Typ holds the singleton Basic for each kind.
var Typ = map[BasicKind]*Basic{}

// Predeclared basic types, by name, in the universe.
var basicNames = []struct {
	k BasicKind
	n string
}{
	{Invalid, "invalid"}, {Bool, "bool"}, {Int, "int"}, {Uint, "uint"}, {Size, "size"}, {Offset, "offset"},
	{I8, "i8"}, {I16, "i16"}, {I32, "i32"}, {I64, "i64"}, {I128, "i128"},
	{U8, "u8"}, {U16, "u16"}, {U32, "u32"}, {U64, "u64"}, {U128, "u128"},
	{F32, "f32"}, {F64, "f64"}, {F16, "f16"}, {BF16, "bf16"}, {Float, "float"}, {Rune, "rune"}, {String, "string"}, {Bytes, "bytes"},
	{Never, "never"},
	{UntypedInt, "untyped int"}, {UntypedFloat, "untyped float"}, {UntypedNil, "untyped nil"},
	{UntypedRune, "rune"},
}

func init() {
	for _, bn := range basicNames {
		Typ[bn.k] = &Basic{Kind: bn.k, Name: bn.n}
	}
	// Lengths, capacities, indices and offsets are int (#608 step 5).
	// Until std, the examples and the tests are renamed, size and
	// offset are other names of int itself.
	Typ[Size] = Typ[Int]
	Typ[Offset] = Typ[Int]
}

func (b *Basic) IsUntyped() bool { return b.Kind >= UntypedInt }
func (b *Basic) IsInteger() bool {
	return (b.Kind >= Int && b.Kind <= U128) || b.Kind == UntypedInt
}
func (b *Basic) IsUnsigned() bool {
	return b.Kind == Uint || b.Kind == Size || (b.Kind >= U8 && b.Kind <= U128)
}
func (b *Basic) IsFloat() bool {
	return b.Kind == F32 || b.Kind == F64 || b.Kind == Float || b.Kind == F16 || b.Kind == BF16 || b.Kind == UntypedFloat
}

// IsDouble reports whether b is a float of 64 bits: f64, or float,
// which both backends hold and compute as f64.
func (b *Basic) IsDouble() bool { return b.Kind == F64 || b.Kind == Float }

// IsHalf reports whether b is one of the 16-bit floats, which both
// backends hold as their bits and compute through f32 (docs/f16.md).
func (b *Basic) IsHalf() bool    { return b.Kind == F16 || b.Kind == BF16 }
func (b *Basic) IsNumeric() bool { return b.IsInteger() || b.IsFloat() }
func (b *Basic) IsOrdered() bool {
	return b.IsNumeric() || b.Kind == String || b.Kind == Bytes || b.Kind == Rune || b.Kind == UntypedRune
}

// ---------------------------------------------------------------------------
// Composite types

// Array is `[N]T`. Len is -1 when the length is a constant type parameter.
type Array struct {
	Len      int64
	LenParam *TypeParam
	Elem     Type
	// Pending is set while the length is a const not yet computed
	// (docs/consteval.md, step 6): Len is 0 until it is, and the
	// checker then sets the Len of every array the record holds.
	Pending *PendingLen
}

// PendingLen is an array length named by a const that the checker
// computes once the declarations it reads are typed: the arrays of
// that length made meanwhile, copies included.
type PendingLen struct {
	Name   string
	Arrays []*Array
}

// Resolve gives every array of the record its length.
func (p *PendingLen) Resolve(n int64) {
	for _, a := range p.Arrays {
		a.Len, a.Pending = n, nil
	}
	p.Arrays = nil
}

// Slice is `[]T`: a borrow of contiguous elements.
type Slice struct{ Elem Type }

// Tuple is `(A, B)`; the empty tuple is the unit type.
type Tuple struct{ Elems []Type }

// Unit is the unit type `()`.
var Unit = &Tuple{}

// Ref is `ref T` or `ref mut T`.
type Ref struct {
	Mut  bool
	Elem Type
}

// Chan is `chan T`.
type Chan struct{ Elem Type }

// Range is the type of `a..b`, used by for loops and slicing.
type Range struct{ Elem Type }

func (t *Range) String() string { return "range of " + t.Elem.String() }

// Ptr is `*T` or `*mut T`.
type Ptr struct {
	Mut  bool
	Elem Type
	// Arena marks `borrow T`, a value of an @arena struct T that an
	// arena made (docs/arenas.md): a pointer at run time, and to the
	// checker a view of the arena, as a slice is of what it views. It
	// is read through without unsafe and is never written through.
	Arena bool
}

// Param is a function parameter with its passing mode.
type Param struct {
	Name string
	Mode ast.Mode
	Type Type
	// Variadic marks the last parameter of a function declared with
	// `xs: ..T`: Type is the slice []T the callee sees, and a call packs
	// its trailing arguments there. Default is the hidden function that
	// evaluates the parameter's default for a call that leaves the
	// argument out. Neither is part of the function's type: a function
	// value is called with every argument, the variadic part as a slice.
	Variadic bool
	Default  *Func
	// Shared marks a kernel's workgroup memory, tile: group [N]T
	// (docs/gpu.md): Mode is Mut, and gpu.Device.run takes no argument
	// for it. It is not part of the function's type either.
	Shared bool
}

// Signature is a function type. It is also the type of function values;
// with Extern set it is a C function pointer type.
type Signature struct {
	Extern       string
	TypeParams   []*TypeParam
	Recv         *Param // nil for a plain function
	Params       []*Param
	Variadic     bool // extern only: C's `...` after Params
	Result       Type // nil means no value
	ResultBorrow bool
	// ResultMut marks -> mut T, index_mut's result: a place in
	// its mut receiver, which the backends return as its address.
	ResultMut bool
	From      string
	// Effects, on a C function pointer type, are the checked effects
	// its declaration promises a call of it keeps (`@noblock extern
	// "c" fn(...)`), as the checker's Effect bits; part of identity.
	Effects uint8
	// Plain marks the type of a value with no environment: a named
	// function, or a closure without captures. Such a value is
	// shareable and copyable; the flag never appears in written types
	// and does not take part in identity.
	Plain bool
	// Shares marks the type of a closure whose environment may cross a
	// task boundary: every capture is shareable, and the closure
	// changes none of them, so tasks that call it at once only read
	// them (SPEC §6.3, #2222). Known at the literal and kept by a let of
	// it, as Plain is; never in written types, not in identity. A Plain
	// value needs no environment and is shareable without it.
	Shares bool
}

// EffectsString spells the effects of a C function pointer type as
// they are written before it, each followed by a space, leaving out
// those another implies: @realtime implies @nopanic and @noblock, and
// @nopanic implies @noalloc. The bits are the checker's Effect.
func EffectsString(e uint8) string {
	const noBlock, noAlloc, noPanic, realtime = 1, 2, 4, 8
	var sb strings.Builder
	if e&realtime != 0 {
		sb.WriteString("@realtime ")
		e &^= noBlock | noPanic | noAlloc
	}
	if e&noPanic != 0 {
		sb.WriteString("@nopanic ")
		e &^= noAlloc
	}
	if e&noAlloc != 0 {
		sb.WriteString("@noalloc ")
	}
	if e&noBlock != 0 {
		sb.WriteString("@noblock ")
	}
	return sb.String()
}

// AsPlain is the signature marked Plain.
func (s *Signature) AsPlain() *Signature {
	c := *s
	c.Plain = true
	return &c
}

// FnFlagsCover reports whether a value of type have may stand where
// want is wanted as far as the flags of its function types go: at each
// function type in want, a Plain one asks a value with no environment
// (Plain, or a C function pointer) and a Shares one a value whose
// environment may cross (Plain or Shares). Identical ignores the
// flags; a join of two branches takes the type that covers the other,
// so that a closure with an environment is never given a type that
// says it has none (#2222, and the Plain join main's review found).
// want and have are Identical but for the flags.
func FnFlagsCover(want, have Type) bool {
	switch w := want.(type) {
	case *Signature:
		h, ok := have.(*Signature)
		if !ok {
			return true
		}
		hPlain := h.Plain || h.Extern != ""
		switch {
		case w.Plain && !hPlain:
			return false
		case w.Shares && !hPlain && !h.Shares:
			return false
		}
		if w.Result != nil && h.Result != nil {
			return FnFlagsCover(w.Result, h.Result)
		}
		return true
	case *Tuple:
		h, ok := have.(*Tuple)
		if !ok || len(h.Elems) != len(w.Elems) {
			return true
		}
		for i := range w.Elems {
			if !FnFlagsCover(w.Elems[i], h.Elems[i]) {
				return false
			}
		}
		return true
	case *Array:
		if h, ok := have.(*Array); ok {
			return FnFlagsCover(w.Elem, h.Elem)
		}
	case *Ref:
		if h, ok := have.(*Ref); ok {
			return FnFlagsCover(w.Elem, h.Elem)
		}
	case *Chan:
		if h, ok := have.(*Chan); ok {
			return FnFlagsCover(w.Elem, h.Elem)
		}
	case *Named:
		h, ok := have.(*Named)
		if !ok || len(h.Args) != len(w.Args) {
			return true
		}
		for i := range w.Args {
			if !FnFlagsCover(w.Args[i], h.Args[i]) {
				return false
			}
		}
		return true
	}
	return true
}

// NoShares is t with a Shares signature's mark taken off, when t is
// one: the type a collection literal's elements take from the first
// when none is written, which a later element that may not cross
// tasks must fit as well (#2222, main's review of #2247).
func NoShares(t Type) Type {
	if s, ok := t.(*Signature); ok && s.Shares {
		c := *s
		c.Shares = false
		return &c
	}
	return t
}

// AsShares is the signature marked Shares.
func (s *Signature) AsShares() *Signature {
	c := *s
	c.Shares = true
	return &c
}

// SignatureBound returns the fn-type bound of the parameter, if any:
// the parameter stands for a function value of that type.
func (tp *TypeParam) SignatureBound() *Signature {
	for _, b := range tp.Bounds {
		if s, ok := b.(*Signature); ok {
			return s
		}
	}
	return nil
}

// Field is a struct field or an enum variant payload field.
type Field struct {
	Name string
	Type Type
	Pub  bool
	Mut  bool  // a mut field of an @arena struct: assigned whole through a borrow (docs/arenas.md)
	Tags []Tag // @tag(KEY, VALUE), in the order written
	// @secret: the value is a key or a secret, which formatting and
	// reflection never reach (SPEC §3.8).
	Secret bool
}

// Tag is @tag(KEY, VALUE) on a field: data only the library that reads
// KEY understands, which reflective code reads as f.tag(KEY).
type Tag struct{ Key, Value string }

// Tag returns the value of the field's tag key, if it has one.
func (f *Field) Tag(key string) (string, bool) {
	for _, t := range f.Tags {
		if t.Key == key {
			return t.Value, true
		}
	}
	return "", false
}

// Struct is the underlying type of a struct declaration.
type Struct struct{ Fields []*Field }

// Variant is one enum variant.
type Variant struct {
	Name   string
	Index  int
	Fields []*Field
	Tags   []Tag // @tag(KEY, VALUE) before the variant, in the order written
}

// Tag returns the value of the variant's tag key, if it has one.
func (v *Variant) Tag(key string) (string, bool) {
	for _, t := range v.Tags {
		if t.Key == key {
			return t.Value, true
		}
	}
	return "", false
}

// Enum is the underlying type of an enum declaration.
type Enum struct{ Variants []*Variant }

// Lookup returns the variant named name, or nil.
func (e *Enum) Lookup(name string) *Variant {
	for _, v := range e.Variants {
		if v.Name == name {
			return v
		}
	}
	return nil
}

// Method is an interface method.
type Method struct {
	Name string
	Sig  *Signature
	// Effects are the checked effects the interface declares on the
	// method (docs/effects.md), as the checker's bits: a call through
	// the interface keeps them, and every type that satisfies the
	// interface must keep them in its method.
	Effects uint8
}

// Interface is the underlying type of an interface declaration. Marker
// names the built-in marker interfaces (copyable, shareable, trivial,
// equatable, hashable, ordered, numeric) that have no methods.
type Interface struct {
	Methods []*Method
	// AssocParams are the interface's associated types, each a type
	// parameter owned by the interface; satisfaction binds them.
	AssocParams map[string]*TypeParam
	AssocOrder  []string
	Marker      string
	// Statics are the functions a type that satisfies the interface
	// declares on itself, `fn Self.decode(...)`: called on a type
	// parameter, not on a value, so an interface that has them bounds
	// type parameters and is not the type of a value. Self stands for
	// the type in their signatures.
	Statics []*Method
	Self    *TypeParam
}

// Static returns the function named name a satisfying type declares on
// itself, or nil.
func (i *Interface) Static(name string) *Method {
	for _, m := range i.Statics {
		if m.Name == name {
			return m
		}
	}
	return nil
}

// Lookup returns the method named name, or nil.
func (i *Interface) Lookup(name string) *Method {
	for _, m := range i.Methods {
		if m.Name == name {
			return m
		}
	}
	return nil
}

// AssocRef is `P.Item` for a type parameter P bound by an interface with
// an associated type Item, as seen inside a generic body.
type AssocRef struct {
	Param *TypeParam
	Name  string
}

// InterfaceBounds are the interface bounds of P.Item in a generic body:
// those its interface declares, type Failure: Error, and those the
// function's where asks, where P.Failure: Error (#1441).
func (ar *AssocRef) InterfaceBounds() []*Named {
	var out []*Named
	for _, bn := range ar.Param.InterfaceBounds() {
		if it, ok := bn.Underlying().(*Interface); ok {
			if ap := it.AssocParams[ar.Name]; ap != nil {
				out = append(out, ap.InterfaceBounds()...)
			}
		}
	}
	for _, b := range ar.Param.AssocBounds[ar.Name] {
		if n, ok := b.(*Named); ok {
			if _, isIface := n.Underlying().(*Interface); isIface {
				out = append(out, n)
			}
		}
	}
	return out
}

// Opaque is the underlying type of a @builtin struct: its layout is the
// runtime's business and the checker knows only its ownership properties.
type Opaque struct {
	Name      string
	Shareable bool
	Copyable  bool
	// Trivial marks a builtin type that is plain bits, copied
	// implicitly as a number is: the prelude's Simd and Mask.
	Trivial bool
}

// TypeParam is a generic parameter. Bounds holds interface types, or one
// basic type for a constant parameter (`N: int`). Assoc records the
// bindings of its associated types from `where P.Item == T`.
type TypeParam struct {
	Name   string
	Index  int
	Bounds []Type
	Assoc  map[string]Type
	// AssocBounds are the bounds `where P.Failure: Error` puts on an
	// associated type of P, beside those its interface declares
	// (#1441).
	AssocBounds map[string][]Type
	// Unit is set for a unit parameter, [U: unit] (docs/units.md): the
	// symbol U stands for in unit expressions, f64[U**2], which is bound
	// to a UnitArg. Such a parameter has no bounds.
	Unit *UnitSym
	// Narrow is the type the parameter is in the arm of a `match type T`
	// that names one, while the checker checks that arm: there T is that
	// type, and Identical says so. Nil everywhere else.
	Narrow Type
}

// IsConst reports whether the parameter is a constant (`N: int`).
func (tp *TypeParam) IsConst() bool {
	if len(tp.Bounds) != 1 {
		return false
	}
	_, ok := tp.Bounds[0].(*Basic)
	return ok
}

// InterfaceBounds returns the named interface bounds of the parameter.
func (tp *TypeParam) InterfaceBounds() []*Named {
	var out []*Named
	for _, b := range tp.Bounds {
		if n, ok := b.(*Named); ok {
			if _, isIface := n.Underlying().(*Interface); isIface {
				out = append(out, n)
			}
		}
	}
	return out
}

// Named is a declared type: struct, enum, interface, or a distinct `type`
// alias. A generic named type has TypeParams; an instance has Args and
// points at its origin.
type Named struct {
	Obj        *TypeName
	TypeParams []*TypeParam
	Args       []Type
	orig       *Named
	underlying Type
	methods    map[string]*Func
	Attrs      map[string]bool
	// Align is the n of @align(n) on a @c struct, 0 without one.
	Align int64
	// Bits is the layout of a @bits struct, nil for any other type
	// (bits.go).
	Bits *BitsLayout
	// Wire is the byte form of a @wire struct, nil for any other type
	// (wire.go).
	Wire *WireLayout
	// Mmio is the register map of an @mmio struct, nil for any other
	// type (mmio.go).
	Mmio *MmioLayout
	// The memos of a generic type, filled as it is read, as code is
	// generated too, and from several goroutines at once where the
	// parallel subtests of a test generate from the Info they share
	// (#2421): an origin's instances, which mu guards; an instance's
	// underlying type, substituted once (Underlying); and the associated
	// types recorded on a type (assoc), which Subst infers for an instance
	// no bound check saw (inferAssoc), also under mu (#2423, main's
	// review). A declared type's underlying type, set while the program
	// is checked, is underlying.
	mu        sync.Mutex
	instances map[string]*Named
	lazy      atomic.Pointer[lazyType]
	assoc     map[string]Type
	assocFns  map[string]*Func // functions declared on the type: T.name(...)
}

// NewNamed creates an uninstantiated named type; its underlying type is set
// later with SetUnderlying.
func NewNamed(obj *TypeName, tparams []*TypeParam) *Named {
	n := &Named{Obj: obj, TypeParams: tparams, methods: map[string]*Func{}, Attrs: map[string]bool{}}
	obj.Type = n
	return n
}

// Origin returns the generic declaration this type instantiates, or itself.
func (n *Named) Origin() *Named {
	if n.orig != nil {
		return n.orig
	}
	return n
}

// SetUnderlying sets the declared underlying type.
func (n *Named) SetUnderlying(t Type) { n.underlying = t }

// lazyType is an instance's underlying type, once substituted.
type lazyType struct{ t Type }

// Underlying returns the underlying type, substituting type arguments for
// an instance. An instance's is substituted once, and published whole:
// two goroutines that both find it missing both substitute, and the
// first one's is the one every reader gets (#2421).
func (n *Named) Underlying() Type {
	if n.orig == nil {
		return n.underlying
	}
	if l := n.lazy.Load(); l != nil {
		return l.t
	}
	u := n.orig.underlying
	if u == nil {
		return nil
	}
	l := &lazyType{t: Subst(u, n.substMap())}
	if !n.lazy.CompareAndSwap(nil, l) {
		if cur := n.lazy.Load(); cur != nil {
			return cur.t
		}
	}
	return l.t
}

func (n *Named) substMap() map[*TypeParam]Type {
	m := map[*TypeParam]Type{}
	for i, tp := range n.Origin().TypeParams {
		if i < len(n.Args) {
			m[tp] = n.Args[i]
		}
	}
	return m
}

// AddMethod attaches a method to the origin type.
func (n *Named) AddMethod(f *Func) { n.Origin().methods[f.Name()] = f }

// AddAssoc declares a function in the type's namespace: T.name(...).
func (n *Named) AddAssocFunc(f *Func) {
	o := n.Origin()
	if o.assocFns == nil {
		o.assocFns = map[string]*Func{}
	}
	o.assocFns[f.Name()] = f
}

// Assoc returns the function named name declared on the type, or nil.
func (n *Named) AssocFunc(name string) *Func { return n.Origin().assocFns[name] }

// Assocs returns the functions declared on the type.
func (n *Named) AssocFuncs() map[string]*Func { return n.Origin().assocFns }

// Method returns the declared method named name on the origin, or nil.
func (n *Named) Method(name string) *Func { return n.Origin().methods[name] }

// Methods returns all declared methods on the origin.
func (n *Named) Methods() map[string]*Func { return n.Origin().methods }

// Instantiate returns the instance of n with the given type arguments,
// creating and caching it. Instances are shared so that pointer identity
// works for identical instantiations, whichever goroutine asks first: the
// origin's map of them is read and written under its mu (#2421: the
// parallel subtests that generate from one Info wrote it at once,
// "fatal error: concurrent map writes").
func (n *Named) Instantiate(args []Type) *Named {
	o := n.Origin()
	if len(args) == 0 {
		return o
	}
	// Plain and Shares are not part of a type's key, nor of Identical;
	// an instance's arguments keep them all the same, so that Box[F] of
	// a closure with captures is not the instance of one without, nor
	// of one that may cross, whose F a join, a copy, an assignment and
	// a bound read (#2249, #2222).
	key := keyList(args, true) + fnMarkKey(args)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.instances == nil {
		o.instances = map[string]*Named{}
	}
	if inst, ok := o.instances[key]; ok {
		return inst
	}
	inst := &Named{Obj: o.Obj, TypeParams: o.TypeParams, Args: args, orig: o, Attrs: o.Attrs}
	o.instances[key] = inst
	return inst
}

// ForgetInstances makes each instance of n's origin made so far take its
// underlying type again from the origin's, at its next use: the checker
// changes a field of a generic type it refuses (#1986), and an instance
// made before must not keep the field as it was.
func (n *Named) ForgetInstances() {
	o := n.Origin()
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, inst := range o.instances {
		inst.lazy.Store(nil)
	}
}

// MethodSig returns f's signature with n's type arguments substituted.
func (n *Named) MethodSig(f *Func) *Signature {
	if n.orig == nil {
		return f.Sig
	}
	return Subst(f.Sig, n.substMap()).(*Signature)
}

// Underlying returns t's underlying type, resolving Named.
func Underlying(t Type) Type {
	for {
		n, ok := t.(*Named)
		if !ok {
			return t
		}
		u := n.Underlying()
		if u == nil {
			return nil
		}
		t = u
	}
}

// ---------------------------------------------------------------------------
// String

func (t *Array) String() string     { return typeString(t, false) }
func (t *Slice) String() string     { return typeString(t, false) }
func (t *Tuple) String() string     { return typeString(t, false) }
func (t *Ref) String() string       { return typeString(t, false) }
func (t *Chan) String() string      { return typeString(t, false) }
func (t *Ptr) String() string       { return typeString(t, false) }
func (t *Signature) String() string { return typeString(t, false) }
func (t *Struct) String() string    { return "struct{...}" }
func (t *Enum) String() string      { return "enum{...}" }
func (t *Interface) String() string { return "interface{...}" }
func (t *AssocRef) String() string  { return t.Param.Name + "." + t.Name }
func (t *Opaque) String() string    { return t.Name }
func (t *TypeParam) String() string { return t.Name }
func (t *Named) String() string     { return typeString(t, false) }

// LongString is t as String writes it but with Option and Result in
// full, wherever they are: Option[int], not int?. Source that is made
// to be compiled in some package uses it, since there a T! would name
// that package's Error rather than the prelude's.
func LongString(t Type) string { return typeString(t, true) }

// typeString writes t, with the short forms of SPEC §1 unless long:
// Option[T] as T?, and Result[T, Error] with the prelude's boxed Error
// as T!. A suffix applies to the whole type to its left, so an Option
// that is the element of []T, [N]T, chan T, ref T, shared T, *T or
// borrow T is written in full there ([]Option[int], since []int? is an
// optional slice), and so is one of a function type, whose result
// would take the suffix.
func typeString(t Type, long bool) string {
	switch t := t.(type) {
	case nil:
		return "?"
	case *Array:
		if t.LenParam != nil {
			return fmt.Sprintf("[%s]%s", t.LenParam.Name, elemString(t.Elem, long))
		}
		if t.Pending != nil {
			return fmt.Sprintf("[%s]%s", t.Pending.Name, elemString(t.Elem, long))
		}
		return fmt.Sprintf("[%d]%s", t.Len, elemString(t.Elem, long))
	case *Slice:
		return "[]" + elemString(t.Elem, long)
	case *Tuple:
		return "(" + typeListOf(t.Elems, long) + ")"
	case *Ref:
		if t.Mut {
			// A shared T, which is spelled so (#608 step 12); `ref mut`
			// is its old spelling.
			return "shared " + elemString(t.Elem, long)
		}
		return "ref " + elemString(t.Elem, long)
	case *Chan:
		return "chan " + elemString(t.Elem, long)
	case *Ptr:
		if t.Arena {
			return "borrow " + elemString(t.Elem, long)
		}
		if t.Mut {
			return "*mut " + elemString(t.Elem, long)
		}
		return "*" + elemString(t.Elem, long)
	case *Signature:
		var sb strings.Builder
		sb.WriteString(EffectsString(t.Effects))
		if t.Extern != "" {
			fmt.Fprintf(&sb, "extern %q ", t.Extern)
		}
		sb.WriteString("fn(")
		for i, p := range t.Params {
			if i > 0 {
				sb.WriteString(", ")
			}
			if p.Mode != ast.Borrow {
				sb.WriteString(p.Mode.String() + " ")
			}
			sb.WriteString(typeString(p.Type, long))
		}
		if t.Variadic {
			sb.WriteString(", ...")
		}
		sb.WriteString(")")
		if t.Result != nil {
			sb.WriteString(" -> ")
			if t.ResultMut {
				sb.WriteString("mut ")
			} else if t.ResultBorrow && !IsArenaView(t.Result) {
				// borrow Node and Option[borrow Node] say so themselves.
				sb.WriteString("borrow ")
			}
			sb.WriteString(typeString(t.Result, long))
		}
		return sb.String()
	case *Named:
		if !long {
			if suffix, elem := shortForm(t); suffix != "" {
				return typeString(elem, false) + suffix
			}
		}
		return namedString(t, long)
	}
	return t.String()
}

// namedString is a named type with its arguments, in full at the top.
func namedString(t *Named, long bool) string {
	s := t.Obj.Name()
	if t.Obj.Pkg != nil && t.Obj.Pkg.Name != "prelude" && !t.Obj.Pkg.IsMain {
		s = t.Obj.Pkg.Name + "." + s
	}
	if len(t.Args) > 0 {
		s += "[" + typeListOf(t.Args, long) + "]"
	}
	return s
}

// elemString is the element of a prefix type, an Option or a Result
// written in full when its short form would take in the prefix.
func elemString(t Type, long bool) string {
	if n, ok := t.(*Named); ok && !long {
		if suffix, _ := shortForm(n); suffix != "" {
			return namedString(n, false)
		}
	}
	return typeString(t, long)
}

// shortForm says how n is written short: "?" and its element for an
// Option, "!" and its value for a Result of the prelude's Error, and ""
// for anything else, a function type's Option among them.
func shortForm(n *Named) (string, Type) {
	if n.Obj == nil || n.Obj.Pkg == nil || n.Obj.Pkg.Name != "prelude" || len(n.Args) == 0 {
		return "", nil
	}
	if _, ok := n.Args[0].(*Signature); ok {
		return "", nil
	}
	switch n.Obj.Name() {
	case "Option":
		if len(n.Args) == 1 {
			return "?", n.Args[0]
		}
	case "Result":
		if len(n.Args) == 2 {
			if e, ok := n.Args[1].(*Named); ok && len(e.Args) == 0 && e.Obj != nil && e.Obj.Name() == "Error" && e.Obj.Pkg != nil && e.Obj.Pkg.Name == "prelude" {
				return "!", n.Args[0]
			}
		}
	}
	return "", nil
}

// KeyString returns a string that identifies t's representation,
// distinguishing type parameters by identity. Two types with the same
// key are identical but for their units, which are erased
// (docs/units.md): []f64[m] and []f64 are one type to a backend.
func KeyString(t Type) string { return keyString(t, false) }

// UnitKeyString is KeyString with units told apart: List[f64[m]] and
// List[f64[s]] have two.
func UnitKeyString(t Type) string { return keyString(t, true) }

// keyList is like typeListString but distinguishes type parameters by
// identity, so Option[T] for two different Ts are different instances.
func keyList(ts []Type, units bool) string {
	parts := make([]string, len(ts))
	for i, t := range ts {
		parts[i] = keyString(t, units)
	}
	return strings.Join(parts, ",")
}

// fnMarkKey tells apart, for an instance's key, arguments that differ
// only in the Plain or Shares marks of the function types they hold: a
// mark for each function type, in order, and "" when none is marked
// (#2249, #2222).
func fnMarkKey(args []Type) string {
	var sb strings.Builder
	var walk func(t Type, seen map[*Named]bool)
	walk = func(t Type, seen map[*Named]bool) {
		switch x := t.(type) {
		case *Signature:
			switch {
			case x.Plain:
				sb.WriteByte('P')
			case x.Shares:
				sb.WriteByte('S')
			default:
				sb.WriteByte('-')
			}
			if x.Result != nil {
				walk(x.Result, seen)
			}
		case *Tuple:
			for _, e := range x.Elems {
				walk(e, seen)
			}
		case *Array:
			walk(x.Elem, seen)
		case *Ref:
			walk(x.Elem, seen)
		case *Chan:
			walk(x.Elem, seen)
		case *Named:
			if seen[x] {
				return
			}
			seen[x] = true
			for _, a := range x.Args {
				walk(a, seen)
			}
		}
	}
	for _, a := range args {
		walk(a, map[*Named]bool{})
	}
	if !strings.ContainsAny(sb.String(), "PS") {
		return ""
	}
	return "|" + sb.String()
}

// keyString is KeyString, and with units set it tells types apart by
// their units as well: what the checker's instances are keyed by, since
// List[f64[m]] and List[f64[s]] are two types to it.
func keyString(t Type, units bool) string {
	switch x := t.(type) {
	case *Basic:
		if units && len(x.Unit) > 0 {
			return x.Name + "[" + unitKey(x.Unit) + "]"
		}
		return x.Name
	case *UnitArg:
		if units {
			return "[" + unitKey(x.Vec) + "]"
		}
		return "1"
	case *TypeParam:
		return fmt.Sprintf("%s@%p", x.Name, x)
	case *AssocRef:
		return keyString(x.Param, units) + "." + x.Name
	case *Named:
		s := x.Obj.Name()
		if x.Obj.Pkg != nil {
			s = x.Obj.Pkg.Path + "." + s
		}
		if len(x.Args) > 0 {
			s += "[" + keyList(x.Args, units) + "]"
		}
		return s
	case *Array:
		if x.LenParam != nil {
			return "[" + keyString(x.LenParam, units) + "]" + keyString(x.Elem, units)
		}
		if x.Pending != nil {
			return fmt.Sprintf("[%p]%s", x.Pending, keyString(x.Elem, units))
		}
		return fmt.Sprintf("[%d]%s", x.Len, keyString(x.Elem, units))
	case *Slice:
		return "[]" + keyString(x.Elem, units)
	case *Tuple:
		return "(" + keyList(x.Elems, units) + ")"
	case *Ref:
		if x.Mut {
			return "ref mut " + keyString(x.Elem, units)
		}
		return "ref " + keyString(x.Elem, units)
	case *Chan:
		return "chan " + keyString(x.Elem, units)
	case *Ptr:
		if x.Arena {
			return "borrow " + keyString(x.Elem, units)
		}
		if x.Mut {
			return "*mut " + keyString(x.Elem, units)
		}
		return "*" + keyString(x.Elem, units)
	case *Signature:
		var sb strings.Builder
		if x.Effects != 0 {
			fmt.Fprintf(&sb, "eff%d.", x.Effects)
		}
		if x.Extern != "" {
			sb.WriteString("extern." + x.Extern + ".")
		}
		sb.WriteString("fn(")
		for i, p := range x.Params {
			if i > 0 {
				sb.WriteString(",")
			}
			sb.WriteString(p.Mode.String() + " " + keyString(p.Type, units))
		}
		if x.Variadic {
			sb.WriteString(",...")
		}
		sb.WriteString(")")
		if x.Result != nil {
			sb.WriteString("->" + keyString(x.Result, units))
		}
		return sb.String()
	case nil:
		return "?"
	}
	return t.String()
}

// unitKey spells a unit telling unit parameters apart by identity, as
// keyString does type parameters: the U of two functions are two units.
func unitKey(v UnitVec) string {
	var sb strings.Builder
	for _, t := range v {
		fmt.Fprintf(&sb, "%s@%p^%d,", t.Base.Name(), t.Base, t.Exp)
	}
	return sb.String()
}

func typeListString(ts []Type) string { return typeListOf(ts, false) }

func typeListOf(ts []Type, long bool) string {
	parts := make([]string, len(ts))
	for i, t := range ts {
		if t == nil {
			parts[i] = "?"
		} else {
			parts[i] = typeString(t, long)
		}
	}
	return strings.Join(parts, ", ")
}

// ---------------------------------------------------------------------------
// Identity

// Identical reports whether a and b are the same type.
func Identical(a, b Type) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if p, ok := a.(*TypeParam); ok && p.Narrow != nil {
		return Identical(p.Narrow, b)
	}
	if p, ok := b.(*TypeParam); ok && p.Narrow != nil {
		return Identical(a, p.Narrow)
	}
	switch x := a.(type) {
	case *Basic:
		y, ok := b.(*Basic)
		return ok && x.Kind == y.Kind && x.Unit.Equal(y.Unit)
	case *Named:
		y, ok := b.(*Named)
		if !ok || x.Origin() != y.Origin() || len(x.Args) != len(y.Args) {
			return false
		}
		for i := range x.Args {
			if !Identical(x.Args[i], y.Args[i]) {
				return false
			}
		}
		return true
	case *Array:
		y, ok := b.(*Array)
		return ok && x.Len == y.Len && x.LenParam == y.LenParam && x.Pending == y.Pending && Identical(x.Elem, y.Elem)
	case *Slice:
		y, ok := b.(*Slice)
		return ok && Identical(x.Elem, y.Elem)
	case *Tuple:
		y, ok := b.(*Tuple)
		if !ok || len(x.Elems) != len(y.Elems) {
			return false
		}
		for i := range x.Elems {
			if !Identical(x.Elems[i], y.Elems[i]) {
				return false
			}
		}
		return true
	case *Ref:
		y, ok := b.(*Ref)
		return ok && x.Mut == y.Mut && Identical(x.Elem, y.Elem)
	case *Chan:
		y, ok := b.(*Chan)
		return ok && Identical(x.Elem, y.Elem)
	case *Ptr:
		y, ok := b.(*Ptr)
		return ok && x.Mut == y.Mut && x.Arena == y.Arena && Identical(x.Elem, y.Elem)
	case *Signature:
		y, ok := b.(*Signature)
		if !ok || len(x.Params) != len(y.Params) || x.ResultBorrow != y.ResultBorrow || x.ResultMut != y.ResultMut || x.Extern != y.Extern || x.Variadic != y.Variadic || x.Effects != y.Effects {
			return false
		}
		for i := range x.Params {
			if x.Params[i].Mode != y.Params[i].Mode || !Identical(x.Params[i].Type, y.Params[i].Type) {
				return false
			}
		}
		return (x.Result == nil) == (y.Result == nil) && (x.Result == nil || Identical(x.Result, y.Result))
	case *TypeParam:
		return a == b
	case *AssocRef:
		y, ok := b.(*AssocRef)
		return ok && x.Param == y.Param && x.Name == y.Name
	case *Opaque:
		y, ok := b.(*Opaque)
		return ok && x.Name == y.Name
	case *Interface:
		return a == b
	case *Struct, *Enum:
		return a == b
	case *ConstValue:
		// The 4 of Simd[f32, 4], written in two places, is one constant.
		y, ok := b.(*ConstValue)
		return ok && x.Same(y)
	case *UnitArg:
		y, ok := b.(*UnitArg)
		return ok && x.Vec.Equal(y.Vec)
	}
	return false
}

// ---------------------------------------------------------------------------
// Substitution

// Subst replaces type parameters in t according to m. Types containing no
// parameters are returned unchanged.
func Subst(t Type, m map[*TypeParam]Type) Type {
	if len(m) == 0 || t == nil {
		return t
	}
	switch x := t.(type) {
	case *Basic:
		if v, ok := SubstUnit(x.Unit, m); ok {
			return WithUnit(x, v)
		}
		return t
	case *UnitArg:
		if v, ok := SubstUnit(x.Vec, m); ok {
			return &UnitArg{Vec: v}
		}
		return t
	case *Opaque:
		return t
	case *TypeParam:
		if r, ok := m[x]; ok {
			return r
		}
		return t
	case *AssocRef:
		if r, ok := m[x.Param]; ok {
			// The parameter was bound to a concrete type; look up its
			// associated type through the bound.
			if a := x.Param.Assoc[x.Name]; a != nil {
				return Subst(a, m)
			}
			if n, ok := r.(*Named); ok {
				if b := AssocOf(n, x.Name); b != nil {
					return b
				}
				if b := inferAssoc(n, x.Param, x.Name); b != nil {
					return b
				}
			}
			if tp, ok := r.(*TypeParam); ok {
				return &AssocRef{Param: tp, Name: x.Name}
			}
		}
		return t
	case *Named:
		if len(x.Args) == 0 {
			return t
		}
		args := make([]Type, len(x.Args))
		changed := false
		for i, a := range x.Args {
			args[i] = Subst(a, m)
			if args[i] != a {
				changed = true
			}
		}
		if !changed {
			return t
		}
		return x.Origin().Instantiate(args)
	case *Array:
		if x.LenParam != nil {
			if r, ok := m[x.LenParam]; ok {
				if c, ok := r.(*ConstValue); ok {
					return &Array{Len: c.Val, Elem: Subst(x.Elem, m)}
				}
				if tp, ok := r.(*TypeParam); ok {
					return &Array{Len: -1, LenParam: tp, Elem: Subst(x.Elem, m)}
				}
			}
		}
		a := &Array{Len: x.Len, LenParam: x.LenParam, Elem: Subst(x.Elem, m), Pending: x.Pending}
		if a.Pending != nil {
			a.Pending.Arrays = append(a.Pending.Arrays, a)
		}
		return a
	case *Slice:
		return &Slice{Elem: Subst(x.Elem, m)}
	case *Tuple:
		if len(x.Elems) == 0 {
			return t
		}
		es := make([]Type, len(x.Elems))
		for i, e := range x.Elems {
			es[i] = Subst(e, m)
		}
		return &Tuple{Elems: es}
	case *Ref:
		return &Ref{Mut: x.Mut, Elem: Subst(x.Elem, m)}
	case *Chan:
		return &Chan{Elem: Subst(x.Elem, m)}
	case *Ptr:
		return &Ptr{Mut: x.Mut, Arena: x.Arena, Elem: Subst(x.Elem, m)}
	case *Signature:
		s := &Signature{Extern: x.Extern, Effects: x.Effects, TypeParams: x.TypeParams, ResultBorrow: x.ResultBorrow, ResultMut: x.ResultMut, From: x.From, Variadic: x.Variadic, Plain: x.Plain, Shares: x.Shares}
		if x.Recv != nil {
			s.Recv = &Param{Name: x.Recv.Name, Mode: x.Recv.Mode, Type: Subst(x.Recv.Type, m)}
		}
		for _, p := range x.Params {
			s.Params = append(s.Params, &Param{Name: p.Name, Mode: p.Mode, Type: Subst(p.Type, m), Variadic: p.Variadic, Default: p.Default})
		}
		if x.Result != nil {
			s.Result = Subst(x.Result, m)
		}
		return s
	case *Struct:
		st := &Struct{}
		for _, f := range x.Fields {
			st.Fields = append(st.Fields, &Field{Name: f.Name, Pub: f.Pub, Type: Subst(f.Type, m), Tags: f.Tags, Secret: f.Secret, Mut: f.Mut})
		}
		return st
	case *Enum:
		en := &Enum{}
		for _, v := range x.Variants {
			nv := &Variant{Name: v.Name, Index: v.Index, Tags: v.Tags}
			for _, f := range v.Fields {
				nv.Fields = append(nv.Fields, &Field{Name: f.Name, Pub: f.Pub, Type: Subst(f.Type, m), Tags: f.Tags, Secret: f.Secret, Mut: f.Mut})
			}
			en.Variants = append(en.Variants, nv)
		}
		return en
	case *Interface:
		it := &Interface{AssocParams: x.AssocParams, AssocOrder: x.AssocOrder, Marker: x.Marker, Self: x.Self}
		for _, me := range x.Methods {
			it.Methods = append(it.Methods, &Method{Name: me.Name, Sig: Subst(me.Sig, m).(*Signature)})
		}
		for _, me := range x.Statics {
			it.Statics = append(it.Statics, &Method{Name: me.Name, Sig: Subst(me.Sig, m).(*Signature)})
		}
		return it
	}
	return t
}

// ConstValue is the binding of a constant type parameter (`N: int`,
// `M: u64`). A value that fits an int64 is Val, and Big is nil; one
// that does not, past 2^63 - 1 for a u64 or an i128 or u128, is Big,
// and Val is 0. Lengths and lanes, which are small, read Val; a value
// reads Int.
type ConstValue struct {
	Val int64
	Big *big.Int
}

// NewConst is the ConstValue of n, Val when n fits an int64.
func NewConst(n *big.Int) *ConstValue {
	if n.IsInt64() {
		return &ConstValue{Val: n.Int64()}
	}
	return &ConstValue{Big: new(big.Int).Set(n)}
}

// Int is the value, whatever its width.
func (c *ConstValue) Int() *big.Int {
	if c.Big != nil {
		return new(big.Int).Set(c.Big)
	}
	return big.NewInt(c.Val)
}

// Same reports whether c and o are one constant.
func (c *ConstValue) Same(o *ConstValue) bool {
	if c.Big == nil && o.Big == nil {
		return c.Val == o.Val
	}
	return c.Int().Cmp(o.Int()) == 0
}

func (c *ConstValue) String() string {
	if c.Big != nil {
		return c.Big.String()
	}
	return fmt.Sprint(c.Val)
}

// AssocOf returns the concrete associated type named name of a type that
// satisfies an interface declaring it, found by looking at the type's
// `next`-style method results. It is resolved by the checker, which
// records bindings here.
func AssocOf(n *Named, name string) Type {
	// An instantiation has its own: Mapped[RangeIter, int] and
	// Mapped[RangeIter, string] yield different items. Instances are
	// canonical (Instantiate), so the record is found again.
	// Under each one's mu, the instance's and then the origin's, one at
	// a time: Subst records an associated type it infers as it generates
	// (inferAssoc), from several goroutines at once (#2423, main's
	// review).
	if t, ok := n.assocLookup(name); ok {
		return t
	}
	t, _ := n.Origin().assocLookup(name)
	return t
}

// assocLookup is n's own record of name, under n's mu.
func (n *Named) assocLookup(name string) (Type, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, ok := n.assoc[name]
	return t, ok
}

// inferAssoc finds the associated type name of n, a type p was bound
// to, from n's methods, as the checker's bound check does when it sees
// n passed for p: the type unified with name in the signature of each
// method of p's bound that declares it. A type reached only through a
// result, Tape[Host[f64]] of a function returning Tape[Host[T]], has
// had no bound check of its own. Recorded on n.
func inferAssoc(n *Named, p *TypeParam, name string) Type {
	for _, bn := range p.InterfaceBounds() {
		it, ok := bn.Underlying().(*Interface)
		if !ok {
			continue
		}
		ap := it.AssocParams[name]
		if ap == nil {
			continue
		}
		binds := map[*TypeParam]Type{}
		for _, m := range it.Methods {
			f := n.Method(m.Name)
			if f == nil {
				return nil
			}
			have := n.MethodSig(f)
			if len(have.Params) != len(m.Sig.Params) {
				return nil
			}
			for i := range m.Sig.Params {
				Unify(m.Sig.Params[i].Type, have.Params[i].Type, binds)
			}
			if m.Sig.Result != nil && have.Result != nil {
				Unify(m.Sig.Result, have.Result, binds)
			}
		}
		if b, ok := binds[ap]; ok {
			for an, aq := range it.AssocParams {
				if v, ok := binds[aq]; ok {
					n.SetAssoc(an, v)
				}
			}
			return b
		}
	}
	return nil
}

// SetAssoc records a concrete associated type on a named type, on the
// instantiation when it is one.
func (n *Named) SetAssoc(name string, t Type) {
	o := n
	if len(n.Args) == 0 {
		o = n.Origin()
	}
	// Under o's mu: inferAssoc records here while code is generated, from
	// several goroutines at once (AssocOf). No caller holds a mu: the one
	// region that does, Instantiate's, makes a Named and records it, and
	// substitutes nothing.
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.assoc == nil {
		o.assoc = map[string]Type{}
	}
	o.assoc[name] = t
}

// ---------------------------------------------------------------------------
// Unification (type argument inference)

// boundToItself reports whether p's bind in binds, followed from type
// parameter to type parameter, comes back to one already seen: p bound
// to p, or to U bound to p. A generic function's call of itself binds
// its T to T, and so does a closure typed against fn(T) -> T before T
// is known.
func boundToItself(p *TypeParam, binds map[*TypeParam]Type) bool {
	seen := map[*TypeParam]bool{p: true}
	t := binds[p]
	for {
		tp, ok := t.(*TypeParam)
		if !ok {
			return false
		}
		if seen[tp] {
			return true
		}
		seen[tp] = true
		next, ok := binds[tp]
		if !ok {
			return false
		}
		t = next
	}
}

// Unify matches pattern against actual, binding type parameters in binds.
// It reports whether the two can be made identical.
func Unify(pattern, actual Type, binds map[*TypeParam]Type) bool {
	if pattern == nil || actual == nil {
		return pattern == actual
	}
	switch p := pattern.(type) {
	case *TypeParam:
		if b, ok := binds[p]; ok {
			if ab, ok := actual.(*Basic); ok && ab.IsUntyped() {
				return true
			}
			if Identical(b, actual) {
				return true
			}
			if boundToItself(p, binds) {
				// T bound to T, or to a parameter bound back to it: the
				// bind says no more than T, so chasing it never ends
				// (#2172). Identical above was the whole test.
				return false
			}
			return Unify(b, actual, binds)
		}
		if ab, ok := actual.(*Basic); ok && ab.IsUntyped() {
			actual = Default(ab)
		}
		binds[p] = actual
		return true
	case *Basic:
		a, ok := actual.(*Basic)
		if !ok {
			return false
		}
		if p.Unit.HasParam() {
			// f64[U**2] against f64[m**2] binds U to m: matching, not
			// solving (docs/units.md). A constant with no unit binds
			// nothing; the call takes U from another argument, or 1.
			if a.IsUntyped() {
				if !representable(WithUnit(a, nil), WithUnit(p, nil)) {
					return false
				}
				if len(a.Unit) == 0 {
					return true
				}
			} else if a.Kind != p.Kind {
				return false
			}
			_, _, ok := MatchUnit(p.Unit, a.Unit, binds)
			return ok
		}
		if a.IsUntyped() {
			return representable(a, p)
		}
		return a.Kind == p.Kind && a.Unit.Equal(p.Unit)
	case *UnitArg:
		a, ok := actual.(*UnitArg)
		if !ok {
			return false
		}
		if p.Vec.HasParam() {
			// Vec3[U] against Vec3[m]: matched as f64[U] against f64[m].
			_, _, ok := MatchUnit(p.Vec, a.Vec, binds)
			return ok
		}
		return a.Vec.Equal(p.Vec)
	case *ConstValue:
		a, ok := actual.(*ConstValue)
		return ok && a.Same(p)
	case *Named:
		a, ok := actual.(*Named)
		if !ok || a.Origin() != p.Origin() || len(a.Args) != len(p.Args) {
			return false
		}
		for i := range p.Args {
			if !Unify(p.Args[i], a.Args[i], binds) {
				return false
			}
		}
		return true
	case *Array:
		a, ok := actual.(*Array)
		if !ok || !Unify(p.Elem, a.Elem, binds) {
			return false
		}
		if p.LenParam != nil {
			if a.LenParam != nil {
				// The length is itself a constant parameter, of the
				// generic function the call is written in: passed on.
				binds[p.LenParam] = a.LenParam
				return true
			}
			binds[p.LenParam] = &ConstValue{Val: a.Len}
			return true
		}
		return p.Len == a.Len && a.LenParam == nil
	case *Slice:
		a, ok := actual.(*Slice)
		return ok && Unify(p.Elem, a.Elem, binds)
	case *Tuple:
		a, ok := actual.(*Tuple)
		if !ok || len(a.Elems) != len(p.Elems) {
			return false
		}
		for i := range p.Elems {
			if !Unify(p.Elems[i], a.Elems[i], binds) {
				return false
			}
		}
		return true
	case *Ref:
		a, ok := actual.(*Ref)
		return ok && a.Mut == p.Mut && Unify(p.Elem, a.Elem, binds)
	case *Chan:
		a, ok := actual.(*Chan)
		return ok && Unify(p.Elem, a.Elem, binds)
	case *Ptr:
		a, ok := actual.(*Ptr)
		return ok && a.Mut == p.Mut && Unify(p.Elem, a.Elem, binds)
	case *Signature:
		a, ok := actual.(*Signature)
		if !ok || len(a.Params) != len(p.Params) || a.Variadic != p.Variadic {
			return false
		}
		for i := range p.Params {
			if !Unify(p.Params[i].Type, a.Params[i].Type, binds) {
				return false
			}
		}
		if (p.Result == nil) != (a.Result == nil) {
			return false
		}
		return p.Result == nil || Unify(p.Result, a.Result, binds)
	case *AssocRef:
		// Bind through the parameter's associated type if known.
		if t := p.Param.Assoc[p.Name]; t != nil {
			return Unify(t, actual, binds)
		}
		if b, ok := binds[p.Param]; ok {
			if n, ok := b.(*Named); ok {
				if t := AssocOf(n, p.Name); t != nil {
					return Identical(t, actual)
				}
			}
		}
		return true
	}
	return Identical(pattern, actual)
}

// Default returns the default type of an untyped constant kind.
func Default(b *Basic) Type {
	var d *Basic
	switch b.Kind {
	case UntypedInt:
		d = Typ[Int]
	case UntypedFloat:
		d = Typ[Float]
	case UntypedRune:
		d = Typ[Rune]
	default:
		return b
	}
	// A constant with a unit, 9.81 * m, keeps it in the type it takes.
	return WithUnit(d, b.Unit)
}

// representable reports whether an untyped constant kind can become the
// basic type target.
func representable(untyped, target *Basic) bool {
	switch untyped.Kind {
	case UntypedInt:
		return target.IsNumeric() || target.Kind == Rune
	case UntypedFloat:
		return target.IsFloat()
	case UntypedNil:
		return false
	case UntypedRune:
		return target.Kind == Rune || target.Kind == U8
	}
	return untyped.Kind == target.Kind
}

// Representable reports whether an untyped constant of kind k can take
// type t.
func Representable(k *Basic, t Type) bool {
	switch u := Underlying(t).(type) {
	case *Basic:
		// A constant with a unit takes a type with the same unit only;
		// a bare one takes any unit the context wants (docs/units.md).
		if len(k.Unit) > 0 && !k.Unit.Equal(u.Unit) {
			return false
		}
		return representable(k, u)
	case *Ptr:
		return k.Kind == UntypedNil
	}
	return false
}

// ---------------------------------------------------------------------------
// Ownership predicates (SPEC §2, §6.3)

// IsTrivial reports whether values of t copy implicitly: scalars and
// aggregates of scalars, raw pointers, and function values.
func IsTrivial(t Type) bool { return isTrivial(t, map[*Named]bool{}) }

func isTrivial(t Type, seen map[*Named]bool) bool {
	switch x := t.(type) {
	case *Basic:
		return x.Kind != String && x.Kind != Bytes
	case *Ptr:
		return true
	case *Signature:
		// A closure owns its captured environment; a C function pointer is
		// a plain scalar.
		return x.Extern != ""
	case *Slice:
		// A slice is a borrow; copying the view is free. Ownership tracking
		// treats it as borrowed regardless.
		return true
	case *FieldHandle, *VariantHandle:
		// Never a value at run time: a name for the field or the
		// variant a round of an unrolled loop is about.
		return true
	case *Array:
		return isTrivial(x.Elem, seen)
	case *Tuple:
		for _, e := range x.Elems {
			if !isTrivial(e, seen) {
				return false
			}
		}
		return true
	case *Opaque:
		return x.Trivial
	case *Ref, *Chan, *Interface:
		return false
	case *TypeParam, *AssocRef:
		// Every type that is numeric is a number, or a named one.
		return hasMarker(x, "trivial") || hasMarker(x, "numeric")
	case *Named:
		if seen[x] {
			return true
		}
		seen[x] = true
		// A destructor makes the value an owner whatever it is made of:
		// a struct around a C pointer is moved, and dropped once.
		if x.Method("drop") != nil {
			return false
		}
		// A recursive value keeps a field in a counted cell (BoxedField):
		// copying it counts, and dropping it releases.
		if HasBoxedFields(x) {
			return false
		}
		return isTrivial(x.Underlying(), seen)
	case *Struct:
		for _, f := range x.Fields {
			if !isTrivial(f.Type, seen) {
				return false
			}
		}
		return true
	case *Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if !isTrivial(f.Type, seen) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// IsShareable reports whether a value of t may cross a task boundary.
func IsShareable(t Type) bool { return isShareable(t, map[*Named]bool{}) }

func isShareable(t Type, seen map[*Named]bool) bool {
	switch x := t.(type) {
	case *Basic:
		return true
	case *Ptr:
		return false
	case *Signature:
		return x.Plain || x.Shares
	case *Slice:
		return false // a borrow never crosses
	case *Array:
		return isShareable(x.Elem, seen)
	case *Tuple:
		for _, e := range x.Elems {
			if !isShareable(e, seen) {
				return false
			}
		}
		return true
	case *Ref:
		return !x.Mut && isShareable(x.Elem, seen)
	case *Chan:
		return isShareable(x.Elem, seen)
	case *Opaque:
		return x.Shareable
	case *Interface:
		return false
	case *TypeParam, *AssocRef:
		return hasMarker(x, "shareable") || hasMarker(x, "numeric")
	case *Named:
		if seen[x] {
			return true
		}
		seen[x] = true
		if _, opaque := x.Underlying().(*Opaque); opaque {
			// A builtin collection, List[T] or Map[K, V], holds its
			// arguments: it crosses a task only when they do (#1504).
			// A struct's own fields decide for it, below, so a type
			// parameter no field holds, ffi.Handle[T]'s, does not.
			for _, a := range x.Args {
				switch a.(type) {
				case *ConstValue, *UnitArg:
					continue
				}
				if !isShareable(a, seen) {
					return false
				}
			}
		}
		if x.Attrs["shareable"] {
			return true
		}
		return isShareable(x.Underlying(), seen)
	case *Struct:
		for _, f := range x.Fields {
			if !isShareable(f.Type, seen) {
				return false
			}
		}
		return true
	case *Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if !isShareable(f.Type, seen) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// ConsumingMethod is the name of a method of the interface t that
// takes its receiver, `fn close(own)`, or "": through an interface
// value it takes the value out of its box and frees the box, so a
// value of such an interface is not copyable, since its copies would
// share the one box.
func ConsumingMethod(t Type) string {
	n, ok := t.(*Named)
	if !ok {
		return ""
	}
	it, ok := n.Underlying().(*Interface)
	if !ok {
		return ""
	}
	for _, m := range it.Methods {
		if m.Sig != nil && m.Sig.Recv != nil && m.Sig.Recv.Mode == ast.Own {
			return m.Name
		}
	}
	return ""
}

// IsCopyable reports whether t supports an explicit copy().
func IsCopyable(t Type) bool { return isCopyable(t, map[*Named]bool{}) }

func isCopyable(t Type, seen map[*Named]bool) bool {
	switch x := t.(type) {
	case *Basic, *Ptr, *Slice, *Ref, *Chan, *Interface:
		return true
	case *Signature:
		return x.Extern != "" || x.Plain
	case *Array:
		return isCopyable(x.Elem, seen)
	case *Tuple:
		for _, e := range x.Elems {
			if !isCopyable(e, seen) {
				return false
			}
		}
		return true
	case *Opaque:
		return x.Copyable
	case *TypeParam, *AssocRef:
		return hasMarker(x, "copyable") || hasMarker(x, "trivial") || hasMarker(x, "numeric")
	case *Named:
		if seen[x] {
			return true
		}
		seen[x] = true
		// A copy of an interface value shares its box, which a method
		// that takes the value out of it needs to own alone.
		if ConsumingMethod(x) != "" {
			return false
		}
		// A list or a map is copied with its elements: one that holds
		// what cannot be copied cannot be copied either.
		if o, ok := x.Underlying().(*Opaque); ok && (o.Name == "List" || o.Name == "Map") {
			for _, a := range x.Args {
				if !isCopyable(a, seen) {
					return false
				}
			}
		}
		// A copy made field by field would run the destructor twice over
		// one resource.
		if x.Method("drop") != nil {
			return false
		}
		return isCopyable(x.Underlying(), seen)
	case *Struct:
		for _, f := range x.Fields {
			if !isCopyable(f.Type, seen) {
				return false
			}
		}
		return true
	case *Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if !isCopyable(f.Type, seen) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// IsValue reports whether t is a value (SPEC §2.1, #608 step 9): a type
// that behaves as a copy wherever it goes, so that assigning, passing,
// returning or storing it copies it implicitly, and the source stays
// usable. It is a copyable type made only of values: the numbers, bool,
// rune, string, bytes, channels, plain function values, and the lists,
// maps, structs, enums, tuples, arrays, Options and Results of values.
// What is not one moves:
//
//   - a resource, a type with a destructor or one that holds a type
//     with one, Secret included (a key is never copied implicitly);
//   - a ref and the counted handles of std (sync's Mutex, AtomicInt
//     and WaitGroup, a task scope's node, the simulator's network),
//     copied with .copy() until step 12 makes them shared handles;
//   - a slice, a borrow, and a raw pointer;
//   - a C string, which owns C memory;
//   - a strbuf, whose copy allocates;
//   - an interface value, whose box may hold a resource;
//   - a type parameter, unless bounded copyable.
func IsValue(t Type) bool { return isValue(t, map[*Named]bool{}, false) }

// IsCopiedWhereTaken reports whether t is copied implicitly where
// ownership is taken: a value, or a type made of values and shared T
// handles (#608 step 12, part 2), whose copy copies each handle, an
// increment, and reaches the same objects. A ref T is not copied so.
func IsCopiedWhereTaken(t Type) bool { return isValue(t, map[*Named]bool{}, true) }

func isValue(t Type, seen map[*Named]bool, handles bool) bool {
	switch x := t.(type) {
	case *Ref:
		return handles && x.Mut
	case *Basic:
		return x.Kind != Never
	case *Chan:
		return true
	case *Signature:
		return x.Plain
	case *Array:
		return isValue(x.Elem, seen, handles)
	case *Tuple:
		for _, e := range x.Elems {
			if !isValue(e, seen, handles) {
				return false
			}
		}
		return true
	case *Opaque:
		switch x.Name {
		case "List", "Map", "Simd", "Mask", "Fields":
			return x.Copyable
		case "Frozen":
			// An immutable box (#608 step 12, part 6): its identity is
			// never seen, so a copy is a value's, an atomic increment.
			return true
		}
		return false
	case *TypeParam, *AssocRef:
		return hasMarker(x, "copyable") || hasMarker(x, "trivial") || hasMarker(x, "numeric")
	case *Named:
		if seen[x] {
			return true
		}
		seen[x] = true
		if x.Method("drop") != nil || IsSecret(x) || SecretLanes(x) {
			return false
		}
		if o, ok := x.Underlying().(*Opaque); ok {
			if !isValue(o, seen, handles) {
				return false
			}
			if o.Name == "Frozen" {
				// A copy is the same box, whatever it holds: a resource
				// inside is dropped once, with the last copy.
				return true
			}
			for _, a := range x.Args {
				if !isValue(a, seen, handles) {
					return false
				}
			}
			return true
		}
		return isValue(x.Underlying(), seen, handles)
	case *Struct:
		for _, f := range x.Fields {
			if !isValue(f.Type, seen, handles) {
				return false
			}
		}
		return true
	case *Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if !isValue(f.Type, seen, handles) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// IsEquatable reports whether == is defined on t.
func IsEquatable(t Type) bool { return isEquatable(t, map[*Named]bool{}) }

func isEquatable(t Type, seen map[*Named]bool) bool {
	switch x := t.(type) {
	case *Basic:
		return x.Kind != Never
	case *Ptr:
		return true
	case *Signature, *Slice, *Ref, *Chan, *Interface, *Opaque:
		return false
	case *Array:
		return isEquatable(x.Elem, seen)
	case *Tuple:
		for _, e := range x.Elems {
			if !isEquatable(e, seen) {
				return false
			}
		}
		return true
	case *TypeParam, *AssocRef:
		return hasMarker(x, "equatable") || hasMarker(x, "ordered") || hasMarker(x, "numeric")
	case *Named:
		if IsSecret(x) || SecretLanes(x) {
			// Equality stops at the first difference (docs/secrets.md).
			return false
		}
		if seen[x] {
			return true
		}
		seen[x] = true
		if x.Method("equals") != nil {
			return true
		}
		if x.Method("drop") != nil {
			// A resource is compared by what it is, not by its fields:
			// two files with the same descriptor number are not the same
			// file. It derives no equality (SPEC §3).
			return false
		}
		if op, ok := x.Underlying().(*Opaque); ok && op.Name == "List" && len(x.Args) == 1 {
			// Two lists are equal when their elements are, in order.
			return isEquatable(x.Args[0], seen)
		}
		return isEquatable(x.Underlying(), seen)
	case *Struct:
		for _, f := range x.Fields {
			if !isEquatable(f.Type, seen) {
				return false
			}
		}
		return true
	case *Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if !isEquatable(f.Type, seen) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// IsHashable reports whether a value of type t can be a map key: a
// scalar, a string, or a tuple, array, struct or enum of such, or a type
// with a hash() method. A type with an equals() method and no hash() is
// not: the hash derived from its fields need not agree with its
// equality. A type parameter is hashable when its bound says so.
func IsHashable(t Type) bool { return isHashable(t, map[*Named]bool{}) }

func isHashable(t Type, seen map[*Named]bool) bool {
	switch x := t.(type) {
	case *Basic:
		return x.Kind != Never
	case *Ptr:
		return true
	case *TypeParam, *AssocRef:
		return hasMarker(x, "hashable")
	case *Array:
		return isHashable(x.Elem, seen)
	case *Tuple:
		for _, e := range x.Elems {
			if !isHashable(e, seen) {
				return false
			}
		}
		return true
	case *Named:
		if IsSecret(x) || SecretLanes(x) {
			return false
		}
		if seen[x] {
			return true
		}
		seen[x] = true
		if x.Method("hash") != nil {
			return true
		}
		if x.Method("equals") != nil || x.Method("drop") != nil {
			// Its own equality need not agree with a hash of its fields,
			// and a resource has no equality derived to agree with.
			return false
		}
		switch u := x.Underlying().(type) {
		case *Basic:
			return true
		case *Tuple, *Array, *Named:
			// A named type hashes as what it is declared over.
			return isHashable(u, seen)
		case *Struct:
			for _, f := range u.Fields {
				if !isHashable(f.Type, seen) {
					return false
				}
			}
			return true
		case *Enum:
			for _, v := range u.Variants {
				for _, f := range v.Fields {
					if !isHashable(f.Type, seen) {
						return false
					}
				}
			}
			return true
		}
	}
	return false
}

// IsOrdered reports whether < is defined on t: a number, a string or a
// rune, a type with a compare() method, or a struct, an enum or a tuple
// whose fields are all ordered, which is ordered field by field in
// declaration order, an enum by variant first and then by payload
// (SPEC §3). A float orders with <, but does not make the type holding
// it ordered: a derived compare has no answer for NaN (#608 step 13).
func IsOrdered(t Type) bool { return WhyNotOrdered(t) == "" }

// WhyNotOrdered says why t is not ordered, naming the field that is not
// when t would derive its order, or "" when t is ordered.
func WhyNotOrdered(t Type) string { return whyNotOrdered(t, map[*Named]bool{}) }

func whyNotOrdered(t Type, seen map[*Named]bool) string {
	switch x := t.(type) {
	case *Basic:
		if x.IsOrdered() {
			return ""
		}
		return fmt.Sprintf("%s is not ordered", x)
	case *TypeParam, *AssocRef:
		if hasMarker(x, "ordered") || hasMarker(x, "numeric") {
			return ""
		}
		return fmt.Sprintf("%s is not bounded ordered", x)
	case *Tuple:
		for i, e := range x.Elems {
			if why := derivedFieldOrder(e, seen); why != "" {
				return fmt.Sprintf("element %d: %s", i, why)
			}
		}
		return ""
	case *Named:
		if IsSecret(x) {
			return fmt.Sprintf("%s is secret", x)
		}
		if x.Method("compare") != nil || seen[x] {
			return ""
		}
		if x.Method("drop") != nil {
			return fmt.Sprintf("%s is a resource, which derives no order", x)
		}
		switch u := x.Underlying().(type) {
		case *Basic:
			if u.IsOrdered() {
				return ""
			}
			return fmt.Sprintf("%s is not ordered", x)
		case *Struct:
			seen[x] = true
			for _, f := range u.Fields {
				if why := derivedFieldOrder(f.Type, seen); why != "" {
					return fmt.Sprintf("its field %s: %s", f.Name, why)
				}
			}
			return ""
		case *Enum:
			seen[x] = true
			for _, v := range u.Variants {
				for i, f := range v.Fields {
					if why := derivedFieldOrder(f.Type, seen); why != "" {
						name := f.Name
						if name == "" {
							name = fmt.Sprint(i)
						}
						return fmt.Sprintf("its variant %s's field %s: %s", v.Name, name, why)
					}
				}
			}
			return ""
		case *Tuple:
			return whyNotOrdered(u, seen)
		}
		return fmt.Sprintf("%s is not ordered", x)
	}
	return fmt.Sprintf("%s is not ordered", t)
}

// derivedFieldOrder is whyNotOrdered for a field of a type that derives
// its order: a float, or a type parameter that only says numeric and so
// may be one, does not order its holder.
func derivedFieldOrder(t Type, seen map[*Named]bool) string {
	if b, ok := Underlying(t).(*Basic); ok && b.IsFloat() {
		if n, ok := t.(*Named); !ok || n.Method("compare") == nil {
			return fmt.Sprintf("%s is a float, whose NaN has no order", t)
		}
	}
	if tp, ok := t.(*TypeParam); ok && !hasMarker(tp, "ordered") && hasMarker(tp, "numeric") {
		return fmt.Sprintf("%s may be a float, whose NaN has no order", tp)
	}
	return whyNotOrdered(t, seen)
}

// SecretElem returns T when t is the prelude's Secret[T], and nil for
// any other type. A secret has T's representation, as any named type
// has what it is declared over; the checker keeps its bits out of the
// program's timing and output (docs/secrets.md).
func SecretElem(t Type) Type {
	n, ok := t.(*Named)
	if !ok || len(n.Args) != 1 || n.Obj == nil || n.Obj.Name() != "Secret" || n.Obj.Pkg == nil || n.Obj.Pkg.Name != "prelude" {
		return nil
	}
	return n.Args[0]
}

// IsSecret reports whether t is a Secret[T].
func IsSecret(t Type) bool { return SecretElem(t) != nil }

// HoldsSecret reports whether a value of type t holds a secret by
// value: a secret, a vector of secret lanes, or an array, tuple or
// struct with one inside.
func HoldsSecret(t Type) bool { return holdsSecret(t, map[*Named]bool{}) }

func holdsSecret(t Type, seen map[*Named]bool) bool {
	switch x := t.(type) {
	case *Array:
		return holdsSecret(x.Elem, seen)
	case *Tuple:
		for _, e := range x.Elems {
			if holdsSecret(e, seen) {
				return true
			}
		}
	case *Struct:
		for _, f := range x.Fields {
			if holdsSecret(f.Type, seen) {
				return true
			}
		}
	case *Named:
		if IsSecret(x) || SecretLanes(x) {
			return true
		}
		if seen[x] {
			return false
		}
		seen[x] = true
		return holdsSecret(x.Underlying(), seen)
	}
	return false
}

// StoresSecret reports whether storage of type t holds secret bytes by
// value, which the runtime overwrites before it lets the storage go
// (SPEC §4.6, docs/secrets.md): what HoldsSecret says, and also an
// enum with a variant that carries one, Option[[32]Secret[u8]] or a
// Result with a secret array, so that a box, a List's buffer, a
// channel's slot or a local of such a value is wiped as one of a
// struct is; and a struct with a field marked @secret, whatever that
// field's type (a key schedule held in public lanes, a key in a
// string's handle), whose storage is wiped as a secret's is, and,
// when it has a drop, zeroed where it lies once the drop has run. The
// checker asks it too wherever a value's bytes are
// handed on whole, where an enum would otherwise hide its payload: a
// pointer made readable as plain bytes (ffi.as_void), a pointer given to
// a C parameter of another type, a Map key. HoldsSecret stays the test
// of the rules that look at the value itself, comparison and
// conversion, which an enum meets through its payloads' types (an
// Option[[4]Secret[u8]] has no ==), and whose tag is public: a match
// on it, or == None, is not a branch on a secret.
func StoresSecret(t Type) bool { return storesSecret(t, map[*Named]bool{}) }

func storesSecret(t Type, seen map[*Named]bool) bool {
	switch x := t.(type) {
	case *Array:
		return storesSecret(x.Elem, seen)
	case *Tuple:
		for _, e := range x.Elems {
			if storesSecret(e, seen) {
				return true
			}
		}
	case *Struct:
		for _, f := range x.Fields {
			// A field marked @secret holds a key whatever its type, a
			// schedule in public lanes or a string: its storage is
			// wiped as a secret's is (SPEC §3.8).
			if f.Secret || storesSecret(f.Type, seen) {
				return true
			}
		}
	case *Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if storesSecret(f.Type, seen) {
					return true
				}
			}
		}
	case *Named:
		if IsSecret(x) || SecretLanes(x) {
			return true
		}
		if seen[x] {
			return false
		}
		seen[x] = true
		return storesSecret(x.Underlying(), seen)
	}
	return false
}

// IsNumeric reports whether arithmetic is defined on t.
func IsNumeric(t Type) bool {
	switch x := t.(type) {
	case *Basic:
		return x.IsNumeric()
	case *TypeParam, *AssocRef:
		return hasMarker(x, "numeric")
	case *Named:
		if b, ok := x.Underlying().(*Basic); ok {
			return b.IsNumeric()
		}
	}
	return false
}

// IsNumericMarker reports whether t satisfies the numeric marker: a
// built-in number, or a type declared over one, with no unit. A number
// with a unit has the arithmetic but not the marker, since generic
// code checked once cannot know that a product of two of them is not
// one (docs/units.md).
func IsNumericMarker(t Type) bool {
	return IsNumeric(t) && !HasUnit(t)
}

// IsFloatMarker reports whether t satisfies the floating marker: a
// built-in float type, f16, bf16, f32 or f64, or a type declared over
// one, with no unit.
func IsFloatMarker(t Type) bool {
	if HasUnit(t) {
		return false
	}
	switch x := t.(type) {
	case *Basic:
		return x.IsFloat() && !x.IsUntyped()
	case *TypeParam, *AssocRef:
		return hasMarker(x, "floating")
	case *Named:
		if b, ok := x.Underlying().(*Basic); ok {
			return b.IsFloat()
		}
	}
	return false
}

// IsInteger reports whether t is an integer type.
func IsInteger(t Type) bool {
	switch x := t.(type) {
	case *Basic:
		return x.IsInteger()
	case *Named:
		if b, ok := x.Underlying().(*Basic); ok {
			return b.IsInteger()
		}
	}
	return false
}

// hasMarker reports whether a type parameter's bounds include the named
// marker interface.
func hasMarker(t Type, marker string) bool {
	var bounds []*Named
	switch x := t.(type) {
	case *TypeParam:
		bounds = x.InterfaceBounds()
	case *AssocRef:
		bounds = x.InterfaceBounds()
	}
	for _, b := range bounds {
		if it, ok := b.Underlying().(*Interface); ok && MarkerImplies(it.Marker, marker) {
			return true
		}
	}
	return false
}

// MarkerImplies reports whether a bound by the marker has gives the
// marker want: itself, and numeric for float, since every float type
// is a number type.
func MarkerImplies(has, want string) bool {
	switch has {
	case "floating":
		return want == "floating" || want == "numeric" || want == "ring" || want == "field"
	case "numeric":
		return want == "numeric" || want == "ring"
	case "field":
		return want == "field" || want == "ring"
	case "realtime":
		// The checked effects (docs/effects.md): @realtime keeps the
		// three others, @nopanic keeps @noalloc.
		return want == "realtime" || want == "nopanic" || want == "noalloc" || want == "noblock"
	case "nopanic":
		return want == "nopanic" || want == "noalloc"
	}
	return has == want
}

// HasMarker reports whether the bounds of tp give it the marker.
func HasMarker(tp *TypeParam, marker string) bool { return hasMarker(tp, marker) }

// IsRingParam reports whether t is a type parameter whose bounds give it
// the ring operators, + - * and unary -, and T.zero() and T.one();
// field says / as well (docs/operators.md).
func IsRingParam(t Type, field bool) bool {
	tp, ok := t.(*TypeParam)
	if !ok {
		return false
	}
	if field {
		return hasMarker(tp, "field")
	}
	return hasMarker(tp, "ring")
}

// IsInterface reports whether t is an interface type and returns it.
func IsInterface(t Type) (*Interface, bool) {
	it, ok := Underlying(t).(*Interface)
	return it, ok
}

// ---------------------------------------------------------------------------
// Objects and scopes

// Object is a named entity: variable, function, type, package, variant.
type Object interface {
	Name() string
	Pos() token.Pos
}

// Var is a local, a parameter, or a package-level let/var.
type Var struct {
	name     string
	pos      token.Pos
	Type     Type
	Mutable  bool
	Mode     ast.Mode // for parameters
	IsParam  bool
	Borrowed bool // holds a borrow
	Root     *Var // the variable a borrow local derives from, if known
	// MutBind marks a binding of `match mut x`: another name for a
	// part of x, which is changed through it. It behaves as a mut
	// parameter does (IsParam and Mode say so) and is recorded as
	// borrowing the place it names.
	MutBind bool
	Pub     bool
	Pkg     *Package
	Depth   int // function nesting depth, for closure capture
}

// NewVar creates a variable object.
func NewVar(name string, pos token.Pos, t Type) *Var {
	return &Var{name: name, pos: pos, Type: t}
}

func (v *Var) Name() string   { return v.name }
func (v *Var) Pos() token.Pos { return v.pos }

// Func is a declared function or method.
type Func struct {
	name    string
	pos     token.Pos
	Sig     *Signature
	Decl    *ast.FuncDecl
	Pkg     *Package
	Builtin bool
	Extern  string
	Recv    *Named // the type this is a method on, nil for a function
	Pub     bool
	// RecvWhere narrows the receiver type's parameters for this method
	// alone, fn (a: Complex[T]) div(b: Complex[T]) -> Complex[T] where
	// T: floating: the method exists only on the instances whose arguments
	// meet these bounds (SPEC §11.8).
	RecvWhere []RecvBound
	// DefaultOf is set on the function the checker declares to evaluate
	// a parameter's default: "connect(timeout)", what a trace calls it.
	DefaultOf string
	// LiesInferred is set when Sig.ResultBorrow and Sig.From come from
	// the body and not from what is written (#608 step 11): a direct
	// call reads them, and where the function is used as a value, or
	// stands for an interface's method or a bound's, an adapter makes
	// its result owned, as the signature without them says.
	LiesInferred bool
	// LiesLent is set, with Sig.ResultBorrow and Sig.From, when the
	// body lends a result that is not a value, a resource or a type
	// parameter (#608 step 11, part 5): nothing can copy it, so no
	// adapter stands for the function, and every reader sees the
	// borrow as if it were written.
	LiesLent bool
}

// OwnedResult is sig with its result its own: what a function whose
// result lies by inference is, wherever it is not called directly.
func OwnedResult(sig *Signature) *Signature {
	s := *sig
	s.ResultBorrow, s.From = false, ""
	return &s
}

func (f *Func) Pos() token.Pos { return f.pos }
func (f *Func) Name() string   { return f.name }

// RecvBound is one clause of a method's where on its receiver type's
// parameter: Param must also satisfy Bounds.
type RecvBound struct {
	Param  *TypeParam
	Bounds []Type
}

// NewFunc creates a function object.
func NewFunc(name string, pos token.Pos, sig *Signature) *Func {
	return &Func{name: name, pos: pos, Sig: sig}
}

// TypeName is a declared or predeclared type.
type TypeName struct {
	name string
	pos  token.Pos
	Type Type
	Pkg  *Package
	Pub  bool
}

// NewTypeName creates a type name object; Type is filled in by the caller.
func NewTypeName(name string, pos token.Pos, pkg *Package) *TypeName {
	return &TypeName{name: name, pos: pos, Pkg: pkg}
}

func (t *TypeName) Name() string   { return t.name }
func (t *TypeName) Pos() token.Pos { return t.pos }

// PkgName is an imported package bound to a name.
type PkgName struct {
	name string
	pos  token.Pos
	Pkg  *Package
}

func (p *PkgName) Name() string   { return p.name }
func (p *PkgName) Pos() token.Pos { return p.pos }

// VariantName is an enum variant exported into a scope by name, such as
// Some, None, Ok, and Err from the prelude.
type VariantName struct {
	name    string
	Enum    *Named
	Variant *Variant
}

func (v *VariantName) Name() string   { return v.name }
func (v *VariantName) Pos() token.Pos { return v.Enum.Obj.Pos() }

// NewVariantName exports a variant under its own name.
func NewVariantName(enum *Named, v *Variant) *VariantName {
	return &VariantName{name: v.Name, Enum: enum, Variant: v}
}

// Package is a checked or loading package.
type Package struct {
	Path   string
	Name   string
	Dir    string
	Scope  *Scope
	IsMain bool
}

// Scope is a lexical scope.
type Scope struct {
	Parent *Scope
	names  map[string]Object
	// Func is the function this scope belongs to, for capture analysis.
	Depth int
}

// NewScope creates a child scope of parent.
func NewScope(parent *Scope) *Scope {
	s := &Scope{Parent: parent, names: map[string]Object{}}
	if parent != nil {
		s.Depth = parent.Depth
	}
	return s
}

// Insert adds obj under name; it returns the previous object if the name
// was already declared in this scope.
func (s *Scope) Insert(name string, obj Object) Object {
	if prev, ok := s.names[name]; ok {
		return prev
	}
	s.names[name] = obj
	return nil
}

// LookupLocal finds name in this scope only.
func (s *Scope) LookupLocal(name string) Object { return s.names[name] }

// Lookup finds name in this scope or any parent.
func (s *Scope) Lookup(name string) Object {
	for sc := s; sc != nil; sc = sc.Parent {
		if o, ok := sc.names[name]; ok {
			return o
		}
	}
	return nil
}

// Names returns every name declared directly in this scope.
func (s *Scope) Names() map[string]Object { return s.names }

// ---------------------------------------------------------------------------
// Cycle capability (SPEC §2.4)

// strongRefTargets collects the element types of every counted box
// reachable from t by value: through fields, payloads, tuples, arrays,
// lists and maps, but not through another named box, a channel, a
// closure, or an interface. Each target maps to whether some box on the
// way to it is mutable, a `shared T`: only a mutable box can be pointed
// back at after it is made, so a cycle needs one, but it may pass
// through an immutable `ref T` too, by a `shared` handle the ref's T
// holds (#1978). mut says whether a mutable box is already on the way,
// an unnamed one looked through. The walk is keyed by the type and mut
// together: one unnamed type reached behind a `ref` and again behind a
// `shared` is walked once in each, keeping the mutable edges the second
// finds, and the walk ends, at most twice per type, even where a named
// type reaches itself through an unnamed box (#1980's crash). The
// instance set is finite: a type that holds itself at a growing instance
// is refused, SPEC §11.21, #1986.
//
// An interface value is a counted handle to an unnamed box holding one of
// the concrete types the program boxes into that interface (ifaces, the
// whole program's, #2010): its edges are theirs, each held in such a box,
// as a tuple box's are its contents' (#1981).
func strongRefTargets(t Type, out map[*Named]bool, seen map[walkKey]bool, mut bool, ifaces *IfaceImpls) {
	k := walkKey{t, mut}
	if t == nil || seen[k] {
		return
	}
	seen[k] = true
	switch x := t.(type) {
	case *Ref:
		m := mut || x.Mut
		if n, ok := x.Elem.(*Named); ok {
			k := ifaces.node(n)
			out[k] = out[k] || m
		} else {
			// A box of an unnamed type: look through it, its edges as
			// mutable as the boxes on the way to them. The named types
			// it holds by value are its nodes in the graph, as a named
			// box's element is: a cycle may close through the box and
			// one of them, a `shared` tuple whose struct holds the tuple
			// again, which the graph, having no node for the tuple,
			// did not see (#1981).
			strongRefTargets(x.Elem, out, seen, m, ifaces)
			boxedNamed(x.Elem, out, m, ifaces)
		}
	case *Tuple:
		for _, e := range x.Elems {
			strongRefTargets(e, out, seen, mut, ifaces)
		}
	case *Array:
		strongRefTargets(x.Elem, out, seen, mut, ifaces)
	case *Named:
		switch u := x.Underlying().(type) {
		case *Struct:
			for _, f := range u.Fields {
				strongRefTargets(f.Type, out, seen, mut, ifaces)
			}
		case *Enum:
			for _, v := range u.Variants {
				for _, f := range v.Fields {
					strongRefTargets(f.Type, out, seen, mut, ifaces)
				}
			}
		case *Opaque:
			for _, a := range x.Args {
				strongRefTargets(a, out, seen, mut, ifaces)
			}
		case *Interface:
			if ifaces.open {
				if u.Marker == "" {
					out[anyBox] = true
				}
				return
			}
			for _, d := range ifaces.of(x) {
				strongRefTargets(&Ref{Elem: d}, out, seen, mut, ifaces)
			}
		default:
			// A named type over any other kind holds what that type
			// holds: a signature (type Cb = fn() -> string), a tuple, an
			// array, a handle; one over a number, a pointer, a slice or
			// a channel reaches no box, as the type itself does not.
			// Only the four kinds above were walked before (values'
			// probes of #2140; the tuple's and the array's leaked before
			// #1995 too).
			strongRefTargets(u, out, seen, mut, ifaces)
		}
	case *TypeParam:
		// A type parameter's own node: a generic declaration's, walked
		// where a type names it unbound (an instance's fields are its
		// binds' already). It holds what each type the program binds
		// it to holds (#2142).
		if ifaces == nil || ifaces.open {
			return
		}
		for _, b := range ifaces.expand(x) {
			if b != Type(x) {
				strongRefTargets(b, out, seen, mut, ifaces)
			}
		}
	case *Signature:
		// A function value owns its closure's environment, when it has
		// one, as a value holds its fields: its edges are those of the
		// captures of every closure of this signature the program makes
		// (ifaces.captures, the whole program's, #1995), a captured
		// function value's through its own signature in turn. Under an
		// open map any closure may close a cycle.
		if x.Extern != "" || ifaces == nil {
			return
		}
		if ifaces.open {
			out[anyBox] = true
			return
		}
		for _, c := range ifaces.capturesOf(x) {
			strongRefTargets(c, out, seen, mut, ifaces)
		}
	}
}

// anyBox stands, in an open map's walk, for whatever box an interface
// value may hold (OpenIfaceImpls): reaching it is reaching a cycle.
var anyBox = &Named{}

// boxedNamed records as targets, as mutable as mut, the named types t
// holds by value, through tuples, arrays and the arguments of a generic
// type: the nodes an unnamed box stands for in the box graph. A generic
// named type is recorded by its origin, as the graph keys every named
// type, and looked through to its arguments as well, which the origin
// loses: Option[Third] in a tuple box makes Third a node, and a generic
// struct that is itself on the cycle, P[T] reaching itself through
// `shared (P[T], int)`, makes P one (asm's and values' review). An origin
// whose own fields reach nothing back, Option or List, adds a node and no
// cycle. It enters no box and no named type's fields, so it ends with t's
// own structure: strongRefTargets finds the boxes.
func boxedNamed(t Type, out map[*Named]bool, mut bool, ifaces *IfaceImpls) {
	switch x := t.(type) {
	case *Named:
		k := ifaces.node(x)
		out[k] = out[k] || mut
		for _, a := range x.Args {
			boxedNamed(a, out, mut, ifaces)
		}
	case *Tuple:
		for _, e := range x.Elems {
			boxedNamed(e, out, mut, ifaces)
		}
	case *Array:
		boxedNamed(x.Elem, out, mut, ifaces)
	}
}

// walkKey is strongRefTargets' visited mark: a type, and whether a
// mutable box is on the way to it.
type walkKey struct {
	t   Type
	mut bool
}

// CanCycle reports whether a value of type t can be part of a reference
// cycle: from the boxes reachable from t, some box's type reaches itself
// again through boxes at least one of which is mutable. A loop through
// immutable `ref T` boxes alone cannot close, since each was complete
// before anything could point at it; a loop with a `shared T` on it can,
// whatever `ref T` boxes it passes through (#1978).
//
// ifaces is the program's map of the concrete types boxed into each
// interface, complete: one is made only from a checked program
// (checker.IfaceImpls), and a nil one is a caller that asked too early,
// a panic rather than an answer that would change later (#2010).
func CanCycle(t Type, ifaces *IfaceImpls) bool {
	if ifaces == nil {
		panic("types.CanCycle: no interface map: ask it of a checked program (checker.IfaceImpls)")
	}
	start := map[*Named]bool{}
	strongRefTargets(t, start, map[walkKey]bool{}, false, ifaces)
	if start[anyBox] {
		return true
	}
	// The box graph reachable from t, each edge marked mutable or not.
	visited := map[*Named]bool{}
	var stack []*Named
	for n := range start {
		stack = append(stack, n)
	}
	reach := map[*Named]map[*Named]bool{}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[n] {
			continue
		}
		visited[n] = true
		targets := map[*Named]bool{}
		strongRefTargets(n, targets, map[walkKey]bool{}, false, ifaces)
		if targets[anyBox] {
			return true
		}
		reach[n] = targets
		for m := range targets {
			stack = append(stack, m)
		}
	}
	// A cycle with a mutable edge on it: some mutable edge u -> v whose
	// end reaches its start again, by edges of either kind.
	for u := range visited {
		for v, mut := range reach[u] {
			if mut && (v == u || reaches(v, u, reach, map[*Named]bool{})) {
				return true
			}
		}
	}
	return false
}

func reaches(from, to *Named, reach map[*Named]map[*Named]bool, seen map[*Named]bool) bool {
	for m := range reach[from] {
		if m == to {
			return true
		}
		if !seen[m] {
			seen[m] = true
			if reaches(m, to, reach, seen) {
				return true
			}
		}
	}
	return false
}

// IsArenaType reports whether t is an @arena struct: one an arena makes,
// whose fields may hold borrows of what the same arena made.
func IsArenaType(t Type) bool {
	n, ok := t.(*Named)
	return ok && n.Origin().Attrs["arena"]
}

// IsArenaView reports whether t is `borrow T` or `Option[borrow T]`: a
// view of an arena, which its type says.
func IsArenaView(t Type) bool {
	if ArenaPtr(t) != nil {
		return true
	}
	n, ok := t.(*Named)
	return ok && n.Obj != nil && n.Obj.Name() == "Option" && n.Obj.Pkg != nil && n.Obj.Pkg.Name == "prelude" && len(n.Args) == 1 && ArenaPtr(n.Args[0]) != nil
}

// ArenaPtr returns t as a borrow of an arena's value, `borrow T`, or nil.
func ArenaPtr(t Type) *Ptr {
	if p, ok := t.(*Ptr); ok && p.Arena {
		return p
	}
	return nil
}

// BoxedField reports whether a field of type f, in the struct or enum
// owner, holds owner again by value, through fields, payloads, tuples
// and arrays: such a field is kept in a counted cell of its own (SPEC
// §11.7, #608 step 9f), so that owner has a size. Every field whose type
// lies in owner's strongly connected component of by-value containment
// is boxed: in `enum Expr { Num(int), Add(Expr, Expr) }` both of Add's,
// in `struct Node { next: Node? }` next, and in `struct A { b: B }` with
// `enum B { Leaf, More(A) }` both A.b and B.More's payload. A List, a
// Map, a handle or a channel holds by pointer and reaches nothing.
func BoxedField(owner, f Type) bool {
	// The prelude's Option and Result hold their payload in place: the
	// user's type that holds them breaks the cycle, so `next: Node?` is
	// one cell and a Some is not a second.
	if n, ok := owner.(*Named); ok && n.Obj != nil && n.Obj.Pkg != nil && n.Obj.Pkg.Name == "prelude" {
		if name := n.Obj.Name(); name == "Option" || name == "Result" {
			return false
		}
	}
	return reachesByValue(f, owner, map[string]bool{})
}

func reachesByValue(t, target Type, seen map[string]bool) bool {
	if Identical(t, target) {
		return true
	}
	switch x := t.(type) {
	case *Tuple:
		for _, e := range x.Elems {
			if reachesByValue(e, target, seen) {
				return true
			}
		}
	case *Array:
		return reachesByValue(x.Elem, target, seen)
	case *Named:
		key := x.String()
		if seen[key] {
			return false
		}
		seen[key] = true
		switch u := x.Underlying().(type) {
		case *Struct:
			for _, f := range u.Fields {
				if reachesByValue(f.Type, target, seen) {
					return true
				}
			}
		case *Enum:
			for _, v := range u.Variants {
				for _, f := range v.Fields {
					if reachesByValue(f.Type, target, seen) {
						return true
					}
				}
			}
		case *Tuple, *Array:
			return reachesByValue(u, target, seen)
		}
	}
	return false
}

// HasBoxedFields reports whether a struct or enum t keeps a field in a
// cell of its own (BoxedField).
func HasBoxedFields(t Type) bool {
	n, ok := t.(*Named)
	if !ok {
		return false
	}
	switch u := n.Underlying().(type) {
	case *Struct:
		for _, f := range u.Fields {
			if BoxedField(n, f.Type) {
				return true
			}
		}
	case *Enum:
		for _, v := range u.Variants {
			for _, f := range v.Fields {
				if BoxedField(n, f.Type) {
					return true
				}
			}
		}
	}
	return false
}

// IfaceImpls is a program's map from each interface, by its origin, to
// the concrete types it boxes into it anywhere, generic instances
// included (#2010). Made from a checked program only
// (checker.IfaceImpls); read by CanCycle.
type IfaceImpls struct {
	m    map[*Named][]Type
	open bool
	// fns is the types each closure of a signature, keyed by its
	// KeyString, owns in its environment, anywhere in the program
	// (#1995): a function value of that signature holds one of them.
	fns map[string][]Type
	// concretes is a type with each type parameter in it replaced by
	// each type the program binds it to (checker's concretes): a field
	// fn(T) -> string of a generic type holds what the closures of each
	// of its instances own (#2142).
	concretes func(Type) []Type
	// nodes interns the instances of generic types by KeyString: an
	// instance is a node of the collector's graph of its own, so that
	// Gs[shared Node] is a candidate and Gs[int] is not (#2142).
	mu    sync.Mutex
	nodes map[string]*Named
}

// node is n's node in CanCycle's graph: a generic type's instance whose
// arguments name no type parameter, interned by KeyString, its fields
// read through its binds; any other named type's origin (#2142).
func (s *IfaceImpls) node(n *Named) *Named {
	if s == nil || len(n.Args) == 0 || hasTypeParam(n, map[Type]bool{}) {
		return n.Origin()
	}
	k := KeyString(n)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nodes == nil {
		s.nodes = map[string]*Named{}
	}
	if m, ok := s.nodes[k]; ok {
		return m
	}
	s.nodes[k] = n
	return n
}

// hasTypeParam reports whether t names a type parameter.
func hasTypeParam(t Type, seen map[Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch x := t.(type) {
	case *TypeParam, *AssocRef:
		return true
	case *Ref:
		return hasTypeParam(x.Elem, seen)
	case *Tuple:
		for _, e := range x.Elems {
			if hasTypeParam(e, seen) {
				return true
			}
		}
	case *Array:
		return hasTypeParam(x.Elem, seen)
	case *Slice:
		return hasTypeParam(x.Elem, seen)
	case *Chan:
		return hasTypeParam(x.Elem, seen)
	case *Ptr:
		return hasTypeParam(x.Elem, seen)
	case *Signature:
		for _, p := range x.Params {
			if hasTypeParam(p.Type, seen) {
				return true
			}
		}
		return hasTypeParam(x.Result, seen)
	case *Named:
		for _, a := range x.Args {
			if hasTypeParam(a, seen) {
				return true
			}
		}
	}
	return false
}

// NewIfaceImpls seals m, the concrete types boxed into each interface,
// keyed by the interface's origin. The order of each list is not
// meaningful: Cycles reads them as a set.
func NewIfaceImpls(m map[*Named][]Type) *IfaceImpls { return &IfaceImpls{m: m} }

// WithCaptures adds fns, the types the closures of each signature own in
// their environments, keyed by the signature's KeyString (#1995), and
// concretes, a type's instances by the program's binds (#2142), to s.
func (s *IfaceImpls) WithCaptures(fns map[string][]Type, concretes func(Type) []Type) *IfaceImpls {
	s.fns, s.concretes = fns, concretes
	return s
}

// expand is t's instances by the program's binds; t alone without them.
func (s *IfaceImpls) expand(t Type) []Type {
	if s.concretes == nil {
		return []Type{t}
	}
	return s.concretes(t)
}

// capturesOf is the types closures of sig own in their environments, of
// each of its instances when it names a type parameter.
func (s *IfaceImpls) capturesOf(sig *Signature) []Type {
	var out []Type
	for _, c := range s.expand(sig) {
		out = append(out, s.fns[KeyString(c)]...)
	}
	return out
}

// FnCycles reports whether a function value of sig can hold a closure
// whose environment can be part of a cycle: its environment is then
// traced and freed through the value's descriptor (cgen, #1995).
// Always under an open map.
func (s *IfaceImpls) FnCycles(sig *Signature) bool {
	if sig.Extern != "" {
		return false
	}
	if s.open {
		return true
	}
	return CanCycle(sig, s)
}

// OpenIfaceImpls is the map of a program still being written, the
// REPL's: a later input may box any type into any interface, and a
// value an earlier input made keeps the layout its type had then, so
// the map is sealed at its widest from the first input. Every interface
// cycles, and so does every type whose boxes reach an interface value.
func OpenIfaceImpls() *IfaceImpls { return &IfaceImpls{open: true} }

// of is the concrete types boxed into the interface named n.
func (s *IfaceImpls) of(n *Named) []Type { return s.m[n.Origin()] }

// ForwardsCycling reports whether the program gives a value of an
// interface that can cycle where another interface is wanted: the
// forwarding box that holds it is then a node of the collector's graph
// (#2042), with the layout of a candidate box. Always under an open map.
func (s *IfaceImpls) ForwardsCycling() bool {
	if s.open {
		return true
	}
	for _, ds := range s.m {
		for _, d := range ds {
			n, ok := d.(*Named)
			if !ok {
				continue
			}
			if it, ok := n.Underlying().(*Interface); ok && it.Marker == "" && s.Cycles(n) {
				return true
			}
		}
	}
	return false
}

// AnyCycles reports whether some interface of the program can cycle:
// some value's trace is then an indirect call through a table's slot
// (cgen's offerVisit). Always under an open map.
func (s *IfaceImpls) AnyCycles() bool {
	if s.open {
		return true
	}
	for iface := range s.m {
		if s.Cycles(iface) {
			return true
		}
	}
	// A closure's environment traced through its descriptor's slot, an
	// indirect call as a table's is (#1995).
	for _, caps := range s.fns {
		for _, c := range caps {
			if CanCycle(c, s) {
				return true
			}
		}
	}
	return false
}

// Cycles reports whether some concrete type boxed into iface can be part
// of a cycle: the interface's boxes are then cycle candidates, traced
// and released through the collector (cgen's cycling interfaces).
func (s *IfaceImpls) Cycles(iface *Named) bool {
	if s.open {
		return true
	}
	for _, d := range s.of(iface) {
		if CanCycle(d, s) {
			return true
		}
	}
	return false
}
