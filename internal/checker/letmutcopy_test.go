package checker

import "testing"

// TestLetMutAsksCopyable: a let mut of a T read in place, once the body
// made T a ring, asks copyable, and the body is checked with it (#608
// step 14, G8; bigfloat_test's solve).
func TestLetMutAsksCopyable(t *testing.T) {
	src := `fn corner[T](a: mut [2][2]T) -> T {
    let z = T.zero()
    let mut s = a[1][1]
    s = s - z
    return s
}

fn main() {
    let mut g: [2][2]int = [[1, 2], [3, 4]]
    println(f"{corner(&g)}")
}
`
	info, errs := checkSource(t, src)
	if len(errs) > 0 {
		t.Fatalf("errors: %v", errs)
	}
	for fn, asked := range info.Asked {
		if fn.Name() != "corner" {
			continue
		}
		for _, a := range asked {
			if a.Param == "T" && a.Marker == "copyable" {
				if a.Line != 3 {
					t.Errorf("copyable asked at line %d, want 3, the let mut", a.Line)
				}
				return
			}
		}
		t.Fatalf("corner asks %v, without copyable", asked)
	}
	t.Fatal("no bounds asked by corner")
}
