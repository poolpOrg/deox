// Fields named as the standard streams, which are macros in the C
// library of musl, macOS and the BSDs, and std/process, whose Output has
// two of them.
import "process"

struct Out {
    stdin: string
    stdout: string
    stderr: string
}

fn main() -> Result[(), Error] {
    let o = Out{ stdin: "in", stdout: "out", stderr: "err" }
    print(f"{o.stdin} {o.stdout} {o.stderr}")
    var args = List[string]()
    args.push("child")
    let r = process.run("echo", args)?
    print(f"{r.stdout.len()} {r.status}")
    return Ok(())
}
