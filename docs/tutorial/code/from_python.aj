// The snippets of docs/from-python.md, in one program that compiles.
import "json"
import "os"
import "strings"

struct User {
    name: string
    age: int
}

enum Colour {
    Red
    Green
    Blue
}

enum LookupError {
    NoSuchUser(name: string)
}

fn (e: LookupError) message() -> string {
    return match e {
        NoSuchUser(name) => f"no user called {name}"
    }
}

fn (u: User) greeting() -> string { return f"hello, {u.name}" }

fn (u: inout User) birthday() { u.age += 1 }

fn square(x: int) -> int { return x * x }

fn lookup(users: List[User], name: string) -> Result[User, LookupError] {
    for u in users {
        if u.name == name { return Ok(u.copy()) }
    }
    return Err(LookupError.NoSuchUser(name: name.copy()))
}

fn main() -> Result[(), Error] {
    let x = 42
    var total = 0
    let pi = 3.14159
    let ok = true && !false
    let name = "ada"

    var xs = List[int]()
    xs.push(3)
    xs.push(1)
    let n = xs.len()
    let last = xs[n - 1]
    let maybe = xs.get(10) or 0
    xs.sort(fn(a, b) { return a < b })
    let squares = xs.map(fn(v) => v * v)
    let evens: List[int] = collect(filter(range(0, 10), fn(v) => v % 2 == 0))

    var ages = Map[string, int]()
    ages["ada"] = 36
    let age = ages.get("bob") or 0
    if ages.contains("ada") { ages["ada"] += 1 }
    for (k, v) in ages { print(f"{k} is {v}") }
    var seen = Set[string]()
    discard seen.insert("ada")

    for i in 0..5 { total += i }
    for v in xs { total += v }
    for (i, v) in enumerate(xs.copy().into_iter()) { total += int(i) * v }
    while total > 100 { total -= 10 }

    let pair = (1, "one")
    let (num, word) = pair
    let colour = Colour.Green
    let label = match colour {
        Red   => "stop"
        Green => "go"
        Blue  => "?"
    }
    let size_word = if n > 1 { "several" } else { "one" }

    var u = User{ name: "ada", age: 36 }
    u.birthday()
    var users = List[User]()
    users.push(u.copy())
    let found = lookup(users, "ada")?
    match lookup(users, "bob") {
        Ok(other) => print(other.greeting())
        Err(e)    => print(e.message())
    }

    let s = f"{name} is {found.age}, pi is {pi:.2f}"
    let parts = strings.split("a,b,c", ",")
    let joined = strings.join(parts, "-")
    let upper = strings.to_upper(name)
    let number = strings.parse_int("12") or 0
    let trimmed = strings.trim_space("  hi  ")
    print(f"{s} {joined} {upper} {number} {trimmed} {name.len()} {name[0..2]} {strings.contains(name, "d")}")

    let text = os.read_file("/etc/hostname") or ""
    with f = os.open("/etc/hostname")? {
        let data = f.read_all()?
        print(f"{data.len() == text.len()}")
    }
    let doc = json.parse("{\"n\": 1}")?
    let value = (doc.get("n") or return Ok(())).as_number() or 0.0

    assert(square(4) == 16, "square")
    print(f"{x} {ok} {last} {maybe} {squares.len()} {evens.len()} {age} {seen.len()} {num} {word} {label} {size_word} {value} {os.args().len()}")
    return Ok(())
}

fn dial(addr: string, timeout: int = 30) -> int {
    return int(addr.len()) + timeout
}

fn total(xs: ..int) -> int {
    var sum = 0
    for x in xs { sum += x }
    return sum
}

fn arguments(a: string, numbers: List[int]) -> int {
    return dial(a, timeout: 5) + total(..numbers) + total(1, 2)
}
