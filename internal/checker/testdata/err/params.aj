// What a default argument and a variadic part refuse.
struct Conn {
    host: string
}

interface Dialer {
    fn dial(addr: string, timeout: int = 30) -> int        // ERROR "an interface method takes no default: it is called through a table that passes every argument"
    fn all(addrs: ..string) -> int                         // ERROR "an interface method has no variadic part"
}

extern "c" fn c_abs(x: i32 = 0) -> i32                     // ERROR "function takes no default: C is passed every argument"

extern "c" fn c_sum(n: i32, xs: ..i32) -> i32              // ERROR "function has C's variadic part, written"

fn grow(buf: inout strbuf = strbuf()) {                    // ERROR "parameter buf is inout and takes no default: the caller names the place it lets the function change"
    buf.push("x")
}

fn keep(s: own string = "x") -> string {                   // ERROR "parameter s is own and takes no default: the caller names the value it gives up"
    return s
}

fn order(a: int = 1, b: int) -> int {                      // ERROR "parameter b follows a, which has a default, and so needs one too: arguments are left out from the end"
    return a + b
}

fn first(xs: ..int, n: int) -> int {                       // ERROR "the variadic parameter xs must be the last one"
    return n
}

fn owned(xs: own ..string) -> size {                       // ERROR "the variadic parameter xs is a borrow of the arguments the call packs; it cannot be own"
    return 0
}

fn both(sep: string = ",", parts: ..string) -> size {      // ERROR "the variadic parameter parts cannot follow sep, which has a default"
    return parts.len()
}

fn views(xs: ..[]int) -> size {                            // ERROR "the variadic parameter xs cannot hold slices"
    return xs.len()
}

fn generic[T](x: own T, y: T = 0) -> T {                   // ERROR "parameter y has a type that depends on a type parameter and takes no default"
    return x
}

fn window(xs: []int = [1, 2]) -> size {                    // ERROR "parameter xs is a slice and takes no default"
    return xs.len()
}

fn pad(text: string, width: size = text.len()) -> size {   // ERROR "the default of width cannot read text: a default is evaluated for the call, in the package's scope, and sees no parameter"
    return width
}

fn wrong(n: int = "three") -> int {                        // ERROR "cannot use"
    return n
}

fn (c: Conn) get(path: string = c.host) -> string {        // ERROR "the default of path cannot read c"
    return path.copy()
}

fn connect(addr: string, timeout: int = 30, retries: int = 3) -> int {
    return timeout + retries
}

fn sum(xs: ..int) -> int {
    var s = 0
    for x in xs { s += x }
    return s
}

fn join(sep: string, parts: ..string) -> size {
    return sep.len() + parts.len()
}

fn pick(xs: ..string) -> borrow string {
    return xs[0]
}

fn bump(n: inout int) -> int {
    n += 1
    return n
}

fn clear(s: inout string) -> string {
    s = ""
    return "x"
}

fn calls() {
    discard connect()                                      // ERROR "missing argument addr in call to connect"
    discard connect("a", 1, 2, 3)                          // ERROR "too many arguments to connect: it takes 3"
    discard connect("a", timeout: 1, timeout: 2)           // ERROR "parameter timeout is given twice"
    discard connect("a", delay: 1)                         // ERROR "connect has no parameter named delay"
    let xs = [1, 2, 3]
    discard sum(1, ..xs)                                   // ERROR "the variadic part of sum is the arguments written one by one or one ..xs, not both"
    discard sum(..xs, 4)                                   // ERROR "the variadic part of sum is the arguments written one by one or one ..xs, not both"
    discard sum(xs: 1)                                     // ERROR "the variadic parameter xs takes its arguments by position"
    discard sum(xs)                                        // ERROR "sum takes the elements of its variadic part xs one by one; spread the list there: ..xs"
    discard sum(1, "two")                                  // ERROR "cannot use"
    discard connect("a", ..xs)                             // ERROR "connect has no variadic parameter to spread ..xs into"
    let f = connect
    discard f("a")                                         // ERROR "missing argument timeout in call to function: a default belongs to the function's declaration"
    let g = sum
    discard g(1)                                           // ERROR "cannot use untyped int constant as []int"
    var a = f"a{1}"
    let b = f"b{2}"
    discard join(a, b, clear(&a))                          // ERROR "a"
    let kept = pick(a, b)                                  // ERROR "temporary"
    discard kept
    var n = 1
    discard sum(n, bump(&n))
}

fn main() {
    calls()
}
