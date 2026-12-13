package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The promise of #608 step 11 (docs/borrowed-results.md, part 2b-ii):
// a function whose result lies in a parameter by its body, and one
// whose body returns a value of its own, are the same to every caller.
// A caller that compiled against one compiles against the other and
// prints the same, whatever it does with the result past the
// parameter's life; deox doc shows `-> T` for both, and that is all a
// caller sees.
//
// livesLib is the library in two versions: each function returns a
// part of its parameter (lie), or a fresh value of the same text
// (fresh). The caller, livesMain, is the same source for both.
func livesLib(lie bool) string {
	part := func(e string) string {
		if lie {
			return e
		}
		return `f"{` + e + `}"`
	}
	return `pub struct Box {
    pub name: string
    pub tags: List[string]
}

pub struct Res {
    pub name: string
}

pub fn (r: own Res) drop() => println(f"closed {r.name}")

pub interface Named {
    fn label() -> string
}

pub fn name_of(b: Box) -> string => ` + part("b.name") + `

pub fn first_tag(b: Box) -> string => ` + part("b.tags[0]") + `

pub fn res_name(r: Res) -> string => ` + part("r.name") + `

pub fn (b: Box) label() -> string => ` + part("b.name") + `
`
}

const livesMain = `import "example.com/lives/lib"
import "task"

struct Holder {
    s: string
}

fn get(b: lib.Box) -> string => lib.name_of(b)

fn keep(all: mut List[string], s: string) => all.push(s)

fn apply(f: fn(lib.Box) -> string, b: lib.Box) -> string => f(b)

fn show[T: lib.Named](x: T) -> string => x.label()

fn shout(n: lib.Named) -> string => n.label() + "!"

fn main() {
    let mut b = lib.Box{ name: "first" + "", tags: ["t" + "1"] }

    // Stored in a struct, in a list, returned through a function.
    let h = Holder{ s: lib.name_of(b) }
    let mut xs = [string][]
    xs.push(lib.first_tag(b))
    let g = get(b)

    // Sent on a channel.
    let ch = chan string(1)
    ch <- lib.name_of(b)

    // Captured by a closure and by a task.
    let n = lib.name_of(b)
    let f = fn() -> string => n
    let m = lib.name_of(b)
    let mut from_task = ""
    with s = task.scope() {
        let t = s.start(fn() -> string! { return Ok(m + "@task") })
        s.wait() or panic("wait")
        from_task = t.take()
    }

    // Passed to a parameter that keeps it.
    let mut all = [string][]
    keep(&all, lib.name_of(b))

    // Taken as a value, as a function value passed on, through an
    // interface value and through a generic bound.
    let fv = lib.name_of
    let named: lib.Named = b
    let through_iface = shout(named)
    let through_bound = show(b)
    let through_value = apply(lib.name_of, b)

    // Every source changes, then each result is read.
    b.name = "changed"
    b.tags[0] = "changed"
    println(f"{h.s} {xs[0]} {g} {<-ch or "none"} {f()} {from_task} {all[0]}")
    println(f"{fv(b)} {through_iface} {through_bound} {through_value}")

    // Kept after the argument, a resource, is dropped, and in a loop.
    let r = lib.Res{ name: "res" + "" }
    let rn = lib.res_name(r)
    drop(r)
    println(rn)
    for i in 0..3 {
        let mut x = lib.Box{ name: f"loop{i}", tags: [] }
        let y = lib.name_of(x)
        x.name = "gone"
        println(y)
    }
}
`

const livesWant = "first t1 first first first first@task first\nchanged first! first first\nclosed res\nres\nloop0\nloop1\nloop2\n"

// TestLiesAreInvisibleToCallers builds and runs the caller against both
// versions of the library, on both backends: both check, and both print
// livesWant. Run with DEOX_CFLAGS="-fsanitize=address,undefined", each
// build is under the sanitizers.
func TestLiesAreInvisibleToCallers(t *testing.T) {
	slow(t, "four builds of a program")
	cache := t.TempDir()
	for _, lie := range []bool{true, false} {
		dir := t.TempDir()
		files := map[string]string{
			"deox.mod":   "module example.com/lives\n",
			"lib/lib.dx": livesLib(lie),
			"main.dx":    livesMain,
		}
		for name, content := range files {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		version := "fresh"
		if lie {
			version = "lie"
		}
		for _, backend := range []string{"c", "llvm"} {
			out, err := deox(t, cache, nil, "run", "-backend="+backend, filepath.Join(dir, "main.dx"))
			if err != nil || out != livesWant {
				t.Errorf("%s, %s: %v\n%s\nwant\n%s", version, backend, err, out, livesWant)
			}
		}
		if lie {
			// The version that lies does: the library's explain says so,
			// so the test is not passing on two copies of fresh.
			out, err := deox(t, cache, nil, "explain", filepath.Join(dir, "lib"))
			if err != nil || !strings.Contains(out, "name_of returns a part of b") {
				t.Errorf("deox explain lib, in the version that lies: %v\n%s", err, out)
			}
		}
	}
}
