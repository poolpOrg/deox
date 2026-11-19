package cover

import (
	"bufio"
	"fmt"
	"html"
	"io"
	"math"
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

// PackageOf is the package a file of a profile belongs to: its
// directory, as the profile names it.
func PackageOf(file string) string {
	if i := strings.LastIndexByte(file, '/'); i >= 0 {
		return file[:i]
	}
	return "."
}

// Packages gives the statements of each package of the profile, covered
// and in all, in the profile's order.
func (p *Profile) Packages() (names []string, covered, total map[string]int) {
	covered, total = map[string]int{}, map[string]int{}
	for _, b := range p.Blocks {
		pkg := PackageOf(b.File)
		if _, ok := total[pkg]; !ok {
			names = append(names, pkg)
		}
		total[pkg] += b.Stmts
		if b.Count > 0 {
			covered[pkg] += b.Stmts
		}
	}
	return names, covered, total
}

// WriteFuncs prints a line per function, as `go tool cover -func` does,
// a line per package after its functions, and a total.
func WriteFuncs(w io.Writer, p *Profile, src Source) error {
	funcs, err := Funcs(p, src)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 1, 8, 1, '\t', 0)
	// The functions come file by file, so a package's are together:
	// after the last of each, the package's own figure.
	pkgCovered, pkgTotal := 0, 0
	for i, f := range funcs {
		fmt.Fprintf(tw, "%s:%d:\t%s\t%.1f%%\n", f.File, f.Line, f.Name, Percent(f.Covered, f.Total))
		pkgCovered, pkgTotal = pkgCovered+f.Covered, pkgTotal+f.Total
		if pkg := PackageOf(f.File); i+1 == len(funcs) || PackageOf(funcs[i+1].File) != pkg {
			fmt.Fprintf(tw, "%s:\t(package)\t%.1f%%\n", pkg, Percent(pkgCovered, pkgTotal))
			pkgCovered, pkgTotal = 0, 0
		}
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
.h1 { background: color-mix(in srgb, var(--hitbg) 35%, var(--bg)); }
.h2 { background: color-mix(in srgb, var(--hitbg) 45%, var(--bg)); }
.h3 { background: color-mix(in srgb, var(--hitbg) 55%, var(--bg)); }
.h4 { background: color-mix(in srgb, var(--hitbg) 65%, var(--bg)); }
.h5 { background: color-mix(in srgb, var(--hitbg) 75%, var(--bg)); }
.h6 { background: color-mix(in srgb, var(--hitbg) 85%, var(--bg)); }
.h7 { background: var(--hitbg); }
.h8 { background: color-mix(in srgb, var(--hit) 22%, var(--hitbg)); }
.h9 { background: color-mix(in srgb, var(--hit) 38%, var(--hitbg)); }
.h10 { background: color-mix(in srgb, var(--hit) 55%, var(--hitbg)); color: var(--fg); }
`

// heatLevels is the number of shades a count mode page tells blocks
// that ran apart by.
const heatLevels = 10

// heat is the shade, 1 to heatLevels, of a block that ran count times
// in a profile whose busiest block ran max times: by the logarithm, as
// counts in a program span orders of magnitude, so that a loop body
// does not make everything else look alike.
func heat(count, most uint64) int {
	if count == 0 {
		return 0
	}
	if most <= 1 || count >= most {
		return heatLevels
	}
	level := 1 + int(math.Log(float64(count))/math.Log(float64(most))*float64(heatLevels-1))
	return min(max(level, 1), heatLevels)
}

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
	// In count mode a block that ran is shaded by how often, and says
	// how often when pointed at.
	var most uint64
	if p.Mode == "count" {
		for _, b := range p.Blocks {
			most = max(most, b.Count)
		}
	}
	if most > 0 {
		bw.WriteString("<p class=\"key\"><span class=\"miss\">did not run</span> ran:")
		for level := 1; level <= heatLevels; level++ {
			label := "&#160;"
			switch level {
			case 1:
				label = "once"
			case heatLevels:
				label = fmt.Sprintf("%d times", most)
			}
			fmt.Fprintf(bw, " <span class=\"hit h%d\">%s</span>", level, label)
		}
		bw.WriteString(" the rest is not counted</p>\n<table>\n")
	} else {
		bw.WriteString("<p class=\"key\"><span class=\"hit\">ran</span> <span class=\"miss\">did not run</span> the rest is not counted</p>\n<table>\n")
	}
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
		if err := writeSource(bw, name, text, blocks[name], most); err != nil {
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
// class of the block it belongs to. most is the count of the profile's
// busiest block in count mode, 0 otherwise.
func writeSource(bw *bufio.Writer, name string, text []byte, blocks []Block, most uint64) error {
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
	// which is the block of each byte, for its count.
	class := make([]byte, len(text))
	which := make([]int32, len(text))
	for bi, b := range blocks {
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
			which[i] = int32(bi)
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
			for j < end && class[j] == class[i] && (class[i] == 0 || which[j] == which[i]) {
				j++
			}
			seg := esc(string(text[i:j]))
			switch {
			case class[i] == 1:
				fmt.Fprintf(bw, "<span class=\"miss\">%s</span>", seg)
			case class[i] == 2 && most > 0:
				n := blocks[which[i]].Count
				fmt.Fprintf(bw, "<span class=\"hit h%d\" title=\"ran %d time%s\">%s</span>", heat(n, most), n, plural(n), seg)
			case class[i] == 2:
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

func plural(n uint64) string {
	if n == 1 {
		return ""
	}
	return "s"
}
