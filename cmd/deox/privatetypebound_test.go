package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFixPrivateTypeBound checks deox fix on private generic types that
// write a marker their fields ask already (#608 step 14): the fix
// removes it, keeping a marker the fields do not ask and an interface
// bound, and two each asked only through the other's; the program the
// fix writes runs, a second fix changes nothing, and the instances it
// refuses are those the program refused before.
func TestFixPrivateTypeBound(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `interface Named {
    fn name() -> string
}

struct Tag {
    s: string
}

fn (t: Tag) name() -> string => t.s

fn (t: Tag) hash() -> u64 => 7

fn (t: Tag) equals(o: Tag) -> bool => t.s == o.s

struct Cache[K: hashable + equatable, V] {
    m: Map[K, V]
}

struct Kept[K: hashable + copyable, V] {
    m: Map[K, V]
}

struct ByName[K: Named + hashable + equatable] {
    s: Set[K]
}

// Each asked only through the other's: both stay.
struct Ring[T: hashable] {
    b: Option[Back[T]]
}

struct Back[T: hashable] {
    a: Option[Ring[T]]
}

fn main() {
    let c = Cache[int, string]{ m: [int, string]{} }
    let k = Kept[int, bool]{ m: [int, bool]{} }
    let b = ByName[Tag]{ s: [Tag]{} }
    let r = Ring[int]{ b: None }
    println(f"{c.m.len()} {k.m.len()} {b.s.len()} {r.b.is_none()}")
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
		"struct Cache[K, V] {",
		"struct Kept[K: copyable, V] {",
		"struct ByName[K: Named] {",
		"struct Ring[T: hashable] {",
		"struct Back[T: hashable] {",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "0 0 0 true\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 {
		t.Fatalf("deox fix again: exit %d\n%s%s", code, out, errs)
	}
	again, err := os.ReadFile(filepath.Join(dir, "main.dx"))
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(got) {
		t.Errorf("a second deox fix changed the program:\n%s", again)
	}
	// The instances refused: the same, at the same places, before the
	// fix and after it (the fix changes no line count).
	bad := `
fn bad1(c: Cache[List[int], int]) -> int => 0
fn bad2(k: Kept[List[int], int]) -> int => 0
fn bad3(r: Ring[fn() -> int]) -> int => 0
fn bad4(b: ByName[int]) -> int => 0
`
	refused := func(src string) []string {
		d := t.TempDir()
		writeFiles(t, d, map[string]string{"main.dx": src + bad})
		_, errs, _ := cli(t, cache, d, "", "check", "main.dx")
		var at []string
		for _, line := range strings.Split(errs, "\n") {
			if f := strings.SplitN(line, ":", 4); len(f) == 4 && strings.HasSuffix(f[0], "main.dx") {
				if n := strings.Count(src, "\n"); len(f[1]) > 0 && atoi(f[1]) > n {
					at = append(at, f[1]+":"+f[2])
				}
			}
		}
		return at
	}
	before, after := refused(src), refused(string(got))
	if strings.Join(before, " ") != strings.Join(after, " ") || len(before) != 4 {
		t.Errorf("the instances refused before the fix, %v, and after it, %v, differ (want 4 each)", before, after)
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}
