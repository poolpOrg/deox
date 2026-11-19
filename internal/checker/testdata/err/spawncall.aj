// spawn starts a task on a call whose callee and operands can be handed
// over: a named function, a method that owns its receiver, a function
// value that may cross tasks. Anything else is a spawned closure.
import "sync"

interface Job {
    fn run(own, out: own chan int)
}

struct Add {
    k: int
    name: string
}

fn (a: own Add) run(out: own chan int) { out <- a.k }

fn (a: Add) peek(out: own chan int) { out <- a.k }

fn each(k: int, out: own chan int) { out <- k }

fn run_job[J: Job + shareable](j: own J, out: own chan int) {
    spawn j.run(out)  // ERROR "spawn cannot start a task on a method reached through an interface or a type parameter"
}

fn run_any[F: fn(int, own chan int)](f: own F, out: own chan int) {
    spawn f(1, out)  // ERROR "a function value of type F that is not shareable"
}

fn main() {
    let out = chan int(8)
    let base = 10
    let adder = fn(k: int, to: own chan int) { to <- k + base }
    spawn adder(1, out.copy())  // ERROR "spawn calls adder, a function value of type fn(int, own chan int) that is not shareable"
    let a = Add{ k: 1, name: "a".copy() }
    spawn a.peek(out.copy())  // ERROR "spawn passes the receiver a by borrow, but the task may outlive it"
    let h = ref Add{ k: 2, name: "h".copy() }
    spawn h.peek(out.copy())  // ERROR "spawn cannot start a task on a method called through a handle"
    let wg = sync.wait_group()
    spawn wg.done()                 // ERROR "spawn cannot start a task on a built-in method"
    spawn print("hello")            // ERROR "spawn"
    spawn int(3)                    // ERROR "spawn starts a task on a call of a function or a method"
    spawn fn() { print("task") }()  // ERROR "spawn takes the closure itself, not a call of it"
    // What is allowed.
    spawn each(3, out.copy())
    spawn a.run(out.copy())
    let f = each
    spawn f(4, out.copy())
    run_job(Add{ k: 5, name: "j".copy() }, out.copy())
    run_any(each, out)
}
