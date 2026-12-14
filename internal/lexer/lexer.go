// Package lexer turns deox source into tokens.
//
// Newline handling follows Go: a NEWLINE token is emitted at the end of a
// line when the last token on that line could end a statement (an
// identifier, a literal, return/break/continue/nil/true/false, a closing
// bracket, or ?) and the next line does not begin with a selector's dot,
// which continues the expression. Every other line break is whitespace.
package lexer

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/poolpOrg/deox/internal/token"
)

// Error is a lexical error with a position.
type Error struct {
	Pos token.Pos
	Msg string
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Pos, e.Msg) }

// Lexer holds scanning state.
// Comment is a comment the lexer skipped, kept for the formatter: Text
// is the source text including its delimiters.
type Comment struct {
	Pos   token.Pos
	Text  string
	Block bool
}

type Lexer struct {
	src  []byte
	off  int // current byte offset
	line int
	col  int
	last token.Kind // last emitted token kind, for newline insertion
	// recent are the last four tokens emitted, the latest last: a
	// string after X.command( may be a command literal.
	recent [4]token.Token
	errors []*Error
	// Comments collects every comment in source order.
	Comments []Comment
	base     int // offset of src[0] in the enclosing file
}

// New returns a lexer over src.
func New(src []byte) *Lexer {
	return &Lexer{src: src, line: 1, col: 1, last: token.NEWLINE}
}

// NewAt returns a lexer over src whose positions start at base, for text
// embedded in a larger file such as an f-string interpolation.
func NewAt(src []byte, base token.Pos) *Lexer {
	l := New(src)
	l.line, l.col = base.Line, base.Col
	l.base = base.Offset
	return l
}

// Errors returns the errors encountered so far.
func (l *Lexer) Errors() []*Error { return l.errors }

// Text is the source from byte offset from to to, without the blanks
// around it, for a message that quotes what was written.
func (l *Lexer) Text(from, to int) string {
	from, to = from-l.base, to-l.base
	if from < 0 || to > len(l.src) || from > to {
		return ""
	}
	return strings.TrimSpace(string(l.src[from:to]))
}

func (l *Lexer) errorf(pos token.Pos, format string, args ...any) {
	l.errors = append(l.errors, &Error{Pos: pos, Msg: fmt.Sprintf(format, args...)})
}

func (l *Lexer) pos() token.Pos { return token.Pos{Line: l.line, Col: l.col, Offset: l.off + l.base} }

func (l *Lexer) peekByte(n int) byte {
	if l.off+n < len(l.src) {
		return l.src[l.off+n]
	}
	return 0
}

func (l *Lexer) advance(n int) {
	for i := 0; i < n && l.off < len(l.src); i++ {
		if l.src[l.off] == '\n' {
			l.line++
			l.col = 1
		} else {
			l.col++
		}
		l.off++
	}
}

func (l *Lexer) emit(kind token.Kind, lit string, pos token.Pos) token.Token {
	l.last = kind
	t := token.Token{Kind: kind, Lit: lit, Pos: pos}
	copy(l.recent[:], l.recent[1:])
	l.recent[3] = t
	return t
}

// afterCommand reports whether the tokens before a string are
// X.command(, where a string closed directly by ) is a command literal
// (docs/commands.md).
func (l *Lexer) afterCommand() bool {
	r := l.recent
	return r[0].Kind == token.IDENT && r[1].Kind == token.PERIOD && r[2].Kind == token.IDENT && r[2].Lit == "command" && r[3].Kind == token.LPAREN
}

// tryCmdString scans the string at pos as a command literal's body.
// It is one only when it reads without an error and its closing quote
// is followed directly by ): otherwise nothing is consumed and ok is
// false, and the string is an ordinary one, as in
// process.command("ls", args) or a method of that name on any other
// value. The checker reads the body back as a plain string when X
// turns out not to be os/process.
func (l *Lexer) tryCmdString(pos token.Pos) (token.Token, bool) {
	off, line, col, src, nerr, last, recent := l.off, l.line, l.col, l.src, len(l.errors), l.last, l.recent
	t := l.scanCmdString(pos)
	if len(l.errors) == nerr && l.peekByte(0) == ')' {
		return t, true
	}
	l.off, l.line, l.col, l.src, l.errors, l.last, l.recent = off, line, col, src, l.errors[:nerr], last, recent
	return token.Token{}, false
}

// needsNewline reports whether a line break after the last token is a
// statement terminator. A `!` ends a type, `T!`, where a line may end:
// as an operator it is a prefix one, which a line does not end on.
func (l *Lexer) needsNewline() bool {
	switch l.last {
	case token.IDENT, token.INT, token.FLOAT, token.STRING, token.RAWSTRING,
		token.FSTRING, token.CMDSTRING, token.RUNE, token.RETURN, token.BREAK, token.CONTINUE,
		token.NIL, token.TRUE, token.FALSE, token.RPAREN, token.RBRACK,
		token.RBRACE, token.QUESTION, token.NOT:
		return true
	}
	return false
}

// continuesWithDot reports whether the next line that holds code
// begins with a selector's dot, which continues the expression before
// the line break: `users\n    .filter(f)` is one expression. Blank
// lines between are passed over, a comment is not: the formatter keeps
// a comment beside a statement, not inside one. `..` and `..=` are not
// a selector and do not continue.
func (l *Lexer) continuesWithDot() bool {
	i := l.off
	for i < len(l.src) {
		switch c := l.src[i]; {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '.':
			return i+1 >= len(l.src) || l.src[i+1] != '.'
		default:
			return false
		}
	}
	return false
}

// Next returns the next token. At end of input it returns EOF forever,
// preceded by a NEWLINE if one is pending.
func (l *Lexer) Next() token.Token {
	for {
		// Skip horizontal whitespace.
		for l.off < len(l.src) {
			c := l.src[l.off]
			if c == ' ' || c == '\t' || c == '\r' {
				l.advance(1)
				continue
			}
			break
		}
		if l.off >= len(l.src) {
			if l.needsNewline() {
				return l.emit(token.NEWLINE, "", l.pos())
			}
			return l.emit(token.EOF, "", l.pos())
		}
		pos := l.pos()
		c := l.src[l.off]

		if c == '\n' {
			l.advance(1)
			if l.needsNewline() && !l.continuesWithDot() {
				return l.emit(token.NEWLINE, "", pos)
			}
			continue
		}

		// Comments. The first line of a file may be the #! line of a
		// script, which is one.
		if c == '/' && l.peekByte(1) == '/' || c == '#' && l.off == 0 && l.base == 0 && l.peekByte(1) == '!' {
			start := l.off
			for l.off < len(l.src) && l.src[l.off] != '\n' {
				l.advance(1)
			}
			l.Comments = append(l.Comments, Comment{Pos: pos, Text: strings.TrimRight(string(l.src[start:l.off]), " \t\r")})
			continue
		}
		if c == '/' && l.peekByte(1) == '*' {
			start := l.off
			l.advance(2)
			sawNewline := false
			for {
				if l.off >= len(l.src) {
					l.errorf(pos, "unterminated block comment")
					break
				}
				if l.src[l.off] == '*' && l.peekByte(1) == '/' {
					l.advance(2)
					break
				}
				if l.src[l.off] == '\n' {
					sawNewline = true
				}
				l.advance(1)
			}
			l.Comments = append(l.Comments, Comment{Pos: pos, Text: string(l.src[start:l.off]), Block: true})
			if sawNewline && l.needsNewline() && !l.continuesWithDot() {
				return l.emit(token.NEWLINE, "", pos)
			}
			continue
		}

		// f-strings and raw strings.
		if (c == 'f' || c == 'r') && l.peekByte(1) == '"' {
			l.advance(1)
			if c == 'f' {
				return l.scanFString(pos)
			}
			return l.scanRawString(pos)
		}
		// The command literal's old spelling, cmd"...": read as one,
		// so that what follows parses, and refused with the new one.
		if c == 'c' && l.peekByte(1) == 'm' && l.peekByte(2) == 'd' && l.peekByte(3) == '"' && (l.off == 0 || !isIdentByte(l.src[l.off-1])) {
			l.errorf(pos, "a command literal is written process.command(\"...\"), with os/process imported; cmd\"...\" is its old spelling")
			l.advance(3)
			return l.scanCmdString(l.pos())
		}

		switch {
		case isLetter(c):
			// A byte above ASCII starts a name only when its character
			// is a letter: scanIdent would read nothing of any other,
			// and the same empty name would be returned forever.
			if c >= utf8.RuneSelf {
				if r, _ := utf8.DecodeRune(l.src[l.off:]); !unicode.IsLetter(r) {
					return l.scanOperator(pos)
				}
			}
			return l.scanIdent(pos)
		case isDigit(c):
			return l.scanNumber(pos)
		case c == '"':
			if l.afterCommand() {
				if t, ok := l.tryCmdString(pos); ok {
					return t
				}
			}
			return l.scanString(pos)
		case c == '\'':
			return l.scanRune(pos)
		}

		return l.scanOperator(pos)
	}
}

func isLetter(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= utf8.RuneSelf
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func (l *Lexer) scanIdent(pos token.Pos) token.Token {
	start := l.off
	for l.off < len(l.src) {
		c := l.src[l.off]
		if isLetter(c) || isDigit(c) {
			if c >= utf8.RuneSelf {
				r, size := utf8.DecodeRune(l.src[l.off:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					break
				}
				l.advance(size)
				continue
			}
			l.advance(1)
			continue
		}
		break
	}
	lit := string(l.src[start:l.off])
	kind := token.Lookup(lit)
	if kind != token.IDENT {
		return l.emit(kind, "", pos)
	}
	return l.emit(token.IDENT, lit, pos)
}

func (l *Lexer) scanNumber(pos token.Pos) token.Token {
	start := l.off
	isFloat := false
	digits := func(valid func(byte) bool) {
		for l.off < len(l.src) && (valid(l.src[l.off]) || l.src[l.off] == '_') {
			l.advance(1)
		}
	}
	if l.src[l.off] == '0' && l.off+1 < len(l.src) {
		switch l.src[l.off+1] {
		case 'x', 'X':
			l.advance(2)
			digits(func(c byte) bool {
				return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
			})
			return l.emit(token.INT, string(l.src[start:l.off]), pos)
		case 'o', 'O':
			l.advance(2)
			digits(func(c byte) bool { return c >= '0' && c <= '7' })
			return l.emit(token.INT, string(l.src[start:l.off]), pos)
		case 'b', 'B':
			l.advance(2)
			digits(func(c byte) bool { return c == '0' || c == '1' })
			return l.emit(token.INT, string(l.src[start:l.off]), pos)
		}
	}
	digits(isDigit)
	// A '.' followed by a digit is a fraction; ".." is a range.
	if l.off < len(l.src) && l.src[l.off] == '.' && isDigit(l.peekByte(1)) {
		isFloat = true
		l.advance(1)
		digits(isDigit)
	}
	if l.off < len(l.src) && (l.src[l.off] == 'e' || l.src[l.off] == 'E') {
		next := l.peekByte(1)
		if isDigit(next) || ((next == '+' || next == '-') && isDigit(l.peekByte(2))) {
			isFloat = true
			l.advance(1)
			if l.src[l.off] == '+' || l.src[l.off] == '-' {
				l.advance(1)
			}
			digits(isDigit)
		}
	}
	lit := string(l.src[start:l.off])
	if isFloat {
		return l.emit(token.FLOAT, lit, pos)
	}
	return l.emit(token.INT, lit, pos)
}

// scanEscape consumes an escape sequence after a backslash and reports
// whether it was valid.
func (l *Lexer) scanEscape(pos token.Pos, quote byte) {
	l.advance(1) // backslash
	if l.off >= len(l.src) {
		l.errorf(pos, "unterminated escape sequence")
		return
	}
	c := l.src[l.off]
	switch c {
	case 'n', 't', 'r', '\\', '0', quote:
		l.advance(1)
	case 'x':
		l.advance(1)
		for i := 0; i < 2; i++ {
			if l.off < len(l.src) && isHex(l.src[l.off]) {
				l.advance(1)
			} else {
				l.errorf(pos, "invalid \\x escape")
				return
			}
		}
	case 'u':
		l.advance(1)
		if l.peekByte(0) != '{' {
			l.errorf(pos, "invalid \\u escape: expected '{'")
			return
		}
		l.advance(1)
		n := 0
		for l.off < len(l.src) && isHex(l.src[l.off]) {
			l.advance(1)
			n++
		}
		if n == 0 || n > 6 || l.peekByte(0) != '}' {
			l.errorf(pos, "invalid \\u escape")
			return
		}
		l.advance(1)
	default:
		l.errorf(pos, "unknown escape sequence \\%c", c)
		l.advance(1)
	}
}

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func (l *Lexer) scanString(pos token.Pos) token.Token {
	l.advance(1) // opening quote
	start := l.off
	for {
		if l.off >= len(l.src) || l.src[l.off] == '\n' {
			l.errorf(pos, "unterminated string literal")
			return l.emit(token.STRING, string(l.src[start:l.off]), pos)
		}
		c := l.src[l.off]
		if c == '"' {
			lit := string(l.src[start:l.off])
			l.advance(1)
			return l.emit(token.STRING, lit, pos)
		}
		if c == '\\' {
			l.scanEscape(pos, '"')
			continue
		}
		l.advance(1)
	}
}

func (l *Lexer) scanRawString(pos token.Pos) token.Token {
	l.advance(1) // opening quote
	start := l.off
	for {
		if l.off >= len(l.src) {
			l.errorf(pos, "unterminated raw string literal")
			return l.emit(token.RAWSTRING, string(l.src[start:l.off]), pos)
		}
		if l.src[l.off] == '"' {
			lit := string(l.src[start:l.off])
			l.advance(1)
			return l.emit(token.RAWSTRING, lit, pos)
		}
		l.advance(1)
	}
}

// scanFString scans an interpolated string. Braces may nest and may
// contain string literals; the literal text between the quotes is kept
// verbatim for the parser to split (SYNTAX.md §19).
func (l *Lexer) scanFString(pos token.Pos) token.Token {
	return l.scanInterpolated(pos, token.FSTRING)
}

// scanCmdString scans a command literal (docs/commands.md). It is an
// f-string's body, except that outside the braces a single-quoted
// part is text, braces included, in which \" is the quote and any other
// backslash is itself; and that \' is an apostrophe.
func (l *Lexer) scanCmdString(pos token.Pos) token.Token {
	return l.scanInterpolated(pos, token.CMDSTRING)
}

// PlainString reports whether body, between quotes, reads as an
// ordinary string literal whose text is body.
func PlainString(body string) bool {
	l := New([]byte("\"" + body + "\""))
	t, rest := l.Next(), l.Next()
	if rest.Kind == token.NEWLINE {
		rest = l.Next()
	}
	return len(l.errors) == 0 && t.Kind == token.STRING && t.Lit == body && rest.Kind == token.EOF
}

// CmdError is the first error in body read as a command literal's
// text, or "" when there is none.
func CmdError(body string) string {
	l := New([]byte("\"" + body + "\""))
	l.scanCmdString(l.pos())
	if len(l.errors) > 0 {
		return l.errors[0].Msg
	}
	return ""
}

func (l *Lexer) scanInterpolated(pos token.Pos, kind token.Kind) token.Token {
	l.advance(1) // opening quote
	start := l.off
	depth := 0
	quoted := false
	open, openLine, openCol := -1, 0, 0 // the brace that began the outer expression
	for {
		if l.off >= len(l.src) || (depth == 0 && l.src[l.off] == '\n') {
			if kind == token.FSTRING && open >= 0 {
				// Unterminated after an expression brace: a brace left
				// open, the string's quote read inside it.
				if t, ok := l.unclosedBrace(pos, start, open, openLine, openCol); ok {
					return t
				}
			}
			if kind == token.CMDSTRING {
				l.errorf(pos, "unterminated command literal")
			} else {
				l.errorf(pos, "unterminated f-string literal")
			}
			return l.emit(kind, string(l.src[start:l.off]), pos)
		}
		c := l.src[l.off]
		switch {
		case quoted && c == '\\' && l.peekByte(1) == '"':
			l.advance(2)
		case quoted && c == '\'':
			quoted = false
			l.advance(1)
		case quoted && c != '"':
			l.advance(1)
		case kind == token.CMDSTRING && depth == 0 && c == '\'':
			quoted = true
			l.advance(1)
		case kind == token.CMDSTRING && depth == 0 && c == '\\' && l.peekByte(1) == '\'':
			l.advance(2)
		case depth == 0 && c == '"':
			lit := string(l.src[start:l.off])
			l.advance(1)
			return l.emit(kind, lit, pos)
		case depth == 0 && c == '\\':
			l.scanEscape(pos, '"')
		case c == '{':
			if depth == 0 && l.peekByte(1) == '{' {
				l.advance(2)
				continue
			}
			if depth == 0 {
				open, openLine, openCol = l.off, l.line, l.col
			}
			depth++
			l.advance(1)
		case c == '}':
			if depth == 0 {
				if l.peekByte(1) == '}' {
					l.advance(2)
					continue
				}
				what := "f-string"
				if kind == token.CMDSTRING {
					what = "command literal"
				}
				l.errorf(pos, "unmatched '}' in %s; write '}}' for a literal brace", what)
				l.advance(1)
				continue
			}
			depth--
			l.advance(1)
		case depth > 0 && (c == '"' || c == '\''):
			// A string or a rune literal inside an interpolation, with
			// its own escapes: a quote, a brace or a colon in it is
			// text. A raw string has no escapes.
			raw := c == '"' && l.off > start && l.src[l.off-1] == 'r' && (l.off-1 == start || !isIdentByte(l.src[l.off-2]))
			l.advance(1)
			for l.off < len(l.src) && l.src[l.off] != c && l.src[l.off] != '\n' {
				if l.src[l.off] == '\\' && !raw {
					l.advance(1)
				}
				l.advance(1)
			}
			l.advance(1)
		case depth > 0 && c == '\\' && l.peekByte(1) == '"':
			// f"{f(\"a\")}": the quotes of a string inside the braces
			// are not escaped. Said once, and read as the quote so
			// that the rest of the line is not an error too.
			l.errorf(l.pos(), "inside the braces of an f-string a string is written with plain quotes, without backslashes: write {f(\"a\")}, not {f(\\\"a\\\")}")
			l.src = append(l.src[:l.off:l.off], l.src[l.off+1:]...)
			l.advance(1) // the opening quote
			for l.off < len(l.src) && l.src[l.off] != '\n' && l.src[l.off] != '"' {
				if l.src[l.off] == '\\' && l.peekByte(1) == '"' {
					// The closing quote, escaped like the opening one.
					l.src = append(l.src[:l.off:l.off], l.src[l.off+1:]...)
					break
				}
				l.advance(1)
			}
			l.advance(1)
		default:
			l.advance(1)
		}
	}
}

// unclosedBrace reads f"value {x" as the f-string it was meant to be:
// an expression brace not closed by the end of its line, with the
// string's closing quote after it on that line. The brace is reported,
// once, and the literal ends at that quote, the brace written as text,
// so that what follows the string is read as it stands. ok is false
// when there is no such quote; the literal is then unterminated.
func (l *Lexer) unclosedBrace(pos token.Pos, start, open, openLine, openCol int) (token.Token, bool) {
	end := bytes.IndexByte(l.src[open:], '\n')
	if end < 0 {
		end = len(l.src)
	} else {
		end += open
	}
	q := bytes.LastIndexByte(l.src[open:end], '"')
	if q < 0 {
		return token.Token{}, false
	}
	q += open
	l.errorf(token.Pos{Line: openLine, Col: openCol, Offset: open + l.base}, "this { is not closed on its line: close the expression, {x}, or write {{ for a brace")
	lit := string(l.src[start:open]) + "{" + string(l.src[open:q])
	l.off = q + 1
	l.line = openLine
	l.col = openCol + q + 1 - open // columns count bytes, as advance does
	return l.emit(token.FSTRING, lit, pos), true
}

func (l *Lexer) scanRune(pos token.Pos) token.Token {
	l.advance(1) // opening quote
	start := l.off
	if l.off < len(l.src) && l.src[l.off] == '\\' {
		l.scanEscape(pos, '\'')
	} else if l.off < len(l.src) {
		_, size := utf8.DecodeRune(l.src[l.off:])
		l.advance(size)
	}
	lit := string(l.src[start:l.off])
	if l.peekByte(0) != '\'' {
		// 'hello': a string in another language's quotes, closed on
		// its line. Reported once, and read as the string.
		end := bytes.IndexByte(l.src[l.off:], '\n')
		if end < 0 {
			end = len(l.src) - l.off
		}
		if q := bytes.IndexByte(l.src[l.off:l.off+end], '\''); q >= 0 {
			body := string(l.src[start : l.off+q])
			l.errorf(pos, "a string is written in double quotes, \"%s\"; '...' holds one rune", body)
			l.advance(q + 1)
			return l.emit(token.STRING, body, pos)
		}
		l.errorf(pos, "unterminated rune literal")
		return l.emit(token.RUNE, lit, pos)
	}
	l.advance(1)
	return l.emit(token.RUNE, lit, pos)
}

func (l *Lexer) scanOperator(pos token.Pos) token.Token {
	c := l.src[l.off]
	n1, n2 := l.peekByte(1), l.peekByte(2)
	three := func(k token.Kind) token.Token { l.advance(3); return l.emit(k, "", pos) }
	two := func(k token.Kind) token.Token { l.advance(2); return l.emit(k, "", pos) }
	one := func(k token.Kind) token.Token { l.advance(1); return l.emit(k, "", pos) }

	switch c {
	case '+':
		if n1 == '=' {
			return two(token.ADD_ASSIGN)
		}
		return one(token.ADD)
	case '-':
		if n1 == '>' {
			return two(token.ARROW)
		}
		if n1 == '=' {
			return two(token.SUB_ASSIGN)
		}
		return one(token.SUB)
	case '*':
		if n1 == '=' {
			return two(token.MUL_ASSIGN)
		}
		if n1 == '*' {
			// The power. Where two stars are two pointers or two
			// dereferences, the parser splits it (Parser.splitPow).
			return two(token.POW)
		}
		return one(token.MUL)
	case '/':
		if n1 == '=' {
			return two(token.QUO_ASSIGN)
		}
		return one(token.QUO)
	case '%':
		if n1 == '=' {
			return two(token.REM_ASSIGN)
		}
		return one(token.REM)
	case '<':
		if n1 == '<' && n2 == '=' {
			return three(token.SHL_ASSIGN)
		}
		if n1 == '<' {
			return two(token.SHL)
		}
		if n1 == '=' {
			return two(token.LEQ)
		}
		if n1 == '-' {
			return two(token.LARROW)
		}
		return one(token.LSS)
	case '>':
		if n1 == '>' && n2 == '=' {
			return three(token.SHR_ASSIGN)
		}
		if n1 == '>' {
			return two(token.SHR)
		}
		if n1 == '=' {
			return two(token.GEQ)
		}
		return one(token.GTR)
	case '&':
		if n1 == '&' {
			return two(token.LAND)
		}
		if n1 == '=' {
			return two(token.AND_ASSIGN)
		}
		return one(token.AND)
	case '|':
		if n1 == '|' {
			return two(token.LOR)
		}
		if n1 == '=' {
			return two(token.OR_ASSIGN)
		}
		return one(token.OR)
	case '^':
		if n1 == '=' {
			return two(token.XOR_ASSIGN)
		}
		return one(token.XOR)
	case '~':
		return one(token.TILDE)
	case '!':
		if n1 == '=' {
			return two(token.NEQ)
		}
		return one(token.NOT)
	case '=':
		if n1 == '=' {
			return two(token.EQL)
		}
		if n1 == '>' {
			return two(token.FATARROW)
		}
		return one(token.ASSIGN)
	case ':':
		if n1 == '=' {
			return two(token.DEFINE)
		}
		return one(token.COLON)
	case '(':
		return one(token.LPAREN)
	case ')':
		return one(token.RPAREN)
	case '[':
		return one(token.LBRACK)
	case ']':
		return one(token.RBRACK)
	case '{':
		return one(token.LBRACE)
	case '}':
		return one(token.RBRACE)
	case ',':
		return one(token.COMMA)
	case '.':
		if n1 == '.' && n2 == '.' {
			return three(token.ELLIPSIS)
		}
		if n1 == '.' && n2 == '=' {
			return three(token.DOTDOTEQ)
		}
		if n1 == '.' {
			return two(token.DOTDOT)
		}
		return one(token.PERIOD)
	case ';':
		return one(token.SEMI)
	case '?':
		return one(token.QUESTION)
	case '@':
		return one(token.AT)
	}
	r, size := utf8.DecodeRune(l.src[l.off:])
	l.errorf(pos, "unexpected character %q", r)
	l.advance(size)
	return l.emit(token.ILLEGAL, string(r), pos)
}

// All lexes the whole input and returns every token up to and including EOF.
func All(src []byte) ([]token.Token, []*Error) {
	l := New(src)
	var toks []token.Token
	for {
		t := l.Next()
		toks = append(toks, t)
		if t.Kind == token.EOF {
			return toks, l.errors
		}
	}
}

// isIdentByte reports whether c may be part of an identifier.
func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// Unescape is the text a string literal's escapes stand for, from the
// literal as the lexer keeps it, between its quotes.
func Unescape(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			sb.WriteByte(c)
			continue
		}
		i++
		switch s[i] {
		case 'n':
			sb.WriteByte('\n')
		case 't':
			sb.WriteByte('\t')
		case 'r':
			sb.WriteByte('\r')
		case '0':
			sb.WriteByte(0)
		case '\\':
			sb.WriteByte('\\')
		case '"':
			sb.WriteByte('"')
		case '\'':
			sb.WriteByte('\'')
		case 'x':
			if i+2 < len(s) {
				v, _ := strconv.ParseUint(s[i+1:i+3], 16, 8)
				sb.WriteByte(byte(v))
				i += 2
			}
		case 'u':
			end := strings.IndexByte(s[i:], '}')
			if end > 0 {
				v, _ := strconv.ParseUint(s[i+2:i+end], 16, 32)
				sb.WriteRune(rune(v))
				i += end
			}
		default:
			sb.WriteByte(s[i])
		}
	}
	return sb.String()
}
