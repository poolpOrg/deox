// postgres: std/sql over std/postgres against a real server, for the
// test that starts one (postgres_test.go).
//
//   postgres session URL    a session whose output the test knows
//   postgres connect URL    connects, asks who it is, says how it went
//   postgres md5 URL        the same, answering an MD5 challenge
import "context"
import "decimal"
import "os"
import "postgres"
import "sql"
import "time"

fn say[T](what: string, r: Result[T, sql.Error]) {
    match r {
        Ok(_)  => print(f"{what}: ok")
        Err(e) => print(f"{what}: {e.kind} {e.state}: {e.text}")
    }
}

fn connect(o: postgres.Options) -> Result[(), sql.Error] {
    let db = postgres.open_with(o)?
    let row = db.query_row("select current_user, $1::int * 2", [sql.int(21)])?
    print(f"connected as {row.text(0)?}: {row.int(1)?}")
    return Ok(())
}

fn session(url: string) -> Result[(), sql.Error] {
    let db = postgres.open(url)?
    discard db.exec("drop table if exists item", [])?
    discard db.exec("create table item (id serial primary key, name text not null unique, price numeric(12,2) not null, stock int, photo bytea, added timestamptz not null, tags jsonb)", [])?
    let add = db.prepare("insert into item (name, price, stock, photo, added, tags) values ($1, $2, $3, $4, $5, $6::jsonb)")?
    let at = time.datetime(2026, 11, 19, 18, 30, 15)
    let price = decimal.parse("19.99") or decimal.zero()
    let first = add.exec([
        sql.text("lamp"),
        sql.decimal(price),
        sql.int(3),
        sql.blob("\x89PNG\x00\x01"),
        sql.time(at),
        sql.text("{\"a\": [1, 2]}"),
    ])?
    let second = add.exec([
        sql.text("désk'; drop table item; --"),
        sql.decimal(decimal.from_int(250)),
        sql.null(),
        sql.null(),
        sql.time(at),
        sql.null(),
    ])?
    print(f"inserted {first.rows_affected} and {second.rows_affected}")
    say("the same name again", add.exec([
        sql.text("lamp"),
        sql.decimal(price),
        sql.null(),
        sql.null(),
        sql.time(at),
        sql.null(),
    ]))
    say("a syntax error", db.exec("selec 1", []))
    say("too few arguments", db.exec("delete from item where id = $1", []))
    say("a text with a NUL", db.exec("select $1::text", [sql.text("a\x00b")]))

    mut rows = db.query("select id, name, price, stock, photo, added, tags from item order by id", [])?
    while let Some(row) = rows.next()? {
        let stock = match row.opt_int(3)? {
            Some(n) => f"{n}"
            None    => "none"
        }
        let photo = row.opt_blob(4)? or ""
        let tags = row.opt_text(6)? or "none"
        print(f"{row.int(0)?} {row.text_by("name")?} at {row.decimal(2)?}, stock {stock}, photo {photo.len()} bytes, added {(row.time(5)?).format()}, tags {tags}")
    }

    // Every type both ways.
    let t = db.query_row("select $1::bool, $2::int2, $3::int4, $4::int8, $5::float4, $6::float8, $7::numeric, $8::text, $9::varchar(8), $10::bytea, $11::date, $12::timestamp, $13::timestamptz, $14::uuid, $15::json, $16::int[]", [
        sql.bool(true), sql.int(-32768), sql.int(2147483647), sql.int64(-9223372036854775808), sql.float(1.5), sql.float(0.1),
        sql.decimal(decimal.parse("-12345678901234567890.123456789") or decimal.zero()), sql.text("héllo 🇫🇷"), sql.text("varchar"), sql.blob("\x00\xff\x10"),
        sql.text("2026-02-28"), sql.time(at), sql.time(at), sql.text("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"), sql.text("{\"k\": null}"), sql.text("{1,2,3}"),
    ])?
    print(f"{t.bool(0)?} {t.int(1)?} {t.int(2)?} {t.int(3)?} {t.float(4)?} {t.float(5)?} {t.decimal(6)?}")
    print(f"{t.text(7)?} {t.text(8)?} {(t.blob(9)?).len()} {(t.time(10)?).format()} {(t.time(11)?).format()} {(t.time(12)?).format()}")
    print(f"{t.text(13)?} {t.text(14)?} {t.text(15)?}")
    let odd = db.query_row("select 'NaN'::float8, 'infinity'::float8, 'NaN'::numeric, 1e40::numeric, 'infinity'::timestamptz, null::text, ''::text", [])?
    print(f"{odd.float(0)? != odd.float(0)?} {odd.float(1)? > 1.0e308} {odd.text(2)?} {odd.text(3)?} {odd.text(4)?} {odd.is_null(5)} {odd.text(6)?.len()}")

    let failed = db.transaction(fn(tx) {
        discard tx.exec("update item set stock = 0", [])?
        let inner = tx.nested(fn(sp) {
            discard sp.exec("insert into item (name, price, added) values ('lamp', 1, now())", [])?
            return Ok(())
        })
        say("a savepoint that fails", inner)
        discard tx.exec("delete from item", [])?
        discard tx.query_row("select id from item", [])?
        return Ok(())
    })
    say("a transaction that fails", failed)
    let left = db.query_row("select count(*), sum(stock) from item", [])?
    print(f"{left.int(0)?} items, {left.int(1)?} in stock")

    mut many = db.query("select g, repeat('x', 100) from generate_series(1, $1::int) as g", [
        sql.int(20000),
    ])?
    mut total: i64 = 0
    while let Some(row) = many.next()? { total += row.int(0)? }
    print(f"20000 rows, sum {total}")

    let ctx = context.with_timeout(context.background(), time.milliseconds(100))
    let started = time.now()
    let slept = db.exec_ctx(ctx, "select pg_sleep(30)", [])
    say("a statement past its deadline", slept)
    print(f"stopped early: {time.since(started).millis() < 10000}")
    print(f"and the connection still answers: {(db.query_row("select 1 + 1", [])?).int(0)?}")
    return Ok(())
}

fn main() {
    let args = os.args()
    if args.len() != 3 {
        eprint("usage: postgres session|connect|md5 URL")
        os.exit(2)
    }
    mut r: Result[(), sql.Error] = Ok(())
    if args[1] == "session" {
        r = session(args[2])
    } else {
        match postgres.parse_url(args[2]) {
            Ok(o)  => {
                mut opts = o
                opts.allow_md5 = args[1] == "md5"
                r = connect(opts)
            }
            Err(e) => r = Err(e)
        }
    }
    if let Err(e) = r {
        print(f"{e.kind} {e.state}: {e.text}")
        os.exit(1)
    }
}
