// Functions whose last statement is not a return, though every path
// returns: a match whose arms all return, a loop that is only left by
// a return, a call that never comes back. The generated C must not
// read as if control could fall off the end.

enum Shape {
    Dot
    Line(len: int)
    Box(w: int, h: int)
}

fn area(s: Shape) -> int {
    match s {
        Dot       => return 0
        Line(len) => return len
        Box(w, h) => return w * h
    }
}

fn first_over(xs: []int, limit: int) -> int {
    mut i: size = 0
    loop {
        if i == xs.len() { return -1 }
        if xs[i] > limit { return xs[i] }
        i += 1
    }
}

fn fail(what: string) -> never {
    panic(f"failed: {what}")
}

fn checked(n: int) -> int {
    if n >= 0 { return n }
    return fail("negative")
}

fn name(s: Shape) -> string {
    let n = match s {
        Dot       => "dot"
        Line(_)   => "line"
        Box(w, h) => match w == h {
            true  => "square"
            false => "box"
        }
    }
    return n
}

fn main() {
    let xs = [3, 9, 4]
    print(f"{area(Shape.Dot)} {area(Shape.Line(len: 4))} {area(Shape.Box(w: 2, h: 5))}")
    print(f"{first_over(xs, 3)} {first_over(xs, 10)} {checked(7)}")
    let pick = fn(s: Shape) -> int {
        match s {
            Dot => return 1
            _   => return 2
        }
    }
    print(f"{pick(Shape.Dot)} {pick(Shape.Line(len: 1))}")
    print(f"{name(Shape.Dot)} {name(Shape.Line(len: 1))} {name(Shape.Box(w: 1, h: 1))} {name(Shape.Box(w: 1, h: 2))}")
}
