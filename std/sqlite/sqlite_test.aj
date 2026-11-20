// SQLite through sql: every type both ways, the errors with their
// codes, transactions, two connections on one file, cancellation.
// internal/cgen runs a program over this package under valgrind.

import "context"
import "decimal"
import "os"
import "sql"
import "strings"
import "sync"
import "time"

fn outcome[T](r: Result[T, sql.Error]) -> string {
    return match r {
        Ok(_)  => "ok"
        Err(e) => e.kind.format()
    }
}

fn code_of[T](r: Result[T, sql.Error]) -> int {
    return match r {
        Ok(_)  => 0
        Err(e) => e.code
    }
}

fn count(db: sql.Conn, table: string) -> int {
    // A table's name cannot be a parameter; the tests pass constants.
    let row = db.query_row("select count(*) from " + table, []) or return -1
    return int(row.int(0) or -1)
}

fn temp_path(name: string) -> string {
    let path = f"{os.temp_dir()}/aljuna-sqlite-{os.pid()}-{name}.db"
    discard os.remove(path)
    discard os.remove(path + "-wal")
    discard os.remove(path + "-shm")
    return path
}

fn cleanup(path: string) {
    discard os.remove(path)
    discard os.remove(path + "-wal")
    discard os.remove(path + "-shm")
    discard os.remove(path + "-journal")
}

@test fn the_library_is_there() {
    assert(strings.starts_with(version(), "3."), f"SQLite {version()}")
}

@test fn every_type_both_ways() -> Result[(), sql.Error] {
    let db = open_memory()?
    discard db.exec("create table t (id integer primary key, i, f, s, b, n)", [])?
    let r = db.exec("insert into t (i, f, s, b, n) values (?, ?, ?, ?, ?)", [
        sql.int64(-9223372036854775808),
        sql.float(2.5),
        sql.text("héllo 🇫🇷"),
        sql.blob("\x00\x01\xff"),
        sql.null(),
    ])?
    assert(r.rows_affected == 1 && r.last_insert_id == 1, "one row, with its id")
    let r2 = db.exec("insert into t (i, f, s, b, n) values (?, ?, ?, ?, ?)", [
        sql.int64(9223372036854775807),
        sql.float(-0.0),
        sql.text(""),
        sql.blob(""),
        sql.bool(true),
    ])?
    assert(r2.last_insert_id == 2, "the next id")
    var rows = db.query("select i, f, s, b, n, id from t order by id", [])?
    assert(strings.join(rows.columns(), ",") == "i,f,s,b,n,id", "the names of the columns")
    let a = rows.next()? or panic("the first row")
    assert(a.int(0)? == -9223372036854775808 && a.float(1)? == 2.5 && a.text(2)? == "héllo 🇫🇷" && a.blob(3)? == "\x00\x01\xff" && a.is_null(4), "the first row")
    let b = rows.next()? or panic("the second row")
    assert(b.int(0)? == 9223372036854775807 && b.float(1)? == 0.0 && b.text(2)? == "" && b.blob(3)? == "" && b.bool(4)?, "the ends of the range, and the empty string and blob are not NULL")
    assert(!b.is_null(2) && !b.is_null(3) && b.int_by("ID")? == 2, "by name")
    assert(outcome(rows.next()) == "ok" && outcome(a.text(0)) == "column", "the end; and a column of another type")
    // A megabyte of bytes with every value in it.
    var big = strbuf()
    for i in 0..1048576 { big.push_byte(u8.truncate(i * 7)) }
    let data = big.into_string()
    discard db.exec("insert into t (b) values (?)", [sql.blob(data)])?
    let back = db.query_row("select b, length(b) from t where id = 3", [])?
    assert(back.blob(0)? == data && back.int(1)? == 1048576, "a megabyte of blob")
    return Ok(())
}

@test fn decimals_and_times_are_exact_text() -> Result[(), sql.Error] {
    let db = open_memory()?
    discard db.exec("create table pay (amount text, at text)", [])?
    let amount = decimal.parse("1234567890123456789012345678.9012345678") or decimal.zero()
    let at = time.datetime(2026, 11, 19, 18, 30, 15)
    discard db.exec("insert into pay values (?, ?)", [sql.decimal(amount), sql.time(at)])?
    let row = db.query_row("select amount, at, typeof(amount) from pay", [])?
    assert(row.decimal(0)? == amount && row.text(0)? == "1234567890123456789012345678.9012345678", "38 digits survive, where a REAL would keep 15")
    assert((row.time(1)?).equals(at) && row.text(1)? == "2026-11-19T18:30:15Z" && row.text(2)? == "text", "an instant as RFC 3339")
    return Ok(())
}

@test fn parameters_by_name_and_number() -> Result[(), sql.Error] {
    let db = open_memory()?
    var named = db.query_named("select :a + 1, @b || 'x', $c, :a", [
        sql.named("a", sql.int(41)),
        sql.named("b", sql.text("y")),
        sql.named("c", sql.null()),
    ])?
    let row = named.next()? or panic("a row")
    assert(row.int(0)? == 42 && row.text(1)? == "yx" && row.is_null(2) && row.int(3)? == 41, "the three ways SQLite spells a name")
    let two = db.query_row("select ?2, ?1", [sql.int(1), sql.int(2)])?
    assert(two.int(0)? == 2 && two.int(1)? == 1, "numbered parameters")
    assert(outcome(db.query_named("select :a", [sql.named("b", sql.int(1))])) == "arguments" && outcome(db.query("select ?, ?", [
        sql.int(1),
    ])) == "arguments", "a wrong name and a wrong count")
    return Ok(())
}

@test fn a_value_is_never_sql() -> Result[(), sql.Error] {
    let db = open_memory()?
    discard db.exec("create table item (name text)", [])?
    let hostile = "x'); drop table item; --"
    discard db.exec("insert into item values (?)", [sql.text(hostile)])?
    assert(count(db, "item") == 1 && (db.query_row("select name from item", [])?).text(0)? == hostile, "what looks like SQL in a value is stored as the value")
    assert(outcome(db.exec("insert into item values ('a'); drop table item", [])) == "arguments" && count(db, "item") == 1, "and two statements in one text are refused whole")
    assert(outcome(db.exec("insert into item values ('b'); -- a comment\n ; /* and another */ ", [])) == "ok", "a trailing semicolon and comments are not a second statement")
    assert(outcome(db.exec("", [])) == "arguments" && outcome(db.exec("  -- nothing", [])) == "arguments" && outcome(db.exec("select 1\x00; drop table item", [])) == "arguments", "nor is no statement, or a NUL in the text")
    return Ok(())
}

@test fn errors_carry_the_code() -> Result[(), sql.Error] {
    let db = open_memory()?
    discard db.exec("create table u (id integer primary key, email text unique not null, age int check (age >= 0))", [])?
    discard db.exec("insert into u (email, age) values (?, ?)", [
        sql.text("a@example.com"),
        sql.int(30),
    ])?
    let dup = db.exec("insert into u (email, age) values (?, ?)", [
        sql.text("a@example.com"),
        sql.int(31),
    ])
    assert(outcome(dup) == "constraint" && code_of(dup) == 2067, "a unique violation is SQLITE_CONSTRAINT_UNIQUE")
    match dup {
        Err(e) => assert(e.text == "UNIQUE constraint failed: u.email" && e.message() == "sql: UNIQUE constraint failed: u.email (code 2067)", "with SQLite's message")
        Ok(_)  => panic("want an error")
    }
    assert(code_of(db.exec("insert into u (email) values (?)", [sql.null()])) == 1299, "not null: SQLITE_CONSTRAINT_NOTNULL")
    assert(code_of(db.exec("insert into u (email, age) values (?, ?)", [sql.text("b"), sql.int(-1)])) == 275, "check: SQLITE_CONSTRAINT_CHECK")
    assert(code_of(db.exec("insert into u (id, email) values (1, 'c')", [])) == 1555, "primary key: SQLITE_CONSTRAINT_PRIMARYKEY")
    assert(outcome(db.exec("selec 1", [])) == "database" && code_of(db.exec("select * from nowhere", [])) == 1, "a syntax error and a missing table")
    discard db.exec("create table child (u integer references u(id))", [])?
    assert(code_of(db.exec("insert into child values (99)", [])) == 787, "foreign keys are enforced: SQLITE_CONSTRAINT_FOREIGNKEY")
    assert(count(db, "u") == 1, "and nothing of all that was stored")
    return Ok(())
}

@test fn transactions() -> Result[(), sql.Error] {
    let db = open_memory()?
    discard db.exec("create table acct (id integer primary key, balance integer not null check (balance >= 0))", [])?
    discard db.exec("insert into acct values (1, 100), (2, 0)", [])?
    db.transaction(fn(tx) {
        discard tx.exec("update acct set balance = balance - ? where id = 1", [sql.int(60)])?
        discard tx.exec("update acct set balance = balance + ? where id = 2", [sql.int(60)])?
        return Ok(())
    })?
    assert((db.query_row("select balance from acct where id = 2", [])?).int(0)? == 60, "committed")
    let failed = db.transaction(fn(tx) {
        discard tx.exec("update acct set balance = balance + ? where id = 2", [sql.int(60)])?
        discard tx.exec("update acct set balance = balance - ? where id = 1", [sql.int(60)])?
        return Ok(())
    })
    assert(outcome(failed) == "constraint" && (db.query_row("select balance from acct where id = 2", [])?).int(0)? == 60, "the credit is undone when the debit fails")
    // A Tx dropped on the way out of a function is rolled back.
    assert(outcome(leaves_early(db)) == "norows", "an early return")
    assert((db.query_row("select balance from acct where id = 1", [])?).int(0)? == 40, "left nothing behind")
    db.transaction(fn(tx) {
        discard tx.exec("update acct set balance = 1 where id = 1", [])?
        let inner = tx.nested(fn(sp) {
            discard sp.exec("update acct set balance = 2 where id = 1", [])?
            discard sp.exec("update acct set balance = -1 where id = 2", [])?
            return Ok(())
        })
        assert(outcome(inner) == "constraint", "the savepoint fails")
        tx.nested(fn(sp) {
            discard sp.exec("update acct set balance = 3 where id = 2", [])?
            return Ok(())
        })?
        return Ok(())
    })?
    var all = db.query("select balance from acct order by id", [])?
    let both = all.collect()?
    assert(both[0].int(0)? == 1 && both[1].int(0)? == 3, "a failed savepoint is undone alone, a later one kept")
    return Ok(())
}

fn leaves_early(db: sql.Conn) -> Result[(), sql.Error] {
    let tx = db.begin()?
    discard tx.exec("update acct set balance = 0 where id = 1", [])?
    discard tx.query_row("select 1 where 0", [])?
    return tx.commit()
}

@test fn a_statement_outlives_its_connection_safely() -> Result[(), sql.Error] {
    let db = open_memory()?
    discard db.exec("create table n (v)", [])?
    discard db.exec("insert into n values (1), (2), (3)", [])?
    var rows = db.query("select v from n order by v", [])?
    let st = db.prepare("select count(*) from n")?
    assert((rows.next()? or panic("a row")).int(0)? == 1, "the first row")
    db.close()
    // The database is held open by what still uses it.
    assert((rows.next()? or panic("a row")).int(0)? == 2 && (rows.next()? or panic("a row")).int(0)? == 3, "the rows read on")
    var counted = st.query([])?
    assert((counted.next()? or panic("a row")).int(0)? == 3, "and so does a prepared statement")
    return Ok(())
}

@test fn files_flags_and_two_connections() -> Result[(), sql.Error] {
    let path = temp_path("two")
    var o = options()
    o.create = false
    assert(outcome(open_with(path, o)) == "connection", "a file that is not there, without create")
    let db = open(path)?
    enable_wal(db)?
    discard db.exec("create table log (line text)", [])?
    discard db.exec("insert into log values ('one')", [])?
    var ro = options()
    ro.read_only = true
    let reader = open_with(path, ro)?
    assert(count(reader, "log") == 1 && outcome(reader.exec("insert into log values ('no')", [])) == "database", "a read-only connection reads and does not write")
    var uri = options()
    uri.uri = true
    let by_uri = open_with("file:" + path + "?mode=ro", uri)?
    assert(count(by_uri, "log") == 1 && code_of(by_uri.exec("delete from log", [])) == 8, "a URI with mode=ro: SQLITE_READONLY")
    // A second writer waits for the busy timeout, then fails.
    var quick = options()
    quick.busy_timeout = time.milliseconds(50)
    let other = open_with(path, quick)?
    let tx = db.begin()?
    discard tx.exec("insert into log values ('two')", [])?
    let started = time.now()
    let blocked = other.exec("insert into log values ('three')", [])
    let waited = time.since(started).millis()
    assert(outcome(blocked) == "busy" && code_of(blocked) == 5 && waited >= 40, f"busy after the timeout ({waited} ms)")
    assert(count(other, "log") == 1, "and a reader in WAL mode is not blocked, and sees the last commit")
    tx.commit()?
    assert(outcome(other.exec("insert into log values ('three')", [])) == "ok" && count(db, "log") == 3, "after the commit the other writes")
    assert(outcome(enable_wal(open_memory()?)) == "database", "a database in memory has no WAL")
    cleanup(path)
    return Ok(())
}

@test fn a_context_stops_a_long_statement() -> Result[(), sql.Error] {
    let db = open_memory()?
    // Counts to 200 million unless it is stopped: seconds of work.
    let slow = "with recursive c(x) as (select 1 union all select x + 1 from c where x < 200000000) select count(*) from c"
    let ctx = context.with_timeout(context.background(), time.milliseconds(50))
    let started = time.now()
    var rows = db.query_ctx(ctx, slow, [])?
    let r = rows.next()
    let took = time.since(started).millis()
    assert(outcome(r) == "cancelled" && code_of(r) == 9, f"interrupted ({outcome(r)} after {took} ms)")
    assert(took < 3000, f"long before it would have finished ({took} ms)")
    // The connection is as good as before.
    assert((db.query_row("select 1 + 1", [])?).int(0)? == 2, "and the next statement runs")
    let done = context.with_cancel(context.background())
    done.cancel()
    assert(outcome(db.exec_ctx(done, "select 1", [])) == "cancelled", "a context already done does not start")
    return Ok(())
}

@test fn the_statement_cache() -> Result[(), sql.Error] {
    let db = open_memory()?
    discard db.exec("create table k (v integer)", [])?
    let before = db.cached_statements()
    for i in 0..1000 { discard db.exec("insert into k values (?)", [sql.int(i)])? }
    assert(db.cached_statements() == before + 1, "a thousand runs, one statement")
    let st = db.prepare("select v from k where v >= ? order by v limit 3")?
    var total: i64 = 0
    for from in 0..100 {
        var rows = st.query([sql.int(from * 10)])?
        while let Some(row) = rows.next()? { total += row.int(0)? }
    }
    assert(total == 148800, "a prepared statement run a hundred times")
    assert((db.query_row("select sum(v), count(*) from k", [])?).int(0)? == 499500, "all of it stored")
    return Ok(())
}

fn tick_until(stop: own sync.AtomicInt, ticks: own chan int) {
    var n = 0
    while stop.load() == 0 {
        time.sleep(time.milliseconds(2))
        n += 1
    }
    ticks <- n
}

@test fn other_tasks_run_beside_a_long_statement() -> Result[(), sql.Error] {
    let db = open_memory()?
    // Counts for 300 ms and is then stopped; a task that sleeps 2 ms at
    // a time ticks all the while, with one worker too (SPEC §6.2).
    let slow = "with recursive c(x) as (select 1 union all select x + 1 from c where x < 2000000000) select count(*) from c"
    let stop = sync.atomic(0)
    let ticks = chan int(1)
    spawn tick_until(stop.copy(), ticks.copy())
    let ctx = context.with_timeout(context.background(), time.milliseconds(300))
    let started = time.now()
    var rows = db.query_ctx(ctx, slow, [])?
    let r = rows.next()
    let took = time.since(started).millis()
    stop.store(1)
    let n = <-ticks or 0
    assert(outcome(r) == "cancelled", f"stopped by its deadline ({outcome(r)})")
    assert(took >= 290 && took < 2000, f"at the deadline, not long after ({took} ms)")
    assert(n >= 20, f"the ticker ran beside the statement ({n} ticks in {took} ms)")
    return Ok(())
}
