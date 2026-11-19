package cgen

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/token"
)

// Debug builds (SPEC §10) map the generated C back to .aj source with
// #line directives. The position of the statement being emitted is kept
// in the function state and g.w, the one place statements are written,
// puts a directive in front of a line whenever the position in effect is
// not the one wanted. Text with no source position is put back on the
// lines of the generated file, so a helper never shows up in a debugger
// under the source line of whatever happened to be emitted before it.

// lineReset stands for "#line N file" with the generated file's own name
// and line, which are only known once the unit is assembled.
const lineReset = "#line @GENERATED@"

// lineState says whether the end of a function body is on the generated
// file's own lines: it is when the last line written there (at is the
// body's length after it) was. Text spliced in or cut off since makes it
// unknown.
type lineState struct {
	at     int
	source bool
}

// at makes pos the position of what is emitted next and returns the
// previous one, for the caller to restore. A node with no position keeps
// the current one.
func (g *Gen) at(pos token.Pos) token.Pos {
	saved := g.fn.pos
	if pos.IsValid() {
		g.fn.pos = pos
	}
	return saved
}

func lineDirective(line int, file string) string {
	return "#line " + strconv.Itoa(line) + " " + cString(file)
}

// cString spells s as a C string literal.
func cString(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\' || (c == '?' && i > 0 && s[i-1] == '?'):
			// A second ? too, so that no trigraph is spelled.
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&sb, "\\%03o", c)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

// wDebug is g.w in a debug build. A directive numbers the line after it
// and the compiler counts on from there, so every line of a statement
// that takes several gets the directive again; a line with no position
// needs one only to leave a source line.
func (g *Gen) wDebug(fs *fnState, text string) {
	source := fs.pos.IsValid() && fs.file != ""
	if source {
		fs.body.WriteString(lineDirective(fs.pos.Line, fs.file))
		fs.body.WriteByte('\n')
	} else if fs.line.at != fs.body.Len() || fs.line.source {
		fs.body.WriteString(lineReset + "\n")
	}
	g.wRaw(fs, text)
	fs.line = lineState{at: fs.body.Len(), source: source}
}

func (g *Gen) wRaw(fs *fnState, text string) {
	fs.body.WriteString(strings.Repeat("\t", fs.indent))
	fs.body.WriteString(text)
	fs.body.WriteByte('\n')
}

// replay writes back a line taken out of the body, which in a debug
// build carries its own directives: it goes in as it is, and the line in
// effect after it is unknown.
func (g *Gen) replay(line string) {
	if !g.debug {
		g.w("%s", line)
		return
	}
	g.wRaw(g.fn, line)
	g.fn.line.at = -1
}

// endLines closes a function body: what follows is generated text.
func (g *Gen) endLines(fs *fnState) {
	if fs.line.at != fs.body.Len() || fs.line.source {
		fs.body.WriteString(lineReset + "\n")
		fs.line = lineState{at: fs.body.Len()}
	}
}

// onDeclLine puts every line of a function's header and prologue on the
// line of its declaration; a function with no source is left as it is.
func (g *Gen) onDeclLine(fs *fnState, text string) string {
	return onLine(fs.file, fs.declPos, text)
}

// onLine puts every line of text on the source line at pos, when there
// is one.
func onLine(file string, pos token.Pos, text string) string {
	if !pos.IsValid() || file == "" {
		return text
	}
	d := lineDirective(pos.Line, file) + "\n"
	return d + strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n"+d) + "\n"
}

// begin starts the body of a function declared at pos in file: what is
// emitted before its first statement belongs to that line.
func (g *Gen) begin(fs *fnState, file string, pos token.Pos) {
	if g.debug {
		fs.file, fs.declPos, fs.pos = file, pos, pos
	}
}

// fileOf is the absolute path of the file declaring d, "" when unknown.
func (g *Gen) fileOf(d *ast.FuncDecl) string {
	if g.declFiles == nil {
		g.declFiles = map[*ast.FuncDecl]string{}
		for _, p := range g.info.Packages {
			for _, di := range g.info.Decls[p] {
				// Methods are top-level declarations too.
				if x, ok := di.Decl.(*ast.FuncDecl); ok {
					g.declFiles[x] = di.File
				}
			}
		}
	}
	return g.absFile(g.declFiles[d])
}

// absFile makes a source path absolute: a debugger is not started where
// the compiler was.
func (g *Gen) absFile(name string) string {
	if name == "" {
		return ""
	}
	if abs, ok := g.absFiles[name]; ok {
		return abs
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		abs = name
	}
	if g.absFiles == nil {
		g.absFiles = map[string]string{}
	}
	g.absFiles[name] = abs
	return abs
}

// frameToPointer rewrites frame accesses for the cleanup handler, which
// reaches the frame through a pointer, leaving directives (and the file
// names in them) alone.
func frameToPointer(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, "#line ") {
			lines[i] = strings.ReplaceAll(l, "f_.", "f->")
		}
	}
	return strings.Join(lines, "\n")
}

// resolveLineResets replaces every reset marker of an assembled unit by
// a directive giving the next line its real number in file.
func resolveLineResets(c, file string) string {
	lines := strings.Split(c, "\n")
	name := cString(file)
	for i, l := range lines {
		if strings.TrimLeft(l, "\t") == lineReset {
			lines[i] = "#line " + strconv.Itoa(i+2) + " " + name
		}
	}
	return strings.Join(lines, "\n")
}

// popLine is a marker line of a function with no frame.
var popLine = regexp.MustCompile(`(?m)^\t*@POP@\n`)

// dropPops takes the frame markers out of the body of a function with
// no frame: a marker on a line of its own goes with its line, whatever
// its indentation, and one inside a line leaves the rest. A debug body
// is treated the same, its directives being lines of their own, so the
// two builds differ in directives and nothing else.
func dropPops(body string) string {
	return strings.ReplaceAll(popLine.ReplaceAllString(body, ""), "@POP@", "")
}
