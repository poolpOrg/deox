// The Conn, Rows, Row and Tx of this package over a driver made for
// the test, which records what it is asked: no database is needed
// here. std/sqlite's tests run the same calls against a real one.

import "context"
import dec "decimal"
import "strings"

// What the driver was asked, in order.
struct Log {
    lines: List[string]
    prepared: int
    freed: int
}

struct FakeConn {
    log: ref mut Log
}

// A statement that answers by its text: "echo ..." returns one row of
// its arguments, "count N" returns N rows, "fail ..." fails when run,
// anything else returns nothing. Parameters are `?` and `:name`.
struct FakeStmt {
    log: ref mut Log
    query: string
    names: List[string]
    bound: List[Value]
    at: int
    total: int
    started: bool
}

fn (s: own FakeStmt) drop() {
    s.log.freed += 1
}

fn (c: inout FakeConn) prepare(query: string) -> Result[DriverStmt, Error] {
    if strings.starts_with(query, "syntax") { return Err(Error{ kind: Kind.Database, code: 1, state: "42601", text: "syntax error" }) }
    c.log.prepared += 1
    var names = List[string]()
    var i: size = 0
    while i < query.len() {
        if query[i] == '?' {
            names.push("")
        } else if query[i] == ':' {
            var j = i + 1
            while j < query.len() && query[j] >= 'a' && query[j] <= 'z' { j += 1 }
            names.push(query[i + 1..j].copy())
        }
        i += 1
    }
    var total = 0
    if strings.starts_with(query, "echo") { total = 1 }
    if strings.starts_with(query, "count ") { total = strings.parse_int(query[6..]) or 0 }
    var bound = List[Value]()
    for _ in 0..names.len() { bound.push(Value.Null) }
    return Ok(FakeStmt{ log: c.log.copy(), query: query.copy(), names: names, bound: bound, at: 0, total: total, started: false })
}

fn (s: FakeStmt) param_count() -> size { return s.names.len() }

fn (s: FakeStmt) param_index(name: string) -> Option[size] {
    for i in 0..s.names.len() {
        if s.names[i] == name { return Some(i) }
    }
    return None
}

fn (s: inout FakeStmt) bind(i: size, v: Value) -> Result[(), Error] {
    s.bound[i] = v.copy()
    return Ok(())
}

fn shown(v: Value) -> string {
    return match v {
        Null       => "NULL"
        Bool(b)    => f"{b}"
        Int(n)     => f"{n}"
        Float(f)   => f"{f}"
        Text(t)    => f"'{t}'"
        Blob(b)    => f"x{b.len()}"
        Decimal(d) => f"{d}"
        Time(t)    => t.format()
    }
}

fn (s: inout FakeStmt) step(ctx: Option[context.Context]) -> Result[bool, Error] {
    if let Some(c) = ctx {
        if c.is_done() { return Err(error(Kind.Cancelled, "cancelled")) }
    }
    if !s.started {
        s.started = true
        var line = strbuf()
        line.push(s.query)
        for i in 0..s.bound.len() { line.push(f" {shown(s.bound[i])}") }
        s.log.lines.push(line.into_string())
        if strings.starts_with(s.query, "fail") { return Err(Error{ kind: Kind.Constraint, code: 19, state: "23505", text: "duplicate key" }) }
    }
    if s.at < s.total {
        s.at += 1
        return Ok(true)
    }
    return Ok(false)
}

fn (s: FakeStmt) column_count() -> size {
    if strings.starts_with(s.query, "echo") { return s.bound.len() }
    if s.total > 0 { return 1 }
    return 0
}

fn (s: FakeStmt) column_name(i: size) -> string {
    if strings.starts_with(s.query, "echo") && s.names[i].len() > 0 { return s.names[i].copy() }
    return f"C{i}"
}

fn (s: FakeStmt) column(i: size) -> Value {
    if strings.starts_with(s.query, "echo") { return s.bound[i].copy() }
    return Value.Int(i64(s.at))
}

fn (s: inout FakeStmt) reset() {
    s.at = 0
    s.started = false
    for i in 0..s.bound.len() { s.bound[i] = Value.Null }
}

fn (s: FakeStmt) result() -> ExecResult {
    return ExecResult{ rows_affected: i64(s.bound.len()), last_insert_id: 7 }
}

fn fake() -> (Conn, ref mut Log) {
    let log = ref mut Log{ lines: List[string](), prepared: 0, freed: 0 }
    return (connect(FakeConn{ log: log.copy() }), log)
}

fn outcome[T](r: Result[T, Error]) -> string {
    return match r {
        Ok(_)  => "ok"
        Err(e) => e.kind.format()
    }
}

fn joined(log: ref mut Log) -> string {
    return strings.join(log.lines, "; ")
}

@test fn exec_binds_by_position() -> Result[(), Error] {
    let (db, log) = fake()
    let r = db.exec("insert ? ? ? ?", [int(1), text("a'b"), null(), float(1.5)])?
    assert(r.rows_affected == 4 && r.last_insert_id == 7, "what the driver reports comes back")
    assert(joined(log) == "insert ? ? ? ? 1 'a'b' NULL 1.5", "values travel beside the text, never in it")
    assert(outcome(db.exec("insert ? ?", [int(1)])) == "arguments" && outcome(db.exec("insert ?", [
        int(1),
        int(2),
    ])) == "arguments", "too few and too many")
    assert(outcome(db.exec("syntax error here", [])) == "database" && outcome(db.exec("fail now", [])) == "constraint", "the driver's errors, by kind")
    match db.exec("fail now", []) {
        Err(e) => assert(e.code == 19 && e.state == "23505" && e.message() == "sql: duplicate key (SQLSTATE 23505)", "with code, state and text")
        Ok(_)  => panic("want an error")
    }
    return Ok(())
}

@test fn parameters_by_name() -> Result[(), Error] {
    let (db, log) = fake()
    discard db.exec_named("update :name :id", [named("id", int(5)), named("name", text("x"))])?
    assert(joined(log) == "update :name :id 'x' 5", "each goes where its name is")
    assert(outcome(db.exec_named("update :name :id", [named("id", int(5))])) == "arguments", "one missing")
    assert(outcome(db.exec_named("update :id", [named("nope", int(5))])) == "arguments", "one unknown")
    assert(outcome(db.exec_named("update :id", [named("id", int(5)), named("id", int(6))])) == "arguments", "one twice")
    var rows = db.query_named("echo :b :a", [named("a", int(1)), named("b", int(2))])?
    let row = rows.next()? or panic("a row")
    assert((row.int_by("a") or 0) == 1 && (row.int_by("B") or 0) == 2 && outcome(row.int_by("c")) == "column", "columns by name, whatever the case")
    return Ok(())
}

@test fn rows_and_typed_columns() -> Result[(), Error] {
    let (db, _) = fake()
    var rows = db.query("count 3", [])?
    assert(rows.columns().len() == 1 && rows.columns()[0] == "C0", "the names of the columns")
    var seen = List[i64]()
    while let Some(row) = rows.next()? { seen.push(row.int(0)?) }
    assert(seen.len() == 3 && seen[0] == 1 && seen[2] == 3, "one row at a time")
    assert(outcome(rows.next()) == "ok", "and None for good after the last")
    var again = db.query("count 5", [])?
    assert((again.collect()?).len() == 5, "collect")

    let price = dec.parse("19.99") or dec.zero()
    let row = db.query_row("echo ? ? ? ? ? ? ?", [
        int(42),
        float(2.5),
        text("héllo"),
        blob("\x00\xff"),
        null(),
        bool(true),
        decimal(price),
    ])?
    assert(row.len() == 7 && (row.int(0) or 0) == 42 && (row.float(1) or 0.0) == 2.5 && (row.text(2) or "") == "héllo", "int, float, text")
    assert((row.blob(3) or "") == "\x00\xff" && row.is_null(4) && !row.is_null(0) && (row.bool(5) or false), "blob, null, bool")
    assert((row.decimal(6) or dec.zero()) == price && (row.float(0) or 0.0) == 42.0 && (row.int(5) or 0) == 1, "decimal; an integer as a float; a boolean as an integer")
    assert(outcome(row.int(2)) == "column" && outcome(row.text(0)) == "column" && outcome(row.int(4)) == "column" && outcome(row.int(99)) == "column", "the wrong type, NULL and no such column are errors")
    match row.text(0) {
        Err(e) => assert(e.text == "column 0 (C0) is an integer, not text", "that say what was there")
        Ok(_)  => panic("want an error")
    }
    assert(row.opt_int(4)? == None && row.opt_int(0)? == Some(i64(42)) && row.opt_text(4)? == None, "NULL as None")
    assert(!row.is_null(99) && !row.is_null_by("nope"), "a column that is not there is not NULL")
    assert(outcome(db.query_row("count 0", [])) == "norows", "query_row with no row")
    return Ok(())
}

@test fn statements_are_kept_and_shared_safely() -> Result[(), Error] {
    let (db, log) = fake()
    for i in 0..10 { discard db.exec("insert ?", [int(i)])? }
    assert(log.prepared == 1 && db.cached_statements() == 1, "prepared once, run ten times")
    // Two Rows over one text: the second gets a statement of its own.
    var a = db.query("count 2", [])?
    var b = db.query("count 2", [])?
    assert(log.prepared == 3, "a busy statement is not reused")
    assert((a.next()? or panic("row")).int(0)? == 1 && (b.next()? or panic("row")).int(0)? == 1 && (a.next()? or panic("row")).int(0)? == 2, "and the two do not disturb each other")
    db.set_statement_cache(2)
    discard db.exec("a", [])?
    discard db.exec("b", [])?
    discard db.exec("c", [])?
    assert(db.cached_statements() == 1, "a full cache starts over")
    db.set_statement_cache(0)
    discard db.exec("d", [])?
    assert(db.cached_statements() == 0, "and none are kept at 0")
    let st = db.prepare("echo ?")?
    assert(st.param_count() == 1, "a statement to keep")
    var rows = st.query([int(1)])?
    assert(outcome(st.exec([int(2)])) == "arguments", "is one Rows at a time")
    discard rows.next()?
    return Ok(())
}

@test fn everything_is_freed() -> Result[(), Error] {
    let (db, log) = fake()
    discard db.exec("insert ?", [int(1)])?
    var rows = db.query("count 2", [])?
    discard rows.next()?
    let st = db.prepare("echo ?")?
    db.close()
    assert(log.prepared == 3 && log.freed == 1, "closing frees what nothing else holds")
    assert((rows.next()? or panic("row")).int(0)? == 2, "a Rows in hand reads on")
    return Ok(())
}

@test fn a_closed_connection_is_an_error() {
    let (db, _) = fake()
    let other = Conn{ state: db.state.copy() }
    db.close()
    assert(outcome(other.exec("insert", [])) == "connection" && outcome(other.query("count 1", [])) == "connection" && outcome(other.begin()) == "connection", "every call says so")
}

fn transfer(db: Conn, fail: bool) -> Result[int, Error] {
    // What the closure returns is what the transaction returns.
    return db.transaction(fn(tx) {
        discard tx.exec("debit ?", [int(10)])?
        if fail { discard tx.exec("fail credit", [])? }
        discard tx.exec("credit ?", [int(10)])?
        return Ok(10)
    })
}

fn nested_count(db: Conn) -> Result[size, Error] {
    // Neither call says its result type: each closure's Ok fixes it.
    let n = db.transaction(fn(tx) {
        let inner = tx.nested(fn(sp) {
            discard sp.exec("credit ?", [int(1)])?
            return Ok("kept")
        })?
        return Ok(inner.len())
    })?
    return Ok(n)
}

@test fn transactions_commit_or_roll_back() -> Result[(), Error] {
    let (db, log) = fake()
    assert(transfer(db, false)? == 10, "what the function worked out is the caller's")
    assert(joined(log) == "BEGIN; debit ? 10; credit ? 10; COMMIT", "Ok commits")
    log.lines.clear()
    assert(outcome(transfer(db, true)) == "constraint", "the function's error is returned")
    assert(joined(log) == "BEGIN; debit ? 10; fail credit; ROLLBACK", "Err rolls back")
    log.lines.clear()
    // By hand: dropped without commit, it is rolled back.
    if true {
        let tx = db.begin()?
        discard tx.exec("debit ?", [int(1)])?
        assert(outcome(db.begin()) == "arguments", "one transaction at a time")
    }
    assert(joined(log) == "BEGIN; debit ? 1; ROLLBACK", "a Tx that is dropped rolls back")
    log.lines.clear()
    let tx = db.begin()?
    tx.commit()?
    let tx2 = db.begin()?
    tx2.rollback()?
    assert(joined(log) == "BEGIN; COMMIT; BEGIN; ROLLBACK", "commit and rollback by hand, each once")
    log.lines.clear()
    assert(nested_count(db)? == 4, "a savepoint's result, then the transaction's")
    assert(joined(log) == "BEGIN; SAVEPOINT aj_sp_1; credit ? 1; RELEASE aj_sp_1; COMMIT", "both kept")
    return Ok(())
}

@test fn savepoints_nest() -> Result[(), Error] {
    let (db, log) = fake()
    var reached = 0
    db.transaction(fn(tx) {
        discard tx.exec("a", [])?
        tx.nested(fn(sp) {
            discard sp.exec("b", [])?
            let deeper = sp.nested(fn(sp2) {
                discard sp2.exec("fail c", [])?
                return Ok(())
            })
            assert(outcome(deeper) == "constraint", "the inner failure is the inner function's")
            reached = 2
            return Ok(())
        })?
        discard tx.exec("d", [])?
        return Ok(())
    })?
    assert(reached == 2, "the value comes out")
    assert(joined(log) == "BEGIN; a; SAVEPOINT aj_sp_1; b; SAVEPOINT aj_sp_2; fail c; ROLLBACK TO aj_sp_2; RELEASE aj_sp_2; RELEASE aj_sp_1; d; COMMIT", "a failed savepoint is undone alone")
    return Ok(())
}

@test fn a_context_that_is_done_stops_the_call() -> Result[(), Error] {
    let (db, _) = fake()
    let ctx = context.with_cancel(context.background())
    discard db.exec_ctx(ctx, "insert ?", [int(1)])?
    var rows = db.query_ctx(ctx, "count 3", [])?
    discard rows.next()?
    ctx.cancel()
    assert(outcome(rows.next()) == "cancelled" && outcome(db.exec_ctx(ctx, "insert ?", [int(1)])) == "cancelled", "between rows, and before a statement")
    return Ok(())
}
