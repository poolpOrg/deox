// Package token defines the lexical tokens of deox.
package token

import "fmt"

// Kind identifies a token class.
type Kind int

const (
	EOF     Kind = iota
	NEWLINE      // statement terminator, inserted per SYNTAX.md §1
	ILLEGAL

	// Literals.
	IDENT
	INT
	FLOAT
	STRING
	RAWSTRING
	FSTRING
	CMDSTRING
	RUNE

	// Operators and punctuation.
	ADD    // +
	SUB    // -
	MUL    // *
	POW    // **
	QUO    // /
	REM    // %
	SHL    // <<
	SHR    // >>
	AND    // &
	OR     // |
	XOR    // ^
	TILDE  // ~
	NOT    // !
	LAND   // &&
	LOR    // ||
	EQL    // ==
	NEQ    // !=
	LSS    // <
	LEQ    // <=
	GTR    // >
	GEQ    // >=
	ASSIGN // =
	DEFINE // :=

	ADD_ASSIGN // +=
	SUB_ASSIGN // -=
	MUL_ASSIGN // *=
	QUO_ASSIGN // /=
	REM_ASSIGN // %=
	SHL_ASSIGN // <<=
	SHR_ASSIGN // >>=
	AND_ASSIGN // &=
	OR_ASSIGN  // |=
	XOR_ASSIGN // ^=

	LPAREN   // (
	RPAREN   // )
	LBRACK   // [
	RBRACK   // ]
	LBRACE   // {
	RBRACE   // }
	COMMA    // ,
	PERIOD   // .
	COLON    // :
	SEMI     // ;
	ARROW    // ->
	FATARROW // =>
	LARROW   // <-
	QUESTION // ?
	DOTDOT   // ..
	DOTDOTEQ // ..=
	ELLIPSIS // ... (variadic C functions)
	AT       // @

	// Keywords.
	keywordBeg
	FN
	LET
	VAR
	PUB
	STRUCT
	ENUM
	INTERFACE
	TYPE
	UNIT
	CONST
	IMPORT
	IF
	ELSE
	FOR
	WHILE
	LOOP
	MATCH
	RETURN
	BREAK
	CONTINUE
	SELECT
	CHAN
	WITH
	ONEXIT
	ONERROR
	UNSAFE
	ASM
	EXTERN
	LINK
	OWN
	BORROW
	REF
	MUT
	WEAK
	SHARED
	FROM
	DISCARD
	ORKW // or
	IN
	WHERE
	AS
	TRUE
	FALSE
	NIL
	keywordEnd
)

var names = [...]string{
	EOF: "EOF", NEWLINE: "newline", ILLEGAL: "ILLEGAL",
	IDENT: "identifier", INT: "integer", FLOAT: "float", STRING: "string",
	RAWSTRING: "raw string", FSTRING: "f-string", CMDSTRING: "command literal", RUNE: "rune",

	ADD: "+", SUB: "-", MUL: "*", POW: "**", QUO: "/", REM: "%", SHL: "<<", SHR: ">>",
	AND: "&", OR: "|", XOR: "^", TILDE: "~", NOT: "!", LAND: "&&", LOR: "||",
	EQL: "==", NEQ: "!=", LSS: "<", LEQ: "<=", GTR: ">", GEQ: ">=",
	ASSIGN: "=", DEFINE: ":=",
	ADD_ASSIGN: "+=", SUB_ASSIGN: "-=", MUL_ASSIGN: "*=", QUO_ASSIGN: "/=",
	REM_ASSIGN: "%=", SHL_ASSIGN: "<<=", SHR_ASSIGN: ">>=", AND_ASSIGN: "&=",
	OR_ASSIGN: "|=", XOR_ASSIGN: "^=",
	LPAREN: "(", RPAREN: ")", LBRACK: "[", RBRACK: "]", LBRACE: "{", RBRACE: "}",
	COMMA: ",", PERIOD: ".", COLON: ":", SEMI: ";", ARROW: "->", FATARROW: "=>",
	LARROW: "<-", QUESTION: "?", DOTDOT: "..", DOTDOTEQ: "..=", ELLIPSIS: "...", AT: "@",

	FN: "fn", LET: "let", VAR: "var", PUB: "pub", STRUCT: "struct", ENUM: "enum",
	INTERFACE: "interface", TYPE: "type", UNIT: "unit", CONST: "const", IMPORT: "import", IF: "if", ELSE: "else",
	FOR: "for", WHILE: "while", LOOP: "loop", MATCH: "match", RETURN: "return",
	BREAK: "break", CONTINUE: "continue", SELECT: "select",
	CHAN: "chan", WITH: "with",
	ONEXIT: "onexit", ONERROR: "onerror", UNSAFE: "unsafe", ASM: "asm", EXTERN: "extern",
	LINK: "link", OWN: "own", BORROW: "borrow", REF: "ref", MUT: "mut", WEAK: "weak", SHARED: "shared",
	FROM: "from", DISCARD: "discard", ORKW: "or", IN: "in", WHERE: "where", AS: "as",
	TRUE: "true", FALSE: "false", NIL: "nil",
}

func (k Kind) String() string {
	if int(k) < len(names) && names[k] != "" {
		return names[k]
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

var keywords map[string]Kind

func init() {
	keywords = make(map[string]Kind)
	for k := keywordBeg + 1; k < keywordEnd; k++ {
		switch k {
		case FROM, LINK, BORROW:
			// Contextual: the parser recognises the word where the
			// grammar expects it, and it is an identifier elsewhere.
			// Each is wanted in one position only, and no name can
			// stand there (SYNTAX §2). with, in, where and as were
			// contextual too, and are reserved (#901): `for in in xs`
			// read as a loop over a variable named in.
			continue
		case TYPE, STRUCT, ENUM, INTERFACE, IMPORT, UNIT, CONST:
			// Contextual as well: each only opens a declaration, at
			// package level (and `type` in an interface), where
			// nothing begins with a name. So a field, a method or a
			// parameter may be called `type`, a unit `unit`, and
			// a local `const`.
			continue
		}
		keywords[names[k]] = k
	}
}

// Lookup returns the keyword kind for ident, or IDENT.
func Lookup(ident string) Kind {
	if k, ok := keywords[ident]; ok {
		return k
	}
	return IDENT
}

// Words returns every keyword as it is spelled, the contextual ones
// included, in the order of the Kind constants.
func Words() []string {
	var out []string
	for k := keywordBeg + 1; k < keywordEnd; k++ {
		out = append(out, names[k])
	}
	return out
}

// IsKeyword reports whether k is a keyword.
func (k Kind) IsKeyword() bool { return k > keywordBeg && k < keywordEnd }

// IsLiteral reports whether k is a literal or identifier.
func (k Kind) IsLiteral() bool { return k >= IDENT && k <= RUNE }

// IsAssignOp reports whether k is an assignment operator (= or op=).
func (k Kind) IsAssignOp() bool { return k == ASSIGN || (k >= ADD_ASSIGN && k <= XOR_ASSIGN) }

// Pos is a position in a source file.
type Pos struct {
	Line, Col int // 1-based
	Offset    int // byte offset
}

func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }

// IsValid reports whether p refers to a real position.
func (p Pos) IsValid() bool { return p.Line > 0 }

// Token is a lexed token.
type Token struct {
	Kind Kind
	Lit  string // literal text for IDENT and literals; "" otherwise
	Pos  Pos
}

func (t Token) String() string {
	if t.Lit != "" {
		return fmt.Sprintf("%s(%q)", t.Kind, t.Lit)
	}
	return t.Kind.String()
}

// Precedence returns the binary operator precedence of k, 0 if not binary.
// Highest binds tightest. See SYNTAX.md §14.
func (k Kind) Precedence() int {
	switch k {
	case POW:
		return 9
	case MUL, QUO, REM, SHL, SHR, AND:
		return 8
	case ADD, SUB, OR, XOR:
		return 7
	case EQL, NEQ, LSS, LEQ, GTR, GEQ:
		return 6
	case LAND:
		return 5
	case LOR:
		return 4
	case DOTDOT, DOTDOTEQ:
		return 3
	case ORKW:
		return 2
	}
	return 0
}

// Edit replaces the bytes [Off, End) of File with New.
type Edit struct {
	File     string
	Off, End int
	New      string
}

// Fix is the change an error spells out, as edits a tool can make
// without asking: `deox fix` makes them, an editor offers them.
type Fix struct {
	Title string
	Edits []Edit
}
