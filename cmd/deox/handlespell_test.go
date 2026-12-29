package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFixHandleSpellings checks deox fix on the spellings #608 step 12
// refuses: `ref mut` becomes `shared` (the checker's, part 9c-2), `weak
// mut T` `shared T`, `weak T` `ref T` and `weak x` `x.copy()`, a second
// handle (the parser's, since weak is no keyword, 9c-3B), and
// `w.upgrade()` `Some(w)`, or `Some(w.copy())` for a former `weak T`;
// and the program the fix writes runs, its back link now keeping the
// parent alive and the cycle collected.
func TestFixHandleSpellings(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "runtime"

struct Folder {
    name: string
    parent: Option[weak mut Folder]
    children: List[ref mut Folder]
}

struct Label {
    text: string
}

fn (f: own Folder) drop() => println(f"drop {f.name}")

fn add(parent: ref mut Folder, name: string) -> ref mut Folder {
    let child = ref mut Folder{ name: name, parent: Some(weak parent), children: [] }
    parent.children.push(child)
    return child
}

fn up(f: ref mut Folder) -> string {
    return match f.parent {
        Some(w) => match w.upgrade() {
            Some(p) => p.name
            None    => "gone"
        }
        None    => "none"
    }
}

fn main() {
    let label = ref Label{ text: "x" }
    let seen: weak Label = weak label
    {
        let root = ref mut Folder{ name: "root", parent: None, children: [] }
        let src = add(root, "src")
        println(f"{up(src)} {up(root)} {label.text}")
    }
    runtime.collect_cycles()
    let text = match seen.upgrade() {
        Some(l) => l.text
        None    => "gone"
    }
    println(f"end {text} {seen.text}")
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
		"parent: Option[shared Folder]",
		"children: List[shared Folder]",
		"fn add(parent: shared Folder, name: string) -> shared Folder {",
		"let child = shared Folder{ name: name, parent: Some(parent.copy()), children: [] }",
		"Some(w) => match Some(w) {",
		"let seen: ref Label = label.copy()",
		"let text = match Some(seen.copy()) {",
		"let root = shared Folder{ name: \"root\", parent: None, children: [] }",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	for _, gone := range []string{"ref mut", "weak", "upgrade()"} {
		if strings.Contains(string(got), gone) {
			t.Errorf("deox fix left %q:\n%s", gone, got)
		}
	}
	// The parent the child points back at is alive: upgrade()'s None
	// branch did not run before the fix and cannot after. The tree's
	// cycle is collected where the program asks, its drops then.
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "root none x\ndrop root\ndrop src\nend x x\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}
