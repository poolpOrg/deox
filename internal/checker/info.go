package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
	"strings"
)

// Info is what the checker records for later phases. Every type in it may
// still mention the type parameters of the enclosing generic declaration;
// code generation substitutes them per instance.
type Info struct {
	// Target is the platform the program was checked for, with the
	// host's names filled in; code generation builds for it.
	Target target.Target
	// Library is set by the driver for a library build
	// (-buildmode=c-archive, docs/mobile.md): the main package has no
	// main, and the code generators write the library's entry instead.
	Library bool
	// PadsCalls is set by the driver when the C is built with
	// DX_PADS_CALLS ($DEOX_CFLAGS), which asks deox.h for the calls of
	// dx_pad_push and dx_pad_pop where it would push and pop a frame's
	// pad inline: the IR then takes the calls too (llvm3.go,
	// padSlotAsm), as Android's does, so that both backends build the
	// form the flag names.
	PadsCalls bool
	// Embeds are the files @embed values were read from, by absolute
	// path: what a build depends on besides the sources.
	Embeds map[string]bool
	// Types gives the type of every value expression.
	Types map[ast.Expr]types.Type
	// AsmFuncArgs is what the build prints for each sym or const of a
	// function written in assembly: the C symbol, or the number
	// (asmfunc.go).
	AsmFuncArgs map[*ast.AsmItem]string
	// AsmUnchecked holds each @export @nopanic function a function in
	// assembly names as sym(f.unchecked): the backends emit it a second
	// entry, EXPORT_unchecked, that calls its body without the check of
	// its bound, for a caller that runs it on a stack it accounts for
	// itself (#2447).
	AsmUnchecked map[*types.Func]bool
	// Consts holds the folded value of each untyped constant expression
	// that took a type, other than a bare literal: what the backends
	// emit in place of its arithmetic (SPEC §4.2).
	Consts map[ast.Expr]*Folded
	// Values holds the value of each package-level initialiser that
	// calls a function and that the compiler computed itself
	// (eval.go): the backends emit it as static data, where the
	// initialiser would have computed it at start-up.
	Values map[ast.Expr]*Value
	// Literals holds each constant that took a type through the type's
	// from_literal (docs/literals.md), with the value its conversion
	// gave when the program was built.
	Literals map[ast.Expr]*Literal
	// Uses resolves identifiers to the object they name.
	Uses map[*ast.Ident]types.Object
	// Defs gives the variable declared by a binding pattern or parameter.
	Defs map[ast.Node]*types.Var
	// Narrows gives each pattern binding that takes the name of the
	// local its subject is, `if let Some(x) = x`, the local it hides
	// (#1479, hides.go): the one place a local may hide another of its
	// function. deox explain shows it.
	Narrows map[*types.Var]*types.Var
	// Selections describes every x.sel.
	Selections map[*ast.SelectorExpr]*Selection
	// Calls describes every call, after inference.
	Calls map[*ast.CallExpr]*CallInfo
	// Variants describes every constructed variant value (with or without a
	// call) by the expression that produced it.
	Variants map[ast.Expr]*VariantInfo
	// TagTests are the comparisons x == V and x != V with a variant V
	// that carries nothing, on an enum whose payloads == cannot
	// compare: only the tag is looked at.
	TagTests map[*ast.BinaryExpr]*TagTest
	// MixedCompares are the comparisons of two integers of different
	// types: they compare the values, as if both were widened to a type
	// that holds every value of each (SPEC §4.3).
	MixedCompares map[*ast.BinaryExpr]bool
	// RingCalls are the operators of a body generic over a ring or a
	// field T (docs/operators.md): the call of the method an instance
	// with a type of the program's own compiles, x.add(y) for x + y,
	// whose method is found on that type. An instance with a number
	// compiles the built-in operator.
	RingCalls map[ast.Expr]*ast.CallExpr
	// Patterns resolves variant patterns and bare-name variant patterns.
	Patterns map[ast.Pattern]*VariantInfo
	// PatConsts maps a qualified name in a pattern that is a
	// package-level constant, config.LIMIT or Self.LIMIT, to a use of
	// it, an identifier or a selector: the pattern compares against
	// its value.
	PatConsts map[*ast.VariantPat]ast.Expr
	// Closures describes every function literal.
	Closures map[*ast.FuncLit]*ClosureInfo
	// TupleViews are the tuple literals written as a match subject that
	// are a view of borrows (tupleLit): each element stays where it is,
	// dropped by its owner. One the checker also copies (ValueCopies), a
	// subject read through a shared T, is laid down as such a view and
	// then copied, the copy owned; Borrowed is not kept on it, since
	// what is matched is the copy (#2013).
	TupleViews map[*ast.TupleLit]bool
	// InPlace are the lets whose value both backends bind where it lies,
	// with no copy (#1775, #1776), as far as that does not depend on an
	// instance; the type's triviality and size, which may, are the
	// backends' to weigh (types.SizeAtLeast against types.PtrThreshold).
	// Decided once a function's body is checked, when its borrows are
	// final; deox explain says where such a value lies (#608 step 15).
	// Keyed by the let's pattern, a syntax node of the body, so that a
	// body checked again (infer.go's rollback, marks.go) has this undone
	// with the rest of what its first check recorded, and a second check
	// writes what is true (TestRecheckRecordsTheSame compares the two).
	InPlace map[*ast.BindPat]InPlace
	// Conversions records what ? and or had to do with the error type.
	Conversions map[ast.Expr]*ErrConversion
	// Iters records how each for loop iterates.
	Iters map[*ast.ForStmt]*IterInfo
	// FieldOps describes each f.name, f.index and f.get(v) on the
	// handle of a `for f in fields[T]` loop.
	FieldOps map[ast.Expr]*FieldOp
	// FillStmts gives the handle of the loop each f: value fills a
	// struct literal for.
	FillStmts map[*ast.FillStmt]*types.Var
	// VariantOps describes each v.name, v.index and v.is(x) on the
	// handle of a variants loop; VariantLits the variant handle each
	// v{ for p in fields[v] { ... } } makes.
	VariantOps  map[ast.Expr]*VariantOp
	VariantLits map[*ast.StructLit]*types.Var
	// MatchTypes describes each `match type f.type`.
	MatchTypes map[*ast.MatchExpr]*MatchTypeInfo
	// ParamMatches describes each `match type T`.
	ParamMatches map[*ast.MatchExpr]*ParamMatch
	// ArenaMakes describes each a.make(T{...}) (arena.go).
	ArenaMakes map[*ast.CallExpr]*ArenaMake
	// KernelRuns describes each gpu.Device.run(kernel, n, ...)
	// (kernel.go).
	KernelRuns map[*ast.CallExpr]*KernelRun
	// Funcs maps declarations to their objects.
	Funcs map[*ast.FuncDecl]*types.Func
	// Packages in dependency order, main last.
	Packages []*types.Package
	// Decls per package, in file order.
	Decls map[*types.Package][]*DeclInfo
	// BoxedFields names, for each struct or enum that holds itself by
	// value, the fields kept in a counted cell of their own (SPEC §11.7,
	// types.BoxedField): what deox explain and hovers show (#608 step 15).
	BoxedFields map[*types.Named][]string
	// StructLits records the instantiated type of each struct literal.
	StructLits map[*ast.StructLit]*types.Named
	// Tests are the entry package's @test functions, in a test build;
	// Fuzzes are its @fuzz functions: each runs as a test over its
	// corpus, and deox test -fuzz feeds it what libFuzzer makes.
	Fuzzes []*types.Func
	// Benches its @bench functions.
	Tests   []*types.Func
	Benches []*types.Func
	// CtTests are its @ct_test functions, timing tests (docs/secrets.md):
	// each runs as a test once per class of input, and deox test -ct
	// times it on the three classes and compares zeros and the fixed
	// pattern each with random bytes.
	CtTests []CtTest
	// TestSeeds holds the seeds of each test written @test(seeds: N),
	// which deox test runs under the simulator with the seeds 1 to N
	// (docs/simulation.md).
	TestSeeds map[*types.Func]int
	// FuncRefs records a function name used as a C function pointer.
	FuncRefs map[ast.Expr]*types.Func
	// InBounds marks the indices the source proves within their
	// collection, which need no check at run time (bounds.go).
	InBounds map[*ast.IndexExpr]bool
	// LanesInBounds marks the loads and stores of a Simd whose N
	// elements the source proves within the slice (bounds.go).
	LanesInBounds map[*ast.CallExpr]bool
	// CpuFeatures are the features each @cpu function is compiled
	// with, the runtime's DX_CPU_ bits (cpu.go, docs/hwcrypto.md).
	CpuFeatures map[*types.Func]uint64
	// CtInstr are the intrinsics of std/internal/cpu marked @ct, whose
	// instruction runs in time that does not depend on its operands:
	// they take and give secret lanes (docs/secrets.md, step 10).
	CtInstr map[*types.Func]bool
	// Clones are the x86-64 levels a @clones function is compiled for
	// beside the baseline, in the order written (docs/simd.md, step 9).
	Clones map[*types.Func][]string
	// CpuTests are the calls of a @cpu function that test the CPU
	// first, with the features to test: those the caller is neither
	// compiled with nor under an if cpu.X() for.
	CpuTests map[*ast.CallExpr]uint64
	// SafeOps marks the divisions, remainders and shifts, a
	// *ast.BinaryExpr or the *ast.AssignStmt of /=, %=, <<= or >>=,
	// that the source proves cannot trap: by a constant, or by a
	// variable a test bounds (bounds.go); and the conversions, a
	// *ast.CallExpr, of a signed value proven at least zero to an
	// unsigned type as wide (nonneg.go). @nopanic reads them
	// (docs/effects.md), and the backends emit them without their
	// checks, so that no panic that can never run is in the object
	// (#2473): a signed % keeps its check, which the proof does not
	// cover for a divisor of -1.
	SafeOps map[ast.Node]bool
	// Headers are what each header the check imported was bound from
	// (boundHeader): HeadersCurrent says whether they are unchanged.
	Headers []HeaderInputs
	// IndexAdds marks the a + b, of a 64-bit signed integer, that is
	// the index of a checked collection index with a or b at least
	// zero (nonneg.go). It overflows only up, to below zero, which the
	// bounds check refuses as it refuses a length's worth past the end:
	// a backend may add without its own check.
	IndexAdds map[*ast.BinaryExpr]bool
	// IndexArith marks the v * k and v * k + w of a product index that
	// the bounds pass proves within its collection (productIndex): both
	// are below the collection's length, so neither can overflow, and a
	// backend emits them without a check, as operations that do not wrap.
	IndexArith map[*ast.BinaryExpr]bool
	// Borrowed marks expressions whose value is a borrow (SPEC §2.9), so
	// the generator never takes ownership of or drops them.
	Borrowed map[ast.Expr]bool
	// Lent says where an expression's value lies: in storage another
	// owns (LentYes), on some paths and not others (LentMaybe, an if, a
	// match or a block one branch of which borrows and another makes),
	// or in a value of its own (absent). It is set where Borrowed is,
	// and, unlike Borrowed, is not cleared where the value is copied
	// (ValueCopies): Borrowed says what a consumer receives, Lent how
	// the value is built (the plan of #2034, the syntax lane's note).
	// Nothing reads it yet; TestLentAgrees holds it to Borrowed,
	// ValueCopies and TupleViews.
	Lent map[ast.Expr]LentKind
	// ValueCopies marks the expressions of a value type used where
	// ownership is taken (SPEC §2.1, #608 step 9c): the value is
	// copied there, and its source stays usable. ValueMoves marks those
	// of them that are the last use of an owned variable, which the
	// backends move instead, as a copy that nothing reads afterwards.
	ValueCopies map[ast.Expr]bool
	// MovedParams are the parameters and receivers a body moves away
	// on some path, to a call that keeps them, into a value, out of the
	// function. One taken by own that is not here is still the
	// function's at each of its ends, which drops it there
	// (effects.go).
	MovedParams map[*types.Var]bool
	ValueMoves  map[ast.Expr]bool
	// ForCopies are the for loops that walk a copy of their collection,
	// a value the body changes: the loop walks it as it was when the
	// loop began (SPEC §2.9).
	ForCopies map[*ast.ForStmt]bool
	// CopyWhy says why each copy of ValueCopies and ForCopies is made,
	// as what follows "is copied": "to build a list", "since line 9
	// would assign to xs". It is what deox explain and the language
	// server's hints show (SPEC §10, explain.go).
	CopyWhy map[ast.Node]string
	// CopyForcedAt is, for a copy that a later change made (CopyWhy
	// "since line 9 would ..."), where that change is: deox explain
	// tells when the two are in one loop, where each turn pays for a
	// copy of the buffers the change writes into (explain.go).
	CopyForcedAt map[ast.Node]token.Pos
	// CopyForcedOn is the place that change writes, named as deox
	// explain names a copy ("nodes[0].kids"), "" when it has no name:
	// the copy costs a whole copy of what it holds only where the change
	// writes inside it.
	CopyForcedOn map[ast.Node]string
	// FirstChange is where each variable is first changed inside, by a
	// method that changes it, an assignment through it, a mutable borrow
	// or a match mut: where a buffer it shares with a copy is copied
	// whole (deox explain, #608 step 15). Replacing the whole variable
	// is no such change.
	FirstChange map[*types.Var]Change
	// Changes are every such change of each variable, as a set: a
	// copy's source that changes between the copy and the copy's own
	// first change has copied its buffer away by then.
	Changes map[*types.Var]map[Change]bool
	// MatchDeref marks a match, if-let or while-let subject that is a
	// handle to an enum: the patterns apply to the object behind it and
	// the bindings borrow through the handle.
	MatchDeref map[ast.Expr]bool
	// DerefCopies marks a MatchDeref subject, a shared T handle to a
	// value enum, whose object is copied for the match (#608 step 12,
	// part 3): the patterns apply to the copy, the bindings own their
	// parts of it, and nothing is held in the object.
	DerefCopies map[ast.Expr]bool
	// MatchArena marks a match, if-let or while-let subject that is a
	// borrow T of an @arena enum T: the patterns apply to the value it
	// points at, and the bindings are borrows of the arena.
	MatchArena map[ast.Expr]bool
	// MatchMut marks a match, if-let or while-let subject written
	// after mut: the bindings name its payloads where they lie.
	MatchMut map[ast.Expr]bool
	// XlBorrow marks a field selection or a method call made through a
	// ref mut handle whose result is kept as a borrow: the box behind
	// the handle counts one more borrow from there until the scope of
	// the binding ends. The value is the binding: the *ast.LetStmt, the
	// *ast.ForStmt, or the subject expression of a match, an if let or
	// a while let.
	// a while let. For a borrow made for one operation only (an argument
	// of a call, an operand of an operator, a collection being indexed)
	// that the code running meanwhile could reach through another
	// handle, it is an XlOp naming the operation: the count is released
	// when that expression has been evaluated.
	XlBorrow map[ast.Expr]any
	// XlTemps marks the operations some XlBorrow names in an XlOp.
	XlTemps map[ast.Expr]bool
	// XlExcl marks a place passed by & that is reached through a ref
	// mut handle and whose callee could reach another handle to the
	// object: the box counts a borrow from where the place is located,
	// and is held exclusively, as by a mut method, for the call
	// itself, which expects XlHeld borrows in it.
	XlExcl map[ast.Expr]bool
	// XlHeld gives, for a change made through a ref mut handle (the
	// field selection through the handle in an assignment target or a
	// & argument, the call of a mut method), the number of borrows
	// its box may hold without the change being a violation; it is 0
	// where nothing is recorded.
	XlHeld map[ast.Expr]int
	// MapStores marks the target m[k] of a plain assignment to a Map,
	// with the map's type: it inserts or replaces, where every other
	// m[k] names the value of a key that is there.
	MapStores map[*ast.IndexExpr]*types.Named
	// OpCalls are the operators that a user type defines with a method:
	// a + b on such a type is the call a.add(b), -a is a.neg(), and the
	// backends compile the call recorded here. OpAssigns are the
	// compound assignments on such a type: a += b is the plain
	// assignment a = a + b recorded here.
	OpCalls   map[ast.Expr]*ast.CallExpr
	OpAssigns map[*ast.AssignStmt]*ast.AssignStmt
	// StrAppends are the s += t on a string: the call s.push(t)
	// recorded here, which the backends compile instead.
	StrAppends map[*ast.AssignStmt]*ast.CallExpr
	// IndexMuts are the m[i, j] on a user type whose element is
	// changed: assigned, passed by &, the receiver of a mut method. The
	// call recorded here is m.index_mut(i, j), typed as the raw pointer
	// *mut E it returns in the backends, and the place is what it
	// points to; OpCalls keeps the index call for the reads.
	IndexMuts map[*ast.IndexExpr]*ast.CallExpr
	// PlaceReturns are the values returned by an index_mut, which
	// returns -> mut E: the backends return the place's address.
	PlaceReturns map[ast.Expr]bool
	// Effects records what each function keeps (docs/effects.md):
	// inferred over its package's call graph for a function with a
	// body, declared for a builtin or a C function.
	Effects map[*types.Func]Effect
	// NoPanicCalls holds each function with a body that a @nopanic
	// function reaches, itself included, with the functions with a body
	// it calls. Both backends emit such a function without a stack check
	// or a frame registration, behind an entry that checks the stack its
	// calls may use (docs/effects.md, "Stacks").
	NoPanicCalls map[*types.Func][]*types.Func
	// EffectSteps holds, for each function with a body, what its body
	// does that the effects pass judged, in the order written: the
	// operations that break an effect and the calls of the package's
	// functions, which deox check -why prints as a tree.
	EffectSteps map[*types.Func][]EffectStep
	// FuncFiles is the file each function of a checked package is
	// declared in.
	FuncFiles map[*types.Func]string
	// FnAdapts gives each function, named or held in a variable, that
	// lends a parameter and is used where a function type keeps it,
	// `fn(own T)`, the closure that stands for it: it takes the value,
	// calls the function with it lent, and drops it at its end
	// (fnadapt.go). The backends compile the closure where the
	// expression is.
	FnAdapts map[ast.Expr]*ast.FuncLit
	// Asked are the marker bounds the body of a function that is not
	// pub was found to ask of its type parameters, and of its receiver
	// type's for a method, each with the line that asks (#608 step
	// 14): what deox doc and a hover say beside the declaration, which
	// writes none of them.
	Asked map[*types.Func][]AskedBound
	// TypeAsked are the marker bounds the fields of a generic type that
	// is not pub ask of its parameters, inferred, in the order learned,
	// with the line of the field that asks each (#608 step 14, Q3).
	TypeAsked map[*types.TypeName][]AskedBound
	// Kept is where the body of a function keeps each parameter whose
	// mode was inferred as kept: what a message about a use after the
	// move, a hover and deox doc point at.
	Kept map[*types.Param]Kept
	// Lies is where the value result of a function with a body lies,
	// read from its returns (#608 step 11): the parameter every return
	// gives a part of. A function whose result is a value of its own,
	// or is trivial, has none (lies.go).
	Lies map[*types.Func]LiesIn
	// modeVars are the variables of the parameters whose mode a body
	// may learn, with the function and the parameter each stands for
	// (modes.go).
	modeVars map[*types.Var]keep
	// IfaceBoxes marks each value used where an interface is wanted:
	// boxed into an interface value, which allocates the box unless
	// the value is lent to a borrowed parameter (effects.go). Unlike
	// Boxes it holds a value of a type parameter too, which is boxed
	// in every instance.
	IfaceBoxes map[ast.Expr]*types.Named
	// Caps records what each function and each package uses of the
	// world outside the program (docs/capabilities.md, caps.go).
	Caps *Caps
	// JS holds where each extern "js" function is implemented
	// (docs/js.md, js.go).
	JS map[*types.Func]JSImport
	// DowncastIfaces are the interfaces J of the program's x as? J
	// (SPEC §3.1), each with the packages whose code asks. A program
	// with one gives every method table a finder (internal/cgen), from
	// an interface's id to the type's table for it, with a case for
	// each J the type implements; a program with none has no finder.
	DowncastIfaces map[*types.Named]map[*types.Package]bool
	// Implements reports whether t implements the interface iface, as
	// the checker says it: what a finder's cases are made from.
	Implements func(t types.Type, iface *types.Named) bool
	// JSExports names each function exported to JavaScript by @export
	// in a WebAssembly build (docs/js.md): its export's name.
	JSExports map[*types.Func]string
	// Boxes are the values of a concrete type taken where an interface
	// is wanted, with the interface: the conversion names the methods
	// of the type that the interface has.
	Boxes map[ast.Expr]*types.Named
	// TypeUses maps a type written as a name alone to what the name
	// resolves to where it is written: for the tools, which cannot
	// otherwise find a name bound in a match type's arm.
	TypeUses map[*ast.NamedType]types.Object
	// Erased maps x * m and x / s, a number and a unit's name, to the
	// number: the unit is attached or stripped by the checker, and the
	// backends compile the operand alone (docs/units.md). It maps
	// T.rescale(x) to x times the factor, a multiplication the checker
	// builds, or to x when the factor is one. It maps a command literal
	// to the block that builds its Pipeline (cmdlit.go).
	Erased map[ast.Expr]ast.Expr
	// Units maps each unit to where it is declared.
	Units map[*types.UnitSym]*DeclInfo
	// Warnings are what the checker saw that may be a mistake and is
	// not an error: the build goes on (SPEC §10, Warnings). The first is the lint
	// of a command literal's interpolation into a shell within (cmdlint.go).
	Warnings []*Error
}

// XlOp is the value of Info.XlBorrow for a borrow counted while one
// operation is evaluated: Expr is the call, the operator, the index or
// the interpolated string, of which Part, counted from one, is the
// part being formatted.
type XlOp struct {
	Expr ast.Expr
	Part int
}

// DeclInfo is one top-level declaration with its file.
type DeclInfo struct {
	File string
	Decl ast.Decl
	Func *types.Func // for functions and methods
	Var  *types.Var  // for package-level values
	// Blank is the value of a const _, which nothing names: it is
	// evaluated, as a check at build time, and never emitted.
	Blank *types.Var
	Type  *types.Named // for type declarations
}

// SelectionKind classifies x.sel.
type SelectionKind int

const (
	SelField SelectionKind = iota
	SelMethod
	SelBuiltin
	SelVariant
	SelPkgMember
	SelType
	// SelConst is a constant of a numeric type, T.max, T.min or
	// T.epsilon: Const is the literal it stands for, already typed.
	SelConst
)

// Selection is a resolved x.sel.
type Selection struct {
	Kind    SelectionKind
	Recv    types.Type   // the receiver expression's type (fields and methods)
	Index   int          // field index
	Field   *types.Field // field
	Method  *types.Func  // declared method; nil for interface dispatch
	Sig     *types.Signature
	Dynamic bool     // dispatched through an interface or a type parameter
	Derefs  int      // ref auto-derefs applied
	Raw     bool     // through a raw pointer rather than a ref
	Const   ast.Expr // SelConst: the literal
	// FromTemp marks a field read out of a value that no variable owns
	// and that is no borrow: the result of a call, of a ?, of a block.
	// Taking the field then takes the temporary apart, and what is left
	// of it is dropped field by field (SPEC §2.9).
	FromTemp bool
	Builtin  string
	Obj      types.Object // package member
	Variant  *VariantInfo
	// Bits is the field of a @bits struct a SelField reads: Field is
	// then the struct's word, which the bits are a part of (bits.go).
	Bits *types.BitField
}

// CallKind classifies a call.
type CallKind int

const (
	CallFunc CallKind = iota
	CallMethod
	CallValue // a function value
	CallVariant
	CallBuiltin
	CallConversion
	CallDefault
	CallIntOp // T.wrapping_add(a, b) and its kin: Conv names the operation
	// CallCarry is T.add_carry(a, b, c) or T.sub_borrow(a, b, c), Conv
	// naming which, on a u32 or u64 ConvType: the sum or difference and
	// the carry out, a pair of T.
	CallCarry
	// CallEnumOp is an enum ordinal operation. Conv "ordinal" is the
	// conversion ConvType(e) of an enum to an integer; "from_ordinal"
	// and "count" are E.from_ordinal(n) and E.count() on the enum
	// ConvType.
	CallEnumOp
	// CallBitsOp is T.from_bits(raw), Conv "from_bits" with ConvType
	// the @bits struct, or v.bits(), Conv "bits" with ConvType the
	// struct's integer; Args holds raw or v (docs/layout.md).
	CallBitsOp
	// CallMmio is regs.f.read() or regs.f.write(v) of a register of an
	// @mmio struct, in Mmio; Args holds v (mmio.go).
	CallMmio
)

// CallInfo is a resolved call.
type CallInfo struct {
	Kind     CallKind
	Mmio     *MmioAccess
	Fn       *types.Func
	Sig      *types.Signature // after inference
	Binds    map[*types.TypeParam]types.Type
	Args     []ast.Expr // arguments in parameter order
	Extra    []ast.Expr // the variadic part of a call to a C function
	Recv     ast.Expr   // method receiver
	Dynamic  bool
	Derefs   int
	Builtin  string
	Variant  *VariantInfo
	ConvType types.Type
	Conv     string // "truncate" or "saturate" for T.truncate(x) and T.saturate(x); "" traps
	// Lanes is, for Conv "shuffle", the lane of the operands each lane
	// of the result is taken from: the receiver's, then the other's.
	Lanes []int64
	// Static is T.name(...) on a type parameter, a function T's
	// interface bound asks it to declare: Fn is nil, and code generation
	// finds the function on the type T is bound to.
	Static *StaticRef
	// ArgsFirst says the arguments are written before the receiver:
	// k * v is the call v.scale(k), and operands are evaluated as
	// written (SYNTAX §14), so the backends evaluate k before v.
	ArgsFirst bool
}

// StaticRef is T.name on a type parameter T.
type StaticRef struct {
	Of   *types.TypeParam
	Name string
}

// TagTest is x == V for a variant V without a payload: Value is x.
type TagTest struct {
	Value   ast.Expr
	Variant *VariantInfo
}

// VariantInfo is a resolved enum variant for a given instance.
type VariantInfo struct {
	Enum    *types.Named // the instantiated enum
	Variant *types.Variant
}

// ClosureInfo describes a function literal.
type ClosureInfo struct {
	Sig      *types.Signature
	Captures []*types.Var // outer variables used, in first-use order
	Escapes  bool
	// Task is set on a closure that is the body of a task: spawned, or
	// passed to a task scope's spawn. What it captures crosses to the
	// task, so the closure's builder marks it shared.
	Task bool
	// ByRef are the captures a task of a scope borrows from the frame
	// of the with (docs/scopes.md, step 5): the environment holds a
	// pointer to each. The value says whether the task changes it, so
	// that what the task stored there is marked shared when the task
	// ends, before its scope's wait returns.
	ByRef map[*types.Var]bool
	// Copies are the captures of values that the closure keeps a copy
	// of (#608 step 9c): the variable stays where it was, the
	// environment holds a copy, and the environment's drop drops it.
	Copies map[*types.Var]bool
	// Shares is set on a closure whose environment may cross tasks
	// (closureShares, SPEC §6.3, #2222): its builder gives the
	// environment's descriptor a share, which the walk of a value that
	// crosses calls.
	Shares bool
	// mutated are the captures the body assigns, mutates or moves;
	// copyChanged those it changes in its own copy, by a place not
	// reached through a handle, by a field or a method's receiver
	// (#2155).
	mutated     map[*types.Var]bool
	copyChanged map[*types.Var]bool
}

// ErrConversion records how an error type converts on ? or or.
type ErrConversion struct {
	Kind    ConvKind
	From    types.Type
	To      types.Type
	Variant *types.Variant // for ConvLift
}

// ConvKind is an error conversion kind.
type ConvKind int

const (
	ConvNone ConvKind = iota // identical
	ConvLift                 // into an enum variant
	ConvBox                  // into the Error interface
)

// IterKind classifies a for loop.
type IterKind int

const (
	IterRange IterKind = iota
	IterSlice
	IterArray
	IterList
	IterChan
	IterNext // the Iterator protocol
	IterMap  // (key, value) pairs of a Map, borrowed
	IterSet  // the members of a Set, borrowed
	// IterFields is `for f in fields[T]`, unrolled per field by code
	// generation; Elem is the *types.FieldHandle f has.
	IterFields
	// IterVariants is `for v in variants[T]`, unrolled per variant;
	// Elem is the *types.VariantHandle v has.
	IterVariants
)

// IterInfo describes a for loop's iteration.
type IterInfo struct {
	Kind     IterKind
	Elem     types.Type
	NextSig  *types.Signature
	NextFn   *types.Func
	Borrowed bool
	// Enumerated is set for a walk of a List, a slice or an array
	// through enumerate (ast.ForStmt.Enumerate): the pattern is a pair,
	// its first the index, an int, and its second the element.
	Enumerated bool
	// Derefs is, for IterNext, the handles next() is reached through:
	// a ref mut T iterated calls T's next on the object behind it.
	Derefs int
}

func newInfo() *Info {
	return &Info{
		Types:          map[ast.Expr]types.Type{},
		Asked:          map[*types.Func][]AskedBound{},
		TypeAsked:      map[*types.TypeName][]AskedBound{},
		Consts:         map[ast.Expr]*Folded{},
		AsmFuncArgs:    map[*ast.AsmItem]string{},
		AsmUnchecked:   map[*types.Func]bool{},
		Values:         map[ast.Expr]*Value{},
		Literals:       map[ast.Expr]*Literal{},
		Uses:           map[*ast.Ident]types.Object{},
		Defs:           map[ast.Node]*types.Var{},
		Narrows:        map[*types.Var]*types.Var{},
		Selections:     map[*ast.SelectorExpr]*Selection{},
		Calls:          map[*ast.CallExpr]*CallInfo{},
		Variants:       map[ast.Expr]*VariantInfo{},
		Patterns:       map[ast.Pattern]*VariantInfo{},
		PatConsts:      map[*ast.VariantPat]ast.Expr{},
		TagTests:       map[*ast.BinaryExpr]*TagTest{},
		MixedCompares:  map[*ast.BinaryExpr]bool{},
		OpCalls:        map[ast.Expr]*ast.CallExpr{},
		OpAssigns:      map[*ast.AssignStmt]*ast.AssignStmt{},
		StrAppends:     map[*ast.AssignStmt]*ast.CallExpr{},
		IndexMuts:      map[*ast.IndexExpr]*ast.CallExpr{},
		PlaceReturns:   map[ast.Expr]bool{},
		Closures:       map[*ast.FuncLit]*ClosureInfo{},
		Conversions:    map[ast.Expr]*ErrConversion{},
		Iters:          map[*ast.ForStmt]*IterInfo{},
		FieldOps:       map[ast.Expr]*FieldOp{},
		FillStmts:      map[*ast.FillStmt]*types.Var{},
		VariantOps:     map[ast.Expr]*VariantOp{},
		VariantLits:    map[*ast.StructLit]*types.Var{},
		MatchTypes:     map[*ast.MatchExpr]*MatchTypeInfo{},
		ParamMatches:   map[*ast.MatchExpr]*ParamMatch{},
		ArenaMakes:     map[*ast.CallExpr]*ArenaMake{},
		KernelRuns:     map[*ast.CallExpr]*KernelRun{},
		Funcs:          map[*ast.FuncDecl]*types.Func{},
		Decls:          map[*types.Package][]*DeclInfo{},
		BoxedFields:    map[*types.Named][]string{},
		StructLits:     map[*ast.StructLit]*types.Named{},
		FuncRefs:       map[ast.Expr]*types.Func{},
		Borrowed:       map[ast.Expr]bool{},
		ValueCopies:    map[ast.Expr]bool{},
		MovedParams:    map[*types.Var]bool{},
		ValueMoves:     map[ast.Expr]bool{},
		ForCopies:      map[*ast.ForStmt]bool{},
		CopyWhy:        map[ast.Node]string{},
		CopyForcedAt:   map[ast.Node]token.Pos{},
		CopyForcedOn:   map[ast.Node]string{},
		FirstChange:    map[*types.Var]Change{},
		Changes:        map[*types.Var]map[Change]bool{},
		InPlace:        map[*ast.BindPat]InPlace{},
		TupleViews:     map[*ast.TupleLit]bool{},
		Lent:           map[ast.Expr]LentKind{},
		InBounds:       map[*ast.IndexExpr]bool{},
		LanesInBounds:  map[*ast.CallExpr]bool{},
		CpuFeatures:    map[*types.Func]uint64{},
		CtInstr:        map[*types.Func]bool{},
		Clones:         map[*types.Func][]string{},
		CpuTests:       map[*ast.CallExpr]uint64{},
		MatchDeref:     map[ast.Expr]bool{},
		DerefCopies:    map[ast.Expr]bool{},
		MatchArena:     map[ast.Expr]bool{},
		MatchMut:       map[ast.Expr]bool{},
		XlBorrow:       map[ast.Expr]any{},
		XlTemps:        map[ast.Expr]bool{},
		XlExcl:         map[ast.Expr]bool{},
		XlHeld:         map[ast.Expr]int{},
		MapStores:      map[*ast.IndexExpr]*types.Named{},
		Effects:        map[*types.Func]Effect{},
		NoPanicCalls:   map[*types.Func][]*types.Func{},
		EffectSteps:    map[*types.Func][]EffectStep{},
		FuncFiles:      map[*types.Func]string{},
		Kept:           map[*types.Param]Kept{},
		Lies:           map[*types.Func]LiesIn{},
		FnAdapts:       map[ast.Expr]*ast.FuncLit{},
		modeVars:       map[*types.Var]keep{},
		SafeOps:        map[ast.Node]bool{},
		IndexAdds:      map[*ast.BinaryExpr]bool{},
		IndexArith:     map[*ast.BinaryExpr]bool{},
		IfaceBoxes:     map[ast.Expr]*types.Named{},
		Boxes:          map[ast.Expr]*types.Named{},
		JS:             map[*types.Func]JSImport{},
		DowncastIfaces: map[*types.Named]map[*types.Package]bool{},
		JSExports:      map[*types.Func]string{},
		Caps:           &Caps{Funcs: map[*types.Func]*FuncCaps{}, Packages: map[*types.Package]*FuncCaps{}},
		Erased:         map[ast.Expr]ast.Expr{},
		TypeUses:       map[*ast.NamedType]types.Object{},
		Units:          map[*types.UnitSym]*DeclInfo{},
		RingCalls:      map[ast.Expr]*ast.CallExpr{},
	}
}

// CtTest is a @ct_test(N) function: N is the length of its inputs.
type CtTest struct {
	Func *types.Func
	N    int64
}

// Kept is where a function's body was found to keep a parameter whose
// mode it infers (modes.go): the first use that keeps it.
type Kept struct {
	File string
	Pos  token.Pos
}

// AsksWord is how the tools introduce a bound read from a body, "asks
// T: copyable": one word, so that the mark of an inferred bound is
// changed in one place.
const AsksWord = "asks"

// AskedBound is a marker bound read from a function's body, or from its
// signature: the type parameter, the marker, and where it is asked.
type AskedBound struct {
	Param  string
	Marker string
	// Recv is set for a parameter of a method's receiver type: the
	// bound narrows the method, not the type.
	Recv bool
	// Sig is set for a bound a parameter's or the result's type asks,
	// `m: Map[K, V]` asking K: hashable: read from the signature, at
	// Line, not from the body.
	Sig  bool
	File string
	Line int
}

// Asks are the bounds fn's body asks, grouped by type parameter in the
// order the body asked for each: "T: copyable + equatable".
func (info *Info) Asks(fn *types.Func) []string {
	return groupAsks(info.Asked[fn])
}

// groupAsks groups asked bounds by type parameter, in the order each
// was asked.
func groupAsks(asked []AskedBound) []string {
	var order []string
	by := map[string][]string{}
	for _, a := range asked {
		if by[a.Param] == nil {
			order = append(order, a.Param)
		}
		by[a.Param] = append(by[a.Param], a.Marker)
	}
	var out []string
	for _, p := range order {
		out = append(out, p+": "+strings.Join(by[p], " + "))
	}
	return out
}

// TypeAsksFrom says where a private type's asked bounds were read.
const TypeAsksFrom = "its fields"

// TypeAsks are the bounds the fields of the private generic type tn
// ask, grouped by type parameter: "K: hashable + equatable".
func (info *Info) TypeAsks(tn *types.TypeName) []string {
	return groupAsks(info.TypeAsked[tn])
}

// AsksFrom says where fn's asked bounds were read: "the body", or "the
// declaration" when its signature asks one of them.
func (info *Info) AsksFrom(fn *types.Func) string {
	return AsksFrom(info.Asked[fn])
}

// AsksFrom is Info.AsksFrom for a list of asked bounds.
func AsksFrom(asked []AskedBound) string {
	for _, a := range asked {
		if a.Sig {
			return "the declaration"
		}
	}
	return "the body"
}

// KeptParam is a parameter a function keeps with no mode written: the
// mode was read from its body, or from the interface its type claims.
type KeptParam struct {
	// Name is the parameter's; Recv is set for a method's receiver.
	Name string
	Recv bool
	// Line is the line of the function's file that keeps it, or 0 when
	// an interface the type claims says so.
	Line int
}

// KeptVar reports whether v is a parameter its function keeps with no
// mode written, and the line of the body that keeps it: 0 when an
// interface the type claims says so.
func (info *Info) KeptVar(v *types.Var) (line int, ok bool) {
	k, is := info.modeVars[v]
	if !is || k.fn == nil || k.fn.Sig == nil {
		return 0, false
	}
	prm := modeOf(k.fn.Sig, k.index)
	if prm == nil || prm.Mode != ast.Own {
		return 0, false
	}
	return info.Kept[prm].Pos.Line, true
}

// Keeps lists the parameters fn keeps that its source writes no mode
// for, the receiver first: what a caller gives up and the declaration
// does not show.
func (info *Info) Keeps(fn *types.Func) []KeptParam {
	if fn == nil || fn.Sig == nil || fn.Decl == nil || fn.Decl.Body == nil {
		return nil
	}
	var out []KeptParam
	add := func(prm *types.Param, d *ast.Param, recv bool) {
		if prm == nil || d == nil || prm.Mode != ast.Own || d.Mode != ast.Borrow {
			return
		}
		out = append(out, KeptParam{Name: d.Name, Recv: recv, Line: info.Kept[prm].Pos.Line})
	}
	add(fn.Sig.Recv, fn.Decl.Receiver, true)
	for i, prm := range fn.Sig.Params {
		if i < len(fn.Decl.Params) {
			add(prm, fn.Decl.Params[i], false)
		}
	}
	return out
}

// InPlace is a let the backends may bind to the place its value is read
// from (Info.InPlace): the let's variable is still a borrow when its
// function's body has been checked, so nothing changes the place while
// it lives; no closure captures it and no onexit or onerror names it,
// either of which keeps it in a slot of its own; and the place is under
// a local or a parameter of the let's own function, through fields and
// the elements of arrays and Lists alone. Place is that place: the let's
// value, or the List of `l.get(i) or <a jump>` (ListGet), whose element
// is bound where it lies.
type InPlace struct {
	Place   ast.Expr
	ListGet bool
}

// Change is where a variable is changed inside, whether that is a
// mutable borrow passed on, which may change it or not, and the path of
// fields under the variable that it writes, "items" for c.items.push(1),
// "" for the variable itself (deox explain: a struct's change copies
// only the buffer it writes into); Deep, that it writes inside an object
// reached through a handle stored there, which changes no buffer of the
// variable's own.
type Change struct {
	Pos    token.Pos
	Borrow bool
	Path   string
	Deep   bool
}

// LentKind is where a value lies (Info.Lent).
type LentKind uint8

const (
	// LentNone is a value of its own, which is never recorded.
	LentNone LentKind = iota
	// LentYes is a value in storage another owns.
	LentYes
	// LentMaybe is a value that lies in another's storage on some
	// paths and is the expression's own on others.
	LentMaybe
)

// closureShares reports whether a closure's environment may cross a
// task boundary (SPEC §6.3, #2222): it captures something, every
// capture is shareable, and its body assigns, changes or moves none of
// them, in place or in its own copy, so that tasks that call it at once
// only read what it holds.
func closureShares(ci *ClosureInfo) bool {
	if len(ci.Captures) == 0 || len(ci.mutated) > 0 || len(ci.copyChanged) > 0 {
		return false
	}
	for _, v := range ci.Captures {
		if !types.IsShareable(v.Type) {
			return false
		}
	}
	return true
}
