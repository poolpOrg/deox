package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// checkRecursiveTypes looks at each struct and enum of a package that
// holds itself by value (SPEC §11.7, #608 step 9f). A value type may:
// its recursive fields are kept in counted cells of their own, which
// Info.BoxedFields records. A resource may not, since a cell is copied
// on write and a resource is never copied: it holds itself through a
// List, a Map, a Set or a channel instead.
func (c *Checker) checkRecursiveTypes(p *pkg) {
	for _, f := range p.files {
		for _, d := range f.Decls {
			var name string
			var at = d.Pos()
			switch d := d.(type) {
			case *ast.StructDecl:
				name = d.Name
			case *ast.EnumDecl:
				name = d.Name
			default:
				continue
			}
			n := c.namedOf(p, name)
			if n == nil {
				continue
			}
			boxed := boxedFieldNames(n)
			if len(boxed) == 0 {
				continue
			}
			c.info.BoxedFields[n] = boxed
			if !types.IsCopyable(n) {
				c.errorf(at, "%s holds itself by value, through %s, and is a resource (it has a destructor, or holds a type that has one): a resource is never copied, and a recursive value's field is copied on write; hold it in a List, a Map or a Set instead", name, strings.Join(boxed, " and "))
			}
		}
	}
}

// boxedFieldNames names the fields of a struct or an enum kept in a
// cell of their own: field for a struct, Variant.field (or Variant.0)
// for an enum.
func boxedFieldNames(n *types.Named) []string {
	var out []string
	switch u := n.Underlying().(type) {
	case *types.Struct:
		for _, f := range u.Fields {
			if types.BoxedField(n, f.Type) {
				out = append(out, f.Name)
			}
		}
	case *types.Enum:
		for _, v := range u.Variants {
			for i, f := range v.Fields {
				if types.BoxedField(n, f.Type) {
					name := f.Name
					if name == "" {
						name = fmt.Sprint(i)
					}
					out = append(out, v.Name+"."+name)
				}
			}
		}
	}
	return out
}

// recursiveInC is a clause for an @export refusal of t when t holds a
// recursive value, whose fields are pointers to cells of the runtime's.
func recursiveInC(t types.Type) string {
	if types.HasBoxedFields(t) {
		return fmt.Sprintf(", and %s holds itself in cells of deox's runtime", t)
	}
	return ""
}
