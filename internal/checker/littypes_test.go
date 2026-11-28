package checker

import (
	"reflect"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
)

// TestLiteralTypes checks that every literal of a checked package has a
// recorded type, which hover in the language server reads: also one in
// a pattern, a range pattern, and an array length.
func TestLiteralTypes(t *testing.T) {
	for _, dir := range []string{"../../std/crypto/sha256", "../../std/compress/flate", "../../std/time"} {
		info, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
		if len(errs) > 0 {
			t.Fatalf("%s: %v", dir, errs[0])
		}
		total := 0
		var walk func(v reflect.Value)
		walk = func(v reflect.Value) {
			switch v.Kind() {
			case reflect.Interface, reflect.Ptr:
				if v.IsNil() {
					return
				}
				if lit, ok := v.Interface().(*ast.BasicLit); ok {
					total++
					if info.Types[lit] == nil {
						t.Errorf("%s: no type recorded for the literal %s at %v", dir, lit.Lit, lit.At)
					}
					return
				}
				walk(v.Elem())
			case reflect.Struct:
				for i := 0; i < v.NumField(); i++ {
					walk(v.Field(i))
				}
			case reflect.Slice:
				for i := 0; i < v.Len(); i++ {
					walk(v.Index(i))
				}
			}
		}
		for _, p := range info.Packages {
			for _, d := range info.Decls[p] {
				walk(reflect.ValueOf(d.Decl))
			}
		}
		if total == 0 {
			t.Errorf("%s: no literals found", dir)
		}
	}
}
