struct Conn {
    name: string
}

fn finish(c: own Conn) {
    print(f"closing {c.name}")
}

fn main() {
    let c = Conn{ name: "db" }
    finish(c)
    print(c.name)
}
