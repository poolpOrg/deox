package checker

import (
	"strings"
	"testing"
)

// TestTaskScopes holds a task scope's start (std/task, docs/scopes.md)
// to what a task's body is held to: the closure captures by move,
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
	const fn = "fn f(borrowed: string, owned: string) -> Result[(), Error] {\n"
	cases := []struct {
		name, body, want string
	}{
		{"boxed scope", `with s = task.scope() {
        let name = owned
        let a = s.start(fn() { return Ok(read(name)?) })
        let b = s.start(fn() -> Result[string, Error] { return Ok("b") })
        s.wait()?
        println(f"{a.take()} {b.take()}")
    }`, ""},
		{"typed scope", `with s = task.Scope[Fail].new() {
        let h = s.start(fn() {
            task.check()?
            if task.cancelled() { return Err(Fail.Broke(1)) }
            return Ok(2)
        })
        match s.wait() {
            Ok(_)  => println(f"{h.take()}")
            Err(e) => println(e.message())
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
        println(f"{h.take()}")
    }`, ""},
		{"a capture from the body is a copy", `with s = task.scope() {
        let name = owned
        s.start(fn() { return Ok(name.len()) })
        println(name)
        s.wait()?
    }`, ""},
		{"a capture is copied, not consumed", `with s = task.scope() {
        let name = owned
        let h = s.start(fn() { return Ok(name) })
        s.wait()?
        println(h.take())
        println(name)
    }`, ""},
		{"a borrow from before the with is captured", `with s = task.scope() {
        s.start(fn() { return Ok(borrowed.len()) })
        s.wait()?
    }
    println(borrowed)`, ""},
		{"what is captured is shareable", `let counter = shared [int][]
    with s = task.scope() {
        s.start(fn() -> Result[int, Error] { return Ok(1) })
        s.start(fn() -> Result[int, Error] { return Ok(counter.len() as int) })
        s.wait()?
    }`, "the task borrows counter, of type shared List[int], which is not shareable (SPEC §6.3): tasks run on other threads at once. Put it in a sync.mutex, or move it into one task"},
		{"a closure value is refused", `let name = owned
    let work = fn() -> Result[int, Error] { return Ok(name.len()) }
    with s = task.scope() {
        s.start(work)
        s.wait()?
    }`, "start starts a task on work, a closure kept in a variable, whose environment the task's start does not hand over; pass the closure itself: s.start(fn() { ... }), or call work in it"},
		// One that captures what is not shareable keeps its refusal of
		// that (#2222: a closure whose captures are shareable may
		// cross, but not as a task's start's argument).
		{"a closure value that captures a handle is refused", `let name = shared [int][]
    let work = fn() -> Result[int, Error] { return Ok(name.len() as int) }
    with s = task.scope() {
        s.start(work)
        s.wait()?
    }`, "start starts a task on work, a function value of type fn() -> int! that is not shareable: it may carry an environment that belongs to this task (SPEC §6.3). Pass the closure itself: s.start(fn() { ... })"},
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
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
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
            Ok(_)  => println("ok")
            Err(e) => println(e.message())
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
        println(f"{h.take()}")
        s.wait()?
    }`, "h.take() reads the result of a task that may still be running; call s.wait()? before it"},
		{"take after wait", "", `with s = task.scope() {
        let h = s.start(one)
        s.wait()?
        println(f"{h.take()}")
    }`, ""},
		{"take where one path waited", "", `loop {
        with s = task.scope() {
            let h = s.start(one)
            if c { s.wait()? }
            println(f"{h.take()}")
            break
        }
    }`, "h.take() reads the result of a task that may still be running; call s.wait()? before it"},
		{"take of a handle not bound", "", `with s = task.scope() {
        println(f"{s.start(one).take()}")
        s.wait()?
    }`, "s.start(one).take() reads the result of a task that may still be running; call s.wait()? before it"},
		{"a scope bound by let", "", `let s = task.scope()`,
			"a task.Scope is bound by with, so that its tasks end at a brace: write with s = task.scope() { ... }"},
		{"a scope taken by own", "fn run(s: task.Scope[Error]) { drop(s) }\n", `with s = task.scope() {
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

// TestScopedBorrows holds the borrowing of a task scope's tasks from the
// frame of the with (docs/scopes.md, step 5): what is declared before
// the with is borrowed and held until the scope waits, a task that
// changes a variable has it alone, and the frame does not use what a
// task changes, nor change what a task reads, before s.wait(). Each
// refusal is checked whole, and the code its message asks for beside it.
func TestScopedBorrows(t *testing.T) {
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	const head = `import "task"
fn fold(xs: []u8) -> u64 { return xs.len() as u64 }
`
	const fn = "fn f(data: []u8, words: List[string], owned: string) -> Result[(), Error] {\n"
	const halves = `let mid = data.len() / 2
    let mut left: u64 = 0
    let mut right: u64 = 0
    `
	cases := []struct {
		name, body, want string
	}{
		{"each task changes its own variable", halves + `with s = task.scope() {
        s.start(fn() { left = fold(data[..mid]); return Ok })
        s.start(fn() { right = fold(data[mid..]); return Ok })
        s.wait()?
    }
    println(f"{left ^ right}")`, ""},
		{"what tasks changed is read after the wait, in the block", halves + `with s = task.scope() {
        s.start(fn() { left = fold(data); return Ok })
        s.wait()?
        println(f"{left}")
    }`, ""},
		{"many tasks read one list", `with s = task.scope() {
        for _ in 0..4 { s.start(fn() { return Ok(words.len()) }) }
        s.wait()?
    }`, ""},
		{"a loop variable over a parameter's list", `with s = task.scope() {
        for w in words { s.start(fn() { return Ok(w.len()) }) }
        s.wait()?
    }`, ""},
		{"the frame reads what tasks read", `with s = task.scope() {
        s.start(fn() { return Ok(words.len()) })
        println(f"{words.len()}")
        s.wait()?
    }`, ""},
		{"a variable made before the with is changed after it", `let mut names = [string][]
    with s = task.scope() {
        s.start(fn() { return Ok(names.len()) })
        s.wait()?
    }
    names.push(owned)`, ""},
		{"two tasks change one variable", halves + `with s = task.scope() {
        s.start(fn() { left = fold(data[..mid]); return Ok })
        s.start(fn() { left = fold(data[mid..]); return Ok })
        s.wait()?
    }`, "two tasks of the scope s change left; give each task a variable of its own, or return each part through its handle and add them after s.wait()?"},
		{"one task changes what another reads", halves + `with s = task.scope() {
        s.start(fn() { left = fold(data); return Ok })
        s.start(fn() { return Ok(left) })
        s.wait()?
    }`, "a task of the scope s changes left and another reads it; give each task a variable of its own, or return the part through its handle and read it after s.wait()?"},
		{"the frame reads what a task changes", halves + `with s = task.scope() {
        s.start(fn() { left = fold(data); return Ok })
        println(f"{left}")
        s.wait()?
    }`, "left is changed by a task of the scope s, so it cannot be read here; read it after s.wait()?"},
		{"a path that has not waited", halves + `with s = task.scope() {
        s.start(fn() { left = fold(data); return Ok })
        if mid > 3 {
            s.wait()?
            return Ok
        }
        println(f"{left}")
        s.wait()?
    }`, "left is changed by a task of the scope s, so it cannot be read here; read it after s.wait()?"},
		{"the frame changes what a task reads", `let mut names = [string][]
    with s = task.scope() {
        s.start(fn() { return Ok(names.len()) })
        names.push(owned)
        s.wait()?
    }`, "names is read by a task of the scope s, so it cannot be changed here; change it after s.wait()?"},
		{"a task that changes is started in a loop", halves + `with s = task.scope() {
        for i in 0..4 { s.start(fn() { left = i as u64; return Ok }) }
        s.wait()?
    }`, "this task changes left and is started in a loop, so several would change it at once; collect the parts through handles instead"},
		{"parts through handles instead", `let mut hs = [task.Handle[u64]][]
    with s = task.scope() {
        for i in 0..4 { hs.push(s.start(fn() { return Ok(i as u64) })) }
        s.wait()?
    }`, ""},
		{"a borrow of what the body made", `with s = task.scope() {
        let mine = [string][]
        for w in mine { s.start(fn() { return Ok(w.len()) }) }
        s.wait()?
    }`, "the task borrows w, which derives from mine, declared inside this with block and dropped before the scope waits; declare mine before the with, or capture an owned copy: let w = w"},
		{"a let of it is a copy", `with s = task.scope() {
        let mine = [string][]
        for w in mine {
            let word = w
            s.start(fn() { return Ok(word.len()) })
        }
        s.wait()?
    }`, ""},
	}
	for _, tc := range cases {
		checkScopeCase(t, tc.name, head+fn+"    "+tc.body+"\n    return Ok\n}\nfn main() {}\n", tc.want)
	}
	// A pub function states its bounds; a private one's are inferred.
	const generic = `import "task"
pub fn count[T](xs: List[T]) -> Result[int, Error] {
    with s = task.scope() {
        let h = s.start(fn() { return Ok(xs.len()) })
        s.wait()?
        return Ok(h.take())
    }
}
fn main() {}
`
	checkScopeCase(t, "a borrowed T needs a shareable bound", generic, "the task borrows xs, of type List[T], which is not shareable (SPEC §6.3): tasks run on other threads at once. Put it in a sync.mutex, or move it into one task")
	checkScopeCase(t, "with the bound", strings.Replace(generic, "count[T]", "count[T: shareable]", 1), "")
}
