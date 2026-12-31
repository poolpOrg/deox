package types

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// writeSites is every place this package writes a field, an entry of a
// field's map, or an atomic field, by the function that writes it and
// the field, with why the write is safe once the checker has finished,
// when code is generated from one Info by several goroutines at once
// (#2421, #2423). The classes:
//   - fresh: a value the function made itself, a copy or a new one,
//     not yet seen by any other goroutine;
//   - checker: called only while the program is checked, by
//     internal/checker, before an Info is handed to a generator;
//   - guarded: under the owner's mu, or an atomic published once;
//   - per call: state of one call (a layouter LayoutOf makes for itself).
//
// A write this table does not hold fails TestWriteSites: add it, with its
// class, once it is one of them.
var writeSites = map[string]string{
	"IfaceImpls.WithCaptures concretes":    "fresh: the value NewIfaceImpls just made, before the checker returns it",
	"IfaceImpls.WithCaptures fns":          "fresh: the value NewIfaceImpls just made, before the checker returns it",
	"IfaceImpls.node nodes":                "guarded: s.mu",
	"Named.AddAssocFunc assocFns":          "checker: declares a type's functions",
	"Named.AddMethod methods":              "checker: declares a type's methods",
	"Named.ForgetInstances lazy.Store":     "guarded: the origin's mu, and an atomic",
	"Named.Instantiate instances":          "guarded: the origin's mu",
	"Named.SetAssoc assoc":                 "guarded: the owner's mu; inferAssoc records through it while code is generated (#2423)",
	"Named.SetUnderlying underlying":       "checker: declares a type",
	"Named.Underlying lazy.CompareAndSwap": "guarded: published once, by compare-and-swap",
	"NewNamed Type":                        "checker: declares a type",
	"NewScope Depth":                       "fresh: the scope it makes",
	"NewUnitParam Unit":                    "checker: declares a unit parameter",
	"NewUnitParam Vec":                     "fresh: the unit it makes",
	"NoShares Shares":                      "fresh: a copy",
	"OwnedResult From":                     "fresh: a copy",
	"OwnedResult ResultBorrow":             "fresh: a copy",
	"PayloadFields Name":                   "fresh: a copy",
	"PendingLen.Resolve Arrays":            "checker: a const's length, once it is typed",
	"PendingLen.Resolve Len":               "checker: a const's length, once it is typed",
	"PendingLen.Resolve Pending":           "checker: a const's length, once it is typed",
	"Scope.Insert names":                   "checker: scopes are made while checking",
	"Signature.AsPlain Plain":              "fresh: a copy",
	"Signature.AsShares Shares":            "fresh: a copy",
	"Subst Arrays":                         "checker: an array whose length is pending; Resolve clears Pending before the check ends",
	"Subst Fields":                         "fresh: the struct or variant it makes",
	"Subst Methods":                        "fresh: the interface it makes",
	"Subst Params":                         "fresh: the signature it makes",
	"Subst Recv":                           "fresh: the signature it makes",
	"Subst Result":                         "fresh: the signature it makes",
	"Subst Statics":                        "fresh: the interface it makes",
	"Subst Variants":                       "fresh: the enum it makes",
	"layouter.fill Align":                  "per call: the layout it fills",
	"layouter.fill Elem":                   "per call: the layout it fills",
	"layouter.fill ElemT":                  "per call: the layout it fills",
	"layouter.fill Fields":                 "per call: the layout it fills",
	"layouter.fill N":                      "per call: the layout it fills",
	"layouter.fill Off":                    "per call: the layout it fills",
	"layouter.fill Size":                   "per call: the layout it fills",
	"layouter.fill UnionOff":               "per call: the layout it fills",
	"layouter.fill UnionSize":              "per call: the layout it fills",
	"layouter.fill VariantSize":            "per call: the layout it fills",
	"layouter.fill Variants":               "per call: the layout it fills",
	"layouter.of done":                     "per call: the layouter LayoutOf made",
	"layouter.recordBoxed Align":           "per call: the layout it fills",
	"layouter.recordBoxed Fields":          "per call: the layout it fills",
	"layouter.recordBoxed Size":            "per call: the layout it fills",
}

// TestWriteSites: every field this package writes is in writeSites, so
// that a memo filled while code is generated, which several goroutines
// may fill at once, is seen as one and guarded (#2423: inferAssoc's
// SetAssoc was the third such, found by a review after two). It reads
// the package's source: an assignment to a field or to an entry of a
// field's map, ++ and -- of one, delete from one, and an atomic field's
// Store, CompareAndSwap, Swap and Add.
func TestWriteSites(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	found := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			name := fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				r := fd.Recv.List[0].Type
				if st, ok := r.(*ast.StarExpr); ok {
					r = st.X
				}
				if id, ok := r.(*ast.Ident); ok {
					name = id.Name + "." + name
				}
			}
			field := func(e ast.Expr) string {
				for {
					switch x := e.(type) {
					case *ast.IndexExpr:
						e = x.X
						continue
					case *ast.SelectorExpr:
						return x.Sel.Name
					}
					return ""
				}
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					for _, l := range x.Lhs {
						if f := field(l); f != "" {
							found[name+" "+f] = true
						}
					}
				case *ast.IncDecStmt:
					if f := field(x.X); f != "" {
						found[name+" "+f] = true
					}
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						switch sel.Sel.Name {
						case "Store", "CompareAndSwap", "Swap", "Add":
							if f := field(sel.X); f != "" {
								found[name+" "+f+"."+sel.Sel.Name] = true
							}
						}
					}
					if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "delete" && len(x.Args) > 0 {
						if f := field(x.Args[0]); f != "" {
							found[name+" "+f] = true
						}
					}
				}
				return true
			})
		}
	}
	if len(found) < 20 {
		t.Fatalf("%d write sites read: the scan no longer reads the package", len(found))
	}
	var missing, stale []string
	for k := range found {
		if writeSites[k] == "" {
			missing = append(missing, k)
		}
	}
	for k := range writeSites {
		if !found[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	for _, k := range missing {
		t.Errorf("a write the table does not hold: %s; if the field is filled while code is generated, guard it, and add the site to writeSites with its class", k)
	}
	for _, k := range stale {
		t.Errorf("writeSites holds %s, which the package no longer writes: take it out", k)
	}
}
