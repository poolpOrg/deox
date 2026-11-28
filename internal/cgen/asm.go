package cgen

import (
	"fmt"
	"reflect"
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
// on amd64, -masm=intel, the dialect of the templates. Directives in
// the template cannot say it instead: gcc prints an operand as %rax
// whatever the assembler is told, clang's Intel parser refuses the %,
// and a .att_syntax after the block would undo gcc's -masm=intel for
// the rest of the unit. The runtime's own asm is in both dialects.
func AsmFlags(t target.Target, c string) []string {
	if t.Resolve().Arch == "amd64" && strings.Contains(c, AsmMark) {
		return []string{"-masm=intel"}
	}
	return nil
}

// asmOp is one operand as the C names it.
type asmOp struct {
	item       *ast.AsmItem
	t          types.Type // the operand's type, or nil for _
	reg        string     // the C type held in the register
	local      string     // the C local the register is bound to
	tmp        string     // the input's temporary
	constraint string
}

func (g *Gen) genAsm(s *ast.AsmStmt) {
	arch := g.info.Target.Resolve().Arch
	var b *ast.AsmBlock
	for _, x := range s.Blocks {
		if x.Arch == arch {
			b = x
		}
	}
	if b == nil || (arch != "amd64" && arch != "arm64") {
		// The checker refuses a target with no block; riscv64 is
		// docs/asm.md's step 5.
		g.errorf("%s: inline assembly for %s is not compiled yet (docs/asm.md, step 5)", s.Pos(), arch)
		return
	}
	var lines []string
	var ops []*asmOp
	named := map[string]*asmOp{}
	clobbers := []string{}
	opts := map[string]bool{}
	for _, it := range b.Items {
		switch it.Kind {
		case ast.AsmTemplate:
			lines = append(lines, unescape(it.Text.Lit))
		case ast.AsmClobber:
			for _, r := range it.Regs {
				clobbers = append(clobbers, r.Lit)
			}
		case ast.AsmOptions:
			for _, o := range it.Opts {
				opts[o.Name] = true
			}
		case ast.AsmOperand:
			op := g.asmOperand(it, arch)
			if op == nil {
				// An explicit register whose value is lost.
				clobbers = append(clobbers, unescape(it.Reg.Lit))
				continue
			}
			ops = append(ops, op)
			if it.Name != "" {
				named[it.Name] = op
			}
		}
	}
	if !opts["nomem"] {
		// readonly keeps it too: C has nothing between.
		clobbers = append(clobbers, "memory")
	}
	if !opts["preserves_flags"] {
		clobbers = append(clobbers, "cc")
	}
	template := g.asmTemplate(lines, named, arch)
	if arch == "amd64" && !opts["nostack"] {
		// The block may push: step over the red zone.
		template = "lea rsp, [rsp - 128]\n\t" + template + "\n\tlea rsp, [rsp + 128]"
	}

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
	if opts["noreturn"] {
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
		place := op.item.X
		if op.item.Out != nil {
			place = op.item.Out
		}
		if op.item.Dir == "in" || isBlank(place) {
			continue
		}
		r := g.tmp("r")
		g.w("%s %s = %s;", op.reg, r, op.local)
		stores = append(stores, store{place, op.t, r})
	}
	for _, st := range stores {
		g.asmStore(st.place, g.asmFromReg(st.val, st.t))
	}
	g.fn.indent--
	g.w("}")
}

// asmOperand works out an operand's C: its register's type and
// constraint, and the temporary of what it reads. It returns nil for
// an explicit register written to _, which is a clobber.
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
	float := false
	if it.Reg != nil {
		r := unescape(it.Reg.Lit)
		float = strings.HasPrefix(r, "xmm") || (arch == "arm64" && strings.HasPrefix(r, "v"))
	} else {
		float = it.Class.Name != "reg"
	}
	switch {
	case !float:
		op.constraint = "r"
	case arch == "amd64":
		op.constraint = "x"
	default:
		op.constraint = "w"
	}
	op.reg = "dx_u64"
	if op.t != nil {
		op.reg = g.cType(asmRegType(op.t))
	}
	if it.Dir == "in" || it.Dir == "inout" {
		op.tmp = g.tmp("ai")
	}
	return op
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
// text doubled, a brace on amd64 escaped (C reads {a|b} there as a
// choice of dialects), and each placeholder the operand's register in
// the width of its type or its modifier's.
func (g *Gen) asmTemplate(lines []string, named map[string]*asmOp, arch string) string {
	var sb strings.Builder
	brace := func(c byte) {
		if arch == "amd64" {
			sb.WriteByte('%')
		}
		sb.WriteByte(c)
	}
	text := strings.Join(lines, "\n")
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '%':
			sb.WriteString("%%")
		case c == '|' && arch == "amd64":
			sb.WriteString("%|")
		case c == '\n':
			sb.WriteString("\n\t")
		case (c == '{' || c == '}') && i+1 < len(text) && text[i+1] == c:
			brace(c)
			i++
		case c == '{':
			end := strings.IndexByte(text[i:], '}')
			name, mod, _ := strings.Cut(text[i+1:i+end], ":")
			op := named[name]
			fmt.Fprintf(&sb, "%%%s[%s]", asmModifier(op, mod, arch), asmCName(name))
			i += end
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// asmModifier is GCC's operand modifier for a placeholder: Rust's
// modifier spelled as GCC spells it, or the width of the operand's
// type.
func asmModifier(op *asmOp, mod, arch string) string {
	bits := 64
	float := op.constraint != "r"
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

// hasAsm reports whether a function's body holds an asm statement.
func hasAsm(fn *ast.FuncDecl) bool {
	found := false
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		if found {
			return
		}
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if v.IsNil() {
				return
			}
			if _, ok := v.Interface().(*ast.AsmStmt); ok {
				found = true
				return
			}
			walk(v.Elem())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(fn.Body))
	return found
}
