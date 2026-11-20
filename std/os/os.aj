// The operating system: files and directories, the arguments and the
// environment, the standard streams, signals, and ending the process.
// Paths are the system's own; a relative one starts at cwd().
//
//   let text = os.read_file("notes.txt")?
//   os.write_file("copy.txt", text)?
//   os.write_file_atomic("state.json", text)?
//   for arg in os.args() { ... }
//
// A File reads and writes at its position, or at an offset that
// leaves the position alone (read_at, write_at), and can be measured,
// cut, locked and made durable:
//
//   var o = os.open_options()
//   o.read = true
//   o.write = true
//   o.create = true
//   let f = os.open_with("index.db", o)?
//   f.lock()?
//   f.write_at(page, 4096 * n)?
//   f.sync()?
//
// A call on a regular file, a directory or a path runs on the thread
// of the task that makes it and keeps that thread until the system
// answers: files are not polled, and there is no pool of helper
// threads behind them. Only a pipe, a socket or a terminal that has
// nothing yet parks the task instead.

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

/// How a file is opened by open_with: what may be done with it, and
/// what happens when it exists or does not. open_options() is the one
/// with everything off.
pub struct OpenOptions {
    /// The file may be read.
    pub read: bool
    /// The file may be written.
    pub write: bool
    /// Every write goes to the end of the file, whatever its position;
    /// implies write.
    pub append: bool
    /// The file is created when it does not exist. Needs write.
    pub create: bool
    /// The file is created and must not exist: opening fails when
    /// anything is at the path, a dangling symbolic link included. The
    /// check and the creation are one step, so of several programs
    /// that try, one succeeds. Needs write.
    pub create_new: bool
    /// The file is cut to no bytes when it is opened. Needs write.
    pub truncate: bool
    /// The permission bits of a file that is created, less what the
    /// process's umask removes.
    pub mode: int
}

/// Options with nothing asked for, and mode 0o644 for a file that is
/// created: set the fields that are wanted.
pub fn open_options() -> OpenOptions {
    return OpenOptions{ read: false, write: false, append: false, create: false, create_new: false, truncate: false, mode: 0o644 }
}

/// Opens a file as o says. Options that ask for nothing (neither read
/// nor write), or for a change to a file opened only for reading
/// (create, create_new or truncate without write), fail with
/// Other(EINVAL) before the system is asked.
@builtin pub fn open_with(path: string, o: OpenOptions) -> Result[File, io.Error]

/// Moves the file's position: offset bytes from its start, from where
/// it is, or from its end (io.Whence), and returns the new position
/// counted from the start. A position past the end is allowed: a
/// write there leaves a hole that reads as zeros. A pipe or a socket
/// has no position and fails.
@builtin pub fn (f: File) seek(offset: int, whence: io.Whence) -> Result[u64, io.Error]

/// The file's position, counted from its start.
pub fn (f: File) tell() -> Result[u64, io.Error] {
    return f.seek(0, io.Whence.Current)
}

/// Up to max bytes at offset, without moving the file's position, so
/// that several tasks may read one File at once (pread). The result is
/// shorter than max only when the file ends there, and "" at or past
/// its end; asking a regular file for more than it holds costs only
/// what it holds.
@builtin pub fn (f: File) read_at(max: size, offset: u64) -> Result[string, io.Error]

/// Writes all of data at offset, without moving the file's position
/// (pwrite). On a file opened for appending the system writes at the
/// end instead, whatever the offset.
@builtin pub fn (f: File) write_at(data: string, offset: u64) -> Result[(), io.Error]

/// Cuts the file to len bytes, or extends it with zeros; the position
/// does not move.
@builtin pub fn (f: File) truncate(len: u64) -> Result[(), io.Error]

/// truncate under the name other libraries give it.
pub fn (f: File) set_len(len: u64) -> Result[(), io.Error] {
    return f.truncate(len)
}

/// Returns once the file's data and what describes it (length, times)
/// are on the disk, as far as the system can tell (fsync). Until then
/// a write that returned Ok may still be lost in a crash. It does not
/// make the file's name durable: that is sync_dir on its directory.
@builtin pub fn (f: File) sync() -> Result[(), io.Error]

/// sync without the metadata that reading the data back does not
/// need, such as the modification time (fdatasync); a plain sync
/// where the system has no such call.
@builtin pub fn (f: File) datasync() -> Result[(), io.Error]

/// What stat reports, of the open file itself: still right after the
/// path has been renamed or removed.
@builtin pub fn (f: File) stat() -> Result[FileInfo, io.Error]

/// The file's length in bytes.
pub fn (f: File) size() -> Result[u64, io.Error] {
    return Ok(u64(f.stat()?.size))
}

// flock(2) without waiting: op 0 unlocks, 1 asks for a shared lock, 2
// for an exclusive one; false when another holder is in the way.
@builtin fn (f: File) flock(op: int) -> Result[bool, io.Error]

/// Takes the exclusive advisory lock on the file if nobody holds one:
/// true when it was taken. The lock (flock) is advisory: it keeps out
/// only those who ask for it too. It belongs to this open File, also
/// against another File of the same process on the same path, and is
/// released by unlock, by closing or dropping the File, and when the
/// process ends, however it ends.
pub fn (f: File) try_lock() -> Result[bool, io.Error] {
    return f.flock(2)
}

/// try_lock for the shared lock, which any number may hold together
/// while nobody holds the exclusive one.
pub fn (f: File) try_lock_shared() -> Result[bool, io.Error] {
    return f.flock(1)
}

/// Takes the exclusive lock, waiting until it is free. The task
/// sleeps between tries, a millisecond at first and up to fifty, so
/// the wait holds no thread: the holder may be another task of this
/// program.
pub fn (f: File) lock() -> Result[(), io.Error] {
    var wait = 1000000
    while !f.flock(2)? {
        pause_ns(wait)
        if wait < 50000000 { wait *= 2 }
    }
    return Ok(())
}

/// lock for the shared lock.
pub fn (f: File) lock_shared() -> Result[(), io.Error] {
    var wait = 1000000
    while !f.flock(1)? {
        pause_ns(wait)
        if wait < 50000000 { wait *= 2 }
    }
    return Ok(())
}

/// Releases the lock this File holds; without one it does nothing.
pub fn (f: File) unlock() -> Result[(), io.Error] {
    discard f.flock(0)?
    return Ok(())
}

// Parks the task for ns nanoseconds (time.sleep, which imports os).
@builtin fn pause_ns(ns: int)
// A word of the system's randomness, for names nobody can guess.
@builtin fn entropy() -> u64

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
    /// The owning user's id.
    pub uid: int
    /// The owning group's id.
    pub gid: int
    /// How many names the file has: above 1 for a file with hard
    /// links.
    pub nlink: int
    /// The file's number on its device. Two paths with the same
    /// inode and device are the same file.
    pub inode: u64
    /// The device the file is on.
    pub device: u64
    /// Last access, in nanoseconds since the Unix epoch.
    pub accessed: int
    /// Last change of the file's metadata (owner, mode, links) or
    /// data, in nanoseconds since the Unix epoch.
    pub changed: int
    /// The size the file system prefers for reads and writes.
    pub block_size: int
    /// The storage the file takes, in bytes: less than size for a
    /// file with holes.
    pub allocated: size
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

/// Gives a path to a user and a group, by id; -1 leaves one as it is.
/// A symbolic link is followed. Only a privileged process may give a
/// file away: anyone else gets Permission, as a value. Windows has no
/// numeric owners: the uid and gid of a FileInfo are -1 there, leaving
/// a file as it is (-1) succeeds, and any id is Permission.
@builtin pub fn chown(path: string, uid: int, gid: int) -> Result[(), io.Error]
/// chown of the path itself: a symbolic link is changed and not
/// followed.
@builtin pub fn lchown(path: string, uid: int, gid: int) -> Result[(), io.Error]
/// Creates a named pipe with the given permission bits, less the
/// umask; something already at path is an error. Windows keeps no
/// named pipes among its files: there it fails, "not supported".
@builtin pub fn mkfifo(path: string, mode: int) -> Result[(), io.Error]
// mkdir that fails when anything is at path.
@builtin fn mkdir_new(path: string, mode: int) -> Result[(), io.Error]
/// Makes the names in a directory durable: after a file is created,
/// renamed or removed in it, the change survives a crash once this
/// returns. A file system with nothing to sync for a directory
/// counts as success.
@builtin pub fn sync_dir(path: string) -> Result[(), io.Error]

/// Whether anything exists at path.
pub fn exists(path: string) -> bool {
    return match stat(path) {
        Ok(_)  => true
        Err(_) => false
    }
}

/// The names in a directory, sorted, without . and ..
@builtin pub fn list_dir(path: string) -> Result[List[string], io.Error]

/// What a directory entry is.
pub enum EntryKind {
    /// A regular file.
    File
    /// A directory.
    Dir
    /// A symbolic link, whatever it points at.
    Link
    /// A named pipe.
    Fifo
    /// A socket.
    Socket
    /// A character device, such as a terminal.
    CharDevice
    /// A block device, such as a disk.
    BlockDevice
    /// The entry went away, or could not be examined, between being
    /// listed and being asked about.
    Unknown
}

/// One entry of a directory: its name, without the directory's path,
/// and what it is.
pub struct DirEntry {
    /// The entry's name.
    pub name: string
    /// What the entry is. A symbolic link is a Link: it is not
    /// followed.
    pub kind: EntryKind
}

@builtin fn read_dir_raw(path: string) -> Result[(List[string], List[u8]), io.Error]

/// The entries of a directory, sorted by name, without . and .., each
/// with its kind. The kind comes from the directory itself where the
/// file system records it there, which the common ones do, so a
/// listing costs no stat per entry; where it does not, the entries
/// are examined one by one, links not followed.
pub fn read_dir(path: string) -> Result[List[DirEntry], io.Error] {
    let (names, kinds) = read_dir_raw(path)?
    var out = List[DirEntry].with_capacity(names.len())
    for i in 0..names.len() {
        out.push(DirEntry{ name: names[i].copy(), kind: EntryKind.from_ordinal(kinds[i]) or EntryKind.Unknown })
    }
    return Ok(out)
}
/// Creates a directory; an existing directory is not an error.
@builtin pub fn mkdir(path: string) -> Result[(), io.Error]
/// Sets a file's permission bits, as chmod(2): 0o644, 0o755.
@builtin pub fn chmod(path: string, mode: int) -> Result[(), io.Error]
/// Removes an empty directory.
@builtin pub fn rmdir(path: string) -> Result[(), io.Error]
/// Moves src to dst, as rename(2). Both must be on one file system.
///
/// A file already at dst is replaced in one step: at every moment,
/// and after a crash, dst names either the old file or the new one
/// whole, never neither and never a mixture, and a program that has
/// the old file open goes on reading the old file. That is what makes
/// "write a new file beside it, then rename over it" the way to
/// change a file safely (write_file_atomic). A directory replaces
/// only an empty directory; a file never replaces a directory. The
/// rename is durable once sync_dir of the directory returns.
@builtin pub fn rename(src: string, dst: string) -> Result[(), io.Error]
/// The current directory, absolute; "" if the system cannot tell.
@builtin pub fn cwd() -> string
/// Makes path the current directory of the whole process, every task
/// included.
@builtin pub fn chdir(path: string) -> Result[(), io.Error]

/// Creates a directory and every missing parent.
pub fn mkdir_all(path: string) -> Result[(), io.Error] {
    if path.len() == 0 || exists(path) { return Ok(()) }
    match last_separator(path) {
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

/// The directory for temporary files: $TMPDIR when it is set; else
/// /tmp, or on Windows what %TEMP% or %TMP% names.
pub fn temp_dir() -> string {
    return env("TMPDIR") or system_temp_dir()
}

// A name made from pattern: its last * replaced by sixteen hex digits
// of the system's randomness, which are appended when it has none.
fn temp_name(pattern: string) -> string {
    var sb = strbuf()
    let star = strings.last_index(pattern, "*")
    match star {
        Some(i) => sb.push(pattern[..i])
        None    => sb.push(pattern)
    }
    var x = entropy()
    for _ in 0..size(16) {
        sb.push_byte("0123456789abcdef"[size(x & 15)])
        x >>= 4
    }
    if let Some(i) = star { sb.push(pattern[i + 1..]) }
    return sb.into_string()
}

fn temp_parent(dir: string) -> string {
    if dir.len() == 0 { return temp_dir() }
    return dir.copy()
}

fn is_exists(e: io.Error) -> bool {
    return match e {
        // EEXIST is 17 on every system this runs on.
        Other(code) => code == 17
        _           => false
    }
}

/// Creates a new file in dir ("" for temp_dir()) for reading and
/// writing, with a name nobody could have guessed, and returns it with
/// its path. The name is pattern with its last * replaced by random
/// hex digits, or with them appended: "upload-*.part". The file is
/// created with create_new and mode 0o600, so it is never one that
/// was already there and nobody else can open it. The caller removes
/// it.
pub fn create_temp(dir: string, pattern: string) -> Result[(File, string), io.Error] {
    let parent = temp_parent(dir)
    var o = open_options()
    o.read = true
    o.write = true
    o.create_new = true
    o.mode = 0o600
    var tries = 0
    loop {
        let path = parent + "/" + temp_name(pattern)
        match open_with(path, o) {
            Ok(f)  => return Ok((f, path))
            Err(e) => {
                tries += 1
                if !is_exists(e) || tries >= 100 { return Err(e) }
            }
        }
    }
}

/// Creates a new directory in dir ("" for temp_dir()) with mode 0o700
/// and a name made as create_temp makes one, and returns its path.
/// The caller removes it (remove_all).
pub fn mkdir_temp(dir: string, pattern: string) -> Result[string, io.Error] {
    let parent = temp_parent(dir)
    var tries = 0
    loop {
        let path = parent + "/" + temp_name(pattern)
        match mkdir_new(path, 0o700) {
            Ok(_)  => return Ok(path)
            Err(e) => {
                tries += 1
                if !is_exists(e) || tries >= 100 { return Err(e) }
            }
        }
    }
}

// The directory part of a path, "." when it has none.
fn dir_of(path: string) -> string {
    return match strings.last_index(path, "/") {
        Some(i) => if i == 0 { "/" } else { path[..i].copy() }
        None    => "."
    }
}

/// Writes data as the whole file at path so that the file is, at
/// every moment and after a crash at any moment, either what it was
/// before or all of data: never empty, never a part.
///
/// The data goes to a new file beside path (same directory, a random
/// name ending in .tmp, created with create_new), which is synced,
/// given the mode of the file it replaces (0o644, less the umask, for
/// a new one), and renamed over path; then the directory is synced so
/// that the rename itself survives a crash. A reader that opens path
/// meanwhile gets the old file or the new one, whole. When anything
/// fails the temporary file is removed and path is as it was. A
/// symbolic link at path is replaced by the file, not written
/// through. After a crash a leftover *.tmp file may remain beside
/// path; it is never mistaken for it.
pub fn write_file_atomic(path: string, data: string) -> Result[(), io.Error] {
    return write_file_atomic_mode(path, data, -1)
}

/// write_file_atomic with the permission bits of the file given
/// instead of taken from the file it replaces: 0o600 for a secret.
pub fn write_file_atomic_mode(path: string, data: string, mode: int) -> Result[(), io.Error] {
    let dir = dir_of(path)
    let base = match strings.last_index(path, "/") {
        Some(i) => path[i + 1..].copy()
        None    => path.copy()
    }
    let (f, tmp) = create_temp(dir, "." + base + ".*.tmp")?
    var want = mode
    if want < 0 {
        want = match stat(path) {
            Ok(info) => info.mode
            Err(_)   => -1
        }
    }
    let done = finish_atomic(f, tmp, path, dir, data, want)
    if let Err(_) = done { discard remove(tmp) }
    return done
}

fn finish_atomic(f: own File, tmp: string, path: string, dir: string, data: string, mode: int) -> Result[(), io.Error] {
    f.write(data)?
    // The mode before the rename: the file never appears under its
    // name with the wrong one. A new file gets what create would
    // have given it, 0o644 less the umask, by being created so.
    if mode >= 0 {
        chmod(tmp, mode)?
    } else {
        widen(tmp)?
    }
    f.sync()?
    f.close()
    rename(tmp, path)?
    return sync_dir(dir)
}

// Gives the temporary file, created 0o600, the mode a file created
// by create would have: a file is created beside it to learn what the
// umask leaves of 0o644.
fn widen(tmp: string) -> Result[(), io.Error] {
    let probe = tmp + ".mode"
    var o = open_options()
    o.write = true
    o.create_new = true
    let p = open_with(probe, o)?
    let info = p.stat()
    p.close()
    discard remove(probe)
    return chmod(tmp, info?.mode)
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
        None    => { }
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
