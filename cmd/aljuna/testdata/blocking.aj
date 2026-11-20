// Calls that block, and what the other tasks do meanwhile: a worker
// held by a foreign call, or by a system call of the runtime's own, is
// given another thread when there is work for it.
//
//   blocking timer       a task due in 50 ms, while main sleeps 1 s in C
//   blocking many N      N tasks sleep 100 ms in C each, at once
//   blocking exit        main returns while a task sleeps in C for a minute
//   blocking callback    qsort calls back a million times; a ticker ticks
//   blocking fsync       a task writes and syncs a file for 300 ms; a
//                        ticker ticks
//   blocking calls N     N short foreign calls, timed
import "ffi"
import "os"
import "strings"
import "sync"
import "time"

extern "c" fn usleep(us: ffi.c_uint) -> ffi.c_int
extern "c" fn sleep(seconds: u32) -> u32
extern "c" fn abs(x: ffi.c_int) -> ffi.c_int
extern "c" fn qsort(base: *ffi.c_void, n: size, width: size, cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)

fn due(at: int, late: own chan int) {
    time.sleep(time.milliseconds(50))
    late <- time.millis(time.now() - at)
}

fn timer() {
    let late = chan int(1)
    let from = time.now()
    spawn due(from, late.copy())
    unsafe { discard usleep(ffi.c_uint(1000000)) }
    print(f"woke after {<-late or -1} ms, call returned after {time.since(from).millis()} ms")
}

fn nap(done: own sync.WaitGroup) {
    unsafe { discard usleep(ffi.c_uint(100000)) }
    done.done()
}

// The number of threads the process has, from the system: Linux only.
fn threads() -> int {
    let status = os.read_file("/proc/self/status") or return 0
    for line in strings.split(status, "\n") {
        if strings.starts_with(line, "Threads:") { return strings.parse_int(strings.trim_space(line[8..])) or 0 }
    }
    return 0
}

fn many(n: int) {
    let done = sync.wait_group()
    let from = time.now()
    done.add(n)
    for _ in 0..n { spawn nap(done.copy()) }
    done.wait()
    print(f"{n} calls took {time.since(from).millis()} ms on {threads()} threads")
}

fn long_nap() {
    unsafe { discard sleep(60) }
}

var compared = 0
var noted = 0

fn note() { noted += 1 }

// Runs on the thread qsort was called on, with or without a worker's
// queues: it counts, and now and then starts a task.
fn by_value(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    compared += 1
    if compared % 65536 == 0 { spawn note() }
    unsafe {
        let x = *ffi.as_ptr[ffi.c_int](a)
        let y = *ffi.as_ptr[ffi.c_int](b)
        if abs(x - y) == ffi.c_int(0) { return ffi.c_int(0) }
        if x < y { return ffi.c_int(-1) }
        return ffi.c_int(1)
    }
}

fn ticker(stop: own sync.AtomicInt, worst: own chan int) {
    var late = 0
    var ticks = 0
    while stop.load() == 0 {
        let from = time.now()
        time.sleep(time.milliseconds(2))
        let over = time.millis(time.now() - from) - 2
        if over > late { late = over }
        ticks += 1
    }
    worst <- late
    worst <- ticks
}

fn callback() {
    let n = size(2000000)
    let stop = sync.atomic(0)
    let worst = chan int(2)
    spawn ticker(stop.copy(), worst.copy())
    var xs = List[ffi.c_int]()
    var x: u32 = 12345
    for _ in 0..n {
        x = u32.wrapping_add(u32.wrapping_mul(x, 1664525), 1013904223)
        xs.push(ffi.c_int(x >> 8))
    }
    unsafe { qsort(ffi.as_void[ffi.c_int](&xs[0]), n, 4, by_value) }
    var sorted = true
    for i in 1..n {
        if xs[i - 1] > xs[i] { sorted = false }
    }
    stop.store(1)
    let late = <-worst or -1
    let ticks = <-worst or -1
    print(f"sorted {sorted}, {compared / 65536} tasks started and {noted} ran, {ticks} ticks, the latest {late} ms late")
}

fn syncer(path: own string, done: own chan int) {
    let f = os.create(path) or panic("create")
    let from = time.now()
    var rounds = 0
    while time.since(from).millis() < 300 {
        f.write("some bytes to make durable\n") or panic("write")
        f.sync() or panic("sync")
        rounds += 1
    }
    done <- rounds
}

fn fsync() {
    let dir = os.mkdir_temp("", "blocking") or panic("mkdir_temp")
    let stop = sync.atomic(0)
    let worst = chan int(2)
    let done = chan int(1)
    spawn ticker(stop.copy(), worst.copy())
    spawn syncer(f"{dir}/data", done.copy())
    let rounds = <-done or -1
    stop.store(1)
    let late = <-worst or -1
    let ticks = <-worst or -1
    discard os.remove_all(dir)
    print(f"{rounds} syncs in 300 ms, {ticks} ticks, the latest {late} ms late")
}

fn calls(n: int) {
    var sum = ffi.c_int(0)
    let from = time.now()
    unsafe {
        for i in 0..n { sum += abs(ffi.c_int(i & 1) - ffi.c_int(1)) }
    }
    let took = time.since(from)
    print(f"{n} calls, {took.nanos() / n} ns each ({sum})")
}

fn main() {
    let args = os.args()
    let mode = args.get(1) or ""
    let n = strings.parse_int(args.get(2) or "") or 20
    if mode == "timer" {
        timer()
    } else if mode == "many" {
        many(n)
    } else if mode == "exit" {
        spawn long_nap()
        time.sleep(time.milliseconds(20))
        print("main returns")
    } else if mode == "callback" {
        callback()
    } else if mode == "fsync" {
        fsync()
    } else if mode == "calls" {
        calls(n)
    }
}
