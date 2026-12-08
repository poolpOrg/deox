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
