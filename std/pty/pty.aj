// Pseudo-terminals: a pair of ends, a master a program holds and a
// slave that is a terminal to whatever runs on it. A child started on
// one believes a person is typing: a shell shows its prompt, a program
// colours its output and asks for a password.
//
//   var s = pty.start(process.command("sh", args), term.Size{ rows: 24, cols: 80 })?
//   s.write("echo hello\n")?
//   let text = s.read(4096)?            // what the child wrote; "" once it is gone
//   s.resize(term.Size{ rows: 40, cols: 120 })?
//   let status = s.wait()?
//
// The child is the leader of a new session, with the slave as its
// controlling terminal and its three standard streams. The master is
// read and written through the runtime's poller, like a socket: a task
// that waits for the child's output parks, it does not hold a worker.
// What comes out is what a terminal would show: the child's output
// with line breaks as CR LF, and, unless the child turned echo off,
// the input that was written to it.
//
// To follow the size of the program's own terminal, read
// `term.window_changes()` and call `match_size`.
//
// POSIX systems only; on another every call here returns an error.

import "io"
import "os"
import "process"
import "term"

@builtin fn rt_open() -> Result[os.File, io.Error]
@builtin fn rt_name(fd: int) -> Result[string, io.Error]
@builtin fn rt_spawn(slave: string, cmd: string, args: List[string], dir: string, env: List[string], rows: int, cols: int) -> Result[int, io.Error]
@builtin fn rt_read(f: os.File, max: size) -> Result[string, io.Error]
@builtin fn rt_wait(pid: int) -> Result[int, io.Error]
@builtin fn rt_kill(pid: int, hard: bool) -> Result[(), io.Error]

/// The master end of a pseudo-terminal. Dropping it closes it, which
/// hangs up whatever runs on the slave.
pub struct Master {
    file: os.File
    slave: string
}

/// A new pseudo-terminal: its master end, which knows the path of its
/// slave.
pub fn open() -> Result[Master, io.Error] {
    let file = rt_open()?
    let slave = rt_name(term.fd(file))?
    return Ok(Master{ file: file, slave: slave })
}

/// The path of the slave end, such as /dev/pts/7: what a program
/// opens to be on the terminal.
pub fn (m: Master) slave_name() -> string {
    return m.slave.copy()
}

/// Up to max bytes of what was written to the slave; the task parks
/// until there is something. An empty string is the end: every program
/// that had the slave open is gone.
pub fn (m: Master) read(max: size) -> Result[string, io.Error] {
    return rt_read(m.file, max)
}

/// Writes data as if typed on the terminal.
pub fn (m: Master) write(data: string) -> Result[(), io.Error] {
    return m.file.write(data)
}

/// From now on a read or a write that would wait fails with
/// io.Error.Cancelled once stop receives or closes.
pub fn (m: inout Master) set_stop(stop: chan ()) {
    m.file.set_stop(stop)
}

/// The terminal's size.
pub fn (m: Master) size() -> Result[term.Size, io.Error] {
    return term.size(m.file)
}

/// Sets the terminal's size; the programs on it are told by SIGWINCH.
pub fn (m: Master) resize(s: term.Size) -> Result[(), io.Error] {
    return term.set_size(m.file, s)
}

/// Gives the terminal the size of the one tty is, standard input as a
/// rule, and returns it: what to call when `term.window_changes()`
/// says the program's own window changed.
pub fn (m: Master) match_size(tty: os.File) -> Result[term.Size, io.Error] {
    let s = term.size(tty)?
    term.set_size(m.file, s)?
    return Ok(s)
}

/// A child running on a pseudo-terminal.
pub struct Session {
    master: Master
    pid: int
    reaped: bool
}

/// Starts the command on a new pseudo-terminal of the given size: the
/// program is found on PATH, runs in the command's directory with its
/// environment, and has the terminal as its standard input, output and
/// error and as its controlling terminal, in a session of its own. A
/// command that cannot be run is an error here.
pub fn start(c: process.Command, dims: term.Size) -> Result[Session, io.Error] {
    let master = open()?
    let pid = rt_spawn(master.slave, c.cmd, c.args, c.dir, c.env, dims.rows, dims.cols)?
    return Ok(Session{ master: master, pid: pid, reaped: false })
}

/// The child's process id.
pub fn (s: Session) pid() -> int {
    return s.pid
}

/// Up to max bytes of the child's output; "" once it has exited and
/// everything it wrote was read.
pub fn (s: Session) read(max: size) -> Result[string, io.Error] {
    return s.master.read(max)
}

/// Everything the child writes until it is gone.
pub fn (s: Session) read_all() -> Result[string, io.Error] {
    var out = strbuf()
    loop {
        let chunk = s.master.read(4096)?
        if chunk.len() == 0 { break }
        out.push(chunk)
    }
    return Ok(out.into_string())
}

/// Writes data as if typed to the child.
pub fn (s: Session) write(data: string) -> Result[(), io.Error] {
    return s.master.write(data)
}

/// Sets the terminal's size; the child is told by SIGWINCH.
pub fn (s: Session) resize(dims: term.Size) -> Result[(), io.Error] {
    return s.master.resize(dims)
}

/// Gives the child's terminal the size of the one tty is.
pub fn (s: Session) match_size(tty: os.File) -> Result[term.Size, io.Error] {
    return s.master.match_size(tty)
}

/// From now on a read or a write that would wait fails with
/// io.Error.Cancelled once stop receives or closes.
pub fn (s: inout Session) set_stop(stop: chan ()) {
    s.master.set_stop(stop)
}

/// Hangs up on the child (SIGHUP), as closing a terminal's window
/// does.
pub fn (s: Session) hangup() -> Result[(), io.Error] {
    return rt_kill(s.pid, false)
}

/// Kills the child (SIGKILL).
pub fn (s: Session) kill() -> Result[(), io.Error] {
    return rt_kill(s.pid, true)
}

/// Waits for the child to exit and returns its status: its exit code,
/// or 128 plus the signal that ended it. The task parks meanwhile.
/// Read the output to its end first: a child that still has output to
/// write may wait for it to be read.
pub fn (s: inout Session) wait() -> Result[int, io.Error] {
    let status = rt_wait(s.pid)?
    s.reaped = true
    return Ok(status)
}

// A session dropped before wait: the master closes with it, which
// hangs up the child; it is then reaped so that it leaves no zombie.
fn (s: own Session) drop() {
    if s.reaped { return }
    discard rt_kill(s.pid, false)
    discard rt_kill(s.pid, true)
    discard rt_wait(s.pid)
}

/// The path of the terminal the child is on.
pub fn (s: Session) slave_name() -> string {
    return s.master.slave_name()
}

/// The size of the terminal the child is on.
pub fn (s: Session) size() -> Result[term.Size, io.Error] {
    return s.master.size()
}
