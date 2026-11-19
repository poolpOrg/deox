// sum: SHA-256 of every file under the given paths, hashed by a pool
// of tasks and printed in path order.
//
//   sum [-j N] PATH...   hash the files, walking directories
//   sum -c LIST          check files against a list this program printed;
//                        exit 1 when one differs or is missing
//   sum -a blake3 ...    either of them with BLAKE3 instead of SHA-256
//   sum selftest         hash a throwaway tree, change it, and check it
//
// One task walks the paths and feeds a channel of jobs; N workers read
// files in chunks and hash them; the main task collects the results and
// sorts them, so the output does not depend on which worker finished
// first.
import "blake3"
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

enum Algo {
    Sha256
    Blake3
}

fn hash_file(name: string, algo: Algo) -> Result[string, io.Error] {
    let f = os.open(name)?
    defer f.close()
    var s = sha256.new()
    var b = blake3.new()
    loop {
        let chunk = f.read(65536)?
        if chunk.len() == 0 { break }
        match algo {
            Sha256 => s.update(chunk)
            Blake3 => b.update(chunk)
        }
    }
    return Ok(match algo {
        Sha256 => s.hex_sum()
        Blake3 => b.hex_sum()
    })
}

fn worker(jobs: own chan string, results: own chan Done, algo: Algo) {
    while let Some(name) = <-jobs {
        let outcome = match hash_file(name, algo) {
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
fn hash_all(files: own List[string], workers: int, algo: Algo) -> List[Done] {
    let jobs = chan string(64)
    let results = chan Done(64)
    for _ in 0..workers { spawn worker(jobs.copy(), results.copy(), algo) }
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
fn check(list: string, workers: int, quiet: bool, algo: Algo) -> Result[bool, io.Error] {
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
    for d in hash_all(files, workers, algo) {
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
    let done = hash_all(expand(roots)?, 8, Algo.Sha256)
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
    let again = hash_all(expand(roots)?, 1, Algo.Sha256)
    var same = again.len() == done.len()
    for i in 0..again.len() {
        let a = again.get(i) or break
        let b = done.get(i) or break
        match (a.outcome, b.outcome) {
            (Digest(x), Digest(y)) => { if x != y || a.name != b.name { same = false } }
            _                      => { same = false }
        }
    }
    print(f"one worker agrees: {same}")
    os.write_lines("list", lines)?
    print(f"clean: {check("list", 4, true, Algo.Sha256)?}")
    // The same tree under BLAKE3.
    for d in hash_all(expand(roots)?, 8, Algo.Blake3) {
        match d.outcome {
            Digest(hex) => { if !strings.starts_with(d.name, "sub/deep/") { print(f"blake3 {hex}  {d.name}") } }
            Failed(why) => print(f"{d.name}: {why}")
        }
    }
    os.write_file("sub/deep/f07", "changed")?
    os.remove("sub/deep/f31")?
    print(f"after a change and a removal: {check("list", 4, true, Algo.Sha256)?}")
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
    var flags = flag.set("sum", "SHA-256 or BLAKE3 of files, hashed in parallel")
    flags.int("jobs", "j", 4, "number of hashing tasks")
    flags.string("algorithm", "a", "sha256", "sha256 or blake3")
    flags.string("check", "c", "", "check the files named in this list")
    flags.parse_or_exit(args)
    let workers = flags.get_int("jobs")
    if workers < 1 {
        eprint("sum: -j needs at least 1")
        os.exit(2)
    }
    let name = flags.get_string("algorithm")
    var algo = Algo.Sha256
    if name == "blake3" {
        algo = Algo.Blake3
    } else if name != "sha256" {
        eprint(f"sum: -a takes sha256 or blake3, not {name}")
        os.exit(2)
    }
    let list = flags.get_string("check")
    if list.len() > 0 {
        if !check(list, workers, false, algo)? { os.exit(1) }
        return Ok(())
    }
    if flags.rest().len() == 0 {
        eprint(flags.usage())
        os.exit(2)
    }
    if !report(hash_all(expand(flags.rest())?, workers, algo)) { os.exit(1) }
    return Ok(())
}
