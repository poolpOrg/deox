package cgen

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const debugProgram = `struct Point {
    x: int
    y: int
}

enum Shape {
    Circle(r: f64)
    Rect(w: int, h: int)
    Label(string)
    Empty
}

interface Named {
    fn name() -> string
}

fn (p: Point) name() -> string {
    return f"{p.x}"
}

fn first[T: copyable](xs: List[T]) -> Option[T] {
    return match xs.get(0) {
        Some(x) => Some(x.copy())
        None    => None
    }
}

fn show(n: Named) -> string {
    let text = n.name()
    return text
}

fn main() {
    let mut xs = [int][]
    xs.push(1)
    let s = Shape.Rect(w: 1, h: 2)
    let link: Option[ref Point] = None
    println(show(Point{ x: 1, y: 2 }))
    match first(xs) {
        Some(v) => println(f"{v}")
        None    => println("none")
    }
    match s {
        Rect(w, h) => println(f"{w} {h}")
        _          => println("other")
    }
    if let Some(p) = link { println(f"{p.x}") }
}
`

// debugOf returns what the debug build of debugProgram tells a debugger
// about its main package, and that unit's C.
func debugOf(t *testing.T) (debugUnit, string) {
	t.Helper()
	return debugOfSource(t, debugProgram)
}

// debugOfSource is debugOf for the program src.
func debugOfSource(t *testing.T, src string) (debugUnit, string) {
	t.Helper()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "prog.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	units, err := GenerateDebug(info)
	if err != nil {
		t.Fatal(err)
	}
	c := units[len(units)-1].C
	begin, end := strings.Index(c, debugBegin), strings.Index(c, debugEnd)
	if begin < 0 || end < begin {
		t.Fatalf("the debug unit of the main package has no description")
	}
	// The JSON is the C string literals between the two lines, joined.
	var text strings.Builder
	for _, m := range regexp.MustCompile(`(?m)^(?:static const char dx_debug_info_\[\] = |\t)("(?:[^"\\]|\\.)*")`).FindAllStringSubmatch(c[begin:end], -1) {
		// A C literal of the generator's is a Go one: \", \\ and octal.
		s, err := strconv.Unquote(m[1])
		if err != nil {
			t.Fatalf("unquoting %s: %v", m[1], err)
		}
		text.WriteString(s)
	}
	var u debugUnit
	if err := json.Unmarshal([]byte(text.String()), &u); err != nil {
		t.Fatalf("the description is not JSON: %v\n%s", err, text.String())
	}
	return u, c
}

// TestDebugDescription checks what a debug build says beside the C
// compiler's debug information: each C type with its source type and
// shape, the variants of an enum in tag order with their fields, the
// source names of functions and of the receiver, the type behind a
// method table, a source-name symbol for each function with external
// linkage, and a scope marker for a local kept in the frame.
func TestDebugDescription(t *testing.T) {
	u, c := debugOf(t)
	point, ok := u.Types["dxt_Point"]
	if !ok || point.Name != "Point" || point.Kind != "struct" || len(point.Fields) != 2 || point.Fields[0] != [2]string{"m_x", "x"} {
		t.Errorf("dxt_Point: %+v", point)
	}
	shape := u.Types["dxt_Shape"]
	if shape.Kind != "enum" || len(shape.Variants) != 4 {
		t.Fatalf("dxt_Shape: %+v", shape)
	}
	for i, want := range []string{"Circle", "Rect", "Label", "Empty"} {
		if shape.Variants[i].Name != want {
			t.Errorf("variant %d of Shape is %s, want %s: the order is the tag's", i, shape.Variants[i].Name, want)
		}
	}
	if f := shape.Variants[1].Fields; len(f) != 2 || f[1] != [2]string{"m_h", "h"} {
		t.Errorf("the fields of Rect: %v", f)
	}
	if f := shape.Variants[2].Fields; len(f) != 1 || f[0] != [2]string{"_0", ""} {
		t.Errorf("the field of Label, which has no name: %v", f)
	}
	if len(shape.Variants[3].Fields) != 0 {
		t.Errorf("Empty has fields: %v", shape.Variants[3].Fields)
	}
	for name, want := range map[string]debugType{
		"dxt_List_int":         {Name: "List[int]", Kind: "opaque", Elem: "List"},
		"dxt_Option_int":       {Name: "Option[int]", Kind: "enum"},
		"dxt_Option_ref_Point": {Name: "Option[ref Point]", Kind: "niche", Elem: "ref Point"},
		"dxt_Named":            {Name: "Named", Kind: "iface"},
	} {
		got, ok := u.Types[name]
		if !ok || got.Name != want.Name || got.Kind != want.Kind || got.Elem != want.Elem {
			t.Errorf("%s: %+v (found %v), want %+v", name, got, ok, want)
		}
	}
	for cname, want := range map[string]debugFunc{
		"dxe_main_f_show":       {Name: "main.show"},
		"dxe_main_Point_m_name": {Name: "main.Point.name", Recv: "p"},
	} {
		if got := u.Funcs[cname]; got != want {
			t.Errorf("%s: %+v, want %+v", cname, got, want)
		}
	}
	generic := false
	for _, f := range u.Funcs {
		generic = generic || f.Name == "main.first[int]"
	}
	if !generic {
		t.Errorf("no instance of the generic function is named main.first[int]: %v", u.Funcs)
	}
	if vt, ok := u.Vtables["dxv_Named_Point"]; !ok || vt.Iface != "Named" || vt.Type != "Point" || vt.Box != "dxt_box_Point" {
		t.Errorf("the method table of Point for Named: %+v (found %v)", vt, ok)
	}
	for _, want := range []string{
		`__asm__(".weak \"main.show\"\n.set \"main.show\", dxe_main_f_show\n.type \"main.show\", %notype\n");`,
		`__asm__(".weak \"main.Point.name\"\n.set \"main.Point.name\", dxe_main_Point_m_name\n`,
		"char xs_1_in_[0];",
		`__attribute__((section(".deox_debug"), used))`,
	} {
		if !strings.Contains(c, want) {
			t.Errorf("the debug unit lacks %s", want)
		}
	}
	// A generic instance is static, one copy per unit: no symbol of its
	// source name, which two units would both define.
	if strings.Contains(c, `.weak \"main.first`) {
		t.Errorf("a generic instance has a source-name symbol")
	}
}

// TestDebugDescriptionOnlyWithG checks that nothing of it is in a build
// without -g, under either way of cutting a program into units.
func TestDebugDescriptionOnlyWithG(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "prog.dx", []byte(debugProgram))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	whole, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	units, err := GeneratePackages(info, false)
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{whole}
	for _, u := range units {
		texts = append(texts, u.C)
	}
	for _, c := range texts {
		for _, trace := range []string{"deox_debug", "dx_debug_info_", "_in_[0]", ".weak"} {
			if strings.Contains(c, trace) {
				t.Errorf("a build without -g holds %q", trace)
			}
		}
	}
}

// stripDebugNotes takes out of a debug unit what it says to a debugger
// beside its line directives: the description and the scope markers.
func stripDebugNotes(c string) string {
	var kept []string
	described := false
	for _, line := range strings.Split(c, "\n") {
		switch {
		case line == debugBegin:
			described = true
		case line == debugEnd:
			described = false
		case described || scopeMarker.MatchString(line):
		default:
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}
