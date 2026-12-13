package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFixIoErrorTo checks deox fix on an io.Error literal and patterns
// written before io.Error gained to (#1480, step 5): the literal gets
// to: "", each pattern to: _, one with a trailing comma, and the
// program the fix writes runs as it ran before.
func TestFixIoErrorTo(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "io"
import "os"

fn kind_of(r: Result[string, io.Error]) -> string {
    return match r {
        Ok(_) => "ok"
        Err(io.Error{ kind: NotFound, op: _, path: _ }) => "missing"
        Err(io.Error{
            kind: Permission,
            op: _,
            path: _,
        }) => "denied"
        Err(_) => "other"
    }
}

fn main() {
    let e = io.Error{ kind: io.Kind.NotFound, op: "open", path: "/a" }
    println(e.message())
    println(kind_of(os.read_file("/nope/x")))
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
		`io.Error{ kind: io.Kind.NotFound, op: "open", path: "/a", to: "" }`,
		`io.Error{ kind: NotFound, op: _, path: _, to: _ }`,
		"to: _,",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "open /a: not found\nmissing\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}
