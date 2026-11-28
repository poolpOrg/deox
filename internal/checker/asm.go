package checker

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Inline assembly (docs/asm.md): an asm statement holds a block per
// architecture, and every block is checked whatever the target. The
// checker cannot read instructions, so it holds each block to what
// its operands say: which values it reads, which places it writes, in
// which registers, and what else it changes.

// asmFamily is what a register holds: integers and pointers, or floats.
type asmFamily int

const (
	asmGeneral asmFamily = iota
	asmFloat
)

// asmArch is one architecture's registers.
type asmArch struct {
	floatClass string
	// regs are the registers an operand or a clobber may name, by
	// their whole names.
	regs map[string]asmFamily
	// reserved are the registers that may not be named, with why,
	// and fixes what to write instead, where it is not plain.
	reserved map[string]string
	fixes    map[string]string
	// aliases are other names of a register, mapped to its whole one.
	aliases map[string]string
	// mods are the template modifiers of each family.
	mods map[asmFamily]string
	// noInput are registers that may be written but not read in.
	noInput map[string]string
}

var asmArches = map[string]*asmArch{
	"amd64":   amd64Regs(),
	"arm64":   arm64Regs(),
	"riscv64": riscv64Regs(),
}

func asmArchNames() string { return "amd64, arm64 and riscv64" }

func amd64Regs() *asmArch {
	a := &asmArch{floatClass: "xmm_reg", regs: map[string]asmFamily{}, aliases: map[string]string{},
		reserved: map[string]string{
			"rsp": "the stack pointer, which the block may push to and pop from unless options(nostack) says not",
			"rbp": "the frame pointer, which debuggers and profiles walk",
			"rip": "the instruction pointer",
			"rbx": "the base pointer that LLVM keeps in a function that realigns its stack",
		},
		fixes: map[string]string{
			"rbx": "save it by hand around the instruction that writes it: tmp = out(reg) v, then \"mov {tmp}, rbx\", \"cpuid\", \"xchg {tmp}, rbx\"",
		},
		mods:    map[asmFamily]string{asmGeneral: "lhxer"},
		noInput: map[string]string{}}
	for _, r := range []string{"rax", "rcx", "rdx", "rsi", "rdi"} {
		a.regs[r] = asmGeneral
	}
	for _, r := range []string{"ax", "bx", "cx", "dx"} {
		whole := "r" + r
		a.aliases["e"+r] = whole
		a.aliases[r] = whole
		a.aliases[r[:1]+"l"] = whole
		a.aliases[r[:1]+"h"] = whole
	}
	for _, r := range []string{"si", "di"} {
		whole := "r" + r
		a.aliases["e"+r] = whole
		a.aliases[r] = whole
		a.aliases[r+"l"] = whole
	}
	for _, r := range []string{"sp", "bp"} {
		a.aliases["e"+r] = "r" + r
		a.aliases[r] = "r" + r
		a.aliases[r+"l"] = "r" + r
	}
	for i := 8; i <= 15; i++ {
		whole := fmt.Sprintf("r%d", i)
		a.regs[whole] = asmGeneral
		for _, s := range []string{"d", "w", "b"} {
			a.aliases[whole+s] = whole
		}
	}
	for i := 0; i <= 15; i++ {
		a.regs[fmt.Sprintf("xmm%d", i)] = asmFloat
	}
	return a
}

func arm64Regs() *asmArch {
	a := &asmArch{floatClass: "vreg", regs: map[string]asmFamily{}, aliases: map[string]string{},
		reserved: map[string]string{
			"sp":  "the stack pointer, which the block may push to and pop from unless options(nostack) says not",
			"xzr": "the zero register, which holds no value",
			"x18": "the platform register, which Darwin and Windows keep for themselves",
			"x29": "the frame pointer, which debuggers and profiles walk",
			"x19": "the base pointer that LLVM keeps in a function that realigns its stack",
		},
		fixes: map[string]string{
			"x19": "name another register, x9 to x15, or let the compiler choose one, reg",
		},
		mods:    map[asmFamily]string{asmGeneral: "wx", asmFloat: "bhsdqv"},
		noInput: map[string]string{"x30": "the link register, which the block may lose but not be handed"}}
	for i := 0; i <= 30; i++ {
		x := fmt.Sprintf("x%d", i)
		if _, ok := a.reserved[x]; !ok {
			a.regs[x] = asmGeneral
		}
		a.aliases[fmt.Sprintf("w%d", i)] = x
	}
	a.aliases["fp"] = "x29"
	a.aliases["lr"] = "x30"
	a.aliases["wzr"] = "xzr"
	a.aliases["wsp"] = "sp"
	for i := 0; i <= 31; i++ {
		v := fmt.Sprintf("v%d", i)
		a.regs[v] = asmFloat
		for _, p := range []string{"b", "h", "s", "d", "q"} {
			a.aliases[fmt.Sprintf("%s%d", p, i)] = v
		}
	}
	return a
}

func riscv64Regs() *asmArch {
	a := &asmArch{floatClass: "freg", regs: map[string]asmFamily{}, aliases: map[string]string{},
		reserved: map[string]string{
			"zero": "the zero register, which holds no value",
			"sp":   "the stack pointer, which the block may push to and pop from unless options(nostack) says not",
			"gp":   "the global pointer, which the linker relaxes against",
			"tp":   "the thread pointer",
			"s0":   "the frame pointer, which debuggers and profiles walk",
		},
		mods:    map[asmFamily]string{},
		noInput: map[string]string{}}
	abi := []string{"zero", "ra", "sp", "gp", "tp", "t0", "t1", "t2", "s0", "s1",
		"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7",
		"s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11", "t3", "t4", "t5", "t6"}
	for i, r := range abi {
		if _, ok := a.reserved[r]; !ok {
			a.regs[r] = asmGeneral
		}
		a.aliases[fmt.Sprintf("x%d", i)] = r
	}
	a.aliases["fp"] = "s0"
	for i := 0; i <= 31; i++ {
		a.regs[fmt.Sprintf("f%d", i)] = asmFloat
	}
	return a
}

// asmOptions are the options a block may give, and what each says.
var asmOptions = map[string]bool{"nomem": true, "readonly": true, "nostack": true, "preserves_flags": true, "noreturn": true}

// asmBlockFacts is what checking one block found that the statement
// needs: the locals it writes whole, and whether it returns.
type asmBlockFacts struct {
	writes   map[*types.Var]bool
	noreturn bool
}

func (c *Checker) asmStmt(s *ast.AsmStmt) {
	if c.fn.unsafe == 0 {
		c.errorf(s.At, "asm is unsafe: put it inside unsafe { }")
	}
	if len(s.Blocks) == 0 {
		c.errorf(s.At, "this asm has no block: write one per architecture, amd64 { \"instructions\" }")
		return
	}
	seen := map[string]bool{}
	var facts []asmBlockFacts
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
			c.errorf(b.At, "this asm has two %s blocks; join them into one", b.Arch)
			continue
		}
		seen[b.Arch] = true
		f := c.asmBlock(b, arch)
		facts = append(facts, f)
		if f.noreturn {
			noret = append(noret, b.Arch)
		} else {
			ret = append(ret, b.Arch)
		}
	}
	if len(noret) > 0 && len(ret) > 0 {
		c.errorf(s.At, "options(noreturn) on the %s block and not the %s one; a statement that ends on one target ends on all", strings.Join(noret, " and "), strings.Join(ret, " and "))
	}
	if t := c.cfg.Target; t.IsWasm() {
		c.errorf(s.At, "this asm is built for %s, which has no inline assembly: move the function into a file whose name ends in _amd64.dx or _arm64.dx and give %s one without asm (SPEC §8.5)", t, t)
	} else if len(seen) > 0 && !seen[t.Arch] {
		have := ""
		for _, b := range s.Blocks {
			if seen[b.Arch] {
				have = b.Arch
				break
			}
		}
		c.errorf(s.At, "this asm has no block for %s, which the build targets: add %s { ... } to it, or move the function into a file whose name ends in _%s.dx and give %s one of its own (SPEC §8.5)", t.Arch, t.Arch, have, t.Arch)
	}
	// A local is assigned after the statement when every block writes
	// it, so that definite assignment does not depend on the target.
	if len(facts) > 0 {
		for v := range facts[0].writes {
			all := true
			for _, f := range facts[1:] {
				all = all && f.writes[v]
			}
			if all {
				delete(c.fn.moved, v)
			}
		}
	}
}

// asmNoReturn reports whether an asm statement diverges: every block
// says options(noreturn).
func asmNoReturn(s *ast.AsmStmt) bool {
	if len(s.Blocks) == 0 {
		return false
	}
	for _, b := range s.Blocks {
		found := false
		for _, it := range b.Items {
			if it.Kind == ast.AsmOptions {
				for _, o := range it.Opts {
					found = found || o.Name == "noreturn"
				}
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// asmOperand is one operand of a block, as checked.
type asmOperand struct {
	item   *ast.AsmItem
	family asmFamily
	reg    string     // the explicit register, or ""
	in     types.Type // the type read, or nil
	out    types.Type // the type written, or nil
	used   bool       // named in the template
}

func (c *Checker) asmBlock(b *ast.AsmBlock, arch *asmArch) asmBlockFacts {
	facts := asmBlockFacts{writes: map[*types.Var]bool{}}
	var template []*ast.BasicLit
	var ops []*asmOperand
	named := map[string]*asmOperand{}
	regAt := map[string]token.Pos{}
	opts := map[string]bool{}
	pastTemplate, clobbered, optioned := false, false, false
	for _, it := range b.Items {
		switch it.Kind {
		case ast.AsmTemplate:
			if pastTemplate {
				c.errorf(it.At, "the template comes first in an asm block: move this string above the operands")
			}
			template = append(template, it.Text)
		case ast.AsmOperand:
			pastTemplate = true
			op := c.asmOperand(it, arch, b.Arch, facts.writes)
			if op == nil {
				continue
			}
			ops = append(ops, op)
			if op.reg != "" {
				if at, ok := regAt[op.reg]; ok {
					c.errorf(it.At, "%q is named twice in this block, here and at line %d; an explicit register is one operand", op.reg, at.Line)
				}
				regAt[op.reg] = it.At
			}
			if it.Name != "" && it.Reg == nil {
				if named[it.Name] != nil {
					c.errorf(it.NameAt, "two operands of this block are named %s; rename one", it.Name)
				} else {
					named[it.Name] = op
				}
			}
		case ast.AsmClobber:
			pastTemplate = true
			if clobbered {
				c.errorf(it.At, "this block has a clobber list already; join the two into one clobber(...)")
			}
			clobbered = true
			for _, r := range it.Regs {
				reg, _, ok := c.asmRegister(r, arch, b.Arch)
				if !ok {
					continue
				}
				if at, ok := regAt[reg]; ok {
					c.errorf(r.At, "%q is an operand of this block already, at line %d; a register an operand names is not clobbered as well", reg, at.Line)
					continue
				}
				regAt[reg] = r.At
			}
		case ast.AsmOptions:
			pastTemplate = true
			if optioned {
				c.errorf(it.At, "this block has an options list already; join the two into one options(...)")
			}
			optioned = true
			here := map[string]bool{}
			for _, o := range it.Opts {
				if !asmOptions[o.Name] {
					c.errorf(o.At, "%s is not an asm option; the options are nomem, readonly, nostack, preserves_flags and noreturn", o.Name)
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
		c.errorf(b.At, "this %s block has no instructions: write them first, as a string, \"nop\"", b.Arch)
	}
	if opts["nomem"] && opts["readonly"] {
		c.errorf(b.At, "options(nomem) says the block reads no memory and readonly that it reads some; keep one")
	}
	facts.noreturn = opts["noreturn"]
	if facts.noreturn {
		for _, op := range ops {
			if op.out != nil || op.item.Dir == "out" || op.item.Dir == "lateout" {
				c.errorf(op.item.At, "a block with options(noreturn) does not end, so it has no outputs: make this an in operand, or remove noreturn")
			}
		}
		facts.writes = map[*types.Var]bool{}
	}
	c.asmTemplate(template, named, arch)
	for _, op := range ops {
		if op.item.Name != "" && op.item.Reg == nil && !op.used {
			c.errorf(op.item.NameAt, "the operand named %s is not in the template: remove the name, or use {%s}", op.item.Name, op.item.Name)
		}
	}
	c.asmSecrets(ops)
	return facts
}

// asmRegister resolves an explicit register to its whole name and
// family, or reports why it cannot be named.
func (c *Checker) asmRegister(r *ast.BasicLit, arch *asmArch, archName string) (string, asmFamily, bool) {
	name := r.Lit
	reserved := func(whole string) bool {
		why, ok := arch.reserved[whole]
		if !ok {
			return false
		}
		if fix := arch.fixes[whole]; fix != "" {
			c.errorf(r.At, "%q is %s, and cannot be named in asm; %s", name, why, fix)
		} else {
			c.errorf(r.At, "%q is %s, and cannot be named in asm", name, why)
		}
		return true
	}
	if reserved(name) {
		return "", 0, false
	}
	if whole, ok := arch.aliases[name]; ok {
		if !reserved(whole) {
			c.errorf(r.At, "%s has no register %q to name: name the whole register, %q, and give the operand a type as wide as the part meant", archName, name, whole)
		}
		return "", 0, false
	}
	fam, ok := arch.regs[name]
	if !ok {
		c.errorf(r.At, "%s has no register %q", archName, name)
		return "", 0, false
	}
	return name, fam, true
}

// asmOperand checks one operand: its register or class, the value it
// reads and the place it writes. writes gathers the locals written
// whole.
func (c *Checker) asmOperand(it *ast.AsmItem, arch *asmArch, archName string, writes map[*types.Var]bool) *asmOperand {
	op := &asmOperand{item: it}
	ok := true
	switch {
	case it.Reg != nil:
		op.reg, op.family, ok = c.asmRegister(it.Reg, arch, archName)
		if ok && it.Name != "" {
			c.errorf(it.NameAt, "an operand in an explicit register has no name: the register is in the text already, write %s there", op.reg)
		}
		if why, bad := arch.noInput[op.reg]; ok && bad && (it.Dir == "in" || it.Dir == "inout") {
			c.errorf(it.Reg.At, "%q is %s: use it in out or clobber(...)", op.reg, why)
		}
	case it.Class.Name == "reg":
		op.family = asmGeneral
	case it.Class.Name == arch.floatClass:
		op.family = asmFloat
	default:
		c.errorf(it.Class.At, "%s is not a register class of %s; the classes are reg and %s, or a register, \"%s\"", it.Class.Name, archName, arch.floatClass, firstReg(arch))
		// The operand keeps its name for the template, and its
		// expressions are checked as expressions.
		c.expr(it.X, nil)
		if it.Out != nil {
			c.expr(it.Out, nil)
		}
		return op
	}
	if ok && it.Reg == nil && it.Name == "" {
		c.errorf(it.At, "this operand in %s has no name, so the template cannot reach it: write x = %s(%s) ...", it.Class.Name, it.Dir, it.Class.Name)
	}
	switch it.Dir {
	case "in":
		op.in = c.asmInput(it.X, op.family, arch)
	case "out", "lateout":
		op.out = c.asmPlace(it.X, op.family, arch, writes, true)
	case "inout":
		if it.Out != nil {
			op.in = c.asmInput(it.X, op.family, arch)
			op.out = c.asmPlace(it.Out, op.family, arch, writes, true)
			if op.in != nil && op.out != nil && !types.Identical(op.in, op.out) {
				c.errorf(it.Out.Pos(), "inout reads a %s and writes a %s; one register holds both, so they are of one type", op.in, op.out)
			}
		} else {
			op.out = c.asmPlace(it.X, op.family, arch, writes, false)
			op.in = op.out
		}
	default:
		c.errorf(it.At, "%s is not an operand; an operand is in, out, lateout or inout", it.Dir)
		c.expr(it.X, nil)
		return nil
	}
	if !ok {
		return nil
	}
	return op
}

// firstReg is the register an error shows as an example.
func firstReg(arch *asmArch) string {
	for _, n := range []string{"rax", "x0", "a0"} {
		if _, ok := arch.regs[n]; ok {
			return n
		}
	}
	return ""
}

// asmInput checks a value an operand reads, and returns its type.
func (c *Checker) asmInput(e ast.Expr, fam asmFamily, arch *asmArch) types.Type {
	if id, ok := e.(*ast.Ident); ok && id.Name == "_" {
		c.errorf(e.Pos(), "_ is no value: an input reads one; write the value, or make the operand out(...) _")
		return nil
	}
	op := c.valueExpr(e, nil, "asm input")
	if op.mode == invalid {
		return nil
	}
	if op.mode != value {
		c.errorf(e.Pos(), "an asm input is a value")
		return nil
	}
	if b, ok := op.typ.(*types.Basic); ok && b.IsUntyped() {
		what := "u64"
		if b.Kind == types.UntypedFloat {
			what = "f64"
		}
		c.errorf(e.Pos(), "this input has no type yet, and the register needs one: write it as %s, (... as %s)", what, what)
		return nil
	}
	if !c.asmType(e.Pos(), op.typ, fam, arch) {
		return nil
	}
	return op.typ
}

// asmPlace checks a place an operand writes: a mutable local, a field
// of one, or _ when whole is true. It returns the place's type, or nil
// for _ and for a place in error. A local written whole goes into
// writes.
func (c *Checker) asmPlace(e ast.Expr, fam asmFamily, arch *asmArch, writes map[*types.Var]bool, whole bool) types.Type {
	if id, ok := e.(*ast.Ident); ok && id.Name == "_" {
		if !whole {
			c.errorf(e.Pos(), "inout(...) _ reads nothing: write out(...) _ for a register the block loses")
		}
		return nil
	}
	root := e
	for {
		if p, ok := root.(*ast.ParenExpr); ok {
			root = p.X
			continue
		}
		sel, ok := root.(*ast.SelectorExpr)
		if !ok {
			break
		}
		root = sel.X
	}
	id, ok := root.(*ast.Ident)
	var v *types.Var
	if ok {
		v, _ = c.fn.scope.Lookup(id.Name).(*types.Var)
	}
	if v == nil || v.Pkg != nil {
		c.errorf(e.Pos(), "an asm output is a mutable local or its field; write the output to a local and store it after the block, *p = v")
		c.expr(e, nil)
		return nil
	}
	if id == e {
		// A local, written whole: an assignment, which re-initialises
		// one that was moved or not yet assigned. inout reads it first.
		c.info.Uses[id] = v
		if !v.Mutable && !(v.IsParam && v.Mode == ast.Mut) {
			c.fixf(id.At, c.mutFix(v), "cannot write %s from asm: it was declared with let; declare it with let mut", id.Name)
			return nil
		}
		c.checkMutable(v, "write", id.At)
		if v.Depth < c.fn.depth && v.Pkg == nil {
			c.capture(v, id.At)
		}
		if !whole {
			c.checkNotMoved(v, id.At)
		}
		if !c.asmType(e.Pos(), v.Type, fam, arch) {
			return nil
		}
		writes[v] = true
		return v.Type
	}
	lhs := c.valueExpr(e, nil, "asm output")
	if lhs.mode == invalid {
		return nil
	}
	if sel, ok := e.(*ast.SelectorExpr); ok {
		if s := c.info.Selections[sel]; s == nil || s.Kind != SelField {
			c.errorf(e.Pos(), "an asm output is a mutable local or its field; write the output to a local and store it after the block, *p = v")
			return nil
		}
	}
	if !lhs.place || !lhs.mutable || (lhs.borrowed && !lhs.viaRef && !ownedRoot(v)) {
		c.fixf(e.Pos(), c.mutFix(v), "cannot write %s from asm: it is immutable; declare %s with let mut", exprString(e), v.Name())
		return nil
	}
	c.checkMutableOp(lhs, "write", e.Pos())
	c.changeThrough(lhs)
	if !c.asmType(e.Pos(), lhs.typ, fam, arch) {
		return nil
	}
	return lhs.typ
}

// asmType reports whether a value of type t goes in a register of the
// family, and says what to write when it does not.
func (c *Checker) asmType(pos token.Pos, t types.Type, fam asmFamily, arch *asmArch) bool {
	inner := t
	if el := types.SecretElem(t); el != nil {
		inner = el
	}
	if fam == asmFloat {
		if b, ok := types.Underlying(inner).(*types.Basic); ok && (b.Kind == types.F32 || b.Kind == types.F64) {
			return true
		}
		c.errorf(pos, "a %s holds an f32 or an f64, not a %s; use reg for an integer", arch.floatClass, t)
		return false
	}
	if lo := types.BitsOf(inner); lo != nil {
		if types.BitsBacking(lo.Backing) <= 64 {
			return true
		}
		c.errorf(pos, "%s is a @bits struct of 128 bits, which is two registers: pass x.bits() as u64 and (x.bits() >> 64) as u64", t)
		return false
	}
	switch u := types.Underlying(inner).(type) {
	case *types.Ptr:
		return true
	case *types.Basic:
		switch {
		case u.Kind == types.I128 || u.Kind == types.U128:
			c.errorf(pos, "a %s is two registers: pass x as u64 and (x >> 64) as u64", t)
			return false
		case u.IsInteger():
			return true
		case u.Kind == types.F32 || u.Kind == types.F64:
			c.errorf(pos, "a %s goes in a float register: write %s, or pass its bits, x.to_bits(), in reg", t, arch.floatClass)
			return false
		case u.Kind == types.Bool:
			c.errorf(pos, "a bool is not a register operand: pass it as u8, b as u8, and compare the output with 0")
			return false
		}
	}
	c.errorf(pos, "a %s does not fit in a register: an asm operand is an integer of at most 64 bits, a raw pointer or a float; pass a pointer to it, &x, instead", t)
	return false
}

// asmTemplate checks the template's placeholders against the named
// operands, and its labels.
func (c *Checker) asmTemplate(lits []*ast.BasicLit, named map[string]*asmOperand, arch *asmArch) {
	for _, lit := range lits {
		text := lit.Lit
		if s, err := strconv.Unquote(`"` + lit.Lit + `"`); err == nil {
			text = s
		}
		for i := 0; i < len(text); i++ {
			switch text[i] {
			case '{':
				if i+1 < len(text) && text[i+1] == '{' {
					i++
					continue
				}
				end := strings.IndexByte(text[i:], '}')
				if end < 0 {
					c.errorf(lit.At, "a { in an asm template opens a placeholder and this one is not closed; write {{ for a brace")
					break
				}
				c.asmPlaceholder(lit.At, text[i+1:i+end], named, arch)
				i += end
			case '}':
				if i+1 < len(text) && text[i+1] == '}' {
					i++
					continue
				}
				c.errorf(lit.At, "a } in an asm template closes a placeholder, and none is open; write }} for a brace")
			}
		}
		for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == ';' }) {
			if label := asmNamedLabel(line); label != "" {
				c.errorf(lit.At, "a named label in asm, %s:, is defined twice wherever the function is inlined or a loop unrolled; write a numeric label, 1: and jnz 1b", label)
			}
		}
	}
}

func (c *Checker) asmPlaceholder(pos token.Pos, ph string, named map[string]*asmOperand, arch *asmArch) {
	name, mod, hasMod := strings.Cut(ph, ":")
	op := named[name]
	if op == nil {
		if name == "" || name[0] >= '0' && name[0] <= '9' {
			c.errorf(pos, "{%s} is a position: an asm placeholder is a name, name = in(reg) x and {name}", ph)
		} else {
			c.errorf(pos, "{%s} is not an operand of this block; name one, %s = in(reg) x", name, name)
		}
		return
	}
	op.used = true
	if hasMod {
		allowed := arch.mods[op.family]
		if len(mod) != 1 || !strings.Contains(allowed, mod) {
			if allowed == "" {
				c.errorf(pos, "{%s}: this register takes no modifier; write {%s}", ph, name)
			} else {
				c.errorf(pos, "{%s}: %q is not a modifier of this register; the modifiers are %s", ph, mod, strings.Join(strings.Split(allowed, ""), ", "))
			}
		}
	}
}

// asmNamedLabel returns the label a line of assembly defines, when it
// is named rather than numeric.
func asmNamedLabel(line string) string {
	line = strings.TrimSpace(line)
	i := 0
	for i < len(line) {
		ch := line[i]
		if ch == '_' || ch == '.' || ch == '$' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || i > 0 && ch >= '0' && ch <= '9' {
			i++
			continue
		}
		break
	}
	if i == 0 || i >= len(line) || line[i] != ':' {
		return ""
	}
	return line[:i]
}

// asmSecrets holds a block that reads a secret to writing secrets
// only: anything else would declassify where grep does not look.
func (c *Checker) asmSecrets(ops []*asmOperand) {
	var secret *asmOperand
	for _, op := range ops {
		if op.in != nil && types.IsSecret(op.in) {
			secret = op
			break
		}
	}
	if secret == nil {
		return
	}
	for _, op := range ops {
		if op.out == nil || types.IsSecret(op.out) {
			continue
		}
		place := op.item.X
		if op.item.Out != nil {
			place = op.item.Out
		}
		c.errorf(place.Pos(), "the input %s is a %s, so the output into %s would declassify it: declare %s as a Secret[%s], or write declassify(%s) as the input",
			exprString(secret.item.X), secret.in, exprString(place), exprString(place), op.out, exprString(secret.item.X))
	}
}
