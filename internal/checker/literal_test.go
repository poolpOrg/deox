package checker

import (
	"fmt"
	"math/big"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
)

// TestLiteralPub checks that a literal becomes a type of another
// package only through a from_literal declared pub there
// (docs/literals.md): testdata/modules/litpub writes a Money literal in
// its main package, and money's from_literal is not pub.
func TestLiteralPub(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/litpub")
	want := "money.Money.from_literal is not pub, so a literal becomes a money.Money in its own package only; declare it pub there"
	found := false
	for _, e := range errs {
		if strings.Contains(e.Msg, want) && e.Pos.Line == 4 {
			found = true
			continue
		}
		t.Errorf("unexpected error: %v", e)
	}
	if !found {
		t.Errorf("expected an error containing %q", want)
	}
}

// TestLiteralConversion checks that a literal of a type with
// from_literal is converted when the program is built (docs/literals.md,
// step 3): each shape is handed the constant as it was written or as
// it folds, a Decimal of 38 digits is accepted through std/math/decimal
// and one of 39 refused with its message, and a const that reads a
// literal gets the converted value.
func TestLiteralConversion(t *testing.T) {
	src := `import "literal"
import "math/decimal"

struct Fault {
    text: string
}

fn (f: Fault) message() -> string {
    return f.text.copy()
}

struct Int {
    neg: bool
}

pub fn Int.from_literal(lit: literal.Integer) -> Result[Int, Fault] {
    return Ok(Int{ neg: lit.neg })
}

struct Dec {
    scale: u32
}

pub fn Dec.from_literal(lit: literal.Decimal) -> Result[Dec, Fault] {
    return Ok(Dec{ scale: lit.scale })
}

struct Rat {
    neg: bool
}

pub fn Rat.from_literal(lit: literal.Rational) -> Result[Rat, Fault] {
    return Ok(Rat{ neg: lit.neg })
}

struct Text {
    n: int
}

pub fn Text.from_literal(lit: string) -> Result[Text, Fault] {
    return Ok(Text{ n: lit.len() })
}

struct Price {
    d: decimal.Decimal
}

pub fn Price.from_literal(lit: literal.Decimal) -> Result[Price, decimal.Error] {
    let d = decimal.parse(f"{lit.digits}e-{lit.scale}")?
    return Ok(Price{ d: if lit.neg { d.neg() } else { d } })
}

fn scale_of() -> u32 {
    let w: Dec = 1.250
    return w.scale
}

const written: u32 = scale_of()

fn main() {
    let a: Int = -(1 << 200)
    let b: Int = 0
    let c: Dec = 1.50
    let d: Dec = -0.05
    let e: Dec = 19.99 * 3
    let f: Dec = 1 / 4
    let g: Dec = 1.5e3
    let h: Dec = 7
    let i: Rat = -2 / 6
    let j: Rat = 0.25
    let k: Text = "a+b"
    let m: Price = 12345678901234567890123456789012345678
    let n: Price = -1234567890123456789012345678.9012345678
}
`
	info, errs := Check(Config{StdRoot: stdRoot}, "lit.dx", []byte(src))
	for _, e := range errs {
		t.Fatalf("%v", e)
	}
	lineOf := func(name string) int {
		for i, l := range strings.Split(src, "\n") {
			if strings.Contains(l, "let "+name+": ") {
				return i + 1
			}
		}
		return 0
	}
	byLine := map[int]*Literal{}
	for _, lit := range info.Literals {
		byLine[lit.pos.Line] = lit
	}
	shape := func(v *Value) string {
		var parts []string
		for _, el := range v.Elems {
			if el.S != "" {
				parts = append(parts, el.S)
			} else {
				parts = append(parts, fmt.Sprint(el.Bits))
			}
		}
		return strings.Join(parts, " ")
	}
	for _, c := range []struct {
		name string
		arg  string
	}{
		{"a", "1 1606938044258990275541962092341162602522202993782792835301376"},
		{"b", "0 0"},
		{"c", "0 150 2"},
		{"d", "1 5 2"},
		{"e", "0 5997 2"},
		{"f", "0 25 2"},
		{"g", "0 1500 0"},
		{"h", "0 7 0"},
		{"i", "1 1 3"},
		{"j", "0 1 4"},
		{"m", "0 12345678901234567890123456789012345678 0"},
		{"n", "1 12345678901234567890123456789012345678 10"},
	} {
		lit := byLine[lineOf(c.name)]
		if lit == nil {
			t.Errorf("%s: no literal recorded", c.name)
			continue
		}
		if got := shape(lit.Arg); got != c.arg {
			t.Errorf("%s: %s is handed %q, want %q", c.name, lit.Text, got, c.arg)
		}
		if lit.Value == nil {
			t.Errorf("%s: %s was not converted", c.name, lit.Text)
		}
	}
	if k := byLine[lineOf("k")]; k == nil || k.Arg.S != "a+b" || k.Value == nil || k.Value.Elems[0].Bits != 3 {
		t.Errorf("the string literal is not handed as written: %+v", k)
	}
	if c := byLine[lineOf("c")]; c != nil && c.Value != nil && c.Value.Elems[0].Bits != 2 {
		t.Errorf("1.50 converts to scale %d, want 2", c.Value.Elems[0].Bits)
	}
	if m := byLine[lineOf("m")]; m != nil && m.Value != nil {
		// Decimal{neg, coeff: u128, scale}, the coefficient in two words.
		got := new(big.Int).Lsh(new(big.Int).SetUint64(m.Value.Elems[0].Elems[1].Hi), 64)
		got.Or(got, new(big.Int).SetUint64(m.Value.Elems[0].Elems[1].Bits))
		if got.String() != "12345678901234567890123456789012345678" {
			t.Errorf("the 38-digit Decimal's coefficient is %s", got)
		}
	}
	var found bool
	for _, v := range info.Values {
		found = found || v.Bits == 3
	}
	if !found {
		t.Errorf("the const written is not 3, the scale of 1.250 converted inside scale_of")
	}

	_, errs = Check(Config{StdRoot: stdRoot}, "lit.dx", []byte(strings.Replace(src, "let m: Price = 12345678901234567890123456789012345678", "let m: Price = 123456789012345678901234567890123456789", 1)))
	want := "123456789012345678901234567890123456789 is not a Price: decimal: the result needs more than 38 digits; Price.from_literal converts the literal when the program is built"
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, want) || errs[0].Pos.Line != lineOf("m") {
		t.Errorf("a Decimal of 39 digits: got %v, want one error at its line containing %q", errs, want)
	}
}

// TestLiteralOperands checks that a literal beside a value of a type
// that takes literals takes that type before the operator is looked up
// (docs/literals.md, step 5): each literal operand of ok/literaloperands.dx
// is converted to a Big, and each arithmetic operator is the call of
// Big's method. err/literal.dx holds the refusals, a fallible mul among
// them.
func TestLiteralOperands(t *testing.T) {
	path := "testdata/ok/literaloperands.dx"
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := Check(Config{StdRoot: stdRoot}, path, src)
	for _, e := range errs {
		t.Fatalf("%v", e)
	}
	// The binary expressions of the file's own functions.
	var bins []*ast.BinaryExpr
	seen := map[*ast.BinaryExpr]bool{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Ptr:
			if v.IsNil() {
				return
			}
			if x, ok := v.Interface().(*ast.BinaryExpr); ok && !seen[x] && (numberLit(x.X) == nil || numberLit(x.Y) == nil) {
				// An operator with a value on one side at least.
				seen[x] = true
				bins = append(bins, x)
			}
			walk(v.Elem())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		}
	}
	for _, p := range info.Packages {
		if p.IsMain {
			for _, d := range info.Decls[p] {
				walk(reflect.ValueOf(d.Decl))
			}
		}
	}
	operands, ops := 0, 0
	for _, x := range bins {
		for _, side := range []ast.Expr{x.X, x.Y} {
			if numberLit(side) == nil {
				continue
			}
			operands++
			lit := info.Literals[side]
			if lit == nil || lit.Type.Obj.Name() != "Big" || lit.Value == nil {
				t.Errorf("%v: the operand %s is not converted to a Big", side.Pos(), constString(side))
			}
		}
		if OperatorMethod(x.Op) != "" {
			ops++
			if info.OpCalls[x] == nil {
				t.Errorf("%v: %s is not the call of Big's method", x.At, x.Op)
			}
		}
	}
	if operands != 8 || ops != 4 {
		t.Errorf("%d literal operands and %d operators, want 8 and 4", operands, ops)
	}
}

// TestComplexLiterals: the refusals of complex.Complex[T].from_literal,
// a generic from_literal run for each instance (docs/rational-complex.md,
// step 6). Its accepted literals are std/math/complex's literals test.
func TestComplexLiterals(t *testing.T) {
	for _, c := range []struct{ decl, want string }{
		{"let z: complex.Complex[int] = 2.5", "2.5 is not a complex.Complex[int]: a Complex over an integer type has integer parts"},
		{"let z: complex.Complex[i64] = 100000000000000000000000000000000000000000", "is not a complex.Complex[i64]: the constant is beyond what a Complex holds"},
		{"let z: complex.Complex[u8] = 300", "300 is not a complex.Complex[u8]: complex.Complex[u8].from_literal traps on it when the program is built: a conversion to u8 does not fit"},
		{"let z: complex.Complex[u8] = -1", "-1 is not a complex.Complex[u8]"},
		{"let z: complex.Complex[f64] = 1 / 3", "1 / 3 has no exact decimal, and complex.Complex[f64] takes decimal literals"},
	} {
		src := "import \"math/complex\"\n\nfn main() {\n    " + c.decl + "\n    println(f\"{z}\")\n}\n"
		_, errs := Check(Config{StdRoot: stdRoot}, "lit.dx", []byte(src))
		found := false
		for _, e := range errs {
			if strings.Contains(e.Msg, c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: got %v, want an error containing %q", c.decl, errs, c.want)
		}
	}
}
