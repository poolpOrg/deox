// Child processes: run one to completion with its output captured, or
// spawn one and talk to it through its standard streams.
//
//   let out = process.run("git", args)?
//   if out.status != 0 { eprint(out.stderr) }
//   mut child = process.start("cat", List[string]())?
import "io"
import "os"
import "context"
import "time"

/// What a finished command produced.
pub struct Output {
    /// The exit status, or 128 plus the signal that ended it.
    pub status: int
    /// Everything the command wrote to its standard output.
    pub stdout: string
    /// Everything the command wrote to its standard error.
    pub stderr: string
}

/// A running child. Dropping it closes its pipes but does not reap it;
/// wait() does.
@builtin @shareable
pub struct Child { }

/// A command to start: the program, found on PATH, its arguments, the
/// directory to run it in ("" for the current one), and KEY=VALUE
/// entries added to the inherited environment, overriding its own.
pub struct Command {
    /// The program: a path when it holds a slash, else a name looked up on
    /// PATH.
    pub cmd: string
    /// The arguments after the program's name.
    pub args: List[string]
    /// The directory to run in; "" for the current one.
    pub dir: string
    /// KEY=VALUE entries added to the inherited environment.
    pub env: List[string]
}

/// A Command for cmd with args, in the current directory and
/// environment; set dir and env on the result to change them.
pub fn command(cmd: string, args: own List[string]) -> Command {
    return Command{ cmd: cmd.copy(), args: args, dir: "", env: List[string]() }
}

/// Starts the command with a pipe on each standard stream.
@builtin pub fn (c: Command) start() -> Result[Child, io.Error]

/// Runs the command to completion, with nothing on its standard
/// input, and captures both outputs.
pub fn (c: Command) run() -> Result[Output, io.Error] {
    mut child = c.start()?
    let input = child.stdin()
    input.close()
    mut out = child.stdout()
    let errs = chan string(1)
    spawn drain(child.stderr(), errs.copy())
    let stdout = io.read_all(&out)?
    let stderr = <-errs or ""
    let status = child.wait()?
    return Ok(Output{ status: status, stdout: stdout, stderr: stderr })
}

/// Starts cmd with args in the current directory and environment.
pub fn start(cmd: string, args: List[string]) -> Result[Child, io.Error] {
    return command(cmd, args.copy()).start()
}

/// The child's process id.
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
    mut src = f
    out <- (io.read_all(&src) or "")
}

/// Runs cmd with args to completion in the current directory and
/// environment, with nothing on its standard input, and captures both
/// outputs.
pub fn run(cmd: string, args: List[string]) -> Result[Output, io.Error] {
    return command(cmd, args.copy()).run()
}

fn await(child: own Child, out: own chan Result[int, io.Error]) {
    out <- child.wait()
}

/// Runs the command like run(), but ends it with Terminate once limit
/// has passed; the status then reports the signal.
pub fn (c: Command) run_timeout(limit: time.Duration) -> Result[Output, io.Error] {
    return c.run_until(time.after(limit))
}

/// Runs the command like run(), but ends it with Terminate when ctx is
/// done; the status then reports the signal.
pub fn (c: Command) run_ctx(ctx: context.Context) -> Result[Output, io.Error] {
    return c.run_until(ctx.done())
}

/// Runs the command like run(), but ends it with Terminate once stop
/// receives or closes.
pub fn (c: Command) run_until(stop: own chan ()) -> Result[Output, io.Error] {
    mut child = c.start()?
    let pid = child.pid()
    let input = child.stdin()
    input.close()
    mut out = child.stdout()
    let errs = chan string(1)
    spawn drain(child.stderr(), errs.copy())
    let outs = chan string(1)
    spawn drain(out, outs.copy())
    let done = chan Result[int, io.Error](1)
    spawn await(child, done.copy())
    mut status: Result[int, io.Error] = Ok(0)
    select {
        case r := <-done: status = r or Ok(0)
        case <-stop: {
            discard os.kill(pid, os.Signal.Terminate)
            status = <-done or Ok(0)
        }
    }
    let stdout = <-outs or ""
    let stderr = <-errs or ""
    return Ok(Output{ status: status?, stdout: stdout, stderr: stderr })
}
