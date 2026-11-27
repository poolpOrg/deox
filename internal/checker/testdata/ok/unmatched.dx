struct Res {
    name: string
}

fn (r: own Res) drop() { print(f"drop {r.name}") }

enum Msg {
    Text(string)
    Held(Res)
    Ping
}

fn make(n: string) -> Msg { return Msg.Held(Res{ name: n.copy() }) }

fn main() {
    if let Text(s) = make("iflet") {
        print(s)
    }
    print("after if")
    match make("match") {
        Text(s)        => print(s)
        Ping | Held(_) => print("or arm")
    }
    print("after match")
    match own make("matchown") {
        Text(s) => print(s)
        _       => print("wild")
    }
    print("after match own")
    mut n = 0
    while let Text(s) = make("whilelet") {
        n += 1
    }
    print("end")
}
