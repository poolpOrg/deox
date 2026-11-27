// The tooling corner: flags, paths, a directory walk, globbing, file
// copies and lines, a buffered writer, and a child with a time limit.
import "flag"
import "io"
import "os"
import "path"
import "process"
import "time"

fn main() {
    mut f = flag.set("tools", "exercise the tool packages")
    f.bool("verbose", "v", "say more")
    f.int("jobs", "j", 4, "parallel jobs")
    f.duration("wait", "w", 2 * time.second, "how long")
    mut args = List[string]()
    for a in ["tools", "-v", "--jobs=3", "--wait", "1h30m", "--", "-x"] { args.push(a.copy()) }
    match f.parse(args) {
        Ok(_)  => print(f"{f.get_bool("verbose")} {f.get_int("jobs")} {f.get_duration("wait")} {f.rest().get(0) or "?"}")
        Err(e) => print(e.message())
    }
    mut bad = List[string]()
    bad.push("tools")
    bad.push("--jobs=many")
    match f.parse(bad) {
        Ok(_)  => print("accepted")
        Err(e) => print(e.message())
    }
    print(f"{path.clean("/a/./b/../c//d/")} {path.clean("a/../../b")} {path.rel("/a/b", "/a/c/d") or "?"} {path.rel("/x", "y") or "?"}")
    let (d, b) = path.split("/usr/lib/libc.so")
    print(f"{d} {b} {os.glob_match("*.aj", "main.aj")} {os.glob_match("[a-c]?x", "bzx")} {os.glob_match("[!a-c]*", "bzx")}")
    let root = path.join(os.temp_dir(), f"aljuna-tools-{os.pid()}")
    discard os.remove_all(root)
    os.mkdir_all(path.join(root, "sub")) or panic("mkdir")
    os.write_file(path.join(root, "a.txt"), "one\ntwo\n") or panic("write")
    os.write_file(path.join(root, "sub/b.log"), "x") or panic("write")
    discard os.copy_file(path.join(root, "a.txt"), path.join(root, "c.txt")) or panic("copy")
    mut names = List[string]()
    for p in os.walk(root) or List[string]() { names.push(path.rel(root, p) or "?") }
    print(f"{names.len()} {names.get(0) or "?"} {names.get(3) or "?"} {os.is_dir(path.join(root, "sub"))} {os.is_file(path.join(root, "c.txt"))}")
    let found = os.glob(path.join(root, "*.txt")) or List[string]()
    print(f"{found.len()} {(os.read_lines(path.join(root, "c.txt")) or List[string]()).len()}")
    {
        mut w = io.buffered_writer(os.create(path.join(root, "w.txt")) or panic("create"))
        for i in 0..3 { w.write(f"line {i}\n") or panic("write") }
    }
    print(f"{(os.read_lines(path.join(root, "w.txt")) or List[string]()).len()}")
    discard os.remove_all(root)
    mut sleeper = List[string]()
    sleeper.push("5")
    let out = process.command("sleep", sleeper).run_timeout(100 * time.millisecond) or panic("run")
    mut echo = List[string]()
    echo.push("hi")
    let quick = process.command("echo", echo).run_timeout(5 * time.second) or panic("run")
    print(f"{out.status} {quick.status} {quick.stdout}")
}
