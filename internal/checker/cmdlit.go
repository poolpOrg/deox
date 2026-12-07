package checker

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Command literals (docs/commands.md).
// process.command("tar -czf {out} {..files}") is
// split into words and operators here, from the literal's text alone,
// and lowered to a block that builds the process.Pipeline with the
// package's own functions: Info.Erased maps the literal to the block,
// which is checked as any code is and which the backends compile.

// cmdOp is a pipe or a redirection.
type cmdOp int

const (
	cmdWordItem  cmdOp = iota
	cmdPipe            // |
	cmdIn              // <
	cmdOut             // >
	cmdAppend          // >>
	cmdErr             // 2>
	cmdErrAppend       // 2>>
	cmdErrToOut        // 2>&1
)

var cmdOpText = [...]string{cmdPipe: "|", cmdIn: "<", cmdOut: ">", cmdAppend: ">>", cmdErr: "2>", cmdErrAppend: "2>>", cmdErrToOut: "2>&1"}

// cmdPiece is a run of a word: text, its escapes and quotes read, or
// an interpolation. bare marks text that was neither quoted nor
// escaped.
type cmdPiece struct {
	text string
	bare bool
	part *ast.CmdPart
}

// cmdItem is a word, or an operator when op is not cmdWordItem. off
// is where it starts in the literal's text; end, for a word, where it
// ends.
type cmdItem struct {
	op       cmdOp
	off, end int
	pieces   []cmdPiece
}

// cmdError is an error in a literal's text, at off in it.
type cmdError struct {
	off int
	msg string
}

// splitCmd reads a command literal's text into words and operators.
func splitCmd(e *ast.CmdLit) ([]cmdItem, []cmdError) {
	var items []cmdItem
	var errs []cmdError
	raw := e.Raw
	errorf := func(off int, format string, args ...any) {
		errs = append(errs, cmdError{off, fmt.Sprintf(format, args...)})
	}
	var w *cmdItem // the word being read
	// joined says that something is joined to the {..xs} that began
	// the word being read.
	joined := func(off int) {
		if w != nil && len(w.pieces) == 1 && w.pieces[0].part != nil && w.pieces[0].part.Spread {
			errorf(off, "%s must be a word of its own; to prefix each element, build the list first", cmdPartText(raw, w.pieces[0].part))
		}
	}
	text := func(off int, s string, bare bool) {
		joined(off)
		if w == nil {
			w = &cmdItem{off: off}
		}
		if n := len(w.pieces); n > 0 && w.pieces[n-1].part == nil && w.pieces[n-1].bare == bare {
			w.pieces[n-1].text += s
		} else {
			w.pieces = append(w.pieces, cmdPiece{text: s, bare: bare})
		}
	}
	endWord := func(off int) {
		if w != nil {
			w.end = off
			items = append(items, *w)
			w = nil
		}
	}
	op := func(off int, o cmdOp) {
		endWord(off)
		items = append(items, cmdItem{op: o, off: off})
	}
	// before and after are the literal's text on each side of an
	// operator that joins two commands, for the fix.
	before := func(off int) string { return strings.TrimSpace(raw[:off]) }
	after := func(off int) string { return strings.TrimSpace(raw[off:]) }
	// bareRun is the unquoted text around off, up to a space, for a
	// fix that quotes it.
	bareRun := func(off int) string {
		a, b := off, off
		for a > 0 && !strings.ContainsRune(" \t'\"{}|<>", rune(raw[a-1])) {
			a--
		}
		for b < len(raw) && !strings.ContainsRune(" \t'\"{}|<>", rune(raw[b])) {
			b++
		}
		return raw[a:b]
	}
	for pi, part := range e.Parts {
		if part.X != nil {
			if part.Spread && w != nil {
				errorf(part.Off, "%s must be a word of its own; to prefix each element, build the list first", cmdPartText(raw, part))
			} else {
				joined(part.Off)
			}
			if w == nil {
				w = &cmdItem{off: part.Off}
			}
			w.pieces = append(w.pieces, cmdPiece{part: part})
			continue
		}
		s := part.Text
		for i := 0; i < len(s); i++ {
			off := part.Off + i
			c := s[i]
			atStart := w == nil
			switch {
			case c == ' ' || c == '\t':
				endWord(off)
			case c == '\'':
				j := i + 1
				var sb strings.Builder
				for j < len(s) && s[j] != '\'' {
					if s[j] == '\\' && j+1 < len(s) && s[j+1] == '"' {
						j++
					}
					sb.WriteByte(s[j])
					j++
				}
				if j >= len(s) {
					errorf(off, "this ' is not closed; end the quoted text with another '")
					i = len(s)
					continue
				}
				text(off, sb.String(), false)
				i = j
			case c == '\\':
				n := escapeLen(s[i:])
				text(off, lexer.Unescape(s[i:i+n]), false)
				i += n - 1
			case (c == '{' || c == '}') && i+1 < len(s) && s[i+1] == c:
				text(off, string(c), true)
				i++
			case c == '2' && atStart && i+1 < len(s) && s[i+1] == '>':
				switch {
				case strings.HasPrefix(s[i:], "2>&1"):
					op(off, cmdErrToOut)
					i += 3
				case strings.HasPrefix(s[i:], "2>&"):
					errorf(off, "only 2>&1 joins standard error to another stream: standard error goes to a file, to standard output, or to this program's own")
					i += 2
				case strings.HasPrefix(s[i:], "2>>"):
					op(off, cmdErrAppend)
					i += 2
				default:
					op(off, cmdErr)
					i++
				}
			case c == '|':
				if i+1 < len(s) && s[i+1] == '|' {
					errorf(off, "`||` runs a second command when the first fails, and a command literal is one pipeline; write if process.command(\"%s\").status()? != 0 { process.command(\"%s\").run()? }", before(off), after(off+2))
					i++
					continue
				}
				if i+1 < len(s) && s[i+1] == '&' {
					errorf(off, "`|&` is not read; write 2>&1 | to send standard error down the pipe too")
					i++
					continue
				}
				op(off, cmdPipe)
			case c == '<':
				if i+1 < len(s) && s[i+1] == '<' {
					errorf(off, "a here-document is not read; give the text to the first stage with .input(text)")
					i++
					continue
				}
				op(off, cmdIn)
			case c == '>':
				switch {
				case i+1 < len(s) && s[i+1] == '&':
					errorf(off, "`>&` is not read: standard output goes to a file, the next stage, or this program's own; to join standard error to it, write 2>&1")
					i++
				case i+1 < len(s) && s[i+1] == '>':
					op(off, cmdAppend)
					i++
				default:
					op(off, cmdOut)
				}
			case c == '&':
				if i+1 < len(s) && s[i+1] == '&' {
					errorf(off, "`&&` joins two commands, and a command literal is one pipeline; write two statements, process.command(\"%s\").run()? then process.command(\"%s\").run()?", before(off), after(off+2))
					i++
					continue
				}
				errorf(off, "`&` runs a command in the background in sh, and no shell runs; quote it to pass it as it is, '&', or run the pipeline in a task of its own")
			case c == ';':
				errorf(off, "`;` ends a command in sh, and a command literal is one pipeline; write two statements, process.command(\"%s\").run()? then process.command(\"%s\").run()?", before(off), after(off+1))
			case c == '`':
				errorf(off, "`` ` `` substitutes a command's output in sh, and no shell runs; run it first, let out = process.command(\"...\").output()?, and interpolate {out}")
			case c == '$':
				name := 0
				for i+1+name < len(s) && isNameByte(s[i+1+name], name == 0) {
					name++
				}
				switch {
				case i+1 == len(s) && pi+1 < len(e.Parts) && !e.Parts[pi+1].Spread:
					// ${HOME}: the braces are an interpolation's.
					v := cmdInner(raw, e.Parts[pi+1])
					errorf(off, "`${%s}` is not expanded; write {os.env(\"%s\") or \"\"}, or quote it to pass it as it is: '${%s}'", v, v, v)
				case name > 0:
					v := s[i+1 : i+1+name]
					errorf(off, "`$%s` is not expanded; write {os.env(\"%s\") or \"\"}, or quote it to pass it as it is: '$%s'", v, v, v)
					i += name
				case i+1 < len(s) && s[i+1] == '(':
					errorf(off, "`$(...)` substitutes a command's output in sh, and no shell runs; run it first, let out = process.command(\"...\").output()?, and interpolate {out}")
				default:
					errorf(off, "`$` is not expanded; quote it to pass it as it is: '$'")
				}
			case c == '*' || c == '?' || c == '[':
				run := bareRun(off)
				errorf(off, "`%c` in a command literal is not expanded, since no shell runs; to pass it as it is, quote it: '%s'; to match files, interpolate them: {..os.glob(\"%s\")?}", c, run, run)
			case c == '(' || c == ')':
				errorf(off, "`%c` groups commands in sh, and no shell runs; quote it to pass it as it is: '%c'", c, c)
			case (c == '~' || c == '#') && atStart:
				if c == '~' {
					errorf(off, "`~` is not expanded; write {os.env(\"HOME\") or \"\"}, or quote it to pass it as it is: '~'")
				} else {
					errorf(off, "`#` starts a comment in sh; quote it to pass it as it is: '#'")
				}
			default:
				text(off, string(c), true)
			}
		}
	}
	endWord(len(raw))
	return items, errs
}

// escapeLen is the length of the escape sequence that starts s.
func escapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case 'x':
		return min(4, len(s))
	case 'u':
		if k := strings.IndexByte(s, '}'); k > 0 {
			return k + 1
		}
	}
	return 2
}

// isNameByte reports whether c may be in an environment variable's
// name, first says whether it would be its first byte.
func isNameByte(c byte, first bool) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || !first && c >= '0' && c <= '9'
}

// cmdPartText is an interpolation as written, braces included.
func cmdPartText(raw string, p *ast.CmdPart) string {
	depth := 0
	for j := p.Off; j < len(raw); j++ {
		switch raw[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return raw[p.Off : j+1]
			}
		case '"', '\'':
			if depth > 0 {
				j = skipQuotedRaw(raw, j)
			}
		}
	}
	return raw[p.Off:]
}

// skipQuotedRaw returns the index of the quote that closes the string or
// rune literal opening at s[i].
func skipQuotedRaw(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == q {
			return j
		}
	}
	return len(s)
}

// cmdInner is the expression of an interpolation as written: without
// its braces, its .. and its spec.
func cmdInner(raw string, p *ast.CmdPart) string {
	t := cmdPartText(raw, p)
	t = strings.TrimSuffix(strings.TrimPrefix(t, "{"), "}")
	t = strings.TrimPrefix(t, "..")
	if p.Spec != "" {
		t = strings.TrimSuffix(t, ":"+p.Spec)
	}
	return t
}

// cmdStage is one command of a pipeline.
type cmdStage struct {
	env      []*cmdItem
	program  *cmdItem
	args     []*cmdItem
	redirect []cmdRedirect
}

// cmdRedirect is a redirection and its path, nil for 2>&1.
type cmdRedirect struct {
	op   cmdOp
	off  int
	path *cmdItem
}

// cmdStages makes the stages of a literal from its words and
// operators.
func cmdStages(raw string, items []cmdItem) ([]*cmdStage, []cmdError) {
	var errs []cmdError
	errorf := func(off int, format string, args ...any) {
		errs = append(errs, cmdError{off, fmt.Sprintf(format, args...)})
	}
	var stages []*cmdStage
	st := &cmdStage{}
	pipe := 0 // where the last | is
	end := func(off int) {
		if st.program == nil {
			switch {
			case len(stages) > 0 && off == len(raw):
				errorf(pipe, "`|` needs a command on each side")
			case len(stages) > 0 || off < len(raw):
				errorf(off, "`|` needs a command on each side")
			case len(st.env) > 0 || len(st.redirect) > 0:
				errorf(off, "this command literal sets a variable or a stream but names no program; write the program after them")
			default:
				errorf(off, "a command literal is a command; write the program and its arguments between the quotes")
			}
		}
		stages = append(stages, st)
		st = &cmdStage{}
	}
	for i := 0; i < len(items); i++ {
		it := &items[i]
		switch it.op {
		case cmdPipe:
			end(it.off)
			pipe = it.off
		case cmdWordItem:
			if spread := it.pieces[0].part; spread != nil && spread.Spread && st.program == nil {
				errorf(it.off, "%s cannot be the program: the program is one word; write it on its own before the arguments", cmdPartText(raw, spread))
				continue
			}
			switch {
			case st.program == nil && isEnvWord(it):
				st.env = append(st.env, it)
			case st.program == nil:
				st.program = it
			default:
				st.args = append(st.args, it)
			}
		case cmdErrToOut:
			for _, r := range st.redirect {
				if r.op == cmdErr || r.op == cmdErrAppend || r.op == cmdErrToOut {
					errorf(it.off, "standard error is redirected twice in this command; keep one of %s and 2>&1", cmdOpText[r.op])
				}
			}
			st.redirect = append(st.redirect, cmdRedirect{op: it.op, off: it.off})
		default:
			if i+1 >= len(items) || items[i+1].op != cmdWordItem {
				errorf(it.off, "`%s` needs a path after it: write %s {path}", cmdOpText[it.op], cmdOpText[it.op])
				continue
			}
			path := &items[i+1]
			i++
			if p := path.pieces[0].part; p != nil && p.Spread {
				errorf(path.off, "the path after `%s` is one word; write {%s}", cmdOpText[it.op], cmdInner(raw, p))
				continue
			}
			for _, r := range st.redirect {
				switch {
				case r.op == cmdErrToOut && (it.op == cmdOut || it.op == cmdAppend):
					text := strings.TrimSpace(raw[it.off:path.end])
					errorf(r.off, "`2>&1` before `%s` means one thing in sh and another nowhere else; write `%s 2>&1` for both streams in the file", text, text)
				case cmdStream(r.op) == cmdStream(it.op):
					errorf(it.off, "standard %s is redirected twice in this command; keep one of %s and %s", cmdStreamName(it.op), cmdOpText[r.op], cmdOpText[it.op])
				}
			}
			st.redirect = append(st.redirect, cmdRedirect{op: it.op, off: it.off, path: path})
		}
	}
	end(len(raw))
	return stages, errs
}

// cmdStream is the stream a redirection changes: 0, 1 or 2.
func cmdStream(o cmdOp) int {
	switch o {
	case cmdIn:
		return 0
	case cmdOut, cmdAppend:
		return 1
	}
	return 2
}

func cmdStreamName(o cmdOp) string {
	return [...]string{"input", "output", "error"}[cmdStream(o)]
}

// isEnvWord reports whether a word is NAME=value: NAME, a letter or _
// and then letters, digits and _, and the = written bare.
func isEnvWord(it *cmdItem) bool {
	p := it.pieces[0]
	if p.part != nil || !p.bare {
		return false
	}
	k := strings.IndexByte(p.text, '=')
	if k <= 0 {
		return false
	}
	for j := 0; j < k; j++ {
		if !isNameByte(p.text[j], j == 0) {
			return false
		}
	}
	return true
}

// cmdLit checks a command literal: its text is split, the block that
// builds its Pipeline is made and checked, and Info.Erased maps the
// literal to the block. A literal whose Recv is not os/process is the
// ordinary call it reads as, with its text a plain string.
func (c *Checker) cmdLit(e *ast.CmdLit, want types.Type) *operand {
	if e.Call != nil {
		// Read as a call by an earlier check of this body, which a
		// rollback undid (marks.go): the tree keeps the call, and the
		// backends are told again where it is.
		c.info.Erased[e] = e.Call
		return c.expr(e.Call, want)
	}
	at := func(off int) token.Pos {
		return token.Pos{Line: e.At.Line, Col: e.At.Col + 1 + off, Offset: e.At.Offset + 1 + off}
	}
	if e.Recv == nil {
		c.errorf(e.At, "a command literal is written process.command(\"...\"), with os/process imported; cmd\"...\" is its old spelling")
		return c.invalidOp(e.At)
	}
	pkg := ""
	if id, ok := e.Recv.(*ast.Ident); ok {
		if pn, ok := c.fn.scope.Lookup(id.Name).(*types.PkgName); ok && pn.Pkg.Path == "os/process" {
			pkg = id.Name
			c.info.Uses[id] = pn
		}
	}
	if id, ok := e.Recv.(*ast.Ident); ok && pkg == "" && id.Name == "process" && c.fn.scope.Lookup(id.Name) == nil {
		c.errorf(id.At, "process.command(\"...\") is a command literal, a process.Pipeline; add import \"os/process\"")
		return c.invalidOp(e.At)
	}
	if pkg == "" {
		return c.cmdCall(e, want)
	}
	items, errs := splitCmd(e)
	var stages []*cmdStage
	if len(errs) == 0 {
		stages, errs = cmdStages(e.Raw, items)
	}
	if len(errs) > 0 {
		// The first: what follows a mistake in sh's syntax, such as
		// the ) of a $(, is seldom a mistake of its own.
		c.errorf(at(errs[0].off), "%s", errs[0].msg)
		return c.invalidOp(e.At)
	}
	c.lintCmd(e, pkg, stages, at)
	block, ok := c.info.Erased[e].(*ast.BlockExpr)
	if !ok {
		block = c.lowerCmd(e, pkg, stages)
		c.info.Erased[e] = block
	}
	op := c.expr(block, nil)
	if op.mode == invalid {
		return op
	}
	return &operand{mode: value, typ: op.typ, pos: e.At}
}

// cmdCall checks X.command("...") where X is not os/process: the
// lexer read the string as a command literal's body, not knowing what
// X is, and it is read back here as the plain string it was written
// as. Call takes the literal's place, for the backends too.
func (c *Checker) cmdCall(e *ast.CmdLit, want types.Type) *operand {
	if !lexer.PlainString(e.Raw) {
		c.errorf(e.At, "this string is read as a command literal's text, which it is only after process.command(; as a plain string it does not read: give it to a let first")
		return c.invalidOp(e.At)
	}
	e.Call = &ast.CallExpr{
		At:   e.Recv.Pos(),
		Fun:  &ast.SelectorExpr{At: e.Recv.Pos(), X: e.Recv, Sel: "command"},
		Args: []*ast.Arg{{At: e.At, Value: &ast.BasicLit{At: e.At, Kind: token.STRING, Lit: e.Raw}}},
		End:  e.End,
	}
	e.Recv, e.Parts = nil, nil
	c.info.Erased[e] = e.Call
	return c.expr(e.Call, want)
}

// commandArg refuses process.command with one argument that is not a
// string literal written in place: the literal is split into words
// at compile time, and that is what keeps a value one argument. A
// plain string there is a literal whose text did not read as one.
func (c *Checker) commandArg(e *ast.CallExpr) (*operand, bool) {
	sel, ok := e.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel != "command" || len(e.Args) != 1 || e.Args[0].Name != "" {
		return nil, false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return nil, false
	}
	if pn, ok := c.fn.scope.Lookup(id.Name).(*types.PkgName); !ok || pn.Pkg.Path != "os/process" {
		return nil, false
	}
	a := e.Args[0]
	if lit, ok := a.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING && !a.Spread {
		if err := parser.CmdLitError(lit.Lit); err != "" {
			c.errorf(lit.At, "%s", err)
		} else {
			c.errorf(lit.At, "the closing quote of a command literal is followed directly by )")
		}
		return c.invalidOp(e.At), true
	}
	c.errorf(a.At, "%s.command with one argument is a command literal: the argument is a string literal written in place, which is split into words at compile time so that each value stays one argument; for a command built at run time, use %s.command(cmd, args)", id.Name, id.Name)
	return c.invalidOp(e.At), true
}

// lowerCmd makes the block that builds the literal's Pipeline: a
// Command for each stage, its fields set word by word in the order
// they are written, so that the interpolations are evaluated left to
// right.
func (c *Checker) lowerCmd(e *ast.CmdLit, pkg string, stages []*cmdStage) *ast.BlockExpr {
	var src strings.Builder
	var repl []ast.Expr
	hole := func(x ast.Expr) string {
		repl = append(repl, x)
		return fmt.Sprintf("cmd__x%d", len(repl)-1)
	}
	word := func(it *cmdItem) string { return hole(c.cmdWord(e, it)) }
	fmt.Fprintf(&src, "fn f() {\nlet p = {\nlet mut cmd__s = [%s.Command][]\n", pkg)
	for i, st := range stages {
		v := fmt.Sprintf("cmd__c%d", i)
		fmt.Fprintf(&src, "let mut %s = %s.command(\"\", [string][])\n", v, pkg)
		for _, it := range st.env {
			fmt.Fprintf(&src, "%s.env.push(%s)\n", v, word(it))
		}
		fmt.Fprintf(&src, "%s.cmd = %s\n", v, word(st.program))
		for _, it := range st.args {
			if p := it.pieces[0].part; p != nil && p.Spread {
				if c.cmdSpreads == nil {
					c.cmdSpreads = map[ast.Expr]string{}
				}
				c.cmdSpreads[p.X] = cmdInner(e.Raw, p)
				elem := &ast.FString{At: p.X.Pos(), Parts: []*ast.FStringPart{{X: &ast.Ident{At: p.X.Pos(), Name: "cmd·e"}, Spec: p.Spec}}}
				fmt.Fprintf(&src, "for cmd__e in %s { %s.args.push(%s) }\n", hole(p.X), v, hole(elem))
				continue
			}
			fmt.Fprintf(&src, "%s.args.push(%s)\n", v, word(it))
		}
		for _, r := range st.redirect {
			field := [...]string{"stdin", "stdout", "stderr"}[cmdStream(r.op)]
			if r.op == cmdErrToOut {
				fmt.Fprintf(&src, "%s.stderr = Stdout\n", v)
				continue
			}
			variant := "File"
			if r.op == cmdAppend || r.op == cmdErrAppend {
				variant = "Append"
			}
			fmt.Fprintf(&src, "%s.%s = %s(path: %s)\n", v, field, variant, word(r.path))
		}
		fmt.Fprintf(&src, "cmd__s.push(%s)\n", v)
	}
	fmt.Fprintf(&src, "%s.pipeline(cmd__s)\n}\n}\n", pkg)
	f, err := parser.ParseFile("cmd", []byte(src.String()))
	if err != nil || len(f.Decls) != 1 {
		panic(fmt.Sprintf("command literal: the lowered block does not parse: %v\n%s", err, src.String()))
	}
	block := f.Decls[0].(*ast.FuncDecl).Body.Stmts[0].(*ast.LetStmt).Value.(*ast.BlockExpr)
	// Every node of the block is at the literal, and its names, which
	// no program can spell, are renamed before the program's own
	// expressions take their places.
	fixCmdNodes(reflect.ValueOf(block), e.At)
	substCmd(reflect.ValueOf(block), repl)
	return block
}

// cmdWord is the string expression of a word: a literal for text, an
// f-string otherwise, whose interpolations are noted for the errors
// fstring gives.
func (c *Checker) cmdWord(e *ast.CmdLit, it *cmdItem) ast.Expr {
	if len(it.pieces) == 1 && it.pieces[0].part == nil {
		return &ast.BasicLit{At: e.At, Kind: token.RAWSTRING, Lit: it.pieces[0].text}
	}
	fs := &ast.FString{At: e.At}
	for _, p := range it.pieces {
		if p.part == nil {
			// The backends read an f-string's text as written.
			esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p.text)
			fs.Parts = append(fs.Parts, &ast.FStringPart{Text: esc})
			continue
		}
		if c.cmdArgs == nil {
			c.cmdArgs = map[ast.Expr]string{}
		}
		c.cmdArgs[p.part.X] = cmdInner(e.Raw, p.part)
		fs.Parts = append(fs.Parts, &ast.FStringPart{X: p.part.X, Spec: p.part.Spec})
	}
	return fs
}

var posType = reflect.TypeOf(token.Pos{})

// fixCmdNodes puts every position of the lowered block at pos and
// renames cmd__ to cmd·.
func fixCmdNodes(v reflect.Value, pos token.Pos) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if !v.IsNil() {
			fixCmdNodes(v.Elem(), pos)
		}
	case reflect.Struct:
		if v.Type() == posType {
			v.Set(reflect.ValueOf(pos))
			return
		}
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			if v.Type().Field(i).Name == "Name" && f.Kind() == reflect.String && strings.HasPrefix(f.String(), "cmd__") && !strings.HasPrefix(f.String(), "cmd__x") {
				f.SetString("cmd·" + strings.TrimPrefix(f.String(), "cmd__"))
				continue
			}
			fixCmdNodes(f, pos)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			fixCmdNodes(v.Index(i), pos)
		}
	}
}

// substCmd replaces each hole cmd__xN of the lowered block with
// repl[N].
func substCmd(v reflect.Value, repl []ast.Expr) {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		if id, ok := v.Interface().(*ast.Ident); ok && strings.HasPrefix(id.Name, "cmd__x") {
			n, _ := strconv.Atoi(strings.TrimPrefix(id.Name, "cmd__x"))
			v.Set(reflect.ValueOf(repl[n]))
			return
		}
		substCmd(v.Elem(), repl)
	case reflect.Ptr:
		if !v.IsNil() {
			substCmd(v.Elem(), repl)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			substCmd(v.Field(i), repl)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			substCmd(v.Index(i), repl)
		}
	}
}
