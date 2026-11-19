// Errors: an enum per layer, ?, or, wrap, defer and errdefer, and a
// labelled loop. SYNTAX.md §9, §17.
//
// A configuration of key=value lines is parsed and validated. Every way
// it can fail is a variant, each layer adds what it knows, and nothing
// is read from outside the program: the output is always the same.
import "strings"

/// What reading a number can fail with.
enum NumError {
    Empty
    BadDigit(text: string)
    TooLarge(text: string)
}

fn (e: NumError) message() -> string {
    return match e {
        Empty          => "no digits"
        BadDigit(text) => f"{text} is not a number"
        TooLarge(text) => f"{text} is above 65535"
    }
}

/// What loading a configuration can fail with.
enum LoadError {
    Num(NumError)
    Syntax(line: int)
    Unknown(key: string)
    Missing(key: string)
}

fn (e: LoadError) message() -> string {
    return match e {
        Num(inner)   => inner.message()
        Syntax(line) => f"line {line}: expected key=value"
        Unknown(key) => f"unknown key {key}"
        Missing(key) => f"{key} is required"
    }
}

struct Config {
    host: string
    port: int
    retries: Option[int]
}

fn number(s: string) -> Result[int, NumError] {
    if s.len() == 0 { return Err(NumError.Empty) }
    var n = 0
    for i in 0..s.len() {
        if s[i] < '0' || s[i] > '9' { return Err(NumError.BadDigit(text: s.copy())) }
        n = n * 10 + int(s[i] - '0')
        if n > 65535 { return Err(NumError.TooLarge(text: s.copy())) }
    }
    return Ok(n)
}

fn load(text: string) -> Result[Config, LoadError] {
    var host: Option[string] = None
    var port: Option[int] = None
    var retries: Option[int] = None
    var n = 0
    for line in strings.split(text, "\n") {
        n += 1
        if line.len() == 0 { continue }
        // or with a return: an absence becomes this layer's error.
        let eq = strings.index(line, "=") or return Err(LoadError.Syntax(line: n))
        let value = line[eq + 1..]
        match line[..eq] {
            "host"    => { host = Some(value.copy()) }
            // The ? lifts a NumError into LoadError.Num: the variant
            // whose payload is that type.
            "port"    => { port = Some(number(value)?) }
            "retries" => { retries = Some(number(value)?) }
            other     => return Err(LoadError.Unknown(key: other.copy()))
        }
    }
    return Ok(Config{
        host: host or return Err(LoadError.Missing(key: "host")),
        port: port or return Err(LoadError.Missing(key: "port")),
        retries: retries,
    })
}

// The caller that does not care which error it was returns the boxed
// Error: wrap attaches a sentence and boxes, ? propagates.
fn report(name: string, text: string) -> Result[string, Error] {
    defer print(f"  {name}: done")
    errdefer print(f"  {name}: giving up")
    let cfg = load(text).wrap(f"loading {name}")?
    // or with a value: the default.
    let retries = cfg.retries or 3
    return Ok(f"{cfg.host}:{cfg.port}, {retries} retries")
}

fn main() -> Result[(), Error] {
    let names = ["good", "defaults", "bad port", "big port", "no port", "typo", "junk"]
    let texts = [
        "host=example.org\nport=8080\nretries=5",
        "host=localhost\n\nport=80",
        "host=example.org\nport=80a",
        "host=example.org\nport=99999",
        "host=example.org",
        "host=example.org\nprot=80",
        "host=example.org\nport",
    ]
    for i in 0..names.len() {
        match report(names[i], texts[i]) {
            Ok(line) => print(f"{names[i]}: {line}")
            Err(e)   => print(f"{names[i]}: error: {e}")
        }
    }

    // A caller that does care matches the variants, all of them.
    for text in ["port=", "host=h\nport=1", "=", "host"] {
        let verdict = match load(text) {
            Ok(cfg)   => f"ok, port {cfg.port}"
            Err(kind) => match kind {
                Num(inner)   => f"a number: {inner.message()}"
                Syntax(line) => f"syntax on line {line}"
                Unknown(key) => f"unknown key \"{key}\""
                Missing(key) => f"missing {key}"
            }
        }
        print(f"{strings.replace(text, "\n", " / ")} => {verdict}")
    }

    // or with a panic: failure here would be a bug in this program.
    let answer = number("42") or panic("42 is a number")
    // A Result cannot be dropped on the floor; discard says it is meant.
    discard number("forty-two")
    print(f"answer {answer}")

    // The first row with a bad cell ends the search for both loops.
    let rows = ["1 2 3", "4 x 6", "7 8 9"]
    var sum = 0

    outer:
    for row in rows {
        for cell in strings.fields(row) {
            sum += number(cell) or break outer
        }
    }
    print(f"sum before the bad cell: {sum}")

    // An error returned from main is printed with its chain, and the
    // program exits non-zero; this one ends well.
    let last = report("last", "host=::1\nport=22")?
    print(f"last: {last}")
    return Ok(())
}
