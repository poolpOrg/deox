package framesplit

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A function that goes without a prologue check runs inside a bound its
// caller checked for it: a @nopanic function's body, which cgen names
// _np in C, its entry checking the stack its whole tree of calls needs
// (DX_STACK_NEED, cgen's nopanic.go); in IR, any function without the
// check that cgen names ll_, a @nopanic body or a leaf, whose chain
// cgen holds to its leaf budget. Nothing it reaches may check the
// stack again: that check can panic, where @nopanic promises none and a leaf is not expected to.
// The split adds such checks, a wrapper's DX_FRAME_NEED or IR's fs.over,
// and the generated code has the prologue's (DX_STACK_CHECK, IR's
// stack.over); cgen's own tests read its output before the split, and
// once saw no wrapper (#2396). CheckedReach reads the units as they are
// compiled, the split's work in them, and names each unchecked function
// that reaches a check, by the path of calls that gets there.
//
// texts are the units of one compile: C, IR, or both on the
// whole-bitcode path, a function of one called by name from the other.
// A call of a function defined in none of them (the runtime's, another
// unit's) is not followed: each unit is read when it is compiled. Calls
// are read by name, so a call through a function pointer or a macro is
// not followed either: the split calls a wrapper by its name. A
// function value a @nopanic body passes is followed where it is a face
// (cgen's dxfn_np_NAME, which calls NAME's unchecked body, #2485): the
// face is named as a value, and what it calls is the body's tree
// (faceRefs). Any other function value it passes is the ordinary one,
// whose entry checks a stack its caller's bound already holds.
//
// It reads the calls of each definition the roots reach, once, up to
// the checks, where a path ends; what reaches a check is found from the
// checks back along those calls, and a path is made only for a function
// the check refuses. The rest of the unit, checked code no root
// reaches, is not read.
func CheckedReach(texts ...string) error {
	// Read as MeasuredNeeds reads them, failing closed on a body it
	// cannot read.
	defs, err := readDefs(texts)
	if err != nil {
		return err
	}
	var roots []string
	for name, d := range defs {
		if d.unchecked(name) {
			roots = append(roots, name)
		}
	}
	sort.Strings(roots)
	// The calls of what the roots reach alone, read once each, forward
	// from the roots, with who calls each: most of a unit is checked
	// code no root reaches, whose calls a check of every definition
	// read for nothing (#2451, the leader's review: ten times the
	// cost of the walk from each root it replaced).
	calls := map[string][]string{}
	callers := map[string][]string{}
	walk := append([]string(nil), roots...)
	for _, r := range roots {
		calls[r] = nil
	}
	for len(walk) > 0 {
		name := walk[0]
		walk = walk[1:]
		if defs[name].checks() {
			// A path ends at a check: what it calls is not read.
			continue
		}
		cs := append(callees(defs, name), faceRefs(defs, name, false)...)
		calls[name] = cs
		for _, c := range cs {
			callers[c] = append(callers[c], name)
			if _, read := calls[c]; !read {
				calls[c] = nil
				walk = append(walk, c)
			}
		}
	}
	// Back from the checks among them: what reaches one.
	var queue []string
	reaches := map[string]bool{}
	for name := range calls {
		if defs[name].checks() {
			reaches[name] = true
			queue = append(queue, name)
		}
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		for _, c := range callers[name] {
			if !reaches[c] {
				reaches[c] = true
				queue = append(queue, c)
			}
		}
	}
	var why []string
	for _, root := range roots {
		if d := defs[root]; d.ir && strings.HasSuffix(root, BodySuffix) {
			// An IR function split though it had no check: its wrapper,
			// under its name, is what its callers reach, inside the
			// bound they checked for it. (A C function without one, a
			// bridge or a thunk, is split as any.)
			why = append(why, fmt.Sprintf("%s goes without a stack check, inside a bound its caller checked, but was split, and its wrapper checks the stack and can panic", strings.TrimSuffix(root, BodySuffix)))
			continue
		}
		if !reaches[root] {
			continue
		}
		if path := checkedPath(defs, calls, root); len(path) == 1 {
			// Its own text checks: a split's wrapper under its name.
			why = append(why, fmt.Sprintf("%s goes without a stack check, inside a bound its caller checked, but was split, and its wrapper checks the stack and can panic", root))
		} else if path != nil {
			why = append(why, fmt.Sprintf("%s goes without a stack check, inside a bound its caller checked, but reaches %s, which checks the stack and can panic (%s)", root, path[len(path)-1], strings.Join(path, " -> ")))
		}
	}
	if len(why) > 0 {
		return fmt.Errorf("internal: frame estimate: %s", strings.Join(why, "; "))
	}
	return nil
}

type def struct {
	text string
	ir   bool
}

// unchecked says whether the function goes without a prologue check
// inside a bound its caller checked: a C function named _np without
// DX_STACK_CHECK, or an IR function with neither the prologue's check
// nor a wrapper's, named ll_ as cgen names a function's definition (a
// @nopanic body, or a leaf whose frame is within the leaf rule). C's
// other unchecked functions (a bridge, a closure's thunk) are one-line
// calls of checked code, and IR's llu_ handlers, which run a frame's
// cleanups as a panic unwinds it, call what the cleanups call: neither
// is.
func (d def) unchecked(name string) bool {
	if isClosureCode(name, d.ir) && countMarks(d.text) > 0 {
		// A closure passed as a face, whose code cgen marks as it marks
		// a @nopanic body (#2485): it runs without a check.
		return !d.checks()
	}
	if d.ir {
		return strings.HasPrefix(name, "ll_") && !d.checks()
	}
	return strings.HasSuffix(name, "_np") && !strings.Contains(d.text, "DX_STACK_CHECK()")
}

// isClosureCode says whether name is a closure's code as cgen names it:
// dxc_fn<n> in C, dxc_fnll<n> in IR.
func isClosureCode(name string, ir bool) bool {
	prefix := "dxc_fn"
	if ir {
		prefix = "dxc_fnll"
	}
	n, ok := strings.CutPrefix(name, prefix)
	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}

// checks says whether the definition checks the stack where it can
// panic: the prologue's check, or a split wrapper's.
func (d def) checks() bool {
	if d.ir {
		return strings.Contains(d.text, "stack.over") || strings.Contains(d.text, "fs.over:")
	}
	return strings.Contains(d.text, "DX_STACK_CHECK()") || strings.Contains(d.text, "DX_FRAME_NEED(")
}

var (
	cCallRe  = regexp.MustCompile(`\b([A-Za-z_]\w*)\s*\(`)
	irCallRe = regexp.MustCompile(`@([A-Za-z_$.][\w$.]*)\(`)
)

// callees are the functions defined in defs that name's definition
// calls, each once, in the order of its text.
func callees(defs map[string]def, name string) []string {
	d := defs[name]
	body := d.text
	if i := strings.IndexByte(body, '\n'); i >= 0 && i < len(body)-1 {
		// The calls are below the header, which names the function
		// itself; a C definition on one line is read whole.
		body = body[i:]
	}
	var out []string
	seen := map[string]bool{name: true}
	calledNames(body, d.ir, func(callee string) {
		if _, ok := defs[callee]; ok && !seen[callee] {
			seen[callee] = true
			out = append(out, callee)
		}
	})
	return out
}

// faceRefs are the functions defined in defs that name's body names as a
// value, not called there: the faces cgen passes for a function value
// in a @nopanic body (dxfn_np_NAME, which calls NAME's unchecked body,
// #2485), and, with all, a closure's code (dxc_) and the checked thunk
// of a function passed as the ordinary value (dxfr_NAME), whose frames
// MeasuredNeeds counts as cgen's bound does, though their entries check.
// CheckedReach follows faces alone: a checked thunk ends a path at its
// check, rightly, and a closure passed as a face carries a mark of its
// own, which makes its code a root (unchecked). A C name is a word not
// followed by "(", an IR one an "@NAME" not followed by "(".
func faceRefs(defs map[string]def, name string, all bool) []string {
	d := defs[name]
	body := d.text
	if i := strings.IndexByte(body, '\n'); i >= 0 && i < len(body)-1 {
		body = body[i:]
	}
	var out []string
	seen := map[string]bool{name: true}
	word := func(b byte) bool {
		return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || (d.ir && (b == '.' || b == '$'))
	}
	for i := 0; i < len(body); {
		if !word(body[i]) || (i > 0 && word(body[i-1])) {
			i++
			continue
		}
		j := i
		for j < len(body) && word(body[j]) {
			j++
		}
		w := body[i:j]
		k := j
		for k < len(body) && (body[k] == ' ' || body[k] == '\t') {
			k++
		}
		named := !d.ir || (i > 0 && body[i-1] == '@')
		face := strings.HasPrefix(w, "dxfn_np_") || all && (strings.HasPrefix(w, "dxc_") || strings.HasPrefix(w, "dxfr_"))
		if named && face && (k >= len(body) || body[k] != '(') && !seen[w] {
			if _, ok := defs[w]; ok {
				seen[w] = true
				out = append(out, w)
			}
		}
		i = j
	}
	return out
}

// calledNames calls yield with each name text calls, in order: the
// matches of cCallRe, or of irCallRe for IR, found by hand. The regexp
// backtracked over every word of a unit, ten times the cost of the
// check it served on a 6 MB unit (#2451, the leader's review);
// TestCalledNames holds the two to the same matches.
func calledNames(text string, ir bool, yield func(string)) {
	if ir {
		// @NAME( with NAME of [A-Za-z_$.] then [\w$.]*, the run whole:
		// a shorter one is followed by one of its own characters.
		for i := 0; i < len(text); i++ {
			if text[i] != '@' || i+1 >= len(text) || !irStart(text[i+1]) {
				continue
			}
			j := i + 2
			for j < len(text) && (wordByte(text[j]) || text[j] == '$' || text[j] == '.') {
				j++
			}
			if j < len(text) && text[j] == '(' {
				yield(text[i+1 : j])
				i = j
			}
		}
		return
	}
	// \bNAME\s*( with NAME of [A-Za-z_] then \w*: a run of word bytes
	// after a byte that is not one, the run whole, since a shorter name
	// is followed by a word byte, which neither \s nor ( is. A run that
	// starts with a digit has no match in it: \b holds at its start
	// alone.
	for i := 0; i < len(text); {
		if !wordByte(text[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(text) && wordByte(text[j]) {
			j++
		}
		if c := text[i]; c < '0' || c > '9' {
			k := j
			for k < len(text) && (text[k] == ' ' || text[k] == '\t' || text[k] == '\n' || text[k] == '\r' || text[k] == '\f') {
				k++
			}
			if k < len(text) && text[k] == '(' {
				yield(text[i:j])
				i = k + 1
				continue
			}
		}
		i = j
	}
}

// wordByte is \w: [0-9A-Za-z_].
func wordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_'
}

// irStart is irCallRe's first byte of a name: [A-Za-z_$.].
func irStart(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '$' || c == '.'
}

// checkedPath is the first path of calls, breadth first, from root to a
// function that checks the stack, or nil.
func checkedPath(defs map[string]def, calls map[string][]string, root string) []string {
	prev := map[string]string{root: ""}
	queue := []string{root}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if defs[name].checks() {
			var path []string
			for n := name; n != ""; n = prev[n] {
				path = append([]string{n}, path...)
			}
			return path
		}
		for _, callee := range calls[name] {
			if _, seen := prev[callee]; !seen {
				prev[callee] = name
				queue = append(queue, callee)
			}
		}
	}
	return nil
}

// definitions indexes a unit's functions by name, as cgen and the split
// write them: in C, a header at the start of a line ending " {" to the
// "}" alone on a line, or a definition on one line; in IR, a define.
func definitions(text string) map[string]def {
	defs := map[string]def{}
	lines := strings.SplitAfter(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\n")
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "/*") {
			continue
		}
		ir := strings.HasPrefix(line, "define ")
		switch {
		case strings.HasSuffix(line, " {"):
			name := defName(line, ir)
			if name == "" {
				continue
			}
			var b strings.Builder
			b.WriteString(lines[i])
			j := i + 1
			for ; j < len(lines); j++ {
				b.WriteString(lines[j])
				if lines[j] == "}\n" || lines[j] == "}" {
					break
				}
			}
			if _, dup := defs[name]; !dup {
				defs[name] = def{b.String(), ir}
			}
			i = j
		case !ir && strings.HasSuffix(line, " }") && strings.Contains(line, ") { "):
			// A bridge or a closure's thunk, on one line.
			if name := defName(line, false); name != "" {
				if _, dup := defs[name]; !dup {
					defs[name] = def{line + "\n", false}
				}
			}
		}
	}
	return defs
}

// defName is the name a definition's header line defines, or "" for a
// line that is not a function's (a struct's, an initializer's).
func defName(line string, ir bool) string {
	if ir {
		at := strings.Index(line, " @")
		if at < 0 {
			return ""
		}
		rest := line[at+2:]
		end := strings.IndexByte(rest, '(')
		if end <= 0 {
			return ""
		}
		return rest[:end]
	}
	// Leave out attributes, whose parentheses come before the name's,
	// and cgen's one macro call before a name, a @cpu function's
	// DX_CPU_TARGET("…"), which is one: read as the name, every such
	// function of a unit was one definition of that name, and the
	// checks here passed them by (#2451, syntax's review).
	for {
		a, at := -1, ""
		for _, open := range []string{"__attribute__((", "DX_CPU_TARGET("} {
			if i := strings.Index(line, open); i >= 0 && (a < 0 || i < a) {
				a, at = i, open
			}
		}
		if a < 0 {
			break
		}
		depth, j := 0, a+strings.IndexByte(at, '(')
		for ; j < len(line); j++ {
			if line[j] == '(' {
				depth++
			} else if line[j] == ')' {
				if depth--; depth == 0 {
					break
				}
			}
		}
		if j >= len(line) {
			return ""
		}
		line = line[:a] + line[j+1:]
	}
	name, at := firstCalled(line)
	if name == "" || strings.Contains(line[:at], "=") {
		return ""
	}
	return name
}

// firstCalled is the first name text calls, cCallRe's first match, and
// where it starts; "" when there is none.
func firstCalled(text string) (name string, at int) {
	for i := 0; i < len(text); {
		if !wordByte(text[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(text) && wordByte(text[j]) {
			j++
		}
		if c := text[i]; c < '0' || c > '9' {
			k := j
			for k < len(text) && (text[k] == ' ' || text[k] == '\t' || text[k] == '\n' || text[k] == '\r' || text[k] == '\f') {
				k++
			}
			if k < len(text) && text[k] == '(' {
				return text[i:j], i
			}
		}
		i = j
	}
	return "", 0
}

// NeedMark opens what cgen writes in the text of a @nopanic body (C's
// _np, IR's ll_ of the set): the need its entry checks, the stack the
// body and every call under it may take, and how many of the body's own
// frames that counts, n under @bound(n). cgen estimates the need from
// the source; MeasuredNeeds holds the compiled tree to it.
const NeedMark = "dx-np"

// markPrefix is the mark's text, and markC and markIR the line cgen
// writes it on (noPanicMark): a tab, a comment, in IR after a ";". A
// mark counts only there, at the start of a line, where no data of the
// program can put it: a C string never holds a raw newline (cgen escapes
// one), and an IR c"" writes it \0A. A string "dx-np need=1 depth=1"
// stopped every build with an internal error when the text anywhere
// counted (rename's review). Counted without a regexp, as a regexp's
// matches over a unit cost as much as the check it guards.
const (
	markPrefix = NeedMark + " need="
	markLeadC  = "\t/* "
	markLeadIR = "\t; /* "
	markC      = "\n" + markLeadC + markPrefix
	markIR     = "\n" + markLeadIR + markPrefix
	bodiesC    = "/* " + NeedMark + " bodies="
	bodiesIR   = "; " + NeedMark + " bodies="
)

// NeedLineC and NeedLineIR are the lines cgen writes at the top of a
// @nopanic body's text, C's and IR's, without their newline: the one
// source of the line the split reads, so that the two cannot drift
// apart (asm's review: a mark written one tab off was read as none, and
// every body went unchecked with every test passing).
func NeedLineC(need, depth int) string {
	return fmt.Sprintf("%s%s%d depth=%d */", markLeadC, markPrefix, need, depth)
}

func NeedLineIR(need, depth int) string {
	return fmt.Sprintf("%s%s%d depth=%d */", markLeadIR, markPrefix, need, depth)
}

// BodiesLineC and BodiesLineIR are a unit's first line where it holds
// @nopanic bodies: how many cgen marked, counted where it marks them.
// The split reads exactly that many marks in the unit, or fails: a body
// whose mark it cannot read is not taken as a unit without any.
func BodiesLineC(n int) string { return fmt.Sprintf("%s%d */", bodiesC, n) }

func BodiesLineIR(n int) string { return fmt.Sprintf("%s%d", bodiesIR, n) }

// CountMarks is how many marks text holds where the split reads them.
func CountMarks(text string) int { return countMarks(text) }

// declaredBodies is the count a unit's bodies line gives, ok false for a
// unit without one: a hand-written unit, or one with no @nopanic body.
func declaredBodies(text string) (n int, ok bool, err error) {
	for _, lead := range []string{bodiesC, bodiesIR} {
		at := strings.Index(text, lead)
		if at < 0 || (at > 0 && text[at-1] != '\n') {
			continue
		}
		rest := text[at+len(lead):]
		digits := rest
		if i := strings.IndexAny(rest, " \n"); i >= 0 {
			digits = rest[:i]
		}
		v, perr := strconv.Atoi(digits)
		if perr != nil || v < 0 || strings.Trim(digits, "0123456789") != "" {
			return 0, false, fmt.Errorf("internal: frame estimate: a unit's bodies line %q is not %sN", strings.SplitN(text[at:], "\n", 2)[0], lead)
		}
		return v, true, nil
	}
	return 0, false, nil
}

// countMarks is how many marks text holds, at their line.
func countMarks(text string) int {
	return strings.Count(text, markC) + strings.Count(text, markIR)
}

// parseMark reads the mark a body's text holds, need=N depth=D */,
// ok false for a text without one, and an error for a mark it cannot
// read whole: the check fails closed (asm's review: need=100x, need=-1,
// depth=one and a need past int64 read as no mark at all).
func parseMark(name, text string) (need, depth int64, ok bool, err error) {
	at := strings.Index(text, markC)
	n, ir := len(markC), false
	if at < 0 {
		if at = strings.Index(text, markIR); at < 0 {
			return 0, 1, false, nil
		}
		n, ir = len(markIR), true
	}
	rest := text[at+n:]
	end := strings.IndexByte(rest, '\n')
	if end < 0 {
		end = len(rest)
	}
	line := rest[:end]
	bad := fmt.Errorf("internal: frame estimate: %s's mark %q is not need=N depth=D */", name, NeedMark+" need="+line)
	ns, after, found := strings.Cut(line, " depth=")
	if !found {
		return 0, 0, false, bad
	}
	ds, tail, found := strings.Cut(after, " */")
	// In IR built with -g, the line carries its location after the
	// comment, ", !dbg !N", as every line the backend emits does.
	if ir {
		if loc, ok := strings.CutPrefix(tail, ", !dbg !"); ok && loc != "" && strings.Trim(loc, "0123456789") == "" {
			tail = ""
		}
	}
	if !found || strings.TrimSpace(tail) != "" {
		return 0, 0, false, bad
	}
	for _, digits := range []string{ns, ds} {
		if digits == "" || strings.Trim(digits, "0123456789") != "" {
			return 0, 0, false, bad
		}
	}
	need, err1 := strconv.ParseInt(ns, 10, 64)
	depth, err2 := strconv.ParseInt(ds, 10, 64)
	if err1 != nil || err2 != nil || depth < 1 {
		// A body counts its own frame once at least (asm's nit).
		return 0, 0, false, bad
	}
	return need, depth, true, nil
}

// MeasuredNeeds compares, for each body of texts that carries cgen's
// mark (NeedMark), the stack its tree takes as compiled with the need
// its entry checks, and is an internal error for a body whose tree takes
// more: the source estimate is under what the machine pays, and nothing
// below the entry checks again (#2418). A tree takes depth of the body's
// measured frames and the most any callee defined in texts takes, by
// the same rule, a callee's own depth its mark's, one without a mark
// (C's NAME_ni, a leaf) one frame. A function's frame is the largest of
// its copies in the report (its name, a .constprop, an .isra), with the
// pieces split out of it (.part, .cold) added; one with none was inlined
// whole into its callers, whose frames hold it, and a C body's entry is
// one: its frame stands for the body's. A mark in a text that no
// definition here holds is an internal error too: the check fails
// closed on a header it cannot read. A call is read by name, as CheckedReach reads it, and a
// callee defined in no text (a builtin, the runtime's) runs in the
// margin below the need, as it does below a checked function.
//
// It reads the frames of one compile, so a body's callees in a unit
// compiled apart count nothing here; a body of the set calls another's
// directly only within its own unit (cgen's noPanicDirect).
func MeasuredNeeds(frames []Frame, texts ...string) error {
	return MeasuredNeedsWithin(frames, 0, texts...)
}

// MeasuredNeedsWithin is MeasuredNeeds with within bytes of the margin
// below a check allowed over each need: Measure's allowance for a build
// under AddressSanitizer, whose redzones grow every frame past any source
// estimate, half the margin, as the split's threshold is.
func MeasuredNeedsWithin(frames []Frame, within int64, texts ...string) error {
	trees, err := measuredTrees(frames, texts)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(trees))
	for name := range trees {
		names = append(names, name)
	}
	sort.Strings(names)
	var why []string
	for _, name := range names {
		if tr := trees[name]; tr.took > tr.need+within {
			msg := fmt.Sprintf("%s's tree takes %d bytes of stack as compiled, over the %d its entry checks from the source", name, tr.took, tr.need)
			if within > 0 {
				msg += fmt.Sprintf(" and the %d of the margin allowed under AddressSanitizer", within)
			}
			why = append(why, msg)
		}
	}
	if len(why) > 0 {
		return fmt.Errorf("internal: frame estimate: %s", strings.Join(why, "; "))
	}
	return nil
}

// A tree is what MeasuredNeeds holds a marked body to: the stack its
// tree takes as compiled, and the need its entry checks.
type tree struct{ took, need int64 }

// measuredTrees is each marked body's tree, by name.
func measuredTrees(frames []Frame, texts []string) (map[string]tree, error) {
	// A copy of a function (the original, a .constprop, an .isra) stands
	// for it where it is called: the largest. A piece split out of it
	// (.part, .cold) runs under its frame: added (syntax's review).
	copies, parts := map[string]int64{}, map[string]int64{}
	for _, f := range frames {
		name := Source(f.Func)
		if rest := f.Func[len(name):]; strings.Contains(rest, ".part") || strings.Contains(rest, ".cold") {
			parts[name] += f.Bytes
		} else {
			copies[name] = max(copies[name], f.Bytes)
		}
	}
	size := map[string]int64{}
	for name, n := range copies {
		size[name] = n
	}
	for name, n := range parts {
		size[name] += n
	}
	defs, err := readDefs(texts)
	if err != nil {
		return nil, err
	}
	type marked struct{ need, depth int64 }
	marks := map[string]marked{}
	for name, d := range defs {
		need, depth, ok, err := parseMark(name, d.text)
		if err != nil {
			return nil, err
		}
		if ok {
			marks[name] = marked{need, depth}
		}
	}
	mark := func(name string) (need, depth int64, ok bool) {
		m, ok := marks[name]
		if !ok {
			return 0, 1, false
		}
		return m.need, m.depth, true
	}
	took := map[string]int64{}
	var walk func(name string) int64
	walk = func(name string) int64 {
		if v, ok := took[name]; ok {
			return v
		}
		// A cycle but a body's call of itself, which its depth counts:
		// the checker refuses one in the set, and a leaf has none.
		took[name] = 0
		_, depth, marked := mark(name)
		deepest := int64(0)
		for _, c := range callees(defs, name) {
			deepest = max(deepest, walk(c))
		}
		// A face it passes runs inside the call it is passed to, on top
		// of that callee's frames: counted over the deepest, which holds
		// whichever call that is (rename's review of #2485's faces).
		face := int64(0)
		for _, f := range faceRefs(defs, name, true) {
			face = max(face, walk(f))
		}
		deepest += face
		own := size[name]
		if entry, ok := strings.CutSuffix(name, "_np"); ok && marked && own == 0 {
			// A C body inlined whole into its entry, its frame there.
			own = size[entry]
		}
		v := depth*own + deepest
		took[name] = v
		return v
	}
	out := map[string]tree{}
	for name := range defs {
		if need, _, ok := mark(name); ok {
			out[name] = tree{took: walk(name), need: need}
		}
	}
	return out, nil
}

// readDefs indexes the definitions of texts by name, the first of a
// name kept, as CheckedReach and MeasuredNeeds read them, and fails
// closed on a @nopanic body it cannot read: a mark (NeedMark) in a
// text that no definition read here holds, or one read in a definition
// that is not named as a body is (C's _np, IR's ll_), a macro's name
// before the body's, as a @cpu body's DX_CPU_TARGET header once was,
// which both checks passed by (#2451, syntax's review).
func readDefs(texts []string) (map[string]def, error) {
	defs := map[string]def{}
	for i, text := range texts {
		found := definitions(text)
		marked := 0
		for name, d := range found {
			n := countMarks(d.text)
			if n > 0 && !(d.ir && strings.HasPrefix(name, "ll_")) && !(!d.ir && strings.HasSuffix(name, "_np")) && !isClosureCode(name, d.ir) {
				return nil, fmt.Errorf("internal: frame estimate: a @nopanic body's mark was read in a definition named %s, not a body's: a header the split cannot read", name)
			}
			marked += n
		}
		if want, ok, err := declaredBodies(text); err != nil {
			return nil, err
		} else if ok && want != countMarks(text) {
			return nil, fmt.Errorf("internal: frame estimate: unit %d of %d has %d @nopanic bodies, and the split reads %d marks in it: a mark it cannot read", i+1, len(texts), want, countMarks(text))
		}
		if n := countMarks(text); n != marked {
			return nil, fmt.Errorf("internal: frame estimate: unit %d of %d has %d @nopanic bodies marked, of which %d were read as definitions: a header the split cannot read", i+1, len(texts), n, marked)
		}
		for name, d := range found {
			if _, dup := defs[name]; !dup {
				defs[name] = d
			}
		}
	}
	return defs, nil
}
