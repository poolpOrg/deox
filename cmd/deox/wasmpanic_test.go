package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWasmPanicNamesItself: under WebAssembly a panic runs every frame's
// cleanup before it is reported, and a cleanup can wait: a task group's
// drop waits for its tasks. Two programs whose panic used to come out as
// "every task is waiting, and nothing can wake one: a deadlock", with
// the panic's own message lost:
//
//   - one that starts more tasks than the module's memory holds: the
//     group counted the task it could not make, and its drop waited
//     for it. The runtime now gives the count back and says what ran
//     out (run here with the memory capped, so that it runs out fast);
//   - one whose panic's cleanup waits for a task nothing can end: the
//     scheduler now says which panic's cleanup waited.
func TestWasmPanicNamesItself(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	cache, dir := t.TempDir(), t.TempDir()
	progs := map[string]string{
		"many.dx": `import "task"

fn main() {
    let g = task.group()
    let mut ins = [chan int][]
    for _ in 0..2000 {
        let c = chan int()
        ins.push(c)
        g.start(fn() { discard <-c })
    }
    for c in ins { c <- 1 }
    g.wait()
    println("all started")
}
`,
		"wait.dx": `import "sync"
import "task"
import "time"

fn main() {
    let g = task.group()
    let never = sync.wait_group()
    never.add(1)
    let w = never
    g.start(fn() { w.wait() })
    time.sleep(time.millisecond)
    panic("main gave up")
}
`,
	}
	for name, src := range progs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		prog    string
		flags   []string // wasmtime's
		want    []string
		notWant string
	}{
		// 2,000 tasks of 320 KiB in a memory of 256 MiB.
		{"many.dx", []string{"-W", "max-memory-size=268435456"}, []string{"panic: out of memory for a task's stack", "320 KiB"}, "deadlock"},
		{"wait.dx", nil, []string{"panic: main gave up", "its cleanup waited"}, "a deadlock"},
	} {
		t.Run(c.prog, func(t *testing.T) {
			mod := filepath.Join(dir, strings.TrimSuffix(c.prog, ".dx")+".wasm")
			if out, errs, code := cli(t, cache, dir, "", "build", "-target", "wasi/wasm32", "-o", mod, c.prog); code != 0 {
				t.Fatalf("deox build: exit %d\n%s%s", code, out, errs)
			}
			out, err := exec.Command("wasmtime", append(append([]string{"run"}, c.flags...), mod)...).CombinedOutput()
			if err == nil {
				t.Fatalf("the program did not panic:\n%s", out)
			}
			for _, w := range c.want {
				if !strings.Contains(string(out), w) {
					t.Errorf("the panic does not say %q:\n%s", w, out)
				}
			}
			if strings.Contains(string(out), c.notWant) {
				t.Errorf("the panic is reported as %q:\n%s", c.notWant, out)
			}
		})
	}
}
