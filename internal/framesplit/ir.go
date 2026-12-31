package framesplit

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// irLinkage is what may stand between "define" and a function's return
// type: its linkage, visibility, storage, calling convention, written
// as the LLVM backend writes them. A body takes none of them: it is
// internal, called only by its wrapper.
var irLinkage = map[string]bool{
	"private": true, "internal": true, "available_externally": true, "linkonce": true, "weak": true,
	"common": true, "appending": true, "extern_weak": true, "linkonce_odr": true, "weak_odr": true,
	"external": true, "default": true, "hidden": true, "protected": true, "dllimport": true,
	"dllexport": true, "dso_local": true, "dso_preemptable": true, "unnamed_addr": true,
	"local_unnamed_addr": true, "fastcc": true, "coldcc": true, "ccc": true, "preserve_mostcc": true,
}

// irRetAttrs are the attributes a return type may carry, which a ret
// instruction's type does not.
var irRetAttrs = map[string]bool{
	"zeroext": true, "signext": true, "noundef": true, "noalias": true, "nonnull": true, "inreg": true,
}

// SplitIR rewrites an LLVM IR module so that each function of fns is a
// wrapper and a body, as SplitC does for C. ip is the pointer-sized
// integer type ("i64" or "i32"); margin the hosted runtime's
// DX_STACK_MARGIN, against which the wrapper checks, as DX_FRAME_NEED does
// (deox.h). With free, the wrapper checks as deox_free.h's DX_FRAME_NEED
// does, against dx_stack_limit and dx_stack_margin, and margin is unused.
func SplitIR(src string, fns map[string]int64, ip string, margin int64, free bool) (string, map[string]int64, error) {
	return SplitIRWith(src, fns, ip, margin, free, nil)
}

// SplitIRWith is SplitIR, with the functions of a C unit linked into the
// module that have an inline copy there (SplitCLinked): the split bodies'
// calls of them are to their copies too, declared as the functions are.
func SplitIRWith(src string, fns map[string]int64, ip string, margin int64, free bool, linked map[string]bool) (string, map[string]int64, error) {
	names := make([]string, 0, len(fns))
	for n := range fns {
		names = append(names, n)
	}
	sort.Strings(names)
	bodies := map[string]int64{}
	inlined := map[string]bool{}
	used := map[string]bool{} // linked functions whose copies the bodies call
	for _, name := range names {
		need := fns[name]
		start, end, header, err := findIRDefinition(src, name)
		if err != nil {
			return "", nil, err
		}
		ret, params, attrs, err := splitIRHeader(header, name)
		if err != nil {
			return "", nil, err
		}
		body := name + BodySuffix
		bodyAttrs := attrs
		if !strings.Contains(" "+attrs+" ", " noinline ") {
			bodyAttrs = strings.TrimSpace(attrs + " noinline")
		}
		bodyAttrs = strings.ReplaceAll(" "+bodyAttrs+" ", " alwaysinline ", " ")
		// The attachments (!dbg !N) come after the attributes: an
		// attribute written after one, noinline added above, does not
		// parse.
		if md := irDbgAttach.FindAllString(bodyAttrs, -1); len(md) > 0 {
			bodyAttrs = strings.Join(strings.Fields(irDbgAttach.ReplaceAllString(bodyAttrs, "")+strings.Join(md, "")), " ")
		}
		def := src[start:end]
		bodyDef := "define internal " + ret + " @" + body + "(" + params + ") " + strings.TrimSpace(bodyAttrs) + " {" + def[len(header)+2:]
		// The function's debug information stays with its body, which
		// holds its code: a DISubprogram attached to two functions is
		// invalid, and clang drops a module's whole debug information
		// for it, every line of a -g trace with it (TestStackTrace).
		wrapHeader := irDbgAttach.ReplaceAllString(header, "")
		wrapper := irWrapper(wrapHeader, name, body, ret, params, need, ip, margin)
		if free {
			wrapper = irWrapperFree(wrapHeader, name, body, ret, params, need, ip)
		}
		inl := ""
		if irInlinable(src, header, attrs, def) {
			inlAttrs := strings.TrimSpace(strings.ReplaceAll(" "+attrs+" ", " noinline ", " ") + " alwaysinline")
			// available_externally: never emitted, so a call LLVM did
			// not inline is an undefined symbol at the link, naming the
			// copy (as DX_FRAME_COPY in C).
			inl = "define available_externally " + irCallConv(header, name) + ret + " @" + name + InlineSuffix + "(" + params + ") " + inlAttrs + " {" + def[len(header)+2:] + "\n"
			inlined[name] = true
		}
		src = src[:start] + inl + bodyDef + "\n" + wrapper + src[end:]
		bodies[body] = need
		bodies[name+allowanceKey] = WrapperAllowance(len(irArgs(params)))
	}
	// A split function's direct calls of another are to its inline copy,
	// as in SplitC: the callee's frame merges into the body's, which the
	// body's wrapper checks whole.
	for _, name := range names {
		start, end, header, err := findIRDefinition(src, name+BodySuffix)
		if err != nil {
			return "", nil, err
		}
		text := src[start+len(header) : end]
		for _, callee := range names {
			if inlined[callee] && callee != name {
				text = strings.ReplaceAll(text, " @"+callee+"(", " @"+callee+InlineSuffix+"(")
			}
		}
		for callee := range linked {
			if renamed := strings.ReplaceAll(text, " @"+callee+"(", " @"+callee+InlineSuffix+"("); renamed != text {
				text = renamed
				used[callee] = true
			}
		}
		src = src[:start+len(header)] + text + src[end:]
	}
	// The linked copies, declared as the functions they copy are.
	var decls []string
	for _, callee := range sortedKeys(used) {
		for _, line := range strings.Split(src, "\n") {
			if strings.HasPrefix(line, "declare ") && strings.Contains(line, " @"+callee+"(") {
				decls = append(decls, strings.Replace(line, " @"+callee+"(", " @"+callee+InlineSuffix+"(", 1))
				break
			}
		}
	}
	if len(decls) > 0 {
		src += "\n" + strings.Join(decls, "\n") + "\n"
	}
	if len(names) > 0 {
		src = irDeclare(src, ip, free)
	}
	return src, bodies, nil
}

// irCallConv is the calling convention a definition's header names, with
// a space after it, or "": the inline copy keeps it, as the call sites
// renamed to it name it.
func irCallConv(header, name string) string {
	i := strings.Index(header, " @"+name+"(")
	if i < 0 {
		return ""
	}
	for _, w := range strings.Fields(header[:i]) {
		switch w {
		case "fastcc", "coldcc", "tailcc", "preserve_mostcc", "preserve_allcc", "swiftcc":
			return w + " "
		}
	}
	return ""
}

// irInlinable says whether a function's IR may be copied and always
// inlined: not one marked noinline, optnone, naked or cold, by itself
// or its attribute group; not one with debug information, whose
// subprogram a copy would share; nor one holding inline assembly, an
// alloca sized at run time, or a call of the scrub. The prologue's own
// check reads llvm.stacksave, which inlines as well as any call.
func irInlinable(src, header, attrs, def string) bool {
	if strings.Contains(header, "!dbg") {
		return false
	}
	bad := []string{"noinline", "optnone", "naked", "cold"}
	for _, w := range strings.Fields(attrs) {
		for _, b := range bad {
			if w == b {
				return false
			}
		}
		if strings.HasPrefix(w, "#") {
			if i := strings.Index(src, "\nattributes "+w+" = {"); i >= 0 {
				line := src[i+1:]
				if j := strings.IndexByte(line, '\n'); j >= 0 {
					line = line[:j]
				}
				for _, b := range bad {
					if strings.Contains(line, " "+b+" ") || strings.Contains(line, "{ "+b+" ") {
						return false
					}
				}
			}
		}
	}
	if irDynamicAlloca.MatchString(def) {
		return false
	}
	for _, s := range []string{" asm ", "dx_scrub", "@llvm.frameaddress"} {
		if strings.Contains(def, s) {
			return false
		}
	}
	return true
}

// irDynamicAlloca matches an alloca whose count is a value, not a
// constant.
var irDynamicAlloca = regexp.MustCompile(`= alloca [^,\n]+, i\d+ %`)

// irDbgAttach is a definition's attachment of its DISubprogram.
var irDbgAttach = regexp.MustCompile(` !dbg ![0-9]+`)

// DefinesIR says whether the module src defines @name.
func DefinesIR(src, name string) bool {
	_, _, _, err := findIRDefinition(src, name)
	return err == nil
}

func findIRDefinition(src, name string) (start, end int, header string, err error) {
	at := 0
	for {
		i := strings.Index(src[at:], " @"+name+"(")
		if i < 0 {
			return 0, 0, "", fmt.Errorf("no definition of @%s in the module", name)
		}
		i += at
		ls := strings.LastIndexByte(src[:i], '\n') + 1
		le := strings.IndexByte(src[i:], '\n')
		if le < 0 {
			return 0, 0, "", fmt.Errorf("no definition of @%s in the module", name)
		}
		le += i
		line := src[ls:le]
		if strings.HasPrefix(line, "define ") && strings.HasSuffix(line, " {") {
			close := strings.Index(src[le:], "\n}\n")
			if close < 0 {
				return 0, 0, "", fmt.Errorf("@%s: its definition has no closing brace alone on a line", name)
			}
			return ls, le + close + 3, strings.TrimSuffix(line, " {"), nil
		}
		at = le
	}
}

// splitIRHeader reads "define [linkage...] RET @name(PARAMS) ATTRS".
func splitIRHeader(header, name string) (ret, params, attrs string, err error) {
	i := strings.Index(header, " @"+name+"(")
	if i < 0 {
		return "", "", "", fmt.Errorf("@%s: cannot read %q", name, header)
	}
	var keep []string
	for _, w := range strings.Fields(strings.TrimPrefix(header[:i], "define")) {
		if !irLinkage[w] {
			keep = append(keep, w)
		}
	}
	ret = strings.Join(keep, " ")
	open := i + len(name) + 2
	depth, j := 0, open
	for ; j < len(header); j++ {
		if header[j] == '(' {
			depth++
		} else if header[j] == ')' {
			depth--
			if depth == 0 {
				break
			}
		}
	}
	if j >= len(header) || ret == "" {
		return "", "", "", fmt.Errorf("@%s: cannot read %q", name, header)
	}
	return ret, header[open+1 : j], strings.TrimSpace(header[j+1:]), nil
}

// irArgs is a parameter list as a call's arguments: each parameter as
// written, its type, attributes and name.
func irArgs(params string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(params); i++ {
		switch params[i] {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}', '>':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(params[from:i]))
				from = i + 1
			}
		}
	}
	if p := strings.TrimSpace(params[from:]); p != "" {
		out = append(out, p)
	}
	return out
}

func irWrapper(header, name, body, ret, params string, need int64, ip string, margin int64) string {
	v := func(s string) string { return "%fs." + s }
	var b strings.Builder
	fmt.Fprintf(&b, "%s {\nentry:\n", header)
	fmt.Fprintf(&b, "\t%s = call ptr @llvm.stacksave.p0()\n", v("sp"))
	fmt.Fprintf(&b, "\t%s = ptrtoint ptr %s to %s\n", v("spi"), v("sp"), ip)
	fmt.Fprintf(&b, "\t%s = sub %s %s, %d\n", v("low"), ip, v("spi"), need)
	fmt.Fprintf(&b, "\t%s = call ptr @llvm.frameaddress.p0(i32 0)\n", v("fa"))
	fmt.Fprintf(&b, "\t%s = ptrtoint ptr %s to %s\n", v("fai"), v("fa"), ip)
	fmt.Fprintf(&b, "\t%s = load %s, ptr @dx_stack_mask\n", v("m"), ip)
	fmt.Fprintf(&b, "\t%s = xor %s %s, -1\n", v("nm"), ip, v("m"))
	fmt.Fprintf(&b, "\t%s = and %s %s, %s\n", v("base"), ip, v("fai"), v("nm"))
	fmt.Fprintf(&b, "\t%s = sub %s %s, %s\n", v("d"), ip, v("low"), v("base"))
	fmt.Fprintf(&b, "\t%s = icmp slt %s %s, %d\n", v("c"), ip, v("d"), margin)
	fmt.Fprintf(&b, "\tbr i1 %s, label %%fs.strip, label %%fs.call\nfs.strip:\n", v("c"))
	fmt.Fprintf(&b, "\t%s = call i32 @dx_stack_need_strip(%s %s)\n", v("s"), ip, v("low"))
	fmt.Fprintf(&b, "\t%s = icmp ne i32 %s, 0\n", v("o"), v("s"))
	fmt.Fprintf(&b, "\tbr i1 %s, label %%fs.over, label %%fs.call\nfs.over:\n\tcall void @dx_stack_overflow()\n\tunreachable\nfs.call:\n", v("o"))
	irCall(&b, body, ret, params)
	return b.String()
}

// irWrapperFree is irWrapper on the freestanding runtime: the body's
// frame below the stack pointer, against the limit the host set and the
// margin; a limit of 0 checks nothing (deox_free.h, DX_FRAME_NEED).
func irWrapperFree(header, name, body, ret, params string, need int64, ip string) string {
	v := func(s string) string { return "%fs." + s }
	var b strings.Builder
	fmt.Fprintf(&b, "%s {\nentry:\n", header)
	fmt.Fprintf(&b, "\t%s = call ptr @llvm.stacksave.p0()\n", v("sp"))
	fmt.Fprintf(&b, "\t%s = ptrtoint ptr %s to %s\n", v("spi"), v("sp"), ip)
	fmt.Fprintf(&b, "\t%s = load %s, ptr @dx_stack_limit\n", v("lim"), ip)
	fmt.Fprintf(&b, "\t%s = load %s, ptr @dx_stack_margin\n", v("mar"), ip)
	fmt.Fprintf(&b, "\t%s = add %s %s, %s\n", v("floor"), ip, v("lim"), v("mar"))
	fmt.Fprintf(&b, "\t%s = icmp ult %s %s, %s\n", v("under"), ip, v("spi"), v("floor"))
	fmt.Fprintf(&b, "\t%s = sub %s %s, %s\n", v("room"), ip, v("spi"), v("floor"))
	fmt.Fprintf(&b, "\t%s = icmp ult %s %s, %d\n", v("short"), ip, v("room"), need)
	fmt.Fprintf(&b, "\t%s = or i1 %s, %s\n", v("bad"), v("under"), v("short"))
	fmt.Fprintf(&b, "\t%s = icmp ne %s %s, 0\n", v("set"), ip, v("lim"))
	fmt.Fprintf(&b, "\t%s = and i1 %s, %s\n", v("c"), v("set"), v("bad"))
	fmt.Fprintf(&b, "\tbr i1 %s, label %%fs.over, label %%fs.call\nfs.over:\n\tcall void @dx_stack_overflow()\n\tunreachable\nfs.call:\n", v("c"))
	irCall(&b, body, ret, params)
	return b.String()
}

// irCall writes the wrapper's call of its body and its return.
func irCall(b *strings.Builder, body, ret, params string) {
	v := func(s string) string { return "%fs." + s }
	call := "call " + ret + " @" + body + "(" + strings.Join(irArgs(params), ", ") + ")"
	bare := irBareType(ret)
	if bare == "void" {
		fmt.Fprintf(b, "\t%s\n\tret void\n}\n", call)
	} else {
		fmt.Fprintf(b, "\t%s = %s\n\tret %s %s\n}\n", v("r"), call, bare, v("r"))
	}
}

// irBareType is a return type without its attributes.
func irBareType(ret string) string {
	var keep []string
	for _, w := range strings.Fields(ret) {
		if irRetAttrs[w] || strings.HasPrefix(w, "dereferenceable") || strings.HasPrefix(w, "align") {
			continue
		}
		keep = append(keep, w)
	}
	return strings.Join(keep, " ")
}

// irDeclare adds what the wrappers call and read, where the module does
// not declare or define it already.
func irDeclare(src, ip string, free bool) string {
	has := func(sym string) bool {
		for _, line := range strings.Split(src, "\n") {
			if (strings.HasPrefix(line, "declare ") || strings.HasPrefix(line, "define ")) && strings.Contains(line, " "+sym+"(") {
				return true
			}
		}
		return false
	}
	var add []string
	decls := []struct{ sym, decl string }{
		{"@llvm.stacksave.p0", "declare ptr @llvm.stacksave.p0()"},
		{"@dx_stack_overflow", "declare void @dx_stack_overflow()"},
	}
	globals := []struct{ sym, decl string }{{"@dx_stack_mask", "@dx_stack_mask = external hidden global " + ip}}
	if free {
		globals = []struct{ sym, decl string }{
			{"@dx_stack_limit", "@dx_stack_limit = external hidden global " + ip},
			{"@dx_stack_margin", "@dx_stack_margin = external hidden constant " + ip},
		}
	} else {
		decls = append(decls,
			struct{ sym, decl string }{"@llvm.frameaddress.p0", "declare ptr @llvm.frameaddress.p0(i32)"},
			struct{ sym, decl string }{"@dx_stack_need_strip", "declare i32 @dx_stack_need_strip(" + ip + ")"})
	}
	for _, d := range decls {
		if !has(d.sym) {
			add = append(add, d.decl)
		}
	}
	for _, g := range globals {
		if !strings.Contains(src, g.sym+" = ") {
			add = append(add, g.decl)
		}
	}
	if len(add) == 0 {
		return src
	}
	return src + "\n" + strings.Join(add, "\n") + "\n"
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
