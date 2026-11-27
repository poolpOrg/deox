// Defaults, a variadic part and a spread keep one spelling.
fn connect(addr: string, timeout: int = 30, retries: int = limit(2) + 1) -> int { return timeout + retries }

fn limit(n: int = 1) -> int { return n }

fn join(first: string, rest: ..string) -> string { return first.copy() }

fn (c: Conn) get(
    path: string = "/",
    tries: int = 1,
) -> string { return path.copy() }

fn main() {
    let xs = ["b", "c"]
    discard connect("a", retries: 1)
    discard join("a", ..xs)
    discard join("a", rest: ..xs[1..])
    discard join(
        "a",
        "b",
        "c",
    )
}
