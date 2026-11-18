// Child processes: run one to completion with its output captured, or
// spawn one and talk to it through its standard streams.
import "io"
import "os"

/// What a finished command produced.
pub struct Output {
    /// The exit status, or 128 plus the signal that ended it.
    pub status: int
    pub stdout: string
    pub stderr: string
}

/// A running child. Dropping it closes its pipes but does not reap it;
/// wait() does.
@builtin @shareable
pub struct Child { }

/// Starts cmd, found on PATH, with args, with a pipe on each standard
/// stream. The environment is inherited.
@builtin pub fn start(cmd: string, args: List[string]) -> Result[Child, io.Error]

@builtin pub fn (c: Child) pid() -> int

/// The child's standard input, as a File. Taking it moves the pipe out
/// of the Child, so closing the File is what the child sees as the end
/// of its input.
@builtin pub fn (c: inout Child) stdin() -> os.File
/// The child's standard output; taking it moves the pipe out.
@builtin pub fn (c: inout Child) stdout() -> os.File
/// The child's standard error; taking it moves the pipe out.
@builtin pub fn (c: inout Child) stderr() -> os.File

/// Waits for the child to end and reaps it: the exit status, or 128
/// plus the signal. Pipes still held by the Child are closed first.
@builtin pub fn (c: own Child) wait() -> Result[int, io.Error]

/// Ends the child now.
@builtin pub fn (c: Child) kill() -> Result[(), io.Error]
/// Sends the child a signal.
@builtin pub fn (c: Child) signal(sig: os.Signal) -> Result[(), io.Error]

// drain reads a stream to its end and delivers it.
fn drain(f: own os.File, out: own chan string) {
    var src = f
    out <- (io.read_all(&src) or "")
}

/// Runs cmd with args to completion, with nothing on its standard
/// input, and captures both outputs.
pub fn run(cmd: string, args: List[string]) -> Result[Output, io.Error] {
    var child = start(cmd, args)?
    let input = child.stdin()
    input.close()
    var out = child.stdout()
    let errs = chan string(1)
    spawn drain(child.stderr(), errs.copy())
    let stdout = io.read_all(&out)?
    let stderr = <-errs or ""
    let status = child.wait()?
    return Ok(Output{ status: status, stdout: stdout, stderr: stderr })
}
