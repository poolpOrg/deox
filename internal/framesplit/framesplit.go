// Package framesplit reads the C compiler's report of each function's
// frame (-fstack-usage) and splits a function whose frame is too large
// for the prologue check into a small checking wrapper and a body that
// is never inlined (#2358).
//
// The prologue check of every function measures the stack pointer once
// its frame is made. A frame larger than the room the check keeps below
// it (half the margin) is not safe that way: the compiler may write into
// the new frame (a spill, an argument's copy, a stack-clash probe) before
// the check runs, and a frame larger than a whole stack wraps the check
// on hosted targets. Such a function keeps its name, linkage and
// signature as the wrapper, which checks that the body's frame fits
// before the body exists and then calls it: every table, closure, export
// and task entry that holds the function's address reaches the wrapper,
// and only the wrapper calls the body, whose name is new.
//
// The frame the body is given is the compiler's own number for it, read
// from the report of a compile of the same unit with the same flags.
// Splitting changes what is inlined where, so a build measures again
// after it splits, up to a bounded number of rounds (Rounds).
package framesplit

import (
	"bufio"
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// BodySuffix is appended to a split function's name to name its body.
const BodySuffix = "__dxbody"

// Rounds is how many times a build measures, splits and compiles again
// before a frame still over its limit is an error.
const Rounds = 3

// Frame is one line of a -fstack-usage report.
type Frame struct {
	Func    string // the function's name, as the object names it
	Where   string // file:line[:column], as the compiler gave it
	Bytes   int64
	Dynamic bool // the frame's size is decided at run time
	Bounded bool // ... within the Bytes given
}

// Parse reads a .su report: one line per function, "file:line[:col]:name",
// a tab, the bytes, a tab, the qualifiers (static, dynamic, bounded).
func Parse(data []byte) ([]Frame, error) {
	var out []Frame
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 3 {
			return nil, fmt.Errorf("stack usage line %d: %q is not three tab-separated fields", n, line)
		}
		loc := parts[0]
		i := strings.LastIndexByte(loc, ':')
		if i < 0 {
			return nil, fmt.Errorf("stack usage line %d: no function name in %q", n, loc)
		}
		bytes, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("stack usage line %d: %v", n, err)
		}
		q := parts[2]
		out = append(out, Frame{
			Func:    loc[i+1:],
			Where:   loc[:i],
			Bytes:   bytes,
			Dynamic: strings.Contains(q, "dynamic"),
			Bounded: strings.Contains(q, "bounded"),
		})
	}
	return out, sc.Err()
}

// ScrubPad is DX_SCRUB_PAD (deox_core.h): the pad a scrub entry puts
// below its frame, the only stack allocation of generated code whose
// length the compiler is not given, which makes its frame "dynamic".
const ScrubPad = 512

// Source is the function of the C a reported name stands for: gcc names
// the clones it makes of a function after it, with a suffix after a dot
// (.constprop.0, .isra.0, .part.0, .cold), which a C name cannot have.
// Splitting the function splits its clones, since a body is never cloned
// (DX_FRAME_BODY).
func Source(name string) string {
	if i := strings.IndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return name
}

// Exempt names the functions whose frame is dynamic by design and is
// allowed as such, with why.
var Exempt = map[string]string{
	// The stack scrub writes zeros below the stack pointer on purpose,
	// down to a floor the stack's own limit sets (dx_scrub_floor): it is
	// kept out of line so that the functions that scrub stay static.
	"dx_scrub_below": "the stack scrub, which writes below the stack pointer to the stack's own floor",
}

// Over is a function whose frame exceeds its limit.
type Over struct {
	Frame
	Limit int64
	Body  bool // a split body, whose limit is its own frame and the margin
}

func (o Over) String() string {
	what := "a function that is not split"
	if o.Body {
		what = "a split body"
	}
	if o.Dynamic && !o.Bounded {
		return fmt.Sprintf("%s (%s) has a frame of %d bytes and a scrub pad of %d, over the %d of %s", o.Func, o.Where, o.Bytes, ScrubPad, o.Limit, what)
	}
	return fmt.Sprintf("%s (%s) has a frame of %d bytes, over the %d of %s", o.Func, o.Where, o.Bytes, o.Limit, what)
}

// Check returns the frames over their limits: threshold for a function
// that is not split, its recorded frame and margin for a split body
// (bodies maps a body's name to the frame it was split with).
func Check(frames []Frame, threshold, margin int64, bodies map[string]int64) []Over {
	var out []Over
	for _, f := range frames {
		if _, ok := Exempt[Source(f.Func)]; ok {
			continue
		}
		need, body := bodies[Source(f.Func)]
		limit := threshold
		if body {
			limit = need + margin
		}
		bytes := f.Bytes
		if f.Dynamic && !f.Bounded {
			// The one array whose length the compiler is not told is a
			// scrub entry's pad below its frame (deox_core.h,
			// DX_SCRUB_BELOW): ScrubPad bytes, hidden from the
			// optimiser so that it stays (TestFrameDynamicIsScrubPad).
			bytes += ScrubPad
		}
		if bytes > limit {
			out = append(out, Over{Frame: f, Limit: limit, Body: body})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Func < out[j].Func })
	return out
}

// SplitC rewrites the C of a unit so that each function of fns (its
// name, and the frame its body needs) is a wrapper and a body. A
// function's definition is found as cgen writes it: its header on one
// line ending " {", its parameters named. It returns the unit and the
// bodies made, by name; an error for a function it cannot find or whose
// header it cannot read, which the caller reports as an internal one.
func SplitC(src string, fns map[string]int64) (string, map[string]int64, error) {
	names := make([]string, 0, len(fns))
	for n := range fns {
		names = append(names, n)
	}
	sort.Strings(names)
	bodies := map[string]int64{}
	for _, name := range names {
		need := fns[name]
		start, end, header, err := findDefinition(src, name)
		if err != nil {
			return "", nil, err
		}
		ret, params, err := splitHeader(header, name)
		if err != nil {
			return "", nil, err
		}
		args, err := paramNames(params)
		if err != nil {
			return "", nil, fmt.Errorf("%s: %v", name, err)
		}
		body := name + BodySuffix
		def := src[start:end]
		bodyDef := "static DX_FRAME_BODY " + ret + " " + body + "(" + params + ")" + def[len(header):]
		call := body + "(" + strings.Join(args, ", ") + ")"
		stmt := "\treturn " + call + ";\n"
		if strings.TrimSpace(ret) == "void" {
			stmt = "\t" + call + ";\n"
		}
		wrapper := header + " {\n\tDX_FRAME_NEED(" + strconv.FormatInt(need, 10) + ");\n" + stmt + "}\n"
		src = src[:start] + bodyDef + "\n" + wrapper + src[end:]
		bodies[body] = need
	}
	return src, bodies, nil
}

// findDefinition finds the function name's definition, at the start of
// a line as cgen writes one: a line holding name( and ending in " {", up
// to the "}" alone on a line that closes it; or a definition on one line,
// "RET name(PARAMS) { BODY }", as the LLVM backend writes its C bridges
// and closure thunks. It returns the definition's span and its header.
func findDefinition(src, name string) (start, end int, header string, err error) {
	at := 0
	for {
		i := strings.Index(src[at:], " "+name+"(")
		if i < 0 {
			return 0, 0, "", fmt.Errorf("no definition of %s in the unit", name)
		}
		i += at
		ls := strings.LastIndexByte(src[:i], '\n') + 1
		le := strings.IndexByte(src[i:], '\n')
		if le < 0 {
			return 0, 0, "", fmt.Errorf("no definition of %s in the unit", name)
		}
		le += i
		line := src[ls:le]
		// A definition starts its line; a call in a body is indented.
		top := line != "" && line[0] != ' ' && line[0] != '\t' && !strings.HasPrefix(line, "//") && !strings.HasPrefix(line, "#")
		if top && strings.HasSuffix(line, " {") {
			close := strings.Index(src[le:], "\n}\n")
			if close < 0 {
				return 0, 0, "", fmt.Errorf("%s: its definition has no closing brace alone on a line", name)
			}
			return ls, le + close + 3, strings.TrimSuffix(line, " {"), nil
		}
		if top && strings.HasSuffix(line, " }") {
			// The parenthesis that closes name's own parameters, followed
			// by the body: not a call of name inside another's body.
			open := i - ls + 1 + len(name)
			depth, j := 0, open
			for ; j < len(line); j++ {
				if line[j] == '(' {
					depth++
				} else if line[j] == ')' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			if j < len(line) && strings.HasPrefix(line[j:], ") { ") {
				return ls, le + 1, line[:j+1], nil
			}
		}
		at = le
	}
}

// splitHeader returns a header's return type (its storage class and
// attributes left out) and its parameter list.
func splitHeader(header, name string) (ret, params string, err error) {
	i := strings.Index(header, " "+name+"(")
	if i < 0 {
		return "", "", fmt.Errorf("%s: cannot read its header %q", name, header)
	}
	open := i + len(name) + 1
	depth, j := 0, open
	for ; j < len(header); j++ {
		switch header[j] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 {
			break
		}
	}
	if j >= len(header) || strings.TrimSpace(header[j+1:]) != "" {
		return "", "", fmt.Errorf("%s: cannot read the parameters of %q", name, header)
	}
	params = header[open+1 : j]
	ret = stripLinkage(header[:i])
	if ret == "" {
		return "", "", fmt.Errorf("%s: no return type in %q", name, header)
	}
	return ret, params, nil
}

// stripLinkage drops what makes a declaration a definition of a given
// kind, leaving the type: static, extern, inline, the runtime's linkage
// macros, and attributes.
func stripLinkage(s string) string {
	for {
		i := strings.Index(s, "__attribute__((")
		if i < 0 {
			break
		}
		depth, j := 0, i+len("__attribute__")
		for ; j < len(s); j++ {
			if s[j] == '(' {
				depth++
			} else if s[j] == ')' {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		if j >= len(s) {
			break
		}
		s = s[:i] + s[j+1:]
	}
	var keep []string
	for _, w := range strings.Fields(s) {
		switch w {
		case "static", "extern", "inline", "__inline__":
			continue
		}
		if strings.HasPrefix(w, "DX_") && strings.ToUpper(w) == w {
			continue
		}
		keep = append(keep, w)
	}
	return strings.Join(keep, " ")
}

// paramNames returns the names of a C parameter list's parameters, in
// order: the last identifier of each, outside brackets and parentheses.
func paramNames(params string) ([]string, error) {
	p := strings.TrimSpace(params)
	if p == "" || p == "void" {
		return nil, nil
	}
	var parts []string
	depth, from := 0, 0
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, p[from:i])
				from = i + 1
			}
		}
	}
	parts = append(parts, p[from:])
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "..." {
			return nil, fmt.Errorf("a variadic function cannot be split")
		}
		if strings.Contains(part, "(*") {
			return nil, fmt.Errorf("a parameter of function pointer type (%q) is not read", part)
		}
		if k := strings.IndexByte(part, '['); k >= 0 {
			part = part[:k]
		}
		end := len(part)
		start := end
		for start > 0 && isIdent(part[start-1]) {
			start--
		}
		if start == end {
			return nil, fmt.Errorf("no name in parameter %q", part)
		}
		names = append(names, part[start:end])
	}
	return names, nil
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
