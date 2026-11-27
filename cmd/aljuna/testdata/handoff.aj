// A task wakes another and then computes for a long time without
// parking. With a second worker free, the woken task runs at once, not
// when the first one is done: by a channel send, by a spawn, and by a
// WaitGroup that reaches zero.
//
//   handoff          prints how late each woken task ran, in milliseconds
//   handoff stress [N]   8 chains of N (125000) hand-offs, each followed by
//                        some computing
import "os"
import "strings"
import "sync"
import "time"

fn spin(d: time.Duration) -> u64 {
    let from = time.now()
    mut x: u64 = 1
    while time.since(from).nanos() < d.nanos() {
        for k in 0..size(1000) { x = u64.wrapping_add(u64.wrapping_mul(x, 6364136223846793005), u64(k)) }
    }
    return x
}

fn receiver(c: own chan int, late: own chan int) {
    let sent = <-c or 0
    late <- time.now() - sent
}

fn starter(sent: int, late: own chan int) { late <- time.now() - sent }

fn waiter(done: own sync.WaitGroup, at: own sync.AtomicInt, late: own chan int) {
    done.wait()
    late <- time.now() - at.load()
}

fn by_send() -> int {
    let c = chan int()
    let late = chan int(1)
    spawn receiver(c.copy(), late.copy())
    time.sleep(time.milliseconds(5))
    c <- time.now()
    discard spin(time.milliseconds(300))
    return time.millis(<-late or 0)
}

fn by_spawn() -> int {
    let late = chan int(1)
    spawn starter(time.now(), late.copy())
    discard spin(time.milliseconds(300))
    return time.millis(<-late or 0)
}

fn by_wait_group() -> int {
    let done = sync.wait_group()
    let at = sync.atomic(0)
    let late = chan int(1)
    done.add(1)
    spawn waiter(done.copy(), at.copy(), late.copy())
    time.sleep(time.milliseconds(5))
    at.store(time.now())
    done.done()
    discard spin(time.milliseconds(300))
    return time.millis(<-late or 0)
}

fn echo(in_: own chan int, out: own chan int) {
    for v in in_ {
        // Now and then for longer than a next slot keeps its task.
        mut x = u64(v)
        let work = if v % 97 == 0 { size(30000) } else { size(50) }
        for k in 0..work { x = u64.wrapping_add(u64.wrapping_mul(x, 6364136223846793005), u64(k)) }
        // The loop is kept by what it could decide; it never does.
        out <- if x == 1 { 0 } else { v }
    }
    close(out)
}

fn source(a: own chan int, rounds: int) {
    for i in 0..rounds {
        a <- i
        mut x = u64(i)
        let work = if i % 64 == 0 { size(30000) } else { size(30) }
        for k in 0..work { x = u64.wrapping_add(u64.wrapping_mul(x, 6364136223846793005), u64(k)) }
        if x == 1 { a <- 0 }
    }
    close(a)
}

fn sink(c: own chan int, total: own sync.AtomicInt, done: own sync.WaitGroup) {
    mut sum = 0
    for v in c { sum += v }
    discard total.add(sum)
    done.done()
}

// Chains of tasks pass every value down and compute after each send: a
// wake-up that is lost leaves the program hanging.
fn stress(rounds: int) {
    let chains = 8
    let done = sync.wait_group()
    let total = sync.atomic(0)
    done.add(chains)
    for _ in 0..chains {
        let a = chan int()
        let b = chan int(4)
        let c = chan int()
        spawn echo(a.copy(), b.copy())
        spawn echo(b.copy(), c.copy())
        spawn source(a.copy(), rounds)
        spawn sink(c.copy(), total.copy(), done.copy())
    }
    done.wait()
    print(f"sum {total.load()}")
}

fn main() {
    if os.args().len() > 1 {
        stress(strings.parse_int(os.args().get(2) or "") or 125000)
        return
    }
    print(f"send {by_send()} spawn {by_spawn()} wait_group {by_wait_group()}")
}
