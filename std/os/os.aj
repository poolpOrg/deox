// The operating system: files and directories, the arguments and the
// environment, the standard streams, signals, and ending the process.
// Paths are the system's own; a relative one starts at cwd().
//
//   let text = os.read_file("notes.txt")?
//   os.write_file("copy.txt", text)?
//   for arg in os.args() { ... }

import "io"
import "strings"

/// An open file; closed when dropped.
@builtin @shareable
pub struct File { }

/// The command line: the program's name as it was run, then its
/// arguments.
@builtin pub fn args() -> List[string]
/// Opens an existing file for reading only; a write to it fails.
@builtin pub fn open(path: string) -> Result[File, io.Error]
/// Everything from the file's position to its end, which may be "".
/// On a pipe or a socket the task parks until the other side closes.
@builtin pub fn (f: File) read_all() -> Result[string, io.Error]
/// Up to max bytes from the file's position; an empty string means end
/// of file. A max of 0 reads nothing and returns "" at once, at the
/// end or not (io.Reader).
@builtin pub fn (f: File) read(max: size) -> Result[string, io.Error]
/// Closes the file now instead of when it is dropped.
@builtin pub fn (f: own File) close()

/// Creates or truncates a file for writing.
@builtin pub fn create(path: string) -> Result[File, io.Error]
/// Writes all of data at the file's position, straight to the system:
/// File keeps no buffer, so many small writes are many system calls
/// (io.buffered_writer gathers them). When the File is a pipe or a
/// socket that is full, such as a child's standard input, the task
/// parks until the reader takes more. An error, Cancelled included,
/// leaves an unknown part of data written.
@builtin pub fn (f: File) write(data: string) -> Result[(), io.Error]
/// From now on a read, read_all or write that would wait, as on a
/// pipe or a socket, fails with io.Error.Cancelled once stop receives
/// or closes. A regular file never waits.
@builtin pub fn (f: inout File) set_stop(stop: chan ())
/// Opens a file for appending, creating it if needed.
@builtin pub fn append(path: string) -> Result[File, io.Error]
/// Standard input, as a File of its own each call: closing or dropping
/// it leaves the process's input open. Reading parks the task when
/// input is a pipe or a socket; a terminal blocks the worker thread
/// instead.
@builtin pub fn stdin() -> File
/// Standard output, as a File of its own each call: closing or
/// dropping it leaves the process's output open. Writes are not
/// buffered.
@builtin pub fn stdout() -> File
/// Standard error, as a File of its own each call; writes are not
/// buffered.
@builtin pub fn stderr() -> File
/// The whole file as a string.
@builtin pub fn read_file(path: string) -> Result[string, io.Error]
/// Writes data as the whole file.
@builtin pub fn write_file(path: string, data: string) -> Result[(), io.Error]
/// Removes a file, or a symbolic link without touching what it points
/// at. A directory is an error: rmdir or remove_all.
@builtin pub fn remove(path: string) -> Result[(), io.Error]
/// The value of an environment variable; None when it is not set,
/// Some("") when it is set and empty.
@builtin pub fn env(name: string) -> Option[string]
/// Ends the process now; destructors of live frames do not run.
@builtin pub fn exit(code: int) -> never
/// This process's id.
@builtin pub fn pid() -> int

/// The signals a program can subscribe to or send.
pub enum Signal {
    /// SIGINT, what Ctrl-C sends.
    Interrupt
    /// SIGTERM, the polite request to end.
    Terminate
    /// SIGHUP: the terminal went away; by convention, reload.
    Hangup
    /// SIGUSR1, for the program's own use.
    User1
    /// SIGUSR2, for the program's own use.
    User2
}

/// A channel that receives sig each time it arrives, replacing the
/// default action. A signal that arrives while sixteen are already
/// waiting on the channel is dropped.
@builtin pub fn notify(sig: Signal) -> chan Signal
/// Sends a signal to a process.
@builtin pub fn kill(pid: int, sig: Signal) -> Result[(), io.Error]

/// What stat reports about a path.
pub struct FileInfo {
    /// The length in bytes.
    pub size: size
    /// Whether it is a directory.
    pub is_dir: bool
    /// Whether it is a regular file: false for a directory, a device, a
    /// pipe or a socket.
    pub is_file: bool
    /// A symbolic link. Only lstat reports one: stat follows it and
    /// describes what it leads to.
    pub is_link: bool
    /// Last modification, in nanoseconds since the Unix epoch.
    pub modified: int
    /// Permission bits.
    pub mode: int
}

/// What is at path, following symbolic links: a link is reported as
/// what it points at, and a link to nothing as NotFound.
@builtin pub fn stat(path: string) -> Result[FileInfo, io.Error]
/// What is at path itself: a symbolic link is reported as one
/// (is_link, with its own size, time and mode) and never followed.
@builtin pub fn lstat(path: string) -> Result[FileInfo, io.Error]

/// Whether path is a symbolic link, whatever it points to.
pub fn is_link(path: string) -> bool {
    return match lstat(path) {
        Ok(info) => info.is_link
        Err(_)   => false
    }
}

/// Sets a path's modification time, in nanoseconds since the Unix
/// epoch, as FileInfo.modified reports it; the access time is left
/// alone. A symbolic link is not followed: the time set is the
/// link's own.
@builtin pub fn set_modified(path: string, unix_nanos: int) -> Result[(), io.Error]
/// Creates path as a symbolic link holding target, which is stored as
/// written and need not exist.
@builtin pub fn symlink(target: string, path: string) -> Result[(), io.Error]
/// The target a symbolic link holds, as it was written.
@builtin pub fn read_link(path: string) -> Result[string, io.Error]
/// Creates dst as another name for the file src: a hard link, link(2).
@builtin pub fn hard_link(src: string, dst: string) -> Result[(), io.Error]
/// Cuts a file to size bytes, or extends it with zeros.
@builtin pub fn truncate(path: string, size: size) -> Result[(), io.Error]

/// Whether anything exists at path.
pub fn exists(path: string) -> bool {
    return match stat(path) {
        Ok(_)  => true
        Err(_) => false
    }
}

/// The names in a directory, sorted, without . and ..
@builtin pub fn list_dir(path: string) -> Result[List[string], io.Error]
/// Creates a directory; an existing directory is not an error.
@builtin pub fn mkdir(path: string) -> Result[(), io.Error]
/// Sets a file's permission bits, as chmod(2): 0o644, 0o755.
@builtin pub fn chmod(path: string, mode: int) -> Result[(), io.Error]
/// Removes an empty directory.
@builtin pub fn rmdir(path: string) -> Result[(), io.Error]
/// Moves src to dst, replacing a file already at dst, as rename(2).
/// Both must be on one file system.
@builtin pub fn rename(src: string, dst: string) -> Result[(), io.Error]
/// The current directory, absolute; "" if the system cannot tell.
@builtin pub fn cwd() -> string
/// Makes path the current directory of the whole process, every task
/// included.
@builtin pub fn chdir(path: string) -> Result[(), io.Error]

/// Creates a directory and every missing parent.
pub fn mkdir_all(path: string) -> Result[(), io.Error] {
    if path.len() == 0 || exists(path) { return Ok(()) }
    match strings.last_index(path, "/") {
        Some(i) => { if i > 0 { mkdir_all(path[..i])? } }
        None    => { }
    }
    return mkdir(path)
}

/// Removes a path and, for a directory, everything under it. A path
/// that does not exist is not an error. A symbolic link is removed
/// and never followed, so nothing outside path is touched.
pub fn remove_all(path: string) -> Result[(), io.Error] {
    let info = match lstat(path) {
        Ok(i)  => i
        Err(_) => return Ok(())
    }
    if info.is_dir {
        for name in list_dir(path)? {
            remove_all(path + "/" + name)?
        }
        return rmdir(path)
    }
    return remove(path)
}

/// The directory for temporary files: $TMPDIR, else /tmp.
pub fn temp_dir() -> string {
    return env("TMPDIR") or "/tmp"
}

/// Whether path is a directory, or a symbolic link to one; false when
/// nothing is there.
pub fn is_dir(path: string) -> bool {
    return match stat(path) {
        Ok(info) => info.is_dir
        Err(_)   => false
    }
}

/// Whether path is a regular file, or a symbolic link to one; false
/// when nothing is there.
pub fn is_file(path: string) -> bool {
    return match stat(path) {
        Ok(info) => info.is_file
        Err(_)   => false
    }
}

/// Every path under root, depth first with each directory's names in
/// order, root itself excluded. A symbolic link is listed and not
/// followed, so the walk stays under root and ends.
pub fn walk(root: string) -> Result[List[string], io.Error] {
    var out = List[string]()
    walk_into(root, &out)?
    return Ok(out)
}

fn walk_into(dir: string, out: inout List[string]) -> Result[(), io.Error] {
    for name in list_dir(dir)? {
        let p = dir + "/" + name
        out.push(p.copy())
        let descend = match lstat(p) {
            Ok(info) => info.is_dir
            Err(_)   => false
        }
        if descend { walk_into(p, &out)? }
    }
    return Ok(())
}

/// Copies a file's contents to dst, created or truncated.
pub fn copy_file(src: string, dst: string) -> Result[size, io.Error] {
    var from = open(src)?
    var to = create(dst)?
    return io.copy(&to, &from)
}

/// The lines of a file, as strings.lines splits them.
pub fn read_lines(path: string) -> Result[List[string], io.Error] {
    return Ok(strings.lines(read_file(path)?))
}

/// Writes lines to a file, each ending in a newline.
pub fn write_lines(path: string, lines: List[string]) -> Result[(), io.Error] {
    var sb = strbuf()
    for l in lines {
        sb.push(l)
        sb.push("\n")
    }
    return write_file(path, sb.into_string())
}

/// The paths in a directory whose names match a pattern, sorted: the
/// pattern is a directory part, taken as it is, and a name part with
/// * for any run, ? for one byte and [a-z] for a class (path.match).
pub fn glob(pattern: string) -> Result[List[string], io.Error] {
    var dir = "."
    var name = pattern.copy()
    match strings.last_index(pattern, "/") {
        Some(i) => {
            dir = if i == 0 { "/" } else { pattern[..i].copy() }
            name = pattern[i + 1..].copy()
        }
        None => { }
    }
    var out = List[string]()
    for entry in list_dir(dir)? {
        if glob_match(name, entry) {
            out.push(if dir == "." && !strings.starts_with(pattern, "./") { entry.copy() } else if dir == "/" { "/" + entry } else { dir + "/" + entry })
        }
    }
    return Ok(out)
}

/// Whether name matches a glob pattern: * any run, ? one byte, [abc]
/// or [a-z] a class, [!...] its complement, and \ before a literal.
pub fn glob_match(pattern: string, name: string) -> bool {
    return glob_at(pattern, 0, name, 0)
}

fn glob_at(p: string, pi: size, s: string, si: size) -> bool {
    var i = pi
    var j = si
    while i < p.len() {
        let c = p[i]
        if c == 42 {
            var k = j
            while k <= s.len() {
                if glob_at(p, i + 1, s, k) { return true }
                k += 1
            }
            return false
        }
        if j >= s.len() { return false }
        if c == 63 {
            i += 1
            j += 1
            continue
        }
        if c == 91 {
            var negate = false
            var k = i + 1
            if k < p.len() && p[k] == 33 { negate = true; k += 1 }
            var hit = false
            var any = false
            while k < p.len() && (p[k] != 93 || !any) {
                var lo = p[k]
                var hi = lo
                if k + 2 < p.len() && p[k + 1] == 45 && p[k + 2] != 93 {
                    hi = p[k + 2]
                    k += 2
                }
                if s[j] >= lo && s[j] <= hi { hit = true }
                any = true
                k += 1
            }
            if k >= p.len() { return false }
            if hit == negate { return false }
            i = k + 1
            j += 1
            continue
        }
        if c == 92 && i + 1 < p.len() {
            i += 1
        }
        if p[i] != s[j] { return false }
        i += 1
        j += 1
    }
    return j == s.len()
}

/// Standard input wrapped for reading by line: io.buffered(stdin()).
pub fn stdin_lines() -> io.BufReader[File] {
    return io.buffered(stdin())
}
