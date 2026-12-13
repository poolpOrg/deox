package lexer

import (
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/token"
)

func kinds(t *testing.T, src string) []token.Kind {
	t.Helper()
	toks, errs := All([]byte(src))
	for _, e := range errs {
		t.Errorf("lex error: %v", e)
	}
	var ks []token.Kind
	for _, tk := range toks {
		ks = append(ks, tk.Kind)
	}
	return ks
}

func expect(t *testing.T, src string, want ...token.Kind) {
	t.Helper()
	got := kinds(t, src)
	want = append(want, token.EOF)
	if len(got) != len(want) {
		t.Fatalf("%q: got %v, want %v", src, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%q: token %d: got %v, want %v (all: %v)", src, i, got[i], want[i], got)
		}
	}
}

func TestOperators(t *testing.T) {
	expect(t, "a -> b", token.IDENT, token.ARROW, token.IDENT, token.NEWLINE)
	expect(t, "x => y", token.IDENT, token.FATARROW, token.IDENT, token.NEWLINE)
	expect(t, "ch <- v", token.IDENT, token.LARROW, token.IDENT, token.NEWLINE)
	expect(t, "0..n", token.INT, token.DOTDOT, token.IDENT, token.NEWLINE)
	expect(t, "0..=n", token.INT, token.DOTDOTEQ, token.IDENT, token.NEWLINE)
	expect(t, "a <<= 2", token.IDENT, token.SHL_ASSIGN, token.INT, token.NEWLINE)
	expect(t, "f(x)?", token.IDENT, token.LPAREN, token.IDENT, token.RPAREN, token.QUESTION, token.NEWLINE)
	expect(t, "x: int!\ny", token.IDENT, token.COLON, token.IDENT, token.NOT, token.NEWLINE, token.IDENT, token.NEWLINE)
	expect(t, "a.b", token.IDENT, token.PERIOD, token.IDENT, token.NEWLINE)
	expect(t, "1.5", token.FLOAT, token.NEWLINE)
	expect(t, "~x", token.TILDE, token.IDENT, token.NEWLINE)
	// ** is one token, the power; the parser splits it where it is two
	// pointers or two dereferences.
	expect(t, "a ** b", token.IDENT, token.POW, token.IDENT, token.NEWLINE)
	expect(t, "a**b", token.IDENT, token.POW, token.IDENT, token.NEWLINE)
	expect(t, "a * *p", token.IDENT, token.MUL, token.MUL, token.IDENT, token.NEWLINE)
	expect(t, "a ***p", token.IDENT, token.POW, token.MUL, token.IDENT, token.NEWLINE)
	expect(t, "a *= b", token.IDENT, token.MUL_ASSIGN, token.IDENT, token.NEWLINE)
}

func TestKeywords(t *testing.T) {
	expect(t, "fn own inout ref mut or", token.FN, token.OWN, token.IDENT, token.REF, token.MUT, token.ORKW)
	expect(t, "orange", token.IDENT, token.NEWLINE)
	// The words that open a declaration are identifiers to the lexer:
	// the parser takes them as keywords where a declaration begins.
	expect(t, "type struct enum interface import", token.IDENT, token.IDENT, token.IDENT, token.IDENT, token.IDENT, token.NEWLINE)
}

func TestNewlineInsertion(t *testing.T) {
	src := "let x = 1\nlet y = (\n  2\n)\n{\n}\n"
	expect(t, src,
		token.LET, token.IDENT, token.ASSIGN, token.INT, token.NEWLINE,
		token.LET, token.IDENT, token.ASSIGN, token.LPAREN, token.INT, token.NEWLINE, token.RPAREN, token.NEWLINE,
		token.LBRACE, token.RBRACE, token.NEWLINE,
	)
	// Trailing comma lets a call span lines.
	expect(t, "f(a,\n b)\n", token.IDENT, token.LPAREN, token.IDENT, token.COMMA, token.IDENT, token.RPAREN, token.NEWLINE)
	// Comments do not break newline insertion.
	expect(t, "x // comment\ny", token.IDENT, token.NEWLINE, token.IDENT, token.NEWLINE)
	expect(t, "x /* multi\nline */ y", token.IDENT, token.NEWLINE, token.IDENT, token.NEWLINE)
	expect(t, "x /* same */ y", token.IDENT, token.IDENT, token.NEWLINE)
}

func TestLineContinuation(t *testing.T) {
	// A line that begins with a selector's dot continues the one above,
	// blank lines between included.
	expect(t, "xs\n  .len()\n", token.IDENT, token.PERIOD, token.IDENT, token.LPAREN, token.RPAREN, token.NEWLINE)
	expect(t, "xs\n\n  .a\n  .b\n", token.IDENT, token.PERIOD, token.IDENT, token.PERIOD, token.IDENT, token.NEWLINE)
	// A comment between does not continue, and neither does a range.
	expect(t, "xs\n// c\n.a\n", token.IDENT, token.NEWLINE, token.PERIOD, token.IDENT, token.NEWLINE)
	expect(t, "xs\n..a\n", token.IDENT, token.NEWLINE, token.DOTDOT, token.IDENT, token.NEWLINE)
}

func TestScopeExitKeywords(t *testing.T) {
	expect(t, "onexit f()\nonerror g()\n",
		token.ONEXIT, token.IDENT, token.LPAREN, token.RPAREN, token.NEWLINE,
		token.ONERROR, token.IDENT, token.LPAREN, token.RPAREN, token.NEWLINE)
	// The old spellings are names now.
	expect(t, "defer", token.IDENT, token.NEWLINE)
}

func TestNumbers(t *testing.T) {
	toks, errs := All([]byte("42 0xff 0o755 0b1010 1_000 2.5e-3 1e9"))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	want := []string{"42", "0xff", "0o755", "0b1010", "1_000", "2.5e-3", "1e9"}
	for i, w := range want {
		if toks[i].Lit != w {
			t.Errorf("token %d: got %q want %q", i, toks[i].Lit, w)
		}
	}
	if toks[5].Kind != token.FLOAT || toks[6].Kind != token.FLOAT || toks[4].Kind != token.INT {
		t.Errorf("wrong kinds: %v", toks)
	}
}

func TestStrings(t *testing.T) {
	toks, errs := All([]byte(`"a\"b" r"raw\n" f"x={x} y={{lit}} s={f("q")}" 'a' '\n' '\u{1F600}'`))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if toks[0].Kind != token.STRING || toks[0].Lit != `a\"b` {
		t.Errorf("string: %v", toks[0])
	}
	if toks[1].Kind != token.RAWSTRING || toks[1].Lit != `raw\n` {
		t.Errorf("raw: %v", toks[1])
	}
	if toks[2].Kind != token.FSTRING || toks[2].Lit != `x={x} y={{lit}} s={f("q")}` {
		t.Errorf("fstring: %v", toks[2])
	}
	for i := 3; i <= 5; i++ {
		if toks[i].Kind != token.RUNE {
			t.Errorf("rune %d: %v", i, toks[i])
		}
	}
}

func TestErrors(t *testing.T) {
	_, errs := All([]byte("\"unterminated\nx"))
	if len(errs) == 0 || !strings.Contains(errs[0].Msg, "unterminated string") {
		t.Errorf("expected unterminated string error, got %v", errs)
	}
	_, errs = All([]byte("a $ b"))
	if len(errs) == 0 || !strings.Contains(errs[0].Msg, "unexpected character") {
		t.Errorf("expected unexpected character error, got %v", errs)
	}
}

// TestNonLetterAboveASCII checks that a character above ASCII that is
// not a letter is an error the lexer moves past: it once read it as a
// name of no characters, again and again, and never ended.
func TestNonLetterAboveASCII(t *testing.T) {
	for _, src := range []string{"let x = 𝄞", "𝄞", "a → b", "x\u00a0y", "é𝄞 + 1", "\xff\xfe"} {
		type result struct {
			toks []token.Token
			errs []*Error
		}
		done := make(chan result, 1)
		go func() {
			toks, errs := All([]byte(src))
			done <- result{toks, errs}
		}()
		select {
		case r := <-done:
			if r.toks[len(r.toks)-1].Kind != token.EOF {
				t.Errorf("%q: the last token is %v, want EOF", src, r.toks[len(r.toks)-1])
			}
			if len(r.errs) == 0 || !strings.Contains(r.errs[0].Msg, "unexpected character") {
				t.Errorf("%q: errors %v, want an unexpected character", src, r.errs)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%q: the lexer did not end", src)
		}
	}
	// A letter above ASCII still starts a name.
	toks, errs := All([]byte("été = 1"))
	if len(errs) != 0 || toks[0].Kind != token.IDENT || toks[0].Lit != "été" {
		t.Errorf("été: %v %v", toks, errs)
	}
}

// TestShebang checks that a #! first line is a comment, kept for the
// formatter, and that # anywhere else is still an error.
func TestShebang(t *testing.T) {
	l := New([]byte("#!/usr/bin/env deox\nlet x = 1\n"))
	var kinds []token.Kind
	for {
		tok := l.Next()
		if tok.Kind == token.EOF {
			break
		}
		kinds = append(kinds, tok.Kind)
	}
	if len(l.Errors()) != 0 || len(kinds) == 0 || kinds[0] != token.LET {
		t.Fatalf("tokens %v, errors %v", kinds, l.Errors())
	}
	if len(l.Comments) != 1 || l.Comments[0].Text != "#!/usr/bin/env deox" {
		t.Errorf("comments %+v", l.Comments)
	}
	l = New([]byte("let x = 1\n#!/usr/bin/env deox\n"))
	for tok := l.Next(); tok.Kind != token.EOF; tok = l.Next() {
	}
	if len(l.Errors()) == 0 {
		t.Error("#! after the first line was accepted")
	}
}
