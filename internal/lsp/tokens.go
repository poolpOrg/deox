package lsp

import (
	"bytes"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/format"
	"github.com/poolpOrg/aljunalang/internal/lexer"
	"github.com/poolpOrg/aljunalang/internal/parser"
	"github.com/poolpOrg/aljunalang/internal/token"
)

// ---------------------------------------------------------------------------
// Semantic tokens

// The legend: what a name is, as the checker resolved it. An editor's
// grammar already colours keywords, literals and comments; these say
// what it cannot know, such as that `at` is a parameter and `Circle` a
// variant. The order is the protocol's encoding and must not change
// without the clients.
var semanticTypes = []string{
	"namespace", "type", "struct", "enum", "interface", "typeParameter",
	"parameter", "variable", "property", "enumMember", "function", "method",
}

var semanticModifiers = []string{"declaration", "readonly", "defaultLibrary"}

// SemanticTokens is the answer to textDocument/semanticTokens: five
// integers a token, each position relative to the one before.
type SemanticTokens struct {
	Data []int `json:"data"`
}

// semanticTokens answers textDocument/semanticTokens/full, and /range
// when r is set.
func (s *Server) semanticTokens(doc *document, r *Range) any {
	out := &SemanticTokens{Data: []int{}}
	sn := s.snapshot(s.viewOf(doc))
	fi := sn.index(doc.path)
	t := fi.text
	if t == nil {
		return out
	}
	lo, hi := 0, len(t.src)
	if r != nil {
		lo, hi = t.offset(r.Start), t.offset(r.End)
	}
	index := map[string]int{}
	for i, name := range semanticTypes {
		index[name] = i
	}
	prev := Position{}
	end := -1
	for i := range fi.occs {
		occ := &fi.occs[i]
		if occ.lo < end || occ.hi <= lo || occ.lo >= hi || occ.hi <= occ.lo {
			continue
		}
		tg := occ.resolve()
		if tg == nil {
			continue
		}
		kind, ok := index[tg.kind]
		if !ok {
			continue
		}
		mods := 0
		if tg.file == doc.path && tg.pos.IsValid() && t.offsetOf(tg.pos) == occ.lo {
			mods |= 1
		}
		if (tg.kind == "variable" || tg.kind == "parameter") && !tg.mut {
			mods |= 2
		}
		if tg.std {
			mods |= 4
		}
		pos := t.position(occ.lo)
		dl, dc := pos.Line-prev.Line, pos.Character
		if dl == 0 {
			dc = pos.Character - prev.Character
		}
		out.Data = append(out.Data, dl, dc, utf16Len(t.src[occ.lo:occ.hi]), kind, mods)
		prev, end = pos, occ.hi
	}
	return out
}

// ---------------------------------------------------------------------------
// Folding

// FoldingRange is a run of lines the editor may collapse.
type FoldingRange struct {
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Kind      string `json:"kind,omitempty"`
}

// foldingRanges answers textDocument/foldingRange from the tokens
// alone, so a file that does not parse still folds: every bracket pair
// that spans lines, every run of line comments, every block comment,
// and the imports.
func foldingRanges(doc *document) any {
	out := []FoldingRange{}
	t := newText(doc.text)
	line := func(off int) int { return t.position(off).Line }
	lx := lexer.New(doc.text)
	type open struct {
		kind token.Kind
		line int
	}
	var stack []open
	closes := map[token.Kind]token.Kind{token.RPAREN: token.LPAREN, token.RBRACK: token.LBRACK, token.RBRACE: token.LBRACE}
	for {
		tk := lx.Next()
		if tk.Kind == token.EOF {
			break
		}
		switch tk.Kind {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			stack = append(stack, open{kind: tk.Kind, line: line(tk.Pos.Offset)})
		case token.RPAREN, token.RBRACK, token.RBRACE:
			// Close the nearest opener of this kind; what was opened
			// inside it and never closed is dropped with it.
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i].kind != closes[tk.Kind] {
					continue
				}
				// The closing line stays in view, as in most editors.
				if end := line(tk.Pos.Offset) - 1; end > stack[i].line {
					out = append(out, FoldingRange{StartLine: stack[i].line, EndLine: end})
				}
				stack = stack[:i]
				break
			}
		}
	}
	// Comments: a block that spans lines, a run of // lines.
	runStart, runEnd := -1, -1
	flush := func() {
		if runStart >= 0 && runEnd > runStart {
			out = append(out, FoldingRange{StartLine: runStart, EndLine: runEnd, Kind: "comment"})
		}
		runStart, runEnd = -1, -1
	}
	for _, c := range lx.Comments {
		start := line(c.Pos.Offset)
		if c.Block {
			flush()
			if end := start + strings.Count(c.Text, "\n"); end > start {
				out = append(out, FoldingRange{StartLine: start, EndLine: end, Kind: "comment"})
			}
			continue
		}
		// Only a comment alone on its line continues a run.
		alone := len(bytes.TrimSpace(t.src[t.starts[start]:c.Pos.Offset])) == 0
		if alone && runStart >= 0 && start == runEnd+1 {
			runEnd = start
			continue
		}
		flush()
		if alone {
			runStart, runEnd = start, start
		}
	}
	flush()
	if f, _ := parser.ParseFile(doc.path, doc.text); f != nil {
		first, last := -1, -1
		for _, d := range f.Decls {
			if id, ok := d.(*ast.ImportDecl); ok {
				if first < 0 {
					first = id.At.Line - 1
				}
				last = id.At.Line - 1
			}
		}
		if last > first {
			out = append(out, FoldingRange{StartLine: first, EndLine: last, Kind: "imports"})
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Range formatting

// maxDiffSteps bounds the search for the lines two versions of a file
// share. Formatting moves little, so the bound is only met by a file
// that is nothing like its formatted self; it is then formatted whole.
const maxDiffSteps = 2000

// hunk is a run of lines of a that became a run of lines of b.
type hunk struct {
	aLo, aHi, bLo, bHi int
}

// diffLines returns the hunks that turn a into b, by Myers' algorithm;
// ok is false when they differ by more than maxDiffSteps lines.
func diffLines(a, b [][]byte) (hunks []hunk, ok bool) {
	// Trim what the two share at both ends: the usual case is a few
	// changed lines in a long file.
	pre := 0
	for pre < len(a) && pre < len(b) && bytes.Equal(a[pre], b[pre]) {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && bytes.Equal(a[len(a)-1-suf], b[len(b)-1-suf]) {
		suf++
	}
	a2, b2 := a[pre:len(a)-suf], b[pre:len(b)-suf]
	n, m := len(a2), len(b2)
	if n == 0 && m == 0 {
		return nil, true
	}
	max := n + m
	if max > maxDiffSteps {
		max = maxDiffSteps
	}
	// v[k] is the furthest x reached on diagonal k; trace keeps each
	// step's v to walk the path back.
	off := max + 1
	v := make([]int, 2*max+3)
	var trace [][]int
	found := -1
	for d := 0; d <= max && found < 0; d++ {
		trace = append(trace, append([]int(nil), v...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && bytes.Equal(a2[x], b2[y]) {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				found = d
				break
			}
		}
	}
	if found < 0 {
		return nil, false
	}
	// Walk back, collecting the edits as single-line hunks, then merge
	// the ones that touch.
	type step struct{ x, y, px, py int }
	var steps []step
	x, y := n, m
	for d := found; d > 0; d-- {
		pv := trace[d]
		k := x - y
		var pk int
		if k == -d || (k != d && pv[off+k-1] < pv[off+k+1]) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := pv[off+pk]
		py := px - pk
		// The snake ran from the edit's end to (x, y).
		var ex, ey int
		if pk == k+1 {
			ex, ey = px, py+1 // a line of b inserted
		} else {
			ex, ey = px+1, py // a line of a deleted
		}
		steps = append(steps, step{x: ex, y: ey, px: px, py: py})
		x, y = px, py
	}
	for i := len(steps) - 1; i >= 0; i-- {
		st := steps[i]
		h := hunk{aLo: st.px + pre, aHi: st.x + pre, bLo: st.py + pre, bHi: st.y + pre}
		if len(hunks) > 0 && hunks[len(hunks)-1].aHi == h.aLo && hunks[len(hunks)-1].bHi == h.bLo {
			hunks[len(hunks)-1].aHi, hunks[len(hunks)-1].bHi = h.aHi, h.bHi
			continue
		}
		hunks = append(hunks, h)
	}
	return hunks, true
}

// rangeFormatting answers textDocument/rangeFormatting: what the
// formatter would change on the lines of the range, and nothing
// outside them. The formatter works on whole files, so the file is
// formatted and the changes that touch the range are kept.
func rangeFormatting(doc *document, r Range) []TextEdit {
	out := []TextEdit{}
	formatted, err := format.Source(doc.path, doc.text)
	if err != nil || bytes.Equal(formatted, doc.text) {
		return out
	}
	t := newText(doc.text)
	a, b := bytes.SplitAfter(doc.text, []byte("\n")), bytes.SplitAfter(formatted, []byte("\n"))
	hunks, ok := diffLines(a, b)
	if !ok {
		return formatting(doc)
	}
	first, last := r.Start.Line, r.End.Line
	if r.End.Character == 0 && last > first {
		last-- // a selection that ends at the start of a line stops before it
	}
	starts := func(lines [][]byte) []int {
		offs := make([]int, len(lines)+1)
		for i, l := range lines {
			offs[i+1] = offs[i] + len(l)
		}
		return offs
	}
	aOff, bOff := starts(a), starts(b)
	for _, h := range hunks {
		// A hunk that deletes or changes lines touches them; one that
		// only inserts touches the line it inserts before.
		lo, hi := h.aLo, h.aHi-1
		if h.aHi == h.aLo {
			hi = lo
		}
		if hi < first || lo > last {
			continue
		}
		out = append(out, TextEdit{Range: t.span(aOff[h.aLo], aOff[h.aHi]), NewText: string(formatted[bOff[h.bLo]:bOff[h.bHi]])})
	}
	return out
}
