// if let and while let take `own` as match does: the subject is consumed
// and the payloads move into the bindings.
struct Res {
    name: string
}

fn (r: own Res) drop() { print(f"drop {r.name}") }

enum Msg {
    Text(string)
    Held(Res)
    Ping
}

struct Job {
    res: Res
    left: int
}

// A job runs and hands back what follows it.
fn (j: own Job) run() -> Option[Job] {
    print(f"run {j.res.name} {j.left}")
    if j.left == 0 { return None }
    return Some(Job{ res: Res{ name: f"{j.res.name}'" }, left: j.left - 1 })
}

fn take(s: own string) -> size { return s.len() }

fn keep(r: own Res) -> string { return r.name.copy() }

fn text_len(m: own Msg) -> size {
    if let Text(s) = own m {
        return take(s)
    }
    return 0
}

fn name_of(m: own Msg) -> string {
    return if let Held(r) = own m { keep(r) } else { "none" }
}

fn main() {
    print(f"{text_len(Msg.Text("hello"))} {text_len(Msg.Ping)}")
    print(f"{text_len(Msg.Held(Res{ name: "unmatched" }))}")
    print(name_of(Msg.Held(Res{ name: "held" })))
    print(name_of(Msg.Text("t")))

    let m = Msg.Held(Res{ name: "else" })
    if let Text(s) = own m {
        print(s)
    } else {
        print("not text")
    }
    print("after if")

    mut next = Some(Job{ res: Res{ name: "job" }, left: 2 })
    while let Some(j) = own next {
        next = j.run()
    }
    print("ran")

    mut o: Option[string] = Some("opt".copy())
    if let Some(s) = own o {
        print(f"{take(s)}")
    }
    let none: Option[Res] = None
    if let Some(r) = own none {
        print(keep(r))
    }

    mut left = 2
    mut cur = Msg.Held(Res{ name: "loop" })
    while let Held(r) = own cur {
        left -= 1
        cur = if left > 0 { Msg.Held(Res{ name: "again" }) } else { Msg.Text("stop") }
    }
    print("end")
}
