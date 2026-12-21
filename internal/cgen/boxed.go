package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Recursive values (SPEC §11.7, #608 step 9f). A field that holds its
// own struct or enum by value (types.BoxedField) is kept in a counted
// cell of its own, so that the type has a size:
//
//	struct dxc_T { dx_hdr hdr; T val; };	the field is a dxc_T *
//
// Copying the value counts the cell, as a list's buffer is counted
// (§2.2); a change through the field makes the cell unique first,
// copying it when it is shared (cellMut); dropping releases it, and a
// cell whose last count goes is freed from a list rather than by
// recursion (dx_cell_release), so a chain of a million nodes drops in
// constant stack. An Option field's None is one immortal cell per type,
// shared by every such field, so that a leaf allocates nothing.
//
// In the generator's own walks over a type, a boxed field's type is a
// cellT (fieldT), and each helper (drop, copy, share, trace, ==, hash,
// ordering, format) has a case for it that reaches the value inside.

// cellT is the type of a boxed field as the generator lays it out: a
// pointer to a counted cell of elem.
type cellT struct{ elem types.Type }

func (c *cellT) String() string { return "cell(" + c.elem.String() + ")" }

// boxedField reports whether a field of type ft in owner is boxed.
func (g *Gen) boxedField(owner, ft types.Type) bool {
	key := "boxed:" + g.typeKey(owner) + "\x00" + g.typeKey(ft)
	if v, ok := g.helpers[key]; ok {
		return v == "1"
	}
	b := types.BoxedField(owner, ft)
	g.helpers[key] = map[bool]string{true: "1", false: "0"}[b]
	return b
}

// fieldT is the type a field of type ft in owner has in memory: a cellT
// when it is boxed.
func (g *Gen) fieldT(owner, ft types.Type) types.Type {
	if g.boxedField(owner, ft) {
		return &cellT{elem: ft}
	}
	return ft
}

// fieldRead returns the C lvalue of a field's value from the lvalue of
// the field as laid out: through the cell when the field is boxed. It
// is read only: a change goes through fieldWrite.
func (g *Gen) fieldRead(owner, ft types.Type, lv string) string {
	if g.boxedField(owner, ft) {
		return "(" + lv + ")->val"
	}
	return lv
}

// fieldWrite returns the C lvalue of a field's value to change: a boxed
// field's cell is made unique first (cellMut).
func (g *Gen) fieldWrite(owner, ft types.Type, lv string) string {
	if g.boxedField(owner, ft) {
		return fmt.Sprintf("%s(&%s)->val", g.cellFn(ft, "mut"), lv)
	}
	return lv
}

// fieldInit returns the C expression a literal stores in a field: the
// owned value, put in a cell when the field is boxed.
func (g *Gen) fieldInit(owner, ft types.Type, val string) string {
	if g.boxedField(owner, ft) {
		return fmt.Sprintf("%s(%s)", g.cellFn(ft, "box"), val)
	}
	return val
}

// cellName returns the C name of the cell of elem, declared now and
// defined once elem can be.
func (g *Gen) cellName(elem types.Type) string {
	key := "cellname:" + g.typeKey(elem)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxc_" + g.mangle(elem))
	g.helpers[key] = name
	fmt.Fprintf(&g.pre, "typedef struct %s %s;\n", name, name)
	g.pending = append(g.pending, func() {
		ct := g.cType(elem)
		fmt.Fprintf(&g.typeDefs, "struct %s { dx_hdr hdr; %s val; };\n", name, ct)
	})
	g.flushPending()
	return name
}

// optNoneIndex is the tag of None when elem is an Option the cell may
// stand for with the immortal None, or -1.
func (g *Gen) optNoneIndex(elem types.Type) int {
	n, ok := elem.(*types.Named)
	if !ok || g.optionType == nil || n.Origin() != g.optionType {
		return -1
	}
	if _, niche := g.optNiche(elem); niche {
		return -1
	}
	if e, ok := n.Underlying().(*types.Enum); ok {
		for _, v := range e.Variants {
			if v.Name == "None" {
				return v.Index
			}
		}
	}
	return -1
}

// cellFn returns the name of one of the helpers of elem's cell, writing
// them all on first use:
//
//	box(T v)            a new cell holding v (Option's None: the immortal one)
//	mut(cell **pc)      *pc made unique, copying it when shared; the cell
//	release(cell *c)    one count dropped; the last frees, from a list
//	share(cell *c)      counted atomically from now on, the value too
//	freeze(cell *c)     immortal from now on, the value too
//	none                the immortal None, for an Option
func (g *Gen) cellFn(elem types.Type, which string) string {
	name := g.cellName(elem)
	if which == "release_shallow" {
		return g.cellShallowRelease(elem, name)
	}
	key := "cellfns:" + g.typeKey(elem)
	if _, ok := g.helpers[key]; !ok {
		g.helpers[key] = name
		// The ordinary helpers, whatever drop first reached the cell: a
		// shallow one asks for release_shallow (#2022, values' review).
		defer g.ordinary()()
		ct := g.cType(elem)
		none := g.optNoneIndex(elem)
		if none >= 0 {
			// Zeroed but for the header and the tag: a None has no
			// payload to set.
			fmt.Fprintf(&g.protos, "static %s %s_none = { .hdr = { .count = 1, .flags = DX_IMMORTAL }, .val = { .tag = %d } };\n", name, name, none)
		}
		fmt.Fprintf(&g.protos, "static %s *%s_box(%s v);\nstatic %s *%s_mut(%s **pc);\nstatic void %s_free(dx_hdr *h);\nstatic void %s_release(%s *c);\nstatic void %s_share(%s *c);\nstatic void %s_freeze(%s *c);\n",
			name, name, ct, name, name, name, name, name, name, name, name, name, name)
		boxNone := ""
		if none >= 0 {
			boxNone = fmt.Sprintf("\tif (v.tag == %d) return &%s_none;\n", none, name)
		}
		// A cell is a box's memory (deox_core.h, dx_box_new): the
		// thread's cache of small blocks, counted among the live boxes.
		fmt.Fprintf(&g.funcs, "static %s *%s_box(%s v) {\n%s\t%s *c = (%s *)dx_box_new(sizeof *c);\n\tc->val = v;\n\treturn c;\n}\n\n",
			name, name, ct, boxNone, name, name)
		copyVal := "\tn->val = c->val;\n"
		if !isTrivial(elem) {
			copyVal = fmt.Sprintf("\tn->val = %s(&c->val);\n", g.copyFn(elem))
		}
		fmt.Fprintf(&g.funcs, "static %s *%s_mut(%s **pc) {\n\t%s *c = *pc;\n\tif (c != NULL && dx_cell_unique(&c->hdr)) return c;\n\t%s *n = (%s *)dx_box_new(sizeof *n);\n%s\t%s_release(c);\n\t*pc = n;\n\treturn n;\n}\n\n",
			name, name, name, name, name, name, copyVal, name)
		dropVal := ""
		if d := g.dropStmt(elem, "c->val"); d != "" {
			dropVal = "\t" + d + "\n"
		}
		fmt.Fprintf(&g.funcs, "static void %s_free(dx_hdr *h) {\n\t%s *c = (%s *)h;\n%s\tdx_box_dead(h);\n}\n\n", name, name, name, dropVal)
		fmt.Fprintf(&g.funcs, "static void %s_release(%s *c) {\n\tif (c != NULL) dx_cell_release(&c->hdr, %s_free);\n}\n\n", name, name, name)
		shareVal := ""
		if fn := g.shareFn(elem); fn != "" {
			shareVal = fmt.Sprintf("\t%s(&c->val);\n", fn)
		}
		fmt.Fprintf(&g.funcs, "static void %s_share(%s *c) {\n\tif (c == NULL || (c->hdr.flags & DX_IMMORTAL)) return;\n\tdx_share(&c->hdr);\n%s}\n\n", name, name, shareVal)
		freezeVal := ""
		if fn := g.freezeFn(elem); fn != "" {
			freezeVal = fmt.Sprintf("\t%s(&c->val);\n", fn)
		}
		// Frozen with a package-level value (#1575): copied on the first
		// change, as a constant's cell is.
		fmt.Fprintf(&g.funcs, "static void %s_freeze(%s *c) {\n\tif (c == NULL || (c->hdr.flags & DX_IMMORTAL)) return;\n\tdx_freeze(&c->hdr);\n%s}\n\n", name, name, freezeVal)
	}
	if which == "none" {
		return name + "_none"
	}
	return name + "_" + which
}

// selOwner is the struct a field selection reads, through any handle
// or pointer the selection goes through.
func (g *Gen) selOwner(sel *checker.Selection) types.Type {
	t := g.subst(sel.Recv)
	for {
		switch x := t.(type) {
		case *types.Ref:
			t = x.Elem
			continue
		case *types.Ptr:
			t = x.Elem
			continue
		}
		return t
	}
}

// boxSel returns the C lvalue of the field a selection names, from the
// lvalue of the field as laid out: through the cell of a boxed field,
// made unique first when the place is to be changed.
func (g *Gen) boxSel(sel *checker.Selection, lv string, write bool) string {
	if sel == nil || sel.Field == nil || sel.Kind != checker.SelField {
		return lv
	}
	owner := g.selOwner(sel)
	if _, ok := types.Underlying(owner).(*types.Struct); !ok {
		return lv
	}
	ft := g.structFieldType(owner, sel.Field.Name)
	if write {
		return g.fieldWrite(owner, ft, lv)
	}
	return g.fieldRead(owner, ft, lv)
}

// boxedBindPath returns the C lvalue a pattern binds from, for a field
// of type ft in owner laid out at lv. A boxed field is looked through;
// a pattern that binds by match mut changes the field, so the cell is
// made unique first; one that owns its payloads takes a copy of the
// value and lets the cell go, since the cell may be shared.
func (g *Gen) boxedBindPath(p ast.Pattern, owner, ft types.Type, lv string, owned bool) string {
	if !g.boxedField(owner, ft) {
		return lv
	}
	if g.bindsMut(p) {
		return g.fieldWrite(owner, ft, lv)
	}
	if !owned {
		return g.fieldRead(owner, ft, lv)
	}
	tmp := g.tmp("bx")
	val := "(" + lv + ")->val"
	if !isTrivial(ft) {
		val = fmt.Sprintf("%s(&(%s)->val)", g.copyFn(ft), lv)
	}
	g.w("%s %s = %s; %s(%s);", g.cType(ft), tmp, val, g.cellFn(ft, "release"), lv)
	return tmp
}

// bindsMut reports whether a pattern binds something by match mut.
func (g *Gen) bindsMut(p ast.Pattern) bool {
	switch p := p.(type) {
	case *ast.BindPat:
		v := g.info.Defs[p]
		return v != nil && v.MutBind
	case *ast.AtPat:
		return g.bindsMut(p.Bind) || g.bindsMut(p.Pat)
	case *ast.TuplePat:
		for _, el := range p.Elems {
			if g.bindsMut(el) {
				return true
			}
		}
	case *ast.StructPat:
		for _, fp := range p.Fields {
			if g.bindsMut(fp.Pat) {
				return true
			}
		}
	case *ast.VariantPat:
		for _, a := range p.Args {
			if g.bindsMut(a) {
				return true
			}
		}
	case *ast.OrPat:
		for _, a := range p.Alts {
			if g.bindsMut(a) {
				return true
			}
		}
	}
	return false
}

// cellShallowRelease returns the release of elem's cell that the
// collector's shallow drop calls (#2022, values' review): the last count
// frees the cell with a shallow drop of its value, which leaves the
// candidate handles it holds to the collection. The ordinary release
// dropped them, and a collection freed a box a member's cell held from
// outside the cycle while it was held.
func (g *Gen) cellShallowRelease(elem types.Type, name string) string {
	g.cellFn(elem, "free")
	key := "cellfns:shallow:" + g.typeKey(elem)
	rel := name + "_release_shallow"
	if _, ok := g.helpers[key]; ok {
		return rel
	}
	g.helpers[key] = rel
	fmt.Fprintf(&g.protos, "static void %s_free_shallow(dx_hdr *h);\nstatic void %s(%s *c);\n", name, rel, name)
	restore := g.ordinary()
	drop := g.shallowDropStmt(elem, "c->val")
	restore()
	dropVal := ""
	if drop != "" {
		dropVal = "\t" + drop + "\n"
	}
	fmt.Fprintf(&g.funcs, "static void %s_free_shallow(dx_hdr *h) {\n\t%s *c = (%s *)h;\n%s\tdx_box_dead(h);\n}\n\n", name, name, name, dropVal)
	fmt.Fprintf(&g.funcs, "static void %s(%s *c) {\n\tif (c != NULL) dx_cell_release(&c->hdr, %s_free_shallow);\n}\n\n", rel, name, name)
	return rel
}
