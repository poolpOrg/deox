// A value used after it was moved: what to do depends on whether its
// type can be copied.

import "os"

struct Guard {
    name: string
}

fn (g: own Guard) drop() {
    print(g.name)
}

struct Pair {
    left: Guard
    right: string
}

fn keep(s: own string) { }

fn take(g: own Guard) { }

fn hold(p: own Pair) { }

fn share(h: own ref Pair) { }

fn close_it(f: own os.File) { }

fn sink[T](x: own T) { }

fn twice[T](x: own T) {
    sink(x)
    sink(x)  // ERROR "x was moved at line 32 and cannot be used again; T is not known to be copyable (bound it [T: copyable] to copy it), so x can be used once"
}

fn main() {
    let s = "text"
    keep(s)
    keep(s)  // ERROR "s was moved at line 38 and cannot be used again; call s.copy() at line 38 if both uses are needed"

    let g = Guard{ name: "g" }
    take(g)
    take(g)  // ERROR "g was moved at line 42 and cannot be used again; Guard cannot be copied, so g can be used once: borrow it at line 42 instead (pass it without own), or restructure so that the move is its last use"

    let p = Pair{ left: Guard{ name: "l" }, right: "r" }
    hold(p)
    hold(p)  // ERROR "Pair cannot be copied, so p can be used once: borrow it at line 46 instead (pass it without own), or restructure so that the move is its last use, or take it apart with let Pair{ ... } = p and move the fields"

    let h = ref Pair{ left: Guard{ name: "h" }, right: "r" }
    share(h)
    share(h)  // ERROR "h was moved at line 50 and cannot be used again; call h.copy() at line 50 to pass a second handle: copying a ref copies the handle, and both name the same object"

    let f = os.open("x") or return
    close_it(f)
    close_it(f)  // ERROR "os.File cannot be copied, so f can be used once"

    let q = Guard{ name: "q" }
    for i in 0..2 {
        take(q)  // ERROR "q is moved inside a loop; the next iteration would use a moved value. Move it outside the loop, or: Guard cannot be copied"
    }
}
