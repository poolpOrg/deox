// match own consumes the subject: payloads move into the bindings.
enum Msg {
    Text(string)
    Binary(bytes: List[int])
    Ping
}

fn take(s: own string) -> size { return s.len() }

fn reply(msg: own Msg) -> string {
    return match own msg {
        Text(s)   => s
        Binary(b) => f"{b.len()} bytes"
        Ping      => "pong"
    }
}

fn main() {
    let m = Msg.Text("hello")
    let n = match own m {
        Text(s) => take(s)
        _       => 0
    }
    mut xs = List[int]()
    xs.push(1)
    xs.push(2)
    print(f"{n} {reply(Msg.Text("there"))} {reply(Msg.Binary(bytes: xs))} {reply(Msg.Ping)}")
}
