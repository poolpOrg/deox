package cgen

import (
	"fmt"
	"strings"
)

// @clones functions (docs/simd.md, step 9). Where the unit has the
// target attribute on x86-64 (DX_CPU_KERNELS), the body is compiled
// once for the baseline and once for each level named, each a static
// function of its own, and the function itself forwards its arguments
// through a pointer to one of them. A constructor sets the pointer
// before main from what dx_cpu_x86_level says the CPU has: the copy
// for the highest level named that the CPU has, else the baseline's,
// which the pointer holds until then. It is not an ifunc, which only
// ELF has. Elsewhere the function is compiled once, as it is written.
// Under the LLVM backend the function stays in the C unit
// (llKeepsInC).

// clonesBody is the definition of an instance of a @clones function,
// whose definition for the baseline is text, under header.
func (g *Gen) clonesBody(inst *fnInst, header, text string) string {
	levels := g.info.Clones[inst.fn]
	if len(levels) == 0 || !strings.HasPrefix(text, header) {
		return text
	}
	name := inst.name
	at := strings.Index(header, " "+name+"(")
	if at < 0 {
		return text
	}
	// A copy's header: static, under its own name, with the target
	// attribute for a level.
	copyHeader := func(suffix, attr string) string {
		h := header[:at] + " " + name + suffix + "(" + header[at+len(name)+2:]
		if !strings.Contains(h[:at], "static ") {
			h = "static " + h
		}
		return attr + h
	}
	var b strings.Builder
	b.WriteString("#if DX_CPU_KERNELS && defined(__x86_64__)\n")
	b.WriteString(copyHeader("__base", "") + text[len(header):])
	for _, l := range levels {
		b.WriteString(copyHeader("__"+cloneSuffix(l), fmt.Sprintf("DX_CPU_TARGET(%q) ", "arch="+l)) + text[len(header):])
	}
	fmt.Fprintf(&b, "static __typeof__(%s__base) *%s__ptr = %s__base;\n", name, name, name)
	fmt.Fprintf(&b, "__attribute__((constructor)) static void %s__pick(void) {\n\tint level = dx_cpu_x86_level(NULL);\n", name)
	// The highest level first: levels are written in any order.
	for _, l := range sortedLevels(levels) {
		fmt.Fprintf(&b, "\tif (level >= %c) { %s__ptr = %s__%s; return; }\n", l[len(l)-1], name, name, cloneSuffix(l))
	}
	b.WriteString("}\n")
	var args []string
	sig := inst.sig
	if sig.Recv != nil {
		args = append(args, "self")
	}
	for _, p := range sig.Params {
		args = append(args, "p_"+sanitize(p.Name))
	}
	call := fmt.Sprintf("%s__ptr(%s)", name, strings.Join(args, ", "))
	switch {
	case isNever(sig.Result):
		fmt.Fprintf(&b, "%s {\n\t%s;\n\t__builtin_unreachable();\n}\n", header, call)
	case g.resultCType(sig) == "void":
		fmt.Fprintf(&b, "%s {\n\t%s;\n}\n", header, call)
	default:
		fmt.Fprintf(&b, "%s {\n\treturn %s;\n}\n", header, call)
	}
	b.WriteString("#else\n" + text + "#endif\n\n")
	return b.String()
}

// cloneSuffix is a level's part of a copy's name: x86-64-v3 is v3.
func cloneSuffix(level string) string {
	return level[strings.LastIndex(level, "-")+1:]
}

// sortedLevels are levels from the highest down.
func sortedLevels(levels []string) []string {
	out := append([]string(nil), levels...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] > out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
