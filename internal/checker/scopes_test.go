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
`
	const fn = "fn f(borrowed: string, owned: own string) -> Result[(), Error] {\n"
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
        s.wait()?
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
        s.wait()?
    }`, "closure captures borrowed, which is a borrow, but the closure outlives this scope; capture an owned copy: let borrowed = borrowed.copy() before the closure"},
		{"what is captured is shareable", `let counter = ref mut List[int]()
    with s = task.scope() {
        s.start(fn() -> Result[int, Error] { return Ok(1) })
        s.start(fn() -> Result[int, Error] { return Ok(counter.len() as int) })
        s.wait()?
    }`, "spawned task captures counter of type ref mut List[int], which is not shareable (SPEC §6.3)"},
		{"a closure value is refused", `let name = owned.copy()
    let work = fn() -> Result[size, Error] { return Ok(name.len()) }
    with s = task.scope() {
        s.start(work)
        s.wait()?
    }`, "start starts a task on work, a function value of type fn() -> Result[size, Error] that is not shareable: it may carry an environment that belongs to this task (SPEC §6.3). Pass the closure itself: s.start(fn() { ... })"},
	}
	for _, tc := range cases {
		checkScopeCase(t, tc.name, head+fn+"    "+tc.body+"\n    return Ok\n}\nfn main() {}\n", tc.want)
	}
}

// checkScopeCase checks src: clean when want is empty, else exactly
// the one error want.
func checkScopeCase(t *testing.T, name, src, want string) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		_, errs := Check(Config{StdRoot: stdRoot}, "scopes.dx", []byte(src))
		var msgs []string
		for _, e := range errs {
			msgs = append(msgs, e.Msg)
		}
		if want == "" {
			if len(msgs) > 0 {
				t.Errorf("want no error, got:\n%s", strings.Join(msgs, "\n"))
			}
			return
		}
		if len(msgs) != 1 || msgs[0] != want {
			t.Errorf("want the one error\n%s\ngot:\n%s", want, strings.Join(msgs, "\n"))
		}
	})
}

// TestScopeChecks holds a task scope to its static rules
// (docs/scopes.md, step 2): every path falling off the with waits, a
// handle is taken after its scope has waited, a Scope is bound only by
// with, and its error type can hold a task.Error. Each refusal is
// checked whole, with the code its message says to write accepted.
func TestScopeChecks(t *testing.T) {
	const head = `import "task"
enum Fail {
    Broke(int)
    Stopped(task.Error)
}
fn (f: Fail) message() -> string { return "fail" }
enum Bad {
    Broke(int)
}
fn (b: Bad) message() -> string { return "bad" }
fn one() -> Result[int, Error] { return Ok(1) }
`
	const fn = "fn f(c: bool) -> Result[(), Error] {\n"
	cases := []struct {
		name, decls, body, want string
	}{
		{"falls off without wait", "", `with s = task.scope() {
        s.start(one)
    }`, "the scope s is not waited for when the block ends here; end the block with s.wait()?, which returns the first error of its tasks"},
		{"falls off after wait", "", `with s = task.scope() {
        s.start(one)
        s.wait()?
    }`, ""},
		{"waits on one branch", "", `with s = task.scope() {
        s.start(one)
        if c { s.wait()? }
    }`, "the scope s is not waited for when the block ends here; end the block with s.wait()?, which returns the first error of its tasks"},
		{"waits or leaves on each branch", "", `with s = task.scope() {
        s.start(one)
        if c { s.wait()? } else { return Ok }
    }`, ""},
		{"waits by match", "", `with s = task.Scope[Fail].new() {
        s.start(fn() -> Result[int, Fail] { return Ok(1) })
        match s.wait() {
            Ok(_)  => print("ok")
            Err(e) => print(e.message())
        }
    }`, ""},
		{"left by return", "", `with s = task.scope() {
        s.start(one)
        if c { return Ok }
        s.wait()?
    }`, ""},
		{"left by break", "", `loop {
        with s = task.scope() {
            s.start(one)
            break
        }
    }`, ""},
		{"left by continue", "", `for i in 0..3 {
        with s = task.scope() {
            s.start(one)
            if c { continue }
            s.wait()?
        }
    }`, ""},
		{"take before wait", "", `with s = task.scope() {
        let h = s.start(one)
        print(f"{h.take()}")
        s.wait()?
    }`, "h.take() reads the result of a task that may still be running; call s.wait()? before it"},
		{"take after wait", "", `with s = task.scope() {
        let h = s.start(one)
        s.wait()?
        print(f"{h.take()}")
    }`, ""},
		{"take where one path waited", "", `loop {
        with s = task.scope() {
            let h = s.start(one)
            if c { s.wait()? }
            print(f"{h.take()}")
            break
        }
    }`, "h.take() reads the result of a task that may still be running; call s.wait()? before it"},
		{"take of a handle not bound", "", `with s = task.scope() {
        print(f"{s.start(one).take()}")
        s.wait()?
    }`, "s.start(one).take() reads the result of a task that may still be running; call s.wait()? before it"},
		{"a scope bound by let", "", `let s = task.scope()`,
			"a task.Scope is bound by with, so that its tasks end at a brace: write with s = task.scope() { ... }"},
		{"a scope taken by own", "fn run(s: own task.Scope[Error]) {}\n", `with s = task.scope() {
        s.wait()?
    }`, "a task.Scope is bound by with, so that its tasks end at a brace, and s would take it out of its block: take it by borrow, s: task.Scope[Error], which lets the function start tasks in the caller's scope"},
		{"a scope taken by borrow", "fn run(s: task.Scope[Error]) { s.start(one) }\n", `with s = task.scope() {
        run(s)
        s.wait()?
    }`, ""},
		{"a scope in a field", "struct Pool {\n    s: task.Scope[Error]\n}\n", ``,
			"a task.Scope is bound by with, so that its tasks end at a brace, and a field of Pool would let it outlive the block: remove the field s, and pass the scope by borrow to what starts its tasks"},
		{"an error that cannot hold a cancellation", "", `with s = task.Scope[Bad].new() {
        s.wait()?
    }`, "task.Scope[Bad] needs Bad to hold a cancellation: add a variant Cancelled(task.Error), or use task.scope(), whose errors are boxed"},
		{"an error that holds a cancellation", "", `with s = task.Scope[Fail].new() {
        s.wait()?
    }`, ""},
	}
	for _, tc := range cases {
		checkScopeCase(t, tc.name, head+tc.decls+fn+"    "+tc.body+"\n    return Ok\n}\nfn main() {}\n", tc.want)
	}
}
