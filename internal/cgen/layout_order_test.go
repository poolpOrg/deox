package cgen

import (
	"os/exec"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

func TestLayoutOutputStable(t *testing.T) {
	t.Parallel()
	src := []byte(`struct A { a: int }
struct B { b: f64 }
struct C { c: u8 }
enum Choice { First(A), Second(B), Third(C) }
fn main() {
 let x = Choice.First(A{ a: 42 })
 match x { First(a) => println(f"{a.a}"), _ => println("other") }
}
`)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "layout_order.dx", src)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			var firstC, firstIR string
			// Repeated fresh generators catch iteration over the enum variant map.
			for i := 0; i < 32; i++ {
				var c, ir string
				var err error
				if backend == "c" {
					c, err = Generate(info)
				} else {
					c, ir, err = GenerateLLVM(info)
				}
				if err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					firstC, firstIR = c, ir
					continue
				}
				if c != firstC || ir != firstIR {
					t.Fatalf("generation %d differs from the first", i+1)
				}
			}
			var bin string
			if backend == "c" {
				bin = compileC(t, firstC)
			} else {
				bin = compileLLVM(t, firstC, firstIR)
			}
			if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "42\n" {
				t.Fatalf("run: %v, output %q", err, out)
			}
		})
	}
}
