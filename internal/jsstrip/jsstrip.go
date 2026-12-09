// Package jsstrip takes the comments out of JavaScript, and nothing
// else: what `deox web` and the playground serve of the standard
// library's JavaScript and the host (docs/web-page-size.md). No name is
// changed and no space is taken out of a line of code, so a stack trace
// of the page still reads as the source does, a line fewer for each
// line that was a comment. The source, comments and all, is the
// repository's, and `deox web -g` writes it as it is.
//
// It reads the source as JavaScript's lexer does as far as comments
// need: a string, a template (with the code in its ${ }), a regular
// expression's literal, and its class [...], hold no comment, and a /
// is a division or a literal by what comes before it: a literal after
// an operator, a keyword such as return, a }, or the ) of an if's, a
// while's, a for's or a with's condition; a division after a name, a
// number, a string, a template, a ], another ), or a postfix ++ or --.
// Where it reads a division, the rest of the line keeps its comments:
// had it guessed wrong, what looks like a comment could be a literal's
// text, so that guess keeps a comment and never cuts code. The other
// guess, a literal, is wrong where JavaScript divides after a word the
// list above holds used as a plain name (of, await or yield as a
// variable: `of / 2`), or after an object literal (`x = {a: 1} / 2`); a
// property's name, after . or ?., is a value whatever word it is
// (`m.return / 2`). No served file writes those, and
// TestStripServedFiles checks every file served against node's own
// tokenizer, so a file that trips either guess fails CI.
package jsstrip

import "strings"

// Strip returns src without its comments. A line that held only a
// comment goes, its line break with it; a comment at the end of a line
// of code goes with the spaces before it. A block comment over several
// lines leaves one line break, where the source had one, so that a
// statement it ended still ends there.
func Strip(src string) string {
	s := &stripper{src: src}
	s.run()
	return dropBlankComments(s.out.String(), s.emptied)
}

type stripper struct {
	src string
	i   int
	out strings.Builder
	// The braces of templates' ${ } open now, each the depth of plain
	// braces inside it: a } at depth 0 goes back into the template.
	tmpl []int
	// What the last token was, to tell a regular expression from a
	// division: a value (a name, a number, a string, a ) or a ]) is
	// followed by a division, anything else by a literal.
	lastValue bool
	lastWord  string
	// afterDot is set by a . : the word after it is a property's name,
	// a value whatever word it is (m.return / 2 divides).
	afterDot bool
	// keep is set by a / read as a division, until the line ends: the
	// rest of the line keeps its comments. Were the / a literal's, read
	// wrongly, what looks like a comment after it could be the
	// literal's own text; kept, a wrong guess costs bytes, never code.
	keep bool
	// For each ( open, whether a keyword whose condition it holds came
	// before it (if, while, for, with): after its ), a / begins a
	// literal, as in `if (x) /re/.test(s)`, and does not divide.
	parens []bool
	// The output lines that held a comment and nothing else once it is
	// gone, by their index.
	emptied map[int]bool
	line    int
}

// The words whose ( holds a condition, after whose ) a statement
// begins.
var condWords = map[string]bool{"if": true, "while": true, "for": true, "with": true}

// The words after which a / begins a literal, though they are names.
var beforeLiteral = map[string]bool{
	"return": true, "typeof": true, "instanceof": true, "in": true, "of": true,
	"new": true, "delete": true, "void": true, "throw": true, "case": true,
	"do": true, "else": true, "yield": true, "await": true,
}

func (s *stripper) emit(b string) {
	s.out.WriteString(b)
	s.line += strings.Count(b, "\n")
}

func (s *stripper) markEmptied() {
	if s.emptied == nil {
		s.emptied = map[int]bool{}
	}
	s.emptied[s.line] = true
}

func (s *stripper) run() {
	for s.i < len(s.src) {
		c := s.src[s.i]
		switch {
		case c == '/' && s.at("//"):
			end := strings.IndexByte(s.src[s.i:], '\n')
			if end < 0 {
				end = len(s.src) - s.i
			}
			if s.keep {
				s.emit(s.src[s.i : s.i+end])
			} else {
				s.markEmptied()
			}
			s.i += end
		case c == '/' && s.at("/*"):
			end := strings.Index(s.src[s.i+2:], "*/")
			if end < 0 {
				end = len(s.src) - s.i - 2
			}
			body := s.src[s.i : s.i+2+end]
			start := s.i
			s.i += 2 + end + 2
			if s.i > len(s.src) {
				s.i = len(s.src)
			}
			if s.keep {
				s.emit(s.src[start:s.i])
				if strings.Contains(body, "\n") {
					s.keep = false
				}
				continue
			}
			if strings.Contains(body, "\n") {
				s.markEmptied()
				s.emit("\n")
			} else {
				s.markEmptied()
				// A space only where the comment kept two tokens
				// apart that would otherwise be one, a/**/b.
				o := s.out.String()
				if len(o) > 0 && s.i < len(s.src) && !isSpace(o[len(o)-1]) && !isSpace(s.src[s.i]) {
					s.emit(" ")
				}
			}
		case c == '"' || c == '\'':
			s.quoted(c)
			s.setValue("")
		case c == '`':
			s.i++
			s.emit("`")
			s.template()
		case c == '/':
			if s.lastValue {
				s.emit("/")
				s.i++
				s.setOther()
				s.keep = true
			} else {
				s.regexp()
				s.setValue("")
			}
		case c == '{':
			if n := len(s.tmpl); n > 0 {
				s.tmpl[n-1]++
			}
			s.emit("{")
			s.i++
			s.setOther()
		case c == '}':
			if n := len(s.tmpl); n > 0 {
				if s.tmpl[n-1] == 0 {
					s.tmpl = s.tmpl[:n-1]
					s.emit("}")
					s.i++
					s.template()
					continue
				}
				s.tmpl[n-1]--
			}
			s.emit("}")
			s.i++
			// A block's end: a / after it begins a literal.
			s.setOther()
		case c == '(':
			s.parens = append(s.parens, condWords[s.lastWord])
			s.emit("(")
			s.i++
			s.setOther()
		case c == ')':
			cond := false
			if n := len(s.parens); n > 0 {
				cond, s.parens = s.parens[n-1], s.parens[:n-1]
			}
			s.emit(")")
			s.i++
			if cond {
				s.setOther()
			} else {
				s.setValue("")
			}
		case c == ']':
			s.emit("]")
			s.i++
			s.setValue("")
		case isWord(c):
			j := s.i
			for j < len(s.src) && isWord(s.src[j]) {
				j++
			}
			w := s.src[s.i:j]
			s.emit(w)
			s.i = j
			if beforeLiteral[w] && !s.afterDot {
				s.setOther()
			} else {
				s.setValue(w)
			}
		case (c == '+' || c == '-') && s.at(string([]byte{c, c})) && s.lastValue:
			// A postfix ++ or --, after a value, leaves a value: a / after
			// it divides, `i++ / 2`.
			s.emit(s.src[s.i : s.i+2])
			s.i += 2
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			s.emit(string(c))
			s.i++
			if c == '\n' {
				s.keep = false
			}
		default:
			s.emit(string(c))
			s.i++
			s.setOther()
			// A property's name follows one dot; a spread, ..., is
			// an operator, after which a keyword is a keyword.
			if c == '.' && !s.at("..") && (s.i < 2 || s.src[s.i-2] != '.') {
				s.afterDot = true
			}
		}
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func (s *stripper) at(p string) bool { return strings.HasPrefix(s.src[s.i:], p) }

func (s *stripper) setValue(w string) { s.lastValue, s.lastWord, s.afterDot = true, w, false }
func (s *stripper) setOther()         { s.lastValue, s.lastWord, s.afterDot = false, "", false }

func isWord(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// quoted copies a string quoted with q, escapes and all.
func (s *stripper) quoted(q byte) {
	j := s.i + 1
	for j < len(s.src) && s.src[j] != q && s.src[j] != '\n' {
		if s.src[j] == '\\' {
			j++
		}
		j++
	}
	if j < len(s.src) && s.src[j] == q {
		j++
	}
	s.emit(s.src[s.i:j])
	s.i = j
}

// template copies a template's text up to its end or to a ${, whose
// code run reads as code, with a } that closes it noted in tmpl.
func (s *stripper) template() {
	j := s.i
	for j < len(s.src) {
		switch {
		case s.src[j] == '\\':
			j += 2
			continue
		case s.src[j] == '`':
			s.emit(s.src[s.i : j+1])
			s.i = j + 1
			s.setValue("")
			return
		case s.src[j] == '$' && j+1 < len(s.src) && s.src[j+1] == '{':
			s.emit(s.src[s.i : j+2])
			s.i = j + 2
			s.tmpl = append(s.tmpl, 0)
			s.setOther()
			return
		}
		j++
	}
	s.emit(s.src[s.i:])
	s.i = len(s.src)
}

// regexp copies a regular expression's literal: a / in a class, [/],
// or escaped does not end it, and its flags follow.
func (s *stripper) regexp() {
	j, class := s.i+1, false
	for j < len(s.src) && s.src[j] != '\n' {
		c := s.src[j]
		if c == '\\' {
			j += 2
			continue
		}
		if c == '[' {
			class = true
		} else if c == ']' {
			class = false
		} else if c == '/' && !class {
			j++
			break
		}
		j++
	}
	for j < len(s.src) && isWord(s.src[j]) {
		j++
	}
	s.emit(s.src[s.i:j])
	s.i = j
}

// dropBlankComments takes out the lines a comment left empty, and the
// spaces a comment left at the end of a line of code. A line that was
// empty in the source stays.
func dropBlankComments(out string, emptied map[int]bool) string {
	lines := strings.SplitAfter(out, "\n")
	var b strings.Builder
	b.Grow(len(out))
	for i, l := range lines {
		if !emptied[i] {
			b.WriteString(l)
			continue
		}
		body, nl := strings.CutSuffix(l, "\n")
		body = strings.TrimRight(body, " \t\r")
		if strings.TrimSpace(body) == "" {
			continue
		}
		b.WriteString(body)
		if nl {
			b.WriteString("\n")
		}
	}
	return b.String()
}
