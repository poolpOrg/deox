// pipe: a staged pipeline that tests numbers for primality and buckets
// the primes by their last digit.
//
//   pipe [-workers N] [-limit N] [-deadline D] [FILE]
//                   test 1..limit, or the numbers in FILE, one per line
//   pipe selftest   a full run, a cancelled run, a run past its
//                   deadline, and a run in which a worker fails
//
// A generator feeds a bounded channel of lines; N workers parse and
// test them, each writing to a channel of its own; a forwarder per
// worker merges those into one channel; the aggregator counts. Every
// send and receive is a select that also watches a context, so
// cancelling it, or its deadline passing, stops every stage. A worker
// that cannot parse a line reports it and cancels the context, which
// is how one failure ends the whole run. A wait group counts the
// stage tasks; the run waits for it, with a timeout, to learn that
// nothing was left behind.
import "context"
import "flag"
import "os"
import "strings"
import "sync"
import "time"

enum Source {
    Count(limit: int)
    Lines(lines: List[string])
}

struct Tested {
    n: int
    prime: bool
}

// Counters has one count per stage that runs as a task, shared by the
// copies the tasks hold.
struct Counters {
    generated: sync.AtomicInt
    tested: sync.AtomicInt
    merged: sync.AtomicInt
}

enum Ended {
    Complete
    Cancelled
    Deadline
    Failed(why: string)
}

fn (e: Ended) message() -> string {
    return match e {
        Complete    => "complete"
        Cancelled   => "cancelled"
        Deadline    => "deadline exceeded"
        Failed(why) => f"failed: {why}"
    }
}

struct Outcome {
    ended: Ended
    counted: int
    primes: int
    by_digit: [10]int
    generated: int
    tested: int
    merged: int
    drained: bool
}

struct Options {
    workers: int
    stop_after: int       // cancel once this many are counted; 0 for never
    grace: time.Duration  // how long the stages get to stop
}

fn is_prime(n: int) -> bool {
    if n < 2 { return false }
    if n < 4 { return true }
    if n % 2 == 0 || n % 3 == 0 { return false }
    var i = 5
    while i <= n / i {
        if n % i == 0 || n % (i + 2) == 0 { return false }
        i += 6
    }
    return true
}

// emit sends v unless the context is done first.
fn emit[T: shareable](out: chan T, v: own T, ctx: context.Context) -> bool {
    var sent = false
    select {
        case out <- v:
            sent = true
        case <-ctx.done():
            { }
    }
    return sent
}

fn generator(src: own Source, out: own chan string, ctx: own context.Context, c: own Counters, wg: own sync.WaitGroup) {
    match src {
        Count(limit) => {
            for n in 1..=limit {
                if !emit(out, f"{n}", ctx) { break }
                c.generated.add(1)
            }
        }
        Lines(lines) => {
            for line in lines {
                if !emit(out, line.copy(), ctx) { break }
                c.generated.add(1)
            }
        }
    }
    close(out)
    wg.done()
}

// worker tests what the generator sends until the channel is closed or
// the context is done. A line that is not a number ends the run.
fn worker(jobs: own chan string, out: own chan Tested, errs: own chan string, ctx: own context.Context, c: own Counters, wg: own sync.WaitGroup) {
    loop {
        var line = ""
        select {
            case j := <-jobs:
                line = j or break
            case <-ctx.done():
                break
        }
        match strings.parse_int(strings.trim_space(line)) {
            Some(n) => {
                if !emit(out, Tested{ n: n, prime: is_prime(n) }, ctx) { break }
                c.tested.add(1)
            }
            None    => {
                errs <- f"not a number: \"{line}\""
                ctx.cancel()
                break
            }
        }
    }
    close(out)
    wg.done()
}

// forward moves one worker's results into the merged channel.
fn forward(from: own chan Tested, merged: own chan Tested, ctx: own context.Context, c: own Counters, forwarders: own sync.WaitGroup, wg: own sync.WaitGroup) {
    loop {
        select {
            case t := <-from:
                {
                    if !emit(merged, t or break, ctx) { break }
                    c.merged.add(1)
                }
            case <-ctx.done():
                break
        }
    }
    forwarders.done()
    wg.done()
}

// close_after closes the merged channel once every forwarder is done.
fn close_after(forwarders: own sync.WaitGroup, merged: own chan Tested, wg: own sync.WaitGroup) {
    forwarders.wait()
    close(merged)
    wg.done()
}

fn signal_drained(wg: own sync.WaitGroup, drained: own chan ()) {
    wg.wait()
    close(drained)
}

// run builds the pipeline under a child of parent, aggregates in the
// calling task, and returns once every stage has stopped or the grace
// period has passed.
fn run(src: own Source, opts: Options, parent: context.Context) -> Outcome {
    let ctx = context.with_cancel(parent)
    let c = Counters{ generated: sync.atomic(0), tested: sync.atomic(0), merged: sync.atomic(0) }
    let wg = sync.wait_group()
    let forwarders = sync.wait_group()
    let jobs = chan string(16)
    let merged = chan Tested(16)
    let errs = chan string(size(opts.workers))
    wg.add(2 * opts.workers + 2)
    forwarders.add(opts.workers)
    spawn generator(src, jobs.copy(), ctx.copy(), c.copy(), wg.copy())
    for _ in 0..opts.workers {
        let results = chan Tested(4)
        spawn worker(jobs.copy(), results.copy(), errs.copy(), ctx.copy(), c.copy(), wg.copy())
        spawn forward(results, merged.copy(), ctx.copy(), c.copy(), forwarders.copy(), wg.copy())
    }
    spawn close_after(forwarders, merged.copy(), wg.copy())

    var out = Outcome{ ended: Ended.Complete, counted: 0, primes: 0, by_digit: [10]int{}, generated: 0, tested: 0, merged: 0, drained: false }
    loop {
        select {
            case t := <-merged:
                {
                    let r = t or break
                    out.counted += 1
                    if r.prime {
                        out.primes += 1
                        out.by_digit[size(r.n % 10)] += 1
                    }
                    if out.counted == opts.stop_after { ctx.cancel() }
                }
            case <-ctx.done():
                break
        }
    }
    // A worker reports before it cancels, so its message is here by now.
    select {
        case why := <-errs:
            out.ended = Ended.Failed(why: why or "unknown")
        default:
            {
                out.ended = match ctx.err() {
                    Some(e) => match e {
                        Cancelled        => Ended.Cancelled
                        DeadlineExceeded => Ended.Deadline
                    }
                    None    => Ended.Complete
                }
            }
    }
    ctx.cancel()
    let drained = chan ()(1)
    spawn signal_drained(wg, drained.copy())
    select {
        case <-drained:
            out.drained = true
        case <-time.after(opts.grace):
            out.drained = false
    }
    out.generated = c.generated.load()
    out.tested = c.tested.load()
    out.merged = c.merged.load()
    return out
}

fn print_buckets(out: Outcome) {
    for d in 0..out.by_digit.len() {
        if out.by_digit[d] > 0 { print(f"  ending in {d}: {out.by_digit[d]}") }
    }
}

fn selftest() {
    let root = context.background()
    let grace = time.seconds(2)

    let full = run(Source.Count(limit: 20000), Options{ workers: 4, stop_after: 0, grace: grace }, root)
    print(f"full run: {full.ended.message()}, {full.primes} primes in {full.counted}")
    print_buckets(full)
    print(f"  stages: generated {full.generated}, tested {full.tested}, merged {full.merged}, counted {full.counted}; drained: {full.drained}")
    let single = run(Source.Count(limit: 20000), Options{ workers: 1, stop_after: 0, grace: grace }, root)
    print(f"  one worker agrees: {single.primes == full.primes && single.by_digit == full.by_digit}")

    let cut = run(Source.Count(limit: 50000000), Options{ workers: 4, stop_after: 500, grace: grace }, root)
    print(f"cancelled run: {cut.ended.message()}")
    print(f"  stopped early: {cut.counted >= 500 && cut.generated < 50000000}; drained: {cut.drained}")
    print(f"  no stage ran ahead of the one before it: {cut.counted <= cut.merged && cut.merged <= cut.tested && cut.tested <= cut.generated}")

    let timed = context.with_timeout(root, 40 * time.millisecond)
    let late = run(Source.Count(limit: 2000000000), Options{ workers: 4, stop_after: 0, grace: grace }, timed)
    print(f"run past its deadline: {late.ended.message()}")
    print(f"  stopped early: {late.counted < 2000000000}; drained: {late.drained}")

    var lines = List[string]()
    for n in 1..=4000 { lines.push(if n == 2500 { "25oo" } else { f" {n} " }) }
    let bad = run(Source.Lines(lines: lines), Options{ workers: 4, stop_after: 0, grace: grace }, root)
    print(f"run with a bad line: {bad.ended.message()}")
    print(f"  stopped early: {bad.counted < 4000}; drained: {bad.drained}")
    print(f"  the caller's context is untouched: {!root.is_done()}")
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        selftest()
        return Ok(())
    }
    var flags = flag.set("pipe", "primes by last digit, through a pipeline of tasks")
    flags.int("workers", "w", 4, "number of testing tasks")
    flags.int("limit", "n", 100000, "test 1..limit when no file is given")
    flags.duration("deadline", "d", time.seconds(0), "give up after this long; 0 for never")
    flags.parse_or_exit(args)
    let workers = flags.get_int("workers")
    if workers < 1 || flags.rest().len() > 1 {
        eprint(flags.usage())
        os.exit(2)
    }
    let src = match flags.rest().get(0) {
        Some(name) => Source.Lines(lines: os.read_lines(name)?)
        None       => Source.Count(limit: flags.get_int("limit"))
    }
    var ctx = context.background()
    if flags.get_duration("deadline") > time.seconds(0) { ctx = context.with_timeout(ctx, flags.get_duration("deadline")) }
    let out = run(src, Options{ workers: workers, stop_after: 0, grace: time.seconds(2) }, ctx)
    print(f"{out.primes} primes in {out.counted} numbers, {workers} workers")
    print_buckets(out)
    print(f"stages: generated {out.generated}, tested {out.tested}, merged {out.merged}, counted {out.counted}")
    match out.ended {
        Complete => { }
        _        => {
            eprint(f"pipe: stopped early: {out.ended.message()}")
            os.exit(1)
        }
    }
    if !out.drained {
        eprint("pipe: a stage did not stop")
        os.exit(1)
    }
    return Ok(())
}
