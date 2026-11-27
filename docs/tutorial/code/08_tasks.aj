import "context"
import "sync"
import "time"

struct Job {
    id: int
    n: int
}

fn fib(n: int) -> int {
    if n < 2 { return n }
    return fib(n - 1) + fib(n - 2)
}

// A worker receives jobs until the channel is closed.
fn worker(jobs: own chan Job, results: own chan (int, int), wg: own sync.WaitGroup) {
    for job in jobs {
        results <- (job.id, fib(job.n))
    }
    wg.done()
}

// A ticker that stops when its context is done.
fn heartbeat(ctx: own context.Context, beats: own chan int) {
    mut n = 0
    loop {
        select {
            case <-ctx.done():
                close(beats)
                return
            case <-time.after(time.milliseconds(10)):
                n += 1
                beats <- n
        }
    }
}

fn main() {
    let jobs = chan Job(8)  // buffered
    let results = chan (int, int)(8)
    let wg = sync.wait_group()
    for _ in 0..3 {
        wg.add(1)
        spawn worker(jobs.copy(), results.copy(), wg.copy())
    }
    for id in 0..8 {
        jobs <- Job{ id: id, n: 20 + id }
    }
    close(jobs)
    wg.wait()
    close(results)

    mut answers: [8]int = [8]int{}
    for r in results {
        let (id, value) = r
        answers[size(id)] = value
    }
    for id in 0..8 { print(f"fib({20 + id}) = {answers[size(id)]}") }

    // Cancellation: the task selects on ctx.done().
    let ctx = context.with_timeout(context.background(), time.seconds(5))
    let beats = chan int()
    spawn heartbeat(ctx.copy(), beats.copy())
    mut seen = 0
    while let Some(n) = <-beats {
        seen = n
        if n == 3 { ctx.cancel() }
    }
    print(f"stopped after beat {seen}: {ctx.is_done()}")
}
