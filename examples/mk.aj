// mk: a task runner. A project is a mk.json naming tasks, each a shell
// command with the tasks it depends on and the files it reads:
//
//   {"tasks": {
//     "gen":    {"cmd": "echo data > gen.txt"},
//     "count":  {"cmd": "wc -c < gen.txt > count.txt", "deps": ["gen"], "inputs": ["gen.txt"]}
//   }}
//
// Tasks run as soon as their dependencies have, independent ones at
// the same time, each a task of the runtime waiting on its child
// process. A task with inputs is skipped when none has changed since
// it last succeeded; the hashes live in .mk-cache.json next to the
// project. A failed task blocks what depends on it. Ctrl-C kills the
// running children and reports what was interrupted.
//
//   mk [TASK...]   run the named tasks and what they need, or every task
//   mk selftest    build a throwaway project in a temporary directory
//                  and run it three times, the last one interrupted
import "hash"
import "io"
import "json"
import "os"
import "path"
import "process"
import "strings"
import "sync"
import "time"

enum MkError {
    Config(msg: string)
    Io(io.Error)
    Json(json.Error)
}

fn (e: MkError) message() -> string {
    return match e {
        Config(msg) => f"mk: {msg}"
        Io(e)       => f"mk: {e.message()}"
        Json(e)     => f"mk: mk.json: {e.message()}"
    }
}

struct Task {
    name: string
    cmd: string
    deps: List[string]
    inputs: List[string]
}

// strings_of reads an array of strings under key, or nothing.
fn strings_of(v: json.Value, key: string) -> Result[List[string], MkError] {
    var out = List[string]()
    match v.get(key) {
        Some(arr) => {
            for i in 0..arr.len() {
                match arr.at(i) {
                    Some(x) => {
                        let s = x.as_string() or return Err(MkError.Config(msg: f"{key} must hold strings"))
                        out.push(s)
                    }
                    None    => { }
                }
            }
        }
        None      => { }
    }
    return Ok(out)
}

fn load(dir: string) -> Result[List[Task], MkError] {
    let text = os.read_file(path.join(dir, "mk.json"))?
    let cfg = json.parse(text)?
    var tasks = List[Task]()
    match cfg.get("tasks") {
        Some(t) => {
            match t {
                Object(m) => {
                    var names = m.keys()
                    names.sort(fn(a, b) => a < b)
                    for name in names {
                        match m.get(name) {
                            Some(spec) => {
                                let cmd = match spec.get("cmd") {
                                    Some(c) => c.as_string() or return Err(MkError.Config(msg: f"task {name}: cmd must be a string"))
                                    None    => return Err(MkError.Config(msg: f"task {name} has no cmd"))
                                }
                                tasks.push(Task{ name: name.copy(), cmd: cmd, deps: strings_of(spec, "deps")?, inputs: strings_of(spec, "inputs")? })
                            }
                            None       => { }
                        }
                    }
                }
                _         => return Err(MkError.Config(msg: "tasks must be an object"))
            }
        }
        None    => return Err(MkError.Config(msg: "no tasks"))
    }
    for t in tasks {
        for d in t.deps {
            var found = false
            for u in tasks { if u.name == d { found = true } }
            if !found { return Err(MkError.Config(msg: f"task {t.name} depends on {d}, which is not defined")) }
        }
    }
    return Ok(tasks)
}

// ---------------------------------------------------------------------
// The cache: task name to the hash of its inputs when it last succeeded.

fn load_cache(dir: string) -> Map[string, string] {
    var cache = Map[string, string]()
    let text = os.read_file(path.join(dir, ".mk-cache.json")) or return Map[string, string]()
    let v = json.parse(text) or return Map[string, string]()
    match v {
        Object(m) => {
            for k in m.keys() {
                match m.get(k) {
                    Some(x) => { if let Some(s) = x.as_string() { cache.insert(k.copy(), s) } }
                    None    => { }
                }
            }
        }
        _         => { }
    }
    return cache
}

fn save_cache(dir: string, cache: Map[string, string]) -> Result[(), MkError] {
    var members = Map[string, json.Value]()
    for k in cache.keys() {
        members.insert(k.copy(), json.Value.String((cache.get(k) or "").copy()))
    }
    os.write_file(path.join(dir, ".mk-cache.json"), json.Value.Object(members).encode())?
    return Ok(())
}

// input_hash hashes the contents of every input, or None when one is
// missing or the task has none.
fn input_hash(dir: string, t: Task) -> Option[string] {
    if t.inputs.len() == 0 { return None }
    var sb = strbuf()
    for name in t.inputs {
        let data = os.read_file(path.join(dir, name)) or return None
        sb.push(f"{hash.fnv64(data):016x}\n")
    }
    return Some(f"{hash.fnv64(sb.into_string()):016x}")
}

// ---------------------------------------------------------------------
// Running

enum Outcome {
    Ran(took: time.Duration)
    UpToDate
    Failed(status: int, stderr: string)
    Killed
    Blocked(by: string)
}

struct Report {
    name: string
    outcome: Outcome
}

struct Shared {
    cache: Map[string, string]
    pids: List[int]
    cancelled: bool
}

fn run_task(dir: own string, t: own Task, shared: own sync.Mutex[Shared], done: own chan Report) {
    let fresh = input_hash(dir, t)
    if let Some(h) = fresh {
        let same = shared.get(fn(s) => (s.cache.get(t.name) or "") == h)
        if same {
            done <- Report{ name: t.name.copy(), outcome: Outcome.UpToDate }
            return
        }
    }
    let start = time.now()
    var args = List[string]()
    args.push("-c")
    args.push(t.cmd.copy())
    var command = process.command("sh", args)
    command.dir = dir.copy()
    var child = match command.start() {
        Ok(c)  => c
        Err(e) => {
            done <- Report{ name: t.name.copy(), outcome: Outcome.Failed(status: -1, stderr: e.message()) }
            return
        }
    }
    let pid = child.pid()
    shared.lock(fn(s) { s.pids.push(pid) })
    let stdin = child.stdin()
    stdin.close()
    var out = io.buffered(child.stdout())
    let errs = chan string(1)
    spawn drain(child.stderr(), errs.copy())
    while let Some(line) = out.read_line() or None {
        print(f"  {t.name} | {line}")
    }
    let stderr = <-errs or ""
    let status = child.wait() or -1
    shared.lock(fn(s) {
        var i: size = 0
        while i < s.pids.len() {
            if (s.pids.get(i) or 0) == pid { discard s.pids.remove(i) } else { i += 1 }
        }
    })
    let took = time.since(start)
    if status == 0 {
        if let Some(h) = fresh { shared.lock(fn(s) { s.cache.insert(t.name.copy(), h.copy()) }) }
        done <- Report{ name: t.name.copy(), outcome: Outcome.Ran(took: took) }
    } else if shared.get(fn(s) => s.cancelled) {
        done <- Report{ name: t.name.copy(), outcome: Outcome.Killed }
    } else {
        done <- Report{ name: t.name.copy(), outcome: Outcome.Failed(status: status, stderr: strings.trim_space(stderr)) }
    }
}

fn drain(f: own os.File, out: own chan string) {
    var src = f
    out <- (io.read_all(&src) or "")
}

// watch_interrupt turns Ctrl-C into a cancellation: the children are
// killed and no new task starts.
fn watch_interrupt(signals: own chan os.Signal, shared: own sync.Mutex[Shared]) {
    let _ = <-signals
    shared.lock(fn(s) {
        s.cancelled = true
        for pid in s.pids { discard os.kill(pid, os.Signal.Terminate) }
    })
}

// wanted is the closure of the requested tasks over their dependencies.
fn wanted(tasks: List[Task], names: List[string]) -> Result[Set[string], MkError] {
    var want = Set[string]()
    var queue = Deque[string]()
    for n in names { queue.push_back(n.copy()) }
    while let Some(n) = queue.pop_front() {
        if want.contains(n) { continue }
        var found = false
        for t in tasks {
            if t.name == n {
                found = true
                for d in t.deps { queue.push_back(d.copy()) }
            }
        }
        if !found { return Err(MkError.Config(msg: f"no task named {n}")) }
        want.insert(n)
    }
    return Ok(want)
}

/// Runs the wanted tasks in dependency order and returns one report
/// per task, sorted by name.
fn run(dir: string, tasks: List[Task], want: Set[string], shared: sync.Mutex[Shared]) -> List[Report] {
    let done = chan Report(tasks.len())
    var finished = Map[string, bool]()  // true: succeeded or up to date
    var running = Set[string]()
    var reports = List[Report]()
    var left = want.len()
    while left > 0 {
        // Start everything whose dependencies have succeeded.
        for t in tasks {
            if !want.contains(t.name) || finished.contains(t.name) || running.contains(t.name) { continue }
            var ready = true
            var blocker = ""
            for d in t.deps {
                match finished.get(d) {
                    Some(ok) => { if !ok { blocker = d.copy() } }
                    None     => { ready = false }
                }
            }
            if blocker.len() > 0 {
                finished.insert(t.name.copy(), false)
                reports.push(Report{ name: t.name.copy(), outcome: Outcome.Blocked(by: blocker) })
                left -= 1
                continue
            }
            if !ready { continue }
            if shared.get(fn(s) => s.cancelled) {
                finished.insert(t.name.copy(), false)
                reports.push(Report{ name: t.name.copy(), outcome: Outcome.Killed })
                left -= 1
                continue
            }
            running.insert(t.name.copy())
            spawn run_task(dir.copy(), Task{ name: t.name.copy(), cmd: t.cmd.copy(), deps: t.deps.copy(), inputs: t.inputs.copy() }, shared.copy(), done.copy())
        }
        if running.len() == 0 {
            // Nothing running and nothing startable: a dependency cycle.
            for t in tasks {
                if want.contains(t.name) && !finished.contains(t.name) {
                    finished.insert(t.name.copy(), false)
                    reports.push(Report{ name: t.name.copy(), outcome: Outcome.Blocked(by: "a cycle") })
                    left -= 1
                }
            }
            continue
        }
        let r = <-done or break
        discard running.remove(r.name)
        let ok = match r.outcome {
            Ran(_)   => true
            UpToDate => true
            _        => false
        }
        finished.insert(r.name.copy(), ok)
        reports.push(r)
        left -= 1
    }
    reports.sort(fn(a, b) => a.name < b.name)
    return reports
}

fn describe(r: Report, times: bool) -> string {
    return match r.outcome {
        Ran(took)              => if times { f"ok       {r.name} ({took})" } else { f"ok       {r.name}" }
        UpToDate               => f"same     {r.name}"
        Failed(status, stderr) => if stderr.len() > 0 { f"FAILED   {r.name}: exit {status}: {stderr}" } else { f"FAILED   {r.name}: exit {status}" }
        Killed                 => f"killed   {r.name}"
        Blocked(by)            => f"blocked  {r.name} (needs {by})"
    }
}

fn mk(dir: string, names: List[string]) -> Result[List[Report], MkError] {
    let tasks = load(dir)?
    var requested = names.copy()
    if requested.len() == 0 {
        for t in tasks { requested.push(t.name.copy()) }
    }
    let want = wanted(tasks, requested)?
    let shared = sync.mutex(Shared{ cache: load_cache(dir), pids: List[int](), cancelled: false })
    spawn watch_interrupt(os.notify(os.Signal.Interrupt), shared.copy())
    let reports = run(dir, tasks, want, shared.copy())
    save_cache(dir, shared.get(fn(s) => s.cache.copy()))?
    return Ok(reports)
}

// ---------------------------------------------------------------------
// The self-test: a project in a temporary directory, run three times.

fn write_project(dir: string, slow: bool) -> Result[(), MkError] {
    os.mkdir_all(dir)?
    let text = if slow {
        "{\"tasks\": {\"slow\": {\"cmd\": \"sleep 5\"}, \"quick\": {\"cmd\": \"echo quick\"}}}"
    } else {

        "{\"tasks\": {" + "\"gen\": {\"cmd\": \"cat seed.txt > gen.txt\", \"inputs\": [\"seed.txt\"]}, " + "\"count\": {\"cmd\": \"wc -c < gen.txt | tr -d ' ' > count.txt\", \"deps\": [\"gen\"], \"inputs\": [\"gen.txt\"]}, " + "\"upper\": {\"cmd\": \"tr a-z A-Z < gen.txt > upper.txt\", \"deps\": [\"gen\"], \"inputs\": [\"gen.txt\"]}, " + "\"report\": {\"cmd\": \"cat count.txt upper.txt\", \"deps\": [\"count\", \"upper\"], \"inputs\": [\"count.txt\", \"upper.txt\"]}, " + "\"flaky\": {\"cmd\": \"echo boom 1>&2; exit 3\"}, " + "\"after_flaky\": {\"cmd\": \"echo never\", \"deps\": [\"flaky\"]}" + "}}"
    }
    os.write_file(path.join(dir, "mk.json"), text)?
    if !slow { os.write_file(path.join(dir, "seed.txt"), "some data\n")? }
    return Ok(())
}

fn summary(reports: List[Report]) -> string {
    var ran = 0
    var same = 0
    var failed = 0
    var killed = 0
    var blocked = 0
    for r in reports {
        match r.outcome {
            Ran(_)       => { ran += 1 }
            UpToDate     => { same += 1 }
            Failed(_, _) => { failed += 1 }
            Killed       => { killed += 1 }
            Blocked(_)   => { blocked += 1 }
        }
    }
    return f"ran {ran}, up to date {same}, failed {failed}, killed {killed}, blocked {blocked}"
}

fn interrupt_soon() {
    time.sleep(150 * time.millisecond)
    discard os.kill(os.pid(), os.Signal.Interrupt)
}

fn selftest() -> Result[(), MkError] {
    let dir = path.join(os.temp_dir(), f"aljuna-mk-{os.pid()}")
    os.remove_all(dir)?
    write_project(dir, false)?
    print("== run 1: everything")
    let first = mk(dir, List[string]())?
    for r in first { print(describe(r, false)) }
    print(summary(first))
    print("== run 2: the same project")
    let second = mk(dir, List[string]())?
    for r in second { print(describe(r, false)) }
    print(summary(second))
    print("== run 3: only report, after the seed changed")
    os.write_file(path.join(dir, "seed.txt"), "other data!\n")?
    var only = List[string]()
    only.push("report")
    let third = mk(dir, only)?
    for r in third { print(describe(r, false)) }
    print(summary(third))
    print("== run 4: interrupted")
    let slow_dir = path.join(dir, "slow")
    write_project(slow_dir, true)?
    spawn interrupt_soon()
    let fourth = mk(slow_dir, List[string]())?
    for r in fourth { print(describe(r, false)) }
    print(summary(fourth))
    os.remove_all(dir)?
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() >= 2 && (args.get(1) or "") == "selftest" {
        selftest()?
        return Ok(())
    }
    var names = List[string]()
    for i in 1..args.len() { names.push((args.get(i) or "").copy()) }
    let reports = mk(os.cwd(), names)?
    var failed = false
    for r in reports {
        print(describe(r, true))
        match r.outcome {
            Ran(_)   => { }
            UpToDate => { }
            _        => { failed = true }
        }
    }
    if failed { os.exit(1) }
    return Ok(())
}
