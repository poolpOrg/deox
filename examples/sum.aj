// sum: SHA-256 of every file under the given paths, hashed by a pool
// of tasks and printed in path order.
//
//   sum [-j N] PATH...   hash the files, walking directories
//   sum -c LIST          check files against a list this program printed;
//                        exit 1 when one differs or is missing
//   sum selftest         hash a throwaway tree, change it, and check it
//
// One task walks the paths and feeds a channel of jobs; N workers read
// files in chunks and hash them; the main task collects the results and
// sorts them, so the output does not depend on which worker finished
// first.
import "flag"
import "io"
import "os"
import "path"
import "sha256"
import "strings"

enum Outcome {
    Digest(string)
    Failed(string)
}

struct Done {
    name: string
    outcome: Outcome
}

fn hash_file(name: string) -> Result[string, io.Error] {
    let f = os.open(name)?
    defer f.close()
    var h = sha256.new()
    loop {
        let chunk = f.read(65536)?
        if chunk.len() == 0 { break }
        h.update(chunk)
    }
    return Ok(h.hex_sum())
}

fn worker(jobs: own chan string, results: own chan Done) {
    while let Some(name) = <-jobs {
        let outcome = match hash_file(name) {
            Ok(d)  => Outcome.Digest(d)
            Err(e) => Outcome.Failed(e.message())
        }
        results <- Done{ name: name, outcome: outcome }
    }
}

// expand turns the paths into files, walking the directories.
fn expand(paths: List[string]) -> Result[List[string], io.Error] {
    var files = List[string]()
    for p in paths {
        if os.is_dir(p) {
            for f in os.walk(p)? {
                if os.is_file(f) { files.push(f.copy()) }
            }
        } else {
            files.push(p.copy())
        }
    }
    return Ok(files)
}

// hash_all hashes the files with `workers` tasks and returns the
// results sorted by name.
fn hash_all(files: own List[string], workers: int) -> List[Done] {
    let jobs = chan string(64)
    let results = chan Done(64)
    for _ in 0..workers { spawn worker(jobs.copy(), results.copy()) }
    let n = files.len()
    spawn fn() {
        for f in files { jobs <- f.copy() }
        close(jobs)
    }
    var out = List[Done]()
    for _ in 0..n {
        let d = <-results or break
        out.push(d)
    }
    out.sort(fn(a, b) => a.name < b.name)
    return out
}

// digest is the hex digest of a file that was hashed, or nothing.
fn digest(d: Done) -> string {
    return match d.outcome {
        Digest(hex) => hex.copy()
        Failed(_)   => ""
    }
}

fn report(done: List[Done]) -> bool {
    var ok = true
    for d in done {
        match d.outcome {
            Digest(hex) => print(f"{hex}  {d.name}")
            Failed(why) => {
                eprint(f"sum: {d.name}: {why}")
                ok = false
            }
        }
    }
    return ok
}

// check reads `digest  name` lines and hashes each name again. It
// prints a verdict per file, or only the bad ones when quiet.
fn check(list: string, workers: int, quiet: bool) -> Result[bool, io.Error] {
    var want = Map[string, string]()
    var files = List[string]()
    for line in os.read_lines(list)? {
        let parts = strings.split_n(line, "  ", 2)
        if parts.len() != 2 { continue }
        let name = (parts.get(1) or "").copy()
        want.insert(name.copy(), (parts.get(0) or "").copy())
        files.push(name)
    }
    var ok = true
    for d in hash_all(files, workers) {
        let verdict = match d.outcome {
            Digest(hex) => if hex == (want.get(d.name) or "") { "OK" } else { "DIFFERS" }
            Failed(_)   => "MISSING"
        }
        if verdict != "OK" { ok = false }
        if verdict != "OK" || !quiet { print(f"{d.name}: {verdict}") }
    }
    return Ok(ok)
}

fn selftest() -> Result[(), io.Error] {
    let dir = path.join(os.temp_dir(), f"aljuna-sum-{os.pid()}")
    os.remove_all(dir)?
    os.mkdir_all(path.join(dir, "sub/deep"))?
    os.chdir(dir)?
    os.write_file("empty", "")?
    os.write_file("abc", "abc")?
    os.write_file("sub/big", strings.repeat("0123456789abcdef", 20000))?
    for i in 0..40 {
        os.write_file(f"sub/deep/f{i:02}", strings.repeat(f"line {i}\n", size(i * 100)))?
    }
    var roots = List[string]()
    roots.push("abc")
    roots.push("empty")
    roots.push("sub")
    let done = hash_all(expand(roots)?, 8)
    print(f"{done.len()} files")
    var lines = List[string]()
    for d in done {
        match d.outcome {
            Digest(hex) => {
                lines.push(f"{hex}  {d.name}")
                if !strings.starts_with(d.name, "sub/deep/") { print(f"{hex}  {d.name}") }
            }
            Failed(why) => print(f"{d.name}: {why}")
        }
    }
    // One worker must find what eight did.
    let again = hash_all(expand(roots)?, 1)
    var same = again.len() == done.len()
    for i in 0..again.len() {
        let a = again.get(i) or break
        let b = done.get(i) or break
        if a.name != b.name || digest(a) != digest(b) { same = false }
    }
    print(f"one worker agrees: {same}")
    os.write_lines("list", lines)?
    print(f"clean: {check("list", 4, true)?}")
    os.write_file("sub/deep/f07", "changed")?
    os.remove("sub/deep/f31")?
    print(f"after a change and a removal: {check("list", 4, true)?}")
    os.chdir("/")?
    os.remove_all(dir)?
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        selftest()?
        return Ok(())
    }
    var flags = flag.set("sum", "SHA-256 of files, hashed in parallel")
    flags.int("jobs", "j", 4, "number of hashing tasks")
    flags.string("check", "c", "", "check the files named in this list")
    flags.parse_or_exit(args)
    let workers = flags.get_int("jobs")
    if workers < 1 {
        eprint("sum: -j needs at least 1")
        os.exit(2)
    }
    let list = flags.get_string("check")
    if list.len() > 0 {
        if !check(list, workers, false)? { os.exit(1) }
        return Ok(())
    }
    if flags.rest().len() == 0 {
        eprint(flags.usage())
        os.exit(2)
    }
    if !report(hash_all(expand(flags.rest())?, workers)) { os.exit(1) }
    return Ok(())
}
