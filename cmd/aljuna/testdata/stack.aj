// Stack sizes (SPEC §6.1): the main task's large stack, the default of
// a spawned task, runtime.with_stack, and running out of each.
//
//   stack MODE N
import "os"
import "runtime"
import "strings"

fn down(n: int) -> int {
    if n == 0 { return 0 }
    return 1 + down(n - 1)
}

// deep carries more arguments than fit in a glance, integers and
// floats, so that a register lost on the way down shows in the sum.
fn deep(n: int, a: int, b: int, c: int, d: int, e: int, x: f64, y: f64) -> f64 {
    if n == 0 { return f64(a + b + c + d + e) + x + y }
    return deep(n - 1, a + 1, b + 2, c + 3, d + 4, e + 5, x + 0.5, y + 0.25) + 1.0
}

// The pages mapped by this process, from /proc; 0 where there is none.
fn mapped_pages() -> int {
    let text = os.read_file("/proc/self/statm") or return 0
    let fields = strings.split(text, " ")
    return strings.parse_int(fields.get(0) or "0") or 0
}

// One round of tasks of mixed stack sizes, all finished on return: the
// sum of what they computed.
fn round(tasks: int, depth: int) -> int {
    let done = chan int(8)
    for i in 0..tasks {
        let d = done.copy()
        let kind = i % 8
        spawn fn() {
            if kind == 5 {
                d <- runtime.with_stack_get(1 << 20, fn() => down(depth))
            } else if kind == 6 {
                d <- runtime.with_stack_get(4 << 20, fn() => down(depth))
            } else if kind == 7 {
                // Two stacks held at once, the larger inside the smaller.
                d <- runtime.with_stack_get(1 << 20, fn() => runtime.with_stack_get(16 << 20, fn() => down(depth)))
            } else {
                d <- down(1000)
            }
        }
    }
    var sum = 0
    for _ in 0..tasks { sum += <-done or 0 }
    return sum
}

fn main() {
    let args = os.args()
    let mode = args.get(1) or ""
    let n = strings.parse_int(args.get(2) or "0") or 0
    if mode == "main" {
        print(f"{down(n)}")
    } else if mode == "args" {
        print(f"{deep(n, 1, 2, 3, 4, 5, 0.5, 0.25):.2f}")
    } else if mode == "spawn" {
        let done = chan int()
        let d = done.copy()
        spawn fn() { d <- down(n) }
        print(f"{<-done or -1}")
    } else if mode == "big" {
        // A spawned task that asks for 64 MiB.
        let done = chan int()
        let d = done.copy()
        spawn fn() { d <- runtime.with_stack_get(64 << 20, fn() => down(n)) }
        print(f"{<-done or -1}")
    } else if mode == "small" {
        // A request below the default gets the default.
        print(f"{runtime.with_stack_get(1, fn() => down(n))}")
    } else if mode == "borrow" {
        // The closure borrows a local of the frame that called it.
        var out = List[int]()
        runtime.with_stack(32 << 20, fn() { out.push(down(n)) })
        print(f"{out.get(0) or -1} {down(100)}")
    } else if mode == "park" {
        // The task waits on a channel while it runs on the other stack,
        // and is resumed there, on whichever thread takes it.
        let work = chan int()
        let w = work.copy()
        spawn fn() {
            for i in 0..200 { w <- i }
            close(w)
        }
        let total = runtime.with_stack_get(32 << 20, fn() {
            var sum = 0
            for v in work { sum += v + down(n) }
            return sum
        })
        print(f"{total}")
    } else if mode == "mixed" {
        // n rounds; the mapping is measured once the pools are warm and
        // again at the end.
        var sum = 0
        for _ in 0..8 { sum += round(64, 8000) }
        let warm = mapped_pages()
        for _ in 0..n { sum += round(64, 8000) }
        print(f"{sum} {warm} {mapped_pages()}")
    } else {
        eprint("usage: stack main|args|spawn|big|small|borrow|park|mixed N")
        os.exit(2)
    }
}
