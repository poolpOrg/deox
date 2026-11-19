// Package cover reads the coverage profiles a program built with -cover
// writes (SPEC §10) and reports on them: a total, a figure per function,
// and an HTML page of the sources with what ran and what did not.
//
// A profile is Go's text format: a `mode: set` or `mode: count` line,
// then one line per basic block,
//
//	file:startLine.startCol,endLine.endCol statements count
//
// so tools that read Go's profiles read these.
package cover

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// Block is one basic block of a profile.
type Block struct {
	File                string
	StartLine, StartCol int
	EndLine, EndCol     int // the block ends before this position
	Stmts               int
	Count               uint64
}

// Profile is a set of blocks, each listed once, in file and position
// order.
type Profile struct {
	Mode   string // "set" or "count"
	Blocks []Block
}

type blockKey struct {
	file           string
	l0, c0, l1, c1 int
}

// maxLine bounds one line of a profile: a path and five numbers.
const maxLine = 64 * 1024

// Parse reads one profile.
func Parse(r io.Reader) (*Profile, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), maxLine)
	p := &Profile{}
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if n == 1 {
			mode, ok := strings.CutPrefix(line, "mode: ")
			if !ok || (mode != "set" && mode != "count" && mode != "atomic") {
				return nil, fmt.Errorf("line 1: want `mode: set` or `mode: count`, found %q", line)
			}
			if mode == "atomic" {
				mode = "count"
			}
			p.Mode = mode
			continue
		}
		if line == "" {
			continue
		}
		b, err := parseBlock(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		p.Blocks = append(p.Blocks, b)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("line %d: %w", n+1, err)
	}
	if n == 0 {
		return nil, fmt.Errorf("an empty profile: no mode line")
	}
	return Merge(p)
}

// parseBlock reads `file:l.c,l.c stmts count`. The file may itself hold
// colons and spaces, so the line is taken apart from its end.
func parseBlock(line string) (Block, error) {
	bad := func() (Block, error) {
		return Block{}, fmt.Errorf("want file:line.col,line.col statements count, found %q", line)
	}
	fields := strings.Split(line, " ")
	if len(fields) < 3 {
		return bad()
	}
	count, err1 := strconv.ParseUint(fields[len(fields)-1], 10, 64)
	stmts, err2 := strconv.Atoi(fields[len(fields)-2])
	rest := strings.Join(fields[:len(fields)-2], " ")
	colon := strings.LastIndexByte(rest, ':')
	if err1 != nil || err2 != nil || colon <= 0 || stmts < 0 {
		return bad()
	}
	b := Block{File: rest[:colon], Stmts: stmts, Count: count}
	from, to, ok := strings.Cut(rest[colon+1:], ",")
	if !ok || !parsePos(from, &b.StartLine, &b.StartCol) || !parsePos(to, &b.EndLine, &b.EndCol) {
		return bad()
	}
	return b, nil
}

func parsePos(s string, line, col *int) bool {
	l, c, ok := strings.Cut(s, ".")
	if !ok {
		return false
	}
	var err1, err2 error
	*line, err1 = strconv.Atoi(l)
	*col, err2 = strconv.Atoi(c)
	return err1 == nil && err2 == nil && *line > 0 && *col > 0
}

// Merge joins profiles: a block listed several times, by several
// processes or by several units of one program, is listed once, having
// run if it ran anywhere, with its counts added in count mode.
func Merge(profiles ...*Profile) (*Profile, error) {
	out := &Profile{}
	index := map[blockKey]int{}
	for _, p := range profiles {
		if out.Mode == "" {
			out.Mode = p.Mode
		} else if p.Mode != out.Mode {
			return nil, fmt.Errorf("cannot merge a %s profile with a %s profile", p.Mode, out.Mode)
		}
		for _, b := range p.Blocks {
			k := blockKey{b.File, b.StartLine, b.StartCol, b.EndLine, b.EndCol}
			i, seen := index[k]
			if !seen {
				index[k] = len(out.Blocks)
				if out.Mode == "set" && b.Count > 1 {
					b.Count = 1
				}
				out.Blocks = append(out.Blocks, b)
				continue
			}
			o := &out.Blocks[i]
			if o.Stmts != b.Stmts {
				return nil, fmt.Errorf("%s:%d.%d: the block has %d statements in one profile and %d in another; the profiles are of different sources",
					b.File, b.StartLine, b.StartCol, o.Stmts, b.Stmts)
			}
			if out.Mode == "set" {
				if b.Count > 0 {
					o.Count = 1
				}
			} else {
				o.Count += b.Count
			}
		}
	}
	if out.Mode == "" {
		out.Mode = "set"
	}
	sort.SliceStable(out.Blocks, func(i, j int) bool {
		a, b := out.Blocks[i], out.Blocks[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		if a.StartCol != b.StartCol {
			return a.StartCol < b.StartCol
		}
		if a.EndLine != b.EndLine {
			return a.EndLine < b.EndLine
		}
		return a.EndCol < b.EndCol
	})
	return out, nil
}

// ReadPath reads the profile at path, or, when path is a directory, the
// merge of every profile in it: what $ALJUNA_COVERDIR collects.
func ReadPath(path string) (*Profile, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("coverage profile: %w", err)
	}
	if !st.IsDir() {
		return readFile(path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("coverage profiles: %w", err)
	}
	var all []*Profile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		p, err := readFile(filepath.Join(path, e.Name()))
		if err != nil {
			return nil, err
		}
		all = append(all, p)
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("coverage profiles: %s holds none", path)
	}
	return Merge(all...)
}

func readFile(path string) (*Profile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("coverage profile: %w", err)
	}
	defer f.Close()
	p, err := Parse(f)
	if err != nil {
		return nil, fmt.Errorf("coverage profile %s: %w", path, err)
	}
	return p, nil
}

// Write prints the profile in the text format.
func (p *Profile) Write(w io.Writer) error {
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "mode: %s\n", p.Mode)
	for _, b := range p.Blocks {
		fmt.Fprintf(bw, "%s:%d.%d,%d.%d %d %d\n", b.File, b.StartLine, b.StartCol, b.EndLine, b.EndCol, b.Stmts, b.Count)
	}
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("writing the coverage profile: %w", err)
	}
	return nil
}

// Statements counts the statements of the profile and those that ran.
func (p *Profile) Statements() (covered, total int) {
	for _, b := range p.Blocks {
		total += b.Stmts
		if b.Count > 0 {
			covered += b.Stmts
		}
	}
	return covered, total
}

// Percent is covered out of total as a percentage; a program with no
// statements is not covered at all, as in Go.
func Percent(covered, total int) float64 {
	if total == 0 {
		return 0
	}
	return 100 * float64(covered) / float64(total)
}

// FileNamer returns the name a source file goes by in a profile: its
// path from the root of its module, with slashes, so a profile means the
// same on another machine; its absolute path for a file of the standard
// library at stdRoot or outside any module.
func FileNamer(stdRoot string) func(path string) string {
	std, _ := filepath.Abs(stdRoot)
	roots := map[string]string{} // directory -> module root, "" for none
	return func(path string) string {
		abs, err := filepath.Abs(path)
		if err != nil {
			return path
		}
		if stdRoot != "" && within(std, abs) {
			return abs
		}
		dir := filepath.Dir(abs)
		root, ok := roots[dir]
		if !ok {
			if m, err := checker.FindModule(dir); err == nil && m != nil {
				root = m.Root
			}
			roots[dir] = root
		}
		if root != "" {
			if rel, err := filepath.Rel(root, abs); err == nil && !strings.HasPrefix(rel, "..") {
				return filepath.ToSlash(rel)
			}
		}
		return abs
	}
}

// within reports whether path is dir or under it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Matcher reports whether a package, given its import path and its
// directory, is one a -coverpkg list names. A pattern is an import path;
// a path followed by /... for it and everything under it; `.` for the
// package under test at entryDir; `./...` for every package of its
// module (of the standard library, when it is a standard package); `...`
// for every package of the program. It also returns, after use, the
// patterns that matched nothing.
type Matcher struct {
	patterns []string
	hit      []bool
	entryDir string
	root     string
}

// NewMatcher prepares the patterns of a comma-separated -coverpkg value.
func NewMatcher(list, entryDir, stdRoot string) (*Matcher, error) {
	m := &Matcher{}
	for _, p := range strings.Split(list, ",") {
		if p = strings.TrimSpace(p); p == "" {
			return nil, fmt.Errorf("-coverpkg=%s: an empty package pattern", list)
		}
		m.patterns = append(m.patterns, strings.TrimSuffix(p, "/"))
	}
	m.hit = make([]bool, len(m.patterns))
	if abs, err := filepath.Abs(entryDir); err == nil {
		entryDir = abs
	}
	m.entryDir = entryDir
	m.root = entryDir
	std, _ := filepath.Abs(stdRoot)
	if stdRoot != "" && within(std, entryDir) {
		m.root = std
	} else if mod, err := checker.FindModule(entryDir); err == nil && mod != nil {
		m.root = mod.Root
	}
	return m, nil
}

// Match reports whether a pattern names the package.
func (m *Matcher) Match(importPath, dir string) bool {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	found := false
	for i, p := range m.patterns {
		ok := false
		switch {
		case p == "...":
			ok = true
		case p == ".":
			ok = dir == m.entryDir
		case p == "./...":
			ok = within(m.root, dir)
		case strings.HasSuffix(p, "/..."):
			base := strings.TrimSuffix(p, "/...")
			ok = importPath == base || strings.HasPrefix(importPath, base+"/")
		default:
			ok = importPath == p
		}
		if ok {
			m.hit[i] = true
			found = true
		}
	}
	return found
}

// Unmatched lists the patterns that have matched no package so far.
func (m *Matcher) Unmatched() []string {
	var out []string
	for i, p := range m.patterns {
		if !m.hit[i] {
			out = append(out, p)
		}
	}
	return out
}
