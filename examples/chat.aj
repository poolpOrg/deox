// chat: a chat broker over TCP with a line protocol.
//
//   chat serve PORT   serve on 127.0.0.1:PORT until interrupted
//   chat selftest     start a broker in-process, run scripted clients
//                     against it, and print what each one received
//
// Commands, one per line: NICK name, JOIN room, LEAVE room,
// SAY room text, QUIT. Every command is answered with one line
// starting OK or ERR. What happens in a room reaches its members as
// events: JOIN room nick, PART room nick, NICK old new, MSG room nick text.
//
// One task, the broker, owns the rooms and the membership and takes
// commands over a channel. Every connection has a reader task that
// turns lines into commands and a writer task fed by a bounded queue.
// The broker never waits on a queue: a member whose queue is full when
// a line is due loses that line and is dropped from the broker, which
// tells the rooms it was in. A context stops the accept loop, the
// broker and every connection; each connection has a child of it, so
// dropping one member stops both of its tasks.
import "context"
import "io"
import "net"
import "os"
import "strings"
import "sync"

let queue_len: size = 32
let max_line: size = 1024

enum Cmd {
    Attach(id: int, out: chan string, ctx: context.Context)
    Line(id: int, text: string)
    Gone(id: int)
}

struct Member {
    nick: string
    out: chan string
    ctx: context.Context
}

struct Broker {
    members: Map[int, Member]
    rooms: Map[string, List[int]]
    slow: List[int]
}

// send queues a line for one member without waiting; a member with a
// full queue is marked slow and reaped after the command in hand.
fn (b: inout Broker) send(id: int, line: string) {
    let m = b.members.get(id) or return
    select {
        case m.out <- line.copy():
            { }
        default:
            // m borrows b.members only, so b.slow is free to change.
            if !b.slow.contains(id) { b.slow.push(id) }
    }
}

fn (b: inout Broker) broadcast(room: string, line: string) {
    let ids = (b.rooms.get(room) or return).copy()
    for id in ids { b.send(id, line) }
}

fn (b: Broker) nick(id: int) -> string {
    return match b.members.get(id) {
        Some(m) => m.nick.copy()
        None    => "?"
    }
}

fn (b: Broker) in_room(id: int, room: string) -> bool {
    return match b.rooms.get(room) {
        Some(members) => members.contains(id)
        None          => false
    }
}

// rooms_of lists a member's rooms, sorted: the map's order must not show.
fn (b: Broker) rooms_of(id: int) -> List[string] {
    var out = List[string]()
    for room in b.rooms.keys() {
        if b.in_room(id, room) { out.push(room.copy()) }
    }
    out.sort(fn(x, y) => x < y)
    return out
}

// leave takes a member out of a room; an empty room is forgotten.
fn (b: inout Broker) leave(id: int, room: string) {
    var members = b.rooms.remove(room) or return
    var kept = List[int]()
    for m in members {
        if m != id { kept.push(m) }
    }
    if kept.len() > 0 { b.rooms.insert(room.copy(), kept) }
}

// remove forgets a member and tells its rooms. Closing the queue lets the
// writer send what is queued and stop; cancelling stops it in mid-write.
fn (b: inout Broker) remove(id: int, why: string, cancel: bool) {
    let rooms = b.rooms_of(id)
    let m = b.members.remove(id) or return
    for room in rooms {
        b.leave(id, room)
        b.broadcast(room, f"PART {room} {m.nick}{why}")
    }
    close(m.out)
    if cancel { m.ctx.cancel() }
}

fn valid_name(s: string) -> bool {
    if s.len() == 0 || s.len() > 16 { return false }
    for i in 0..s.len() {
        let c = s[i]
        let ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
        if !ok { return false }
    }
    return true
}

fn (b: inout Broker) rename(id: int, name: string) -> string {
    if !valid_name(name) { return "ERR a nick is 1 to 16 letters, digits, - or _" }
    for other in b.members.keys() {
        if other == id { continue }
        if b.nick(other) == name { return f"ERR nick {name} is taken" }
    }
    let m = b.members.remove(id) or return "ERR not attached"
    let old = m.nick.copy()
    b.members.insert(id, Member{ nick: name.copy(), out: m.out.copy(), ctx: m.ctx.copy() })
    // Everyone who shares a room hears of it, once.
    var told = List[int]()
    for room in b.rooms_of(id) {
        for other in (b.rooms.get(room) or continue).copy() {
            if !told.contains(other) { told.push(other) }
        }
    }
    for other in told { b.send(other, f"NICK {old} {name}") }
    return f"OK you are {name}"
}

// run executes one command line for a member and returns the reply.
fn (b: inout Broker) run(id: int, line: string) -> string {
    let words = strings.split_n(strings.trim_space(line), " ", 3)
    let op = words.get(0) or ""
    let arg = words.get(1) or ""
    let text = words.get(2) or ""
    match op {
        "NICK"  => return b.rename(id, arg)
        "JOIN"  => {
            if !valid_name(arg) { return "ERR JOIN needs a room name" }
            if b.in_room(id, arg) { return f"ERR already in {arg}" }
            var members = b.rooms.remove(arg) or List[int]()
            members.push(id)
            b.rooms.insert(arg.copy(), members)
            b.broadcast(arg, f"JOIN {arg} {b.nick(id)}")
            return f"OK joined {arg}"
        }
        "LEAVE" => {
            if !b.in_room(id, arg) { return f"ERR not in {arg}" }
            b.broadcast(arg, f"PART {arg} {b.nick(id)}")
            b.leave(id, arg)
            return f"OK left {arg}"
        }
        "SAY"   => {
            if !b.in_room(id, arg) { return f"ERR not in {arg}" }
            if text.len() == 0 { return "ERR SAY needs a room and some text" }
            b.broadcast(arg, f"MSG {arg} {b.nick(id)} {text}")
            return "OK"
        }
        _       => return f"ERR unknown command {op}"
    }
}

fn (b: inout Broker) apply(cmd: own Cmd) {
    match own cmd {
        Attach(id, out, ctx) => {
            b.members.insert(id, Member{ nick: f"guest{id}", out: out, ctx: ctx })
            b.send(id, f"HELLO guest{id}")
        }
        Line(id, text)       => {
            if !b.members.contains(id) { return }
            if strings.trim_space(text) == "QUIT" {
                b.send(id, "BYE")
                b.remove(id, "", false)
            } else {
                let reply = b.run(id, text)
                b.send(id, reply)
            }
        }
        Gone(id)             => b.remove(id, "", true)
    }
    while let Some(id) = b.slow.pop() { b.remove(id, " (too slow)", true) }
}

fn broker(cmds: own chan Cmd, ctx: own context.Context, wg: own sync.WaitGroup) {
    var b = Broker{ members: Map[int, Member](), rooms: Map[string, List[int]](), slow: List[int]() }
    loop {
        select {
            case c := <-cmds:
                b.apply(c or break)
            case <-ctx.done():
                break
        }
    }
    wg.done()
}

// post hands the broker a command unless the context is done first.
fn post(cmds: chan Cmd, cmd: own Cmd, ctx: context.Context) -> bool {
    var sent = false
    select {
        case cmds <- cmd:
            sent = true
        case <-ctx.done():
            { }
    }
    return sent
}

// reader turns the bytes of one connection into command lines. A line
// longer than max_line ends the connection rather than being buffered.
fn reader(id: int, conn: own ref net.Conn, cmds: own chan Cmd, ctx: own context.Context, wg: own sync.WaitGroup) {
    var pending = ""

    more:
    loop {
        let chunk = conn.read(4096) or break
        if chunk.len() == 0 { break }
        pending = pending + chunk
        loop {
            let nl = strings.index(pending, "\n") or break
            let line = pending[..nl].copy()
            pending = pending[nl + 1..].copy()
            if !post(cmds, Cmd.Line(id: id, text: line), ctx) { break more }
        }
        if pending.len() > max_line { break }
    }
    discard post(cmds, Cmd.Gone(id: id), ctx)
    wg.done()
}

// writer sends what the broker queued. When the queue is closed or the
// context is done it cancels the context, which stops the reader too.
fn writer(conn: own ref net.Conn, out: own chan string, ctx: own context.Context, wg: own sync.WaitGroup) {
    loop {
        var batch = ""
        select {
            case line := <-out:
                batch = (line or break) + "\n"
            case <-ctx.done():
                break
        }
        // Whatever else is queued by now goes out in the same write.
        loop {
            select {
                case more := <-out:
                    batch = batch + (more or break) + "\n"
                default:
                    break
            }
        }
        conn.write(batch) or break
    }
    ctx.cancel()
    wg.done()
}

fn accept_loop(l: own net.Listener, cmds: own chan Cmd, ctx: own context.Context, wg: own sync.WaitGroup) {
    var id = 0
    loop {
        var conn = l.accept_retry() or break
        id += 1
        let mine = context.with_cancel(ctx)
        conn.set_stop(mine.done())
        let out = chan string(queue_len)
        if !post(cmds, Cmd.Attach(id: id, out: out.copy(), ctx: mine.copy()), ctx) { break }
        wg.add(2)
        let shared = ref conn
        spawn reader(id, shared.copy(), cmds.copy(), mine.copy(), wg.copy())
        spawn writer(shared, out, mine, wg.copy())
    }
    wg.done()
}

// start runs a broker on the listener until ctx is done. The wait group
// counts every task, so wait() returns once all of them have stopped.
fn start(l: own net.Listener, ctx: context.Context) -> (chan Cmd, sync.WaitGroup) {
    let cmds = chan Cmd(64)
    let wg = sync.wait_group()
    var stopping = l
    stopping.set_stop(ctx.done())
    wg.add(2)
    spawn broker(cmds.copy(), ctx.copy(), wg.copy())
    spawn accept_loop(stopping, cmds.copy(), ctx.copy(), wg.copy())
    return (cmds, wg)
}

// ---- the scripted clients of the selftest

struct Client {
    name: string
    conn: io.BufReader[net.Conn]
    got: List[string]
}

// listen records what the broker sends, up to and including its reply
// to a command or its greeting, or up to the end of the connection.
fn (c: inout Client) listen() {
    while let Some(line) = c.conn.read_line() or None {
        let last = strings.starts_with(line, "OK") || strings.starts_with(line, "ERR") || strings.starts_with(line, "HELLO")
        c.got.push(line)
        if last { return }
    }
    c.got.push("(closed)")
}

fn (c: inout Client) call(line: string) -> Result[(), io.Error] {
    c.conn.source().write(line + "\n")?
    c.listen()
    return Ok(())
}

fn connect(addr: string, name: string) -> Result[Client, io.Error] {
    var c = Client{ name: name.copy(), conn: io.buffered(net.dial(addr)?), got: List[string]() }
    c.listen()
    c.call(f"NICK {name}")?
    return Ok(c)
}

// play runs a script: each step is a client's number and its command.
fn play[N: size](clients: inout List[Client], script: [N](int, string)) -> Result[(), io.Error] {
    for (who, line) in script {
        var c = clients.remove(size(who))
        c.call(line)?
        clients.insert(size(who), c)
    }
    return Ok(())
}

fn selftest() -> Result[(), Error] {
    let ctx = context.with_cancel(context.background())
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let (cmds, wg) = start(l, ctx)
    var clients = List[Client]()
    for name in ["bob", "alice", "carol"] { clients.push(connect(addr, name)?) }
    // Nobody reads for this member: the fifth line due overflows its queue.
    let mute_ctx = context.with_cancel(ctx)
    let mute = chan string(4)
    cmds <- Cmd.Attach(id: 99, out: mute.copy(), ctx: mute_ctx.copy())
    cmds <- Cmd.Line(id: 99, text: "JOIN lobby")
    play(&clients, [
        (1, "JOIN lobby"),
        (0, "JOIN lobby"),
        (1, "SAY lobby hello bob"),
        (0, "SAY lobby hi alice, how are you?"),
    ])?
    // Carol is not in the lobby yet; then she is, and in a room of her own.
    play(&clients, [
        (2, "SAY lobby can anyone hear me"),
        (2, "JOIN lobby"),
        (2, "JOIN dev"),
        (1, "JOIN dev"),
        (1, "SAY dev only carol sees this"),
    ])?
    // Nicks: one that is taken, two that are not, one that is no nick.
    play(&clients, [(0, "NICK alice"), (0, "NICK robert"), (2, "NICK caz"), (2, "NICK not/a/nick")])?
    play(&clients, [
        (0, "LEAVE lobby"),
        (0, "LEAVE lobby"),
        (2, "FROB lobby"),
        (2, "SAY lobby"),
        (2, "SAY lobby bob left"),
    ])?
    // Bob and alice quit; carol stays, so shutting down must close her
    // connection and stop every task.
    play(&clients, [(1, "QUIT"), (2, "LEAVE dev"), (0, "QUIT")])?
    ctx.cancel()
    wg.wait()
    var carol = clients.remove(2)
    carol.listen()
    clients.push(carol)
    clients.sort(fn(a, b) => a.name < b.name)
    for c in clients {
        print(f"== {c.name}")
        for line in c.got { print(f"  {line}") }
    }
    var queued = 0
    while let Some(_) = <-mute { queued += 1 }
    print(f"slow member: {queued} lines queued, then dropped: {mute_ctx.is_done()}")
    print("after shutdown: every task stopped")
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let mode = (args.get(1) or "").copy()
    if args.len() == 2 && mode == "selftest" { return selftest() }
    if args.len() != 3 || mode != "serve" {
        eprint("usage: chat serve PORT | chat selftest")
        os.exit(2)
    }
    let ctx = context.with_cancel(context.background())
    let l = net.listen(f"127.0.0.1:{args.get(2) or "0"}")?
    print(f"chat: serving on {l.addr()}")
    let (_, wg) = start(l, ctx)
    let interrupt = os.notify(os.Signal.Interrupt)
    discard <-interrupt
    ctx.cancel()
    wg.wait()
    print("chat: stopped")
    return Ok(())
}
