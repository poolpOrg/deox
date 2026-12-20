package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFixCrossings checks deox fix on the C boundary's secrets (#1793,
// "require declassify"): one run makes the declarations of C's side
// public and writes declassify where a secret goes to C and `as
// Secret[T]` where one comes back, and what it writes checks clean, a
// number written in the call left as it is.
func TestFixCrossings(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `extern "c" fn c_mix(x: Secret[u64], n: u64) -> u64
extern "c" fn c_get() -> Secret[u64]
extern "c" fn c_printf(fmt: *u8, ...) -> int

fn use(fmt: *u8) -> Secret[u64] {
    let k: Secret[u64] = 5
    unsafe {
        discard c_mix(k, 1)
        discard c_mix(3, 1)
        let g = u64.wrapping_add(c_get(), k)
        discard c_printf(fmt, k)
        return g
    }
}

fn main() {
}
`
	writeFiles(t, dir, map[string]string{"main.dx": src})
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 {
		t.Fatalf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, err := os.ReadFile(filepath.Join(dir, "main.dx"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`extern "c" fn c_mix(x: u64, n: u64) -> u64`,
		`extern "c" fn c_get() -> u64`,
		"discard c_mix(declassify(k), 1)",
		"discard c_mix(3, 1)",
		"let g = u64.wrapping_add((c_get() as Secret[u64]), k)",
		"discard c_printf(fmt, declassify(k))",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 0 {
		t.Errorf("deox check after one fix: exit %d\n%s%s", code, out, errs)
	}
}
