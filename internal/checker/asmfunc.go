package checker

import (
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
)

// A whole function in assembly (docs/asm.md, #963):
//
//	extern "c" fn ctx_switch(from: *mut Ctx, to: *Ctx) asm {
//	    amd64 { "mov [rdi], rsp" ... "ret" options(switches) }
//	}
//
// The declaration states its calling convention and has no deox body:
// its body is asm blocks, one per architecture. The compiler emits the
// symbol and the template and nothing else, so the checker holds the
// declaration to what it says: the convention, the blocks, the
// registers it says it changes. It cannot read the instructions.

// asmKept are the registers each architecture's C convention says a
// function keeps: what it must hand back as it found them.
var asmKept = map[string][]string{
	"amd64":   {"rbx", "rbp", "rsp", "r12", "r13", "r14", "r15"},
	"arm64":   {"x19", "x20", "x21", "x22", "x23", "x24", "x25", "x26", "x27", "x28", "x29", "sp"},
	"riscv64": {"sp", "gp", "tp", "s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11"},
	"386":     {"ebx", "esi", "edi", "ebp", "esp"},
	"arm":     {"r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11", "sp"},
	"riscv32": {"sp", "gp", "tp", "s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11"},
}

// asmFuncOptions are the options of a function in assembly: those of
// a block that are about the code around it mean nothing here.
var asmFuncOptions = map[string]bool{"noreturn": true, "switches": true}

// asmFunc checks the declaration of a function written in assembly.
func (c *Checker) asmFunc(fd *funcDecl) {
	d := fd.decl
	s := d.Asm
	switch d.Extern {
	case "c":
	case "interrupt":
		if len(d.Params) > 0 || d.Result != nil {
			c.errorf(d.At, "%s is an interrupt entry: the CPU enters it with no argument and takes no result from it; declare it extern \"interrupt\" fn %s() asm { ... }", d.Name, d.Name)
		}
	case "":
		c.errorf(s.At, "a function written in assembly states its calling convention first: write extern \"c\" fn %s(...) asm { ... }, or extern \"interrupt\" fn %s() for one the CPU enters", d.Name, d.Name)
	default:
		c.errorf(d.At, "extern %q: a function written in assembly follows C's calling convention, extern \"c\", or is an interrupt entry, extern \"interrupt\"", d.Extern)
	}
	if d.Receiver != nil || d.Owner != nil {
		c.errorf(d.At, "%s is written in assembly, and such a function is a top-level one, called by its name: move it out of the type", d.Name)
	}
	if len(d.TypeParams) > 0 {
		c.errorf(d.At, "%s is written in assembly, whose instructions are for one type: it is not generic", d.Name)
	}
	if d.Variadic {
		c.errorf(d.At, "%s is written in assembly and takes the parameters it declares: remove the '...'", d.Name)
	}
	for _, a := range d.Attrs {
		switch a.Name {
		case "inline":
			c.errorf(a.At, "@inline on %s: a function written in assembly is never inlined, since it has no frame to merge into another's; remove it", d.Name)
		case "nopanic", "realtime":
			c.errorf(a.At, "@%s on %s: a @nopanic function has a bound on its stack, and what a function written in assembly uses of it is not known to the compiler; remove it, and call %s from code that is not @nopanic", a.Name, d.Name, d.Name)
		}
	}
	if len(s.Blocks) == 0 {
		c.errorf(s.At, "%s has no block: write one per architecture, amd64 { \"instructions\" }", d.Name)
		return
	}
	seen := map[string]bool{}
	var noret, ret []string
	for _, b := range s.Blocks {
		arch := asmArches[b.Arch]
		switch {
		case b.Arch == "wasm32":
			c.errorf(b.At, "wasm32 is not an asm architecture: WebAssembly has no registers to name; the blocks are %s", asmArchNames())
			continue
		case arch == nil:
			c.errorf(b.At, "%s is not an asm architecture; the blocks are %s", b.Arch, asmArchNames())
			continue
		case seen[b.Arch]:
			c.errorf(b.At, "%s has two %s blocks; join them into one", d.Name, b.Arch)
			continue
		}
		seen[b.Arch] = true
		if c.asmFuncBlock(d, b, arch) {
			noret = append(noret, b.Arch)
		} else {
			ret = append(ret, b.Arch)
		}
	}
	if len(noret) > 0 && len(ret) > 0 {
		c.errorf(s.At, "options(noreturn) on the %s block and not the %s one; a function that does not come back on one target does not on any", strings.Join(noret, " and "), strings.Join(ret, " and "))
	}
	if t := c.cfg.Target; t.IsWasm() {
		c.errorf(s.At, "%s is written in assembly and this build is for %s, which has none: move it into a file whose name ends in _amd64.dx or _arm64.dx (SPEC §8.5)", d.Name, t)
	} else if len(seen) > 0 && !seen[t.Arch] {
		have := ""
		for _, b := range s.Blocks {
			if seen[b.Arch] {
				have = b.Arch
				break
			}
		}
		c.errorf(s.At, "%s has no block for %s, which the build targets: add %s { ... } to it, or move the function into a file whose name ends in _%s.dx and give %s one of its own (SPEC §8.5)", d.Name, t.Arch, t.Arch, have, t.Arch)
	}
}

// asmFuncBlock checks one architecture's block of a function in
// assembly, and reports whether it says options(noreturn).
func (c *Checker) asmFuncBlock(d *ast.FuncDecl, b *ast.AsmBlock, arch *asmArch) bool {
	var template []*ast.BasicLit
	var clobbers []*ast.BasicLit
	opts := map[string]bool{}
	pastTemplate, clobbered, optioned := false, false, false
	for _, it := range b.Items {
		switch it.Kind {
		case ast.AsmTemplate:
			if pastTemplate {
				c.errorf(it.At, "the template comes first in an asm block: move this string above the clobbers and the options")
			}
			template = append(template, it.Text)
		case ast.AsmOperand:
			pastTemplate = true
			c.errorf(it.At, "a function written in assembly has no operands: nothing around it moves a value in or out, and its parameters are where the convention puts them; name the registers in the template")
		case ast.AsmClobber:
			pastTemplate = true
			if clobbered {
				c.errorf(it.At, "this block has a clobber list already; join the two into one clobber(...)")
			}
			clobbered = true
			clobbers = append(clobbers, it.Regs...)
		case ast.AsmOptions:
			pastTemplate = true
			if optioned {
				c.errorf(it.At, "this block has an options list already; join the two into one options(...)")
			}
			optioned = true
			here := map[string]bool{}
			for _, o := range it.Opts {
				switch {
				case asmFuncOptions[o.Name]:
				case asmOptions[o.Name]:
					c.errorf(o.At, "options(%s) is about the code around an asm block, and a function written in assembly has none; its options are noreturn and switches", o.Name)
					continue
				default:
					c.errorf(o.At, "%s is not an option of a function written in assembly; the options are noreturn and switches", o.Name)
					continue
				}
				if here[o.Name] {
					c.errorf(o.At, "options(%s) is written twice; remove one", o.Name)
				}
				here[o.Name] = true
				opts[o.Name] = true
			}
		}
	}
	if len(template) == 0 {
		c.errorf(b.At, "this %s block has no instructions: write them first, as a string, \"ret\"", b.Arch)
	}
	for _, lit := range template {
		c.asmFuncPlaceholders(lit)
	}
	if d.Extern == "interrupt" && opts["switches"] {
		c.errorf(b.At, "options(switches) says a function changes the registers its caller expects kept, and an interrupt entry has no caller: remove it")
	}
	kept := map[string]bool{}
	for _, r := range asmKept[b.Arch] {
		kept[r] = true
	}
	seen := map[string]bool{}
	for _, r := range clobbers {
		name, ok := c.asmFuncRegister(r, arch, b.Arch, kept)
		if !ok {
			continue
		}
		if seen[name] {
			c.errorf(r.At, "%q is clobbered twice; remove one", name)
			continue
		}
		seen[name] = true
		switch {
		case d.Extern == "interrupt":
			c.errorf(r.At, "an interrupt entry keeps every register, since the code it interrupts expects all of them: save %q and restore it, and remove it from clobber(...)", name)
		case kept[name] && !opts["switches"]:
			c.errorf(r.At, "%q is a register C's convention says a function keeps on %s; one that changes it saves it and restores it, and a context switch, which hands back another context's, says options(switches). A function may change %s", name, b.Arch, asmMayChange(arch, kept))
		}
	}
	return opts["noreturn"]
}

// asmFuncRegister resolves a register a function in assembly clobbers
// to its whole name. Unlike a block's, it may be one the compiled code
// around a block keeps for itself (rbx, x19, the stack pointer): a
// function with no frame names them all.
func (c *Checker) asmFuncRegister(r *ast.BasicLit, arch *asmArch, archName string, kept map[string]bool) (string, bool) {
	name := r.Lit
	if whole, ok := arch.synonyms[name]; ok {
		c.errorf(r.At, "%q is another name of %s's %q: name it %q", name, archName, whole, whole)
		return "", false
	}
	if whole, ok := arch.aliases[name]; ok {
		c.errorf(r.At, "%s has no register %q to clobber: name the whole register, %q", archName, name, whole)
		return "", false
	}
	if _, ok := arch.regs[name]; ok {
		return name, true
	}
	if _, ok := arch.reserved[name]; ok || kept[name] {
		return name, true
	}
	c.errorf(r.At, "%s has no register %q%s", archName, name, arch.hint)
	return "", false
}

// asmMayChange lists the general registers of arch that C's
// convention lets a function change, for a message.
func asmMayChange(arch *asmArch, kept map[string]bool) string {
	var out []string
	for name, fam := range arch.regs {
		if fam == asmGeneral && !kept[name] {
			out = append(out, name)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) < len(out[j])
		}
		return out[i] < out[j]
	})
	return strings.Join(out, ", ")
}

// asmFuncPlaceholders refuses a {name} in the template of a function
// in assembly: it has no operands to name. A placeholder will name a
// sym or a const, which a later step of #963 builds.
func (c *Checker) asmFuncPlaceholders(lit *ast.BasicLit) {
	text := lit.Lit
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '{':
			if i+1 < len(text) && text[i+1] == '{' {
				i++
				continue
			}
			end := strings.IndexByte(text[i:], '}')
			if end < 0 {
				c.errorf(lit.At, "this template has a { with no }; write {{ for a brace")
				return
			}
			c.errorf(token.Pos{Line: lit.At.Line, Col: lit.At.Col + i + 1, Offset: lit.At.Offset + i + 1}, "{%s} is a placeholder, and a function written in assembly has no operands to name; it will name a sym or a const, which are not built yet (#963): write the register or the number itself, and {{ for a brace", text[i+1:i+end])
			i += end
		case '}':
			if i+1 < len(text) && text[i+1] == '}' {
				i++
				continue
			}
			c.errorf(lit.At, "this template has a } with no {; write }} for a brace")
			return
		}
	}
}
