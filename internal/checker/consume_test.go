package checker

import (
	"strings"
	"testing"
)

// TestTakeAndWaitConsume checks that task.Handle.take and
// js.Promise.wait use up what they are called on (#608 step 10): their
// bodies end with drop, so a second take or a second wait of the same
// value is a use after a move, at compile time. A copy of a Handle is
// another value that shares the task's slot: its take is checked when
// it runs (task.dx).
func TestTakeAndWaitConsume(t *testing.T) {
	t.Run("take", func(t *testing.T) {
		const src = `import "task"

fn main() -> Result[(), Error] {
    with s = task.scope() {
        let h = s.start(fn() { return Ok(1) })
        s.wait()?
        let a = h.take()
        let b = h.take()
        println(f"{a + b}")
    }
    return Ok
}
`
		_, errs := Check(Config{StdRoot: stdRoot}, "take.dx", []byte(src))
		if len(errs) != 1 || errs[0].Pos.Line != 8 || !strings.Contains(errs[0].Msg, "h was moved into take at line 7") {
			t.Errorf("a second take: %v", errs)
		}
	})
	t.Run("wait", func(t *testing.T) {
		const js = "export function later() { return Promise.resolve(1); }\n"
		_, errs := checkJS(t, `import "js"

extern "js" fn later() -> js.Promise[i32]

fn main() -> Result[(), js.Error] {
    let mut p: Option[js.Promise[i32]] = None
    unsafe { p = Some(later()) }
    let q = p or return Ok
    let a = q.wait()?
    let b = q.wait()?
    println(f"{a + b}")
    return Ok
}
`, js)
		if len(errs) != 1 || errs[0].Pos.Line != 10 || !strings.Contains(errs[0].Msg, "q was moved into wait at line 9") {
			t.Errorf("a second wait: %v", errs)
		}
	})
}
