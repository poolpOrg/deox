// sqlite: std/sql over std/sqlite, for the test that runs it under
// both backends and under valgrind (sqlite_test.go).
//
//   sqlite demo PATH     a session whose output the test knows
//   sqlite panic PATH    panics inside a transaction
//   sqlite exit PATH     leaves the process inside a transaction
//   sqlite count PATH    how many rows the two above left
import "context"
import "decimal"
import "os"
import "sql"
import "sqlite"
import "time"

fn say[T](what: string, r: Result[T, sql.Error]) {
    match r {
        Ok(_)  => print(f"{what}: ok")
        Err(e) => print(f"{what}: {e.kind} {e.code}: {e.text}")
    }
}

fn demo(path: string) -> Result[(), sql.Error] {
    let db = sqlite.open(path)?
    discard db.exec("create table item (id integer primary key, name text not null unique, price text not null, stock integer, photo blob)", [])?
    let add = db.prepare("insert into item (name, price, stock, photo) values (?, ?, ?, ?)")?
    let price = decimal.parse("19.99") or decimal.zero()
    let first = add.exec([
        sql.text("lamp"),
        sql.decimal(price),
        sql.int(3),
        sql.blob("\x89PNG\x00\x01"),
    ])?
    let second = add.exec([
        sql.text("désk; drop table item; --"),
        sql.decimal(decimal.from_int(250)),
        sql.null(),
        sql.null(),
    ])?
    print(f"inserted {first.last_insert_id} and {second.last_insert_id}, {second.rows_affected} row each")
    say("the same name again", add.exec([
        sql.text("lamp"),
        sql.decimal(price),
        sql.int(1),
        sql.null(),
    ]))
    say("two statements", db.exec("delete from item; delete from item", []))
    say("too few arguments", db.exec("delete from item where id = ?", []))

    mut rows = db.query("select id, name, price, stock, photo from item order by id", [])?
    while let Some(row) = rows.next()? {
        let stock = match row.opt_int(3)? {
            Some(n) => f"{n}"
            None    => "none"
        }
        let photo = row.opt_blob(4)? or ""
        let total = (row.decimal(2)?).mul(decimal.from_int(3)) or decimal.zero()
        print(f"{row.int(0)?} {row.text_by("name")?} at {row.decimal(2)?}, three for {total}, stock {stock}, photo {photo.len()} bytes")
    }

    let moved = db.transaction(fn(tx) {
        discard tx.exec_named("update item set stock = stock - :n where name = :name", [
            sql.named("name", sql.text("lamp")),
            sql.named("n", sql.int(2)),
        ])?
        let undone = tx.nested(fn(sp) {
            discard sp.exec("update item set stock = 0", [])?
            discard sp.exec("insert into item (name, price) values ('lamp', '1')", [])?
            return Ok(())
        })
        say("a savepoint that fails", undone)
        return Ok(())
    })
    say("the transaction around it", moved)
    let failed = db.transaction(fn(tx) {
        discard tx.exec("delete from item", [])?
        discard tx.query_row("select id from item", [])?
        return Ok(())
    })
    say("a transaction that fails", failed)
    let left = db.query_row("select count(*), sum(stock) from item", [])?
    print(f"{left.int(0)?} items, {left.int(1)?} in stock")

    let ctx = context.with_timeout(context.background(), time.milliseconds(30))
    mut slow = db.query_ctx(ctx, "with recursive c(x) as (select 1 union all select x + 1 from c where x < 300000000) select count(*) from c", [])?
    // Before it started or while it ran: either way it is cancelled.
    match slow.next() {
        Ok(_)  => print("a statement past its deadline: ran to its end")
        Err(e) => print(f"a statement past its deadline: {e.kind}")
    }
    mut kept = db.query("select name from item order by id", [])?
    db.close()
    let name = (kept.next()? or return Ok(())).text(0)?
    print(f"after close, a Rows in hand still reads: {name}")
    return Ok(())
}

fn inside(path: string, panics: bool) -> Result[(), sql.Error] {
    let db = sqlite.open(path)?
    discard db.exec("create table if not exists t (v)", [])?
    return db.transaction(fn(tx) {
        discard tx.exec("insert into t values (1)", [])?
        print("inserted")
        if panics { panic("boom") }
        if !panics { os.exit(3) }
        return Ok(())
    })
}

fn main() {
    let args = os.args()
    if args.len() != 3 {
        eprint("usage: sqlite demo|panic|exit|count PATH")
        os.exit(2)
    }
    let r = match args[1] {
        "demo"  => demo(args[2])
        "panic" => inside(args[2], true)
        "exit"  => inside(args[2], false)
        _       => count(args[2])
    }
    if let Err(e) = r {
        eprint(e.message())
        os.exit(1)
    }
}

fn count(path: string) -> Result[(), sql.Error] {
    let db = sqlite.open(path)?
    print(f"{(db.query_row("select count(*) from t", [])?).int(0)?} rows")
    return Ok(())
}
