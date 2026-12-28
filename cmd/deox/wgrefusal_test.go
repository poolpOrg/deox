package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wgRefusalProgram is gpu's probe of #2102: main calls done on an empty
// wait group, which is refused with a panic. While main's cleanup waits
// for its group, T counts one task in with add(1), starts it and waits
// for it. The refused add left the count at -1, so T's add brought it to
// 0 and the wait returned before the counted task had done anything; a
// refused add must leave the count as it was.
const wgRefusalProgram = `import "sync"
import "task"
import "time"

let mut worked = false

fn main() {
    let wg = sync.wait_group()
    let g = task.group()
    let wt = wg.copy()
    g.start(fn() {
        time.sleep(time.millisecond * 50)
        wt.add(1)
        let ww = wt.copy()
        let inner = task.group()
        inner.start(fn() {
            time.sleep(time.millisecond * 200)
            unsafe { worked = true }
            ww.done()
        })
        wt.wait()
        let mut w = false
        unsafe { w = worked }
        println(f"wait returned; the counted task had worked: {w}")
    })
    time.sleep(time.millisecond * 10)
    wg.done()
}
`

// TestWaitGroupRefusal runs wgRefusalProgram under ThreadSanitizer with
// four workers, on both backends (#2102): the refused done panics once,
// the wait returns only after the counted task, and nothing races.
func TestWaitGroupRefusal(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			dir := t.TempDir()
			src := filepath.Join(dir, "wg.dx")
			if err := os.WriteFile(src, []byte(wgRefusalProgram), 0o644); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, "wg")
			cmd := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=thread -g")
			if out, err := cmd.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "tsan") || strings.Contains(string(out), "sanitize") {
					t.Skipf("this C compiler has no ThreadSanitizer to link:\n%s", out)
				}
				t.Fatalf("build: %v\n%s", err, out)
			}
			for i := 0; i < 3; i++ {
				run := exec.Command(bin)
				run.Env = append(os.Environ(), "DEOX_WORKERS=4")
				out, err := run.CombinedOutput()
				text := string(out)
				if err == nil || strings.Count(text, "wait group count went negative") != 1 ||
					!strings.Contains(text, "the counted task had worked: true") || strings.Contains(text, "ThreadSanitizer") {
					t.Fatalf("run %d: want one refusal, a wait that returns after the work, and no race (exit %v):\n%s", i+1, err, text)
				}
			}
		})
	}
}
