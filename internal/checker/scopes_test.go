package checker

import (
	"strings"
	"testing"
)

// TestTaskScopes holds a task scope's start (std/task, docs/scopes.md)
// to what spawn fn() { ... } is held to: the closure captures by move,
// what it captures must be shareable, and a function value with an
// environment is refused. What is allowed checks clean; what is refused
// gives exactly the one error, which says what to write instead.
func TestTaskScopes(t *testing.T) {
	const head = `import "task"
import "io"
enum Fail {
    Broke(int)
    Stopped(task.Error)
}
fn (f: Fail) message() -> string { return "fail" }
fn read(path: string) -> Result[int, io.Error] { return Ok(path.len() as int) }
fn named() -> Result[int, Fail] { return Ok(1) }
fn f(borrowed: string, owned: own string) -> Result[(), Error] {
`
	cases := []struct {
		name, body, want string
	}{
		{"boxed scope", `with s = task.scope() {
        let name = owned.copy()
        let a = s.start(fn() { return Ok(read(name)?) })
        let b = s.start(fn() -> Result[string, Error] { return Ok("b") })
        s.wait()?
        print(f"{a.take()} {b.take()}")
    }`, ""},
		{"typed scope", `with s = task.Scope[Fail].new() {
        let h = s.start(fn() {
            task.check()?
            if task.cancelled() { return Err(Fail.Broke(1)) }
            return Ok(2)
        })
        match s.wait() {
            Ok(_)  => print(f"{h.take()}")
            Err(e) => print(e.message())
        }
    }`, ""},
		{"check into the boxed error", `with s = task.scope() {
        s.start(fn() {
            task.check()?
            return Ok(())
        })
        s.wait()?
    }`, ""},
		{"a named function", `with s = task.Scope[Fail].new() {
        let h = s.start(named)
        s.wait()?
        print(f"{h.take()}")
    }`, ""},
		{"a capture moves", `with s = task.scope() {
        s.start(fn() { return Ok(owned.len()) })
    }
    print(owned)`, "owned was moved at line 12 and cannot be used again; call owned.copy() at line 12 if both uses are needed"},
		{"a capture is not consumed", `with s = task.scope() {
        let name = owned.copy()
        let h = s.start(fn() { return Ok(name) })
        s.wait()?
        print(h.take())
    }`, "cannot move name out of a closure that may be called again; call name.copy() here if both uses are needed"},
		{"a borrow is not captured", `with s = task.scope() {
        s.start(fn() { return Ok(borrowed.len()) })
    }`, "closure captures borrowed, which is a borrow, but the closure outlives this scope; capture an owned copy: let borrowed = borrowed.copy() before the closure"},
		{"what is captured is shareable", `let counter = ref mut List[int]()
    with s = task.scope() {
        s.start(fn() -> Result[int, Error] { return Ok(1) })
        s.start(fn() -> Result[int, Error] { return Ok(counter.len() as int) })
    }`, "spawned task captures counter of type ref mut List[int], which is not shareable (SPEC §6.3)"},
		{"a closure value is refused", `let name = owned.copy()
    let work = fn() -> Result[size, Error] { return Ok(name.len()) }
    with s = task.scope() {
        s.start(work)
    }`, "start starts a task on work, a function value of type fn() -> Result[size, Error] that is not shareable: it may carry an environment that belongs to this task (SPEC §6.3). Pass the closure itself: s.start(fn() { ... })"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := head + "    " + tc.body + "\n    return Ok\n}\nfn main() {}\n"
			_, errs := Check(Config{StdRoot: stdRoot}, "scopes.dx", []byte(src))
			var msgs []string
			for _, e := range errs {
				msgs = append(msgs, e.Msg)
			}
			if tc.want == "" {
				if len(msgs) > 0 {
					t.Errorf("want no error, got:\n%s", strings.Join(msgs, "\n"))
				}
				return
			}
			if len(msgs) != 1 || msgs[0] != tc.want {
				t.Errorf("want the one error\n%s\ngot:\n%s", tc.want, strings.Join(msgs, "\n"))
			}
		})
	}
}
