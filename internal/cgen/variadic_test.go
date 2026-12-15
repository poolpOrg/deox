package cgen

import (
	"os/exec"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// Keep all result shapes on the same foreign-call path, including C's
// integer and float promotions in the variadic part.
func TestVariadicResults(t *testing.T) {
	t.Parallel()
	const src = `
@c struct Pair { x: i64, y: f64 }
extern "c" fn pair(n: i32, ...) -> Pair
extern "c" fn number(n: i32, ...) -> i64
extern "c" fn put(p: *i64, ...)
fn main() {
 unsafe {
  let p = pair(7, 9 as i32, 2.5 as f32)
  assert(p.x == 16 && p.y == 2.5, "aggregate result")
  assert(number(7, 9 as i32) == 16, "scalar result")
  let mut n: i64 = 0
  put(&n, 19 as i32)
  assert(n == 19, "void result")
 }
 println("ok")
}
`
	const impl = `
#include <stdarg.h>
dxt_Pair pair(dx_i32 n, ...) {
 va_list ap; va_start(ap, n);
 int x = va_arg(ap, int); double y = va_arg(ap, double);
 va_end(ap); return (dxt_Pair){ n + x, y };
}
dx_i64 number(dx_i32 n, ...) {
 va_list ap; va_start(ap, n); int x = va_arg(ap, int);
 va_end(ap); return n + x;
}
void put(dx_i64 *p, ...) {
 va_list ap; va_start(ap, p); *p = va_arg(ap, int); va_end(ap);
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "variadic.dx", []byte(src))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			var bin string
			if backend == "c" {
				c, err := Generate(info)
				if err != nil {
					t.Fatal(err)
				}
				bin = compileC(t, c+impl)
			} else {
				c, ir, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				bin = compileLLVM(t, c+impl, ir)
			}
			if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "ok\n" {
				t.Fatalf("run: %v, output %q", err, out)
			}
		})
	}
}
