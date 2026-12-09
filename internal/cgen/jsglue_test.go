package cgen

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestJSGlueBodies: under the LLVM backend, a function whose body calls
// extern "js" functions and nothing else of deox's (jsGlue) has two
// bodies. Its IR one, which an IR caller calls, and a C one under its C
// name, which a C caller (a generic instance) inlines, in place of the
// thunk into IR that cost a page three functions for each (#1424). A
// function that calls deox code too keeps the thunk.
func TestJSGlueBodies(t *testing.T) {
	dir := t.TempDir()
	src := `@noblock extern "js" fn act(id: string, n: f64)

// Glue: an extern call and a conversion.
fn poke(id: string, n: int) {
    unsafe { act(id, n as f64) }
}

fn twice(n: int) -> int => n * 2

// Not glue: it calls twice too.
fn prod(id: string, n: int) {
    unsafe { act(id, twice(n) as f64) }
}

struct Box[T] {
    v: T
}

// A generic method: an instance is C.
fn (b: Box[T]) go(id: string) {
    poke(id, 1)
    prod(id, 2)
}

fn main() {
    Box[int]{ v: 1 }.go("a")
    poke("b", 2)
    prod("c", 3)
}
`
	if err := os.WriteFile(filepath.Join(dir, "page_wasi.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "page_wasi.js"), []byte("export function act(id, n) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Target: target.Target{OS: "wasi", Arch: "wasm32"}}, dir)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		name string
		glue bool
	}{{"poke", true}, {"prod", false}} {
		def := regexp.MustCompile(`(?m)^[^;\n]*\b(\w*_f_` + f.name + `)\([^;\n]*\)\s*\{`).FindStringSubmatch(c)
		if def == nil {
			t.Fatalf("the C defines no %s:\n%s", f.name, c)
		}
		name := def[1]
		body := c[strings.Index(c, def[0]):]
		body = body[:strings.Index(body, "\n}")]
		thunk := strings.Contains(body, "ll_"+name+"(")
		if f.glue && (thunk || !strings.Contains(body, "dxj_act")) {
			t.Errorf("%s is glue: its C body calls the import, not ll_%s:\n%s", f.name, name, body)
		}
		if !f.glue && !thunk {
			t.Errorf("%s calls deox code too: its C name is a thunk into ll_%s:\n%s", f.name, name, body)
		}
		if !strings.Contains(ll, "@ll_"+name+"(") {
			t.Errorf("%s has no IR body, ll_%s, for its IR callers", f.name, name)
		}
	}
}
