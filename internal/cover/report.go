package cover

import (
	"bufio"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/parser"
)

// Source returns the text of a file named in a profile.
type Source func(name string) ([]byte, error)

// DirSource reads the files of a profile: an absolute name as it is, a
// relative one under root, the module the profile was made in.
func DirSource(root string) Source {
	return func(name string) ([]byte, error) {
		path := filepath.FromSlash(name)
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("the source of %s: %w (run `aljuna cover` in the module the profile was made in)", name, err)
		}
		return src, nil
	}
}

// FuncCoverage is the coverage of one function, closures included.
type FuncCoverage struct {
	File           string
	Line           int
	Name           string // `Type.method` for a method
	Covered, Total int    // statements
}

// packageLevel names the statements of a file that are in no function:
// the closures of package-level values.
const packageLevel = "(package level)"

type span struct {
	name           string
	l0, c0, l1, c1 int
}

// files lists the profile's files in order with the blocks of each.
func (p *Profile) files() (names []string, blocks map[string][]Block) {
	blocks = map[string][]Block{}
	for _, b := range p.Blocks {
		if _, ok := blocks[b.File]; !ok {
			names = append(names, b.File)
		}
		blocks[b.File] = append(blocks[b.File], b)
	}
	return names, blocks
}

func before(l0, c0, l1, c1 int) bool { return l0 < l1 || (l0 == l1 && c0 < c1) }

// Funcs gives the coverage of every function that has statements, in
// file and source order.
func Funcs(p *Profile, src Source) ([]FuncCoverage, error) {
	var out []FuncCoverage
	names, blocks := p.files()
	for _, name := range names {
		text, err := src(name)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(name, text)
		if err != nil {
			return nil, fmt.Errorf("%s no longer parses, so its functions cannot be told apart: %w", name, err)
		}
		var spans []span
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			s := span{name: fd.Name, l0: fd.At.Line, c0: fd.At.Col, l1: fd.Body.End.Line, c1: fd.Body.End.Col + 1}
			if fd.Receiver != nil {
				if nt, ok := fd.Receiver.Type.(*ast.NamedType); ok && len(nt.Path) > 0 {
					s.name = nt.Path[len(nt.Path)-1] + "." + fd.Name
				}
			}
			spans = append(spans, s)
		}
		sort.SliceStable(spans, func(i, j int) bool { return before(spans[i].l0, spans[i].c0, spans[j].l0, spans[j].c0) })
		per := make([]FuncCoverage, len(spans))
		for i, s := range spans {
			per[i] = FuncCoverage{File: name, Line: s.l0, Name: s.name}
		}
		loose := FuncCoverage{File: name, Name: packageLevel}
		for _, b := range blocks[name] {
			// The last function that starts at or before the block.
			i := sort.Search(len(spans), func(i int) bool { return before(b.StartLine, b.StartCol, spans[i].l0, spans[i].c0) }) - 1
			fc := &loose
			if i >= 0 && before(b.StartLine, b.StartCol, spans[i].l1, spans[i].c1) {
				fc = &per[i]
			} else if loose.Line == 0 {
				loose.Line = b.StartLine
			}
			fc.Total += b.Stmts
			if b.Count > 0 {
				fc.Covered += b.Stmts
			}
		}
		for _, fc := range append(per, loose) {
			if fc.Total > 0 {
				out = append(out, fc)
			}
		}
	}
	return out, nil
}

// WriteFuncs prints a line per function and a total, as `go tool cover
// -func` does.
func WriteFuncs(w io.Writer, p *Profile, src Source) error {
	funcs, err := Funcs(p, src)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 1, 8, 1, '\t', 0)
	for _, f := range funcs {
		fmt.Fprintf(tw, "%s:%d:\t%s\t%.1f%%\n", f.File, f.Line, f.Name, Percent(f.Covered, f.Total))
	}
	covered, total := p.Statements()
	fmt.Fprintf(tw, "total:\t(statements)\t%.1f%%\n", Percent(covered, total))
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("writing the function report: %w", err)
	}
	return nil
}

// The page is static and carries no script: every file is on it, under
// an index that links to each. It is written as well-formed XML, which
// HTML parsers read the same way.
const pageStyle = `
:root { color-scheme: light dark; --fg: #1c1c1c; --bg: #ffffff; --dim: #80868b; --rule: #dcdcdc; --hit: #0b6b2a; --hitbg: #e2f4e6; --miss: #b3261e; --missbg: #fbe4e2; --link: #0b57d0; }
@media (prefers-color-scheme: dark) {
  :root { --fg: #e3e3e3; --bg: #15171a; --dim: #80868b; --rule: #34383e; --hit: #7ad891; --hitbg: #173222; --miss: #ff9d94; --missbg: #47201d; --link: #8ab4f8; }
}
body { margin: 0 auto; padding: 1.5rem; max-width: 72rem; color: var(--fg); background: var(--bg); font: 1rem/1.5 system-ui, sans-serif; }
a { color: var(--link); text-decoration: none; }
a:hover { text-decoration: underline; }
h1 { font-size: 1.5rem; }
h2 { font-size: 1.1rem; margin-top: 2.5rem; border-bottom: 1px solid var(--rule); }
td { padding: 0.1rem 1.5rem 0.1rem 0; }
td.n { text-align: right; font-variant-numeric: tabular-nums; }
pre { font: 0.85rem/1.45 ui-monospace, monospace; overflow-x: auto; tab-size: 4; color: var(--dim); }
.ln { color: var(--dim); user-select: none; }
.hit { color: var(--hit); background: var(--hitbg); }
.miss { color: var(--miss); background: var(--missbg); }
.key span { padding: 0 0.4rem; }
`

// esc escapes text for the page and replaces what no XML document may
// contain: control characters and bytes that are not UTF-8.
func esc(s string) string {
	s = strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || r == 0xfffe || r == 0xffff {
			return '\ufffd'
		}
		return r
	}, s)
	return html.EscapeString(s)
}

// WriteHTML writes one page showing every file of the profile with the
// statements that ran and those that did not marked.
func WriteHTML(w io.Writer, p *Profile, src Source) error {
	bw := bufio.NewWriter(w)
	names, blocks := p.files()
	covered, total := p.Statements()
	fmt.Fprintf(bw, "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\"/>\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"/>\n<title>Coverage</title>\n<style>%s</style>\n</head>\n<body>\n", pageStyle)
	fmt.Fprintf(bw, "<h1>Coverage: %.1f%% of statements</h1>\n", Percent(covered, total))
	bw.WriteString("<p class=\"key\"><span class=\"hit\">ran</span> <span class=\"miss\">did not run</span> the rest is not counted</p>\n<table>\n")
	for i, name := range names {
		c, t := (&Profile{Blocks: blocks[name]}).Statements()
		fmt.Fprintf(bw, "<tr><td><a href=\"#file%d\">%s</a></td><td class=\"n\">%.1f%%</td><td class=\"n\">%d of %d</td></tr>\n", i, esc(name), Percent(c, t), c, t)
	}
	bw.WriteString("</table>\n")
	for i, name := range names {
		text, err := src(name)
		if err != nil {
			return err
		}
		fmt.Fprintf(bw, "<h2 id=\"file%d\">%s</h2>\n<pre>", i, esc(name))
		if err := writeSource(bw, name, text, blocks[name]); err != nil {
			return err
		}
		bw.WriteString("</pre>\n")
	}
	bw.WriteString("</body>\n</html>\n")
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("writing the coverage page: %w", err)
	}
	return nil
}

// writeSource prints a file line by line, each stretch of a line in the
// class of the block it belongs to.
func writeSource(bw *bufio.Writer, name string, text []byte, blocks []Block) error {
	lines := []int{0}
	for i, c := range text {
		if c == '\n' {
			lines = append(lines, i+1)
		}
	}
	offset := func(line, col int) (int, bool) {
		if line < 1 || line > len(lines) || col < 1 {
			return 0, false
		}
		off := lines[line-1] + col - 1
		return off, off <= len(text)
	}
	// 0 for what is not counted, 1 for a block that did not run, 2 for
	// one that did. Blocks do not overlap; were two to, the later wins.
	class := make([]byte, len(text))
	for _, b := range blocks {
		from, ok1 := offset(b.StartLine, b.StartCol)
		to, ok2 := offset(b.EndLine, b.EndCol)
		if !ok1 || !ok2 || to < from {
			return fmt.Errorf("%s: the profile names %d.%d,%d.%d, which is not in the file; the source has changed since the profile was made",
				name, b.StartLine, b.StartCol, b.EndLine, b.EndCol)
		}
		c := byte(1)
		if b.Count > 0 {
			c = 2
		}
		for i := from; i < to; i++ {
			class[i] = c
		}
	}
	width := len(fmt.Sprint(len(lines)))
	for n, start := range lines {
		end := len(text)
		if n+1 < len(lines) {
			end = lines[n+1] - 1
		}
		if start >= len(text) && n > 0 {
			break // the empty line after a final newline
		}
		fmt.Fprintf(bw, "<span class=\"ln\">%*d  </span>", width, n+1)
		for i := start; i < end; {
			j := i
			for j < end && class[j] == class[i] {
				j++
			}
			seg := esc(string(text[i:j]))
			switch class[i] {
			case 1:
				fmt.Fprintf(bw, "<span class=\"miss\">%s</span>", seg)
			case 2:
				fmt.Fprintf(bw, "<span class=\"hit\">%s</span>", seg)
			default:
				bw.WriteString(seg)
			}
			i = j
		}
		bw.WriteByte('\n')
	}
	return nil
}
