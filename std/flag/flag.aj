// Command-line flags: declare them with a default and a help line,
// parse the arguments, read them by type, and print a usage text.
//
//   var f = flag.set("tool", "does a thing")
//   f.bool("verbose", "v", "say more")
//   f.int("jobs", "j", 4, "parallel jobs")
//   f.parse_or_exit(os.args())
//   if f.get_bool("verbose") { ... }
//   for path in f.rest() { ... }
//
// A flag is --name value, --name=value or -s value with its short
// name; a bool flag is --name alone, or --name=false. -- ends the
// flags; what follows, and anything that is not a flag, is positional.
import "os"
import "strings"
import "time"

/// Why the arguments did not parse; Help when --help or -h was given.
pub enum Error {
    /// An argument looked like a flag and names none that was declared;
    /// name is the argument as written.
    Unknown(name: string)
    /// The last argument is a flag that takes a value, and none follows.
    Missing(name: string)
    /// The value does not parse as the flag's type.
    Bad(name: string, value: string)
    /// `--help` or `-h` was among the flags.
    Help
}

/// The error as one line for the user, without the program's name.
pub fn (e: Error) message() -> string {
    return match e {
        Unknown(name)    => f"unknown flag {name}"
        Missing(name)    => f"flag {name} needs a value"
        Bad(name, value) => f"flag {name}: bad value {value}"
        Help             => "help requested"
    }
}

enum Kind {
    Bool
    Int
    Float
    Str
    Span
}

struct Spec {
    name: string
    short: string
    kind: Kind
    default_: string
    help: string
}

/// The flags a program declares and, after parse, their values and the
/// positional arguments.
pub struct Flags {
    program: string
    about: string
    specs: List[Spec]
    values: Map[string, string]
    positional: List[string]
}

/// A set of flags for a program, with a line about it for the usage.
pub fn set(program: string, about: string) -> Flags {
    return Flags{ program: program.copy(), about: about.copy(), specs: List[Spec](), values: Map[string, string](), positional: List[string]() }
}

fn (f: inout Flags) declare(name: string, short: string, kind: Kind, default_: string, help: string) {
    f.specs.push(Spec{ name: name.copy(), short: short.copy(), kind: kind, default_: default_.copy(), help: help.copy() })
    f.values.insert(name.copy(), default_.copy())
}

/// A flag that is false unless given; short may be "".
pub fn (f: inout Flags) bool(name: string, short: string, help: string) {
    f.declare(name, short, Kind.Bool, "false", help)
}

/// A flag holding a decimal integer; short may be "".
pub fn (f: inout Flags) int(name: string, short: string, default_: int, help: string) {
    f.declare(name, short, Kind.Int, f"{default_}", help)
}

/// A flag holding a number as strings.parse_float reads it; short may
/// be "".
pub fn (f: inout Flags) float(name: string, short: string, default_: f64, help: string) {
    f.declare(name, short, Kind.Float, f"{default_}", help)
}

/// A flag holding any text; short may be "".
pub fn (f: inout Flags) string(name: string, short: string, default_: string, help: string) {
    f.declare(name, short, Kind.Str, default_, help)
}

/// A flag holding a duration written as 1h30m, 250ms or 1.5s.
pub fn (f: inout Flags) duration(name: string, short: string, default_: time.Duration, help: string) {
    f.declare(name, short, Kind.Span, default_.format(), help)
}

fn (f: Flags) find(name: string) -> Option[size] {
    for i in 0..f.specs.len() {
        let s = f.specs.get(i) or panic("flag: index")
        if s.name == name || (s.short.len() > 0 && s.short == name) { return Some(i) }
    }
    return None
}

fn (f: Flags) check(spec: Spec, value: string) -> bool {
    return match spec.kind {
        Bool  => value == "true" || value == "false"
        Int   => match strings.parse_int(value) {
            Some(_) => true
            None    => false
        }
        Float => match strings.parse_float(value) {
            Some(_) => true
            None    => false
        }
        Str   => true
        Span  => match time.parse_duration(value) {
            Some(_) => true
            None    => false
        }
    }
}

/// Parses the arguments, the program's name first as os.args() gives
/// them. Flags may come in any order among the positional arguments.
pub fn (f: inout Flags) parse(args: List[string]) -> Result[(), Error] {
    f.positional.clear()
    var i: size = 1
    var only_positional = false
    while i < args.len() {
        let arg = (args.get(i) or "").copy()
        i += 1
        if only_positional || arg.len() < 2 || arg[0] != 45 || arg == "-" {
            f.positional.push(arg)
            continue
        }
        if arg == "--" {
            only_positional = true
            continue
        }
        if arg == "--help" || arg == "-h" { return Err(Error.Help) }
        var name = if strings.starts_with(arg, "--") { arg[2..].copy() } else { arg[1..].copy() }
        var value: Option[string] = None
        match strings.index(name, "=") {
            Some(eq) => {
                value = Some(name[eq + 1..].copy())
                name = name[..eq].copy()
            }
            None     => { }
        }
        let idx = f.find(name) or return Err(Error.Unknown(name: arg.copy()))
        let (full, is_bool) = {
            let spec = f.specs.get(idx) or panic("flag: index")
            let b = match spec.kind {
                Bool => true
                _    => false
            }
            (spec.name.copy(), b)
        }
        var v = ""
        match value {
            Some(given) => { v = given.copy() }
            None        => {
                if is_bool {
                    v = "true"
                } else {
                    if i >= args.len() { return Err(Error.Missing(name: arg.copy())) }
                    v = (args.get(i) or "").copy()
                    i += 1
                }
            }
        }
        let good = {
            let spec = f.specs.get(idx) or panic("flag: index")
            f.check(spec, v)
        }
        if !good { return Err(Error.Bad(name: arg.copy(), value: v.copy())) }
        f.values.insert(full, v)
    }
    return Ok(())
}

/// Parses, or prints the usage and exits: with 0 after --help, with 2
/// after an error.
pub fn (f: inout Flags) parse_or_exit(args: List[string]) {
    match f.parse(args) {
        Ok(_)  => { }
        Err(e) => match e {
            Help => {
                print(f.usage())
                os.exit(0)
            }
            _    => {
                eprint(f"{f.program}: {e.message()}")
                eprint(f.usage())
                os.exit(2)
            }
        }
    }
}

fn (f: Flags) raw(name: string) -> string {
    return (f.values.get(name) or panic(f"flag {name} was not declared")).copy()
}

/// The value of the bool flag declared under the full name `name`:
/// what the arguments gave, else false. Panics on a name that was not
/// declared.
pub fn (f: Flags) get_bool(name: string) -> bool {
    return f.raw(name) == "true"
}

/// The value of an int flag by its full name: what the arguments gave,
/// else its default. Panics on a name that was not declared or whose
/// value is not an integer.
pub fn (f: Flags) get_int(name: string) -> int {
    return strings.parse_int(f.raw(name)) or panic(f"flag {name} holds no integer")
}

/// The value of a float flag by its full name, else its default.
/// Panics on a name that was not declared or that holds no number.
pub fn (f: Flags) get_float(name: string) -> f64 {
    return strings.parse_float(f.raw(name)) or panic(f"flag {name} holds no number")
}

/// The value of a flag by its full name as text, whatever its type:
/// what the arguments gave, else its default. Panics on a name that was
/// not declared.
pub fn (f: Flags) get_string(name: string) -> string {
    return f.raw(name)
}

/// The value of a duration flag by its full name, else its default.
/// Panics on a name that was not declared or that holds no duration.
pub fn (f: Flags) get_duration(name: string) -> time.Duration {
    return time.parse_duration(f.raw(name)) or panic(f"flag {name} holds no duration")
}

/// The arguments that were not flags, in order.
pub fn (f: Flags) rest() -> List[string] {
    return f.positional.copy()
}

/// The usage text: the program, its line, and every flag with its
/// default.
pub fn (f: Flags) usage() -> string {
    var sb = strbuf()
    sb.push(f"usage: {f.program} [flags] [arguments]\n")
    if f.about.len() > 0 { sb.push(f"{f.about}\n") }
    if f.specs.len() > 0 { sb.push("flags:\n") }
    for s in f.specs {
        var head = f"  --{s.name}"
        if s.short.len() > 0 { head = head + f", -{s.short}" }
        let kind = match s.kind {
            Bool  => ""
            Int   => " int"
            Float => " number"
            Str   => " string"
            Span  => " duration"
        }
        head = head + kind
        sb.push(strings.pad_right(head, 28, " "))
        sb.push(s.help)
        let show_default = match s.kind {
            Bool => false
            _    => s.default_.len() > 0
        }
        if show_default { sb.push(f" (default {s.default_})") }
        sb.push("\n")
    }
    sb.push(strings.pad_right("  --help, -h", 28, " "))
    sb.push("this text\n")
    return sb.into_string()
}
