import "example.com/private/box"

fn main() {
    var b = box.make()
    print(f"{b.shown()} {b.n}")
    print(f"{b.hidden()}")
    b.bump()
    print(f"{box.Kind.A.code()}")
    let c = box.Box.inner()
}
