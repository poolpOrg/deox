package prof

import (
	"fmt"
	"hash/fnv"
	"html"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Entry is one function's line of a flat report.
type Entry struct {
	Func string
	Flat int64 // in samples whose innermost frame it is
	Cum  int64 // in samples it is anywhere on the stack of
}

// Top returns every function of the profile with its own and its
// cumulative value of the given sample type, largest own value first.
func (p *Profile) Top(index int) []Entry {
	flat := map[string]int64{}
	cum := map[string]int64{}
	for _, s := range p.Samples {
		v := s.Values[index]
		if len(s.Stack) == 0 || v == 0 {
			continue
		}
		flat[s.Stack[0].Func] += v
		// Once a sample, however often a recursion repeats the function.
		seen := map[string]bool{}
		for _, f := range s.Stack {
			if !seen[f.Func] {
				seen[f.Func] = true
				cum[f.Func] += v
			}
		}
	}
	var out []Entry
	for name, c := range cum {
		out = append(out, Entry{Func: name, Flat: flat[name], Cum: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Flat != out[j].Flat {
			return out[i].Flat > out[j].Flat
		}
		if out[i].Cum != out[j].Cum {
			return out[i].Cum > out[j].Cum
		}
		return out[i].Func < out[j].Func
	})
	return out
}

// Collapsed returns the profile as folded stacks, the text format
// flamegraph.pl and speedscope read: one line a distinct stack, its
// frames outermost first and separated by semicolons, then its value.
func (p *Profile) Collapsed(index int) []string {
	sums := map[string]int64{}
	for _, s := range p.Samples {
		if s.Values[index] == 0 || len(s.Stack) == 0 {
			continue
		}
		parts := make([]string, len(s.Stack))
		for i, f := range s.Stack {
			// The separators of the format cannot be in a name.
			parts[len(s.Stack)-1-i] = strings.NewReplacer(";", ":", " ", "_").Replace(f.Func)
		}
		sums[strings.Join(parts, ";")] += s.Values[index]
	}
	var out []string
	for stack, v := range sums {
		out = append(out, stack+" "+strconv.FormatInt(v, 10))
	}
	sort.Strings(out)
	return out
}

// Node is a function at one place in the call tree: under its callers.
type Node struct {
	Func     string
	Value    int64 // of the samples that pass through here
	Self     int64 // of those that end here
	Children []*Node
	byName   map[string]*Node
}

// Tree returns the call tree of the profile for the given sample type:
// a root standing for the whole program, children largest first.
func (p *Profile) Tree(index int) *Node {
	root := &Node{Func: "total", byName: map[string]*Node{}}
	for _, s := range p.Samples {
		v := s.Values[index]
		if v == 0 {
			continue
		}
		n := root
		n.Value += v
		for i := len(s.Stack) - 1; i >= 0; i-- {
			name := s.Stack[i].Func
			c := n.byName[name]
			if c == nil {
				c = &Node{Func: name, byName: map[string]*Node{}}
				n.byName[name] = c
				n.Children = append(n.Children, c)
			}
			c.Value += v
			n = c
		}
		n.Self += v
	}
	var order func(n *Node)
	order = func(n *Node) {
		sort.Slice(n.Children, func(i, j int) bool {
			if n.Children[i].Value != n.Children[j].Value {
				return n.Children[i].Value > n.Children[j].Value
			}
			return n.Children[i].Func < n.Children[j].Func
		})
		for _, c := range n.Children {
			order(c)
		}
	}
	order(root)
	return root
}

// FormatValue writes v in the unit of a sample type the way a person
// reads it: time in seconds, memory in binary multiples, counts plain.
func FormatValue(v int64, unit string) string {
	switch unit {
	case "nanoseconds":
		d := time.Duration(v)
		switch {
		case d >= time.Second:
			return fmt.Sprintf("%.2fs", d.Seconds())
		case d >= time.Millisecond:
			return fmt.Sprintf("%.2fms", float64(d)/float64(time.Millisecond))
		case d >= time.Microsecond:
			return fmt.Sprintf("%.2fus", float64(d)/float64(time.Microsecond))
		}
		return fmt.Sprintf("%dns", v)
	case "bytes":
		f := float64(v)
		switch {
		case v >= 1<<30:
			return fmt.Sprintf("%.2fGB", f/(1<<30))
		case v >= 1<<20:
			return fmt.Sprintf("%.2fMB", f/(1<<20))
		case v >= 1<<10:
			return fmt.Sprintf("%.2fkB", f/(1<<10))
		}
		return fmt.Sprintf("%dB", v)
	}
	return strconv.FormatInt(v, 10)
}

func percent(v, total int64) string {
	if total == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.2f%%", 100*float64(v)/float64(total))
}

// header says what the report is of.
func (p *Profile) header(w io.Writer, index int) {
	t := p.SampleTypes[index]
	total := p.Total(index)
	fmt.Fprintf(w, "Type: %s (%s)\n", t.Type, t.Unit)
	if p.DurationNanos > 0 {
		fmt.Fprintf(w, "Duration: %s", FormatValue(p.DurationNanos, "nanoseconds"))
		if t.Unit == "nanoseconds" {
			fmt.Fprintf(w, ", sampled %s (%s)", FormatValue(total, t.Unit), percent(total, p.DurationNanos))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "Total: %s in %d stacks\n", FormatValue(total, t.Unit), len(p.Samples))
}

// WriteTop prints the flat table: the n functions with the largest own
// value (all of them when n <= 0), with their share of the total, the
// running sum of the shares, and their cumulative value.
func (p *Profile) WriteTop(w io.Writer, index, n int) {
	p.header(w, index)
	entries := p.Top(index)
	total := p.Total(index)
	unit := p.SampleTypes[index].Unit
	if n > 0 && n < len(entries) {
		entries = entries[:n]
	}
	fmt.Fprintf(w, "%10s %8s %8s %10s %8s  %s\n", "flat", "flat%", "sum%", "cum", "cum%", "function")
	var sum int64
	for _, e := range entries {
		sum += e.Flat
		fmt.Fprintf(w, "%10s %8s %8s %10s %8s  %s\n", FormatValue(e.Flat, unit), percent(e.Flat, total), percent(sum, total),
			FormatValue(e.Cum, unit), percent(e.Cum, total), e.Func)
	}
}

// WriteTree prints the call tree, callers above callees, leaving out
// what is under min of the total (a fraction: 0.005 is half a percent).
func (p *Profile) WriteTree(w io.Writer, index int, min float64) {
	p.header(w, index)
	root := p.Tree(index)
	unit := p.SampleTypes[index].Unit
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		if depth > 0 && float64(n.Value) < min*float64(root.Value) {
			return
		}
		self := ""
		if n.Self > 0 && len(n.Children) > 0 {
			self = " (self " + FormatValue(n.Self, unit) + ")"
		}
		fmt.Fprintf(w, "%10s %8s  %s%s%s\n", FormatValue(n.Value, unit), percent(n.Value, root.Value), strings.Repeat("  ", depth), n.Func, self)
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(root, 0)
}

// WriteCollapsed prints the folded stacks.
func (p *Profile) WriteCollapsed(w io.Writer, index int) {
	for _, line := range p.Collapsed(index) {
		fmt.Fprintln(w, line)
	}
}

// WriteHTML writes a flame graph as one static page, with no script and
// nothing fetched: every function a box as wide as its share, callers
// above callees, the name and the numbers in its tooltip. Boxes
// narrower than a thousandth of the page are left out.
func (p *Profile) WriteHTML(w io.Writer, index int, title string) {
	root := p.Tree(index)
	t := p.SampleTypes[index]
	const row = 18
	var boxes strings.Builder
	depthMax := 0
	var walk func(n *Node, left float64, depth int)
	walk = func(n *Node, left float64, depth int) {
		width := 0.0
		if root.Value > 0 {
			width = 100 * float64(n.Value) / float64(root.Value)
		}
		if width < 0.1 {
			return
		}
		if depth > depthMax {
			depthMax = depth
		}
		h := fnv.New32a()
		h.Write([]byte(n.Func))
		hue := 10 + h.Sum32()%45
		if depth == 0 {
			hue = 210
		}
		name := html.EscapeString(n.Func)
		fmt.Fprintf(&boxes, "<div class=b style=\"left:%.3f%%;width:%.3f%%;top:%dpx;background:hsl(%d,75%%,%d%%)\" title=\"%s&#10;%s (%s)\">%s</div>\n",
			left, width, depth*row, hue, 62+int(h.Sum32()>>8%12), name, FormatValue(n.Value, t.Unit), percent(n.Value, root.Value), name)
		at := left
		for _, c := range n.Children {
			walk(c, at, depth+1)
			at += 100 * float64(c.Value) / float64(root.Value)
		}
	}
	walk(root, 0, 0)
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>%s</title>
<style>
body{font:12px/1.4 system-ui,sans-serif;margin:16px;color:#222;background:#fff}
h1{font-size:15px;margin:0 0 4px}
p{margin:0 0 12px;color:#555}
.g{position:relative;height:%dpx;width:100%%}
.b{position:absolute;height:%dpx;line-height:%dpx;box-sizing:border-box;border:1px solid #fff;border-radius:2px;
overflow:hidden;white-space:nowrap;text-overflow:clip;padding:0 3px;font:11px ui-monospace,monospace;color:#111;cursor:default}
.b:hover{border-color:#000}
</style></head><body>
<h1>%s</h1>
<p>%s (%s): %s in %d stacks. Callers are above the functions they call; a box is as wide as its share. Hover for the numbers.</p>
<div class=g>
%s</div>
</body></html>
`, html.EscapeString(title), (depthMax+1)*row, row-1, row-1, html.EscapeString(title), html.EscapeString(t.Type), html.EscapeString(t.Unit),
		FormatValue(root.Value, t.Unit), len(p.Samples), boxes.String())
}

// ReadFile reads and decodes the profile at path.
func ReadFile(path string) (*Profile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(data) > MaxSize {
		return nil, fmt.Errorf("%s: more than %d bytes: not read", path, MaxSize)
	}
	p, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

const usage = `usage: aljuna prof [-top N] [-tree] [-collapsed] [-html OUT] [-sample NAME] FILE

FILE is a profile written by a program run with ALJUNA_CPUPROFILE=FILE or
ALJUNA_MEMPROFILE=FILE (or through std/runtime). With no flag the 30 functions
with the largest own value are listed.
  -top N       list N functions (0: all)
  -tree        the call tree, callers above callees
  -collapsed   folded stacks, "a;b;c value", for flamegraph.pl or speedscope
  -html OUT    write a flame graph as a static page to OUT
  -sample NAME which value to report when the profile has several: a heap
               profile has alloc_objects, alloc_space, inuse_objects, inuse_space
`

// Main runs `aljuna prof` with its arguments and returns the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	top, tree, collapsed := 30, false, false
	htmlOut, sample := "", ""
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		value := func() (string, bool) {
			if len(args) < 2 {
				fmt.Fprintf(stderr, "aljuna prof: %s needs a value\n", args[0])
				return "", false
			}
			v := args[1]
			args = args[2:]
			return v, true
		}
		switch args[0] {
		case "-tree":
			tree = true
			args = args[1:]
		case "-collapsed":
			collapsed = true
			args = args[1:]
		case "-top":
			v, ok := value()
			if !ok {
				return 2
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				fmt.Fprintf(stderr, "aljuna prof: -top takes a count, not %q\n", v)
				return 2
			}
			top = n
		case "-html":
			v, ok := value()
			if !ok {
				return 2
			}
			htmlOut = v
		case "-sample":
			v, ok := value()
			if !ok {
				return 2
			}
			sample = v
		default:
			fmt.Fprint(stderr, usage)
			return 2
		}
	}
	if len(args) != 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	p, err := ReadFile(args[0])
	if err != nil {
		fmt.Fprintln(stderr, "aljuna prof:", err)
		return 1
	}
	index, err := p.SampleIndex(sample)
	if err != nil {
		fmt.Fprintln(stderr, "aljuna prof:", err)
		return 1
	}
	switch {
	case htmlOut != "":
		var b strings.Builder
		p.WriteHTML(&b, index, args[0])
		if err := os.WriteFile(htmlOut, []byte(b.String()), 0o644); err != nil {
			fmt.Fprintln(stderr, "aljuna prof:", err)
			return 1
		}
	case collapsed:
		p.WriteCollapsed(stdout, index)
	case tree:
		p.WriteTree(stdout, index, 0.005)
	default:
		p.WriteTop(stdout, index, top)
	}
	return 0
}
