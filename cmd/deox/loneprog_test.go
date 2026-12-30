package main

import (
	"strings"
	"testing"
)

// TestLoneConditionedPrograms: in a directory of programs, as examples/
// is, a program file with a condition of its own (an @build line, or a
// system's or an architecture's name) is a program like the others,
// checked alone on every target its condition admits and passed over,
// with words, on the others (#2366). Before, checker.ProgramFiles took
// every conditioned main for one half of a pair, a program split by
// system, and left it out, so deox check ./dir/... and deox fix never
// read it, on any target, the host's included. A directory with one
// program split by system, main_linux.dx and main_windows.dx with files
// they share, is one package as before: conditioned mains do not make a
// directory one of programs.
func TestLoneConditionedPrograms(t *testing.T) {
	cache, root := t.TempDir(), t.TempDir()
	writeFiles(t, root, map[string]string{
		"progs/a.dx":          "fn main() {\n    println(\"a\")\n}\n",
		"progs/b.dx":          "fn main() {\n    println(\"b\")\n}\n",
		"progs/c.dx":          "@build(os != \"wasi\")\n\nfn main() {\n    let x: int = \"not a number\"\n    println(f\"{x}\")\n}\n",
		"progs/d_wasi.dx":     "fn main() {\n    let y: bool = 7\n    println(f\"{y}\")\n}\n",
		"pkg/main_linux.dx":   "fn main() {\n    println(f\"{helper()} on linux\")\n}\n",
		"pkg/main_windows.dx": "fn main() {\n    println(f\"{helper()} on windows\")\n}\n",
		"pkg/util.dx":         "fn helper() -> int => 1\n",
	})
	// The host's target reads c.dx, a program its condition admits, and
	// finds its error; d_wasi.dx is not for it.
	out, errs, code := cli(t, cache, root, "", "check", "-target", "linux/amd64", "./progs/...")
	if code == 0 || !strings.Contains(errs, "c.dx:4:") || strings.Contains(errs, "d_wasi.dx") || !strings.Contains(out, "skip  progs/d_wasi.dx (not built for linux/amd64)") {
		t.Errorf("deox check -target linux/amd64 ./progs/...: exit %d, want c.dx's error, and d_wasi.dx passed over with words\n%s%s", code, out, errs)
	}
	// wasi reads d_wasi.dx and passes c.dx over, with words.
	out, errs, code = cli(t, cache, root, "", "check", "-target", "wasi/wasm32", "./progs/...")
	if code == 0 || !strings.Contains(errs, "d_wasi.dx:2:") || strings.Contains(errs, "c.dx") || !strings.Contains(out, "skip  progs/c.dx (not built for wasi/wasm32)") {
		t.Errorf("deox check -target wasi/wasm32 ./progs/...: exit %d, want d_wasi.dx's error, and c.dx passed over with words\n%s%s", code, out, errs)
	}
	// deox fix reads it too: the error has no fix, and is said, on the
	// target its condition admits alone. A single target's fix passes
	// over a program not for it, as -target all does (syntax's review:
	// the host's fix of docs' code/ said web_fetch_wasi.dx's errors).
	if out, errs, code := cli(t, cache, root, "", "fix", "-n", "-target", "linux/amd64", "./progs/..."); code != 1 || !strings.Contains(errs, "c.dx:4:") || strings.Contains(errs, "d_wasi.dx") {
		t.Errorf("deox fix -n -target linux/amd64 ./progs/...: exit %d, want c.dx's error said, and nothing of d_wasi.dx\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, root, "", "fix", "-n", "-target", "wasi/wasm32", "./progs/..."); code != 1 || !strings.Contains(errs, "d_wasi.dx:2:") || strings.Contains(errs, "c.dx") {
		t.Errorf("deox fix -n -target wasi/wasm32 ./progs/...: exit %d, want d_wasi.dx's error said, and nothing of c.dx\n%s%s", code, out, errs)
	}
	// A file named on the command line that the target does not build is
	// no success: fix says so in check's words and exits 1, as deox check
	// of the same file does (rename's review). Only a sweep passes it
	// over quietly.
	const excluded = "this file's @build condition excludes it from a build for wasi/wasm32"
	_, cerrs, ccode := cli(t, cache, root, "", "check", "-target", "wasi/wasm32", "progs/c.dx")
	if ccode != 1 || !strings.Contains(cerrs, excluded) {
		t.Fatalf("deox check -target wasi/wasm32 progs/c.dx: exit %d, want 1 and %q\n%s", ccode, excluded, cerrs)
	}
	if out, errs, code := cli(t, cache, root, "", "fix", "-n", "-target", "wasi/wasm32", "progs/c.dx"); code != 1 || !strings.Contains(errs, excluded) {
		t.Errorf("deox fix -n -target wasi/wasm32 progs/c.dx: exit %d, want 1 and check's %q\n%s%s", code, excluded, out, errs)
	}
	// One program split by system stays one package, on both systems.
	for _, tg := range []string{"linux/amd64", "windows/amd64"} {
		if out, errs, code := cli(t, cache, root, "", "check", "-target", tg, "./pkg/..."); code != 0 {
			t.Errorf("deox check -target %s ./pkg/...: exit %d, want one package that checks\n%s%s", tg, code, out, errs)
		}
	}
}
