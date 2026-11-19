// pty: std/pty and std/term, for the test that runs it under both
// backends (pty_test.go). Without arguments it runs itself twice, each
// time on a pseudo-terminal of its own, and reports what it saw:
//
//   pty password    reads a password from its terminal and says it
//   pty rawpanic    puts its terminal in raw mode, waits for a key
//                   and panics
import "io"
import "os"
import "process"
import "pty"
import "strings"
import "term"

fn password() -> Result[(), io.Error] {
    let secret = term.read_password("Password: ")?
    print(f"got {secret}")
    return Ok(())
}

fn rawpanic() -> Result[(), io.Error] {
    let raw = term.make_raw(os.stdin())?
    raw.write("raw\n")?
    // Until the parent has looked at the terminal and says so.
    let key = raw.read(1)?
    panic(f"boom after {key}")
}

fn myself(mode: string) -> process.Command {
    var args = List[string]()
    args.push(mode.copy())
    return process.command(os.args()[0], args)
}

// Reads the child's output until it holds want.
fn read_until(s: pty.Session, want: string) -> Result[string, io.Error] {
    var seen = ""
    while !strings.contains(seen, want) {
        let chunk = s.read(4096)?
        if chunk.len() == 0 { break }
        seen = seen + chunk
    }
    return Ok(seen)
}

// Whether the terminal at path reads whole lines, which raw mode turns
// off: asked of stty, which opens the terminal itself.
fn line_mode(path: string) -> Result[bool, io.Error] {
    var settings = ""
    // -F is GNU's spelling of the flag and -f BSD's.
    let flags: [2]string = ["-F", "-f"]
    for i in 0..flags.len() {
        var args = List[string]()
        args.push(flags[i].copy())
        args.push(path.copy())
        args.push("-a")
        let out = process.command("stty", args).run()?
        if out.status == 0 {
            settings = out.stdout.copy()
            break
        }
    }
    return Ok(strings.contains(settings, "icanon") && !strings.contains(settings, "-icanon"))
}

fn visible(s: string) -> string {
    return strings.replace(strings.replace(s, "\r", "\\r"), "\n", "\\n")
}

fn parent() -> Result[(), io.Error] {
    let dims = term.Size{ rows: 24, cols: 80 }
    var asked = pty.start(myself("password"), dims)?
    let prompt = read_until(asked, "Password: ")?
    asked.write("s3cret\n")?
    let rest = asked.read_all()?
    print(f"password: {visible(prompt + rest)} (status {asked.wait()?})")

    var raw = pty.start(myself("rawpanic"), dims)?
    let name = raw.slave_name()
    let first = read_until(raw, "raw\n")?
    print(f"the child wrote {visible(first)}: line mode {line_mode(name)?}")
    raw.write("k")?
    let last = raw.read_all()?
    print(f"the child panicked: {strings.contains(last, "panic: boom after k")}; line mode {line_mode(name)?}")
    print(f"status {raw.wait()?}")
    return Ok(())
}

fn main() {
    let args = os.args()
    var r: Result[(), io.Error] = Ok(())
    if args.len() == 1 {
        r = parent()
    } else if args[1] == "password" {
        r = password()
    } else {
        r = rawpanic()
    }
    if let Err(e) = r {
        eprint(e.message())
        os.exit(1)
    }
}
