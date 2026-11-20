// The fixture of the coverage tests: each construct that makes a basic
// block, with tests that take some paths and leave others.
//
// A comment `cov:` lists the blocks that start on its line, in order:
// `+N` for a block of N statements that the tests run, `-N` for one
// they do not. The Go test reads them and wants exactly those blocks.

import "example.com/cover/dep"

pub enum Op {
    Add
    Sub
    Halt
}

/// An if with an else; the tests pass a negative number only.
pub fn sign(x: int) -> int {
    if x < 0 {  // cov: +1
        return -1  // cov: +1
    } else {
        return 1  // cov: -1
    }
}

/// An else-if chain and what follows it.
pub fn grade(n: int) -> string {
    if n > 90 {  // cov: +1
        return "a"  // cov: -1
    } else if n > 50 {  // cov: +1
        return "b"  // cov: +1
    }
    return "c"  // cov: -1
}

/// Blocks written on one line.
pub fn digit(s: string) -> Option[int] {
    if s.len() != 1 || s[0] < '0' || s[0] > '9' { return None }  // cov: +1 +1
    return Some(int(s[0]) - 48)                                  // cov: +1
}

/// Match arms without braces, and one with.
pub fn name(op: Op) -> string {
    return match op {  // cov: +1
        Add  => "add"  // cov: +1
        Sub  => "sub"  // cov: -1
        Halt => {
            let s = "halt"  // cov: -2
            s
        }
    }
}

/// Arms that are an assignment or a jump, in a loop that runs.
pub fn tally(ops: []Op) -> int {
    var n = 0  // cov: +2
    for op in ops {
        match op {  // cov: +1
            Add  => n += 1  // cov: +1
            Sub  => n -= 1  // cov: -1
            Halt => break   // cov: -1
        }
    }
    return n  // cov: +1
}

/// A loop that runs zero times.
pub fn drain(n: int) -> int {
    var left = n  // cov: +2
    while left > 0 {
        left -= 1  // cov: -1
    }
    return left  // cov: +1
}

/// An early return: nothing after the if runs.
pub fn clamp(x: int) -> int {
    if x > 100 {  // cov: +1
        return 100  // cov: +1
    }
    let y = x * 2  // cov: -2
    return y
}

/// A closure that is made and never called.
pub fn lazy(run: bool) -> int {
    let f = fn() -> int {  // cov: +1
        return 7  // cov: -1
    }
    if run {  // cov: +1
        return f()  // cov: -1
    }
    return 0  // cov: +1
}

fn apply(f: fn(int) -> int, x: int) -> int {
    return f(x)  // cov: +1
}

/// A closure written as an expression, and called.
pub fn bump(x: int) -> int {
    return apply(fn(v) => v + 1, x)  // cov: +1 +1
}

/// `or return`: the first is not taken, the second is.
pub fn add_digits(a: string, b: string) -> Option[int] {
    let x = digit(a) or return None  // cov: +1 -1
    let y = digit(b) or return None  // cov: +1 +1
    return Some(x + y)               // cov: -1
}

/// `?`: what follows one that propagates does not run.
pub fn mul_digits(a: string, b: string) -> Option[int] {
    let x = digit(a)?   // cov: +1
    let y = digit(b)?   // cov: +1
    return Some(x * y)  // cov: -1
}

/// An `or` with a block, taken.
pub fn digit_or_zero(s: string) -> int {
    return digit(s) or {  // cov: +1
        let zero = 0  // cov: +2
        zero
    }
}

/// A deferred block.
pub fn deferred() -> int {
    var n = 0  // cov: +2
    defer {
        n += 1  // cov: +1
    }
    n = 10  // cov: +2
    return n
}

/// A select: the channel is empty, so the default is taken.
pub fn poll(c: chan int) -> int {
    select {  // cov: +1
        case v := <-c:
            return v or -2  // cov: -1
        default:
            return -1  // cov: +1
    }
}

fn double(x: int) -> int {
    return x * 2  // cov: +1
}

/// Code that only a spawned task runs.
pub fn in_task(x: int) -> int {
    let out = chan int(1)  // cov: +3
    let tx = out.copy()
    spawn fn() {
        tx <- double(x)  // cov: +1
    }
    return <-out or 0  // cov: +1
}

/// Only the test that panics calls this: its blocks are in the profile
/// because a panic writes one too.
pub fn explode(really: bool) -> int {
    if really {  // cov: +1
        panic("the fixture panics")  // cov: +1
    }
    return 0  // cov: -1
}

/// The dependency's generic function, at two types.
pub fn largest_of_each() -> (int, string) {
    return (dep.largest(1, 2), dep.largest("b", "a"))  // cov: +1
}

/// Nothing calls this.
pub fn unused(x: int) -> int {
    return x + 1  // cov: -1
}

/// A guard is a block of its own: reached when its pattern matched,
/// and its arm's body ran only when it then held.
pub fn size_of(n: int) -> string {
    return match n {  // cov: +1
        0                    => "none"   // cov: +1
        x if x < 0           => "debt"   // cov: +1 -1
        x if x < 10          => "few"    // cov: +1 +1
        x if x > 99 && x < 0 => "never"  // cov: -1 -1
        _                    => "many"   // cov: -1
    }
}

/// A default is evaluated by the calls that leave the argument out:
/// the first ran, the second was always passed.
pub fn padded(text: string, width: size = 4, fill: string = unused_fill()) -> size {  // cov: +1 -1
    return text.len() + width + fill.len()  // cov: +1
}

fn unused_fill() -> string {
    return "."  // cov: -1
}

/// The elements of a variadic part are arguments like any others.
pub fn count_of(parts: ..string) -> size {
    return parts.len()  // cov: +1
}
