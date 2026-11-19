import "io"
import "strings"

/// An open file; closed when dropped.
@builtin @shareable
pub struct File { }

@builtin pub fn args() -> List[string]
@builtin pub fn open(path: string) -> Result[File, io.Error]
@builtin pub fn (f: File) read_all() -> Result[string, io.Error]
/// Reads up to max bytes; an empty string means end of file.
@builtin pub fn (f: File) read(max: size) -> Result[string, io.Error]
@builtin pub fn (f: own File) close()

/// Creates or truncates a file for writing.
@builtin pub fn create(path: string) -> Result[File, io.Error]
@builtin pub fn (f: File) write(data: string) -> Result[(), io.Error]
/// From now on a read or write that would wait fails with
/// io.Error.Cancelled once stop receives or closes.
@builtin pub fn (f: inout File) set_stop(stop: chan ())
/// Opens a file for appending, creating it if needed.
@builtin pub fn append(path: string) -> Result[File, io.Error]
/// The standard streams, each as a File of its own. Reading standard
/// input parks the task when it is a pipe or a socket; a terminal
/// blocks the worker thread instead.
@builtin pub fn stdin() -> File
@builtin pub fn stdout() -> File
@builtin pub fn stderr() -> File
/// The whole file as a string.
@builtin pub fn read_file(path: string) -> Result[string, io.Error]
/// Writes data as the whole file.
@builtin pub fn write_file(path: string, data: string) -> Result[(), io.Error]
@builtin pub fn remove(path: string) -> Result[(), io.Error]
@builtin pub fn env(name: string) -> Option[string]
/// Ends the process now; destructors of live frames do not run.
@builtin pub fn exit(code: int) -> never
/// This process's id.
@builtin pub fn pid() -> int

/// The signals a program can subscribe to or send.
pub enum Signal {
    Interrupt
    Terminate
    Hangup
    User1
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
    pub size: size
    pub is_dir: bool
    pub is_file: bool
    /// Last modification, in nanoseconds since the Unix epoch.
    pub modified: int
    /// Permission bits.
    pub mode: int
}

@builtin pub fn stat(path: string) -> Result[FileInfo, io.Error]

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
@builtin pub fn rename(src: string, dst: string) -> Result[(), io.Error]
@builtin pub fn cwd() -> string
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
/// that does not exist is not an error.
pub fn remove_all(path: string) -> Result[(), io.Error] {
    if !exists(path) { return Ok(()) }
    let info = stat(path)?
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

pub fn is_dir(path: string) -> bool {
    return match stat(path) {
        Ok(info) => info.is_dir
        Err(_)   => false
    }
}

pub fn is_file(path: string) -> bool {
    return match stat(path) {
        Ok(info) => info.is_file
        Err(_)   => false
    }
}

/// Every path under root, depth first with each directory's names in
/// order, root itself excluded.
pub fn walk(root: string) -> Result[List[string], io.Error] {
    var out = List[string]()
    walk_into(root, &out)?
    return Ok(out)
}

fn walk_into(dir: string, out: inout List[string]) -> Result[(), io.Error] {
    for name in list_dir(dir)? {
        let p = dir + "/" + name
        out.push(p.copy())
        if is_dir(p) { walk_into(p, &out)? }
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
