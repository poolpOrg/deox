package checker

import (
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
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
// A template names a symbol of the program and a number the build
// knows through name = sym(f) and name = const(e) (asmFuncArg).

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
		if c.asmFuncBlock(fd, b, arch) {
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
func (c *Checker) asmFuncBlock(fd *funcDecl, b *ast.AsmBlock, arch *asmArch) bool {
	d := fd.decl
	named := map[string]*ast.AsmItem{}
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
			if it.Reg != nil || it.Class != nil {
				c.errorf(it.At, "a function written in assembly has no operands: nothing around it moves a value in or out, and its parameters are where the convention puts them; name the registers in the template")
				continue
			}
			text, ok := c.asmFuncArg(fd, it)
			switch {
			case it.Name == "":
				c.errorf(it.At, "this %s has no name, so the template cannot reach it: write x = %s(...) and {x} in the template", it.Dir, it.Dir)
			case named[it.Name] != nil:
				c.errorf(it.NameAt, "%s is named twice in this block, here and at line %d", it.Name, named[it.Name].At.Line)
			default:
				named[it.Name] = it
			}
			if ok {
				c.info.AsmFuncArgs[it] = text
			}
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
	used := map[string]bool{}
	for _, lit := range template {
		c.asmFuncPlaceholders(lit, named, used)
	}
	for _, it := range b.Items {
		if it.Kind == ast.AsmOperand && it.Name != "" && named[it.Name] == it && !used[it.Name] {
			c.errorf(it.NameAt, "%s is not in the template: write {%s} where the instructions name it, or remove it", it.Name, it.Name)
		}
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

// asmFuncPlaceholders checks the {name}s of a template line of a
// function in assembly: each is a sym or a const of its block, which
// the build prints in its place. There are no operands to name, and so
// no modifier.
func (c *Checker) asmFuncPlaceholders(lit *ast.BasicLit, named map[string]*ast.AsmItem, used map[string]bool) {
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
			name := text[i+1 : i+end]
			at := token.Pos{Line: lit.At.Line, Col: lit.At.Col + i + 1, Offset: lit.At.Offset + i + 1}
			switch {
			case named[name] != nil:
				used[name] = true
			case strings.Contains(name, ":") && named[name[:strings.Index(name, ":")]] != nil:
				used[name[:strings.Index(name, ":")]] = true
				c.errorf(at, "{%s} has a modifier, which picks the width of a register, and %s is a %s: write {%s}", name, name[:strings.Index(name, ":")], named[name[:strings.Index(name, ":")]].Dir, name[:strings.Index(name, ":")])
			default:
				c.errorf(at, "{%s} names nothing in this block: a function written in assembly has no operands, and a placeholder is a symbol, %s = sym(f), or a constant, %s = const(n); write the register or the number itself, and {{ for a brace", name, asmArgName(name), asmArgName(name))
			}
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

// asmUnchecked checks sym(f.unchecked): the entry of an @export
// @nopanic function that calls its body without checking that its
// bound is there, for assembly that runs it on a stack it accounts for
// itself, such as an interrupt's own (#2447). It is that function's
// exported name with _unchecked after it.
func (c *Checker) asmUnchecked(fn *types.Func, what string, x *ast.SelectorExpr) (string, bool) {
	if x.Sel != "unchecked" {
		c.errorf(x.At, "%s.%s names nothing: of a function, sym takes the function, sym(%s), or the entry of an @export @nopanic one that does not check its bound, sym(%s.unchecked)", what, x.Sel, what, what)
		return "", false
	}
	if fn.Decl == nil || fn.Builtin {
		c.errorf(x.At, "%s has no body for sym(%s.unchecked) to name", what, what)
		return "", false
	}
	if !c.cfg.Target.NoTasks() {
		// A hosted face is entered as C's callbacks are, which may run
		// it on a task's stack: the one stack whose check is what the
		// unchecked entry would skip.
		c.errorf(x.At, "sym(%s.unchecked) is for a freestanding target's assembly, on a stack it accounts for itself, and %s has tasks: a call from assembly here is entered as a C callback is, which may move it onto a task's stack; name sym(%s)", what, c.cfg.Target, what)
		return "", false
	}
	name, ok := AttrString(fn.Decl.Attrs, "export")
	if !ok || DeclaredEffects(fn.Decl.Attrs)&NoPanic == 0 {
		c.errorf(x.At, "sym(%s.unchecked) names the entry of an @export @nopanic function that does not check its bound, and %s is not one: give it @export and @nopanic, or name its usual entry, sym(%s)", what, what, what)
		return "", false
	}
	c.info.AsmUnchecked[fn] = true
	return name + "_unchecked", true
}

// asmArgName is name as a message can write it before " = sym(f)": the
// name itself when it is one, and x otherwise.
func asmArgName(name string) string {
	if name == "" {
		return "x"
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		if !(b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || i > 0 && b >= '0' && b <= '9') {
			return "x"
		}
	}
	return name
}

// asmFuncArg checks a sym or a const of a function in assembly, and
// returns what the build prints for it: the C symbol, or the number.
func (c *Checker) asmFuncArg(fd *funcDecl, it *ast.AsmItem) (string, bool) {
	if it.Dir == "const" {
		return c.asmFuncConst(fd, it)
	}
	// sym: a name the assembler can see. A deox function is otherwise a
	// static C function under a name of the compiler's making, with a
	// suffix per instance.
	scope := fd.scope
	var obj types.Object
	what := ""
	switch x := unparenExpr(it.X).(type) {
	case *ast.Ident:
		obj, what = scope.Lookup(x.Name), x.Name
		if obj != nil {
			c.info.Uses[x] = obj
		}
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if fn, ok := scope.Lookup(id.Name).(*types.Func); ok {
				c.info.Uses[id] = fn
				return c.asmUnchecked(fn, id.Name, x)
			}
			if pn, ok := scope.Lookup(id.Name).(*types.PkgName); ok && pn.Pkg != nil && pn.Pkg.Scope != nil {
				obj, what = pn.Pkg.Scope.LookupLocal(x.Sel), id.Name+"."+x.Sel
				if obj != nil && !isExported(obj) {
					c.errorf(x.At, "package %s has no exported %s", pn.Pkg.Name, x.Sel)
					return "", false
				}
			}
		}
	}
	if what == "" {
		c.errorf(it.X.Pos(), "sym takes the name of a function or of a package-level value: handler = sym(on_timer)")
		return "", false
	}
	switch o := obj.(type) {
	case nil:
		c.errorf(it.X.Pos(), "undefined: %s", what)
	case *types.Func:
		if o.Decl == nil || o.Builtin {
			break
		}
		if name, ok := AttrString(o.Decl.Attrs, "export"); ok {
			return name, true
		}
		if (o.Extern == "c" || o.Extern == "interrupt") && o.Decl.Receiver == nil && o.Decl.Owner == nil {
			return o.Name(), true // C's name for it, or its own label
		}
		c.errorf(it.X.Pos(), "%s has no symbol the assembler can see: a deox function is compiled under a name of the compiler's making. Give it one with @export(%q), which also holds it to C's representation, and sym names that", what, o.Name())
		return "", false
	case *types.Var:
		if vd, _ := c.valueDeclOf(o); vd != nil {
			if name, ok := AttrString(vd.decl.Attrs, "export"); ok && hasAttr(vd.decl.Attrs, "export") {
				return name, true
			}
			c.errorf(it.X.Pos(), "%s has no symbol the assembler can see: give the value one with @export(%q), and sym names that", what, o.Name())
			return "", false
		}
	}
	if obj != nil {
		c.errorf(it.X.Pos(), "%s is not a function or a package-level value, and sym names a symbol of the program", what)
	}
	return "", false
}

// asmFuncConst is the number a const of a function in assembly prints:
// an integer constant expression, or a const of a package.
func (c *Checker) asmFuncConst(fd *funcDecl, it *ast.AsmItem) (string, bool) {
	before := len(c.errors)
	if v, st := c.fold(it.X, false, types.Typ[types.I64]); st == folded {
		return v.i.String(), true
	} else if len(c.errors) > before {
		return "", false
	}
	why := "const takes an integer the build knows: a number, an expression of numbers, or a const of a package, n = const(PAGE_SIZE)"
	v := c.lengthVar(unparenExpr(it.X), fd.scope)
	if v == nil {
		c.errorf(it.X.Pos(), "%s", why)
		return "", false
	}
	if id, ok := unparenExpr(it.X).(*ast.Ident); ok {
		c.info.Uses[id] = v
	}
	vd, p := c.valueDeclOf(v)
	c.ensureValue(p, vd)
	if len(c.errors) > before {
		return "", false
	}
	k, ok := intKindOf(v.Type)
	if !ok {
		c.errorf(it.X.Pos(), "%s is a %s, and a const in assembly is an integer", v.Name(), v.Type)
		return "", false
	}
	var busy string
	val, err := c.lengthEvaluator(&busy).global(v)
	switch {
	case busy != "":
		c.errorf(it.X.Pos(), "%s cannot be computed here: its value calls %s, which is being checked", v.Name(), busy)
	case len(c.errors) > before:
	case err != nil:
		c.errorf(it.X.Pos(), "%s cannot be computed: %s%s", v.Name(), err.Msg, err.chain())
	case val == nil:
		c.errorf(it.X.Pos(), "%s", why)
	default:
		return k.toBig(val).String(), true
	}
	return "", false
}
