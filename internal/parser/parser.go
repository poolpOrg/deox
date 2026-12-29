// Package parser builds an ast.File from deox source.
//
// It is a hand-written recursive-descent parser with precedence climbing
// for expressions. It recovers from errors at statement and declaration
// boundaries so that one mistake does not hide the rest.
package parser

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/token"
)

// Error is a syntax error with a position.
type Error struct {
	File string
	Pos  token.Pos
	Msg  string
	Fix  *token.Fix // the change the message spells out, if it is mechanical
}

func (e *Error) Error() string { return fmt.Sprintf("%s:%s: %s", e.File, e.Pos, e.Msg) }

// ErrorList is every error from one parse.
type ErrorList []*Error

func (l ErrorList) Error() string {
	switch len(l) {
	case 0:
		return "no errors"
	case 1:
		return l[0].Error()
	}
	return fmt.Sprintf("%s (and %d more errors)", l[0], len(l)-1)
}

// bailout is panicked to abandon the current statement or declaration.
type bailout struct{}

// Parser holds parsing state.
type Parser struct {
	file string
	lex  *lexer.Lexer
	tok  token.Token // current token
	prev token.Pos   // where the token before it began
	// prevTok is that token, whose end weakExpr's fix needs.
	prevTok token.Token
	ahead   []token.Token
	errors  ErrorList

	// exprLevel < 0 means a struct literal may not start here because a
	// block follows (if/for/while/match/with headers), as in Go.
	exprLevel int
	// typeArg is set for the primary expression that begins a type
	// argument, between the brackets after an expression, when that
	// is a ( or a [ (parseBracketArg): there a tuple's elements are type
	// arguments too, and [N]T without its elements is the array type.
	typeArg bool
	// fill is the handle of the loop that fills a struct literal whose
	// body is being read: `fill: value` there is a FillStmt.
	fill string
	// attr is set while an attribute's arguments are read: there
	// with("feature") is a build condition (@build, SPEC §11), the one
	// place the keyword stands where an expression does.
	attr bool
	// script is set for a file whose first line is #!, where a
	// statement may stand at the top level (SPEC §11.15).
	script bool
}

// ParseFile parses src as the file named name.
func ParseFile(name string, src []byte) (*ast.File, error) {
	f, _, err := ParseFileComments(name, src)
	return f, err
}

// ParseFileComments is ParseFile returning the comments too, in source
// order, for the formatter.
func ParseFileComments(name string, src []byte) (*ast.File, []lexer.Comment, error) {
	p := &Parser{file: name, lex: lexer.New(src), script: bytes.HasPrefix(src, []byte("#!"))}
	p.next()
	f := p.parseFile()
	comments := p.lex.Comments
	for _, e := range p.lex.Errors() {
		p.errors = append(p.errors, &Error{File: name, Pos: e.Pos, Msg: e.Msg})
	}
	if len(p.errors) > 0 {
		return f, comments, p.errors
	}
	return f, comments, nil
}

// ---------------------------------------------------------------------------
// Token helpers

func (p *Parser) next() {
	p.prev = p.tok.Pos
	p.prevTok = p.tok
	if len(p.ahead) > 0 {
		p.tok = p.ahead[0]
		p.ahead = p.ahead[1:]
		return
	}
	p.tok = p.lex.Next()
}

// peek returns the n-th token after the current one without consuming it.
func (p *Parser) peek(n int) token.Token {
	for len(p.ahead) < n {
		p.ahead = append(p.ahead, p.lex.Next())
	}
	return p.ahead[n-1]
}

func (p *Parser) is(k token.Kind) bool { return p.tok.Kind == k }

// splitPow makes a ** where a type or an operand begins the two stars it
// is there: **T is a pointer to a pointer, and **p dereferences twice.
func (p *Parser) splitPow() {
	if !p.is(token.POW) {
		return
	}
	pos := p.tok.Pos
	p.tok = token.Token{Kind: token.MUL, Pos: pos}
	second := token.Token{Kind: token.MUL, Pos: token.Pos{Line: pos.Line, Col: pos.Col + 1, Offset: pos.Offset + 1}}
	p.ahead = append([]token.Token{second}, p.ahead...)
}

func (p *Parser) got(k token.Kind) bool {
	if p.tok.Kind == k {
		p.next()
		return true
	}
	return false
}

// isWord reports whether the token is the identifier w: the contextual
// keywords (from, link, borrow, and the words that open a declaration)
// are identifiers the grammar recognises in place.
func (p *Parser) isWord(w string) bool {
	return p.tok.Kind == token.IDENT && p.tok.Lit == w
}

// declKind is the token's kind as a declaration reads it: the words
// that open a declaration (type, struct, enum, interface, import,
// unit, const) are
// identifiers to the lexer and keywords where a declaration may begin.
func declKind(t token.Token) token.Kind {
	if t.Kind == token.IDENT {
		switch t.Lit {
		case "type":
			return token.TYPE
		case "struct":
			return token.STRUCT
		case "enum":
			return token.ENUM
		case "interface":
			return token.INTERFACE
		case "import":
			return token.IMPORT
		case "unit":
			return token.UNIT
		case "const":
			return token.CONST
		}
	}
	return t.Kind
}

// numberName reports whether name is a built-in scalar type's, after
// which brackets in a type hold a unit, f64[m/s] (docs/units.md), and
// never a type argument, since no built-in scalar takes one. The
// checker refuses a unit on the ones that are no number.
func numberName(name string) bool {
	switch name {
	case "int", "bool", "string", "bytes", "rune":
		return true
	}
	return unitCallName(name)
}

// unitCallName reports whether name is a number type's that, followed
// by a bracket in an expression, is a type with a unit,
// f64[m].checked_add(a, b), and
// not a variable indexed: the fixed-width numbers and the floats, whose
// names no variable is called. A `size` or an `offset` may well be a
// list a program indexes, so those take a unit in a type only.
func unitCallName(name string) bool {
	switch name {
	case "i8", "i16", "i32", "i64", "i128", "u8", "u16", "u32", "u64", "u128", "f32", "f64", "f16", "bf16", "float":
		return true
	}
	return false
}

// parseUnitExpr parses a unit expression: names, `*`, `/`, `**` with an
// integer, numbers and parentheses; a number other than 1 is a scaled
// unit's factor, which the checker allows in a unit declaration only.
func (p *Parser) parseUnitExpr() ast.UnitExpr {
	x := p.parseUnitTerm()
	for p.is(token.MUL) || p.is(token.QUO) {
		op := p.tok.Kind
		pos := p.tok.Pos
		p.next()
		x = &ast.UnitOp{At: pos, Op: op, X: x, Y: p.parseUnitTerm()}
	}
	return x
}

func (p *Parser) parseUnitTerm() ast.UnitExpr {
	x := p.parseUnitPrimary()
	for p.is(token.POW) {
		pos := p.tok.Pos
		p.next()
		neg := p.got(token.SUB)
		if !p.is(token.INT) {
			p.errorExpected("an integer exponent after **")
			panic(bailout{})
		}
		lit := p.tok.Lit
		n, err := strconv.Atoi(strings.ReplaceAll(lit, "_", ""))
		if err != nil || n == 0 || n > 64 {
			p.errorf(p.tok.Pos, "a unit's exponent is an integer from 1 to 64, or its negation, not %s", lit)
			n = 1
		}
		p.next()
		if neg {
			n, lit = -n, "-"+lit
		}
		x = &ast.UnitPow{At: pos, X: x, N: n, Lit: lit}
	}
	return x
}

func (p *Parser) parseUnitPrimary() ast.UnitExpr {
	pos := p.tok.Pos
	switch {
	case p.is(token.INT) && p.tok.Lit == "1":
		p.next()
		return &ast.UnitOne{At: pos}
	case p.is(token.INT) || p.is(token.FLOAT):
		// A factor, unit km = 1000 * m: the checker allows it in a
		// unit's declaration only.
		n := &ast.UnitNum{At: pos, Kind: p.tok.Kind, Lit: p.tok.Lit}
		p.next()
		return n
	case p.is(token.LPAREN):
		p.next()
		x := p.parseUnitExpr()
		p.expect(token.RPAREN)
		return &ast.UnitParen{At: pos, X: x}
	case p.is(token.IDENT):
		u := &ast.UnitName{At: pos, Path: []string{p.tok.Lit}}
		p.next()
		if p.is(token.PERIOD) && p.peek(1).Kind == token.IDENT {
			p.next()
			u.Path = append(u.Path, p.expectIdent())
		}
		return u
	}
	p.errorExpected("a unit: a name, 1, or a parenthesised unit expression")
	panic(bailout{})
}

// binding reads the words that open a binding, let or let mut, and
// reports whether the binding is mutable. var and a bare mut are refused
// with the spelling that replaces them, and read as let mut.
func (p *Parser) binding() bool {
	pos := p.tok.Pos
	switch p.tok.Kind {
	case token.VAR:
		p.fixf(pos, "Write let mut for var", pos.Offset, pos.Offset+len("var"), "let mut", "a mutable binding is declared with let mut, not var: let mut x = ...")
		p.next()
		return true
	case token.MUT:
		p.fixf(pos, "Write let mut for mut", pos.Offset, pos.Offset, "let ", "a mutable binding is declared with let mut: let mut x = ...")
		p.next()
		return true
	}
	p.next()
	return p.got(token.MUT)
}

func (p *Parser) gotWord(w string) bool {
	if p.isWord(w) {
		p.next()
		return true
	}
	return false
}

func (p *Parser) expectWord(w string) {
	if !p.gotWord(w) {
		p.errorExpected("'" + w + "'")
		panic(bailout{})
	}
}

func (p *Parser) errorf(pos token.Pos, format string, args ...any) {
	p.errors = append(p.errors, &Error{File: p.file, Pos: pos, Msg: fmt.Sprintf(format, args...)})
}

// fixf records an error with the edit that fixes it: the bytes [off, end)
// of the file become text.
func (p *Parser) fixf(pos token.Pos, title string, off, end int, text string, format string, args ...any) {
	p.errorf(pos, format, args...)
	p.errors[len(p.errors)-1].Fix = &token.Fix{Title: title, Edits: []token.Edit{{File: p.file, Off: off, End: end, New: text}}}
}

// fixEdits records an error with a fix of several edits.
func (p *Parser) fixEdits(pos token.Pos, title string, edits []token.Edit, format string, args ...any) {
	p.errorf(pos, format, args...)
	for i := range edits {
		edits[i].File = p.file
	}
	p.errors[len(p.errors)-1].Fix = &token.Fix{Title: title, Edits: edits}
}

func (p *Parser) errorExpected(what string) {
	found := p.tok.Kind.String()
	if p.tok.Kind.IsKeyword() && (what == "identifier" || what == "pattern") {
		p.errorf(p.tok.Pos, "%s is a keyword and cannot be used as a name; pick another", found)
		return
	}
	switch p.tok.Kind {
	case token.IN, token.AS, token.WITH, token.WHERE:
		// None of the four begins an expression, so one where an
		// expression is wanted was meant as a name.
		if what == "expression" {
			p.errorf(p.tok.Pos, "%s is a keyword and cannot be used as a name; pick another", found)
			return
		}
	}
	if what == "expression" && (p.tok.Kind == token.FOR || p.tok.Kind == token.WHILE || p.tok.Kind == token.LOOP) {
		p.errorf(p.tok.Pos, "a loop is not an expression and has no value: to compute one with a loop, declare the variable before it, let mut x = ..., and assign it in the loop")
		return
	}
	if p.tok.Kind == token.PERIOD && what == "expression" {
		p.errorf(p.tok.Pos, "a line that begins with . continues the line above it, with nothing between: move the comment above the statement")
		return
	}
	if p.tok.Kind == token.FATARROW && what == "')'" {
		// xs.map((x) => x * 2): another language's closure.
		p.errorf(p.tok.Pos, "expected ')', found =>: a closure is written fn(x) => x * 2, with fn")
		return
	}
	if p.tok.Lit != "" {
		found = fmt.Sprintf("%s %q", p.tok.Kind, p.tok.Lit)
	}
	p.errorf(p.tok.Pos, "expected %s, found %s", what, found)
}

// expect consumes a token of kind k or records an error and bails out of
// the current statement.
func (p *Parser) expect(k token.Kind) token.Pos {
	pos := p.tok.Pos
	if p.tok.Kind != k {
		p.errorExpected(fmt.Sprintf("'%s'", k))
		panic(bailout{})
	}
	p.next()
	return pos
}

func (p *Parser) expectIdent() string {
	if p.tok.Kind != token.IDENT {
		p.errorExpected("identifier")
		panic(bailout{})
	}
	name := p.tok.Lit
	p.next()
	return name
}

func (p *Parser) expectString() string {
	if p.tok.Kind != token.STRING {
		p.errorExpected("string literal")
		panic(bailout{})
	}
	s := p.tok.Lit
	p.next()
	return s
}

// more reports whether a bracketed list goes on after an element: it
// consumes the comma if there is one, and the line breaks before what
// follows either way, so a list may end `elem NEWLINE ]` with or
// without a trailing comma.
func (p *Parser) more() bool {
	ok := p.got(token.COMMA)
	p.skipNewlines()
	return ok
}

// skipNewlines consumes any run of NEWLINE and ';' tokens.
func (p *Parser) skipNewlines() {
	for p.tok.Kind == token.NEWLINE || p.tok.Kind == token.SEMI {
		p.next()
	}
}

// endStmt consumes a statement terminator: a newline, a ';', or nothing
// before a closing brace or EOF.
func (p *Parser) endStmt() {
	switch p.tok.Kind {
	case token.NEWLINE, token.SEMI:
		p.next()
		p.skipNewlines()
	case token.RBRACE, token.EOF:
	default:
		p.errorExpected("end of statement")
		panic(bailout{})
	}
}

// recover skips to the next statement or declaration boundary. What
// the bad statement opened after the error, a brace, a parenthesis or
// a bracket, is skipped to its close, so that `if a and b { ... }`
// does not end its function at the if's own brace and leave the rest
// to be read as declarations.
func (p *Parser) recoverTo(stop ...token.Kind) {
	depth := 0
	for p.tok.Kind != token.EOF {
		if depth == 0 {
			for _, k := range stop {
				if declKind(p.tok) == k {
					return
				}
			}
			if p.tok.Kind == token.NEWLINE || p.tok.Kind == token.SEMI {
				p.next()
				return
			}
		}
		switch p.tok.Kind {
		case token.LBRACE, token.LPAREN, token.LBRACK:
			depth++
		case token.RBRACE, token.RPAREN, token.RBRACK:
			if depth > 0 {
				depth--
			}
		}
		p.next()
	}
}

// ---------------------------------------------------------------------------
// File and declarations

func (p *Parser) parseFile() *ast.File {
	f := &ast.File{Name: p.file, Script: p.script}
	p.skipNewlines()
	for p.tok.Kind != token.EOF {
		func() {
			start := p.tok.Pos
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(bailout); !ok {
						panic(r)
					}
					p.attr = false
					p.recoverTo(token.FN, token.STRUCT, token.ENUM, token.INTERFACE, token.IMPORT, token.PUB, token.TYPE)
					if p.tok.Pos == start && p.tok.Kind != token.EOF {
						// The token the error was at is one recovery
						// stops at, a field named type after a dot say:
						// step past it, or the same error is reported
						// for ever.
						p.next()
					}
				}
			}()
			attrs := p.parseAttrs()
			if len(attrs) > 0 && len(f.Decls) == 0 && (p.tok.Kind == token.NEWLINE || p.tok.Kind == token.EOF) {
				// File-level attribute: alone on its line before any declaration.
				f.Attrs = append(f.Attrs, attrs...)
				p.skipNewlines()
				return
			}
			// @build belongs to the file wherever it stands above the
			// first declaration: on the line above a function it would
			// otherwise read as that function's attribute and the
			// condition would never be asked (SPEC §8.5).
			rest := attrs[:0:0]
			for _, a := range attrs {
				switch {
				case a.Name != "build":
					rest = append(rest, a)
				case len(f.Decls) == 0:
					f.Attrs = append(f.Attrs, a)
				default:
					p.errorf(a.At, "@build is a file-level condition: put it at the top of the file, above the first declaration")
				}
			}
			attrs = rest
			if len(attrs) == 0 && !p.opensDecl() {
				if p.script {
					f.Stmts = append(f.Stmts, p.parseStmt())
					p.endStmt()
					return
				}
				// A word followed by a name, `impl P` or `class C`, is a
				// declaration of another language, not a statement:
				// parseDecl says what it expected.
				misdeclared := p.is(token.IDENT) && p.peek(1).Kind == token.IDENT
				if (p.is(token.IDENT) || p.tok.Kind.IsKeyword()) && !misdeclared {
					p.fixf(p.tok.Pos, "Make the file a script", 0, 0, "#!/usr/bin/env deox\n", "a statement stands in a function: put this one in fn main, or make the file a script, whose statements at the top level are its main, with a first line #!/usr/bin/env deox")
					panic(bailout{})
				}
			}
			d := p.parseDecl(attrs)
			if d != nil {
				f.Decls = append(f.Decls, d)
			}
			p.endStmt()
		}()
		p.skipNewlines()
	}
	return f
}

// opensDecl reports whether the token begins a declaration rather than
// a statement. A let is a declaration but in a script, where it is a
// local of the implicit main; a word such as type opens one when a name
// follows, as in parseStmt.
func (p *Parser) opensDecl() bool {
	switch k := declKind(p.tok); {
	case k == token.FN || k == token.PUB || k == token.EXTERN || k == token.CONST:
		return true
	case k == token.LET || k == token.MUT || k == token.VAR:
		return !p.script
	case k != p.tok.Kind:
		return p.peek(1).Kind == token.IDENT || k == token.IMPORT && p.peek(1).Kind == token.STRING
	}
	return p.isWord("link") && p.peek(1).Kind == token.STRING
}

func (p *Parser) parseAttrs() []*ast.Attr {
	var attrs []*ast.Attr
	for p.is(token.AT) {
		at := p.tok.Pos
		p.next()
		a := &ast.Attr{At: at, Name: p.expectIdent()}
		if p.is(token.LPAREN) {
			p.next()
			for !p.is(token.RPAREN) {
				// An argument by name, as a call's is (SYNTAX §5b).
				name := ""
				if p.is(token.IDENT) && p.peek(1).Kind == token.COLON {
					name = p.tok.Lit
					p.next()
					p.next()
				}
				if name != "" && a.ArgNames == nil {
					a.ArgNames = make([]string, len(a.Args))
				}
				if a.ArgNames != nil {
					a.ArgNames = append(a.ArgNames, name)
				}
				p.attr = true
				a.Args = append(a.Args, p.parseExpr())
				p.attr = false
				if !p.more() {
					break
				}
			}
			p.expect(token.RPAREN)
		}
		attrs = append(attrs, a)
		// An attribute may sit on its own line above the declaration.
		if p.is(token.NEWLINE) && p.peek(1).Kind != token.EOF && p.peek(1).Kind != token.NEWLINE {
			switch declKind(p.peek(1)) {
			case token.FN, token.STRUCT, token.ENUM, token.INTERFACE, token.TYPE, token.PUB, token.LET, token.MUT, token.VAR, token.EXTERN, token.AT, token.CONST:
				p.next()
			}
		}
	}
	return attrs
}

func (p *Parser) parseDecl(attrs []*ast.Attr) ast.Decl {
	pos := p.tok.Pos
	if p.isWord("link") && p.peek(1).Kind == token.STRING {
		// No declaration starts with a name, so `link "lib"` is the
		// only thing these two tokens can be here.
		p.next()
		return &ast.LinkDecl{At: pos, Lib: p.expectString()}
	}
	pub := p.got(token.PUB)
	switch declKind(p.tok) {
	case token.IMPORT:
		if pub {
			p.errorf(pos, "import cannot be pub")
		}
		p.next()
		d := &ast.ImportDecl{At: pos}
		if p.is(token.IDENT) {
			d.Alias = p.tok.Lit
			p.next()
		}
		d.Path = p.expectString()
		return d
	case token.UNIT:
		if len(attrs) > 0 {
			p.errorf(attrs[0].At, "a unit takes no attribute")
		}
		p.next()
		d := &ast.UnitDecl{At: pos, Pub: pub, Name: p.expectIdent()}
		if p.got(token.ASSIGN) {
			d.Expr = p.parseUnitExpr()
		}
		return d
	case token.LET, token.MUT, token.VAR, token.CONST:
		kw := p.tok.Pos
		var mutable, isConst bool
		if p.tok.Kind == token.IDENT {
			isConst = true
			p.next()
			if p.is(token.MUT) {
				p.fixf(p.tok.Pos, "Write let mut for const mut", kw.Offset, p.tok.Pos.Offset+len("mut"), "let mut", "a const is computed when the program is built and never changes; a value that changes is declared with let mut")
				p.next()
				mutable, isConst = true, false
			}
		} else {
			mutable = p.binding()
		}
		d := &ast.ValueDecl{At: pos, Attrs: attrs, Pub: pub, Mutable: mutable, Const: isConst, Kw: kw, Name: p.expectIdent()}
		if p.is(token.PERIOD) {
			// const Pt.ORIGIN: a type has no constants (SPEC §3.1, #1508).
			// Read as the package's, so nothing else is said of it.
			at := p.tok.Pos
			p.next()
			typ := d.Name
			d.Name = p.expectIdent()
			what, form := "constants", "constant"
			if !isConst {
				what, form = "values of its own", "let"
			}
			p.errorf(at, "%s.%s: a type has no %s (SPEC §3.1); a package-level %s, %s, or a function without parameters, fn %s.%s(), says the same", typ, d.Name, what, form, d.Name, typ, strings.ToLower(d.Name))
		}
		if p.got(token.COLON) {
			d.Type = p.parseType()
		}
		if p.got(token.ASSIGN) {
			d.Value = p.parseExpr()
		}
		return d
	case token.EXTERN:
		p.next()
		abi := p.expectString()
		if !p.is(token.FN) {
			p.errorExpected("'fn' after extern")
			panic(bailout{})
		}
		d := p.parseFunc(pos, attrs, pub, false)
		d.Extern = abi
		return d
	case token.FN:
		return p.parseFunc(pos, attrs, pub, false)
	case token.STRUCT:
		return p.parseStruct(pos, attrs, pub)
	case token.ENUM:
		return p.parseEnum(pos, attrs, pub)
	case token.INTERFACE:
		return p.parseInterface(pos, attrs, pub)
	case token.TYPE:
		p.next()
		d := &ast.TypeDecl{At: pos, Attrs: attrs, Pub: pub, Name: p.expectIdent()}
		d.TypeParams = p.parseTypeParams()
		p.expect(token.ASSIGN)
		d.Type = p.parseType()
		return d
	}
	if p.is(token.IDENT) && (p.tok.Lit == "func" || p.tok.Lit == "def" || p.tok.Lit == "function") && p.peek(1).Kind == token.IDENT {
		at := p.tok.Pos
		p.fixf(at, "Write fn for "+p.tok.Lit, at.Offset, at.Offset+len(p.tok.Lit), "fn", "a function is declared with fn, not %s: fn %s(...)", p.tok.Lit, p.peek(1).Lit)
		panic(bailout{})
	}
	p.errorExpected("declaration")
	panic(bailout{})
}

// parseFunc parses from the `fn` keyword. inInterface allows a receiver
// given as a bare mode and omits the body.
func (p *Parser) parseFunc(pos token.Pos, attrs []*ast.Attr, pub bool, inInterface bool) *ast.FuncDecl {
	p.expect(token.FN)
	d := &ast.FuncDecl{At: pos, Attrs: attrs, Pub: pub}
	// Receiver: fn (p: mut Point) name(...)
	if p.is(token.LPAREN) && !inInterface {
		p.next()
		d.Receiver = p.parseParam()
		p.expect(token.RPAREN)
	}
	nameAt := p.tok.Pos
	d.Name = p.expectIdent()
	d.TypeParams = p.parseTypeParams()
	if p.is(token.PERIOD) && inInterface && d.Name == "Self" {
		// fn Self.name(...): a function each type that satisfies the
		// interface declares on itself.
		p.next()
		d.Owner = &ast.NamedType{At: nameAt, Path: []string{"Self"}}
		d.Name = p.expectIdent()
		d.TypeParams = p.parseTypeParams()
	}
	if p.is(token.PERIOD) && !inInterface {
		// fn Type[T].name(...): a function in the type's namespace. What
		// was read so far is the type, applied to names for its
		// parameters as a receiver's type is.
		if d.Receiver != nil {
			p.errorf(p.tok.Pos, "a method has its receiver before its name and is called on a value; a function declared on the type, fn %s.name(...), has none: keep one of the two", d.Name)
		}
		owner := &ast.NamedType{At: nameAt, Path: []string{d.Name}}
		for _, tp := range d.TypeParams {
			if len(tp.Bounds) > 0 {
				p.errorf(tp.At, "%s names a parameter of %s here, and its bounds are those the type declares; write the name alone, and narrow it for this function with 'where %s: ...'", tp.Name, d.Name, tp.Name)
			}
			owner.Args = append(owner.Args, &ast.NamedType{At: tp.At, Path: []string{tp.Name}})
		}
		p.next()
		d.Owner = owner
		d.Name = p.expectIdent()
		d.TypeParams = p.parseTypeParams()
	}
	d.ParamsAt = p.expect(token.LPAREN)
	// In an interface, a bare mode as first parameter is the receiver mode.
	if inInterface && (p.is(token.MUT) || p.is(token.OWN)) && (p.peek(1).Kind == token.RPAREN || p.peek(1).Kind == token.COMMA) {
		mode := ast.Mut
		if p.is(token.OWN) {
			mode = ast.Own
		}
		d.Receiver = &ast.Param{At: p.tok.Pos, Mode: mode}
		p.next()
		p.got(token.COMMA)
	}
	d.Params, d.Variadic = p.parseParams(token.RPAREN)
	d.ParamsEnd = p.expect(token.RPAREN)
	if p.is(token.IDENT) && p.tok.Pos.Line == d.ParamsEnd.Line && (p.peek(1).Kind == token.LBRACE || p.peek(1).Kind == token.NEWLINE) {
		// fn f(a: int) int {: Go's result, with no arrow.
		at := p.tok.Pos
		p.fixf(at, "Write -> before "+p.tok.Lit, at.Offset, at.Offset, "-> ", "a result type follows ->: fn %s(...) -> %s", d.Name, p.tok.Lit)
		p.ahead = append([]token.Token{p.tok}, p.ahead...)
		p.tok = token.Token{Kind: token.ARROW, Pos: at}
	}
	if p.is(token.COLON) && startsType(p.peek(1).Kind) {
		// fn f(): int, another language's result.
		at := p.tok.Pos
		p.fixf(at, "Write -> for :", at.Offset, at.Offset+1, " ->", "a result type follows ->: fn %s(...) -> %s", d.Name, p.peek(1).Lit)
		p.tok.Kind = token.ARROW
	}
	if p.got(token.ARROW) {
		switch {
		case p.isWord("borrow") && startsType(p.peek(1).Kind):
			// -> borrow T: the type borrow T, the whole type after the
			// word (borrow V? is a borrow of a V?). `borrow` alone is a
			// type's name.
			at := p.tok.Pos
			p.next()
			d.Result = &ast.BorrowType{At: at, Elem: p.parseType()}
		case p.is(token.MUT) && startsType(p.peek(1).Kind):
			// -> mut E: index_mut's place in its receiver.
			p.next()
			d.ResultMut = true
			d.Result = p.parseType()
		case p.isWord("borrow") && p.peek(1).Kind == token.MUT && startsType(p.peek(2).Kind):
			// The spelling before #608 step 11's part 6.
			at, mutAt := p.tok.Pos, p.peek(1).Pos
			p.fixf(at, "Write -> mut E", at.Offset, mutAt.Offset, "", "index_mut's result is written -> mut E, without borrow: the place in its receiver that m[i] = x assigns")
			p.next()
			p.next()
			d.ResultMut = true
			d.Result = p.parseType()
		default:
			d.Result = p.parseType()
		}
	}
	if fromAt := p.tok.Pos; p.gotWord("from") {
		if _, ok := d.Result.(*ast.BorrowType); !ok {
			p.errorf(p.tok.Pos, "'from' names the source of a borrowed result; write '-> borrow T from %s'", p.tok.Lit)
		}
		d.From = p.expectIdent()
		d.FromAt, d.FromEnd = fromAt, p.tok.Pos
	}
	if p.got(token.WHERE) {
		d.Where = p.parseWhere()
	}
	if p.is(token.ASM) {
		// extern "c" fn f(...) asm { amd64 { ... } }: a whole function
		// in assembly. What may precede it is the checker's to say.
		d.Asm = p.parseAsm()
	} else if p.is(token.LBRACE) {
		if d.Extern != "" {
			p.errorf(p.tok.Pos, "extern function cannot have a body")
		}
		d.Body = p.parseBlock()
	} else if p.is(token.FATARROW) {
		// fn f(x: int) -> int => x * 2: an expression body, the block
		// { return x * 2 } written short; after =>, a { opens a block.
		if d.Extern != "" {
			p.errorf(p.tok.Pos, "extern function cannot have a body")
		}
		d.Arrow = p.tok.Pos
		p.next()
		if p.is(token.FN) && p.peek(1).Kind == token.IDENT {
			// The next declaration, not a closure: the body is missing.
			p.errorf(d.Arrow, "=> is followed by the body of %s, an expression or a block: write fn %s(...) => expr", d.Name, d.Name)
			return d
		}
		if p.is(token.LBRACE) {
			d.Body = p.parseBlock()
		} else {
			st := p.parseArrowStmt(d.Result != nil)
			d.Body = &ast.Block{At: d.Arrow, Stmts: []ast.Stmt{st}, End: p.prev}
		}
	}
	return d
}

// parseArrowStmt reads the statement written after a body's =>, what a
// match arm takes: an expression, or one assignment or send, or a loop.
// In a function with a result the expression is what it returns.
func (p *Parser) parseArrowStmt(result bool) ast.Stmt {
	old := p.exprLevel
	p.exprLevel = 0
	defer func() { p.exprLevel = old }()
	at := p.tok.Pos
	switch p.tok.Kind {
	case token.FOR, token.WHILE, token.LOOP:
		// A loop is a statement, which a function with no result takes
		// after => as it takes a call (#1466); one with a result wants a
		// value, which a loop is not.
		if result {
			p.loopForResult("function")
		}
		return p.parseLoop("", token.Pos{})
	case token.IF:
		// The statement it is in a block, which needs no else; where a
		// value is wanted, valueBlock makes it one.
		s := p.parseIf()
		if result {
			return &ast.ReturnStmt{At: at, Value: valueIf(s)}
		}
		return s
	}
	x := p.parseExpr()
	switch {
	case p.tok.Kind.IsAssignOp():
		op := p.tok.Kind
		p.next()
		return &ast.AssignStmt{At: at, Op: op, LHS: x, RHS: p.parseExpr()}
	case p.is(token.LARROW):
		p.next()
		return &ast.SendStmt{At: at, Chan: x, Value: p.parseExpr()}
	case result:
		return &ast.ReturnStmt{At: x.Pos(), Value: x}
	}
	return &ast.ExprStmt{X: x}
}

// loopForResult refuses a loop after the => of a function or closure
// that declares a result: the body is the value it returns, and a loop
// is not an expression.
func (p *Parser) loopForResult(what string) {
	p.errorf(p.tok.Pos, "a loop does not follow the => of a %s with a result: a loop is not an expression and yields no value to return; write the body in a block, { %s ... }, with the return after the loop", what, p.tok.Kind)
	panic(bailout{})
}

// isLoop reports whether the current token begins a loop.
func (p *Parser) isLoop() bool {
	return p.is(token.FOR) || p.is(token.WHILE) || p.is(token.LOOP)
}

// parseBody reads the body of an if, an else, a for or a while: a
// block, or `=> stmt`, the block of that one statement (SYNTAX §8).
// The statement is what a match arm takes, or a loop, which is a
// statement as an if is: for x in xs => for y in ys => f(x, y). After
// =>, a { opens a block, as in a match arm.
func (p *Parser) parseBody() *ast.Block {
	if !p.is(token.FATARROW) {
		return p.parseBlock()
	}
	arrow := p.tok.Pos
	p.next()
	if p.is(token.LBRACE) {
		return p.parseBlock()
	}
	var st ast.Stmt
	switch p.tok.Kind {
	case token.FOR, token.WHILE, token.LOOP:
		st = p.parseLoop("", token.Pos{})
	default:
		st = p.parseArrowStmt(false)
	}
	return &ast.Block{At: arrow, Stmts: []ast.Stmt{st}, End: p.prev, Arrow: true}
}

func (p *Parser) parseParam() *ast.Param {
	prm := &ast.Param{At: p.tok.Pos}
	prm.Name = p.expectIdent()
	if p.is(token.IDENT) && startsType(p.peek(1).Kind) || p.is(token.IDENT) && (p.peek(1).Kind == token.COMMA || p.peek(1).Kind == token.RPAREN) {
		// a int: Go's order, with no colon.
		at := p.prev
		p.fixf(p.tok.Pos, "Write a colon after "+prm.Name, at.Offset+len(prm.Name), at.Offset+len(prm.Name), ":", "a parameter is written name: Type, %s: %s", prm.Name, p.tok.Lit)
	} else {
		p.expect(token.COLON)
	}
	prm.Mode = p.parseMode()
	if prm.Mode == ast.Borrow && p.is(token.IDENT) && p.tok.Lit == "group" && p.peek(1).Kind == token.LBRACK {
		// tile: group [N]T, a kernel's workgroup memory: group is a
		// word only here, before an array type.
		p.next()
		prm.Mode = ast.Mut
		prm.Shared = true
	}
	// shared [N]T is a handle to an array here as anywhere; in a
	// kernel, where it was the group's memory before #608 step 12, the
	// checker refuses it with the fix to group.
	if p.is(token.DOTDOT) {
		// xs: ..T, the variadic part of a function of this language.
		p.next()
		prm.Variadic = true
	}
	prm.Type = p.parseType()
	if p.is(token.ASSIGN) {
		p.next()
		prm.Default = p.parseExpr()
	}
	return prm
}

// noVariadicHere refuses `..T` where only a declared function may have
// a variadic part, and reads on as if the slice had been written.
func (p *Parser) noVariadicHere(what, instead string) {
	if p.is(token.DOTDOT) {
		p.errorf(p.tok.Pos, "%s has no variadic part: only a declared function takes 'xs: ..T'; write the slice, %s", what, instead)
		p.next()
	}
}

// noDefaultHere refuses `= expr` after a parameter that cannot have a
// default, and skips the expression.
func (p *Parser) noDefaultHere(msg string) {
	if p.is(token.ASSIGN) {
		p.errorf(p.tok.Pos, "%s", msg)
		p.next()
		p.parseExpr()
	}
}

func (p *Parser) parseMode() ast.Mode {
	switch p.tok.Kind {
	case token.MUT:
		p.next()
		return ast.Mut
	case token.OWN:
		p.next()
		return ast.Own
	}
	return ast.Borrow
}

// parseParams parses `name: mode Type, ...` up to (not including) end.
// parseParams parses parameters up to end. A trailing `...` marks C's
// variadic part and must come last.
func (p *Parser) parseParams(end token.Kind) ([]*ast.Param, bool) {
	var params []*ast.Param
	for !p.is(end) && !p.is(token.EOF) {
		if p.is(token.ELLIPSIS) {
			p.next()
			if !p.is(end) {
				p.errorf(p.tok.Pos, "'...' must be the last parameter")
			}
			return params, true
		}
		params = append(params, p.parseParam())
		if !p.more() {
			break
		}
	}
	return params, false
}

func (p *Parser) parseTypeParams() []*ast.TypeParam {
	if !p.is(token.LBRACK) {
		return nil
	}
	p.next()
	var tps []*ast.TypeParam
	for !p.is(token.RBRACK) {
		tp := &ast.TypeParam{At: p.tok.Pos}
		tp.Name = p.expectIdent()
		if p.got(token.COLON) {
			tp.Bounds = p.parseBounds()
		}
		tps = append(tps, tp)
		if !p.more() {
			break
		}
	}
	p.expect(token.RBRACK)
	return tps
}

// parseTypeArg parses a type argument: a type, or, for a fields[...]
// bound, alternatives joined by | of requirements joined by +, which
// the checker allows there only.
func (p *Parser) parseTypeArg() ast.Type {
	pos := p.tok.Pos
	if p.is(token.IDENT) && p.peek(1).Kind == token.COLON {
		// List[E: Codec]: an element the bounds say what it is.
		name := p.tok.Lit
		p.next()
		p.next()
		return &ast.BoundParam{At: pos, Name: name, Bounds: p.parseBounds()}
	}
	if p.is(token.INT) {
		// Simd[f32, 4]: a constant for a parameter N: int.
		lit := p.tok.Lit
		p.next()
		return &ast.ConstType{At: pos, Lit: lit}
	}
	if p.unitArgAhead() {
		// Vec3[m/s]: a unit for a parameter U: unit.
		return &ast.UnitArgType{At: pos, Unit: p.parseUnitExpr()}
	}
	first := p.parseType()
	if !p.is(token.OR) && !p.is(token.ADD) {
		return first
	}
	set := &ast.BoundSet{At: pos}
	alt := []ast.Type{first}
	for {
		switch {
		case p.got(token.ADD):
			alt = append(alt, p.parseType())
		case p.got(token.OR):
			set.Alts = append(set.Alts, alt)
			alt = []ast.Type{p.parseType()}
		default:
			set.Alts = append(set.Alts, alt)
			return set
		}
	}
}

// unitArgAhead reports whether a type argument is a unit expression of
// more than a name: a name or pkg.name followed by *, / or **.
func (p *Parser) unitArgAhead() bool {
	if !p.is(token.IDENT) {
		return false
	}
	i := 1
	if p.peek(1).Kind == token.PERIOD && p.peek(2).Kind == token.IDENT {
		i = 3
	}
	k := p.peek(i).Kind
	return k == token.MUL || k == token.QUO
}

// parseBounds parses `A + B + C`.
func (p *Parser) parseBounds() []ast.Type {
	bounds := []ast.Type{p.parseType()}
	for p.got(token.ADD) {
		bounds = append(bounds, p.parseType())
	}
	return bounds
}

func (p *Parser) parseWhere() []*ast.Constraint {
	var cs []*ast.Constraint
	for {
		c := &ast.Constraint{At: p.tok.Pos}
		c.Left = p.parseType()
		if p.got(token.COLON) {
			c.Bounds = p.parseBounds()
		} else if p.got(token.EQL) {
			c.Equal = p.parseType()
		} else {
			p.errorExpected("':' or '==' in where clause")
			panic(bailout{})
		}
		cs = append(cs, c)
		if !p.got(token.COMMA) {
			return cs
		}
	}
}

func (p *Parser) parseStruct(pos token.Pos, attrs []*ast.Attr, pub bool) *ast.StructDecl {
	p.next() // struct
	d := &ast.StructDecl{At: pos, Attrs: attrs, Pub: pub, Name: p.expectIdent()}
	d.TypeParams = p.parseTypeParams()
	if p.got(token.COLON) {
		for {
			d.Implements = append(d.Implements, p.parseType())
			if !p.got(token.COMMA) {
				break
			}
		}
	}
	p.expect(token.LBRACE)
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		var attrs []*ast.Attr
		for p.is(token.AT) {
			// A field's attributes, before it on its line or on lines
			// of their own.
			attrs = append(attrs, p.parseAttrs()...)
			p.skipNewlines()
		}
		f := &ast.Field{At: p.tok.Pos, Attrs: attrs}
		f.Pub = p.got(token.PUB)
		f.Mut = p.got(token.MUT)
		f.Name = p.expectIdent()
		p.expect(token.COLON)
		f.Type = p.parseType()
		d.Fields = append(d.Fields, f)
		if !p.got(token.COMMA) {
			p.endStmt()
		} else {
			p.skipNewlines()
		}
	}
	d.End = p.expect(token.RBRACE)
	return d
}

func (p *Parser) parseEnum(pos token.Pos, attrs []*ast.Attr, pub bool) *ast.EnumDecl {
	p.next() // enum
	d := &ast.EnumDecl{At: pos, Attrs: attrs, Pub: pub, Name: p.expectIdent()}
	d.TypeParams = p.parseTypeParams()
	p.expect(token.LBRACE)
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		var attrs []*ast.Attr
		for p.is(token.AT) {
			// A variant's attributes, before it on its line or on
			// lines of their own, as a field's are.
			attrs = append(attrs, p.parseAttrs()...)
			p.skipNewlines()
		}
		v := &ast.Variant{At: p.tok.Pos, Attrs: attrs}
		v.Name = p.expectIdent()
		if p.got(token.LPAREN) {
			for !p.is(token.RPAREN) {
				f := &ast.Field{At: p.tok.Pos}
				// A variant's field takes no attribute: @secret, the one a
				// field could want, goes on a struct's field, which the
				// variant then holds (SPEC §3.8).
				if p.is(token.AT) {
					at := p.tok.Pos
					for _, a := range p.parseAttrs() {
						p.errorf(at, "a variant's field takes no attribute, @%s included: put the field in a struct, which the variant holds (SPEC §3.8)", a.Name)
					}
				}
				// `name: Type` or just `Type`.
				if p.is(token.IDENT) && p.peek(1).Kind == token.COLON {
					f.Name = p.tok.Lit
					p.next()
					p.next()
				}
				f.Type = p.parseType()
				v.Fields = append(v.Fields, f)
				if !p.more() {
					break
				}
			}
			v.End = p.expect(token.RPAREN)
		}
		d.Variants = append(d.Variants, v)
		if !p.got(token.COMMA) {
			p.endStmt()
		} else {
			p.skipNewlines()
		}
	}
	d.End = p.expect(token.RBRACE)
	return d
}

func (p *Parser) parseInterface(pos token.Pos, attrs []*ast.Attr, pub bool) *ast.InterfaceDecl {
	p.next() // interface
	d := &ast.InterfaceDecl{At: pos, Attrs: attrs, Pub: pub, Name: p.expectIdent()}
	d.TypeParams = p.parseTypeParams()
	p.expect(token.LBRACE)
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		// A method may carry attributes, as a function does: the
		// effects of docs/effects.md are promised on the interface.
		attrs := p.parseAttrs()
		switch declKind(p.tok) {
		case token.TYPE:
			if len(attrs) > 0 {
				p.errorf(attrs[0].At, "an attribute goes before a method of the interface, not before a type")
			}
			p.next()
			a := &ast.TypeParam{At: p.tok.Pos, Name: p.expectIdent()}
			if p.got(token.COLON) {
				// type Failure: Error, a bound each implementer's
				// binding meets (#1441).
				a.Bounds = p.parseBounds()
			}
			d.AssocTypes = append(d.AssocTypes, a)
		case token.FN:
			m := p.parseFunc(p.tok.Pos, attrs, true, true)
			d.Methods = append(d.Methods, m)
		default:
			p.errorExpected("'fn' or 'type' in interface")
			panic(bailout{})
		}
		p.endStmt()
	}
	d.End = p.expect(token.RBRACE)
	return d
}

// ---------------------------------------------------------------------------
// Types

// parseType parses a type and its suffixes: `T?` is Option[T] and `T!`
// is Result[T, Error] (SPEC §1). A suffix applies to the whole type to
// its left, prefixes included, so `chan T?` is an optional channel and
// `[]int?` an optional slice; a function type's result takes the
// suffix, `fn() -> int?`.
func (p *Parser) parseType() ast.Type {
	if p.is(token.NOT) {
		p.errorf(p.tok.Pos, "there is no bare ! type: a function that succeeds with nothing or fails returns ()!, as in -> ()!, and one that never returns is -> never")
		panic(bailout{})
	}
	return p.typeSuffixes(p.parseTypeOperand())
}

// typeSuffixes reads the ? and ! after a type, on its line.
func (p *Parser) typeSuffixes(t ast.Type) ast.Type {
	for {
		switch {
		case p.is(token.QUESTION):
			t = &ast.OptionalType{Elem: t, End: p.tok.Pos}
			p.next()
		case p.is(token.NOT):
			t = &ast.FallibleType{Elem: t, End: p.tok.Pos}
			p.next()
		default:
			return t
		}
	}
}

// parseTypeOperand parses a type without its suffixes. The elements of
// prefix types are operands too, so that a suffix after them applies
// to the whole.
func (p *Parser) parseTypeOperand() ast.Type {
	pos := p.tok.Pos
	p.splitPow()
	switch p.tok.Kind {
	case token.IDENT:
		if p.tok.Lit == "weak" && p.peek(1).Pos.Line == pos.Line && (p.peek(1).Kind == token.MUT || startsType(p.peek(1).Kind) && !weakNameNext(p.peek(1).Kind)) {
			return p.weakType(pos)
		}
		if p.tok.Lit == "borrow" && startsType(p.peek(1).Kind) {
			// borrow T: what an arena made; borrow alone is a name.
			p.next()
			return &ast.BorrowType{At: pos, Elem: p.parseTypeOperand()}
		}
		t := &ast.NamedType{At: pos, Path: []string{p.tok.Lit}}
		p.next()
		for p.is(token.PERIOD) {
			p.next()
			t.Path = append(t.Path, p.expectIdent())
		}
		if p.is(token.LBRACK) && len(t.Path) == 1 && numberName(t.Path[0]) {
			// f64[m/s]: a built-in number with a unit.
			p.next()
			t.Unit = p.parseUnitExpr()
			t.End = p.expect(token.RBRACK)
			return t
		}
		if p.is(token.LBRACK) {
			p.next()
			for !p.is(token.RBRACK) {
				t.Args = append(t.Args, p.parseTypeArg())
				if !p.more() {
					break
				}
			}
			t.End = p.expect(token.RBRACK)
		}
		return t
	case token.LBRACK:
		p.next()
		if p.got(token.RBRACK) {
			return &ast.SliceType{At: pos, Elem: p.parseTypeOperand()}
		}
		n := p.parseExpr()
		p.expect(token.RBRACK)
		return &ast.ArrayType{At: pos, Len: n, Elem: p.parseTypeOperand()}
	case token.LPAREN:
		p.next()
		t := &ast.TupleType{At: pos}
		for !p.is(token.RPAREN) {
			t.Elems = append(t.Elems, p.parseType())
			if !p.more() {
				break
			}
		}
		t.End = p.expect(token.RPAREN)
		return t
	case token.REF:
		p.next()
		mut := p.got(token.MUT)
		return &ast.RefType{At: pos, Mut: mut, Elem: p.parseTypeOperand()}
	case token.SHARED:
		// shared T, the handle of #608 step 12: read as ref mut T while
		// the tree moves to it (docs/shared.md).
		p.next()
		return &ast.RefType{At: pos, Mut: true, Shared: true, Elem: p.parseTypeOperand()}
	case token.CHAN:
		p.next()
		return &ast.ChanType{At: pos, Elem: p.parseTypeOperand()}
	case token.MUL:
		p.next()
		mut := p.got(token.MUT)
		return &ast.PtrType{At: pos, Mut: mut, Elem: p.parseTypeOperand()}
	case token.AT:
		// The effects of a C function pointer type, `@noblock extern
		// "c" fn(...)`, which a call through it keeps.
		attrs := p.parseAttrs()
		if !p.is(token.EXTERN) {
			p.errorf(pos, "an attribute in a type is an effect of a C function pointer type: write it before extern \"c\" fn(...)")
			panic(bailout{})
		}
		ft := p.parseTypeOperand().(*ast.FuncType)
		ft.Attrs = attrs
		ft.At = pos
		return ft
	case token.EXTERN:
		p.next()
		abi := p.expectString()
		if !p.is(token.FN) {
			p.errorExpected("'fn' after extern in a type")
			panic(bailout{})
		}
		ft := p.parseTypeOperand().(*ast.FuncType)
		ft.Extern = abi
		ft.At = pos
		return ft
	case token.FN:
		p.next()
		p.expect(token.LPAREN)
		t := &ast.FuncType{At: pos}
		for !p.is(token.RPAREN) {
			if p.is(token.ELLIPSIS) {
				p.next()
				t.Variadic = true
				if !p.is(token.RPAREN) {
					p.errorf(p.tok.Pos, "'...' must be the last parameter")
				}
				break
			}
			prm := &ast.Param{At: p.tok.Pos}
			// Either `name: mode T` or just `mode T`.
			if p.is(token.IDENT) && p.peek(1).Kind == token.COLON {
				prm.Name = p.tok.Lit
				p.next()
				p.next()
			}
			prm.Mode = p.parseMode()
			p.noVariadicHere("a function type", "[]T")
			prm.Type = p.parseType()
			p.noDefaultHere("a function type does not carry defaults: a call through a function value passes every argument")
			t.Params = append(t.Params, prm)
			if !p.more() {
				break
			}
		}
		t.ParamsEnd = p.expect(token.RPAREN)
		if p.got(token.ARROW) {
			t.Result = p.parseType()
		}
		return t
	}
	p.errorExpected("type")
	panic(bailout{})
}

// fallibleArg reads `T!` among the arguments in brackets after an
// expression, f[int!](x), where a type is parsed as an expression: `!`
// after one is no operator, so the expression is a type. (`T?` parses
// as a `?` expression, which the checker reads as Option[T] there.)
func (p *Parser) fallibleArg(x ast.Expr) ast.Expr {
	if !p.is(token.NOT) {
		return x
	}
	t := exprAsType(x)
	if t == nil {
		p.errorf(p.tok.Pos, "! after an expression: T! is a type, Result[T, Error], and what is before it is not one")
		panic(bailout{})
	}
	return &ast.TypeExpr{T: p.typeSuffixes(t)}
}

// ExprAsType is the type an expression spells, or nil, as exprAsType
// says: the checker reads so a type argument the parser left as an
// expression (parseBracketArg).
func ExprAsType(e ast.Expr) ast.Type { return exprAsType(e) }

// exprAsType is the type an expression spells, or nil: a name, pkg.Name,
// Name[Args], a tuple of types, T? as Option, *T as a pointer, and
// ref T and shared T.
func exprAsType(e ast.Expr) ast.Type {
	switch e := e.(type) {
	case *ast.TypeExpr:
		return e.T
	case *ast.Ident:
		return &ast.NamedType{At: e.At, Path: []string{e.Name}}
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			return &ast.NamedType{At: e.At, Path: []string{id.Name, e.Sel}}
		}
	case *ast.IndexExpr:
		base, ok := exprAsType(e.X).(*ast.NamedType)
		if !ok || len(base.Args) > 0 || base.Unit != nil {
			return nil
		}
		n := &ast.NamedType{At: base.At, Path: base.Path, End: e.End}
		for _, a := range e.Index {
			if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.INT {
				n.Args = append(n.Args, &ast.ConstType{At: lit.At, Lit: lit.Lit})
				continue
			}
			t := exprAsType(a)
			if t == nil {
				return nil
			}
			n.Args = append(n.Args, t)
		}
		return n
	case *ast.TryExpr:
		if t := exprAsType(e.X); t != nil {
			return &ast.OptionalType{Elem: t, End: e.At}
		}
	case *ast.ParenExpr:
		return exprAsType(e.X)
	case *ast.UnaryExpr:
		if e.Op == token.MUL {
			if pe, ok := e.X.(*ast.ParenExpr); ok {
				// *(T): parentheses after * are a tuple's, as in an
				// annotation, a tuple of one.
				if t := exprAsType(pe.X); t != nil {
					return &ast.PtrType{At: e.At, Elem: &ast.TupleType{At: pe.At, Elems: []ast.Type{t}, End: pe.End}}
				}
				return nil
			}
			if t := exprAsType(e.X); t != nil {
				return &ast.PtrType{At: e.At, Elem: t}
			}
		}
	case *ast.RefExpr:
		if t := exprAsType(e.X); t != nil {
			return &ast.RefType{At: e.At, Mut: e.Mut, Shared: e.Shared, Elem: t}
		}
	case *ast.TupleLit:
		tt := &ast.TupleType{At: e.At, End: e.End}
		for _, el := range e.Elems {
			t := exprAsType(el)
			if t == nil {
				return nil
			}
			tt.Elems = append(tt.Elems, t)
		}
		return tt
	}
	return nil
}

// startsType reports whether a token of kind k can begin a type.
func startsType(k token.Kind) bool {
	switch k {
	case token.IDENT, token.LBRACK, token.LPAREN, token.REF, token.SHARED, token.CHAN, token.MUL, token.POW, token.FN, token.EXTERN, token.AT:
		return true
	}
	return false
}

// startsTypeOnly reports whether the current token can only begin a type, not
// an expression. Used where either may appear (generic arguments).
func (p *Parser) startsTypeOnly() bool {
	switch p.tok.Kind {
	case token.REF, token.SHARED, token.MUL, token.POW, token.FN:
		return true
	case token.LBRACK:
		// `[]T` or `[N]T` is a type; `[a, b]` is an array literal. Only the
		// empty bracket is unambiguous.
		return p.peek(1).Kind == token.RBRACK
	case token.CHAN:
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Statements

func (p *Parser) parseBlock() *ast.Block {
	b := &ast.Block{At: p.expect(token.LBRACE)}
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(bailout); !ok {
						panic(r)
					}
					p.recoverTo(token.RBRACE)
				}
			}()
			s := p.parseStmt()
			if s != nil {
				b.Stmts = append(b.Stmts, s)
			}
			p.endStmt()
		}()
		p.skipNewlines()
	}
	b.End = p.tok.Pos
	p.expect(token.RBRACE)
	return b
}

// parseBlockNoLit parses a block whose header expression has already been
// parsed with struct literals disabled; it restores the expression level.
func (p *Parser) parseHeaderExpr() ast.Expr {
	old := p.exprLevel
	p.exprLevel = -1
	x := p.parseExpr()
	if p.is(token.ASSIGN) {
		// if x = 1: a comparison was meant.
		at := p.tok.Pos
		p.fixf(at, "Compare with ==", at.Offset, at.Offset+1, "==", "= assigns, and a condition compares: write ==")
		p.next()
		x = &ast.BinaryExpr{At: at, Op: token.EQL, X: x, Y: p.parseExpr()}
	}
	p.exprLevel = old
	return x
}

func (p *Parser) parseStmt() ast.Stmt {
	pos := p.tok.Pos
	if p.fill != "" && p.is(token.IDENT) && p.tok.Lit == p.fill && p.peek(1).Kind == token.COLON {
		// f: value, in T{ for f in fields[T] { ... } }.
		p.next()
		p.next()
		return &ast.FillStmt{At: pos, Name: p.fill, Value: p.parseExpr()}
	}
	if p.is(token.WITH) {
		return p.parseWith()
	}
	if k := declKind(p.tok); k != p.tok.Kind && (p.peek(1).Kind == token.IDENT || k == token.IMPORT && p.peek(1).Kind == token.STRING) {
		// Two names in a row begin no statement: this is a declaration
		// written inside a function.
		p.errorf(pos, "%s opens a declaration, and declarations stand at package level; move this one out of the function", p.tok.Lit)
		panic(bailout{})
	}
	if p.is(token.IDENT) && p.peek(1).Kind == token.DEFINE {
		// x := 3, Go's declaration.
		def := p.peek(1).Pos
		p.fixEdits(def, "Write let x = for x :=", []token.Edit{{Off: pos.Offset, End: pos.Offset, New: "let "}, {Off: def.Offset, End: def.Offset + 2, New: "="}}, "a binding is declared with let: let %s = ..., or let mut %s = ... to change it", p.tok.Lit, p.tok.Lit)
		// Read as the let it means, so that the uses of the name below
		// are not errors too.
		s := &ast.LetStmt{At: pos, Pattern: p.parsePattern()}
		p.next() // :=
		s.Value = p.parseExpr()
		return s
	}
	switch p.tok.Kind {
	case token.LET, token.MUT, token.VAR:
		mutable := p.binding()
		s := &ast.LetStmt{At: pos, Mutable: mutable, Pattern: p.parsePattern()}
		if p.got(token.COLON) {
			s.Type = p.parseType()
		}
		if p.got(token.ASSIGN) {
			s.Value = p.parseExpr()
		} else if !mutable {
			p.errorExpected("'=' (a let binding needs a value)")
			panic(bailout{})
		}
		return s
	case token.RETURN:
		p.next()
		s := &ast.ReturnStmt{At: pos}
		if !p.is(token.NEWLINE) && !p.is(token.SEMI) && !p.is(token.RBRACE) && !p.is(token.EOF) {
			s.Value = p.parseExpr()
		}
		return s
	case token.BREAK:
		p.next()
		s := &ast.BreakStmt{At: pos}
		if p.is(token.IDENT) {
			s.Label = p.tok.Lit
			p.next()
		}
		p.noBreakValue()
		return s
	case token.CONTINUE:
		p.next()
		s := &ast.ContinueStmt{At: pos}
		if p.is(token.IDENT) {
			s.Label = p.tok.Lit
			p.next()
		}
		return s
	case token.IF:
		return p.parseIf()
	case token.FOR, token.WHILE, token.LOOP:
		return p.parseLoop("", token.Pos{})
	case token.AT:
		// Attributes before a loop, `@bound(64) while ...`, on its line
		// or the ones above, and before its label when it has one.
		attrs := p.parseAttrs()
		p.skipNewlines()
		label, labelAt := "", token.Pos{}
		if p.is(token.IDENT) && p.peek(1).Kind == token.COLON {
			label, labelAt = p.tok.Lit, p.tok.Pos
			p.next()
			p.next()
			p.skipNewlines()
		}
		if !p.is(token.FOR) && !p.is(token.WHILE) && !p.is(token.LOOP) {
			p.errorf(pos, "an attribute in a function's body goes before a loop: @bound(n) bounds its rounds")
			panic(bailout{})
		}
		s := p.parseLoop(label, labelAt)
		switch l := s.(type) {
		case *ast.ForStmt:
			l.Attrs = attrs
		case *ast.WhileStmt:
			l.Attrs = attrs
		case *ast.LoopStmt:
			l.Attrs = attrs
		}
		return s
	case token.ONEXIT, token.ONERROR:
		onErr := p.is(token.ONERROR)
		p.next()
		return &ast.ExitStmt{At: pos, OnErr: onErr, Stmt: p.parseStmt()}
	case token.DISCARD:
		p.next()
		return &ast.DiscardStmt{At: pos, X: p.parseExpr()}
	case token.UNSAFE:
		p.next()
		return &ast.UnsafeStmt{At: pos, Body: p.parseBlock()}
	case token.ASM:
		return p.parseAsm()
	case token.SELECT:
		return p.parseSelect()
	case token.LBRACE:
		return p.parseBlock()
	case token.IDENT:
		// A label: `name:` followed by a newline and a loop.
		if p.peek(1).Kind == token.COLON {
			label, labelAt := p.tok.Lit, p.tok.Pos
			p.next()
			p.next()
			p.skipNewlines()
			if !p.is(token.FOR) && !p.is(token.WHILE) && !p.is(token.LOOP) {
				p.errorExpected("loop after label")
				panic(bailout{})
			}
			return p.parseLoop(label, labelAt)
		}
	}
	// Expression, assignment, or send.
	x := p.parseExpr()
	switch {
	case p.tok.Kind.IsAssignOp():
		op := p.tok.Kind
		p.next()
		return &ast.AssignStmt{At: pos, Op: op, LHS: x, RHS: p.parseExpr()}
	case p.is(token.LARROW):
		p.next()
		return &ast.SendStmt{At: pos, Chan: x, Value: p.parseExpr()}
	}
	return &ast.ExprStmt{X: x}
}

func (p *Parser) parseIf() *ast.IfStmt {
	s := &ast.IfStmt{At: p.expect(token.IF)}
	if p.got(token.LET) {
		s.Let = p.parsePattern()
		p.expect(token.ASSIGN)
		s.Own = p.got(token.OWN)
		s.Mut = !s.Own && p.got(token.MUT)
	}
	s.Cond = p.parseHeaderExpr()
	s.Then = p.parseBody()
	// An else may start the next line.
	if p.is(token.NEWLINE) && p.peek(1).Kind == token.ELSE {
		p.next()
	}
	if p.is(token.IDENT) && (p.tok.Lit == "elif" || p.tok.Lit == "elsif") {
		at := p.tok.Pos
		p.fixf(at, "Write else if for "+p.tok.Lit, at.Offset, at.Offset+len(p.tok.Lit), "else if", "%s is written else if", p.tok.Lit)
		p.tok.Kind = token.IF
		s.Else = p.parseIf()
		return s
	}
	if p.got(token.ELSE) {
		if p.is(token.IF) {
			s.Else = p.parseIf()
		} else {
			s.Else = p.parseBody()
		}
	}
	return s
}

func (p *Parser) parseLoop(label string, labelAt token.Pos) ast.Stmt {
	pos := p.tok.Pos
	switch p.tok.Kind {
	case token.FOR:
		a1, a2, a3 := p.peek(1).Kind, p.peek(2).Kind, p.peek(3).Kind
		if a1 == token.LPAREN && (a2 == token.LET || a2 == token.VAR || a2 == token.IDENT && (a3 == token.ASSIGN || a3 == token.DEFINE)) || a1 == token.IDENT && a2 == token.DEFINE {
			// for (let i = 0; i < n; i++), for i := 0; ...: C's and Go's
			// three-part loop. (for (a, b) in pairs is a pattern.)
			p.errorf(pos, "deox's for walks a range or a collection: for i in 0..n { ... }; a loop on a condition is while")
			panic(bailout{})
		}
		p.next()
		s := &ast.ForStmt{At: pos, Label: label, LabelAt: labelAt, Pattern: p.parsePattern()}
		if p.is(token.COMMA) {
			// for i, x in xs, Go's: read as (i, x), which the checker
			// refuses with the form deox writes, knowing the type it
			// walks (#1540).
			s.Comma = p.tok.Pos
			p.next()
			first := s.Pattern
			s.Pattern = &ast.TuplePat{At: first.Pos(), Elems: []ast.Pattern{first, p.parsePattern()}, End: s.Comma}
		}
		p.expect(token.IN)
		s.Iter = p.parseHeaderExpr()
		s.Body = p.parseBody()
		return s
	case token.WHILE:
		p.next()
		s := &ast.WhileStmt{At: pos, Label: label, LabelAt: labelAt}
		if p.got(token.LET) {
			s.Let = p.parsePattern()
			p.expect(token.ASSIGN)
			s.Own = p.got(token.OWN)
			s.Mut = !s.Own && p.got(token.MUT)
		}
		s.Cond = p.parseHeaderExpr()
		s.Body = p.parseBody()
		return s
	default:
		p.expect(token.LOOP)
		return &ast.LoopStmt{At: pos, Label: label, LabelAt: labelAt, Body: p.parseBlock()}
	}
}

func (p *Parser) parseWith() *ast.WithStmt {
	s := &ast.WithStmt{At: p.tok.Pos}
	p.expect(token.WITH)
	for {
		b := &ast.WithBinding{At: p.tok.Pos}
		b.Name = p.expectIdent()
		p.expect(token.ASSIGN)
		b.Value = p.parseHeaderExpr()
		s.Bindings = append(s.Bindings, b)
		if !p.got(token.COMMA) {
			break
		}
	}
	s.Body = p.parseBlock()
	return s
}

// parseSelect parses `select { arms }`, whose arms are written as a
// match's: `<-ch => body`, `pat = <-ch => body`, `ch <- v => body`,
// and `_ => body`, taken when no other arm is ready. A body is a block
// or one statement, and arms are ended by a line break or a comma.
func (p *Parser) parseSelect() *ast.SelectStmt {
	s := &ast.SelectStmt{At: p.expect(token.SELECT)}
	p.expect(token.LBRACE)
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		c := &ast.SelectCase{At: p.tok.Pos}
		switch {
		case p.is(token.IDENT) && p.tok.Lit == "_" && p.peek(1).Kind == token.FATARROW:
			p.next()
			c.Default = true
		case p.is(token.LARROW):
			p.next()
			c.Recv = p.parseExpr()
		case p.is(token.IDENT) && p.tok.Lit == "_" && p.peek(1).Kind == token.ASSIGN && p.peek(2).Kind == token.LARROW:
			// _ = <-ch names nothing: an arm that keeps nothing it
			// receives is <-ch (SYNTAX §8), refused with the fix that
			// takes `_ = ` out, and read as that.
			at := p.tok.Pos
			p.next()
			p.next()
			larrow := p.tok.Pos
			p.expect(token.LARROW)
			p.fixf(at, "Write <-ch", at.Offset, larrow.Offset, "", "a select arm that keeps nothing it receives is written <-ch: _ = names nothing (SYNTAX §8)")
			c.Recv = p.parseExpr()
		case p.is(token.IDENT) && p.peek(1).Kind == token.ASSIGN:
			c.Bind = &ast.BindPat{At: p.tok.Pos, Name: p.tok.Lit}
			p.next()
			p.next()
			p.expect(token.LARROW)
			c.Recv = p.parseExpr()
		case p.is(token.LPAREN):
			c.Bind = p.parsePattern()
			p.expect(token.ASSIGN)
			p.expect(token.LARROW)
			c.Recv = p.parseExpr()
		default:
			ch := p.parseExpr()
			at := p.expect(token.LARROW)
			c.Send = &ast.SendStmt{At: at, Chan: ch, Value: p.parseExpr()}
		}
		p.expect(token.FATARROW)
		if p.is(token.LBRACE) {
			b := p.parseBlock()
			c.Body, c.End = b.Stmts, b.End
		} else {
			c.Body = []ast.Stmt{p.parseStmt()}
		}
		s.Cases = append(s.Cases, c)
		if !p.got(token.COMMA) {
			p.endStmt()
		}
		p.skipNewlines()
	}
	s.End = p.expect(token.RBRACE)
	return s
}

// ---------------------------------------------------------------------------
// Expressions

func (p *Parser) parseExpr() ast.Expr { return p.parseBinary(1) }

func (p *Parser) parseBinary(minPrec int) ast.Expr {
	start := p.tok.Pos
	x := p.parseAs()
	for {
		op := p.tok.Kind
		if op == token.IDENT && p.tok.Lit == "and" && p.tok.Pos.Line == p.prev.Line && startsOperand(p.peek(1).Kind) {
			// a and b: Python's &&.
			at := p.tok.Pos
			p.fixf(at, "Write && for and", at.Offset, at.Offset+3, "&&", "deox writes && for and")
			p.tok.Kind = token.LAND
			op = token.LAND
		}
		prec := op.Precedence()
		if prec == 0 || prec < minPrec {
			return x
		}
		pos := p.tok.Pos
		p.next()
		switch op {
		case token.ORKW:
			// Lowest, right-associative. The fallback may be a control form.
			x = &ast.OrExpr{At: pos, X: x, Fallback: p.parseOrFallback()}
		case token.DOTDOT, token.DOTDOTEQ:
			r := &ast.RangeExpr{At: pos, Lo: x, Inclusive: op == token.DOTDOTEQ}
			if p.startsExpr() {
				r.Hi = p.parseBinary(prec + 1)
			}
			x = r
		case token.POW:
			x = p.parsePow(x, start, pos)
		default:
			y := p.parseBinary(prec + 1)
			x = &ast.BinaryExpr{At: pos, Op: op, X: x, Y: y}
		}
	}
}

// parsePow reads the exponent of x ** y. Its two readings that other
// languages disagree on are refused rather than chosen: a negated base,
// -x ** 2, and a chain, a ** b ** c (SYNTAX.md §14).
func (p *Parser) parsePow(x ast.Expr, start, pos token.Pos) ast.Expr {
	prec := token.POW.Precedence()
	text := func(from token.Pos) string { return p.lex.Text(from.Offset, p.tok.Pos.Offset) }
	yStart := p.tok.Pos
	y := p.parseBinary(prec + 1)
	ys := text(yStart)
	if u, ok := x.(*ast.UnaryExpr); ok && (u.Op == token.SUB || u.Op == token.TILDE) {
		xs := p.lex.Text(start.Offset+len(u.Op.String()), pos.Offset)
		p.errorf(u.At, "%s%s ** %s could be read two ways; write %s(%s ** %s) or (%s%s) ** %s", u.Op, xs, ys, u.Op, xs, ys, u.Op, xs, ys)
	}
	e := &ast.BinaryExpr{At: pos, Op: token.POW, X: x, Y: y}
	for p.is(token.POW) {
		at := p.tok.Pos
		p.next()
		zStart := p.tok.Pos
		z := p.parseBinary(prec + 1)
		xs := p.lex.Text(start.Offset, pos.Offset)
		zs := text(zStart)
		p.errorf(at, "%s ** %s ** %s could be read two ways; write (%s ** %s) ** %s or %s ** (%s ** %s)", xs, ys, zs, xs, ys, zs, xs, ys, zs)
		e = &ast.BinaryExpr{At: at, Op: token.POW, X: e, Y: z}
	}
	return e
}

func (p *Parser) parseOrFallback() ast.Expr {
	pos := p.tok.Pos
	switch p.tok.Kind {
	case token.RETURN:
		p.next()
		c := &ast.ControlExpr{At: pos, Kind: token.RETURN}
		if p.startsExpr() {
			c.Value = p.parseExpr()
		}
		return c
	case token.BREAK, token.CONTINUE:
		c := &ast.ControlExpr{At: pos, Kind: p.tok.Kind}
		p.next()
		if p.is(token.IDENT) {
			c.Label = p.tok.Lit
			p.next()
		}
		if c.Kind == token.BREAK {
			p.noBreakValue()
		}
		return c
	}
	return p.parseBinary(token.ORKW.Precedence()) // right-assoc
}

// noBreakValue refuses a value after break, which another language's
// loop may yield: a loop is not an expression.
func (p *Parser) noBreakValue() {
	if p.startsExpr() {
		p.errorf(p.tok.Pos, "break carries no value, as a loop is not an expression: assign the value to a variable declared before the loop, then break")
		panic(bailout{})
	}
}

// startsExpr reports whether the current token can begin an expression.
func (p *Parser) startsExpr() bool {
	switch p.tok.Kind {
	case token.IDENT, token.INT, token.FLOAT, token.STRING, token.RAWSTRING, token.FSTRING, token.CMDSTRING,
		token.RUNE, token.TRUE, token.FALSE, token.NIL, token.LPAREN, token.LBRACK,
		token.SUB, token.NOT, token.TILDE, token.AND, token.MUL, token.POW, token.LARROW,
		token.FN, token.IF, token.MATCH, token.CHAN, token.LBRACE, token.REF, token.SHARED,
		token.RETURN, token.BREAK, token.CONTINUE:
		return true
	}
	return false
}

// parseAs reads a unary expression and the conversions after it,
// x as T as U, and the downcasts, x as? T: as binds tighter than every binary operator and looser
// than a prefix one, so -x as u8 converts -x and a * b as f64
// converts b.
func (p *Parser) parseAs() ast.Expr {
	x := p.parseUnary()
	for p.is(token.AS) {
		p.next()
		// as? is the downcast of an interface value: `?` right after
		// as belongs to the operator, never to the type.
		down := false
		if p.is(token.QUESTION) {
			p.next()
			down = true
		}
		t := p.parseType()
		x = &ast.CallExpr{At: x.Pos(), Fun: &ast.TypeExpr{T: t}, Args: []*ast.Arg{{At: x.Pos(), Value: x}}, End: p.prev, As: true, Downcast: down}
	}
	return x
}

func (p *Parser) parseUnary() ast.Expr {
	pos := p.tok.Pos
	p.splitPow()
	if p.is(token.IDENT) && p.tok.Lit == "not" && p.peek(1).Pos.Line == pos.Line && startsOperand(p.peek(1).Kind) && p.peek(1).Kind != token.LPAREN && p.peek(1).Kind != token.LBRACK && p.peek(1).Kind != token.SUB && p.peek(1).Kind != token.NOT {
		// not a: Python's !. not(x), not[i] and not - 1 stay a call, an
		// index and a subtraction, of a name not.
		end := p.peek(1).Pos.Offset
		p.fixf(pos, "Write ! for not", pos.Offset, end, "!", "deox writes ! for not")
		p.next()
		return &ast.UnaryExpr{At: pos, Op: token.NOT, X: p.parseUnary()}
	}
	if p.is(token.IDENT) && p.tok.Lit == "weak" && p.peek(1).Pos.Line == pos.Line && weakOperand(p.peek(1)) {
		// weak x, the non-owning handle #608 step 12 removed: the
		// handle is the link. weak(x), weak[i] and weak - 1 stay a
		// call, an index and a subtraction, of a name weak.
		return p.weakExpr(pos)
	}
	switch p.tok.Kind {
	case token.SUB, token.NOT, token.TILDE, token.AND, token.MUL, token.LARROW:
		op := p.tok.Kind
		p.next()
		return &ast.UnaryExpr{At: pos, Op: op, X: p.parseUnary()}
	case token.REF:
		p.next()
		mut := p.got(token.MUT)
		return &ast.RefExpr{At: pos, Mut: mut, X: p.parseUnary()}
	case token.SHARED:
		p.next()
		return &ast.RefExpr{At: pos, Mut: true, Shared: true, X: p.parseUnary()}
	case token.DOTDOT, token.DOTDOTEQ:
		// A range with no lower bound, as in xs[..n].
		inclusive := p.is(token.DOTDOTEQ)
		p.next()
		r := &ast.RangeExpr{At: pos, Inclusive: inclusive}
		if p.startsExpr() {
			r.Hi = p.parseBinary(token.DOTDOT.Precedence() + 1)
		}
		return r
	}
	return p.parsePostfix(p.parsePrimary())
}

func (p *Parser) parsePostfix(x ast.Expr) ast.Expr {
	for {
		pos := p.tok.Pos
		switch p.tok.Kind {
		case token.PERIOD:
			p.next()
			if p.is(token.INT) || p.is(token.FLOAT) {
				x = p.parseTupleIndex(x, pos)
				continue
			}
			if p.is(token.SHARED) && p.peek(1).Kind == token.LPAREN {
				// x25519.shared(a, b) and key.shared(peer), written
				// before shared was a keyword: the call is agree now.
				at := p.tok.Pos
				p.fixf(at, "Write agree", at.Offset, at.Offset+len("shared"), "agree", "shared is a keyword since #608 step 12, and no method or function is named shared: std/crypto/ecdh's, x25519's and x448's key agreement is agree, and a method of your own takes another name")
				p.next()
				x = &ast.SelectorExpr{At: pos, X: x, Sel: "agree"}
				continue
			}
			x = &ast.SelectorExpr{At: pos, X: x, Sel: p.expectIdent()}
		case token.LPAREN:
			if sel, ok := x.(*ast.SelectorExpr); ok && sel.Sel == "command" && p.peek(1).Kind == token.CMDSTRING {
				// X.command("..."), a command literal: the lexer made
				// the string one only when ) follows it directly.
				p.next()
				at, lit := p.tok.Pos, p.tok.Lit
				p.next()
				nerr := len(p.errors)
				cl := p.parseCmdLit(at, lit)
				cl.Start, cl.Recv = sel.X.Pos(), sel.X
				cl.End = p.tok.Pos
				p.expect(token.RPAREN)
				if len(p.errors) > nerr && lexer.PlainString(lit) {
					// An interpolation that is not code: a plain string
					// to a method command of another value, which the
					// checker tells apart; for os/process it reports
					// the errors again (CmdLitError).
					p.errors = p.errors[:nerr]
					x = &ast.CallExpr{At: pos, Fun: x, Args: []*ast.Arg{{At: at, Value: &ast.BasicLit{At: at, Kind: token.STRING, Lit: lit}}}, End: cl.End}
					continue
				}
				x = cl
				continue
			}
			p.next()
			c := &ast.CallExpr{At: pos, Fun: x}
			p.skipNewlines()
			for !p.is(token.RPAREN) && !p.is(token.EOF) {
				a := &ast.Arg{At: p.tok.Pos}
				if p.is(token.IDENT) && p.peek(1).Kind == token.COLON {
					a.Name = p.tok.Lit
					p.next()
					p.next()
				}
				if p.is(token.DOTDOT) {
					// ..xs: the elements of xs as the variadic part.
					p.next()
					a.Spread = true
					a.Value = p.parseBinary(token.DOTDOT.Precedence() + 1)
				} else {
					a.Value = p.parseExprAllowLit()
				}
				c.Args = append(c.Args, a)
				if !p.got(token.COMMA) {
					break
				}
				p.skipNewlines()
			}
			p.skipNewlines()
			c.End = p.expect(token.RPAREN)
			x = c
		case token.LBRACK:
			if id, ok := x.(*ast.Ident); ok && unitCallName(id.Name) {
				// f64[m].checked_add(a, b): the number with a unit, as a
				// type; f64[m](x) is then the call the checker refuses
				// with its rewrite, x as f64[m].
				p.next()
				nt := &ast.NamedType{At: id.At, Path: []string{id.Name}, Unit: p.parseUnitExpr()}
				nt.End = p.expect(token.RBRACK)
				x = &ast.TypeExpr{T: nt}
				continue
			}
			p.next()
			ix := &ast.IndexExpr{At: pos, X: x}
			for !p.is(token.RBRACK) && !p.is(token.EOF) {
				ix.Index = append(ix.Index, p.parseBracketArg())
				if !p.more() {
					break
				}
			}
			ix.End = p.expect(token.RBRACK)
			x = ix
		case token.QUESTION:
			p.next()
			x = &ast.TryExpr{At: pos, X: x}
		case token.LBRACE:
			// Struct literal: only after a name-like expression and only
			// where a block cannot follow.
			if p.exprLevel < 0 || !isTypeLike(x) {
				return x
			}
			x = p.parseStructLit(x)
		default:
			return x
		}
	}
}

// parseBracketArg parses one of the arguments between the brackets after an
// expression, which are types or values: List[int].new(), xs[i]. What
// can only begin a type is read as one. Otherwise it is an expression,
// which the checker reads as a type where a type is wanted (typeArg),
// since only it knows whether the brackets follow a generic name or a
// value. So is `*T`, which may be a dereference, xs[*p] (parseStarArg).
// A ( or a [ here may hold what no expression spells: in a tuple, a
// function type (parseTupleArg); and `[N]T` without its elements, the
// array type (#2151).
func (p *Parser) parseBracketArg() ast.Expr {
	if p.is(token.MUL) || p.is(token.POW) {
		return p.parseStarArg()
	}
	if p.startsTypeOnly() {
		return &ast.TypeExpr{T: p.parseType()}
	}
	p.typeArg = p.is(token.LPAREN) || p.is(token.LBRACK)
	return p.fallibleArg(p.parseExprAllowLit())
}

// parseStarArg parses an argument that begins with * or **: a pointer
// type, or a dereference, xs[*p]. What follows the stars decides. Where
// no operand of a dereference can begin, it is the type: mut, chan, a
// handle's word, `[]T` (not `[]{...}`, a literal), and a function type
// (no => or { after its signature), *fn(int) -> int. Otherwise it is an
// expression, which the checker reads as the pointer type where a type
// is wanted; after a ( or a [ its primary is read as in a type
// argument, so that *(int, fn(int) -> int) and *[4]u8 spell types
// there, while *[2]*int{p, q}[0] dereferences an element.
func (p *Parser) parseStarArg() ast.Expr {
	i := 1
	for k := p.kindAt(i); k == token.MUL || k == token.POW; k = p.kindAt(i) {
		i++
	}
	switch k := p.kindAt(i); {
	case k == token.MUT, k == token.CHAN, k == token.REF, k == token.SHARED, k == token.EXTERN, k == token.AT,
		k == token.LBRACK && p.kindAt(i+1) == token.RBRACK && startsType(p.kindAt(i+2)),
		k == token.FN && p.funcTypeAt(i):
		return &ast.TypeExpr{T: p.parseType()}
	}
	p.typeArg = p.kindAt(i) == token.LPAREN || p.kindAt(i) == token.LBRACK
	return p.fallibleArg(p.parseExprAllowLit())
}

// parseTupleArg parses an element of a tuple in a type argument. It is
// an expression, as an argument is (parseBracketArg), `shared N` and
// `*T` among them, which the checker reads as types where the tuple is a
// type argument, and as values where it is a key, m[(1, *p)]
// (parseStarArg); but a type no expression spells is read as one: a
// function type, `[]T` (not `[]` alone, the empty literal), and `[N]T`
// without its elements. `chan T` is a type unless parentheses follow
// it, `chan T()` or `chan T(n)`, the channel made: a value is written
// so, deox fmt writes a bare one so.
func (p *Parser) parseTupleArg() ast.Expr {
	if p.is(token.MUL) || p.is(token.POW) {
		return p.parseStarArg()
	}
	if p.is(token.FN) && p.funcTypeAhead() ||
		p.is(token.LBRACK) && p.peek(1).Kind == token.RBRACK && startsType(p.peek(2).Kind) {
		return &ast.TypeExpr{T: p.parseType()}
	}
	if p.is(token.CHAN) {
		pos := p.tok.Pos
		p.next()
		elem := p.parseType()
		if !p.is(token.LPAREN) {
			return &ast.TypeExpr{T: &ast.ChanType{At: pos, Elem: elem}}
		}
		p.next()
		c := &ast.ChanExpr{At: pos, Elem: elem}
		if !p.is(token.RPAREN) {
			c.Cap = p.parseExprAllowLit()
		}
		p.expect(token.RPAREN)
		return p.parsePostfix(c)
	}
	p.typeArg = p.is(token.LPAREN) || p.is(token.LBRACK)
	return p.fallibleArg(p.parseExprAllowLit())
}

// funcTypeAhead reports whether the fn here begins a function type, not
// a closure: after its parameters, and its result if it has one, comes
// no => and no {, which begin a closure's body.
func (p *Parser) funcTypeAhead() bool { return p.funcTypeAt(0) }

// funcTypeAt is funcTypeAhead for the fn at, tokens ahead.
func (p *Parser) funcTypeAt(at int) bool {
	if p.kindAt(at+1) != token.LPAREN {
		return false
	}
	i, ok := p.skipGroup(at + 1)
	for ok {
		switch p.kindAt(i) {
		case token.FATARROW, token.LBRACE:
			return false
		case token.LPAREN, token.LBRACK:
			i, ok = p.skipGroup(i)
			continue
		case token.COMMA, token.RPAREN, token.RBRACK, token.EOF:
			return true
		}
		i++
	}
	return true
}

// parseTupleIndex parses the position after the dot of `t.0`: a tuple's
// element, held as a selector whose name is the decimal position. The
// lexer reads the `0.1` of `t.0.1` as one float, which is two positions
// here.
func (p *Parser) parseTupleIndex(x ast.Expr, dot token.Pos) ast.Expr {
	lit, at := p.tok.Lit, p.tok.Pos
	parts := []string{lit}
	if p.is(token.FLOAT) {
		parts = strings.Split(lit, ".")
	}
	for _, part := range parts {
		ok := part != "" && (part == "0" || part[0] != '0')
		for i := 0; ok && i < len(part); i++ {
			ok = part[i] >= '0' && part[i] <= '9'
		}
		if !ok || len(parts) > 2 {
			p.errorf(at, "expected a field name or a tuple position after '.', found %s %q; a tuple's elements are t.0, t.1, and so on", p.tok.Kind, lit)
			panic(bailout{})
		}
	}
	p.next()
	for _, part := range parts {
		x = &ast.SelectorExpr{At: dot, X: x, Sel: part}
		// The second position of `t.0.1` follows the dot inside the float.
		dot.Col += len(part) + 1
		dot.Offset += len(part) + 1
	}
	return x
}

// parseExprAllowLit parses an expression inside brackets, where a struct
// literal is always unambiguous.
func (p *Parser) parseExprAllowLit() ast.Expr {
	old := p.exprLevel
	p.exprLevel = 0
	x := p.parseExpr()
	p.exprLevel = old
	return x
}

func isTypeLike(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return isTypeLike(x.X)
	case *ast.IndexExpr:
		return isTypeLike(x.X)
	}
	return false
}

// valueBlock prepares a block in value position, which yields its final
// expression (SYNTAX §18). An `if` that starts a statement parses as a
// statement, so one that ends such a block and has an else on every
// path is turned into the expression it is there, like a final `match`.
func valueBlock(b *ast.Block) *ast.Block {
	if n := len(b.Stmts); n > 0 {
		if s, ok := b.Stmts[n-1].(*ast.IfStmt); ok && endsInElse(s) {
			b.Stmts[n-1] = &ast.ExprStmt{X: valueIf(s)}
		}
	}
	return b
}

// valueIf is an if in value position: its branches are value blocks.
func valueIf(s *ast.IfStmt) *ast.IfExpr {
	for cur := s; cur != nil; {
		valueBlock(cur.Then)
		next, _ := cur.Else.(*ast.IfStmt)
		if b, ok := cur.Else.(*ast.Block); ok {
			valueBlock(b)
		}
		cur = next
	}
	return &ast.IfExpr{If: s}
}

// endsInElse reports whether an if chain has a final else block.
func endsInElse(s *ast.IfStmt) bool {
	for {
		switch el := s.Else.(type) {
		case *ast.Block:
			return true
		case *ast.IfStmt:
			s = el
		default:
			return false
		}
	}
}

func (p *Parser) parseStructLit(typ ast.Expr) ast.Expr {
	lit := &ast.StructLit{At: p.expect(token.LBRACE), Type: typ}
	p.skipNewlines()
	if p.is(token.FOR) {
		// T{ for f in fields[T] { ...; f: value } }
		s := &ast.ForStmt{At: p.tok.Pos}
		p.next()
		s.Pattern = p.parsePattern()
		p.expect(token.IN)
		s.Iter = p.parseHeaderExpr()
		old := p.fill
		p.fill = ""
		if bp, ok := s.Pattern.(*ast.BindPat); ok {
			p.fill = bp.Name
		}
		s.Body = p.parseBlock()
		p.fill = old
		lit.Fill = s
		p.skipNewlines()
		lit.End = p.expect(token.RBRACE)
		return lit
	}
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		f := &ast.FieldInit{At: p.tok.Pos}
		f.Name = p.expectIdent()
		p.expect(token.COLON)
		f.Value = p.parseExprAllowLit()
		lit.Fields = append(lit.Fields, f)
		if !p.got(token.COMMA) {
			p.skipNewlines()
			break
		}
		p.skipNewlines()
	}
	lit.End = p.expect(token.RBRACE)
	return lit
}

func (p *Parser) parsePrimary() ast.Expr {
	pos := p.tok.Pos
	typeArg := p.typeArg
	p.typeArg = false
	switch p.tok.Kind {
	case token.IDENT:
		x := &ast.Ident{At: pos, Name: p.tok.Lit}
		p.next()
		return x
	case token.WITH:
		if !p.attr {
			break
		}
		// @build(with("feature")): read as the call it is written as,
		// and what a condition says of a lone with is the checker's.
		p.next()
		return &ast.Ident{At: pos, Name: "with"}
	case token.INT, token.FLOAT, token.STRING, token.RAWSTRING, token.RUNE:
		x := &ast.BasicLit{At: pos, Kind: p.tok.Kind, Lit: p.tok.Lit}
		p.next()
		return x
	case token.TRUE, token.FALSE, token.NIL:
		x := &ast.BasicLit{At: pos, Kind: p.tok.Kind, Lit: p.tok.Kind.String()}
		p.next()
		return x
	case token.FSTRING:
		lit := p.tok.Lit
		p.next()
		return p.parseFString(pos, lit)
	case token.CMDSTRING:
		lit := p.tok.Lit
		p.next()
		return p.parseCmdLit(pos, lit)
	case token.LPAREN:
		p.next()
		old := p.exprLevel
		p.exprLevel = 0
		defer func() { p.exprLevel = old }()
		if p.is(token.RPAREN) {
			return &ast.TupleLit{At: pos, End: p.expect(token.RPAREN)}
		}
		elem := p.parseExpr
		if typeArg {
			elem = p.parseTupleArg
		}
		first := elem()
		if p.more() {
			t := &ast.TupleLit{At: pos, Elems: []ast.Expr{first}}
			for !p.is(token.RPAREN) {
				t.Elems = append(t.Elems, elem())
				if !p.more() {
					break
				}
			}
			t.End = p.expect(token.RPAREN)
			return t
		}
		return &ast.ParenExpr{At: pos, X: first, End: p.expect(token.RPAREN)}
	case token.LBRACK:
		// `[T][a, b]`, `[T]{a, b}`, `[K, V]{k: v}` and `[]{...}` are
		// collection literals, told apart from an array literal by the
		// token after the first group (collectionAhead).
		if p.collectionAhead() {
			return p.parseCollectionLit(pos)
		}
		// Alone, `[]` is the empty literal: nothing that begins a type
		// can follow an expression on its line, so `[]T{...}` is the
		// slice literal, which is gone.
		if p.peek(1).Kind == token.RBRACK {
			if startsType(p.peek(2).Kind) {
				p.errorf(pos, "[]T{...} is gone: write [T][...] for a List, or [N]T{...} for an array")
				return p.parseTypedArrayLit(pos)
			}
			p.next()
			return &ast.ArrayLit{At: pos, End: p.expect(token.RBRACK)}
		}
		p.next()
		a := &ast.ArrayLit{At: pos}
		for !p.is(token.RBRACK) && !p.is(token.EOF) {
			a.Elems = append(a.Elems, p.parseExprAllowLit())
			if !p.more() {
				break
			}
		}
		a.End = p.expect(token.RBRACK)
		if len(a.Elems) == 1 && p.startsTypeAfterBracket() && (!p.is(token.LBRACK) || p.arrayTypeAhead()) {
			// It was `[N]T{...}` after all.
			a.Type = &ast.ArrayType{At: pos, Len: a.Elems[0], Elem: p.parseType()}
			a.Elems = nil
			if p.is(token.LPAREN) || typeArg && !p.is(token.LBRACE) {
				// `[N]T(x)`: the array type as a conversion; and
				// G[[N]T], the array type as a type argument.
				return &ast.TypeExpr{T: a.Type}
			}
			p.parseArrayElems(a)
		}
		return a
	case token.FN:
		return p.parseFuncLit()
	case token.IF:
		return valueIf(p.parseIf())
	case token.MATCH:
		return p.parseMatch()
	case token.LBRACE:
		return &ast.BlockExpr{Block: valueBlock(p.parseBlock())}
	case token.RETURN, token.BREAK, token.CONTINUE:
		// Control flow as an expression of type never, as in a match arm.
		return p.parseOrFallback()
	case token.CHAN:
		p.next()
		c := &ast.ChanExpr{At: pos, Elem: p.parseType()}
		if p.got(token.LPAREN) {
			// chan T() is unbuffered; chan T(n) holds n values.
			if !p.is(token.RPAREN) {
				c.Cap = p.parseExprAllowLit()
			}
			p.expect(token.RPAREN)
		}
		return c
	}
	p.errorExpected("expression")
	panic(bailout{})
}

// startsTypeAfterBracket reports whether the token after a closing `]` of
// a single-element bracket begins an element type, making the whole thing
// `[N]T{...}` rather than a one-element array literal.
func (p *Parser) startsTypeAfterBracket() bool {
	switch p.tok.Kind {
	case token.IDENT, token.LBRACK, token.LPAREN, token.REF, token.SHARED, token.CHAN, token.MUL, token.POW, token.FN:
		return true
	}
	return false
}

// kindAt is the kind of the token i ahead of the current one, which is
// 0.
func (p *Parser) kindAt(i int) token.Kind {
	if i == 0 {
		return p.tok.Kind
	}
	return p.peek(i).Kind
}

// skipGroup is the index just past the bracketed group that starts i
// tokens ahead, and false when the file ends inside it.
func (p *Parser) skipGroup(i int) (int, bool) {
	depth := 0
	for {
		switch p.kindAt(i) {
		case token.LBRACK, token.LPAREN, token.LBRACE:
			depth++
		case token.RBRACK, token.RPAREN, token.RBRACE:
			depth--
		case token.EOF:
			return i, false
		}
		i++
		if depth == 0 {
			return i, true
		}
	}
}

// collectionAhead reports whether the `[` here opens a collection
// literal (SYNTAX.md): its group is followed by a `[`, as in
// `[int][1, 2]`, unless that begins the rest of an array type, as in
// `[2][3]u8{}`; or by a brace, `[int]{1, 2}` and `[]{"a": 1}`, unless
// a block may follow here, in a header, where the brace opens it.
func (p *Parser) collectionAhead() bool {
	j, ok := p.skipGroup(0)
	if !ok {
		return false
	}
	switch p.kindAt(j) {
	case token.LBRACE:
		return p.exprLevel >= 0
	case token.LBRACK:
		return p.peek(1).Kind != token.RBRACK && !p.arrayTypeAt(j)
	}
	return false
}

// parseCollectionLit parses `[T][a, b]`, `[T]{a, b}`, `[K, V]{k: v}` or
// `[]{...}`, which collectionAhead has found here.
func (p *Parser) parseCollectionLit(pos token.Pos) ast.Expr {
	c := &ast.CollectionLit{At: pos}
	if k := p.peek(1).Kind; k != token.RBRACK && !startsType(k) {
		// `[3]{1, 2}` or `[1, 2][i]`: values where the types go.
		p.errorf(pos, "[...]{...} and [...][...] are collection literals, whose brackets name the element types: [T][a, b], [T]{a, b}, [K, V]{k: v}; an array is written [N]T{a, b}, and an array literal is indexed in parentheses, ([a, b])[i]")
		j, _ := p.skipGroup(0)
		for ; j > 0; j-- {
			p.next()
		}
	} else {
		p.next()
		for !p.is(token.RBRACK) && !p.is(token.EOF) {
			c.Types = append(c.Types, p.parseType())
			if !p.more() {
				break
			}
		}
		p.expect(token.RBRACK)
	}
	old := p.exprLevel
	p.exprLevel = 0
	defer func() { p.exprLevel = old }()
	c.Open = p.tok.Pos
	if p.got(token.LBRACK) {
		c.Kind = ast.ListColl
		p.skipNewlines()
		for !p.is(token.RBRACK) && !p.is(token.EOF) {
			c.Elems = append(c.Elems, p.parseExprAllowLit())
			if !p.more() {
				break
			}
		}
		c.End = p.expect(token.RBRACK)
		if len(c.Types) > 1 {
			p.errorf(pos, "a list has one element type, and this one names %d; a map is written [K, V]{k: v}, and an array literal is indexed in parentheses, ([a, b])[i]", len(c.Types))
		}
		return c
	}
	p.expect(token.LBRACE)
	p.skipNewlines()
	c.Kind = ast.SetColl
	if len(c.Types) == 2 {
		c.Kind = ast.MapColl
	}
	for i := 0; !p.is(token.RBRACE) && !p.is(token.EOF); i++ {
		x := p.parseExprAllowLit()
		if i == 0 && len(c.Types) == 0 && p.is(token.COLON) {
			c.Kind = ast.MapColl
		}
		c.Elems = append(c.Elems, x)
		if c.Kind == ast.MapColl {
			if !p.is(token.COLON) {
				p.errorf(x.Pos(), "a map's entries are written key: value")
			} else {
				p.next()
				c.Values = append(c.Values, p.parseExprAllowLit())
			}
		} else if p.is(token.COLON) {
			if len(c.Types) == 1 {
				p.errorf(p.tok.Pos, "[T]{...} is a set, whose elements have no values; a map is written [K, V]{k: v}")
			} else {
				p.errorf(p.tok.Pos, "this set's first element has no value; a map's entries are each written key: value")
			}
			p.next()
			p.parseExprAllowLit()
		}
		if !p.got(token.COMMA) {
			p.skipNewlines()
			break
		}
		p.skipNewlines()
	}
	c.End = p.expect(token.RBRACE)
	switch {
	case len(c.Types) > 2:
		p.errorf(pos, "this literal names %d types: a set has one, [T]{a, b}, and a map two, [K, V]{k: v}", len(c.Types))
	case len(c.Types) == 0 && len(c.Elems) == 0:
		p.errorf(pos, "an empty set or map says what it holds: write [T]{} or [K, V]{}")
	}
	return c
}

// arrayTypeAhead decides what a `[` right after a one-element `[x]`
// begins: the element type of a typed literal, `[2][3]u8{...}`, or the
// elements of a list, `[x][0]`.
func (p *Parser) arrayTypeAhead() bool { return p.arrayTypeAt(0) }

// arrayTypeAt decides whether the `[` i tokens ahead begins the rest of
// an array type. It looks past the bracket groups: a type goes on with
// a name or a type keyword, where an expression has an operator or
// ends.
func (p *Parser) arrayTypeAt(i int) bool {
	kind := p.kindAt
	skip := p.skipGroup
	for kind(i) == token.LBRACK {
		var ok bool
		if i, ok = skip(i); !ok {
			return false
		}
	}
	switch kind(i) {
	case token.IDENT:
		// A name, and not `as`, a keyword: [int][] as Names converts
		// a list.
		return true
	case token.REF, token.SHARED, token.CHAN, token.FN:
		return true
	case token.LPAREN:
		// A tuple type is followed by the elements; a call is not.
		i, ok := skip(i)
		return ok && kind(i) == token.LBRACE
	case token.MUL:
		// `*T{` is a pointer element type; anything else multiplies.
		// Where a block may follow, in a header, it multiplies too.
		if p.exprLevel < 0 {
			return false
		}
		i++
		if kind(i) == token.MUT {
			i++
		}
		for kind(i) == token.IDENT && kind(i+1) == token.PERIOD {
			i += 2
		}
		return kind(i) == token.IDENT && kind(i+1) == token.LBRACE
	}
	return false
}

func (p *Parser) parseTypedArrayLit(pos token.Pos) ast.Expr {
	a := &ast.ArrayLit{At: pos, Type: p.parseType()}
	p.parseArrayElems(a)
	return a
}

func (p *Parser) parseArrayElems(a *ast.ArrayLit) {
	p.expect(token.LBRACE)
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		a.Elems = append(a.Elems, p.parseExprAllowLit())
		if !p.got(token.COMMA) {
			p.skipNewlines()
			break
		}
		p.skipNewlines()
	}
	a.End = p.expect(token.RBRACE)
}

func (p *Parser) parseFuncLit() ast.Expr {
	f := &ast.FuncLit{At: p.expect(token.FN)}
	p.expect(token.LPAREN)
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		prm := &ast.Param{At: p.tok.Pos}
		prm.Name = p.expectIdent()
		if p.got(token.COLON) {
			prm.Mode = p.parseMode()
			p.noVariadicHere("a closure", "[]T")
			prm.Type = p.parseType()
		}
		p.noDefaultHere("a closure's parameter takes no default: it is called through its fn type, which passes every argument")
		f.Params = append(f.Params, prm)
		if !p.more() {
			break
		}
	}
	f.ParamsEnd = p.expect(token.RPAREN)
	if p.got(token.ARROW) {
		f.Result = p.parseType()
	}
	if p.is(token.FATARROW) {
		arrow := p.tok.Pos
		p.next()
		if !p.isLoop() {
			f.Expr = p.parseExpr()
			return f
		}
		// fn(...) => for ...: with no result, the body is the block of
		// the loop, as a function's is (#1466).
		if f.Result != nil {
			p.loopForResult("closure")
		}
		old := p.exprLevel
		p.exprLevel = 0
		lp := p.parseLoop("", token.Pos{})
		p.exprLevel = old
		f.Body = &ast.Block{At: arrow, Stmts: []ast.Stmt{lp}, End: p.prev, Arrow: true}
		return f
	}
	old := p.exprLevel
	p.exprLevel = 0
	f.Body = p.parseBlock()
	p.exprLevel = old
	return f
}

func (p *Parser) parseMatch() ast.Expr {
	m := &ast.MatchExpr{At: p.expect(token.MATCH)}
	if p.isWord("type") && p.peek(1).Kind == token.IDENT {
		// match type f.type: the subject is the handle, named alone. A
		// variable may be called type, but no expression is a name
		// followed by a name, so the two words decide. match type T,
		// with no .type, names a type parameter.
		p.next()
		m.Type = true
		id := &ast.Ident{At: p.tok.Pos, Name: p.expectIdent()}
		if p.is(token.PERIOD) {
			p.next()
			p.expectWord("type")
		} else {
			m.Param = true
		}
		m.Subject = id
	} else {
		m.Own = p.got(token.OWN)
		m.Mut = !m.Own && p.got(token.MUT)
		m.Subject = p.parseHeaderExpr()
	}
	p.expect(token.LBRACE)
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		arm := &ast.MatchArm{At: p.tok.Pos}
		if m.Type && !(p.is(token.IDENT) && p.tok.Lit == "_") {
			tp := &ast.TypePat{At: p.tok.Pos, Types: []ast.Type{p.parseType()}}
			for p.got(token.OR) {
				tp.Types = append(tp.Types, p.parseType())
			}
			arm.Pattern = tp
		} else {
			arm.Pattern = p.parsePattern()
		}
		if p.got(token.IF) {
			arm.Guard = p.parseHeaderExpr()
		}
		p.expect(token.FATARROW)
		if p.is(token.LBRACE) {
			arm.Body = &ast.BlockExpr{Block: valueBlock(p.parseBlock())}
		} else {
			arm.Body = p.parseArmBody()
		}
		m.Arms = append(m.Arms, arm)
		if !p.got(token.COMMA) {
			p.endStmt()
		} else {
			p.skipNewlines()
		}
	}
	m.End = p.expect(token.RBRACE)
	return m
}

// parseArmBody parses a match arm written without braces: an
// expression, or one assignment or send. Those two are statements
// (SYNTAX §14) and stay so: the arm is the block `{ n += 1 }` with its
// braces left out, and yields nothing.
func (p *Parser) parseArmBody() ast.Expr {
	at := p.tok.Pos
	if p.isLoop() {
		// A loop is a statement too, the arm the bare block of it
		// (#1466): its match is a statement, and the checker refuses
		// one used as a value.
		old := p.exprLevel
		p.exprLevel = 0
		lp := p.parseLoop("", token.Pos{})
		p.exprLevel = old
		return &ast.BlockExpr{Bare: true, Block: &ast.Block{At: at, Stmts: []ast.Stmt{lp}, End: p.prev}}
	}
	x := p.parseExprAllowLit()
	var s ast.Stmt
	switch {
	case p.tok.Kind.IsAssignOp():
		op := p.tok.Kind
		p.next()
		s = &ast.AssignStmt{At: at, Op: op, LHS: x, RHS: p.parseExprAllowLit()}
	case p.is(token.LARROW):
		p.next()
		s = &ast.SendStmt{At: at, Chan: x, Value: p.parseExprAllowLit()}
	default:
		return x
	}
	return &ast.BlockExpr{Bare: true, Block: &ast.Block{At: at, Stmts: []ast.Stmt{s}, End: at}}
}

// parseFString splits an f-string body into literal and interpolated parts
// and parses each interpolated expression with a sub-parser.
func (p *Parser) parseFString(pos token.Pos, body string) ast.Expr {
	fs := &ast.FString{At: pos}
	var text []byte
	flush := func() {
		if len(text) > 0 {
			fs.Parts = append(fs.Parts, &ast.FStringPart{Text: string(text)})
			text = nil
		}
	}
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case c == '{' && i+1 < len(body) && body[i+1] == '{':
			text = append(text, '{')
			i++
		case c == '}' && i+1 < len(body) && body[i+1] == '}':
			text = append(text, '}')
			i++
		case c == '{':
			flush()
			depth, j := 1, i+1
			for j < len(body) && depth > 0 {
				switch body[j] {
				case '{':
					depth++
				case '}':
					depth--
				case '"', '\'':
					j = skipQuoted(body, j)
				}
				j++
			}
			inner := body[i+1 : j-1]
			spec := ""
			// A top-level ':' separates the format spec.
			if k := topLevelColon(inner); k >= 0 {
				spec = inner[k+1:]
				inner = inner[:k]
			}
			x := p.interpolated(pos, inner, 2+i+1, "in f-string: ")
			fs.Parts = append(fs.Parts, &ast.FStringPart{X: x, Spec: spec})
			i = j - 1
		default:
			text = append(text, c)
		}
	}
	flush()
	return fs
}

// interpolated parses the expression inner of an interpolation that
// starts off bytes after pos, the start of its literal, with a
// sub-parser. An error in it is the literal's, prefixed with what: it
// must not unwind past it and take the statement along.
func (p *Parser) interpolated(pos token.Pos, inner string, off int, what string) ast.Expr {
	sub := &Parser{file: p.file, lex: lexer.NewAt([]byte(inner), token.Pos{Line: pos.Line, Col: pos.Col + off, Offset: pos.Offset + off})}
	var x ast.Expr
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(bailout); !ok {
					panic(r)
				}
			}
		}()
		sub.next()
		x = sub.parseExpr()
		sub.skipNewlines()
		if !sub.is(token.EOF) {
			sub.errorExpected("the end of the expression")
		}
	}()
	for _, e := range sub.errors {
		p.errors = append(p.errors, &Error{File: p.file, Pos: e.Pos, Msg: what + e.Msg})
	}
	if x == nil {
		x = &ast.BasicLit{At: pos, Kind: token.STRING, Lit: ""}
	}
	return x
}

// parseCmdLit splits a command literal's body into its text, as
// written, and its interpolations (docs/commands.md). A single-quoted
// part is text, braces included; the checker splits the text into
// words and operators.
func (p *Parser) parseCmdLit(pos token.Pos, body string) *ast.CmdLit {
	cl := &ast.CmdLit{Start: pos, At: pos, Raw: body}
	start := 0
	flush := func(end int) {
		if end > start {
			cl.Parts = append(cl.Parts, &ast.CmdPart{Off: start, Text: body[start:end]})
		}
	}
	quoted := false
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case quoted:
			if c == '\\' && i+1 < len(body) && body[i+1] == '"' {
				i++
			} else if c == '\'' {
				quoted = false
			}
		case c == '\'':
			quoted = true
		case c == '\\':
			i++
		case (c == '{' || c == '}') && i+1 < len(body) && body[i+1] == c:
			i++
		case c == '{':
			flush(i)
			depth, j := 1, i+1
			for j < len(body) && depth > 0 {
				switch body[j] {
				case '{':
					depth++
				case '}':
					depth--
				case '"', '\'':
					j = skipQuoted(body, j)
				}
				j++
			}
			inner, off := body[i+1:j-1], i+1
			part := &ast.CmdPart{Off: i}
			if strings.HasPrefix(inner, "..") {
				part.Spread = true
				inner, off = inner[2:], off+2
			}
			if k := topLevelColon(inner); k >= 0 {
				part.Spec = inner[k+1:]
				inner = inner[:k]
			}
			part.X = p.interpolated(pos, inner, 1+off, "in command literal: ")
			cl.Parts = append(cl.Parts, part)
			i = j - 1
			start = j
		}
	}
	flush(len(body))
	return cl
}

// CmdLitError is the first error in body read as a command literal's
// text and parsed, its interpolations included, or "" when there is
// none.
func CmdLitError(body string) string {
	if msg := lexer.CmdError(body); msg != "" {
		return msg
	}
	p := &Parser{file: "", lex: lexer.New(nil)}
	p.parseCmdLit(token.Pos{Line: 1, Col: 1}, body)
	if len(p.errors) > 0 {
		return p.errors[0].Msg
	}
	return ""
}

// skipQuoted returns the index of the quote that closes the string or
// rune literal opening at s[i], or len(s) when none does. A backslash
// escapes what follows it, except in a raw string.
func skipQuoted(s string, i int) int {
	q := s[i]
	raw := q == '"' && i > 0 && s[i-1] == 'r' && (i == 1 || !identByte(s[i-2]))
	for i++; i < len(s) && s[i] != q; i++ {
		if s[i] == '\\' && !raw {
			i++
		}
	}
	return i
}

func identByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func topLevelColon(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '"', '\'':
			i = skipQuoted(s, i)
		case ':':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// ---------------------------------------------------------------------------
// Patterns

func (p *Parser) parsePattern() ast.Pattern {
	first := p.parsePatternAlt()
	if !p.is(token.OR) {
		return first
	}
	or := &ast.OrPat{At: first.Pos(), Alts: []ast.Pattern{first}}
	for p.got(token.OR) {
		or.Alts = append(or.Alts, p.parsePatternAlt())
	}
	return or
}

func (p *Parser) parsePatternAlt() ast.Pattern {
	pos := p.tok.Pos
	switch p.tok.Kind {
	case token.IDENT:
		if p.tok.Lit == "_" {
			p.next()
			return &ast.WildcardPat{At: pos}
		}
		path := []string{p.tok.Lit}
		p.next()
		for p.is(token.PERIOD) {
			p.next()
			path = append(path, p.expectIdent())
		}
		if p.is(token.LPAREN) {
			p.next()
			v := &ast.VariantPat{At: pos, Path: path}
			for !p.is(token.RPAREN) && !p.is(token.EOF) {
				v.Args = append(v.Args, p.parsePattern())
				if !p.more() {
					break
				}
			}
			v.End = p.expect(token.RPAREN)
			return v
		}
		if p.is(token.LBRACE) {
			// Name{ field, other: pattern }: a struct taken apart.
			p.next()
			sp := &ast.StructPat{At: pos, Path: path}
			p.skipNewlines()
			for !p.is(token.RBRACE) && !p.is(token.EOF) {
				f := &ast.FieldPat{At: p.tok.Pos}
				f.Name = p.expectIdent()
				if p.got(token.COLON) {
					f.Pat = p.parsePattern()
				} else {
					f.Pat = &ast.BindPat{At: f.At, Name: f.Name}
				}
				sp.Fields = append(sp.Fields, f)
				if !p.got(token.COMMA) {
					p.skipNewlines()
					break
				}
				p.skipNewlines()
			}
			sp.End = p.expect(token.RBRACE)
			return sp
		}
		if len(path) > 1 {
			return &ast.VariantPat{At: pos, Path: path}
		}
		if p.got(token.AT) {
			// name @ pattern: the alternatives to its right are all of
			// the pattern, since none of them can bind the name itself.
			return &ast.AtPat{Bind: &ast.BindPat{At: pos, Name: path[0]}, Pat: p.parsePattern()}
		}
		return &ast.BindPat{At: pos, Name: path[0]}
	case token.LPAREN:
		p.next()
		t := &ast.TuplePat{At: pos}
		for !p.is(token.RPAREN) && !p.is(token.EOF) {
			t.Elems = append(t.Elems, p.parsePattern())
			if !p.more() {
				break
			}
		}
		t.End = p.expect(token.RPAREN)
		return t
	case token.SUB, token.INT, token.FLOAT, token.STRING, token.RAWSTRING, token.RUNE, token.TRUE, token.FALSE:
		lo := p.parseLitPat()
		if p.is(token.DOTDOT) || p.is(token.DOTDOTEQ) {
			inclusive := p.is(token.DOTDOTEQ)
			p.next()
			return &ast.RangePat{At: pos, Lo: lo, Hi: p.parseLitPat(), Inclusive: inclusive}
		}
		return lo
	}
	p.errorExpected("pattern")
	panic(bailout{})
}

func (p *Parser) parseLitPat() *ast.LitPat {
	lp := &ast.LitPat{At: p.tok.Pos}
	if p.got(token.SUB) {
		lp.Neg = true
	}
	switch p.tok.Kind {
	case token.INT, token.FLOAT, token.STRING, token.RAWSTRING, token.RUNE:
		lp.Lit = &ast.BasicLit{At: p.tok.Pos, Kind: p.tok.Kind, Lit: p.tok.Lit}
	case token.TRUE, token.FALSE:
		lp.Lit = &ast.BasicLit{At: p.tok.Pos, Kind: p.tok.Kind, Lit: p.tok.Kind.String()}
	default:
		p.errorExpected("literal in pattern")
		panic(bailout{})
	}
	p.next()
	return lp
}

// parseAsm parses `asm { ARCH { LINE... } ... }` (docs/asm.md). A line
// is a template string, an operand, a clobber list or the options; the
// checker says which may stand where.
func (p *Parser) parseAsm() *ast.AsmStmt {
	s := &ast.AsmStmt{At: p.expect(token.ASM)}
	p.expect(token.LBRACE)
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		b := &ast.AsmBlock{At: p.tok.Pos}
		// 386 is a number, and the name of a block as of a file suffix.
		if !p.is(token.IDENT) && !(p.is(token.INT) && p.tok.Lit == "386") {
			p.errorExpected("an architecture, amd64, arm64, riscv64, 386, arm or riscv32")
			panic(bailout{})
		}
		b.Arch = p.tok.Lit
		p.next()
		p.expect(token.LBRACE)
		p.skipNewlines()
		for !p.is(token.RBRACE) && !p.is(token.EOF) {
			b.Items = append(b.Items, p.parseAsmItem())
			p.endStmt()
			p.skipNewlines()
		}
		b.End = p.expect(token.RBRACE)
		s.Blocks = append(s.Blocks, b)
		p.endStmt()
		p.skipNewlines()
	}
	s.End = p.tok.Pos
	p.expect(token.RBRACE)
	return s
}

func (p *Parser) parseAsmItem() *ast.AsmItem {
	it := &ast.AsmItem{At: p.tok.Pos}
	if p.is(token.STRING) {
		it.Kind = ast.AsmTemplate
		it.Text = &ast.BasicLit{At: p.tok.Pos, Kind: token.STRING, Lit: p.tok.Lit}
		p.next()
		return it
	}
	if !p.is(token.IDENT) && !p.is(token.IN) {
		p.errorExpected("a template string, an operand, clobber(...) or options(...)")
		panic(bailout{})
	}
	switch {
	case p.isWord("clobber") && p.peek(1).Kind == token.LPAREN:
		it.Kind = ast.AsmClobber
		p.next()
		p.next()
		p.skipNewlines()
		for !p.is(token.RPAREN) {
			if !p.is(token.STRING) {
				p.errorExpected("a register, as a string")
				panic(bailout{})
			}
			it.Regs = append(it.Regs, &ast.BasicLit{At: p.tok.Pos, Kind: token.STRING, Lit: p.tok.Lit})
			p.next()
			if !p.more() {
				break
			}
		}
		p.expect(token.RPAREN)
		return it
	case p.isWord("options") && p.peek(1).Kind == token.LPAREN:
		it.Kind = ast.AsmOptions
		p.next()
		p.next()
		p.skipNewlines()
		for !p.is(token.RPAREN) {
			if !p.is(token.IDENT) {
				p.errorExpected("an option")
				panic(bailout{})
			}
			it.Opts = append(it.Opts, &ast.AsmWord{At: p.tok.Pos, Name: p.tok.Lit})
			p.next()
			if !p.more() {
				break
			}
		}
		p.expect(token.RPAREN)
		return it
	}
	it.Kind = ast.AsmOperand
	if p.peek(1).Kind == token.ASSIGN {
		it.Name, it.NameAt = p.tok.Lit, p.tok.Pos
		p.next()
		p.next()
		if !p.is(token.IDENT) && !p.is(token.IN) && !p.is(token.CONST) {
			p.errorExpected("in, out, lateout or inout, or sym or const")
			panic(bailout{})
		}
	}
	// in and const are keywords, and an operand's kind here.
	it.Dir = p.tok.Lit
	switch {
	case p.is(token.IN):
		it.Dir = "in"
	case p.is(token.CONST):
		it.Dir = "const"
	}
	p.next()
	p.expect(token.LPAREN)
	if it.Dir == "sym" || it.Dir == "const" {
		// name = sym(f), name = const(e): what a function written in
		// assembly names in its template, neither in a register.
		it.X = p.parseExpr()
		p.expect(token.RPAREN)
		return it
	}
	switch {
	case p.is(token.STRING):
		it.Reg = &ast.BasicLit{At: p.tok.Pos, Kind: token.STRING, Lit: p.tok.Lit}
	case p.is(token.IDENT):
		it.Class = &ast.AsmWord{At: p.tok.Pos, Name: p.tok.Lit}
	default:
		p.errorExpected("a register class or a register")
		panic(bailout{})
	}
	p.next()
	p.expect(token.RPAREN)
	it.X = p.parseExpr()
	if p.got(token.FATARROW) {
		it.Out = p.parseExpr()
	}
	return it
}

// startsOperand reports whether a token of kind k begins an operand: a
// name, a literal, an opening bracket or a prefix operator. The hints
// for another language's words (and, not) read their word as one only
// when an operand follows.
func startsOperand(k token.Kind) bool {
	switch k {
	case token.IDENT, token.INT, token.FLOAT, token.STRING, token.RAWSTRING, token.RUNE, token.FSTRING,
		token.TRUE, token.FALSE, token.LPAREN, token.LBRACK, token.NOT, token.SUB:
		return true
	}
	return false
}

// weakType reads weak T and weak mut T, the non-owning handle #608 step
// 12 removed, as the handle each becomes, ref T and shared T, refusing
// it with the fix that writes so. weak[T] stays a name's instance, and
// x as weak * 2 a product (weakNameNext).
func (p *Parser) weakType(pos token.Pos) ast.Type {
	p.next()
	mut := p.got(token.MUT)
	end := p.tok.Pos.Offset
	if mut {
		p.fixf(pos, "Write shared", pos.Offset, end, "shared ", "weak handles are removed: write shared T for weak mut T, which keeps its object alive; a cycle it closes is freed by the cycle collector, at its threshold, at runtime.collect_cycles() or when the task ends, and a drop in it runs then (#608 step 12)")
	} else {
		p.fixf(pos, "Write ref", pos.Offset, end, "ref ", "weak handles are removed: write ref T for weak T, which keeps its object alive; a cycle it closes is freed by the cycle collector, at its threshold, at runtime.collect_cycles() or when the task ends, and a drop in it runs then (#608 step 12)")
	}
	return &ast.RefType{At: pos, Mut: mut, Shared: mut, Elem: p.parseTypeOperand()}
}

// weakOperand reports whether the token t after the name weak begins
// the operand of a weak x that #608 step 12 removed: what startsOperand
// says, but for (, [, - and !, after which weak is a name called,
// indexed or subtracted from, and for the word and, Python's &&, which
// parseBinary refuses with its fix (values' review).
func weakOperand(t token.Token) bool {
	if t.Kind == token.IDENT && t.Lit == "and" {
		return false
	}
	switch t.Kind {
	case token.LPAREN, token.LBRACK, token.SUB, token.NOT:
		return false
	case token.SHARED, token.REF:
		return true
	}
	return startsOperand(t.Kind)
}

// weakExpr reads weak x, which #608 step 12 removed, as x, refusing it
// with the fix that writes x.copy(): a second handle on x's object, as
// weak x was, so that a ref T used again after is not moved, and a
// shared T is copied as it would be anyway. x is put in parentheses
// first where it is no primary expression; where its end is not known,
// the fix takes weak away alone.
func (p *Parser) weakExpr(pos token.Pos) ast.Expr {
	p.next()
	start := p.tok.Pos.Offset
	x := p.parseUnary()
	edits := []token.Edit{{Off: pos.Offset, End: start, New: ""}}
	if end, ok := p.prevEnd(); ok {
		if primaryExpr(x) {
			edits = append(edits, token.Edit{Off: end, End: end, New: ".copy()"})
		} else {
			edits[0].New = "("
			edits = append(edits, token.Edit{Off: end, End: end, New: ").copy()"})
		}
	}
	p.fixEdits(pos, "Use the handle", edits, "weak is removed: use the handle itself, which keeps its object alive: x.copy() is a second handle on it, as weak x was (#608 step 12)")
	return x
}

// prevEnd is the offset just after the token before the current one,
// where it is a name, a ) or a ]: the end of what was just read.
func (p *Parser) prevEnd() (int, bool) {
	t := p.prevTok
	switch t.Kind {
	case token.IDENT:
		return t.Pos.Offset + len(t.Lit), t.Lit != ""
	case token.RPAREN, token.RBRACK:
		return t.Pos.Offset + 1, true
	}
	return 0, false
}

// primaryExpr says whether x binds tighter than a selector after it, so
// that x.copy() copies x: an operator, a prefix one among them, or a
// conversion written x as T needs parentheses first.
func primaryExpr(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.ParenExpr:
		return true
	case *ast.CallExpr:
		return !x.As
	}
	return false
}

// weakNameNext reports whether a token of kind k after a name weak in a
// type keeps it a name: [ opens its instance's arguments, and * or **
// after x as weak multiplies; a weak raw pointer, weak *T, was never a
// handle (syntax's review).
func weakNameNext(k token.Kind) bool {
	return k == token.LBRACK || k == token.MUL || k == token.POW
}
