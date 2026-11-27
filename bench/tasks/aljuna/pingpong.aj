// Scheduler micro-benchmark: a channel ping-pong between two tasks, a
// storm of short-lived tasks, and a fan-in through a buffered channel.
import "time"

fn pinger(a: own chan int, b: own chan int, n: int) {
    for i in 0..n {
        a <- i
        let _ = <-b or break
    }
}

fn one(out: own chan int) { out <- 1 }

fn main() {
    let rounds = 200000
    let a = chan int()
    let b = chan int()
    spawn pinger(a.copy(), b.copy(), rounds)
    let t0 = time.now()
    for _ in 0..rounds {
        let v = <-a or break
        b <- v
    }
    let pingpong = time.millis(time.now() - t0)

    let n = 100000
    let out = chan int(1024)
    let t1 = time.now()
    for _ in 0..n { spawn one(out.copy()) }
    mut sum = 0
    for _ in 0..n { sum += <-out or 0 }
    let storm = time.millis(time.now() - t1)
    print(f"pingpong {rounds} round trips: {pingpong} ms")
    print(f"spawn storm {n} tasks: {storm} ms (sum {sum})")
}
