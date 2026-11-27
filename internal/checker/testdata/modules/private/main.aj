import "example.com/private/box"

fn main() {
    mut b = box.make()
    print(f"{b.shown()} {b.n}")
    print(f"{b.hidden()}")
    b.bump()
    print(f"{box.Kind.A.code()}")
    let c = box.Box.inner()
    let box.Guard{ n } = box.guard()
    print(f"{box.guard().into_n()}")
}
