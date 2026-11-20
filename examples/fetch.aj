// fetch: check a list of URLs over HTTP, several at a time, and print
// a table of what each one answered.
//
//   fetch [-j N] [-timeout D] [-tries N] [-backoff D] URL...
//                    GET every URL, at most N in flight; exit 1 when
//                    one of them did not answer with a 2xx or a 3xx
//   fetch selftest   check an in-process server whose routes are fast,
//                    slow, flaky and missing
//
// Every URL gets a task; a channel with N slots bounds how many are
// fetching at once. Each attempt runs under a context with a timeout.
// A timeout, a connection error or a 5xx is tried again after a
// backoff that doubles, up to -tries attempts; a 4xx or a URL that
// cannot be fetched at all is final. The table is sorted by URL, so
// it does not depend on which task finished first.
import "context"
import "flag"
import "http"
import "net"
import "os"
import "strings"
import "sync"
import "time"

enum Verdict {
    Status(code: int)
    TimedOut
    Failed(why: string)   // worth another try
    Invalid(why: string)  // not worth one
}

fn (v: Verdict) retryable() -> bool {
    return match v {
        Status(code) => code >= 500
        TimedOut     => true
        Failed(_)    => true
        Invalid(_)   => false
    }
}

fn (v: Verdict) ok() -> bool {
    return match v {
        Status(code) => code >= 200 && code < 400
        _            => false
    }
}

fn (v: Verdict) format() -> string {
    return match v {
        Status(code) => f"{code} {http.reason(code)}"
        TimedOut     => "timeout"
        Failed(why)  => f"error: {why}"
        Invalid(why) => f"invalid: {why}"
    }
}

struct Row {
    url: string
    verdict: Verdict
    tries: int
}

struct Options {
    jobs: int
    timeout: time.Duration
    tries: int
    backoff: time.Duration
}

// Gauge counts the fetches in flight and remembers the most there were.
struct Gauge {
    now: sync.AtomicInt
    peak: sync.AtomicInt
}

fn (g: Gauge) enter() {
    let n = g.now.add(1)
    loop {
        let p = g.peak.load()
        if n <= p || g.peak.compare_swap(p, n) { break }
    }
}

fn (g: Gauge) leave() {
    g.now.add(-1)
}

// attempt is one GET under its own deadline.
fn attempt(url: string, timeout: time.Duration) -> Verdict {
    let ctx = context.with_timeout(context.background(), timeout)
    defer ctx.cancel()
    return match http.get_ctx(ctx, url) {
        Ok(resp) => Verdict.Status(code: resp.status)
        Err(e)   => match e {
            Io(err) => if http.is_cancelled(e) { Verdict.TimedOut } else { Verdict.Failed(why: err.message()) }
            _       => Verdict.Invalid(why: e.message())
        }
    }
}

// check fetches one URL, trying again after a doubling backoff while
// the verdict is one that may change.
fn check(url: string, opts: Options) -> Row {
    var wait = opts.backoff
    var tries = 1
    loop {
        let verdict = attempt(url, opts.timeout)
        if !verdict.retryable() || tries >= opts.tries { return Row{ url: url.copy(), verdict: verdict, tries: tries } }
        time.sleep(wait)
        wait = wait * 2
        tries += 1
    }
}

// checker waits for a slot, checks, and gives the slot back.
fn checker(url: own string, opts: own Options, slots: own chan (), gauge: own Gauge, rows: own chan Row) {
    slots <- ()
    gauge.enter()
    let row = check(url, opts)
    gauge.leave()
    discard <-slots
    rows <- row
}

// check_all checks every URL with at most opts.jobs in flight and
// returns the rows sorted by URL, with the most that were in flight.
fn check_all(urls: List[string], opts: Options) -> (List[Row], int) {
    let slots = chan ()(size(opts.jobs))
    let rows = chan Row(urls.len())
    let gauge = Gauge{ now: sync.atomic(0), peak: sync.atomic(0) }
    for u in urls { spawn checker(u.copy(), opts.copy(), slots.copy(), gauge.copy(), rows.copy()) }
    var out = List[Row]()
    for _ in 0..urls.len() {
        let row = <-rows or break
        out.push(row)
    }
    out.sort(fn(a, b) => a.url < b.url)
    return (out, gauge.peak.load())
}

// table renders the rows in columns as wide as their widest cell.
fn table(rows: List[Row]) -> List[string] {
    var w_url: size = 3
    var w_result: size = 6
    for r in rows {
        if r.url.len() > w_url { w_url = r.url.len() }
        let result = r.verdict.format()
        if result.len() > w_result { w_result = result.len() }
    }
    var out = List[string]()
    out.push(f"{strings.pad_right("URL", w_url, " ")}  {strings.pad_right("RESULT", w_result, " ")}  TRIES")
    var good = 0
    for r in rows {
        if r.verdict.ok() { good += 1 }
        out.push(f"{strings.pad_right(r.url, w_url, " ")}  {strings.pad_right(r.verdict.format(), w_result, " ")}  {r.tries}")
    }
    out.push(f"{good} of {rows.len()} ok")
    return out
}

fn all_ok(rows: List[Row]) -> bool {
    for r in rows {
        if !r.verdict.ok() { return false }
    }
    return true
}

// ---- the server the selftest checks

struct Site : http.Handler {
    flaky: sync.AtomicInt
}

fn (s: Site) handle(req: http.Request) -> http.Response {
    let p = req.path()
    if strings.starts_with(p, "/fast/") {
        time.sleep(5 * time.millisecond)
        return http.response(200, p[6..])
    }
    if p == "/slow" {
        time.sleep(400 * time.millisecond)
        return http.response(200, "too late")
    }
    if p == "/flaky" {
        if s.flaky.add(1) <= 2 { return http.response(503, "not yet") }
        return http.response(200, "at last")
    }
    return http.response(404, "not found")
}

fn selftest() -> Result[(), Error] {
    let ctx = context.with_cancel(context.background())
    let site = Site{ flaky: sync.atomic(0) }
    let l = net.listen("127.0.0.1:0")?
    let base = "http://" + l.addr()
    spawn http.serve_ctx(l, site.copy(), ctx.copy())

    var urls = List[string]()
    for path in ["/slow", "/fast/c", "/missing", "/flaky", "/fast/a", "/fast/b", "/fast/d"] { urls.push(base + path) }
    urls.push("ftp://files.invalid/readme")
    urls.push("http://")
    let opts = Options{ jobs: 3, timeout: 80 * time.millisecond, tries: 3, backoff: 10 * time.millisecond }
    let (rows, peak) = check_all(urls, opts)
    // The port differs from run to run; the table is printed without it.
    var shown = List[Row]()
    for r in rows { shown.push(Row{ url: strings.replace(r.url, base, "http://site"), verdict: r.verdict.copy(), tries: r.tries }) }
    for line in table(shown) { print(line) }
    print(f"all ok: {all_ok(rows)}")
    print(f"3 at a time: never more than 3 in flight: {peak >= 1 && peak <= 3}, /flaky was asked {site.flaky.load()} times")

    // One at a time must find the same, and never overlap.
    site.flaky.store(0)
    let (again, alone) = check_all(urls, Options{ jobs: 1, timeout: opts.timeout, tries: opts.tries, backoff: opts.backoff })
    var same = again.len() == rows.len()
    for i in 0..again.len() {
        let a = again.get(i) or break
        let b = rows.get(i) or break
        let verdicts_agree = a.verdict.format() == b.verdict.format()
        if a.url != b.url || a.tries != b.tries || !verdicts_agree { same = false }
    }
    print(f"1 at a time: the same table: {same}, most in flight: {alone}")

    // Two tries are not enough for /flaky, and nothing is retried when one is all there is.
    site.flaky.store(0)
    var one = List[string]()
    one.push(base + "/flaky")
    let (short, _) = check_all(one, Options{ jobs: 1, timeout: opts.timeout, tries: 2, backoff: opts.backoff })
    for r in short { print(f"/flaky with 2 tries: {r.verdict.format()} after {r.tries}") }
    ctx.cancel()
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" { return selftest() }
    var flags = flag.set("fetch", "check URLs over HTTP, several at a time")
    flags.int("jobs", "j", 4, "how many fetches may be in flight")
    flags.duration("timeout", "t", time.seconds(5), "how long one attempt may take")
    flags.int("tries", "", 3, "attempts per URL")
    flags.duration("backoff", "", 200 * time.millisecond, "wait before the second attempt; doubles after")
    flags.parse_or_exit(args)
    let opts = Options{ jobs: flags.get_int("jobs"), timeout: flags.get_duration("timeout"), tries: flags.get_int("tries"), backoff: flags.get_duration("backoff") }
    if opts.jobs < 1 || opts.tries < 1 || flags.rest().len() == 0 {
        eprint(flags.usage())
        os.exit(2)
    }
    let (rows, _) = check_all(flags.rest(), opts)
    for line in table(rows) { print(line) }
    if !all_ok(rows) { os.exit(1) }
    return Ok(())
}
