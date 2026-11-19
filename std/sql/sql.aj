// A small interface to SQL databases, the same over every driver:
// queries with parameters, rows with typed columns, prepared
// statements, transactions that cannot be left open, errors as values.
// A driver is another package: `sqlite` binds the system's SQLite,
// `postgres` speaks PostgreSQL's protocol. Each has an `open` that
// returns the Conn of this package.
//
//   let db = sqlite.open("app.db")?
//   db.exec("create table if not exists item (id integer primary key, name text, price text)", [])?
//   db.exec("insert into item (name, price) values (?, ?)", [sql.text(name), sql.decimal(price)])?
//   var rows = db.query("select id, name from item where name like ?", [sql.text("a%")])?
//   while let Some(row) = rows.next()? {
//       print(f"{row.int(0)?} {row.text(1)?}")
//   }
//   db.transaction(fn(tx) {
//       tx.exec("update item set price = ? where id = ?", [sql.decimal(p), sql.int(id)])?
//       return Ok(())
//   })?
//
// A value never becomes part of the text of a query. The text is
// written by the programmer, with `?` (or the driver's `$1`, `:name`)
// where a value goes, and the values travel beside it, each bound by
// its type; no function here takes a query assembled from data, and
// none offers to quote one. That is what keeps SQL injection out: do
// not build query text from input.
//
// A Conn is one connection, used by one task at a time. It keeps the
// statements it has prepared, by their text, so a query run again is
// not parsed again. A transaction is a Tx: committed when the function
// given to `transaction` returns Ok, rolled back when it returns Err,
// and rolled back when the Tx is dropped any other way, an early
// return or a panic included.
//
// A call into a database may take long. The _ctx forms take a
// context: when it is cancelled or its deadline passes, the driver
// stops the statement and the call returns an error of kind
// Cancelled.

import "context"
import dec "decimal"
import "strings"
import clock "time"

/// A value that goes into a query or comes out of a row.
pub enum Value {
    /// SQL's NULL.
    Null
    /// A boolean; an integer 0 or 1 where the database has none.
    Bool(v: bool)
    /// An integer.
    Int(v: i64)
    /// A float.
    Float(v: f64)
    /// Text.
    Text(v: string)
    /// Bytes that are not text.
    Blob(v: string)
    /// An exact decimal number; text where the database has none.
    Decimal(v: dec.Decimal)
    /// An instant; RFC 3339 text where the database has none.
    Time(v: clock.Date)
}

/// The value NULL.
pub fn null() -> Value { return Value.Null }

/// An integer value.
pub fn int(v: int) -> Value { return Value.Int(i64(v)) }

/// An integer value from an i64.
pub fn int64(v: i64) -> Value { return Value.Int(v) }

/// A float value.
pub fn float(v: f64) -> Value { return Value.Float(v) }

/// A boolean value.
pub fn bool(v: bool) -> Value { return Value.Bool(v) }

/// A text value.
pub fn text(v: string) -> Value { return Value.Text(v.copy()) }

/// A value of bytes.
pub fn blob(v: string) -> Value { return Value.Blob(v.copy()) }

/// A decimal value.
pub fn decimal(v: dec.Decimal) -> Value { return Value.Decimal(v) }

/// A value that is an instant.
pub fn time(v: clock.Date) -> Value { return Value.Time(v.copy()) }

/// A text value, or NULL for None.
pub fn opt_text(v: Option[string]) -> Value {
    return match v {
        Some(s) => Value.Text(s.copy())
        None    => Value.Null
    }
}

/// An integer value, or NULL for None.
pub fn opt_int(v: Option[int]) -> Value {
    return match v {
        Some(n) => Value.Int(i64(n))
        None    => Value.Null
    }
}

/// A parameter given by name.
pub struct Named {
    /// The name as the query writes it, without its `:`, `@` or `$`.
    pub name: string
    /// What it is bound to.
    pub value: Value
}

/// The parameter called name, bound to value.
pub fn named(name: string, value: own Value) -> Named {
    return Named{ name: name.copy(), value: value }
}

/// What kind of failure an Error is, whatever the driver.
pub enum Kind {
    /// The database refused the statement: a syntax error, a missing
    /// table, anything the code and text say.
    Database
    /// A constraint was violated: unique, foreign key, not null, check.
    Constraint
    /// The database is locked or busy, and stayed so past the timeout.
    Busy
    /// The context was cancelled or its deadline passed.
    Cancelled
    /// The connection is closed or was lost.
    Connection
    /// The arguments do not fit the statement: too many, too few, a
    /// name it does not have.
    Arguments
    /// A column is not of the type asked for, or does not exist.
    Column
    /// A query that must return a row returned none.
    NoRows
}

/// The kind as a word: "constraint", "busy", "norows".
pub fn (k: Kind) format() -> string {
    return match k {
        Database   => "database"
        Constraint => "constraint"
        Busy       => "busy"
        Cancelled  => "cancelled"
        Connection => "connection"
        Arguments  => "arguments"
        Column     => "column"
        NoRows     => "norows"
    }
}

/// A failure, as a value.
pub struct Error {
    /// What kind of failure, the same over every driver.
    pub kind: Kind
    /// The driver's own code: SQLite's extended result code; 0 when
    /// the driver has none.
    pub code: int
    /// The five characters of the SQLSTATE where the database gives
    /// one ("23505" for a unique violation in PostgreSQL), else "".
    pub state: string
    /// The database's message, or this package's.
    pub text: string
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    if e.state.len() > 0 { return f"sql: {e.text} (SQLSTATE {e.state})" }
    if e.code != 0 { return f"sql: {e.text} (code {e.code})" }
    return f"sql: {e.text}"
}

/// An Error of this kind with this text, for a driver or a caller to
/// return.
pub fn error(kind: Kind, text: string) -> Error {
    return Error{ kind: kind, code: 0, state: "", text: text.copy() }
}

/// What a statement that returns no rows did.
pub struct ExecResult {
    /// The rows inserted, updated or deleted.
    pub rows_affected: i64
    /// The id the database gave the last row inserted, where it gives
    /// one (SQLite's rowid); else 0.
    pub last_insert_id: i64
}

// ---------------------------------------------------------------------
// What a driver provides

/// One connection, as a driver implements it. A program does not call
/// these: it uses the Conn that the driver's `open` returns.
pub interface DriverConn {
    /// Compiles a statement.
    fn prepare(inout, query: string) -> Result[DriverStmt, Error]
}

/// One prepared statement, as a driver implements it. Dropping it
/// frees what the database holds for it.
pub interface DriverStmt {
    /// How many parameters the statement takes.
    fn param_count() -> size
    /// The position, from 0, of the parameter with this name.
    fn param_index(name: string) -> Option[size]
    /// Binds parameter i, from 0.
    fn bind(inout, i: size, v: Value) -> Result[(), Error]
    /// Runs the statement to its next row: true when there is one,
    /// false when it has finished. With a context, gives up when it is
    /// done.
    fn step(inout, ctx: Option[context.Context]) -> Result[bool, Error]
    /// How many columns a row has.
    fn column_count() -> size
    /// The name of column i.
    fn column_name(i: size) -> string
    /// Column i of the current row.
    fn column(i: size) -> Value
    /// Makes the statement ready to run again, its parameters unbound.
    fn reset(inout)
    /// What the statement did, once step has returned false.
    fn result() -> ExecResult
}

// ---------------------------------------------------------------------
// Connections

// A statement and whether a Rows is walking it.
struct Cached {
    stmt: DriverStmt
    busy: bool
}

struct State {
    driver: DriverConn
    cache: Map[string, ref mut Cached]
    cache_limit: size
    // How many transactions and savepoints are open, one inside
    // another.
    depth: int
    closed: bool
}

/// A connection to a database.
pub struct Conn {
    state: ref mut State
}

/// The Conn over a driver's connection: what a driver's `open` calls.
pub fn connect(driver: own DriverConn) -> Conn {
    return Conn{ state: ref mut State{ driver: driver, cache: Map[string, ref mut Cached](), cache_limit: 64, depth: 0, closed: false } }
}

fn closed_error() -> Error {
    return error(Kind.Connection, "the connection is closed")
}

// The statement for a query: the cached one when it is free, else a
// new one, cached when there is room.
fn (s: inout State) statement(query: string) -> Result[ref mut Cached, Error] {
    if s.closed { return Err(closed_error()) }
    if let Some(c) = s.cache.get(query) {
        if !c.busy { return Ok(c.copy()) }
        // A Rows is still on it: this run gets a statement of its own.
        return Ok(ref mut Cached{ stmt: s.driver.prepare(query)?, busy: false })
    }
    let made = ref mut Cached{ stmt: s.driver.prepare(query)?, busy: false }
    if s.cache_limit > 0 {
        // Full: start over. The statements a Rows or a Stmt still holds
        // live on until it lets go.
        if s.cache.len() >= s.cache_limit { s.cache.clear() }
        s.cache.insert(query.copy(), made.copy())
    }
    return Ok(made)
}

fn bind_all(c: ref mut Cached, args: []Value) -> Result[(), Error] {
    c.stmt.reset()
    let want = c.stmt.param_count()
    if args.len() != want { return Err(error(Kind.Arguments, f"the statement takes {want} parameters and {args.len()} were given")) }
    for i in 0..args.len() { c.stmt.bind(i, args[i])? }
    return Ok(())
}

fn bind_named(c: ref mut Cached, args: []Named) -> Result[(), Error] {
    c.stmt.reset()
    let want = c.stmt.param_count()
    var bound = List[bool].filled(want, false)
    for i in 0..args.len() {
        let at = c.stmt.param_index(args[i].name) or return Err(error(Kind.Arguments, f"the statement has no parameter named {args[i].name}"))
        if at >= want || bound[at] { return Err(error(Kind.Arguments, f"the parameter {args[i].name} is given twice")) }
        bound[at] = true
        c.stmt.bind(at, args[i].value)?
    }
    for i in 0..want {
        if !bound[i] { return Err(error(Kind.Arguments, f"parameter {i + 1} of the statement is not given")) }
    }
    return Ok(())
}

fn run(c: ref mut Cached, ctx: Option[context.Context]) -> Result[ExecResult, Error] {
    loop {
        // A statement that returns rows may be run for its effect.
        let more = match c.stmt.step(ctx) {
            Ok(m)  => m
            Err(e) => {
                c.stmt.reset()
                return Err(e)
            }
        }
        if !more { break }
    }
    let r = c.stmt.result()
    c.stmt.reset()
    return Ok(r)
}

// The names of a query's columns, shared by its rows.
struct Names {
    list: List[string]
}

fn rows_of(c: own ref mut Cached, ctx: own Option[context.Context]) -> Rows {
    c.busy = true
    var names = List[string]()
    for i in 0..c.stmt.column_count() { names.push(c.stmt.column_name(i)) }
    return Rows{ stmt: c, names: ref Names{ list: names }, ctx: ctx, done: false }
}

/// Runs a statement that returns no rows: `?` in its text takes the
/// arguments in order. Rows it does return are discarded.
pub fn (c: Conn) exec(query: string, args: []Value) -> Result[ExecResult, Error] {
    let st = c.state.statement(query)?
    bind_all(st, args)?
    return run(st, None)
}

/// exec, given up when the context is done.
pub fn (c: Conn) exec_ctx(ctx: context.Context, query: string, args: []Value) -> Result[ExecResult, Error] {
    let st = c.state.statement(query)?
    bind_all(st, args)?
    return run(st, Some(ctx.copy()))
}

/// exec with parameters given by name: `:id` in the text takes
/// `sql.named("id", ...)`.
pub fn (c: Conn) exec_named(query: string, args: []Named) -> Result[ExecResult, Error] {
    let st = c.state.statement(query)?
    bind_named(st, args)?
    return run(st, None)
}

/// Runs a query and returns its rows, to be read one at a time. The
/// statement runs as the rows are asked for.
pub fn (c: Conn) query(query: string, args: []Value) -> Result[Rows, Error] {
    let st = c.state.statement(query)?
    bind_all(st, args)?
    return Ok(rows_of(st, None))
}

/// query, given up when the context is done, while reading rows too.
pub fn (c: Conn) query_ctx(ctx: context.Context, query: string, args: []Value) -> Result[Rows, Error] {
    let st = c.state.statement(query)?
    bind_all(st, args)?
    return Ok(rows_of(st, Some(ctx.copy())))
}

/// query with parameters given by name.
pub fn (c: Conn) query_named(query: string, args: []Named) -> Result[Rows, Error] {
    let st = c.state.statement(query)?
    bind_named(st, args)?
    return Ok(rows_of(st, None))
}

/// The first row of a query; an error of kind NoRows when it returns
/// none.
pub fn (c: Conn) query_row(query: string, args: []Value) -> Result[Row, Error] {
    var rows = c.query(query, args)?
    let row = rows.next()? or return Err(error(Kind.NoRows, "the query returned no row"))
    return Ok(row)
}

/// Prepares a statement to keep and run many times.
pub fn (c: Conn) prepare(query: string) -> Result[Stmt, Error] {
    if c.state.closed { return Err(closed_error()) }
    return Ok(Stmt{ cached: ref mut Cached{ stmt: c.state.driver.prepare(query)?, busy: false } })
}

/// How many statements the connection keeps prepared, by their text;
/// 64 unless set. 0 keeps none.
pub fn (c: Conn) set_statement_cache(limit: size) {
    c.state.cache_limit = limit
    c.state.cache.clear()
}

/// How many statements are kept prepared now.
pub fn (c: Conn) cached_statements() -> size {
    return c.state.cache.len()
}

/// Closes the connection. Its prepared statements are freed; a Rows or
/// a Stmt still in hand keeps what it needs alive until it is dropped,
/// and every later call on the Conn is an error of kind Connection.
/// Dropping the last copy of a Conn closes it too.
pub fn (c: own Conn) close() {
    c.state.closed = true
    c.state.cache.clear()
}

// ---------------------------------------------------------------------
// Prepared statements

/// A statement prepared once, to run many times with different
/// arguments.
pub struct Stmt {
    cached: ref mut Cached
}

/// Runs the statement for its effect.
pub fn (s: Stmt) exec(args: []Value) -> Result[ExecResult, Error] {
    if s.cached.busy { return Err(error(Kind.Arguments, "the statement is still being read through a Rows")) }
    bind_all(s.cached, args)?
    return run(s.cached, None)
}

/// Runs the statement with parameters given by name.
pub fn (s: Stmt) exec_named(args: []Named) -> Result[ExecResult, Error] {
    if s.cached.busy { return Err(error(Kind.Arguments, "the statement is still being read through a Rows")) }
    bind_named(s.cached, args)?
    return run(s.cached, None)
}

/// Runs the statement and returns its rows. One Rows at a time: the
/// statement is busy until it is read to the end or dropped.
pub fn (s: Stmt) query(args: []Value) -> Result[Rows, Error] {
    if s.cached.busy { return Err(error(Kind.Arguments, "the statement is still being read through a Rows")) }
    bind_all(s.cached, args)?
    return Ok(rows_of(s.cached.copy(), None))
}

/// How many parameters the statement takes.
pub fn (s: Stmt) param_count() -> size {
    return s.cached.stmt.param_count()
}

// ---------------------------------------------------------------------
// Rows

/// The rows of a query, read one at a time. Dropping it ends the
/// query.
pub struct Rows {
    stmt: ref mut Cached
    names: ref Names
    ctx: Option[context.Context]
    done: bool
}

fn (r: own Rows) drop() {
    r.stmt.stmt.reset()
    r.stmt.busy = false
}

/// The next row, or None after the last.
pub fn (r: inout Rows) next() -> Result[Option[Row], Error] {
    if r.done { return Ok(None) }
    let more = match r.stmt.stmt.step(r.ctx) {
        Ok(m)  => m
        Err(e) => {
            r.done = true
            return Err(e)
        }
    }
    if !more {
        r.done = true
        return Ok(None)
    }
    var values = List[Value]()
    for i in 0..r.names.list.len() { values.push(r.stmt.stmt.column(i)) }
    return Ok(Some(Row{ values: values, names: r.names.copy() }))
}

/// The names of the columns, in order.
pub fn (r: Rows) columns() -> List[string] {
    var out = List[string]()
    for i in 0..r.names.list.len() { out.push(r.names.list[i].copy()) }
    return out
}

/// Every row that is left.
pub fn (r: inout Rows) collect() -> Result[List[Row], Error] {
    var out = List[Row]()
    while let Some(row) = r.next()? { out.push(row) }
    return Ok(out)
}

/// One row: its values, with the names of the columns.
pub struct Row {
    values: List[Value]
    names: ref Names
}

fn kind_name(v: Value) -> string {
    return match v {
        Null       => "NULL"
        Bool(_)    => "a boolean"
        Int(_)     => "an integer"
        Float(_)   => "a float"
        Text(_)    => "text"
        Blob(_)    => "a blob"
        Decimal(_) => "a decimal"
        Time(_)    => "a time"
    }
}

fn (r: Row) wrong(i: size, want: string) -> Error {
    if i >= r.values.len() { return error(Kind.Column, f"the row has {r.values.len()} columns and column {i} was asked for") }
    return error(Kind.Column, f"column {i} ({r.names.list[i]}) is {kind_name(r.values[i])}, not {want}")
}

/// How many columns the row has.
pub fn (r: Row) len() -> size {
    return r.values.len()
}

/// The position of the column with this name, compared without regard
/// to ASCII case, as SQL compares names.
pub fn (r: Row) index(name: string) -> Option[size] {
    for i in 0..r.names.list.len() {
        if strings.to_lower(r.names.list[i]) == strings.to_lower(name) { return Some(i) }
    }
    return None
}

fn (r: Row) named(name: string) -> Result[size, Error] {
    let i = r.index(name) or return Err(error(Kind.Column, f"the row has no column named {name}"))
    return Ok(i)
}

/// Column i as it came, or None when there is no such column.
pub fn (r: Row) value(i: size) -> borrow Option[Value] {
    return r.values.get(i)
}

/// Whether column i is NULL. A column that does not exist is not.
pub fn (r: Row) is_null(i: size) -> bool {
    return match r.values.get(i) {
        Some(Null) => true
        _          => false
    }
}

/// Column i as an integer: an integer or a boolean column.
pub fn (r: Row) int(i: size) -> Result[i64, Error] {
    return match r.values.get(i) {
        Some(Int(v))  => Ok(v)
        Some(Bool(v)) => Ok(i64(v))
        _             => Err(r.wrong(i, "an integer"))
    }
}

/// Column i as a float: a float or an integer column.
pub fn (r: Row) float(i: size) -> Result[f64, Error] {
    return match r.values.get(i) {
        Some(Float(v)) => Ok(v)
        Some(Int(v))   => Ok(f64(v))
        _              => Err(r.wrong(i, "a float"))
    }
}

/// Column i as a boolean: a boolean column, or an integer that is 0 or
/// 1.
pub fn (r: Row) bool(i: size) -> Result[bool, Error] {
    return match r.values.get(i) {
        Some(Bool(v)) => Ok(v)
        Some(Int(0))  => Ok(false)
        Some(Int(1))  => Ok(true)
        _             => Err(r.wrong(i, "a boolean"))
    }
}

/// Column i as text.
pub fn (r: Row) text(i: size) -> Result[string, Error] {
    return match r.values.get(i) {
        Some(Text(v)) => Ok(v.copy())
        _             => Err(r.wrong(i, "text"))
    }
}

/// Column i as bytes: a blob, or the bytes of a text.
pub fn (r: Row) blob(i: size) -> Result[string, Error] {
    return match r.values.get(i) {
        Some(Blob(v)) => Ok(v.copy())
        Some(Text(v)) => Ok(v.copy())
        _             => Err(r.wrong(i, "a blob"))
    }
}

/// Column i as a decimal: a decimal or an integer column, or text
/// that is one, which is how SQLite keeps them exact.
pub fn (r: Row) decimal(i: size) -> Result[dec.Decimal, Error] {
    return match r.values.get(i) {
        Some(Decimal(v)) => Ok(v)
        Some(Int(v))     => Ok(dec.from_i64(v))
        Some(Text(v))    => match dec.parse(v) {
            Ok(d)  => Ok(d)
            Err(_) => Err(r.wrong(i, "a decimal"))
        }
        _                => Err(r.wrong(i, "a decimal"))
    }
}

/// Column i as an instant: a time column, or RFC 3339 text.
pub fn (r: Row) time(i: size) -> Result[clock.Date, Error] {
    return match r.values.get(i) {
        Some(Time(v)) => Ok(v.copy())
        Some(Text(v)) => match clock.parse(v) {
            Some(t) => Ok(t)
            None    => Err(r.wrong(i, "a time"))
        }
        _             => Err(r.wrong(i, "a time"))
    }
}

/// Column i as an integer, or None when it is NULL.
pub fn (r: Row) opt_int(i: size) -> Result[Option[i64], Error] {
    if r.is_null(i) { return Ok(None) }
    return Ok(Some(r.int(i)?))
}

/// Column i as a float, or None when it is NULL.
pub fn (r: Row) opt_float(i: size) -> Result[Option[f64], Error] {
    if r.is_null(i) { return Ok(None) }
    return Ok(Some(r.float(i)?))
}

/// Column i as text, or None when it is NULL.
pub fn (r: Row) opt_text(i: size) -> Result[Option[string], Error] {
    if r.is_null(i) { return Ok(None) }
    return Ok(Some(r.text(i)?))
}

/// Column i as bytes, or None when it is NULL.
pub fn (r: Row) opt_blob(i: size) -> Result[Option[string], Error] {
    if r.is_null(i) { return Ok(None) }
    return Ok(Some(r.blob(i)?))
}

/// The integer in the column with this name.
pub fn (r: Row) int_by(name: string) -> Result[i64, Error] {
    return r.int(r.named(name)?)
}

/// The float in the column with this name.
pub fn (r: Row) float_by(name: string) -> Result[f64, Error] {
    return r.float(r.named(name)?)
}

/// The boolean in the column with this name.
pub fn (r: Row) bool_by(name: string) -> Result[bool, Error] {
    return r.bool(r.named(name)?)
}

/// The text in the column with this name.
pub fn (r: Row) text_by(name: string) -> Result[string, Error] {
    return r.text(r.named(name)?)
}

/// The bytes in the column with this name.
pub fn (r: Row) blob_by(name: string) -> Result[string, Error] {
    return r.blob(r.named(name)?)
}

/// The decimal in the column with this name.
pub fn (r: Row) decimal_by(name: string) -> Result[dec.Decimal, Error] {
    return r.decimal(r.named(name)?)
}

/// The instant in the column with this name.
pub fn (r: Row) time_by(name: string) -> Result[clock.Date, Error] {
    return r.time(r.named(name)?)
}

/// Whether the column with this name is NULL; false when there is no
/// such column.
pub fn (r: Row) is_null_by(name: string) -> bool {
    return match r.index(name) {
        Some(i) => r.is_null(i)
        None    => false
    }
}

// ---------------------------------------------------------------------
// Transactions

/// A transaction, or a savepoint inside one. It ends by commit or
/// rollback; dropped without either, it is rolled back.
pub struct Tx {
    state: ref mut State
    // 0 for the transaction; the number of the savepoint otherwise.
    level: int
    finished: bool
}

fn (s: inout State) command(query: string) -> Result[(), Error] {
    let st = s.statement(query)?
    let none: [0]Value = []
    bind_all(st, none)?
    discard run(st, None)?
    return Ok(())
}

fn (t: own Tx) drop() {
    if t.finished || t.state.closed { return }
    // Nobody to tell: a rollback that fails leaves the database to end
    // the transaction when the connection goes.
    if t.level == 0 {
        discard t.state.command("ROLLBACK")
    } else {
        discard t.state.command(f"ROLLBACK TO aj_sp_{t.level}")
        discard t.state.command(f"RELEASE aj_sp_{t.level}")
    }
    t.state.depth = t.level
}

/// Begins a transaction. Prefer `transaction`, which ends it for you.
/// One at a time on a connection: inside one, use the Tx's `nested`.
pub fn (c: Conn) begin() -> Result[Tx, Error] {
    if c.state.depth != 0 { return Err(error(Kind.Arguments, "a transaction is already open on this connection: nest with tx.nested")) }
    c.state.command("BEGIN")?
    c.state.depth = 1
    return Ok(Tx{ state: c.state.copy(), level: 0, finished: false })
}

/// Makes what the transaction did permanent, or releases the
/// savepoint into the transaction around it.
pub fn (t: own Tx) commit() -> Result[(), Error] {
    if t.level == 0 {
        t.state.command("COMMIT")?
    } else {
        t.state.command(f"RELEASE aj_sp_{t.level}")?
    }
    // Finished: the drop that follows has nothing to undo.
    var ended = t
    ended.finished = true
    ended.state.depth = ended.level
    return Ok(())
}

/// Undoes what the transaction, or the savepoint, did.
pub fn (t: own Tx) rollback() -> Result[(), Error] {
    if t.level == 0 {
        t.state.command("ROLLBACK")?
    } else {
        t.state.command(f"ROLLBACK TO aj_sp_{t.level}")?
        t.state.command(f"RELEASE aj_sp_{t.level}")?
    }
    // Finished: the drop that follows has nothing to undo.
    var ended = t
    ended.finished = true
    ended.state.depth = ended.level
    return Ok(())
}

/// Runs f inside a transaction: committed when f returns Ok, rolled
/// back when it returns Err, and rolled back if f panics or the
/// commit fails. An error of f is returned as it is, and what f
/// works out is the result: `let id = db.transaction(fn(tx) { ...
/// return Ok(id) })?`.
pub fn (c: Conn) transaction[T](f: fn(Tx) -> Result[T, Error]) -> Result[T, Error] {
    let tx = c.begin()?
    let out = f(tx)?
    tx.commit()?
    return Ok(out)
}

/// Runs f inside a savepoint of this transaction: kept when f returns
/// Ok, undone when it returns Err or panics, and the transaction
/// around it goes on either way. What f works out is the result.
pub fn (t: Tx) nested[T](f: fn(Tx) -> Result[T, Error]) -> Result[T, Error] {
    let level = t.state.depth
    if level != t.level + 1 { return Err(error(Kind.Arguments, "a savepoint inside this one is still open")) }
    t.state.command(f"SAVEPOINT aj_sp_{level}")?
    t.state.depth = level + 1
    let inner = Tx{ state: t.state.copy(), level: level, finished: false }
    let out = f(inner)?
    inner.commit()?
    return Ok(out)
}

/// exec, inside the transaction.
pub fn (t: Tx) exec(query: string, args: []Value) -> Result[ExecResult, Error] {
    let st = t.state.statement(query)?
    bind_all(st, args)?
    return run(st, None)
}

/// exec_named, inside the transaction.
pub fn (t: Tx) exec_named(query: string, args: []Named) -> Result[ExecResult, Error] {
    let st = t.state.statement(query)?
    bind_named(st, args)?
    return run(st, None)
}

/// query, inside the transaction.
pub fn (t: Tx) query(query: string, args: []Value) -> Result[Rows, Error] {
    let st = t.state.statement(query)?
    bind_all(st, args)?
    return Ok(rows_of(st, None))
}

/// query_named, inside the transaction.
pub fn (t: Tx) query_named(query: string, args: []Named) -> Result[Rows, Error] {
    let st = t.state.statement(query)?
    bind_named(st, args)?
    return Ok(rows_of(st, None))
}

/// query_row, inside the transaction.
pub fn (t: Tx) query_row(query: string, args: []Value) -> Result[Row, Error] {
    var rows = t.query(query, args)?
    let row = rows.next()? or return Err(error(Kind.NoRows, "the query returned no row"))
    return Ok(row)
}
