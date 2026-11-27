// Programs for the profiler's tests (prof_test.go), one a mode: each
// spends its time, or its memory, or its waiting, in a place the test
// knows the name of.
import "ffi"
import "os"
import "runtime"
import "strings"
import "sync"
import "time"

// The hot function: nearly all of the CPU time of `hot`.
fn spin(n: int) -> int {
    mut x = 1
    for i in 0..n {
        x = (x * 1103515245 + 12345 + i) % 2147483648
    }
    return x
}

fn cold(n: int) -> int {
    mut s = 0
    for i in 0..n {
        s += i % 7
    }
    return s
}

fn work(rounds: int) -> int {
    mut total = 0
    for round in 0..rounds {
        total += spin(2000000) % 10
        total += cold(2000)
    }
    return total
}

fn burn_a(n: int) -> int {
    mut x = 5
    for i in 0..n {
        x = (x * 214013 + 2531011 + i) % 2147483648
    }
    return x
}

fn burn_b(n: int) -> int {
    mut x = 7
    for i in 0..n {
        x = (x * 69069 + 1 + i) % 2147483648
    }
    return x
}

fn run_a(n: int, out: own chan int) {
    out <- burn_a(n)
}

fn run_b(n: int, out: own chan int) {
    out <- burn_b(n)
}

// A task that waits on a channel nobody sends on until the end.
fn waiter(gate: own chan int, got: own chan int) {
    let v = <-gate or 0
    got <- v
}

fn napper(ms: int, done: own chan int) {
    time.sleep(time.milliseconds(ms))
    done <- 1
}

// Two tasks burn CPU side by side while four wait on a channel and one
// sleeps.
fn tasks(n: int) {
    let ra = chan int(1)
    let rb = chan int(1)
    let gate = chan int()
    let got = chan int(4)
    let done = chan int(1)
    for i in 0..4 {
        spawn waiter(gate.copy(), got.copy())
    }
    spawn napper(100, done.copy())
    spawn run_a(n, ra.copy())
    spawn run_b(n, rb.copy())
    let a = <-ra or 0
    let b = <-rb or 0
    let d = <-done or 0
    for i in 0..4 {
        gate <- i
    }
    mut s = 0
    for i in 0..4 {
        s += <-got or 0
    }
    print(f"{a % 10} {b % 10} {d} {s}")
}

// Nearly no CPU: everything waits, on channels and on the clock.
fn blocked() {
    let gate = chan int()
    let got = chan int(4)
    let done = chan int(1)
    for i in 0..4 {
        spawn waiter(gate.copy(), got.copy())
    }
    spawn napper(400, done.copy())
    let d = <-done or 0
    for i in 0..4 {
        gate <- i
    }
    mut s = 0
    for i in 0..4 {
        s += <-got or 0
    }
    print(f"{d} {s}")
}

fn by_value(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    unsafe {
        let x = *ffi.as_ptr[ffi.c_int](a)
        let y = *ffi.as_ptr[ffi.c_int](b)
        if x < y { return ffi.c_int(-1) }
        if x > y { return ffi.c_int(1) }
        return ffi.c_int(0)
    }
}

extern "c" fn qsort(base: *ffi.c_void, n: size, width: size, cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)

// The time is libc's: qsort, and the comparisons it calls back for.
fn sort_rounds(rounds: int) -> int {
    mut xs = List[ffi.c_int]()
    for i in 0..4096 {
        xs.push(ffi.c_int(0))
    }
    mut seed = 12345
    mut sum = 0
    for r in 0..rounds {
        for i in 0..4096 {
            seed = (seed * 1103515245 + 12345) % 2147483648
            xs[size(i)] = ffi.c_int(seed % 100000)
        }
        unsafe {
            qsort(ffi.as_void[ffi.c_int](&xs[0]), 4096, 4, by_value)
        }
        sum += int(xs[0])
    }
    return sum
}

struct Node {
    id: int
    payload: string
}

// The dominant allocation site of what stays in use.
fn keep(n: int) -> List[ref Node] {
    mut out = List[ref Node]()
    for i in 0..n {
        out.push(ref Node{ id: i, payload: strings.repeat("x", 1000) })
    }
    return out
}

// Allocates more than keep, and keeps none of it.
fn churn(n: int) -> int {
    mut total = 0
    for i in 0..n {
        let s = strings.repeat("y", 2000)
        total += int(s.len())
    }
    return total
}

fn heap(path: string) {
    let kept = keep(4000)
    let t = churn(4000)
    match runtime.write_heap_profile(path) {
        Ok(_)  => print(f"written {kept.len()} {t}")
        Err(e) => print("heap profiling is off")
    }
}

fn left(mine: own chan int, theirs: own chan int, wg: own sync.WaitGroup) {
    let v = <-theirs or 0
    mine <- v
    wg.done()
}

fn right(mine: own chan int, theirs: own chan int, wg: own sync.WaitGroup) {
    let v = <-theirs or 0
    mine <- v
    wg.done()
}

fn sleeper() {
    time.sleep(time.seconds(3600))
}

fn locker(m: own sync.Mutex[int]) {
    m.lock(fn(v) { v += 1 })
}

// left and right each wait for the other to send first; main waits for
// both; a third task sleeps and a fourth wants a mutex main holds.
fn deadlock(dump: bool) {
    let a = chan int()
    let b = chan int()
    let wg = sync.wait_group()
    let m = sync.mutex(0)
    wg.add(2)
    spawn left(a.copy(), b.copy(), wg.copy())
    spawn right(b.copy(), a.copy(), wg.copy())
    spawn sleeper()
    m.lock(fn(v) {
        spawn locker(m.copy())
        if dump {
            time.sleep(time.milliseconds(100))
            runtime.dump_tasks()
            os.exit(0)
        }
        eprint("waiting")
        wg.wait()
    })
}

fn after(n: int) -> int {
    mut x = 3
    for i in 0..n {
        x = (x * 22695477 + 1 + i) % 2147483648
    }
    return x
}

// A profile of a window of the run: spin is inside it, after is not.
fn window(path: string, rounds: int) {
    match runtime.start_cpu_profile(path) {
        Ok(_)  => { }
        Err(e) => {
            print("cannot start")
            return
        }
    }
    let again = match runtime.start_cpu_profile(path) {
        Ok(_)  => "second start accepted"
        Err(e) => "second start refused"
    }
    let a = work(rounds)
    match runtime.stop_cpu_profile() {
        Ok(_)  => { }
        Err(e) => print("cannot stop")
    }
    let b = after(rounds * 2000000)
    print(f"{again} {a >= 0} {b >= 0}")
}

fn main() {
    let args = os.args()
    let mode = args.get(1) or ""
    let n = strings.parse_int(args.get(2) or "") or 100
    if mode == "hot" {
        print(f"{work(n) >= 0}")
    } else if mode == "tasks" {
        tasks(n)
    } else if mode == "blocked" {
        blocked()
    } else if mode == "foreign" {
        print(f"{sort_rounds(n) >= 0}")
    } else if mode == "heap" {
        heap(args.get(2) or "")
    } else if mode == "deadlock" {
        deadlock(args.len() > 2)
    } else if mode == "window" {
        window(args.get(3) or "", n)
    } else {
        eprint("usage: prof hot N | tasks N | blocked | foreign N | heap FILE | deadlock [dump] | window N FILE")
        os.exit(2)
    }
}
