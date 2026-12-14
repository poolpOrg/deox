package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Inline assembly in the IR (docs/asm.md, step 3): the block of the
// target's architecture is a call of an asm value, sideeffect, in
// Intel's dialect on amd64 and 386. Its constraints are the outputs, then the
// inputs, then for each inout an input tied to its output; the outputs
// come back as one value or a struct of them, and are stored in their
// places in the order written, after all are taken out.

func (l *llGen) asmStmt(s *ast.AsmStmt) {
	p, msg := l.g.asmPlan(s)
	if p == nil {
		l.errorf("%s", msg)
		return
	}
	// The inputs, evaluated in the order written.
	vals := map[*asmOp]string{}
	for _, op := range p.ops {
		if op.item.Dir == "in" || op.item.Dir == "inout" {
			x := op.item.X
			v := l.coerceTo(l.expr(x, op.t), op.t, x)
			if bl := types.BitsOf(asmUnsecret(op.t)); bl != nil {
				vals[op] = l.load(bl.Backing, v.v)
			} else {
				vals[op] = l.coerce(v, op.t).v
			}
		}
	}
	var outs, ins, tied, results []string
	var outOps []*asmOp
	index := map[*asmOp]int{}
	var args []string
	for _, op := range p.ops {
		if op.item.Dir == "in" {
			continue
		}
		index[op] = len(outs)
		code := l.asmCode(op, p.arch)
		switch op.item.Dir {
		case "out":
			outs = append(outs, "=&"+code)
		default:
			outs = append(outs, "="+code)
		}
		results = append(results, l.asmIR(op))
		outOps = append(outOps, op)
	}
	for _, op := range p.ops {
		if op.item.Dir == "in" {
			index[op] = len(outs) + len(ins)
			ins = append(ins, l.asmCode(op, p.arch))
			args = append(args, l.asmIR(op)+" "+vals[op])
		}
	}
	for _, op := range outOps {
		if op.item.Dir == "inout" {
			tied = append(tied, fmt.Sprint(index[op]))
			args = append(args, l.asmIR(op)+" "+vals[op])
		}
	}
	cons := append(append(outs, ins...), tied...)
	for _, r := range p.clobbers {
		cons = append(cons, "~{"+r+"}")
	}
	if !p.opts["nomem"] && !p.opts["readonly"] {
		cons = append(cons, "~{memory}")
	}
	if !p.opts["preserves_flags"] {
		// RISC-V has no flags.
		switch p.arch {
		case "amd64", "386":
			cons = append(cons, "~{dirflag}", "~{fpsr}", "~{flags}")
		case "arm64":
			cons = append(cons, "~{cc}")
		case "arm":
			cons = append(cons, "~{cpsr}")
		}
	}
	template := p.redZone(asmText(p, func(c byte) string {
		switch c {
		case 0:
			return "${:uid}"
		case '$':
			return "$$"
		case '\n':
			return "\n\t"
		}
		return string(c)
	}, func(op *asmOp, _, mod string) string {
		if m := asmModifier(op, mod, p.arch); m != "" {
			return fmt.Sprintf("${%d:%s}", index[op], m)
		}
		return fmt.Sprintf("${%d}", index[op])
	}), "\n\t")

	ret := "void"
	switch len(results) {
	case 0:
	case 1:
		ret = results[0]
	default:
		ret = "{ " + strings.Join(results, ", ") + " }"
	}
	dialect := ""
	if p.arch == "amd64" || p.arch == "386" {
		dialect = "inteldialect "
	}
	// nomem is memory the program cannot see, and no more: a block
	// that reads a register, mrs or csrr, is not a pure function of its
	// inputs, and under memory(none) or memory(read) LLVM merges two
	// such calls into one, whatever sideeffect says. So readonly says
	// nothing here, as in C.
	attrs := "nounwind"
	if p.opts["nomem"] {
		attrs += " memory(inaccessiblemem: readwrite)"
	}
	call := fmt.Sprintf("call %s asm sideeffect %s%s, %s(%s) %s", ret, dialect, llQuote(template), llQuote(strings.Join(cons, ",")), strings.Join(args, ", "), attrs)
	if p.opts["noreturn"] {
		l.emit("%s", call)
		l.emit("unreachable")
		l.deadBlock("asm.after")
		return
	}
	res := ""
	if ret != "void" {
		res = l.tmp()
		l.emit("%s = %s", res, call)
	} else {
		l.emit("%s", call)
	}
	// Out of the result first, then into the places, in the order
	// written.
	type store struct {
		place ast.Expr
		t     types.Type
		val   string
	}
	var stores []store
	for i, op := range outOps {
		place := asmPlace(op)
		if place == nil {
			continue
		}
		v := res
		if len(results) > 1 {
			v = l.tmp()
			l.emit("%s = extractvalue %s %s, %d", v, ret, res, i)
		}
		stores = append(stores, store{place, op.t, v})
	}
	for _, st := range stores {
		l.asmStore(st.place, st.t, st.val)
	}
}

// asmCode is an operand's constraint: its class's letter, or its
// explicit register.
func (l *llGen) asmCode(op *asmOp, arch string) string {
	if op.item.Reg != nil {
		return "{" + unescape(op.item.Reg.Lit) + "}"
	}
	return asmClass(op, arch)
}

// asmIR is the IR type of an operand's register.
func (l *llGen) asmIR(op *asmOp) string {
	if op.t == nil {
		return l.scalar(asmBlankType(op, l.g.info.Target.Resolve().Arch))
	}
	return l.scalar(asmRegType(op.t))
}

// asmStore writes a register's value v to an output's place: a local,
// a field of one, or a field of a @bits struct, whose word is changed
// in place.
func (l *llGen) asmStore(place ast.Expr, t types.Type, v string) {
	if sel := l.g.bitsSel(place); sel != nil {
		bl := l.g.bitsOfRecv(sel.Recv)
		bits := l.bitsValue(bl, sel.Bits, llVal{t: t, v: v}, l.g.bitsOwner(sel.Recv))
		ptr := l.place(place)
		word := l.load(bl.Backing, ptr)
		l.store(bl.Backing, ptr, l.bitsInsert(bl, sel.Bits, word, bits))
		return
	}
	ptr := l.place(place)
	if bl := types.BitsOf(asmUnsecret(t)); bl != nil {
		l.store(bl.Backing, ptr, v)
		return
	}
	l.store(t, ptr, v)
}

// llQuote is s as an IR string literal.
func llQuote(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 32 && c < 127 && c != '"' && c != '\\' {
			sb.WriteByte(c)
		} else {
			fmt.Fprintf(&sb, "\\%02X", c)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}
