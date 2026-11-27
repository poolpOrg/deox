// SQLite, as a driver for `sql`: a binding to the system's libsqlite3
// through the FFI. A program that imports it links libsqlite3; one
// that does not, does not.
//
//   let db = sqlite.open("app.db")?            // created when missing
//   let mem = sqlite.open_memory()?
//   mut o = sqlite.options()
//   o.read_only = true
//   let ro = sqlite.open_with("app.db", o)?
//   sqlite.enable_wal(db)?
//
// What `open` returns is a sql.Conn; everything is done through that.
// Parameters are `?`, `?NNN`, `:name`, `@name` or `$name`. An integer
// column comes back as Int, a real as Float, text as Text, a blob as
// Blob and NULL as Null: SQLite types values, not columns. A Bool is
// stored as 0 or 1, a Decimal as its exact text and a Time as RFC 3339
// text, and Row.decimal and Row.time read them back.
//
// A statement holds its connection: the database is closed when the
// Conn and every Rows and Stmt made from it are gone, statements
// first, so nothing can use a handle the library has freed. A text of
// more than one statement is refused rather than run in part.
//
// SQLite does its work inside the call. A statement that runs for
// long keeps its thread and not its worker: the runtime gives the
// worker's queues to another thread after a hundred microseconds when
// tasks are waiting (SPEC §6.2), so timers, sockets and other tasks go
// on beside it, on one worker as on many. What a long statement still
// holds is its connection: a second task that wants the database opens
// its own. A _ctx call bounds a statement, and does not depend on
// another task to do it: the library itself asks the context every few
// hundred steps of the statement (sqlite3_progress_handler) and stops
// with an error of kind Cancelled once it is cancelled or past its
// deadline, within a millisecond or so. A watcher task calling
// sqlite3_interrupt would add a task and a channel to every call and
// could stop the statement after the one it watched, so there is none.
// A database locked by another connection is waited for up to the busy
// timeout and is then an error of kind Busy.

import "context"
import "ffi"
import "sql"
import "time"

link "sqlite3"

@c struct sqlite3 { }
@c struct sqlite3_stmt { }

extern "c" fn sqlite3_libversion() -> *ffi.c_char
extern "c" fn sqlite3_open_v2(filename: *ffi.c_char, db: *mut *mut sqlite3, flags: ffi.c_int, vfs: *ffi.c_char) -> ffi.c_int
extern "c" fn sqlite3_close_v2(db: *mut sqlite3) -> ffi.c_int
extern "c" fn sqlite3_extended_result_codes(db: *mut sqlite3, on: ffi.c_int) -> ffi.c_int
extern "c" fn sqlite3_extended_errcode(db: *mut sqlite3) -> ffi.c_int
extern "c" fn sqlite3_errmsg(db: *mut sqlite3) -> *ffi.c_char
extern "c" fn sqlite3_errstr(code: ffi.c_int) -> *ffi.c_char
extern "c" fn sqlite3_busy_timeout(db: *mut sqlite3, ms: ffi.c_int) -> ffi.c_int
extern "c" fn sqlite3_progress_handler(db: *mut sqlite3, steps: ffi.c_int, callback: extern "c" fn(*ffi.c_void) -> ffi.c_int, arg: *ffi.c_void)
extern "c" fn sqlite3_changes(db: *mut sqlite3) -> ffi.c_int
extern "c" fn sqlite3_last_insert_rowid(db: *mut sqlite3) -> i64
extern "c" fn sqlite3_prepare_v2(db: *mut sqlite3, sql: *ffi.c_char, n: ffi.c_int, stmt: *mut *mut sqlite3_stmt, tail: *mut *ffi.c_char) -> ffi.c_int
extern "c" fn sqlite3_finalize(stmt: *mut sqlite3_stmt) -> ffi.c_int
extern "c" fn sqlite3_reset(stmt: *mut sqlite3_stmt) -> ffi.c_int
extern "c" fn sqlite3_clear_bindings(stmt: *mut sqlite3_stmt) -> ffi.c_int
extern "c" fn sqlite3_step(stmt: *mut sqlite3_stmt) -> ffi.c_int
extern "c" fn sqlite3_bind_parameter_count(stmt: *mut sqlite3_stmt) -> ffi.c_int
extern "c" fn sqlite3_bind_parameter_index(stmt: *mut sqlite3_stmt, name: *ffi.c_char) -> ffi.c_int
extern "c" fn sqlite3_bind_null(stmt: *mut sqlite3_stmt, i: ffi.c_int) -> ffi.c_int
extern "c" fn sqlite3_bind_int64(stmt: *mut sqlite3_stmt, i: ffi.c_int, v: i64) -> ffi.c_int
extern "c" fn sqlite3_bind_double(stmt: *mut sqlite3_stmt, i: ffi.c_int, v: f64) -> ffi.c_int
extern "c" fn sqlite3_bind_zeroblob(stmt: *mut sqlite3_stmt, i: ffi.c_int, n: ffi.c_int) -> ffi.c_int

// The last argument of these two is a pointer to a destructor, or one
// of two values that are not pointers: 0, "the bytes outlive the
// statement", and -1, "copy them now" (SQLITE_TRANSIENT), which is the
// one used here. It is declared as the integer of a pointer's size so
// that -1 can be written.
extern "c" fn sqlite3_bind_text(stmt: *mut sqlite3_stmt, i: ffi.c_int, data: *ffi.c_void, n: ffi.c_int, destructor: offset) -> ffi.c_int
extern "c" fn sqlite3_bind_blob(stmt: *mut sqlite3_stmt, i: ffi.c_int, data: *ffi.c_void, n: ffi.c_int, destructor: offset) -> ffi.c_int
extern "c" fn sqlite3_column_count(stmt: *mut sqlite3_stmt) -> ffi.c_int
extern "c" fn sqlite3_column_name(stmt: *mut sqlite3_stmt, i: ffi.c_int) -> *ffi.c_char
extern "c" fn sqlite3_column_type(stmt: *mut sqlite3_stmt, i: ffi.c_int) -> ffi.c_int
extern "c" fn sqlite3_column_int64(stmt: *mut sqlite3_stmt, i: ffi.c_int) -> i64
extern "c" fn sqlite3_column_double(stmt: *mut sqlite3_stmt, i: ffi.c_int) -> f64
extern "c" fn sqlite3_column_text(stmt: *mut sqlite3_stmt, i: ffi.c_int) -> *ffi.c_void
extern "c" fn sqlite3_column_blob(stmt: *mut sqlite3_stmt, i: ffi.c_int) -> *ffi.c_void
extern "c" fn sqlite3_column_bytes(stmt: *mut sqlite3_stmt, i: ffi.c_int) -> ffi.c_int

let sqlite_row: int = 100
let sqlite_done: int = 101
let transient: offset = -1

let open_readonly: int = 0x1
let open_readwrite: int = 0x2
let open_create: int = 0x4
let open_uri: int = 0x40
let open_memory_flag: int = 0x80
// One connection may be stepped by whichever worker thread its task
// is on: the library takes its mutex around every call.
let open_fullmutex: int = 0x10000

/// The version of the SQLite library the program is linked with, as
/// "3.45.1".
pub fn version() -> string {
    unsafe {
        return ffi.from_cstring(sqlite3_libversion())
    }
}

// ---------------------------------------------------------------------
// Owned handles

// An open database. Closing waits for its statements: each holds a
// counted handle on this, so the library is asked to close only after
// the last of them is finalized.
struct Db {
    raw: *mut sqlite3
}

fn (d: own Db) drop() {
    unsafe {
        if d.raw != nil { discard sqlite3_close_v2(d.raw) }
    }
}

fn kind_of(code: int) -> sql.Kind {
    // The low byte is the primary result code.
    return match code & 0xFF {
        19    => sql.Kind.Constraint
        5 | 6 => sql.Kind.Busy
        9     => sql.Kind.Cancelled
        _     => sql.Kind.Database
    }
}

// The error the library holds for the last call on db.
fn (d: Db) error() -> sql.Error {
    unsafe {
        let code = int(sqlite3_extended_errcode(d.raw))
        return sql.Error{ kind: kind_of(code), code: code, state: "", text: ffi.from_cstring(sqlite3_errmsg(d.raw)) }
    }
}

struct Connection {
    db: ref Db
}

struct Statement {
    db: ref Db
    raw: *mut sqlite3_stmt
    changes: i64
    last_id: i64
}

fn (s: own Statement) drop() {
    unsafe {
        if s.raw != nil { discard sqlite3_finalize(s.raw) }
    }
}

// Whether what follows a statement in its text is nothing: spaces,
// semicolons and comments.
fn only_trivia(rest: string) -> bool {
    mut i: size = 0
    let n = rest.len()
    while i < n {
        let b = rest[i]
        if b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == ';' {
            i += 1
        } else if b == '-' && i + 1 < n && rest[i + 1] == '-' {
            while i < n && rest[i] != '\n' { i += 1 }
        } else if b == '/' && i + 1 < n && rest[i + 1] == '*' {
            i += 2
            while i + 1 < n && !(rest[i] == '*' && rest[i + 1] == '/') { i += 1 }
            if i + 1 >= n { return false }
            i += 2
        } else {
            return false
        }
    }
    return true
}

fn has_nul(s: string) -> bool {
    for i in 0..s.len() {
        if s[i] == 0 { return true }
    }
    return false
}

fn (c: inout Connection) prepare(query: string) -> Result[sql.DriverStmt, sql.Error] {
    if has_nul(query) { return Err(sql.error(sql.Kind.Arguments, "the query holds a NUL byte")) }
    if query.len() > 0x3FFFFFFF { return Err(sql.error(sql.Kind.Arguments, "the query is too long")) }
    let text = ffi.to_cstring(query)
    unsafe {
        mut raw: *mut sqlite3_stmt = nil
        mut tail: *ffi.c_char = nil
        let rc = sqlite3_prepare_v2(c.db.raw, text.ptr(), ffi.c_int(-1), &raw, &tail)
        if int(rc) != 0 { return Err(c.db.error()) }
        // The statement owns raw from here: an early return frees it.
        let st = Statement{ db: c.db.copy(), raw: raw, changes: 0, last_id: 0 }
        if raw == nil { return Err(sql.error(sql.Kind.Arguments, "the query holds no statement")) }
        if tail != nil && !only_trivia(ffi.from_cstring(tail)) {
            return Err(sql.error(sql.Kind.Arguments, "the query holds more than one statement; run them one at a time"))
        }
        return Ok(st)
    }
}

fn (s: Statement) param_count() -> size {
    unsafe {
        return size(sqlite3_bind_parameter_count(s.raw))
    }
}

fn (s: Statement) param_index(name: string) -> Option[size] {
    if has_nul(name) { return None }
    let prefixes = ":@$"
    for k in 0..prefixes.len() {
        let full = ffi.to_cstring(prefixes[k..k + 1] + name)
        unsafe {
            let i = int(sqlite3_bind_parameter_index(s.raw, full.ptr()))
            if i > 0 { return Some(size(i) - 1) }
        }
    }
    return None
}

fn (s: inout Statement) bind_bytes(at: ffi.c_int, data: string, text: bool) -> ffi.c_int {
    unsafe {
        if data.len() == 0 {
            // A nil pointer would bind NULL, and the empty string has no
            // bytes to point at.
            if !text { return sqlite3_bind_zeroblob(s.raw, at, ffi.c_int(0)) }
            let empty = ffi.to_cstring("")
            return sqlite3_bind_text(s.raw, at, ffi.as_void[ffi.c_char](empty.ptr()), ffi.c_int(0), transient)
        }
        if text { return sqlite3_bind_text(s.raw, at, ffi.string_data(data), ffi.c_int(data.len()), transient) }
        return sqlite3_bind_blob(s.raw, at, ffi.string_data(data), ffi.c_int(data.len()), transient)
    }
}

fn (s: inout Statement) bind(i: size, v: sql.Value) -> Result[(), sql.Error] {
    let at = ffi.c_int(i + 1)
    match v {
        Text(t) => {
            if t.len() > 0x3FFFFFFF { return Err(sql.error(sql.Kind.Arguments, "a text of a gigabyte or more")) }
        }
        Blob(b) => {
            if b.len() > 0x3FFFFFFF { return Err(sql.error(sql.Kind.Arguments, "a blob of a gigabyte or more")) }
        }
        _       => { }
    }
    unsafe {
        let rc = match v {
            Null       => sqlite3_bind_null(s.raw, at)
            Bool(b)    => sqlite3_bind_int64(s.raw, at, i64(b))
            Int(n)     => sqlite3_bind_int64(s.raw, at, n)
            Float(f)   => sqlite3_bind_double(s.raw, at, f)
            Text(t)    => s.bind_bytes(at, t, true)
            Blob(b)    => s.bind_bytes(at, b, false)
            Decimal(d) => s.bind_bytes(at, f"{d}", true)
            Time(t)    => s.bind_bytes(at, t.format(), true)
        }
        if int(rc) != 0 { return Err(s.db.error()) }
    }
    return Ok(())
}

// Whether the context is done, asked without waiting: its flag, and
// its deadline against the clock, since the task that would set the
// flag when the deadline passes may not get to run while this one is
// inside the library.
fn expired(c: context.Context) -> bool {
    if c.is_done() { return true }
    return match c.remaining() {
        Some(left) => left.nanos() == 0
        None       => false
    }
}

// What SQLite calls every few hundred steps of a running statement:
// anything but zero stops the statement with SQLITE_INTERRUPT.
fn on_progress(arg: *ffi.c_void) -> ffi.c_int {
    unsafe {
        let c = ffi.as_ptr[context.Context](arg)
        if expired(*c) { return ffi.c_int(1) }
    }
    return ffi.c_int(0)
}

fn (s: inout Statement) step(ctx: Option[context.Context]) -> Result[bool, sql.Error] {
    mut rc = 0
    match ctx {
        Some(c) => {
            if expired(c) { return Err(sql.error(sql.Kind.Cancelled, "the context was done before the statement ran")) }
            // The library asks the context itself as it works: no
            // other task has to run for the statement to stop.
            mut watched = c.copy()
            unsafe {
                sqlite3_progress_handler(s.db.raw, ffi.c_int(500), on_progress, ffi.as_void[context.Context](&watched))
                rc = int(sqlite3_step(s.raw))
                sqlite3_progress_handler(s.db.raw, ffi.c_int(0), on_progress, nil)
            }
        }
        None    => {
            unsafe {
                rc = int(sqlite3_step(s.raw))
            }
        }
    }
    if rc == sqlite_row { return Ok(true) }
    if rc == sqlite_done {
        unsafe {
            s.changes = i64(sqlite3_changes(s.db.raw))
            s.last_id = sqlite3_last_insert_rowid(s.db.raw)
        }
        return Ok(false)
    }
    mut e = s.db.error()
    if rc & 0xFF == 9 { e.text = "interrupted: the context was done" }
    return Err(e)
}

fn (s: Statement) column_count() -> size {
    unsafe {
        return size(sqlite3_column_count(s.raw))
    }
}

fn (s: Statement) column_name(i: size) -> string {
    unsafe {
        let p = sqlite3_column_name(s.raw, ffi.c_int(i))
        if p == nil { return "" }
        return ffi.from_cstring(p)
    }
}

fn (s: Statement) column(i: size) -> sql.Value {
    let at = ffi.c_int(i)
    unsafe {
        let kind = int(sqlite3_column_type(s.raw, at))
        if kind == 1 { return sql.Value.Int(sqlite3_column_int64(s.raw, at)) }
        if kind == 2 { return sql.Value.Float(sqlite3_column_double(s.raw, at)) }
        if kind == 3 {
            // The pointer first: asking for the size before it may be
            // answered for another encoding.
            let p = sqlite3_column_text(s.raw, at)
            let n = size(sqlite3_column_bytes(s.raw, at))
            if p == nil || n == 0 { return sql.Value.Text("") }
            return sql.Value.Text(ffi.string_from(p, n))
        }
        if kind == 4 {
            let p = sqlite3_column_blob(s.raw, at)
            let n = size(sqlite3_column_bytes(s.raw, at))
            if p == nil || n == 0 { return sql.Value.Blob("") }
            return sql.Value.Blob(ffi.string_from(p, n))
        }
        return sql.Value.Null
    }
}

fn (s: inout Statement) reset() {
    unsafe {
        discard sqlite3_reset(s.raw)
        discard sqlite3_clear_bindings(s.raw)
    }
}

fn (s: Statement) result() -> sql.ExecResult {
    return sql.ExecResult{ rows_affected: s.changes, last_insert_id: s.last_id }
}

// ---------------------------------------------------------------------
// Opening

/// How a database is opened.
pub struct Options {
    /// Open for reading only; writes are errors.
    pub read_only: bool
    /// Create the file when it does not exist. Ignored when read_only.
    pub create: bool
    /// The path is a URI, `file:app.db?mode=ro&cache=shared`, with
    /// SQLite's own query parameters.
    pub uri: bool
    /// A database in memory, gone with its connection; the path only
    /// names it.
    pub memory: bool
    /// How long a statement waits for a database another connection
    /// has locked before it fails with an error of kind Busy.
    pub busy_timeout: time.Duration
    /// Enforce foreign keys, which SQLite leaves off unless asked.
    pub foreign_keys: bool
}

/// The options `open` uses: read and write, create when missing, wait
/// five seconds for a lock, enforce foreign keys.
pub fn options() -> Options {
    return Options{ read_only: false, create: true, uri: false, memory: false, busy_timeout: time.seconds(5), foreign_keys: true }
}

/// Opens the database file at path, creating it when it does not
/// exist.
pub fn open(path: string) -> Result[sql.Conn, sql.Error] {
    return open_with(path, options())
}

/// Opens a new, empty database in memory.
pub fn open_memory() -> Result[sql.Conn, sql.Error] {
    mut o = options()
    o.memory = true
    return open_with(":memory:", o)
}

/// Opens a database as the options say.
pub fn open_with(path: string, o: Options) -> Result[sql.Conn, sql.Error] {
    if has_nul(path) { return Err(sql.error(sql.Kind.Arguments, "the path holds a NUL byte")) }
    mut flags = open_fullmutex
    if o.read_only {
        flags = flags | open_readonly
    } else {
        flags = flags | open_readwrite
        if o.create { flags = flags | open_create }
    }
    if o.uri { flags = flags | open_uri }
    if o.memory { flags = flags | open_memory_flag }
    let name = ffi.to_cstring(path)
    unsafe {
        mut raw: *mut sqlite3 = nil
        let rc = sqlite3_open_v2(name.ptr(), &raw, ffi.c_int(flags), nil)
        // Even a failed open may return a handle, to ask for the error
        // and to close: db owns it from here.
        let db = Db{ raw: raw }
        if int(rc) != 0 {
            if raw == nil { return Err(sql.error(sql.Kind.Connection, "out of memory")) }
            mut e = db.error()
            e.kind = sql.Kind.Connection
            return Err(e)
        }
        discard sqlite3_extended_result_codes(raw, ffi.c_int(1))
        mut ms = o.busy_timeout.millis()
        if ms < 0 { ms = 0 }
        if ms > 0x7FFFFFFF { ms = 0x7FFFFFFF }
        discard sqlite3_busy_timeout(raw, ffi.c_int(ms))
        let conn = sql.connect(Connection{ db: ref db })
        if o.foreign_keys { discard conn.exec("PRAGMA foreign_keys = ON", [])? }
        return Ok(conn)
    }
}

/// Switches the database to write-ahead logging, in which readers do
/// not block the writer nor the writer the readers, and which stays
/// on in the file. An error when the database cannot (one in memory).
pub fn enable_wal(db: sql.Conn) -> Result[(), sql.Error] {
    let row = db.query_row("PRAGMA journal_mode = WAL", [])?
    let mode = row.text(0)?
    if mode != "wal" { return Err(sql.error(sql.Kind.Database, f"the journal mode is {mode}, not wal")) }
    return Ok(())
}
