package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// The LLVM backend's side of recursive values (boxed.go): a boxed field
// is a pointer to the C unit's cell. Reading goes through it here;
// making it unique, putting a value in a new cell and letting one go
// call the C helpers through bridges.

// cellValOff is the offset of a cell's value: after its header, at the
// value's alignment. The C unit checks it.
func (l *llGen) cellValOff(elem types.Type) int64 {
	hdr := l.hdrSize()
	if l.g.cellCounted(elem) {
		// The descriptor follows the header (boxed.go, #2036).
		hdr += l.ptrBytes()
	}
	off := roundUp(hdr, l.layoutOf(elem).align)
	key := "cellval:" + l.g.typeKey(elem)
	if _, ok := l.bridges[key]; !ok {
		l.bridges[key] = ""
		name := l.g.cellName(elem)
		fmt.Fprintf(&l.g.funcs, "_Static_assert(offsetof(struct %s, val) == %d, \"llvm layout: the value of a %s\");\n", name, off, name)
	}
	return off
}

// cellRead returns the address of the value in the cell whose pointer
// is at slot, to read.
func (l *llGen) cellRead(slot string, elem types.Type) string {
	c := l.tmp()
	l.emit("%s = load ptr, ptr %s", c, slot)
	return l.gep(c, l.cellValOff(elem))
}

// cellWrite returns the address of the value in the cell whose pointer
// is at slot, to change: the cell made unique first (boxed.go, mut).
func (l *llGen) cellWrite(slot string, elem types.Type) string {
	cell := l.g.cellName(elem)
	name := "dxb_cellmut_" + cell
	if _, ok := l.bridges[name]; !ok {
		l.bridges[name] = name
		fmt.Fprintf(&l.g.funcs, "void *%s(%s **pc) { return &%s(pc)->val; }\n", name, cell, l.g.cellFn(elem, "mut"))
		l.declare(name, fmt.Sprintf("declare ptr @%s(ptr)", name))
	}
	r := l.tmp()
	l.emit("%s = call ptr @%s(ptr %s)", r, name, slot)
	return r
}

// cellStore puts the owned value of type elem at src into a new cell
// and stores the cell's pointer at slot.
func (l *llGen) cellStore(slot, src string, elem types.Type) {
	cell := l.g.cellName(elem)
	name := "dxb_cellbox_" + cell
	if _, ok := l.bridges[name]; !ok {
		l.bridges[name] = name
		fmt.Fprintf(&l.g.funcs, "void *%s(%s *v) { return %s(*v); }\n", name, l.g.cType(elem), l.g.cellFn(elem, "box"))
		l.declare(name, fmt.Sprintf("declare ptr @%s(ptr)", name))
	}
	r := l.tmp()
	l.emit("%s = call ptr @%s(ptr %s)", r, name, src)
	l.emit("store ptr %s, ptr %s", r, slot)
}

// cellTake copies the value out of the cell whose pointer is at slot
// into new memory, and lets the cell go: what a pattern that owns its
// payloads binds, since the cell may be shared.
func (l *llGen) cellTake(slot string, elem types.Type) string {
	cell := l.g.cellName(elem)
	name := "dxb_celltake_" + cell
	if _, ok := l.bridges[name]; !ok {
		l.bridges[name] = name
		val := "c->val"
		if !isTrivial(elem) {
			val = fmt.Sprintf("%s(&c->val)", l.g.copyFn(elem))
		}
		fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s **pc) { %s *c = *pc; *out = %s; %s(c); }\n", name, l.g.cType(elem), cell, cell, val, l.g.cellFn(elem, "release"))
		l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
	}
	out := l.allocaFor(elem, "taken")
	l.emit("call void @%s(ptr %s, ptr %s)", name, out, slot)
	return out
}

// boxedBindPtr is what a pattern binds from for a field laid out at
// slot, as boxedBindPath is in the C backend: through the cell, made
// unique for match mut, or a copy of the value for a pattern that owns
// its payloads.
func (l *llGen) boxedBindPtr(p ast.Pattern, slot string, f llField, owned bool) string {
	if !f.boxed {
		return slot
	}
	ft := l.g.subst(f.typ)
	if l.g.bindsMut(p) {
		return l.cellWrite(slot, ft)
	}
	if owned {
		return l.cellTake(slot, ft)
	}
	return l.cellRead(slot, ft)
}
