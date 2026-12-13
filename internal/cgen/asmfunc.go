package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// A whole function in assembly (docs/asm.md, #963):
//
//	extern "c" fn ctx_switch(from: *mut Ctx, to: *Ctx) asm { amd64 { ... } }
//
// is emitted as a top-level __asm__ in the unit of its package: the
// symbol's directives, its label, and the template of the target's
// block, line for line. Nothing else: no prologue, no epilogue, no
// stack check, no return. Callers reach it as they reach any extern
// "c" function, by the prototype its declaration gives.
//
// A top-level assembly and not __attribute__((naked)): the first is
// read the same by gcc and clang on every target, and is exactly what
// was written.

// asmFuncArches are the architectures whose functions in assembly are
// emitted so far, with the alignment of a function's first instruction
// as a power of two.
var asmFuncArches = map[string]int{"amd64": 4, "arm64": 2, "riscv64": 2, "386": 4, "arm": 1, "riscv32": 2}

// asmFuncRefusal says why a function written in assembly is not
// emitted for this build yet, or "".
func (g *Gen) asmFuncRefusal(d *ast.FuncDecl) string {
	arch := g.info.Target.Resolve().Arch
	if d.Extern != "c" && d.Extern != "interrupt" {
		return fmt.Sprintf("%s is written in assembly with no convention the compiler emits", d.Name)
	}
	if _, ok := asmFuncArches[arch]; !ok {
		return fmt.Sprintf("%s is written in assembly, which is compiled for amd64, arm64, riscv64, 386, arm and riscv32 and not for %s: keep it in a .S file beside the program", d.Name, arch)
	}
	return ""
}

// asmFuncs is the top-level assembly of the functions written in
// assembly that this unit holds: its package's, or every package's in
// a build of one unit.
func (g *Gen) asmFuncs() string {
	arch := g.info.Target.Resolve().Arch
	var sb strings.Builder
	for _, p := range g.info.Packages {
		if g.pkg != nil && p != g.pkg {
			continue
		}
		for _, di := range g.info.Decls[p] {
			d, ok := di.Decl.(*ast.FuncDecl)
			if !ok || d.Asm == nil || g.asmFuncRefusal(d) != "" {
				continue
			}
			var block *ast.AsmBlock
			for _, b := range d.Asm.Blocks {
				if b.Arch == arch {
					block = b
				}
			}
			if block == nil {
				continue // refused by the checker
			}
			if sb.Len() == 0 {
				// The symbol as the C compiler spells it: a leading
				// underscore on Apple's systems.
				sb.WriteString("#if defined(__APPLE__)\n#define DX_FN_SYM(x) \"_\" #x\n#else\n#define DX_FN_SYM(x) #x\n#endif\n")
				if arch == "amd64" || arch == "386" {
					// The templates are Intel's syntax, and the unit is
					// compiled with -masm=intel (AsmFlags). gcc then reads
					// the whole unit so, a top-level assembly included,
					// and must be left so. clang gives the flag to the
					// assembly inside functions; older ones read a
					// top-level assembly as AT&T's whatever the flag, so
					// the text says what it is, and for clang says AT&T's
					// again after it.
					sb.WriteString("#define DX_ASM_INTEL \".intel_syntax noprefix\\n\"\n#if defined(__clang__)\n#define DX_ASM_END \".att_syntax prefix\\n\"\n#else\n#define DX_ASM_END \"\"\n#endif\n")
				}
			}
			x86 := arch == "amd64" || arch == "386"
			pop := false
			fmt.Fprintf(&sb, "/* %s: a function written in assembly */\n", d.Name)
			fmt.Fprintf(&sb, "%s __asm__(\n", AsmMark)
			if x86 {
				sb.WriteString("\tDX_ASM_INTEL\n")
			}
			if sec, ok := checker.AttrString(d.Attrs, "section"); ok && hasAttrNamed(d.Attrs, "section") {
				// @section: allocated and executable, as .text is.
				fmt.Fprintf(&sb, "\t%s\n", cString(fmt.Sprintf(".pushsection %s, \"ax\"\n", sec)))
				pop = true
			} else {
				sb.WriteString("\t\".text\\n\"\n")
			}
			if arch == "arm" {
				// Every arm target is Thumb, a Cortex-M's only code: the
				// symbol is marked a Thumb function, so that its address
				// has the bit a branch to it needs.
				sb.WriteString("\t\".syntax unified\\n\"\n\t\".thumb\\n\"\n")
				fmt.Fprintf(&sb, "\t\".thumb_func\\n\"\n\t\".type \" DX_FN_SYM(%s) \", %%function\\n\"\n", d.Name)
			}
			fmt.Fprintf(&sb, "\t\".globl \" DX_FN_SYM(%s) \"\\n\"\n", d.Name)
			fmt.Fprintf(&sb, "\t\".p2align %d\\n\"\n", asmFuncArches[arch])
			fmt.Fprintf(&sb, "\tDX_FN_SYM(%s) \":\\n\"\n", d.Name)
			var lines []string
			for _, it := range block.Items {
				if it.Kind == ast.AsmTemplate {
					lines = append(lines, strings.Split(it.Text.Lit, "\n")...)
				}
			}
			if x86 {
				// Numeric labels get names of their own, as a block's do
				// (asmLocalLabels, #823): under -masm=intel clang reads
				// 1b in a top-level assembly as the number 1 in binary
				// and refuses a jump to it. A block's names end in a
				// number per copy of the block; a function is emitted
				// once, and its own name makes them the unit's only.
				lines = asmLocalLabels(lines)
				for i := range lines {
					lines[i] = strings.ReplaceAll(lines[i], asmUID, d.Name)
				}
			}
			for _, line := range lines {
				fmt.Fprintf(&sb, "\t%s\n", g.asmFuncLine(block, "\t"+line+"\n"))
			}
			if pop {
				sb.WriteString("\t\".popsection\\n\"\n")
			}
			if x86 {
				sb.WriteString("\tDX_ASM_END\n")
			}
			sb.WriteString(");\n")
		}
	}
	return sb.String()
}

// asmFuncLine is a template line of a function in assembly as C
// writes it: string literals, with the symbol of each {name} that is a
// sym between them, spelled as the C compiler spells it, and the
// number of each that is a const. {{ and }} are a template's braces.
func (g *Gen) asmFuncLine(b *ast.AsmBlock, line string) string {
	args := map[string]*ast.AsmItem{}
	for _, it := range b.Items {
		if it.Kind == ast.AsmOperand && it.Name != "" {
			args[it.Name] = it
		}
	}
	var parts []string
	var text strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case strings.HasPrefix(line[i:], "{{"), strings.HasPrefix(line[i:], "}}"):
			text.WriteByte(line[i])
			i++
		case line[i] == '{':
			end := strings.IndexByte(line[i:], '}')
			if end < 0 {
				text.WriteString(line[i:]) // refused by the checker
				i = len(line)
				break
			}
			it := args[line[i+1:i+end]]
			i += end
			switch {
			case it == nil:
			case it.Dir == "sym":
				parts = append(parts, cString(text.String()), "DX_FN_SYM("+g.info.AsmFuncArgs[it]+")")
				text.Reset()
			default:
				text.WriteString(g.info.AsmFuncArgs[it])
			}
		default:
			text.WriteByte(line[i])
		}
	}
	parts = append(parts, cString(text.String()))
	return strings.Join(parts, " ")
}

// isAsmFunc reports whether fn is a function written in assembly.
func isAsmFunc(fn *types.Func) bool {
	return fn != nil && fn.Decl != nil && fn.Decl.Asm != nil
}

// asmDirectCall is a call of a function written in assembly: a plain
// call, on the stack the caller runs on. A C function is reached
// through dx_foreign_call, on the thread's stack, since nobody knows
// what stack it needs or whether it blocks; a function written in
// assembly is the program's own code, and one that switches stacks
// must leave from the stack its caller runs on to come back to it. Its
// author answers for the stack it uses and for not blocking (#963).
// A call through a pointer to it is a call through a C pointer.
func asmDirectCall(inst *fnInst, args []string) string {
	pass := make([]string, len(args))
	for i, a := range args {
		pass[i] = a
		if i < len(inst.sig.Params) {
			pass[i] = toCABI(inst.sig.Params[i].Type, a)
		}
	}
	call := fmt.Sprintf("%s(%s)", inst.name, strings.Join(pass, ", "))
	if inst.sig.Result != nil {
		call = fromCABI(inst.sig.Result, call)
	}
	return call
}
