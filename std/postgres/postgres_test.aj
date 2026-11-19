// What needs no server: the SCRAM arithmetic against the RFC's
// vector, connection URLs, the conversions, and a server made for the
// test that answers with damaged messages. internal/cgen runs the
// driver against a real PostgreSQL.

import "base64"
import "binary"
import "net"
import "sql"
import "time"

@test fn scram_matches_rfc_7677() {
    // The example of RFC 7677, section 3: user "user", password "pencil".
    let first_bare = "n=user,r=rOprNGfwEbeRWgbNEkqO"
    let server_first = "r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096"
    let (last, signature) = scram_final("pencil", "rOprNGfwEbeRWgbNEkqO", first_bare, server_first) or panic("the exchange")
    assert(last == "c=biws,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,p=dHzbZapWIk4jUhN+Ute9ytag9zjfMHgsqmmiz7AndVQ=", "the client's proof")
    assert(base64.encode(signature) == "6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4=", "the signature the server must show")
}

fn refused(server_first: string) -> bool {
    return match scram_final("pencil", "abc", "n=,r=abc", server_first) {
        Ok(_)  => false
        Err(_) => true
    }
}

@test fn a_scram_challenge_is_checked() {
    assert(!refused("r=abcdef,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096"), "a good one")
    assert(refused("r=xyzdef,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096") && refused("r=abc,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096"), "a nonce that does not extend ours")
    assert(refused("r=abcdef,s=!!!,i=4096") && refused("r=abcdef,s=,i=4096") && refused("r=abcdef,i=4096"), "a salt that is not base64, or missing")
    assert(refused("r=abcdef,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=0") && refused("r=abcdef,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=99999999999") && refused("r=abcdef,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=x"), "an iteration count out of reason")
    assert(refused("") && refused(",,,") && refused("r=,s=,i="), "nothing at all")
}

@test fn connection_urls() {
    let o = parse_url("postgres://app:s3cr%40t@db.example.com:6432/shop?sslmode=verify-full&sslrootcert=/etc/ca.pem") or panic("a URL")
    assert(o.host == "db.example.com" && o.port == 6432 && o.user == "app" && o.database == "shop", "host, port, user, database")
    assert(o.sslmode == "verify-full" && o.sslrootcert == "/etc/ca.pem" && !o.allow_md5 && !o.allow_cleartext, "the options; the old methods stay off")
    let short = parse_url("postgresql://me@localhost") or panic("a URL")
    assert(short.port == 5432 && short.user == "me" && short.password == "" && short.database == "" && short.sslmode == "disable", "the defaults")
    let bad: [4]string = [
        "mysql://a@b/c",
        "postgres://a@b/c?sslmode=require&pool=5",
        "not a url",
        "",
    ]
    for i in 0..bad.len() {
        match parse_url(bad[i]) {
            Ok(_)  => panic(f"{bad[i]} should be refused")
            Err(e) => assert(f"{e.kind}" == "arguments", "by kind")
        }
    }
    var wrong = options()
    wrong.user = "u"
    wrong.sslmode = "prefer"
    match open_with(wrong) {
        Err(e) => assert(f"{e.kind}" == "arguments", "an sslmode this driver does not have")
        Ok(_)  => panic("want an error")
    }
}

@test fn conversions() {
    assert(rfc3339("2026-11-19", 1082) == "2026-11-19" && rfc3339("2026-11-19 18:30:15.5", 1114) == "2026-11-19T18:30:15.5Z", "date and timestamp")
    assert(rfc3339("2026-11-19 18:30:15+00", 1184) == "2026-11-19T18:30:15+00:00" && rfc3339("2026-11-19 18:30:15.25-05:30", 1184) == "2026-11-19T18:30:15.25-05:30", "timestamptz")
    assert(rfc3339("1890-01-01 00:00:00+00:09:21", 1184) == "1890-01-01T00:00:00+00:09", "an offset with seconds, as old dates have")
    let e = server_error("SERROR\x00C23505\x00Mduplicate key\x00Dmore\x00\x00")
    assert(f"{e.kind}" == "constraint" && e.state == "23505" && e.text == "duplicate key", "an error message taken apart")
    assert(f"{server_error("").kind}" == "database" && f"{server_error("C57014").kind}" == "database" && f"{server_error("C57014\x00\x00").kind}" == "cancelled", "and damaged ones")
}

// ---------------------------------------------------------------------
// A server that says what it is told to

fn message(kind: u8, body: string) -> string {
    return frame(kind, body)
}

fn u32be(v: u32) -> string {
    var sb = strbuf()
    binary.push_u32_be(&sb, v)
    return sb.into_string()
}

// What a server says to a client that connects, prepares "select 42"
// and runs it: three answers, one for each thing the client sends.
fn script() -> List[string] {
    var out = List[string]()
    out.push(message('R', u32be(0)) + message('S', "server_version\x0016\x00") + message('K', u32be(7) + u32be(9)) + message('Z', "I"))
    out.push(message('1', "") + message('t', "\x00\x00") + message('T', "\x00\x01x\x00" + u32be(0) + "\x00\x00" + u32be(23) + "\x00\x04" + u32be(0xFFFFFFFF) + "\x00\x00") + message('Z', "I"))
    out.push(message('2', "") + message('D', "\x00\x01" + u32be(2) + "42") + message('C', "SELECT 1\x00") + message('Z', "I"))
    return out
}

// Serves count connections, each with the answers its channel gives.
fn serve(l: own net.Listener, scripts: own chan List[string]) {
    loop {
        let answers = <-scripts or break
        var conn = l.accept() or break
        for i in 0..answers.len() {
            // A client stuck waiting for bytes that will not come sends
            // nothing more: give up on it, which closes the connection.
            conn.set_stop(time.after(time.milliseconds(40)))
            let asked = conn.read(65536) or ""
            if asked.len() == 0 { break }
            conn.write(answers[i]) or break
        }
        conn.close()
    }
}

fn ask(port: int) -> Result[i64, sql.Error] {
    var o = options()
    o.host = "127.0.0.1"
    o.port = port
    o.user = "u"
    o.max_message = 1 << 20
    let db = open_with(o)?
    let row = db.query_row("select 42", [])?
    return row.int(0)
}

struct Xor { s: u64 }

fn (x: inout Xor) next() -> u64 {
    x.s = x.s ^ (x.s << 13)
    x.s = x.s ^ (x.s >> 7)
    x.s = x.s ^ (x.s << 17)
    return x.s
}

fn damaged(x: inout Xor, s: string) -> string {
    var sb = strbuf()
    let cut = x.next() % 4 == 0
    let stop = size(x.next() % u64(s.len() + 1))
    for i in 0..s.len() {
        if cut && i == stop { break }
        if x.next() % 12 == 0 {
            sb.push_byte(u8.truncate(x.next()))
        } else {
            sb.push_byte(s[i])
        }
    }
    return sb.into_string()
}

@test fn a_hostile_server_is_an_error_not_a_panic() {
    let l = net.listen("127.0.0.1:0") or panic("a listener")
    let (_, port_text) = net.split_host_port(l.addr()) or panic("an address")
    let port = strings_to_int(port_text)
    let scripts = chan List[string](1)
    spawn serve(l, scripts.copy())

    scripts <- script()
    match ask(port) {
        Ok(v)  => assert(v == 42, "the honest script is a server the driver understands")
        Err(e) => panic(f"the honest script fails: {e.message()}")
    }

    // A row announced as a gigabyte: refused at once, nothing allocated.
    var huge = script()
    huge[2] = message('2', "") + "D" + u32be(0x40000004)
    scripts <- huge
    match ask(port) {
        Err(e) => assert(f"{e.kind}" == "connection", "a length over the limit")
        Ok(_)  => panic("want an error")
    }
    // A row that says it has more columns and bytes than it holds.
    var lying = script()
    lying[2] = message('2', "") + message('D', "\xff\xff" + u32be(1000) + "42") + message('C', "SELECT 1\x00") + message('Z', "I")
    scripts <- lying
    match ask(port) {
        Err(e) => assert(e.text == "the server sent a malformed row", "a row that lies about itself")
        Ok(_)  => panic("want an error")
    }

    var x = Xor{ s: 20261119 }
    var failed: size = 0
    for _ in 0..120 {
        var s = script()
        let which = size(x.next() % 3)
        s[which] = damaged(&x, s[which])
        scripts <- s
        match ask(port) {
            // Damage in a place that does not matter, or a different number.
            Ok(_)  => { }
            Err(e) => {
                assert(e.message().len() > 0, "an error has a message")
                failed += 1
            }
        }
    }
    assert(failed > 60, f"most damaged conversations are errors ({failed} of 120)")
    close(scripts)
}

fn strings_to_int(s: string) -> int {
    var n = 0
    for i in 0..s.len() { n = n * 10 + int(s[i] - '0') }
    return n
}
