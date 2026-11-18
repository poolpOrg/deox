// A key-value server with a line protocol over persistent connections,
// and a client load test of it in the same program. One task owns the
// map and answers commands sent over a channel, each with its own reply
// channel; every connection is a task that buffers partial reads and
// runs any number of commands; a sweeper task expires keys on a timer.
//
//   kv                run the built-in load test against an in-process server
//   kv load W R       the load test with W connections of R rounds each
//   kv serve PORT     serve on 127.0.0.1:PORT until killed
//
// Protocol, one command per line: GET k, SET k v, DEL k, INCR k,
// EXPIRE k ms, STATS, QUIT. Replies: a value, (nil), OK, an integer,
// or ERR message.
import "io"
import "net"
import "os"
import "strings"
import "time"

enum Reply {
    Nil
    Str(string)
    Int(int)
    Ok
    Err(string)
}

enum Cmd {
    Get(key: string, reply: chan Reply)
    Set(key: string, val: string, reply: chan Reply)
    Del(key: string, reply: chan Reply)
    Incr(key: string, reply: chan Reply)
    Expire(key: string, ms: int, reply: chan Reply)
    Stats(reply: chan Reply)
    Sweep
}

struct Entry {
    val: string
    expires: int  // unix nanoseconds, 0 for never
}

fn live(e: Entry) -> bool { return e.expires == 0 || e.expires > time.unix_nanos() }

// store owns the map; every command arrives over cmds and is answered
// on its reply channel. `match own` moves the keys and values out of
// the command and into the map without a copy.
fn store(cmds: own chan Cmd) {
    var data = Map[string, Entry]()
    var ops = 0
    loop {
        let c = <-cmds or break
        ops += 1
        match own c {
            Get(key, reply)        => {
                let r = match data.get(key) {
                    Some(e) => if live(e) { Reply.Str(e.val.copy()) } else { Reply.Nil }
                    None    => Reply.Nil
                }
                reply <- r
            }
            Set(key, val, reply)   => {
                data.insert(key, Entry{ val: val, expires: 0 })
                reply <- Reply.Ok
            }
            Del(key, reply)        => {
                let n = match data.remove(key) {
                    Some(_) => 1
                    None    => 0
                }
                reply <- Reply.Int(n)
            }
            Incr(key, reply)       => {
                let current = match data.get(key) {
                    Some(e) => if live(e) { strings.parse_int(e.val) } else { Some(0) }
                    None    => Some(0)
                }
                match current {
                    Some(n) => {
                        data.insert(key, Entry{ val: f"{n + 1}", expires: 0 })
                        reply <- Reply.Int(n + 1)
                    }
                    None    => { reply <- Reply.Err("value is not an integer") }
                }
            }
            Expire(key, ms, reply) => {
                let r = match data.get(key) {
                    Some(e) => Some(Entry{ val: e.val.copy(), expires: time.unix_nanos() + ms * 1000000 })
                    None    => None
                }
                match own r {
                    Some(e) => { data.insert(key, e); reply <- Reply.Int(1) }
                    None    => { reply <- Reply.Int(0) }
                }
            }
            Stats(reply)           => { reply <- Reply.Str(f"keys={data.len()} ops={ops}") }
            Sweep                  => {
                ops -= 1
                for k in data.keys() {
                    let gone = match data.get(k) {
                        Some(e) => !live(e)
                        None    => false
                    }
                    if gone { discard data.remove(k) }
                }
            }
        }
    }
}

fn sweeper(cmds: own chan Cmd) {
    loop {
        time.sleep(20 * time.millisecond)
        cmds <- Cmd.Sweep
    }
}

// execute parses one line, runs it against the store, and renders the
// reply as the protocol spells it.
fn execute(line: string, cmds: chan Cmd) -> string {
    var words = strings.fields(line)
    let op = words.next() or return "ERR empty command"
    let reply = chan Reply(1)
    let cmd = match op {
        "GET"    => Cmd.Get(key: words.next() or return "ERR GET needs a key", reply: reply.copy())
        "SET"    => {
            let key = words.next() or return "ERR SET needs a key and a value"
            let val = words.next() or return "ERR SET needs a value"
            Cmd.Set(key: key, val: val, reply: reply.copy())
        }
        "DEL"    => Cmd.Del(key: words.next() or return "ERR DEL needs a key", reply: reply.copy())
        "INCR"   => Cmd.Incr(key: words.next() or return "ERR INCR needs a key", reply: reply.copy())
        "EXPIRE" => {
            let key = words.next() or return "ERR EXPIRE needs a key and milliseconds"
            let ms = strings.parse_int(words.next() or return "ERR EXPIRE needs milliseconds") or return "ERR milliseconds must be an integer"
            Cmd.Expire(key: key, ms: ms, reply: reply.copy())
        }
        "STATS"  => Cmd.Stats(reply: reply.copy())
        _        => return f"ERR unknown command {op}"
    }
    cmds <- cmd
    let r = <-reply or return "ERR store is gone"
    return match r {
        Nil    => "(nil)"
        Str(s) => s.copy()
        Int(n) => f"{n}"
        Ok     => "OK"
        Err(m) => f"ERR {m}"
    }
}

// handle serves one connection: bytes are buffered until a newline
// completes a command, and the connection closes with the task.
fn handle(conn: own net.Conn, cmds: own chan Cmd) {
    var pending = ""
    loop {
        let chunk = conn.read(4096) or break
        if chunk.len() == 0 { break }
        pending = pending + chunk
        loop {
            let nl = strings.index(pending, "\n") or break
            let line = strings.trim_space(pending[..nl])
            pending = pending[nl + 1..].copy()
            if line == "QUIT" { return }
            let answer = execute(line, cmds)
            conn.write(answer + "\n") or return
        }
    }
}

fn serve(l: own net.Listener, cmds: own chan Cmd) {
    loop {
        let conn = l.accept() or break
        let c = cmds.copy()
        spawn handle(conn, c)
    }
}

// ---- the client side

struct Client {
    conn: net.Conn
    pending: string
}

struct Failure {
    msg: string
}

fn (f: Failure) message() -> string { return f.msg.copy() }

fn connect(addr: string) -> Result[Client, io.Error] {
    return Ok(Client{ conn: net.dial(addr)?, pending: "" })
}

fn (c: inout Client) call(line: string) -> Result[string, io.Error] {
    c.conn.write(line + "\n")?
    loop {
        if let Some(nl) = strings.index(c.pending, "\n") {
            let answer = c.pending[..nl].copy()
            c.pending = c.pending[nl + 1..].copy()
            return Ok(answer)
        }
        let chunk = c.conn.read(4096)?
        if chunk.len() == 0 { return Ok("") }
        c.pending = c.pending + chunk
    }
}

// worker runs rounds of SET, GET and INCR over one connection and
// reports how many answers were as expected.
// A boxed Error is not shareable, so the result crosses the channel
// with its message as a string.
fn worker(id: int, addr: own string, rounds: int, done: own chan Result[int, string]) {
    let r: Result[int, string] = match run_worker(id, addr, rounds) {
        Ok(n)  => Ok(n)
        Err(e) => Err(e.message())
    }
    done <- r
}

fn run_worker(id: int, addr: string, rounds: int) -> Result[int, Error] {
    var c = connect(addr)?
    var good = 0
    for i in 0..rounds {
        let key = f"w{id}:k{i}"
        if c.call(f"SET {key} v{i}")? == "OK" { good += 1 }
        if c.call(f"GET {key}")? == f"v{i}" { good += 1 }
        let n = c.call("INCR counter")?
        if let Some(_) = strings.parse_int(n) { good += 1 }
    }
    discard c.call("QUIT")
    return Ok(good)
}

fn load_test(addr: string, workers: int, rounds: int) -> Result[(), Error] {
    let done = chan Result[int, string](size(workers))
    let t0 = time.now()
    for w in 0..workers {
        let d = done.copy()
        spawn worker(w, addr.copy(), rounds, d)
    }
    var good = 0
    for _ in 0..workers {
        let r = <-done or break
        match r {
            Ok(n)  => { good += n }
            Err(m) => { return Err(Failure{ msg: m.copy() }) }
        }
    }
    let ms = time.millis(time.now() - t0)
    var c = connect(addr)?
    let counter = c.call("GET counter")?
    let stats = c.call("STATS")?
    print(f"{workers} workers x {rounds} rounds: {good} of {workers * rounds * 3} answers right, counter {counter}, {stats}")
    // Expiry: a key with a short life is gone after the sweeper passes.
    discard c.call("SET short lived")?
    discard c.call("EXPIRE short 10")?
    time.sleep(60 * time.millisecond)
    print(f"expired key reads as {c.call("GET short")?}")
    print(f"missing key reads as {c.call("GET nothing")?}, bad command reads as {c.call("FROB x")?}")
    discard c.call("QUIT")
    print(f"{workers * rounds * 3} commands in {ms} ms")
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let cmds = chan Cmd(256)
    let store_cmds = cmds.copy()
    spawn store(store_cmds)
    let sweep_cmds = cmds.copy()
    spawn sweeper(sweep_cmds)
    if args.len() == 3 && (args.get(1) or "") == "serve" {
        let l = net.listen(f"127.0.0.1:{args.get(2) or "0"}")?
        print(f"serving on {l.addr()}")
        serve(l, cmds)
        return Ok(())
    }
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    spawn serve(l, cmds)
    if args.len() == 4 && (args.get(1) or "") == "load" {
        let w = strings.parse_int(args.get(2) or "") or return Err(Failure{ msg: "load takes two integers" })
        let r = strings.parse_int(args.get(3) or "") or return Err(Failure{ msg: "load takes two integers" })
        return load_test(addr, w, r)
    }
    return load_test(addr, 16, 50)
}
