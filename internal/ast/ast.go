// Package ast defines the syntax tree of deox as produced by the
// parser. Nothing here is resolved or typed; names are strings and every
// position refers back to the source.
package ast

import "github.com/poolpOrg/deox/internal/token"

// Node is any syntax tree node.
type Node interface {
	Pos() token.Pos
}

// ---------------------------------------------------------------------------
// File and declarations

// File is one source file.
type File struct {
	Name  string
	Attrs []*Attr // file-level attributes, e.g. @build(...)
	Decls []Decl
	// Script is set when the first line is #!. Stmts are a script's
	// statements at the top level, in order, the body of the main the
	// checker writes for it (SPEC §11.15).
	Script bool
	Stmts  []Stmt
}

func (f *File) Pos() token.Pos { return token.Pos{Line: 1, Col: 1} }

// Attr is @name or @name(args).
type Attr struct {
	At   token.Pos
	Name string
	Args []Expr
	// ArgNames, when not nil, holds the name each argument was written
	// with, as `@test(seeds: 500)` writes it, or "" for one written
	// alone; it is as long as Args.
	ArgNames []string
}

func (a *Attr) Pos() token.Pos { return a.At }

// Decl is a top-level declaration.
type Decl interface {
	Node
	declNode()
}

// ImportDecl is `import "path"` or `import alias "path"`.
type ImportDecl struct {
	At    token.Pos
	Alias string
	Path  string
}

// LinkDecl is `link "lib"`.
type LinkDecl struct {
	At  token.Pos
	Lib string
}

// ValueDecl is a package-level `let`, `let mut` or `const`.
type ValueDecl struct {
	At      token.Pos
	Attrs   []*Attr
	Pub     bool
	Mutable bool
	// Const marks a `const`: a let whose value the compiler must
	// compute when the program is built (docs/consteval.md).
	Const bool
	Kw    token.Pos // the let, mut or const
	Name  string
	Type  Type // may be nil
	Value Expr // may be nil for var
	// Embedded marks a Value the checker wrote: the contents of the
	// file an @embed names.
	Embedded bool
}

// Mode is a parameter passing mode (SPEC §2.9).
type Mode int

const (
	Borrow Mode = iota
	Mut
	Own
)

func (m Mode) String() string {
	switch m {
	case Mut:
		return "mut"
	case Own:
		return "own"
	}
	return "borrow"
}

// Param is a function parameter. For a receiver, Name may be empty in an
// interface method signature.
type Param struct {
	At   token.Pos
	Name string
	Mode Mode
	Type Type // nil for a bare receiver mode in an interface
	// Variadic marks `xs: ..T`, the last parameter of a function: Type
	// is T as written, the callee sees a []T, and a call packs what it
	// passes there.
	Variadic bool
	// Shared marks `tile: group [N]T`, a kernel's workgroup memory
	// (docs/gpu.md): Mode is Mut, and gpu.Device.run takes no argument
	// for it. It was written `shared [N]T` before #608 step 12 made
	// shared the handle's keyword.
	Shared bool
	// Default is the expression of `p: T = expr`, evaluated for each
	// call that leaves the argument out.
	Default Expr
}

func (p *Param) Pos() token.Pos { return p.At }

// TypeParam is a generic parameter: `T`, `T: Bound`, `T: A + B`, `N: int`.
type TypeParam struct {
	At     token.Pos
	Name   string
	Bounds []Type // may be empty
}

// Constraint is one clause of a `where`: `T: A + B` or `T.Item == U`.
type Constraint struct {
	At     token.Pos
	Left   Type
	Bounds []Type // for `Left: A + B`
	Equal  Type   // for `Left == Equal`
}

// FuncDecl is a function or method declaration. Body is nil for an extern
// function or an interface method.
type FuncDecl struct {
	At       token.Pos
	Attrs    []*Attr
	Pub      bool
	Extern   string // "c" for extern "c"
	Receiver *Param // nil for a plain function
	// Owner is the type an associated function is declared on, with the
	// names it gives the type's parameters: `fn List[T].filled(...)`.
	Owner      *NamedType
	Name       string
	TypeParams []*TypeParam
	ParamsAt   token.Pos // the parenthesis that opens the parameters
	Params     []*Param
	Variadic   bool      // extern only: a trailing `...`, C's variadic part
	ParamsEnd  token.Pos // the parenthesis that closes the parameters
	Result     Type      // nil: returns nothing, cannot fail; -> borrow T is a *BorrowType
	ResultMut  bool      // `-> mut E`: index_mut's place in its mut receiver
	From       string    // parameter the returned borrow derives from

	// A Result written `-> borrow T` is the type borrow T: what an arena
	// made, or, of another type, a borrowed result until #608 step 11's
	// part 7 (SPEC §2.9). FromAt is the word from, FromEnd the token
	// after its parameter's name: where a fix that takes the words out
	// edits.
	FromAt, FromEnd token.Pos

	Where []*Constraint
	Body  *Block
	// Asm is the body of a function written in assembly,
	// extern "c" fn f(...) asm { blocks } (docs/asm.md): the blocks,
	// with no Body.
	Asm *AsmStmt
	// Arrow is the => of a body written after it: `=> x`, whose Body the
	// parser makes at Arrow as `{ return x }` in a function with a
	// result, or as `{ x }` in one without, where x may also be one
	// assignment or send, as in a match arm; so that it is checked and
	// compiled as the block it stands for. Or `=> { ... }`, whose Body
	// is the block written, opening after Arrow. It is not valid for a
	// body written as a block alone.
	Arrow token.Pos
}

// ArrowBody returns the one statement of d's body when it is written
// => x: a return of x, or x as a statement.
func (d *FuncDecl) ArrowBody() (Stmt, bool) {
	if !d.Arrow.IsValid() || d.Body == nil || d.Body.At != d.Arrow || len(d.Body.Stmts) != 1 {
		return nil, false
	}
	return d.Body.Stmts[0], true
}

// Field is a struct field or an enum variant payload field.
type Field struct {
	At    token.Pos
	Attrs []*Attr // @tag(...), before a struct's field (docs/reflection.md)
	Pub   bool
	Mut   bool   // `mut name: T`, a field of an @arena struct assigned through a borrow
	Name  string // may be empty in an enum variant payload
	Type  Type
}

// StructDecl is `struct Name[...] : Iface { fields }`.
type StructDecl struct {
	At         token.Pos
	Attrs      []*Attr
	Pub        bool
	Name       string
	TypeParams []*TypeParam
	Implements []Type
	Fields     []*Field
	End        token.Pos // the closing brace
}

// Variant is one enum variant.
type Variant struct {
	At     token.Pos
	Attrs  []*Attr // `@tag(...)`, before the variant (docs/reflection.md)
	Name   string
	Fields []*Field
	End    token.Pos // the closing parenthesis, when there are fields
}

// EnumDecl is `enum Name[...] { variants }`.
type EnumDecl struct {
	At         token.Pos
	Attrs      []*Attr
	Pub        bool
	Name       string
	TypeParams []*TypeParam
	Variants   []*Variant
	End        token.Pos // the closing brace
}

// InterfaceDecl is `interface Name[...] { type Item; fn ... }`.
type InterfaceDecl struct {
	At         token.Pos
	Attrs      []*Attr
	Pub        bool
	Name       string
	TypeParams []*TypeParam
	// AssocTypes are the interface's associated types, `type Item` or
	// with bounds every implementer's binding meets, `type Failure:
	// Error` (#1441).
	AssocTypes []*TypeParam
	Methods    []*FuncDecl
	End        token.Pos // the closing brace
}

// TypeDecl is `type Name = T`, a distinct named type.
type TypeDecl struct {
	At         token.Pos
	Attrs      []*Attr
	Pub        bool
	Name       string
	TypeParams []*TypeParam
	Type       Type
}

// UnitDecl is `unit m`, a base unit, `unit N = kg * m / s**2`, an
// alias of a unit expression, or `unit km = 1000 * m`, a scaled unit,
// whose expression has a factor other than one (docs/units.md).
type UnitDecl struct {
	At   token.Pos
	Pub  bool
	Name string
	Expr UnitExpr // nil for a base unit
}

// UnitExpr is a unit expression: names of units, `*`, `/`, `**` with an
// integer literal, the literal `1`, and parentheses. In a scaled unit's
// declaration it may also hold the factor: number literals and names
// of package-level lets.
type UnitExpr interface {
	Node
	unitNode()
}

// UnitName is a unit by name, `m` or `si.m`.
type UnitName struct {
	At   token.Pos
	Path []string
}

// UnitOne is the literal `1`: no unit at all.
type UnitOne struct{ At token.Pos }

// UnitNum is a number other than 1 in a unit expression, `1000` in
// `unit km = 1000 * m`: a factor of a scaled unit. Kind is INT or FLOAT.
type UnitNum struct {
	At   token.Pos
	Kind token.Kind
	Lit  string
}

// UnitOp is `X * Y` or `X / Y`; Op is MUL or QUO.
type UnitOp struct {
	At   token.Pos
	Op   token.Kind
	X, Y UnitExpr
}

// UnitPow is `X ** N`.
type UnitPow struct {
	At  token.Pos
	X   UnitExpr
	N   int
	Lit string // N as written
}

// UnitParen is `(X)`.
type UnitParen struct {
	At token.Pos
	X  UnitExpr
}

func (e *UnitName) Pos() token.Pos  { return e.At }
func (e *UnitOne) Pos() token.Pos   { return e.At }
func (e *UnitNum) Pos() token.Pos   { return e.At }
func (e *UnitOp) Pos() token.Pos    { return e.At }
func (e *UnitPow) Pos() token.Pos   { return e.At }
func (e *UnitParen) Pos() token.Pos { return e.At }

func (*UnitName) unitNode()  {}
func (*UnitOne) unitNode()   {}
func (*UnitNum) unitNode()   {}
func (*UnitOp) unitNode()    {}
func (*UnitPow) unitNode()   {}
func (*UnitParen) unitNode() {}

func (d *ImportDecl) Pos() token.Pos    { return d.At }
func (d *LinkDecl) Pos() token.Pos      { return d.At }
func (d *ValueDecl) Pos() token.Pos     { return d.At }
func (d *FuncDecl) Pos() token.Pos      { return d.At }
func (d *StructDecl) Pos() token.Pos    { return d.At }
func (d *EnumDecl) Pos() token.Pos      { return d.At }
func (d *InterfaceDecl) Pos() token.Pos { return d.At }
func (d *TypeDecl) Pos() token.Pos      { return d.At }
func (d *UnitDecl) Pos() token.Pos      { return d.At }

func (*ImportDecl) declNode()    {}
func (*LinkDecl) declNode()      {}
func (*ValueDecl) declNode()     {}
func (*FuncDecl) declNode()      {}
func (*StructDecl) declNode()    {}
func (*EnumDecl) declNode()      {}
func (*InterfaceDecl) declNode() {}
func (*TypeDecl) declNode()      {}
func (*UnitDecl) declNode()      {}

// ---------------------------------------------------------------------------
// Types

// Type is a syntactic type expression.
type Type interface {
	Node
	typeNode()
}

// ConstType is an integer constant written as a type argument, the 4 of
// `Simd[f32, 4]`: what a constant parameter `N: int` takes.
type ConstType struct {
	At  token.Pos
	Lit string
}

// UnitArgType is a unit written as a type argument, the m/s of
// `Vec3[m/s]`: what a unit parameter `U: unit` takes. A unit that is a
// name alone, `Vec3[m]`, is a NamedType, which the checker reads as a
// unit where the parameter is one.
type UnitArgType struct {
	At   token.Pos
	Unit UnitExpr
}

// NamedType is `Name`, `pkg.Name`, or `Name[Args]`; with Unit set it is
// a built-in number with a unit, `f64[m/s]` (docs/units.md).
type NamedType struct {
	At   token.Pos
	Path []string
	Args []Type
	Unit UnitExpr
	End  token.Pos // the closing bracket, when there are arguments
}

// KnownType is a type the checker resolves itself, standing in the
// code it builds for a literal (a CollectionLit's lowering), which no
// source spells.
type KnownType struct {
	At token.Pos
}

// ArrayType is `[N]T`.
type ArrayType struct {
	At   token.Pos
	Len  Expr
	Elem Type
}

// SliceType is `[]T`.
type SliceType struct {
	At   token.Pos
	Elem Type
}

// TupleType is `(A, B)`; with no elements it is the unit type `()`.
type TupleType struct {
	At    token.Pos
	Elems []Type
	End   token.Pos // the closing parenthesis
}

// RefType is `ref T` or `ref mut T`.
type RefType struct {
	At   token.Pos
	Mut  bool
	Elem Type
	// Shared is `shared T`, spelt so: the handle of #608 step 12, read
	// as `ref mut T` while the tree moves to it (docs/shared.md).
	Shared bool
}

// WeakType is `weak T` or `weak mut T`.
type WeakType struct {
	At   token.Pos
	Mut  bool
	Elem Type
}

// ChanType is `chan T`.
type ChanType struct {
	At   token.Pos
	Elem Type
}

// FuncType is `fn(A, B) -> R`, or `extern "c" fn(A, B) -> R` for a C
// function pointer, which may carry the effects a call of it keeps:
// `@noblock extern "c" fn(A) -> R`.
type FuncType struct {
	At        token.Pos
	Attrs     []*Attr // the effects written before extern
	Extern    string
	Params    []*Param
	Variadic  bool      // extern only: a trailing `...`
	ParamsEnd token.Pos // the parenthesis that closes the parameters
	Result    Type
}

// OptionalType is `T?`, Option[T]. The suffix applies to the whole
// type to its left: `chan T?` is an optional channel (SPEC §1).
type OptionalType struct {
	Elem Type
	End  token.Pos // the ?
}

// FallibleType is `T!`, Result[T, Error] with Error as it is named
// where the type is written: the package's own, else the prelude's.
type FallibleType struct {
	Elem Type
	End  token.Pos // the !
}

// PtrType is `*T` or `*mut T`, unsafe only.
type PtrType struct {
	At   token.Pos
	Mut  bool
	Elem Type
}

func (t *NamedType) Pos() token.Pos    { return t.At }
func (t *ConstType) Pos() token.Pos    { return t.At }
func (t *UnitArgType) Pos() token.Pos  { return t.At }
func (t *ArrayType) Pos() token.Pos    { return t.At }
func (t *KnownType) Pos() token.Pos    { return t.At }
func (t *SliceType) Pos() token.Pos    { return t.At }
func (t *TupleType) Pos() token.Pos    { return t.At }
func (t *RefType) Pos() token.Pos      { return t.At }
func (t *WeakType) Pos() token.Pos     { return t.At }
func (t *ChanType) Pos() token.Pos     { return t.At }
func (t *FuncType) Pos() token.Pos     { return t.At }
func (t *PtrType) Pos() token.Pos      { return t.At }
func (t *OptionalType) Pos() token.Pos { return t.Elem.Pos() }
func (t *FallibleType) Pos() token.Pos { return t.Elem.Pos() }

func (*NamedType) typeNode()    {}
func (*ConstType) typeNode()    {}
func (*UnitArgType) typeNode()  {}
func (*BoundSet) typeNode()     {}
func (*BoundParam) typeNode()   {}
func (*BorrowType) typeNode()   {}
func (*ArrayType) typeNode()    {}
func (*KnownType) typeNode()    {}
func (*SliceType) typeNode()    {}
func (*TupleType) typeNode()    {}
func (*RefType) typeNode()      {}
func (*WeakType) typeNode()     {}
func (*ChanType) typeNode()     {}
func (*FuncType) typeNode()     {}
func (*PtrType) typeNode()      {}
func (*OptionalType) typeNode() {}
func (*FallibleType) typeNode() {}

// ---------------------------------------------------------------------------
// Statements

// Stmt is a statement.
type Stmt interface {
	Node
	stmtNode()
}

// Block is `{ stmts }`. Value is the trailing expression when the block is
// in value position (SYNTAX.md §18); nil otherwise.
type Block struct {
	At    token.Pos
	Stmts []Stmt
	End   token.Pos
	// Arrow marks the body of an if, an else, a for or a while written
	// `=> stmt` (SYNTAX §8): At is the =>, and Stmts the one statement,
	// the block it stands for. A function's is FuncDecl.Arrow.
	Arrow bool
}

// ExprStmt is an expression used as a statement.
type ExprStmt struct{ X Expr }

// LetStmt is `let pat = v` or `let mut name: T = v`.
type LetStmt struct {
	At      token.Pos
	Mutable bool
	Pattern Pattern
	Type    Type // may be nil
	Value   Expr // may be nil for var
}

// AssignStmt is `lhs = rhs` or `lhs op= rhs`.
type AssignStmt struct {
	At  token.Pos
	Op  token.Kind // ASSIGN or an op-assign
	LHS Expr
	RHS Expr
}

// SendStmt is `ch <- v`.
type SendStmt struct {
	At    token.Pos
	Chan  Expr
	Value Expr
}

// ReturnStmt is `return` or `return v`.
type ReturnStmt struct {
	At    token.Pos
	Value Expr
}

// FillStmt is `f: value` in the body of a loop that fills a struct
// literal: the value of the field f is about in this round.
type FillStmt struct {
	At    token.Pos
	Name  string
	Value Expr
}

// BreakStmt is `break` or `break label`.
type BreakStmt struct {
	At    token.Pos
	Label string
}

// ContinueStmt is `continue` or `continue label`.
type ContinueStmt struct {
	At    token.Pos
	Label string
}

// IfStmt is `if cond { } else ...`. When Let is non-nil it is an
// `if let pat = X` and Cond is the scrutinee. Else is a *Block or an *IfStmt.
type IfStmt struct {
	At  token.Pos
	Let Pattern
	Own bool // `if let pat = own x`: the subject is consumed, as in `match own x`
	// Mut is `if let pat = mut x`: the bindings are the payloads of
	// x themselves, to change in place, as in `match mut x`.
	Mut  bool
	Cond Expr
	Then *Block
	Else Stmt
}

// ForStmt is `for pat in iter { }`.
type ForStmt struct {
	At      token.Pos
	Attrs   []*Attr // written before the loop: @bound(n) (SPEC §6.1)
	Label   string
	LabelAt token.Pos // the label, when there is one
	Pattern Pattern
	Iter    Expr
	Body    *Block
	// Comma is set for for i, x in xs, Go's spelling, read as the tuple
	// pattern (i, x) for the checker to say what deox writes (#1540).
	Comma token.Pos
	// Enumerate is set by the checker for for (i, x) in enumerate(xs)
	// over a List, a slice or an array: the call as written, with Iter
	// then xs itself, walked as for x in xs walks it, borrowed, the
	// index beside each element (#1540).
	Enumerate *CallExpr
}

// WhileStmt is `while cond { }` or `while let pat = cond { }`.
type WhileStmt struct {
	At      token.Pos
	Attrs   []*Attr // written before the loop: @bound(n) (SPEC §6.1)
	Label   string
	LabelAt token.Pos // the label, when there is one
	Let     Pattern
	Own     bool // `while let pat = own x`: x is consumed each time round
	Mut     bool // `while let pat = mut x`: the bindings change x in place
	Cond    Expr
	Body    *Block
}

// LoopStmt is `loop { }`.
type LoopStmt struct {
	At      token.Pos
	Attrs   []*Attr // written before the loop: @bound(n) (SPEC §6.1)
	Label   string
	LabelAt token.Pos // the label, when there is one
	Body    *Block
}

// ExitStmt is `onexit stmt` or `onerror stmt`.
type ExitStmt struct {
	At    token.Pos
	OnErr bool
	Stmt  Stmt
}

// DiscardStmt is `discard expr`.
type DiscardStmt struct {
	At token.Pos
	X  Expr
}

// WithBinding is one `name = value` in a with header.
type WithBinding struct {
	At    token.Pos
	Name  string
	Value Expr
}

func (b *WithBinding) Pos() token.Pos { return b.At }

// WithStmt is `with a = x, b = y { }`.
type WithStmt struct {
	At       token.Pos
	Bindings []*WithBinding
	Body     *Block
}

// UnsafeStmt is `unsafe { }`.
type UnsafeStmt struct {
	At   token.Pos
	Body *Block
}

// AsmStmt is `asm { amd64 { ... } arm64 { ... } }`: inline assembly,
// a block per architecture (docs/asm.md).
type AsmStmt struct {
	At     token.Pos
	Blocks []*AsmBlock
	End    token.Pos
}

// AsmBlock is one architecture's block of an asm statement: its lines
// in the order written.
type AsmBlock struct {
	At    token.Pos
	Arch  string
	Items []*AsmItem
	End   token.Pos
}

// AsmItemKind says what a line of an asm block is.
type AsmItemKind int

const (
	AsmTemplate AsmItemKind = iota // "instructions"
	AsmOperand                     // [name =] dir(class or "reg") expr [=> place], or name = sym(f), name = const(e)
	AsmClobber                     // clobber("rcx", ...)
	AsmOptions                     // options(nomem, ...)
)

// AsmWord is a bare word of an asm line: a register class or an
// option.
type AsmWord struct {
	At   token.Pos
	Name string
}

// AsmItem is one line of an asm block. A template line has Text; an
// operand has Dir (in, out, lateout or inout), Class or Reg, X (the
// input, or the place written) and, for `inout(R) e => p`, Out; a
// clobber has Regs; an options line has Opts. With Dir sym or const,
// an operand names a symbol or a constant, X, and has no register.
type AsmItem struct {
	At     token.Pos
	Kind   AsmItemKind
	Text   *BasicLit
	Name   string
	NameAt token.Pos
	Dir    string
	Class  *AsmWord
	Reg    *BasicLit
	X      Expr
	Out    Expr
	Regs   []*BasicLit
	Opts   []*AsmWord
}

// SelectCase is one arm of a select. Exactly one of Recv or Send is set,
// or Default is true.
type SelectCase struct {
	At      token.Pos
	Default bool
	Bind    Pattern // for `v = <-ch =>`; nil for `<-ch =>`
	Recv    Expr    // the channel received from
	Send    *SendStmt
	Body    []Stmt
	End     token.Pos // the closing brace of a body written as a block; zero for one statement
}

// SelectStmt is `select { arms }`.
type SelectStmt struct {
	At    token.Pos
	Cases []*SelectCase
	End   token.Pos // the closing brace
}

func (s *Block) Pos() token.Pos        { return s.At }
func (s *ExprStmt) Pos() token.Pos     { return s.X.Pos() }
func (s *LetStmt) Pos() token.Pos      { return s.At }
func (s *AssignStmt) Pos() token.Pos   { return s.At }
func (s *SendStmt) Pos() token.Pos     { return s.At }
func (s *ReturnStmt) Pos() token.Pos   { return s.At }
func (s *BreakStmt) Pos() token.Pos    { return s.At }
func (s *ContinueStmt) Pos() token.Pos { return s.At }
func (s *IfStmt) Pos() token.Pos       { return s.At }
func (s *ForStmt) Pos() token.Pos      { return s.At }
func (s *WhileStmt) Pos() token.Pos    { return s.At }
func (s *LoopStmt) Pos() token.Pos     { return s.At }
func (s *ExitStmt) Pos() token.Pos     { return s.At }
func (s *DiscardStmt) Pos() token.Pos  { return s.At }
func (s *WithStmt) Pos() token.Pos     { return s.At }
func (s *UnsafeStmt) Pos() token.Pos   { return s.At }
func (s *AsmStmt) Pos() token.Pos      { return s.At }
func (s *SelectStmt) Pos() token.Pos   { return s.At }
func (s *FillStmt) Pos() token.Pos     { return s.At }

func (*Block) stmtNode()        {}
func (*ExprStmt) stmtNode()     {}
func (*LetStmt) stmtNode()      {}
func (*AssignStmt) stmtNode()   {}
func (*SendStmt) stmtNode()     {}
func (*ReturnStmt) stmtNode()   {}
func (*BreakStmt) stmtNode()    {}
func (*FillStmt) stmtNode()     {}
func (*ContinueStmt) stmtNode() {}
func (*IfStmt) stmtNode()       {}
func (*ForStmt) stmtNode()      {}
func (*WhileStmt) stmtNode()    {}
func (*LoopStmt) stmtNode()     {}
func (*ExitStmt) stmtNode()     {}
func (*DiscardStmt) stmtNode()  {}
func (*WithStmt) stmtNode()     {}
func (*UnsafeStmt) stmtNode()   {}
func (*AsmStmt) stmtNode()      {}
func (*SelectStmt) stmtNode()   {}

// ---------------------------------------------------------------------------
// Expressions

// Expr is an expression.
type Expr interface {
	Node
	exprNode()
}

// Ident is a name.
type Ident struct {
	At   token.Pos
	Name string
}

// BasicLit is a number, string, rune, bool, or nil literal.
type BasicLit struct {
	At   token.Pos
	Kind token.Kind // INT, FLOAT, STRING, RAWSTRING, RUNE, TRUE, FALSE, NIL
	Lit  string
}

// FStringPart is one segment of an interpolated string: either literal
// Text or an interpolated expression with an optional format Spec.
type FStringPart struct {
	Text string
	X    Expr
	Spec string
}

// FString is `f"..."`.
type FString struct {
	At    token.Pos
	Parts []*FStringPart
}

// CmdPart is one segment of a command literal: Text as written, its
// escapes, quotes and operators not yet read, or an interpolated X,
// several arguments when Spread ({..xs}), with an optional format
// Spec. Off is where it starts in the literal's text.
type CmdPart struct {
	Off    int
	Text   string
	X      Expr
	Spread bool
	Spec   string
}

// CmdLit is `process.command("...")`, a process.Pipeline
// (docs/commands.md): Recv is what is before .command, which the
// checker confirms is os/process; nil for the old spelling, cmd"...".
// Start is where it begins, At the opening quote, Raw the text between
// the quotes as written, and End the closing parenthesis. When Recv turns out to be another
// value, the checker sets Call to the ordinary call it is, Raw read
// back as a plain string, and clears Recv and Parts.
type CmdLit struct {
	Start token.Pos
	Recv  Expr
	At    token.Pos
	Raw   string
	Parts []*CmdPart
	End   token.Pos
	Call  *CallExpr
}

// UnaryExpr is `op x`: - ! ~ & * <-.
type UnaryExpr struct {
	At token.Pos
	Op token.Kind
	X  Expr
}

// BinaryExpr is `x op y`.
type BinaryExpr struct {
	At token.Pos
	Op token.Kind
	X  Expr
	Y  Expr
}

// RangeExpr is `lo..hi` or `lo..=hi`; either bound may be nil in a slice
// index.
type RangeExpr struct {
	At        token.Pos
	Lo, Hi    Expr
	Inclusive bool
}

// Arg is a call argument, optionally named.
type Arg struct {
	At    token.Pos
	Name  string
	Value Expr
	// Spread marks `..xs`: the elements of xs are the variadic part.
	Spread bool
}

// CallExpr is `f(args)`.
type CallExpr struct {
	At   token.Pos
	Fun  Expr
	Args []*Arg
	End  token.Pos // the closing parenthesis; for x as T, T's last token
	// As marks a conversion written x as T: Fun is T, a TypeExpr, and
	// Args holds x alone.
	As bool
	// Downcast marks x as? T, with As set too: the interface value x
	// read as the concrete type T, an Option[T] that borrows from x.
	Downcast bool
	// Defaults is filled in by the checker: one call per parameter the
	// call leaves to its default, in parameter order, so that whatever
	// walks the tree sees the code the call runs.
	Defaults []Expr
}

// IndexExpr is `x[i]` or a generic instantiation `x[T, U]`; the parser
// cannot tell them apart, so Index holds expressions that may also be
// types (TypeExpr).
type IndexExpr struct {
	At    token.Pos
	X     Expr
	Index []Expr
	End   token.Pos // the closing bracket
}

// SelectorExpr is `x.name`.
type SelectorExpr struct {
	At  token.Pos
	X   Expr
	Sel string
}

// FieldInit is `name: value` in a struct literal.
type FieldInit struct {
	At    token.Pos
	Name  string
	Value Expr
}

// StructLit is `Type{ fields }`.
type StructLit struct {
	At     token.Pos
	Type   Expr
	Fields []*FieldInit
	// Fill is T{ for f in fields[T] { ...; f: value } }: the literal's
	// fields given by a loop over them, each in its round by a FillStmt
	// (docs/reflection.md). Fields is empty then.
	Fill *ForStmt
	End  token.Pos // the closing brace
}

// TupleLit is `(a, b)`; `()` is the unit value.
type TupleLit struct {
	At    token.Pos
	Elems []Expr
	End   token.Pos // the closing parenthesis
}

// ArrayLit is `[a, b, c]`, or `[N]T{a, b}` with an explicit type;
// `[N]T{}` is a zeroed array.
type ArrayLit struct {
	At    token.Pos
	Type  Type // nil for the untyped form
	Elems []Expr
	End   token.Pos // the closing bracket or brace
}

// CollKind says what a CollectionLit makes.
type CollKind int

const (
	ListColl CollKind = iota // [T][a, b]
	SetColl                  // [T]{a, b}
	MapColl                  // [K, V]{k: v}
)

// CollectionLit is a list, set or map literal (SPEC §4.2): `[T][a, b]`,
// `[T]{a, b}` and `[K, V]{k: v}`, or `[]{a, b}` and `[]{k: v}` with the
// types left out, when Types is nil. Elems are a list's or a set's
// elements and a map's keys; Values are a map's values.
type CollectionLit struct {
	At     token.Pos
	Kind   CollKind
	Types  []Type
	Elems  []Expr
	Values []Expr
	Open   token.Pos // the bracket or brace that opens the elements
	End    token.Pos // the closing bracket or brace
}

// ParenExpr is `(x)`.
type ParenExpr struct {
	At  token.Pos
	X   Expr
	End token.Pos // the closing parenthesis
}

// FuncLit is `fn(params) -> R { body }` or `fn(params) => expr`.
type FuncLit struct {
	At        token.Pos
	Params    []*Param
	ParamsEnd token.Pos // the parenthesis that closes the parameters
	Result    Type
	Body      *Block
	Expr      Expr // for the => form
}

// IfExpr wraps an IfStmt used in value position.
type IfExpr struct{ If *IfStmt }

// MatchArm is `pattern => body`, or `pattern if guard => body`.
type MatchArm struct {
	At      token.Pos
	Pattern Pattern
	Guard   Expr // nil without one
	Body    Expr // a BlockExpr or any expression
}

// MatchExpr is `match x { arms }`.
type MatchExpr struct {
	At  token.Pos
	Own bool // `match own x`: the subject is consumed, payloads are moved into the bindings
	Mut bool // `match mut x`: the bindings are the payloads of x, changed in place
	// Type is `match type f.type`: Subject is the handle f of a fields
	// loop, and each arm's pattern a TypePat or _ (docs/reflection.md).
	Type bool
	// Param is `match type T`, Type set too: Subject names a type
	// parameter of the function or its receiver (docs/tensors.md).
	Param   bool
	Subject Expr
	Arms    []*MatchArm
	End     token.Pos // the closing brace
}

// BlockExpr is a block in value position. Bare marks a match arm that
// is one assignment or send written without braces: `pat => n += 1`.
type BlockExpr struct {
	Block *Block
	Bare  bool
}

// TryExpr is postfix `x?`.
type TryExpr struct {
	At token.Pos
	X  Expr
}

// OrExpr is `x or fallback`. Fallback is an Expr, or one of the control
// forms below.
type OrExpr struct {
	At       token.Pos
	X        Expr
	Fallback Expr
}

// ControlExpr is a `return v`, `break`, or `continue` used as an `or`
// fallback.
type ControlExpr struct {
	At    token.Pos
	Kind  token.Kind // RETURN, BREAK, CONTINUE
	Value Expr       // for return
	Label string     // for break/continue
}

// RefExpr is `ref x` or `ref mut x`: moves x into a new counted box.
type RefExpr struct {
	At  token.Pos
	Mut bool
	X   Expr
	// Shared is `shared x`, read as `ref mut x` (RefType.Shared).
	Shared bool
}

// WeakExpr is `weak x`: a non-owning handle on the box x refers to.
type WeakExpr struct {
	At token.Pos
	X  Expr
}

func (e *RefExpr) Pos() token.Pos  { return e.At }
func (e *WeakExpr) Pos() token.Pos { return e.At }
func (*RefExpr) exprNode()         {}
func (*WeakExpr) exprNode()        {}

// ChanExpr is `chan T` or `chan T(cap)` constructing a channel.
type ChanExpr struct {
	At   token.Pos
	Elem Type
	Cap  Expr
}

// TypeExpr wraps a type that appears where an expression is syntactically
// allowed, such as a generic argument or a conversion target.
type TypeExpr struct{ T Type }

func (e *Ident) Pos() token.Pos         { return e.At }
func (e *BasicLit) Pos() token.Pos      { return e.At }
func (e *FString) Pos() token.Pos       { return e.At }
func (e *CmdLit) Pos() token.Pos        { return e.Start }
func (e *UnaryExpr) Pos() token.Pos     { return e.At }
func (e *BinaryExpr) Pos() token.Pos    { return e.At }
func (e *RangeExpr) Pos() token.Pos     { return e.At }
func (e *CallExpr) Pos() token.Pos      { return e.At }
func (e *IndexExpr) Pos() token.Pos     { return e.At }
func (e *SelectorExpr) Pos() token.Pos  { return e.At }
func (e *StructLit) Pos() token.Pos     { return e.At }
func (e *TupleLit) Pos() token.Pos      { return e.At }
func (e *ArrayLit) Pos() token.Pos      { return e.At }
func (e *CollectionLit) Pos() token.Pos { return e.At }
func (e *ParenExpr) Pos() token.Pos     { return e.At }
func (e *FuncLit) Pos() token.Pos       { return e.At }
func (e *IfExpr) Pos() token.Pos        { return e.If.At }
func (e *MatchExpr) Pos() token.Pos     { return e.At }
func (e *BlockExpr) Pos() token.Pos     { return e.Block.At }
func (e *TryExpr) Pos() token.Pos       { return e.At }
func (e *OrExpr) Pos() token.Pos        { return e.At }
func (e *ControlExpr) Pos() token.Pos   { return e.At }
func (e *ChanExpr) Pos() token.Pos      { return e.At }
func (e *TypeExpr) Pos() token.Pos      { return e.T.Pos() }

func (*Ident) exprNode()         {}
func (*BasicLit) exprNode()      {}
func (*FString) exprNode()       {}
func (*CmdLit) exprNode()        {}
func (*UnaryExpr) exprNode()     {}
func (*BinaryExpr) exprNode()    {}
func (*RangeExpr) exprNode()     {}
func (*CallExpr) exprNode()      {}
func (*IndexExpr) exprNode()     {}
func (*SelectorExpr) exprNode()  {}
func (*StructLit) exprNode()     {}
func (*TupleLit) exprNode()      {}
func (*ArrayLit) exprNode()      {}
func (*CollectionLit) exprNode() {}
func (*ParenExpr) exprNode()     {}
func (*FuncLit) exprNode()       {}
func (*IfExpr) exprNode()        {}
func (*MatchExpr) exprNode()     {}
func (*BlockExpr) exprNode()     {}
func (*TryExpr) exprNode()       {}
func (*OrExpr) exprNode()        {}
func (*ControlExpr) exprNode()   {}
func (*ChanExpr) exprNode()      {}
func (*TypeExpr) exprNode()      {}

// ---------------------------------------------------------------------------
// Patterns

// Pattern is a destructuring pattern in let, for, if let, and match.
type Pattern interface {
	Node
	patternNode()
}

// WildcardPat is `_`.
type WildcardPat struct{ At token.Pos }

// TypePat is an arm of `match type f.type`: the types it is for,
// `int | f64` or `Encode`, which a field's type is or satisfies.
type TypePat struct {
	At    token.Pos
	Types []Type
}

// BorrowType is `borrow T` in a type: a value of the @arena struct T
// that an arena made (docs/arenas.md).
type BorrowType struct {
	At   token.Pos
	Elem Type
}

// BoundSet is the argument of a fields[...] bound: alternatives joined
// by |, each the requirements joined by + that a field may meet.
type BoundSet struct {
	At   token.Pos
	Alts [][]Type
}

// BoundParam is `E: Codec` as a type argument, in an alternative of a
// fields[...] or variants[...] bound or in an arm of a match type: any
// type that meets the bounds, which the arm names E.
type BoundParam struct {
	At     token.Pos
	Name   string
	Bounds []Type
}

// BindPat binds a name.
type BindPat struct {
	At   token.Pos
	Name string
}

// LitPat matches a literal.
type LitPat struct {
	At  token.Pos
	Lit *BasicLit
	Neg bool // a leading minus
}

// RangePat is `a..b` or `a..=b` of literals.
type RangePat struct {
	At        token.Pos
	Lo, Hi    *LitPat
	Inclusive bool
}

// TuplePat is `(p, q)`.
type TuplePat struct {
	At    token.Pos
	Elems []Pattern
	End   token.Pos // the closing parenthesis
}

// VariantPat is `Name`, `pkg.Name`, `Name(p, q)`: an enum variant or a
// constructor such as Some(x). A bare capitalised path with no arguments
// is ambiguous with a binding; the parser resolves names with a dot or
// arguments as variants and leaves bare identifiers as BindPat for the
// resolver to reinterpret.
type VariantPat struct {
	At   token.Pos
	Path []string
	Args []Pattern
	End  token.Pos // the closing parenthesis, when there are arguments
}

// StructPat is `Name{ field, other: pat }`: it takes a struct apart,
// binding each field to its own name or matching it against a pattern.
type StructPat struct {
	At     token.Pos
	Path   []string
	Fields []*FieldPat
	End    token.Pos // the closing brace
}

// FieldPat is one field of a StructPat; Pat is a BindPat of the field's
// name when none was written.
type FieldPat struct {
	At   token.Pos
	Name string
	Pat  Pattern
}

// OrPat is `p | q`.
type OrPat struct {
	At   token.Pos
	Alts []Pattern
}

// AtPat is `name @ pattern`: the value is matched against the pattern
// and, when it matches, bound whole to the name.
type AtPat struct {
	Bind *BindPat
	Pat  Pattern
}

func (p *AtPat) Pos() token.Pos       { return p.Bind.At }
func (p *WildcardPat) Pos() token.Pos { return p.At }
func (p *TypePat) Pos() token.Pos     { return p.At }
func (t *BoundSet) Pos() token.Pos    { return t.At }
func (t *BoundParam) Pos() token.Pos  { return t.At }
func (t *BorrowType) Pos() token.Pos  { return t.At }
func (p *BindPat) Pos() token.Pos     { return p.At }
func (p *LitPat) Pos() token.Pos      { return p.At }
func (p *RangePat) Pos() token.Pos    { return p.At }
func (p *TuplePat) Pos() token.Pos    { return p.At }
func (p *StructPat) Pos() token.Pos   { return p.At }
func (p *VariantPat) Pos() token.Pos  { return p.At }
func (p *OrPat) Pos() token.Pos       { return p.At }

func (*WildcardPat) patternNode() {}
func (*TypePat) patternNode()     {}
func (*BindPat) patternNode()     {}
func (*LitPat) patternNode()      {}
func (*RangePat) patternNode()    {}
func (*TuplePat) patternNode()    {}
func (*StructPat) patternNode()   {}
func (*VariantPat) patternNode()  {}
func (*OrPat) patternNode()       {}
func (*AtPat) patternNode()       {}
