package cgen

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

// Inline assembly (docs/asm.md). The block of the target's
// architecture is GCC's extended asm, which gcc and clang both read:
// an operand in a class is a C local with its constraint, one in an
// explicit register a local register variable, which works for the
// registers that have no constraint letter. The inputs are evaluated
// into temporaries first, the register variables are set from them
// just before the asm, where nothing can disturb them, and the outputs
// are copied out just after it, and stored in their places last.

// AsmMark is in the C of every asm statement: tcc reads neither Intel
// syntax nor arm64's inline assembly, and a unit with the mark is
// compiled by cc, with AsmFlags.
const AsmMark = "/* deox:asm */"

// AsmFlags are the flags a C unit's compiler needs for the asm in it:
// on amd64 and 386, -masm=intel, the dialect of the templates. Directives in
// the template cannot say it instead: gcc prints an operand as %rax
// whatever the assembler is told, clang's Intel parser refuses the %,
// and a .att_syntax after the block would undo gcc's -masm=intel for
// the rest of the unit. The runtime's own asm is in both dialects.
func AsmFlags(t target.Target, c string) []string {
	if a := t.Resolve().Arch; (a == "amd64" || a == "386") && strings.Contains(c, AsmMark) {
		return []string{"-masm=intel"}
	}
	return nil
}

// asmOp is one operand: what both backends know of it, then what the
// C names it.
type asmOp struct {
	item  *ast.AsmItem
	t     types.Type // the operand's type, or nil for _
	float bool       // in a float register
	wide  bool       // on arm, in a d register, not an s one
	// The C's.
	reg        string // the C type held in the register
	local      string // the C local the register is bound to
	tmp        string // the input's temporary
	constraint string
}

// asmPlan is the block of the target's architecture, taken apart.
type asmPlan struct {
	arch     string
	lines    []string
	ops      []*asmOp
	named    map[string]*asmOp
	clobbers []string // the registers lost, an explicit one written to _ among them
	opts     map[string]bool
}

// asmPlan takes apart the block of the target's architecture, or
// returns nil and the error for an architecture neither backend
// compiles yet.
func (g *Gen) asmPlan(s *ast.AsmStmt) (*asmPlan, string) {
	p := &asmPlan{arch: g.info.Target.Resolve().Arch, named: map[string]*asmOp{}, opts: map[string]bool{}}
	var b *ast.AsmBlock
	for _, x := range s.Blocks {
		if x.Arch == p.arch {
			b = x
		}
	}
	if b == nil {
		// The checker refuses a target with no block.
		return nil, fmt.Sprintf("%s: internal: this asm has no block for %s", s.Pos(), p.arch)
	}
	if step := asm32Step(g.info.Target); step != "" {
		return nil, fmt.Sprintf("%s: asm is not compiled for %s yet: its %s block is checked, and docs/asm.md step %s compiles it (#736)", s.Pos(), g.info.Target.Resolve(), p.arch, step)
	}
	for _, it := range b.Items {
		switch it.Kind {
		case ast.AsmTemplate:
			p.lines = append(p.lines, unescape(it.Text.Lit))
		case ast.AsmClobber:
			for _, r := range it.Regs {
				p.clobbers = append(p.clobbers, unescape(r.Lit))
			}
		case ast.AsmOptions:
			for _, o := range it.Opts {
				p.opts[o.Name] = true
			}
		case ast.AsmOperand:
			op := g.asmOperand(it, p.arch)
			if op == nil {
				// An explicit register whose value is lost.
				p.clobbers = append(p.clobbers, unescape(it.Reg.Lit))
				continue
			}
			p.ops = append(p.ops, op)
			if it.Name != "" {
				p.named[it.Name] = op
			}
		}
	}
	if p.arch == "amd64" || p.arch == "386" {
		p.lines = asmLocalLabels(p.lines)
	}
	return p, ""
}

// asmUID stands in a template for a number unique to the copy of the
// block, which C prints as %= and the IR as ${:uid}.
const asmUID = "\x00"

var (
	asmLabelDef = regexp.MustCompile(`^(\s*)([0-9]+):`)
	asmLabelRef = regexp.MustCompile(`(^|[^0-9A-Za-z_.$])([0-9]+)([bf])\b`)
)

// asmLocalLabels renames the numeric labels of an Intel-syntax block,
// N: and the references Nb and Nf, to local labels of their own: LLVM's
// Intel parser, which clang's assembler shares, reads 1b as the binary
// number 1 (#823). Each name ends in asmUID, so that a block inlined or
// unrolled twice defines two labels. A reference with no label to go to
// is left as written.
func asmLocalLabels(lines []string) []string {
	total := map[string]int{}
	for _, line := range lines {
		for _, st := range strings.Split(line, ";") {
			if m := asmLabelDef.FindStringSubmatch(st); m != nil {
				total[m[2]]++
			}
		}
	}
	if len(total) == 0 {
		return lines
	}
	name := func(n string, k int) string { return ".Ldx" + n + "_" + strconv.Itoa(k) + "_" + asmUID }
	seen := map[string]int{}
	out := make([]string, len(lines))
	for i, line := range lines {
		sts := strings.Split(line, ";")
		for j, st := range sts {
			if m := asmLabelDef.FindStringSubmatchIndex(st); m != nil {
				n := st[m[4]:m[5]]
				st = st[:m[2]] + st[m[2]:m[3]] + name(n, seen[n]) + ":" + st[m[1]:]
				seen[n]++
			}
			var sb strings.Builder
			last := 0
			for _, r := range asmLabelRef.FindAllStringSubmatchIndex(st, -1) {
				n, dir := st[r[4]:r[5]], st[r[6]:r[7]]
				k := -1
				switch {
				case dir == "b" && seen[n] > 0:
					k = seen[n] - 1
				case dir == "f" && seen[n] < total[n]:
					k = seen[n]
				}
				if k < 0 {
					continue
				}
				sb.WriteString(st[last:r[4]])
				sb.WriteString(name(n, k))
				last = r[7]
			}
			sb.WriteString(st[last:])
			sts[j] = sb.String()
		}
		out[i] = strings.Join(sts, ";")
	}
	return out
}

// redZone wraps an amd64 template that may push in the step over the
// red zone, unless options(nostack) says it leaves the stack alone.
func (p *asmPlan) redZone(template, nl string) string {
	if p.arch == "amd64" && !p.opts["nostack"] {
		return "lea rsp, [rsp - 128]" + nl + template + nl + "lea rsp, [rsp + 128]"
	}
	return template
}

// asmPlace is where an output is stored: its place, or nil for an
// input and for _.
func asmPlace(op *asmOp) ast.Expr {
	place := op.item.X
	if op.item.Out != nil {
		place = op.item.Out
	}
	if op.item.Dir == "in" || isBlank(place) {
		return nil
	}
	return place
}

func (g *Gen) genAsm(s *ast.AsmStmt) {
	p, msg := g.asmPlan(s)
	if p == nil {
		g.errorf("%s", msg)
		return
	}
	ops := p.ops
	clobbers := p.clobbers
	if !p.opts["nomem"] {
		// readonly keeps it too: C has nothing between.
		clobbers = append(clobbers, "memory")
	}
	if !p.opts["preserves_flags"] {
		clobbers = append(clobbers, "cc")
	}
	template := p.redZone(g.asmTemplate(p), "\n\t")

	g.w("{")
	g.fn.indent++
	for _, op := range ops {
		if op.tmp != "" {
			x := op.item.X
			g.w("%s %s = %s;", op.reg, op.tmp, g.asmToReg(g.genExpr(x, false), op.t))
		}
	}
	var outs, ins []string
	for i, op := range ops {
		op.local = fmt.Sprintf("a%d_%d", g.tmpN, i)
		decl := op.reg + " " + op.local
		if op.item.Reg != nil {
			decl = "register " + decl + " __asm__(" + cString(unescape(op.item.Reg.Lit)) + ")"
		}
		if op.tmp != "" {
			decl += " = " + op.tmp
		}
		g.w("%s;", decl)
		name := ""
		if op.item.Name != "" && op.item.Reg == nil {
			name = "[" + asmCName(op.item.Name) + "] "
		}
		switch op.item.Dir {
		case "in":
			ins = append(ins, fmt.Sprintf("%s%q(%s)", name, op.constraint, op.local))
		case "out":
			outs = append(outs, fmt.Sprintf("%s\"=&%s\"(%s)", name, op.constraint, op.local))
		case "lateout":
			outs = append(outs, fmt.Sprintf("%s\"=%s\"(%s)", name, op.constraint, op.local))
		case "inout":
			outs = append(outs, fmt.Sprintf("%s\"+%s\"(%s)", name, op.constraint, op.local))
		}
	}
	g.tmpN++
	cl := make([]string, len(clobbers))
	for i, c := range clobbers {
		cl[i] = cString(c)
	}
	g.w("__asm__ volatile(%s %s : %s : %s : %s);", AsmMark, cString(template), strings.Join(outs, ", "), strings.Join(ins, ", "), strings.Join(cl, ", "))
	if p.opts["noreturn"] {
		g.w("__builtin_unreachable();")
		g.fn.indent--
		g.w("}")
		return
	}
	// Out of the registers first, then into the places, in the order
	// written.
	type store struct {
		place ast.Expr
		t     types.Type
		val   string
	}
	var stores []store
	for _, op := range ops {
		if place := asmPlace(op); place != nil {
			r := g.tmp("r")
			g.w("%s %s = %s;", op.reg, r, op.local)
			stores = append(stores, store{place, op.t, r})
		}
	}
	for _, st := range stores {
		g.asmStore(st.place, g.asmFromReg(st.val, st.t))
	}
	g.fn.indent--
	g.w("}")
}

// asmOperand works out an operand: its type, its register's class,
// and for the C its register's type and constraint, and the temporary
// of what it reads. It returns nil for an explicit register written to
// _, which is a clobber.
func (g *Gen) asmOperand(it *ast.AsmItem, arch string) *asmOp {
	op := &asmOp{item: it}
	place := it.X
	if it.Dir == "inout" && it.Out != nil {
		place = it.Out
	}
	switch {
	case (it.Dir == "out" || it.Dir == "lateout") && isBlank(place):
		if it.Reg != nil {
			return nil
		}
	case it.Dir == "in" || it.Out != nil:
		// inout(R) e => p reads and writes one type.
		op.t = g.subst(g.typeOf(it.X))
	default:
		op.t = g.subst(g.asmPlaceType(it.X))
	}
	if it.Reg != nil {
		r := unescape(it.Reg.Lit)
		switch arch {
		case "amd64", "386":
			op.float = strings.HasPrefix(r, "xmm")
		case "arm64":
			op.float = strings.HasPrefix(r, "v")
		case "riscv64":
			op.float = strings.HasPrefix(r, "f")
		case "arm":
			// s0 to s31 and d0 to d15: the checker refuses sp.
			op.float = strings.HasPrefix(r, "s") || strings.HasPrefix(r, "d")
			op.wide = strings.HasPrefix(r, "d")
		}
	} else {
		op.float = it.Class.Name != "reg"
		op.wide = it.Class.Name == "dreg"
	}
	op.constraint = asmClass(op, arch)
	if op.t != nil {
		op.reg = g.cType(asmRegType(op.t))
	} else {
		op.reg = g.cType(asmBlankType(op, arch))
	}
	if it.Dir == "in" || it.Dir == "inout" {
		op.tmp = g.tmp("ai")
	}
	return op
}

// asmClass is the constraint letter of an operand's register class,
// which C and the IR spell alike. On arm, t is the s registers and w
// the d ones.
func asmClass(op *asmOp, arch string) string {
	switch {
	case !op.float:
		return "r"
	case arch == "amd64" || arch == "386":
		return "x"
	case arch == "riscv64":
		return "f"
	case arch == "arm" && !op.wide:
		return "t"
	}
	return "w"
}

// asmBlankType is the type of the register that _ loses: a word of
// the architecture, or on arm the float of an s or a d register.
func asmBlankType(op *asmOp, arch string) types.Type {
	switch {
	case arch == "arm" && op.float && op.wide:
		return types.Typ[types.F64]
	case arch == "arm" && op.float:
		return types.Typ[types.F32]
	case arch == "386" || arch == "arm":
		return types.Typ[types.U32]
	}
	return types.Typ[types.U64]
}

// asmPlaceType is the type of an output's place: the checker records
// a local written whole as a use, not an expression.
func (g *Gen) asmPlaceType(e ast.Expr) types.Type {
	if id, ok := e.(*ast.Ident); ok {
		if v, ok := g.info.Uses[id].(*types.Var); ok {
			return v.Type
		}
	}
	return g.typeOf(e)
}

// asmRegType is the type a register holds for an operand of type t:
// the word of a @bits struct, the value of a Secret.
func asmRegType(t types.Type) types.Type {
	if el := types.SecretElem(t); el != nil {
		t = el
	}
	if bl := types.BitsOf(t); bl != nil {
		return bl.Backing
	}
	return t
}

// asmToReg is a value of type t as its register holds it.
func (g *Gen) asmToReg(val string, t types.Type) string {
	if t != nil && types.BitsOf(asmUnsecret(t)) != nil {
		return "(" + val + ")." + fieldC(types.BitsWord)
	}
	return val
}

// asmFromReg is a register's value as a value of type t.
func (g *Gen) asmFromReg(val string, t types.Type) string {
	if t != nil && types.BitsOf(asmUnsecret(t)) != nil {
		return fmt.Sprintf("((%s){ .%s = %s })", g.cType(t), fieldC(types.BitsWord), val)
	}
	return val
}

func asmUnsecret(t types.Type) types.Type {
	if el := types.SecretElem(t); el != nil {
		return el
	}
	return t
}

// asmStore writes val to an output's place: a local or a field of one.
func (g *Gen) asmStore(place ast.Expr, val string) {
	if sel := g.bitsSel(place); sel != nil {
		g.storeBits(place, sel, val)
		return
	}
	g.w("%s = %s;", g.genPlace(place), val)
}

func isBlank(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "_"
}

// asmCName is an operand's name in C's asm, where it cannot clash with
// a C local.
func asmCName(name string) string { return "o_" + name }

// asmTemplate is the block's lines as C's template: joined, a % in the
// text doubled, a brace on amd64 and 386 escaped (C reads {a|b} there as a
// choice of dialects), and each placeholder the operand's register in
// the width of its type or its modifier's.
func (g *Gen) asmTemplate(p *asmPlan) string {
	return asmText(p, func(c byte) string {
		switch {
		case c == 0:
			return "%="
		case c == '%':
			return "%%"
		case c == '\n':
			return "\n\t"
		case (p.arch == "amd64" || p.arch == "386") && (c == '|' || c == '{' || c == '}'):
			return "%" + string(c)
		}
		return string(c)
	}, func(op *asmOp, name, mod string) string {
		return fmt.Sprintf("%%%s[%s]", asmModifier(op, mod, p.arch), asmCName(name))
	})
}

// asmText walks the block's lines, joined by newlines: each byte of
// the text, a brace of {{ or }} among them, goes through lit, and each
// placeholder through hole.
func asmText(p *asmPlan, lit func(c byte) string, hole func(op *asmOp, name, mod string) string) string {
	var sb strings.Builder
	text := strings.Join(p.lines, "\n")
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case (c == '{' || c == '}') && i+1 < len(text) && text[i+1] == c:
			sb.WriteString(lit(c))
			i++
		case c == '{':
			end := strings.IndexByte(text[i:], '}')
			name, mod, _ := strings.Cut(text[i+1:i+end], ":")
			sb.WriteString(hole(p.named[name], name, mod))
			i += end
		default:
			sb.WriteString(lit(c))
		}
	}
	return sb.String()
}

// asmModifier is GCC's operand modifier for a placeholder: Rust's
// modifier spelled as GCC spells it, or the width of the operand's
// type.
func asmModifier(op *asmOp, mod, arch string) string {
	bits := 64
	float := op.float
	if op.t != nil {
		bits = asmBits(asmRegType(op.t))
	}
	switch arch {
	case "amd64":
		if float {
			return ""
		}
		if m, ok := map[string]string{"l": "b", "h": "h", "x": "w", "e": "k", "r": "q"}[mod]; ok {
			return m
		}
		return map[int]string{8: "b", 16: "w", 32: "k", 64: "q"}[bits]
	case "386":
		// x and e of Rust's x86 modifiers (the checker refuses l, h and
		// a byte in reg, which esi and edi cannot hold), and a register
		// of 32 bits for a pointer and for _.
		if float {
			return ""
		}
		if m, ok := map[string]string{"x": "w", "e": "k"}[mod]; ok {
			return m
		}
		if bits == 16 {
			return "w"
		}
		return "k"
	case "arm64":
		if mod == "v" {
			return ""
		}
		if mod != "" {
			return mod
		}
		if float {
			if bits == 32 {
				return "s"
			}
			return "d"
		}
		if bits <= 32 {
			return "w"
		}
		return "x"
	case "arm":
		// A d register by its own name: without P, gcc and LLVM print
		// the s register it begins with.
		if op.wide {
			return "P"
		}
	}
	return ""
}

// asmBits is the width in bits of a register operand's type.
func asmBits(t types.Type) int {
	if b, ok := types.Underlying(t).(*types.Basic); ok {
		switch b.Kind {
		case types.I8, types.U8:
			return 8
		case types.I16, types.U16:
			return 16
		case types.I32, types.U32, types.F32:
			return 32
		}
	}
	return 64
}

// asm32Step is the step of docs/asm.md that compiles a 32-bit block
// for the target, or "" for a target whose blocks are compiled.
func asm32Step(t target.Target) string {
	switch t = t.Resolve(); {
	case t.Arch == "arm" && t.OS == "linux":
		return ""
	case t.Arch == "arm" || t.Arch == "riscv32":
		return "9"
	}
	return ""
}
