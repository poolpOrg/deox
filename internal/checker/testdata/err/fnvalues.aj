import "strings"

fn strings() -> int { return 1 }                   // ERROR "is the name of an import of this package"

fn ident[T](x: own T) -> T { return x }
fn shout(s: string) -> string { return strings.to_upper(s) }
fn twice(f: fn(string) -> string, s: string) -> string { return f(f(s)) }
fn apply(f: fn(int) -> int, x: int) -> int { return f(x) }

struct Counter { n: int }
fn (c: Counter) bump(x: int) -> int { return c.n + x }

fn main() {
    discard twice(ident, "x")                       // ERROR "ident is generic; wrap it in a closure"
    discard apply(shout, 1)                         // ERROR "shout has type fn(string) -> string, not fn(int) -> int"
    let c = Counter{ n: 1 }
    discard apply(c.bump, 1)                        // ERROR "bump is a method"
    let f = shout
    discard f("ok")
    var k = 2
    let out = chan int(1)
    spawn run(fn(x) => x + k, out.copy())              // ERROR "does not satisfy shareable"
    let dbl = fn(x: int) => x * 2
    spawn run(dbl, out.copy())
}

fn run[F: fn(int) -> int + shareable](f: own F, out: own chan int) { out <- f(1) }
