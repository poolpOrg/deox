# 14. A complete tool

`urlcheck` reads a list of URLs from a file, fetches them several at a
time, and writes a JSON report. It is about two hundred lines and uses
what the earlier chapters covered: an enum for the outcomes, `Result`
and `?`, tasks and channels, and four standard packages: `os` for the
files, `flag` for the command line, `http` for the requests and `json`
for the report.

The whole file is [`code/14_urlcheck.dx`](code/14_urlcheck.dx). The
pieces, in the order you would write them:

## The data

```dx part=code/14_urlcheck.dx
/// What one URL answered.
enum Outcome {
    Status(code: int)
    TimedOut
    Failed(why: string)
}

struct Check {
    url: string
    outcome: Outcome
    millis: int
}
```

Three ways a check can end, and they are not the same kind of thing, so
they are an enum and not a status code with magic values.

## Reading the list

```dx part=code/14_urlcheck.dx
/// The URLs of a list file: one per line, blank lines and # comments skipped.
fn read_list(path: string) -> Result[List[string], Error] {
    let text = os.read_file(path).wrap("reading the list of URLs")?
    let mut urls = [string][]
    for line in strings.lines(text) {
        let url = strings.trim_space(line)
        if url.len() == 0 || strings.starts_with(url, "#") { continue }
        urls.push(url)
    }
    return Ok(urls)
}
```

`os.read_file` returns a `Result[string, io.Error]`, whose message
already names the call and the path, `read urls.txt: not found`.
`.wrap(...)` turns the error into the boxed `Error` with a sentence of
context, what the read was for, and `?` returns it. Run against a file
that is not there, the program prints `error: reading the list of
URLs: read urls.txt: not found` and exits with status 1, with no more
code than this.

## One check

```dx part=code/14_urlcheck.dx
fn check(url: string, timeout: time.Duration) -> Check {
    let start = time.now()
    let mut client = http.client()
    client.timeout = timeout
    let outcome = match client.get(url) {
        Ok(resp) => Outcome.Status(code: resp.status)
        Err(e)   => if http.is_timeout(e) { Outcome.TimedOut } else { Outcome.Failed(why: e.message()) }
    }
    return Check{ url: url, outcome: outcome, millis: time.since(start).millis() }
}
```

`http.client()` returns a client with the defaults; its fields are
changed before use. A failure is not propagated here: it is a result of
the check, so it becomes an `Outcome`.

## Many at once

```dx part=code/14_urlcheck.dx
/// Checks every URL, at most jobs at once, and returns them in the order given.
fn check_all(urls: List[string], jobs: int, timeout: time.Duration) -> List[Check] {
    let slots = chan ()(jobs as int)
    let results = chan (int, Check)(urls.len())
    let mut checks = [Check][]
    for i in 0..urls.len() {
        checks.push(Check{ url: urls[i], outcome: TimedOut, millis: 0 })
    }
    with s = task.scope() {
        for i in 0..urls.len() {
            s.start(fn() {
                slots <- ()  // waits while jobs checks are in flight
                results <- (i, check(urls[i], timeout))
                discard <-slots
                return Ok
            })
        }
        for _ in 0..urls.len() {
            let (i, c) = <-results or break
            checks[i] = c
        }
        s.wait() or panic("a check failed")
    }
    return checks
}
```

A task per URL, in a task scope, and a channel with `jobs` slots as
the limit: a task puts a token in before it fetches and takes one out
after, so at most `jobs` are between the two. The tasks end before the
`with` block does, so they borrow the URLs and the two channels from
`check_all` rather than each taking copies. Each result carries its
index, so the report is in the order of the list whichever task
finishes first.

## The report

```dx part=code/14_urlcheck.dx
/// The report as JSON. with_times is off in the self-test, whose output is fixed.
fn report(checks: List[Check], with_times: bool) -> json.Value {
    let mut rows = [json.Value][]
    let mut failed = 0
    for c in checks {
        let mut row = [string, json.Value]{}
        row["url"] = json.Value.String(c.url)
        row["ok"] = json.Value.Bool(c.outcome.ok())
        match c.outcome {
            Status(code) => row["status"] = json.Value.Number(code as float)
            TimedOut     => row["error"] = json.Value.String("timeout")
            Failed(why)  => row["error"] = json.Value.String(why)
        }
        if with_times { row["millis"] = json.Value.Number(c.millis as float) }
        if !c.outcome.ok() { failed += 1 }
        rows.push(json.Value.Object(row))
    }
    let mut top = [string, json.Value]{}
    top["checked"] = json.Value.Number(checks.len() as float)
    top["failed"] = json.Value.Number(failed as float)
    top["results"] = json.Value.Array(rows)
    return json.Value.Object(top)
}
```

A `json.Value` is an enum: `Null`, `Bool`, `Number`, `String`, `Array`,
`Object`. Building one is building the variants, and `encode()` writes
the text with the keys of every object sorted.

## The command line

```dx part=code/14_urlcheck.dx
fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() == 2 && args[1] == "selftest" { return selftest() }

    let mut flags = flag.set("urlcheck", "GET every URL in a list and report as JSON")
    flags.int("jobs", "j", 4, "checks in flight at once")
    flags.duration("timeout", "t", time.seconds(10), "how long one URL may take")
    flags.string("out", "o", "", "write the report to this file, not standard output")
    flags.parse_or_exit(args)
    let rest = flags.rest()
    if rest.len() != 1 || flags.get_int("jobs") < 1 {
        eprintln(flags.usage())
        os.exit(2)
    }

    let urls = read_list(rest[0])?
    let checks = check_all(urls, flags.get_int("jobs"), flags.get_duration("timeout"))
    let text = report(checks, true).encode()
    let out = flags.get_string("out")
    if out.len() == 0 {
        println(text)
    } else {
        os.write_file(out, text + "\n").wrap(f"writing {out}")?
    }
    for c in checks {
        if !c.outcome.ok() { os.exit(1) }
    }
    return Ok
}
```

`flag` declares each flag with its short name, default and help line,
and writes the `--help` text from them:

```sh
deox build -o urlcheck 11_urlcheck.dx
./urlcheck --help
```

```text output=code/14_urlcheck.dx args=--help
usage: urlcheck [flags] [arguments]
GET every URL in a list and report as JSON
flags:
  --jobs, -j int            checks in flight at once (default 4)
  --timeout, -t duration    how long one URL may take (default 10s)
  --out, -o string          write the report to this file, not standard output
  --help, -h                this text

```

A run against one address where nothing listens:

```sh
echo 'http://127.0.0.1:1/' > urls.txt
./urlcheck -j 2 --timeout 2s urls.txt
```

```text
{"checked":1,"failed":1,"results":[{"error":"http: dial 127.0.0.1:1: Connection refused","millis":0,"ok":false,"url":"http://127.0.0.1:1/"}]}
```

## Testing it without the network

A tool that talks to the network needs a way to be tested without one.
`urlcheck selftest` starts an HTTP server in the same process, on a
port the system picks, writes a list of its own URLs to a temporary
directory, runs the same functions as a real run, and reads the JSON
back:

```dx part=code/14_urlcheck.dx
fn route(req: http.Request) -> http.Response {
    return match req.path() {
        "/"      => http.response(200, "home")
        "/moved" => http.redirect(302, "/")
        "/slow"  => {
            time.sleep(time.seconds(1))
            http.response(200, "late")
        }
        _        => http.response(404, "no such page")
    }
}

/// Runs the tool against a server in this process and reads its own report back.
fn selftest() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let base = "http://" + l.addr()
    // The server runs in a task group, which stops it when selftest
    // returns. The task's closure cannot move what it captured out, so
    // the listener is handed over in a slot it is taken from.
    let server = task.group()
    let mut slot = Some(l)
    server.start(fn() {
        if let Some(ln) = slot.take() { discard http.serve(ln, http.fn_handler(route)) }
    })

    let dir = f"{os.temp_dir()}/urlcheck-{os.pid()}"
    os.mkdir_all(dir)?
    onexit discard os.remove_all(dir)
    let list = f"{dir}/urls.txt"
    os.write_file(list, f"# the self-test's list\n{base}/\n{base}/moved\n\n{base}/missing\n{base}/slow\nhttp://127.0.0.1:1/\n")?

    let urls = read_list(list)?
    let checks = check_all(urls, 2, time.milliseconds(300))
    let out = f"{dir}/report.json"
    os.write_file(out, report(checks, false).encode())?

    // Read the report back as any other program would.
    let v = json.parse(os.read_file(out)?)?
    let results = v.get("results") or return Err(ReportError.Missing(field: "results"))
    for i in 0..results.len() {
        let row = results.at(i) or break
        let url = strings.replace((row.get("url") or break).as_string() or "", base, "http://site")
        let verdict = match row.get("status") {
            Some(s) => f"{(s.as_number() or 0.0) as int}"
            None    => (row.get("error") or break).as_string() or ""
        }
        println(f"{url}: {verdict}")
    }
    let failed = ((v.get("failed") or return Err(ReportError.Missing(field: "failed"))).as_number() or 0.0) as int
    println(f"{results.len()} checked, {failed} failed")
    return Ok
}
```

```text output=code/14_urlcheck.dx args=selftest
http://site/: 200
http://site/moved: 200
http://site/missing: 404
http://site/slow: timeout
http://127.0.0.1:1/: http: dial 127.0.0.1:1: Connection refused
5 checked, 3 failed
```

The server is a function from request to response, served by a task
per connection; it runs in a task group, so that it stops when
`selftest` returns. `onexit` removes the temporary directory however the
function ends. Three different error types meet in `selftest`
(`io.Error` from the files, `json.Error` from the parser, the program's
own `ReportError`), and the one `Result[(), Error]` takes them all,
because each has a `message()`.

The programs under [`examples/`](../../examples) are written the same
way and each has a `selftest`; `fetch.dx` there is this tool grown up,
with retries and backoff.

## Where to go next

Read [SYNTAX.md](../../SYNTAX.md) once from top to bottom; after this
tutorial it takes twenty minutes and fills the gaps. Browse the
standard library with `deox doc PACKAGE`. Set up your
[editor](../../editors/README.md). And when the compiler says something
you do not understand, read the message again: it is written to tell
you what to change.
