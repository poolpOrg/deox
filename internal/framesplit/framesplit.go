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
	"maps"
	"sort"
	"strconv"
	"strings"
)

// BodySuffix is appended to a split function's name to name its body.
const BodySuffix = "__dxbody"

// WrapperMax is the largest frame a split function's wrapper may have
// before its parameters: WrapperAllowance adds theirs.
const WrapperMax = 512

// WrapperAllowance is the largest frame the wrapper of a function of n
// parameters may have: WrapperMax, and 16 bytes a parameter, which at
// -O0 the compiler may keep a slot for and pass on in an area of its
// own.
func WrapperAllowance(n int) int64 { return WrapperMax + 16*int64(n) }

// SanitizedWrappers is bodies with each wrapper's allowance raised to
// threshold when args compile with AddressSanitizer (-fsanitize=address,
// kernel-address, hwaddress or kernel-hwaddress, unless a later
// -fno-sanitize= takes it out). Its body takes the wrapper's by-value
// parameters by address, and ASan gives each such parameter a copy in
// the wrapper's frame, between redzones: std/net/quic's client_machine,
// a ClientConfig and a function taken by value, had a wrapper of 832
// bytes against the 592 of its five parameters (#2439). The allowance
// keeps the split cheap (TestStackUse), which an instrumented build
// does not measure; what keeps it sound is that the wrapper's frame,
// taken before its check, fits in the margin below the check as any
// function's that is not split does, and the threshold holds that.
// Without such a sanitizer it is bodies itself.
func SanitizedWrappers(bodies map[string]int64, args []string, threshold int64) map[string]int64 {
	if !AddressSanitized(args) {
		return bodies
	}
	out := maps.Clone(bodies)
	for name := range bodies {
		if fn, ok := strings.CutSuffix(name, BodySuffix); ok {
			out[fn+allowanceKey] = threshold
		}
	}
	return out
}

// AddressSanitized says whether args compile with AddressSanitizer:
// -fsanitize=address, kernel-address, hwaddress or kernel-hwaddress,
// unless a later -fno-sanitize= takes it out.
func AddressSanitized(args []string) bool {
	asan := false
	for _, a := range args {
		v, on := strings.CutPrefix(a, "-fsanitize=")
		if !on {
			if v, on = strings.CutPrefix(a, "-fno-sanitize="); on {
				on = false
			} else {
				continue
			}
		}
		for _, s := range strings.Split(v, ",") {
			switch {
			case s == "address" || s == "kernel-address" || s == "hwaddress" || s == "kernel-hwaddress":
				asan = on
			case s == "all" && !on:
				// -fno-sanitize=all; gcc and clang refuse -fsanitize=all.
				asan = false
			}
		}
	}
	return asan
}

// allowanceKey marks, in a split's map of bodies, a wrapper's allowance
// (WrapperAllowance) under the function's name: a key no C or IR name
// can be.
const allowanceKey = "\x00wrapper"

// Rounds is how many times a build measures, splits and compiles again
// before a frame still over its limit is an error.
const Rounds = 4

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
	Limit   int64
	Body    bool // a split body, whose limit is its own frame and half the margin
	Wrapper bool // a split function's wrapper
}

func (o Over) String() string {
	what := "a function that is not split"
	if o.Body {
		what = "a split body"
	} else if o.Wrapper {
		what = "a split function's wrapper"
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
		if strings.HasSuffix(Source(f.Func), InlineSuffix) {
			// An inline copy: one with no definition of its own
			// (DX_FRAME_COPY, available_externally) is never in the
			// report, and the whole-bitcode path's, which has one, is
			// never called (CopiesCalled).
			continue
		}
		need, body := bodies[Source(f.Func)]
		_, wrapper := bodies[Source(f.Func)+BodySuffix]
		limit := threshold
		switch {
		case body:
			// What a body may grow past the frame its wrapper checks: as
			// much as a function that is not split may have, half the
			// margin. A copy inlined into it, or a build that merges
			// less, makes it larger, and it is split again with the
			// frame it has (Measure).
			limit = need + threshold
		case wrapper:
			// A wrapper adds a few words to the stack, never a frame: a
			// by-value operand or result copied through it would make
			// the split cost what it splits (TestStackUse). Its own
			// arguments may need an area at -O0, where nothing is a tail
			// call: a word or two each (WrapperAllowance). Never more
			// than a function that is not split may have.
			limit = WrapperMax
			if a, ok := bodies[Source(f.Func)+allowanceKey]; ok {
				limit = a
			}
			limit = min(limit, threshold)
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
			out = append(out, Over{Frame: f, Limit: limit, Body: body, Wrapper: wrapper && !body})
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
	src, bodies, _, err := splitC(src, fns, false)
	return src, bodies, err
}

// SplitCLinked is SplitC for a unit linked into an IR module as bitcode
// (the driver's whole-bitcode path): it also returns the functions that
// have an inline copy, which the module's split bodies call too
// (SplitIRWith). The copies are DX_FRAME_COPY_LINKED, definitions of
// their own, as clang drops an inline-only one the unit does not use
// before the module is linked to it: the caller checks the object with
// CopiesCalled.
func SplitCLinked(src string, fns map[string]int64) (string, map[string]int64, map[string]bool, error) {
	return splitC(src, fns, true)
}

func splitC(src string, fns map[string]int64, linked bool) (string, map[string]int64, map[string]bool, error) {
	names := make([]string, 0, len(fns))
	for n := range fns {
		names = append(names, n)
	}
	sort.Strings(names)
	bodies := map[string]int64{}
	inlined := map[string]string{} // a function with an inline copy: its prototype
	for _, name := range names {
		need := fns[name]
		start, end, header, err := findDefinition(src, name)
		if err != nil {
			return "", nil, nil, err
		}
		ret, params, err := splitHeader(header, name)
		if err != nil {
			return "", nil, nil, err
		}
		args, err := paramNames(params)
		if err != nil {
			return "", nil, nil, fmt.Errorf("%s: %v", name, err)
		}
		body := name + BodySuffix
		def := src[start:end]
		// A structure passed by value is passed on by its address: the
		// body reads the wrapper's own argument, where the caller put it,
		// through a name that stands for it, and nothing is copied. A
		// wrapper that passed it on by value copied it into its own frame
		// where the compiler made no tail call (gcc's, for a parameter
		// on the stack), and the split cost what it splits.
		bodyParams, callArgs, aliases := byAddress(params, args)
		bodyText := def[len(header):]
		for _, a := range aliases {
			bodyText = renameUses(bodyText, a, "(*"+ParamPrefix+a+")")
		}
		bodyDef := "static DX_FRAME_BODY " + ret + " " + body + "(" + bodyParams + ")" + bodyText
		call := body + "(" + strings.Join(callArgs, ", ") + ")"
		stmt := "\treturn " + call + ";\n"
		if strings.TrimSpace(ret) == "void" {
			stmt = "\t" + call + ";\n"
		}
		wrapper := header + " {\n\tDX_FRAME_NEED(" + strconv.FormatInt(need, 10) + ");\n" + stmt + "}\n"
		inl := ""
		if inlinableC(header, def) {
			// DX_FRAME_COPY (deox.h): never a definition of its own, so
			// a call that was not inlined fails the build. In the
			// whole-bitcode path, DX_FRAME_COPY_LINKED, a definition the
			// IR module can inline, whose calls the driver looks for in
			// the object's relocations (SplitCLinked, CopiesCalled).
			macro := "DX_FRAME_COPY "
			if linked {
				macro = "DX_FRAME_COPY_LINKED "
			}
			proto := macro + ret + " " + name + InlineSuffix + "(" + params + ")"
			inl = proto + def[len(header):] + "\n"
			inlined[name] = proto + ";\n"
		}
		src = src[:start] + inl + bodyDef + "\n" + wrapper + src[end:]
		bodies[body] = need
		bodies[name+allowanceKey] = WrapperAllowance(len(args))
	}
	// A split function's direct calls of another are to its inline copy:
	// the callee's frame merges into the body's, as it did before the
	// split, and the body's wrapper checks the whole of it. Each copy
	// calls the others by their wrapper, so no inlining recurses.
	for _, name := range names {
		start, end, header, err := findDefinition(src, name+BodySuffix)
		if err != nil {
			return "", nil, nil, err
		}
		text := src[start+len(header) : end]
		var protos []string
		for _, callee := range names {
			proto, ok := inlined[callee]
			if !ok || callee == name {
				continue
			}
			if renamed := renameCalls(text, callee, callee+InlineSuffix); renamed != text {
				text = renamed
				protos = append(protos, proto)
			}
		}
		// The copies' prototypes before the body, which may come
		// before their definitions.
		src = src[:start] + strings.Join(protos, "") + src[start:start+len(header)] + text + src[end:]
	}
	has := map[string]bool{}
	for name := range inlined {
		has[name] = true
	}
	return src, bodies, has, nil
}

// renameUses replaces in a body's text each use of the variable name by
// to: the identifier, whole, outside comments, line directives, string
// and character literals, and not a member (after "." or "->"), which a structure's field of the
// same name is (net/quic's f_.p_setup beside its parameter p_setup).
func renameUses(text, name, to string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case strings.HasPrefix(text[i:], "//") || strings.HasPrefix(text[i:], "#line"):
			// A comment, or a line directive, to its line's end.
			j := strings.IndexByte(text[i:], '\n')
			if j < 0 {
				j = len(text) - i
			}
			b.WriteString(text[i : i+j])
			i += j
		case strings.HasPrefix(text[i:], "/*"):
			j := strings.Index(text[i+2:], "*/")
			if j < 0 {
				j = len(text) - i - 4
			}
			b.WriteString(text[i : i+j+4])
			i += j + 4
		case c == '"' || c == '\'':
			// A literal, copied whole.
			j := i + 1
			for j < len(text) && text[j] != c {
				if text[j] == '\\' {
					j++
				}
				j++
			}
			if j < len(text) {
				j++
			}
			b.WriteString(text[i:j])
			i = j
		case isIdent(c) && (i == 0 || !isIdent(text[i-1])):
			j := i
			for j < len(text) && isIdent(text[j]) {
				j++
			}
			word := text[i:j]
			member := i > 0 && text[i-1] == '.' || i > 1 && text[i-2:i] == "->"
			if word == name && !member {
				b.WriteString(to)
			} else {
				b.WriteString(word)
			}
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// ParamPrefix names a split body's parameter that holds the address of a
// structure the wrapper was passed by value.
const ParamPrefix = "dxfp_"

// byAddress returns a body's parameter list, the wrapper's arguments to
// it, and the names of the parameters passed by address: a structure
// type of the generated code (dxt_...) passed by value.
func byAddress(params string, names []string) (string, []string, []string) {
	parts := splitParamList(params)
	if len(parts) != len(names) {
		return params, names, nil
	}
	var out, args, aliases []string
	for i, part := range parts {
		p := strings.TrimSpace(part)
		typ := strings.TrimSpace(strings.TrimSuffix(p, names[i]))
		if strings.HasPrefix(typ, "dxt_") && !strings.ContainsAny(typ, "*[(") {
			out = append(out, typ+" *restrict "+ParamPrefix+names[i])
			args = append(args, "&"+names[i])
			aliases = append(aliases, names[i])
			continue
		}
		out = append(out, p)
		args = append(args, names[i])
	}
	return strings.Join(out, ", "), args, aliases
}

// splitParamList splits a C parameter list at its commas outside
// brackets and parentheses.
func splitParamList(params string) []string {
	p := strings.TrimSpace(params)
	if p == "" || p == "void" {
		return nil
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
	return append(parts, p[from:])
}

// InlineSuffix names a split function's inline copy: its code as it was,
// always inlined, which the other split functions' bodies call (SplitC,
// SplitIR).
const InlineSuffix = "__dxinl"

// inlinableC says whether a function's C may be copied and always
// inlined: not one written @noinline or cold, nor one whose frame is
// marked or measured for the scrub (DX_SCRUB_*), sized at run time, or
// holding inline assembly, whose labels would be defined twice.
func inlinableC(header, def string) bool {
	if strings.Contains(header, "noinline") || strings.Contains(header, "cold") {
		return false
	}
	for _, s := range []string{"DX_SCRUB", "__asm__", "asm(", "asm volatile", "alloca", "setjmp", "va_start"} {
		if strings.Contains(def, s) {
			return false
		}
	}
	return true
}

// renameCalls replaces the calls of from in text by calls of to: from
// followed by "(", as a whole identifier.
func renameCalls(text, from, to string) string {
	var b strings.Builder
	for {
		i := strings.Index(text, from+"(")
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		if i > 0 && isIdent(text[i-1]) {
			b.WriteString(text[:i+len(from)])
			text = text[i+len(from):]
			continue
		}
		b.WriteString(text[:i])
		b.WriteString(to)
		text = text[i+len(from):]
	}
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
