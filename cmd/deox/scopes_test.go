package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestScopePanicJoins is step 6 of docs/scopes.md: a parent that panics
// while its tasks read a list borrowed from the frame above unwinds its
// frames innermost first, so the scope's destructor cancels the tasks
// and waits for them before the frame that owns the list drops it. The
// tasks read it without parking, so a cancel does not end them at
// once; under AddressSanitizer, a drop before they end is a use after
// free. Under both backends.
func TestScopePanicJoins(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "panic.dx")
	if err := os.WriteFile(src, []byte(scopePanicProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			bin := filepath.Join(dir, "panic-"+backend)
			build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
			build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address -g")
			if out, err := build.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
					t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
				}
				t.Fatalf("build: %v\n%s", err, out)
			}
			out, err := exec.Command(bin).CombinedOutput()
			text := string(out)
			if err == nil {
				t.Fatalf("the program did not fail on its panic:\n%s", text)
			}
			if strings.Contains(text, "AddressSanitizer") {
				t.Fatalf("a task read what the frame above had dropped:\n%s", text)
			}
			dropped := strings.Index(text, "dropped the frame that owns xs")
			if !strings.Contains(text, "panic: the parent fails while its tasks read xs") || dropped < 0 {
				t.Fatalf("the panic and the outer frame's drop:\n%s", text)
			}
			for _, k := range []string{"0", "1", "2", "3"} {
				at := strings.Index(text, "task "+k+" read 139000000")
				if at < 0 || at > dropped {
					t.Errorf("task %s did not end before the frame that owns xs dropped it:\n%s", k, text)
				}
			}
		})
	}
}

const scopePanicProgram = `import "task"
import "time"

struct Guard { name: string }
fn (g: own Guard) drop() { eprintln(f"dropped {g.name}") }

fn sum(xs: List[string]) -> Result[int, Error] {
    with s = task.scope() {
        for k in 0..4 {
            s.start(fn() {
                let mut n = 0
                for _ in 0..100000 {
                    for x in xs { n += x.len() as int }
                }
                eprintln(f"task {k} read {n}")
                return Ok(n)
            })
        }
        time.sleep(time.millisecond)
        panic("the parent fails while its tasks read xs")
    }
}

fn main() {
    let g = Guard{ name: "the frame that owns xs" }
    let mut xs = [string][]
    for i in 0..100 { xs.push(f"item number {i}") }
    discard sum(xs)
    eprintln(g.name)
}
`
