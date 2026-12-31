package checker

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"testing"
)

// danglingBindingKinds says, for each kind of internal/ast that binds
// a name or stores into a place, how the taint of dangle.go meets it
// (the leader's ask on #2304: complete by construction). A kind is
//   - "holder:ROW" or "taken:ROW", a row of TestDanglingHolders or
//     TestDanglingTakenOut, which refuses a pointer kept through it;
//   - "refused:SRC|||WORDS", a binding that cannot hold a raw pointer at
//     all, which the checker refuses with WORDS, checked here on SRC;
//   - "call:WHY", a binding at a call's boundary, which the callee's
//     summary of its body covers (#2333), and SPEC §9 names where there
//     is none;
//   - "none:WHY", a kind that names no value: a type's parameters.
//
// TestDanglingBindingKinds fails on a kind that binds and is not here,
// so a binding form added to the language is classified when it is.
var danglingBindingKinds = map[string]string{
	"LetStmt":     "holder:plain let",
	"AssignStmt":  "holder:field assignment",
	"IfStmt":      "holder:if let",
	"WhileStmt":   "holder:while let",
	"ForStmt":     "holder:a loop's variable",
	"MatchArm":    "holder:match binding",
	"TuplePat":    "holder:tuple pattern",
	"FieldPat":    "holder:struct pattern",
	"VariantPat":  "taken:a nested pattern in a match arm",
	"AtPat":       "taken:an @ pattern's whole",
	"FillStmt":    "taken:a fill loop's field",
	"FieldInit":   "taken:a field assigned, the struct returned (H2)",
	"OrPat":       "refused:fn f(o: Option[int]) -> int {\n    match o {\n        Some(p) | Some(p) => return p\n        None => return 0\n    }\n}\n|||an alternative in an or-pattern cannot bind names",
	"WithBinding": "refused:import \"ffi\"\n\nfn f(s: string) {\n    let c = ffi.to_cstring(s)\n    with p = c.ptr() {\n        discard p\n    }\n}\n|||with binds a task scope or an arena",
	"SelectCase":  "refused:import \"ffi\"\n\nfn f() {\n    let ch = chan *ffi.c_char(1)\n    discard ch\n}\n|||are not shareable and cannot be sent between tasks",
	"FuncDecl":    "call:a parameter is what its caller passes; what the function gives back of it is its summary (#2333)",
	"FuncLit":     "call:a closure's parameter is what its call passes; a closure written here is summarized where it is called (#2333)",
	"Arg":         "call:an argument is used inside the call's statement, and what the call gives back of it is the callee's summary (#2333)",
	"FuncType":    "none:a function type's parameters name no value",
	"ValueDecl":   "taken:a package-level let of a temporary's pointer",
}

// bindingKinds are the struct kinds of internal/ast that bind or store:
// a field of type Pattern, []Pattern, *BindPat, *Param or []*Param, a
// field named LHS, or a Name beside a Value.
func bindingKinds(t *testing.T) []string {
	f, err := parser.ParseFile(token.NewFileSet(), "../ast/ast.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	named := func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.StarExpr:
			if id, ok := x.X.(*ast.Ident); ok {
				return "*" + id.Name
			}
		case *ast.ArrayType:
			switch el := x.Elt.(type) {
			case *ast.Ident:
				return "[]" + el.Name
			case *ast.StarExpr:
				if id, ok := el.X.(*ast.Ident); ok {
					return "[]*" + id.Name
				}
			}
		}
		return ""
	}
	var out []string
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, sp := range g.Specs {
			ts, ok := sp.(*ast.TypeSpec)
			if !ok {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			binds, name, value := false, false, false
			for _, fl := range st.Fields.List {
				switch named(fl.Type) {
				case "Pattern", "[]Pattern", "*BindPat", "*Param", "[]*Param":
					binds = true
				}
				for _, n := range fl.Names {
					switch {
					case n.Name == "LHS":
						binds = true
					case n.Name == "Name" && named(fl.Type) == "string":
						name = true
					case n.Name == "Value" && named(fl.Type) == "Expr":
						value = true
					}
				}
			}
			if binds || (name && value) {
				out = append(out, ts.Name.Name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// TestDanglingBindingKinds: every kind of internal/ast that binds or
// stores is classified in danglingBindingKinds, each holder or taken
// row it names exists, and each refusal it names still holds.
func TestDanglingBindingKinds(t *testing.T) {
	kinds := bindingKinds(t)
	if len(kinds) == 0 {
		t.Fatal("found no binding kind in internal/ast: the reading of ast.go is broken")
	}
	rows := map[string]bool{}
	for _, h := range danglingHolders {
		rows["holder:"+h.name] = true
	}
	for _, r := range danglingTakenOut {
		if r.refused {
			rows["taken:"+r.name] = true
		}
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		seen[k] = true
		c, ok := danglingBindingKinds[k]
		if !ok {
			t.Errorf("ast.%s binds or stores and danglingBindingKinds does not say how dangle.go's taint meets it: add a row of TestDanglingHolders or TestDanglingTakenOut, or say why it cannot hold a raw pointer", k)
			continue
		}
		switch {
		case strings.HasPrefix(c, "holder:"), strings.HasPrefix(c, "taken:"):
			if !rows[c] {
				t.Errorf("ast.%s: %q names no refused row", k, c)
			}
		case strings.HasPrefix(c, "refused:"):
			src, words, _ := strings.Cut(strings.TrimPrefix(c, "refused:"), "|||")
			_, errs := Check(Config{StdRoot: stdRoot}, "kind.dx", []byte(src))
			found := false
			for _, e := range errs {
				found = found || strings.Contains(e.Msg, words)
			}
			if !found {
				t.Errorf("ast.%s: no longer refused with %q, so it may hold a raw pointer now: give it a row\n%v", k, words, errs)
			}
		case strings.HasPrefix(c, "call:"), strings.HasPrefix(c, "none:"):
		default:
			t.Errorf("ast.%s: %q is no class", k, c)
		}
	}
	// AssignStmt's other form: a compound assignment cannot hold a raw
	// pointer, which has no arithmetic.
	compound := "import \"ffi\"\n\nfn f(s: string, out: mut *ffi.c_char) {\n    let c = ffi.to_cstring(s)\n    out += c.ptr()\n}\n"
	if _, errs := Check(Config{StdRoot: stdRoot}, "kind.dx", []byte(compound)); len(errs) != 1 || !strings.Contains(errs[0].Msg, "needs a numeric target") {
		t.Errorf("a compound assignment of a pointer is no longer refused for its type, so it may hold one: give it a row\n%v", errs)
	}
	for k := range danglingBindingKinds {
		if !seen[k] {
			t.Errorf("danglingBindingKinds names ast.%s, which internal/ast no longer has as a binding kind", k)
		}
	}
	t.Logf("binding kinds of internal/ast: %s", strings.Join(kinds, " "))
}
