package cgen

import (
	"fmt"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/types"
)

// layoutOfTarget is t's layout on the target being built for, the one
// function both backends lay values out by: types.LayoutForABI, which
// the checker reads for @size and @offset too. It is nil for a type
// that has none there (one the backends do not lay out yet).
func (g *Gen) layoutOfTarget(t types.Type) *types.Layout {
	tl, err := types.LayoutForABI(t, g.info.Target.PointerBits(), g.info.Target.MaxScalarAlign())
	if err != nil {
		return nil
	}
	return tl
}

// layoutAsserts writes the C unit's checks that tl, the layout a
// backend relies on, is the one the C compiler gives t: its size and
// alignment, each field's offset, and for an enum with payloads the
// union's and each variant field's. A layout the target disagrees with
// is a compile error there, not a value read at the wrong offset. what
// names the backend in the message.
func (g *Gen) layoutAsserts(t types.Type, tl *types.Layout, what string) string {
	ct := g.cType(t)
	var sb strings.Builder
	fmt.Fprintf(&sb, "_Static_assert(sizeof(%s) == %d, \"%s: size of %s\");\n", ct, tl.Size, what, ct)
	fmt.Fprintf(&sb, "_Static_assert(_Alignof(%s) == %d, \"%s: alignment of %s\");\n", ct, tl.Align, what, ct)
	if _, isArr := t.(*types.Array); !isArr {
		for _, f := range tl.Fields {
			if _, ok := t.(*types.Slice); ok {
				continue
			}
			fmt.Fprintf(&sb, "_Static_assert(offsetof(%s, %s) == %d, \"%s: %s.%s\");\n", ct, f.Name, f.Off, what, ct, f.Name)
		}
	}
	if len(tl.Variants) > 0 {
		fmt.Fprintf(&sb, "_Static_assert(offsetof(%s, u) == %d, \"%s: %s.u\");\n", ct, tl.UnionOff, what, ct)
		for _, vn := range variantNames(tl.Variants) {
			for _, f := range tl.Variants[vn] {
				fmt.Fprintf(&sb, "_Static_assert(offsetof(%s, u.%s.%s) == %d, \"%s: %s.%s.%s\");\n", ct, variantC(vn), f.Name, tl.UnionOff+f.Off, what, ct, vn, f.Name)
			}
		}
	}
	return sb.String()
}

// variantNames is the variants of a layout in a fixed order, so that a
// unit's text is the same from one build to the next.
func variantNames(m map[string][]types.FieldLayout) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// fillEnum writes the struct of an enum with more than one variant
// carrying fields so that every byte of it is a member: the tag, a
// tpad_ where the union's alignment leaves bytes after it, and in each
// variant a pad member before a field that its alignment moves on
// (pN_) and after the last field up to the union's size (pad_). Each
// pad is written only where it has a size. A compound literal sets
// the members it names and zeroes the rest, so one literal defines the
// whole value: no memset first, no field-by-field writes into a temp,
// which gcc copies out with loads wider than the stores (a stalled
// store-to-load forward on every return). What a field holds is the
// field's own: the padding inside a struct carried as a payload is as
// that struct's value left it.
//
// The sizes and offsets are types.LayoutForABI's for the target, which
// the LLVM backend lays out by; the asserts after the struct make a
// target that disagrees a compile error. It reports false, writing
// nothing, for an enum that is laid out the usual way: one with at
// most one variant carrying fields (built as one literal already), or
// one the layout does not cover.
func (g *Gen) fillEnum(sb *strings.Builder, x *types.Named, u *types.Enum, name string) bool {
	if payloads(x) < 2 {
		return false
	}
	tl := g.layoutOfTarget(x)
	if tl == nil {
		return false
	}
	ptr := int64(g.info.Target.PointerBits() / 8)
	type member struct{ decl string }
	variants := map[string][]member{}
	for _, v := range u.Variants {
		if len(v.Fields) == 0 {
			continue
		}
		fls := tl.Variants[v.Name]
		if len(fls) != len(v.Fields) {
			return false
		}
		var ms []member
		var end int64
		for i, f := range v.Fields {
			fl := fls[i]
			size := ptr
			if !fl.Boxed {
				lo := g.layoutOfTarget(f.Type)
				if lo == nil {
					return false
				}
				size = lo.Size
			}
			if fl.Off > end {
				ms = append(ms, member{decl: fmt.Sprintf("uint8_t p%d_[%d];", i, fl.Off-end)})
			}
			ms = append(ms, member{decl: fmt.Sprintf("%s %s;", g.cType(g.fieldT(x, f.Type)), fieldName(f, i))})
			end = fl.Off + size
		}
		if tl.UnionSize > end {
			ms = append(ms, member{decl: fmt.Sprintf("uint8_t pad_[%d];", tl.UnionSize-end)})
		}
		variants[v.Name] = ms
	}
	fmt.Fprintf(sb, "struct %s {\n\tuint32_t tag;\n", name)
	if tl.UnionOff > 4 {
		fmt.Fprintf(sb, "\tuint8_t tpad_[%d];\n", tl.UnionOff-4)
	}
	sb.WriteString("\tunion {\n")
	for _, v := range u.Variants {
		if len(v.Fields) == 0 {
			continue
		}
		sb.WriteString("\t\tstruct {")
		for _, m := range variants[v.Name] {
			sb.WriteString(" " + m.decl)
		}
		fmt.Fprintf(sb, " } %s;\n", variantC(v.Name))
	}
	sb.WriteString("\t} u;\n};\n")
	sb.WriteString(g.layoutAsserts(x, tl, "c layout"))
	ct := g.cType(x)
	if tl.UnionOff > 4 {
		fmt.Fprintf(sb, "_Static_assert(offsetof(%s, tpad_) == 4, \"c layout: %s.tpad_\");\n", ct, ct)
	}
	for _, v := range u.Variants {
		if len(v.Fields) > 0 {
			fmt.Fprintf(sb, "_Static_assert(sizeof(((%s *)0)->u.%s) == %d, \"c layout: %s.%s fills the union\");\n", ct, variantC(v.Name), tl.UnionSize, ct, v.Name)
		}
	}
	g.filled[g.typeKey(x)] = true
	return true
}
