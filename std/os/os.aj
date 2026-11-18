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
