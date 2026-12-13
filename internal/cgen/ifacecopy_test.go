package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// ifaceResourceSource copies interface values: one over a resource,
// which SPEC §3 says panics, since what the box holds is known only at
// run time (#1497); and, before it, one over a value that can be
// copied, and a wrapped Error, whose copies are fine.
const ifaceResourceSource = `import "io"

interface Bump {
    fn bump(mut)
    fn get() -> int
}

struct Plain { n: int }

fn (p: mut Plain) bump() { p.n += 1 }
fn (p: Plain) get() -> int => p.n

struct Res { n: int }

fn (r: own Res) drop() { }
fn (r: mut Res) bump() { r.n += 1 }
fn (r: Res) get() -> int => r.n

fn failing() -> Result[int, Error] {
    let r: Result[int, io.Error] = Err(io.Error.not_found())
    return Ok(r.wrap("the step")?)
}

fn main() {
    let p: Bump = Plain{ n: 1 }
    let q = p.copy()
    println(f"plain {p.get()} {q.get()}")
    match failing() {
        Ok(_) => println("no error")
        Err(e) => {
            let f = e.copy()
            println(f"wrapped {e.message()} | {f.message()}")
        }
    }
    let r: Bump = Res{ n: 1 }
    let s = r.copy()
    println(f"resource {r.get()} {s.get()}")
}
`

// TestIfaceResourceCopyPanics holds a copy of an interface value whose
// box holds a resource to SPEC §3's panic, on both backends, and the
// copies of an interface value over a copyable value and of a wrapped
// Error to running on (#1497, step 1).
func TestIfaceResourceCopyPanics(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "ifacecopy.dx", []byte(ifaceResourceSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	run := func(t *testing.T, bin string) {
		t.Helper()
		got, err := exec.Command(bin).CombinedOutput()
		if err == nil {
			t.Fatalf("the copy over a resource did not panic:\n%s", got)
		}
		out := string(got)
		for _, want := range []string{"plain 1 1\n", "wrapped the step: not found | the step: not found\n", "copy of an interface value that holds a resource"} {
			if !strings.Contains(out, want) {
				t.Errorf("want %q in:\n%s", want, out)
			}
		}
		if strings.Contains(out, "resource 1 1") {
			t.Errorf("the copy over a resource ran on:\n%s", out)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileC(t, c, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		c, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileLLVM(t, c, ll, Links(info)...))
	})
}
