# deoxlang: a reference for agents

This page is what an agent needs to write deoxlang: the
syntax, the types and ownership, errors, concurrency, the library
functions most programs call, the toolchain, and the mistakes that
come from Go, Rust, Python and C. It is a reference, not a tutorial.
SPEC.md (semantics) and SYNTAX.md (spelling) are the full texts; a
pointer such as SPEC §2.9 names the section that says more. Every
program here is compiled and run by the test suite, and every error
shown is what the compiler prints today.

Work in a loop: write the file, run `deox check`, and apply the fix
the error states. Errors are written as instructions, most with the
edit that fixes them, and `deox fix PATH` applies those edits. `deox
fmt` formats; it has no options.

## 1. A program

A file is a package's source, UTF-8, ending in `.dx`. `fn main()` is
the entry point; `fn main() -> Result[(), Error]` may fail, and then
prints the error and exits with 1.

```dx file=reference/code/basics.dx
import "strings"

// A distinct named type over int: x as Celsius converts.
type Celsius = int

pub struct Point {
    pub x: f64
    pub y: f64
}

enum Shape {
    Circle(r: f64)
    Rect(w: f64, h: f64)
    Empty
}

interface Named {
    fn name() -> string
}

fn (p: Point) norm2() -> f64 { return p.x * p.x + p.y * p.y }
fn (p: mut Point) scale(k: f64) { p.x *= k; p.y *= k }
fn Point.origin() -> Point { return Point{ x: 0.0, y: 0.0 } }

fn (s: Shape) area() -> f64 {
    return match s {
        Circle(r)  => 3.0 * r * r
        Rect(w, h) => w * h
        Empty      => 0.0
    }
}

fn (s: Shape) name() -> string {
    return match s {
        Circle(_)  => "circle"
        Rect(_, _) => "rect"
        Empty      => "empty"
    }
}

fn shout(x: Named) -> string { return strings.to_upper(x.name()) }

fn largest[T: ordered + copyable](xs: []T) -> Option[T] {
    if xs.len() == 0 { return None }
    let mut best = xs[0].copy()
    for x in xs {
        if x > best { best = x.copy() }
    }
    return Some(best)
}

fn classify(code: int) -> string {
    return match code {
        200 | 204         => "ok"
        n @ 400..=499     => f"client error {n}"
        n if n % 100 == 0 => "round"
        _                 => "other"
    }
}

fn sum(parts: ..int) -> int {
    let mut total = 0
    for p in parts { total += p }
    return total
}

fn greet(name: string, greeting: string = "hello") -> string {
    return f"{greeting}, {name}"
}

fn main() {
    let limit = 3
    let mut count: size = 0
    let t: Celsius = 21
    let p0 = Point.origin()
    let mut p = Point{ x: 3.0, y: 4.0 }
    p.scale(2.0)
    print(f"{p.norm2()} {p0.x} {t as int}")

    let shapes = [Shape.Circle(r: 1.0), Rect(w: 2.0, h: 3.0), Empty]
    for s in shapes {
        print(f"{s.name()}: {s.area():.1f} {shout(s)}")
        count += 1
    }
    print(f"{count} shapes, limit {limit}")

    let xs = [3, 9, 4]
    if let Some(m) = largest(xs[..]) { print(f"largest {m}") }
    print(classify(404))
    print(f"{sum(1, 2, 3)} {greet("ada")} {greet("bob", greeting: "hi")}")

    let double = fn(x: int) => x * 2
    let sign = if double(-1) < 0 { -1 } else { 1 }
    print(f"{double(3)} {sign} {255:08x} {"ab":-4}|")

    outer:
    for i in 0..10 {
        for j in 0..=i {
            if i * j > 6 { break outer }
        }
    }
    let (a, b) = (1, "one")
    print(f"{a} {b}")
}
```

Its output:

```text output=reference/code/basics.dx
100 0 21
circle: 3.0 CIRCLE
rect: 6.0 RECT
empty: 0.0 EMPTY
3 shapes, limit 3
largest 9
client error 404
6 hello, ada hi, bob
6 -1 000000ff ab  |
1 one
```

The rules the program above follows:

- **No semicolons.** A newline ends a statement after an identifier, a
  literal, `return`, `break`, `continue`, `nil`, `true`, `false`, `)`,
  `]`, `}` or `?`. So a continued expression ends its line with an
  operator or a comma, and a line never starts with `.` or a binary
  operator. `;` joins two statements on one line. SYNTAX §2.
- **`name: Type` order** everywhere: `let x: int`, `fn f(a: int) -> int`,
  fields `x: f64`. No arrow means the function returns nothing.
- **Generics in square brackets**: `List[int]`, `Map[string, int]`,
  `fn f[T: ordered](xs: []T)`. Never `<T>`.
- **`let` is immutable, `let mut` changes.** There is no `var` and no
  `:=`. Package-level `let` and `let mut` exist, and `const`, a `let`
  the compiler computes when the program is built, or refuses saying
  why (docs/consteval.md).
- **Methods** are written Go's way, outside the type:
  `fn (p: Point) norm2() -> f64`, with the receiver's mode, `mut` to
  change it or `own` to consume it. `fn Point.origin()` is a function
  on the type, the usual constructor. No `impl`, no `self` keyword.
- **Export** with `pub`, per declaration and per field. A package is a
  directory; a name is used as `pkg.name` after `import "pkg"`.
- **Interfaces** are satisfied by having the methods, as in Go.
  `struct Circle : Shape { ... }` claims one and the compiler checks
  the claim; it is optional. SYNTAX §7.
- **Enums** carry payloads. A variant is written bare where its enum is
  wanted (`let d: Shape = Circle(r: 2.0)`), and named otherwise
  (`Shape.Circle(r: 2.0)`). A pattern matches the payload by position.
- **`match` is exhaustive**, and an expression. Patterns: `_`, a
  binding, a literal, `a | b`, `lo..=hi`, `n @ pattern`, a variant
  `V(x, _)`, a tuple `(a, b)`, a struct `P{ x, y: 0 }` naming every
  field, and a guard `p if cond =>`. `if` is an expression with an
  `else`. SYNTAX §8, §18.
- **Loops**: `for x in xs`, `for i in 0..n` (exclusive), `0..=n`
  (inclusive), `for (k, v) in m`, `while cond`, `loop`, `while let`,
  labels before a loop with `break outer` and `continue outer`. No
  C-style `for`, no `++`.
- **Closures**: `fn(x) => x * 2` or `fn(a, b) { return a < b }`.
  Parameter types come from where the closure is passed, or are
  written: `fn(x: int) => x * 2`. No `|x|` and no `lambda`.
- **Arguments** may be named after the positional ones,
  `greet("bob", greeting: "hi")`; a parameter may have a default,
  `greeting: string = "hello"`; the last may be variadic,
  `parts: ..int`, called as `sum(1, 2)` or `sum(..list)`. SYNTAX §5b.
- **Interpolation**: `f"{expr}"`, with a spec after a colon:
  `{x:08x}`, `{f:.2f}`, `{s:-8}` (left-aligned), `{{` for a brace.
  A string inside the braces uses plain quotes. `r"..."` is raw and may
  span lines. SYNTAX §19.
- **Comments**: `//`, `/* */`, and `///` above a declaration documents
  it; the `//` comment that opens a file is the package's overview.
- **Literals**: `42`, `0xff`, `0o755` (never `0755`), `0b1010`, `1_000`,
  `1.0`, `2.5e-3`, `'a'`, `"\n\t\\\"\u{1F600}"`. A literal has no
  suffix: its type comes from where it stands. SPEC §4.2.

The keywords are `fn let mut pub if else for while loop match return
break continue spawn select case chan defer errdefer unsafe asm extern
own ref weak discard or true false nil`, and `var` is reserved. These are
keywords only where a declaration or clause expects them, and names
elsewhere: `type struct enum interface import unit with from in link
borrow default where`.

Operators, highest first; one line binds equally and associates left:

```text
postfix   x.f  t.0  x[i]  f(x)  x?
unary     -x  !x  ~x  &x  *p  <-ch  ref x  ref mut x  weak h
as        x as T
mul       *  /  %  <<  >>  &
add       +  -  |  ^
compare   ==  !=  <  <=  >  >=
and       &&
or        ||
range     ..  ..=
fallback  or
```

`!` is logical not, `~` bitwise not, `^` xor. Assignments, `= += -=
*= /= %= <<= >>= &= |= ^=`, are statements. `&x` appears only at a
call site (and as a raw pointer inside `unsafe`), `*p` only inside
`unsafe`. `x or y` is the fallback of section 4, the lowest operator
and right-associative. On a type of the program's own, `+ - * / %`
and unary `-` call its methods `add sub mul div rem neg`, and `==`
and `<` call `equals` and `compare`. SYNTAX §14.

Attributes stand before a declaration; the set is closed:
`@test`, `@bench`, `@fuzz` (test functions), `@inline`, `@noinline`,
`@cold`, `@deprecated("why")`, `@nonexhaustive` (an enum callers must
match with `_`), `@embed("file")` (a `let` holding a file's bytes),
`@tag("json", "id")` (on a field, for reflective code), `@c`,
`@packed`, `@align(n)`, `@size(n)`, `@offset(n)`, `@bits(u64)` (C and
bit layouts), `@section("name")`, `@export("name")`, `@arena`,
`@noblock`, `@noalloc`, `@nopanic`, `@realtime` (checked effects),
`@steps(n)` (a `const`'s budget of evaluation), and
`@build(os == "linux")` at the top of a file. SYNTAX §16.

## 2. Types and ownership

```text
int uint            64 bits, the ordinary integers
size offset         unsigned and signed 64 bits: lengths, indices, file offsets
i8..i128 u8..u128   fixed widths;  f32 f64;  bool;  rune;  never
string              immutable UTF-8 bytes; s.len() is bytes, s[i] a u8, s[a..b] a substring
strbuf              a growable string builder: push, push_byte, into_string
bytes               bytes that need not be text
[4]u8  []u8         an array (length in the type), a slice (a borrowed view)
List[T]  Map[K, V]  Set[T]  Deque[T]  Heap[T]  OrderedMap[K, V]
(int, string)       a tuple: t.0, t.1;  ()  the unit
Option[T]           Some(x) or None; there is no null
Result[T, E]        Ok(x) or Err(e); Error is the boxed error interface
ref T  ref mut T    counted handles to a shared object; weak T
chan T              a channel
fn(int) -> bool     a function type
type Port = u16     a distinct named type: x as Port converts
```

Numbers never convert implicitly, not even `int` to `size`: write
`x as size`. `as` widens, and traps when a value does not fit; to
change a value, call the type: `u8.truncate(x)`, `u8.saturate(x)`.
Integer overflow panics in every build; arithmetic that wraps is a
call, `u64.wrapping_add(a, b)`, as are `saturating_` and `checked_`.
Division by zero, an index out of range and a failed `as` panic too.
`T.max`, `T.min` are constants. SPEC §4.

There is no garbage collector and no lifetime annotation:

- **A value has one owner.** `let b = a` and passing `a` to an `own`
  parameter move it, and `a` cannot be used afterwards. `x.copy()` is
  the one explicit copy. Numbers, bools and other plain values copy
  by themselves.
- **A parameter borrows by default.** `mut` lends it to be changed and
  the call says `&x`; `own` moves it in. A receiver takes the same
  modes.
- **A borrow cannot escape.** It lasts to the end of its block. A struct,
  a list or a channel cannot hold one, so a struct owns its strings
  (a substring shares the buffer, so this is cheap). A function returns
  a borrow only when it says so, `-> borrow T`.
- **Bindings of `match`, `if let` and `for` borrow.** To keep one, call
  `.copy()`; `match own x` moves the payloads out instead, and
  `match mut x` changes them in place.
- **A field is not moved out of its struct.** Exchange it:
  `opt.take()`, `opt.replace(v)`, `replace(&s.f, new)`, `swap(&a, &b)`.
- **Shared ownership** is a handle: `ref x` makes a `ref T`, `ref mut x`
  a mutable one; `h.copy()` is a second handle, fields are reached
  through it directly. Cycles of `ref mut` are collected; `weak h` does
  not own.
- **Destructors** are `fn (x: own T) drop()`, run when the owner's scope
  ends, in reverse order.

```dx file=reference/code/ownership.dx
struct Node {
    value: int
    next: Option[ref mut Node]
}

fn length(s: string) -> size { return s.len() }           // borrows s
fn append(buf: mut strbuf, s: string) { buf.push(s) }     // lent to change it
fn consume(s: own string) -> size { return s.len() }      // moved in
fn first(xs: []string) -> borrow string { return xs[0] }  // a borrow out of xs

fn main() {
    let s = "hello"
    let mut buf = strbuf()
    append(&buf, s)  // & marks the mutable borrow at the call
    print(f"{length(s)} {buf.len()}")

    let kept = s.copy()  // the one explicit copy
    let n = consume(s)   // s is moved: using it now is an error
    print(f"{n} {kept}")

    let names = ["ada", "grace"]
    print(first(names[..]))

    let a = ref mut Node{ value: 1, next: None }
    let b = a.copy()  // a second handle to the same node
    b.value = 2       // assigned through either handle
    print(f"{a.value}")

    let mut slot: Option[string] = Some("job")
    let job = slot.take()  // the value out, None left behind
    print(f"{job or "none"} {slot.is_none()}")
}
```

```text output=reference/code/ownership.dx
5 5
5 hello
ada
2
job true
```

Generics are monomorphised. A bare `T` can only be moved: a function
that copies, compares, orders, hashes or shares one says so in its
bound, `[T: copyable]`, `[T: ordered + copyable]`; the markers are
`copyable shareable trivial equatable hashable ordered numeric
formattable`, and a type has them when its fields do. A `Map` key is
`hashable + equatable`. An interface is also a type of a value,
`fn show(x: Named)`; `where` clauses follow the result. SYNTAX §7.

## 3. Collections and strings

```dx file=reference/code/collections.dx
import "strings"

fn main() {
    let mut xs = List[int]()
    xs.push(3)
    xs.push(1)
    xs.push(2)
    xs.sort(fn(a, b) { return a < b })
    let doubled = xs.map(fn(x) => x * 2)
    print(f"{xs.len()} {xs[0]} {doubled[2]} {xs.get(9) or -1} {xs.contains(2)}")

    let fixed: [3]u8 = [1, 2, 3]  // an array: the length is in the type
    let view: []u8 = fixed[1..]   // a slice borrows part of it
    print(f"{view.len()}")

    let mut ages = Map[string, int]()
    ages["ada"] = 36  // insert or replace
    ages.insert("alan", 41)
    ages["ada"] += 1  // a key that is there is a place
    print(f"{ages["ada"]} {ages.get("bob") or 0} {ages.contains("alan")}")
    let mut keys = ages.keys()  // a map's order is not fixed: sort
    keys.sort(fn(a, b) { return a < b })
    for k in keys { print(f"{k}={ages[k]}") }
    for (k, v) in ages { if v > 40 { print(f"{k} is over 40") } }

    let mut seen = Set[string]()
    discard seen.insert("x")

    let mut sb = strbuf()
    for w in strings.split("a,b,c", ",") { sb.push(w); sb.push(";") }
    let text = sb.into_string()
    print(f"{text} {text[0..1]} {text[0] == 'a'} {strings.join(keys, "+")}")

    let odd: List[int] = collect(filter(range(0, 10), fn(x) => x % 2 == 1))
    print(f"{odd.len()} {fold(odd.into_iter(), 0, fn(acc, x) => acc + x)}")
}
```

```text output=reference/code/collections.dx
3 1 6 -1 true
2
37 0 true
ada=37
alan=41
alan is over 40
a;b;c; a true ada+alan
5 25
```

- `xs[i]` panics out of range; `xs.get(i)` is an `Option`. `m[k]`
  panics on a missing key; `m.get(k) or default` does not.
- An array literal adapts to what is wanted: `let a: [3]u8 = [1, 2, 3]`.
  A `List` is made with `List[T]()`, `List[T].with_capacity(n)` or
  `List.filled(n, x)`, then `push`.
- A `Map` or `Set` is walked in no fixed order: sort the keys, or use
  `OrderedMap`.
- A string is bytes: `for r in strings.runes(s)` decodes runes, and
  `strings.rune_count(s)` counts them. Build strings in a `strbuf`.
- `range`, `map`, `filter`, `take`, `enumerate`, `zip` are lazy adapters
  over an iterator, written as functions; `collect`, `fold`, `count`,
  `any`, `all` consume one. `xs.into_iter()` makes a list an iterator.

## 4. Errors

```dx file=reference/code/errors.dx
import "os"
import "strings"

enum ParseError {
    Empty
    NotANumber(text: string)
}

// Any type with message() is an Error, and ? boxes it where one is wanted.
fn (e: ParseError) message() -> string {
    return match e {
        Empty         => "empty input"
        NotANumber(t) => f"not a number: {t}"
    }
}

fn parse(text: string) -> Result[int, ParseError] {
    let t = strings.trim_space(text)
    if t.len() == 0 { return Err(Empty) }
    let n = strings.parse_int(t) or return Err(NotANumber(t.copy()))
    return Ok(n)
}

fn total(lines: List[string]) -> Result[int, ParseError] {
    let mut sum = 0
    for l in lines { sum += parse(l)? }  // ? returns the Err
    return Ok(sum)
}

fn read_config(path: string) -> Result[string, Error] {
    let text = os.read_file(path).wrap(f"reading {path}")?  // context, boxed
    return Ok(text)
}

fn main() -> Result[(), Error] {
    let a = parse(" 42 ") or 0  // a fallback value
    let b = parse("x") or -1
    print(f"{a} {b}")
    match parse("") {
        Ok(n)  => print(f"{n}")
        Err(e) => print(e.message())
    }
    let lines = strings.split("1,2,3", ",")
    print(f"{total(lines)?}")
    if let Err(e) = read_config("/nonexistent/app.conf") { print(e.message()) }
    discard parse("7")  // dropping a Result is said out loud
    defer print("deferred: runs at the end of the block")
    return Ok
}
```

```text output=reference/code/errors.dx
42 -1
empty input
6
reading /nonexistent/app.conf: not found
deferred: runs at the end of the block
```

- A failure is a value: `Result[T, E]`, where `E` is an enum of the
  package's own or `Error`, the boxed interface any type with `fn
  message() -> string` converts into.
- `x?` returns the `Err` from the enclosing function, converting it to
  that function's error type when it is `Error` or an enum with a
  variant that holds it.
- `x or y` takes the value of an `Ok` or a `Some`, or else `y`, which
  may be `return ...`, `break`, `continue` or `panic(...)`.
- `.wrap("context")` boxes an error with a prefix.
- **An ignored `Result` is a compile error.** Use it, or write `discard`.
- `return Ok` is `Ok(())`.
- `panic("why")` is for bugs: the program stops with the message and
  a trace.
  `assert(cond, "why")` panics when the condition is false.
- `defer f()` runs at the end of the block; `errdefer` only when it
  leaves through an error. `with x = open()? { ... }` drops `x` at the
  brace and forbids moving it out.

## 5. Concurrency

```dx file=reference/code/tasks.dx
import "task"
import "time"

fn square(n: int) -> Result[int, Error] { return Ok(n * n) }

fn main() -> Result[(), Error] {
    let jobs = chan int(10)  // buffered channel
    let results = chan int(10)
    for _ in 0..3 {
        let jobs = jobs.copy()
        let results = results.copy()
        spawn fn() {  // captures by move
            while let Some(j) = <-jobs { results <- j * 10 }
        }
    }
    for i in 1..=4 { jobs <- i }
    close(jobs)
    let mut sum = 0
    for _ in 0..4 { sum += <-results or 0 }  // a receive is an Option
    print(f"sum {sum}")

    select {
        case v := <-results:                      print(f"late {v or 0}")
        case <-time.after(10 * time.millisecond): print("timeout")
    }

    with s = task.scope() {  // children end at the brace
        let a = s.start(fn() { return square(3) })
        let b = s.start(fn() { return square(4) })
        s.wait()?  // the first error, if any
        print(f"{a.take() + b.take()}")
    }
    return Ok
}
```

```text output=reference/code/tasks.dx
sum 100
timeout
25
```

- `spawn f(x)` or `spawn fn() { ... }` starts a task; it moves what it
  captures, and only `shareable` values may cross. Tasks are green: a
  blocking call parks the task, and there is no `async` or `await`.
- `chan T(n)` is buffered, `chan T()` not. `ch <- v` sends,
  `<-ch` receives an `Option` that is `None` once the channel is closed
  and drained, `close(ch)` closes, and `ch.copy()` is another end.
- `select` waits on several cases; `default:` makes it not wait.
- A task scope from `import "task"` joins its children at the brace:
  `s.start(fn() { ... })` returns a handle whose `take()` is the
  value, and `s.wait()?` returns the first error and cancels the rest.
- Shared mutable state is a `sync.mutex(v)`, or better a channel. Two
  tasks changing one list does not compile.

## 6. The library

A package is imported by path, `import "encoding/json"`, and used by
its last element, `json.parse`. `deox doc PKG` prints a package's
documentation and `deox doc PKG NAME` one declaration; `deox doc std`
lists the packages. Always in scope (the prelude): `print`, `eprint`,
`panic`, `assert`, `replace`, `swap`, `close`, the collections, `Option`,
`Result`, `Error`, `strbuf`, and the iterator functions.

```text
List[T]   push(x) pop() -> Option[T]  len()  get(i) -> Option[T]  first() last()
          insert(i, x) remove(i) -> T  clear() truncate(n) extend(other) reverse()
          contains(x) index_of(x) -> Option[size]  sort(less) map(f) -> List[U]
          binary_search(x, less) dedup(eq) swap(i, j) into_iter()
Map[K,V]  insert(k, v)  m[k] = v  get(k) -> Option[V]  contains(k) remove(k) -> Option[V]
          len() keys() values() clear()  update(k, fn(mut V)) -> bool  upsert(k, init, fn(mut V))
Set[T]    insert(x) -> bool  contains(x) remove(x) -> bool  len() items()
strbuf    push(s) push_byte(b) push_rune(r) len() into_string() truncate(n)
Option    is_some() is_none() take() replace(v);  opt or default
Result    wrap(msg) -> Result[T, Error];  r or default;  r?

strings   split(s, sep) join(list, sep) fields(s) lines(s) trim_space(s) trim(s, cut)
          trim_prefix(s, p) trim_suffix(s, p) starts_with(s, p) ends_with(s, p)
          contains(s, sub) index(s, sub) -> Option[size] count(s, sub) replace(s, old, new)
          repeat(s, n) to_upper(s) to_lower(s) parse_int(s) -> Option[int]
          parse_float(s) -> Option[f64] runes(s) rune_count(s) pad_left(s, w, pad)
os        args() -> List[string]  read_file(p) -> Result[string, io.Error]
          write_file(p, data) read_lines(p) open(p) create(p) exists(p) is_dir(p)
          list_dir(p) mkdir_all(p) remove(p) env(name) -> Option[string] exit(code)
          stdin_lines() -> io.BufReader;  File: read_all() write(s) close()
io        Reader, Writer;  read_all(r) copy(dst, src) buffered(r) -> BufReader
          BufReader: read_line() -> Result[Option[string], Error];  Error: message()
path      join(a, ..rest) base(p) dir(p) ext(p) clean(p)
flag      set(name, about) -> Flags;  f.string(name, short, default, help) f.int f.bool
          f.parse_or_exit(os.args()) f.get_string(name) f.get_int f.get_bool f.rest()
time      second millisecond minute (Durations)  now() since(start) sleep(d)
          after(d) -> chan ()  now_utc() -> Date  parse_duration(s)
json      parse(s) -> Result[Value, Error]  v.get(key) v.at(i) v.as_string() v.as_number()
          v.encode();  encode(x) -> string, decode[T](s) -> Result[T, Error]: a struct by its fields
http      get(url) -> Result[Response, Error]  post(url, type, body)  resp.ok() resp.body
          resp.status  listen_and_serve_fn(addr, fn(req: Request) -> Response)
          response(status, body)  req.path() req.query(k)
task      scope()  s.start(f) -> Handle  s.wait()  h.take()  cancelled()
sync      mutex(v) -> Mutex[T];  m.lock(fn(v) { ... })  m.get(fn(v) => ...)  wait_group()
math      sqrt pow abs floor ceil round fmin fmax imin imax clamp;  x.sqrt() on a float
```

## 7. Modules and tests

A module is a directory with a `deox.mod` naming it; each directory
below is a package. Tests are `@test fn` functions in `_test.dx` files
of the package, with `assert`; `deox test DIR` runs them, `DIR/...`
every package below.

```text file=reference/code/wordfreq/deox.mod
module example.com/wordfreq
```

```dx file=reference/code/wordfreq/count/count.dx
// Word counts over text.

import "strings"

/// How many times each word occurs in text, words split at white space.
pub fn words(text: string) -> Map[string, int] {
    let mut m = Map[string, int]()
    for w in strings.fields(text) {
        m.upsert(strings.to_lower(w), 0, fn(n) { n += 1 })
    }
    return m
}
```

```dx file=reference/code/wordfreq/count/count_test.dx
@test fn counts_repeats() {
    let m = words("the cat The hat")
    assert(m["the"] == 2, f"the: {m["the"]}")
    assert(m.len() == 3, "three distinct words")
}

@test fn empty_text() {
    assert(words("").len() == 0, "no words")
}
```

```text test=reference/code/wordfreq/count
ok   counts_repeats (1ms)
ok   empty_text (1ms)
ok: 2 passed
```

The commands:

```text
deox check PATH         type-check a file or a package: run this after every edit
deox fix PATH           apply the fixes the errors spell out
deox fmt PATH           format in place; -l lists the files it would change
deox run PATH [ARG...]  build and run
deox build -o NAME PATH build an executable
deox test DIR[/...]     run the @test functions; -bench, -fuzz, -cover
deox doc PKG [NAME]     print documentation; deox doc std lists the packages
deox get DIR            fetch dependencies into deox.lock and deox.sum
```

## 8. Unsafe code and C

Raw pointers `*T` and `*mut T`, `nil`, and calls into C live in
`unsafe { ... }` blocks. A C function is declared
`extern "c" fn abs(x: ffi.c_int) -> ffi.c_int` and its library linked
with `link "m"`; `import "zlib.h"` reads a C header with clang instead,
and `deox bind HEADER` prints declarations to keep. C's types are in
`ffi` (`ffi.c_int`, `ffi.to_cstring(s)`). A result that borrows from
one of several parameters names it: `-> borrow Row from a`. Inline
assembly is an `asm { amd64 { "pause" } arm64 { "yield" } }` statement
inside `unsafe`, a block per architecture with typed operands,
`x = in(reg) v` and `out("rax") t`, named in the template as `{x}`.
SYNTAX §12, SPEC §9, docs/asm.md.

## 9. Mistakes from other languages

Each block below is a program as an agent first writes it, and what the
compiler says; the sentence above each block is the fix.

From Go, `x := 1`: write `let x = 1`.

```dx fails=reference/code/mistakes/walrus.dx
fn main() {
    x := 1
    print(f"{x}")
}
```

```text error
reference/code/mistakes/walrus.dx:2:7: expected end of statement, found :=
1 error(s)
```

`var x = 1` is `let mut x = 1`.

```dx fails=reference/code/mistakes/var.dx
fn main() {
    var x = 1
    print(f"{x}")
}
```

```text error
reference/code/mistakes/var.dx:2:5: a mutable binding is declared with let mut, not var: let mut x = ...
1 error(s)
```

`mut n = 0` is `let mut n = 0` as well.

```dx fails=reference/code/mistakes/baremut.dx
fn main() {
    mut n = 0
    n += 1
    print(f"{n}")
}
```

```text error
reference/code/mistakes/baremut.dx:2:5: a mutable binding is declared with let mut: let mut x = ...
1 error(s)
```

A binding that changes is declared `let mut`.

```dx fails=reference/code/mistakes/assign.dx
fn main() {
    let n = 0
    n += 1
    print(f"{n}")
}
```

```text error
reference/code/mistakes/assign.dx:3:5: cannot assign to n: it was declared with let; declare it with let mut
1 error(s)
```

Generics are written with square brackets: `List[int]()`.

```dx fails=reference/code/mistakes/angle.dx
fn main() {
    let xs = List<int>()
    print(f"{xs.len()}")
}
```

```text error
reference/code/mistakes/angle.dx:2:14: List is a type, not a value
reference/code/mistakes/angle.dx:2:19: int is a type, not a value
2 error(s)
```

There is no `impl` block: write each method as `fn (p: P) get() -> int`.

```dx fails=reference/code/mistakes/impl.dx
struct P { x: int }

impl P {
    fn get(self) -> int { return self.x }
}
```

```text error
reference/code/mistakes/impl.dx:3:1: expected declaration, found identifier "impl"
reference/code/mistakes/impl.dx:4:16: expected ':', found )
reference/code/mistakes/impl.dx:5:1: expected declaration, found }
3 error(s)
```

A closure is `fn(x: int) => x * 2`.

```dx fails=reference/code/mistakes/closure.dx
fn main() {
    let f = |x: int| x * 2
    print(f"{f(2)}")
}
```

```text error
reference/code/mistakes/closure.dx:2:13: expected expression, found |
1 error(s)
```

There is no `?:`: `if` is an expression, `if x > 2 { "big" } else { "small" }`.

```dx fails=reference/code/mistakes/ternary.dx
fn main() {
    let x = 3
    let s = x > 2 ? "big" : "small"
    print(s)
}
```

```text error
reference/code/mistakes/ternary.dx:3:21: expected end of statement, found string "big"
1 error(s)
```

There is no C-style `for`: `for i in 0..3`.

```dx fails=reference/code/mistakes/forc.dx
fn main() {
    for (let mut i = 0; i < 3; i += 1) { print(f"{i}") }
}
```

```text error
reference/code/mistakes/forc.dx:2:10: let is a keyword and cannot be used as a name; pick another
reference/code/mistakes/forc.dx:2:38: expected end of statement, found )
reference/code/mistakes/forc.dx:3:1: expected declaration, found }
3 error(s)
```

There is no `fmt`: `print(f"...")` and interpolation.

```dx fails=reference/code/mistakes/println.dx
fn main() {
    fmt.Println("hi")
}
```

```text error
reference/code/mistakes/println.dx:2:5: undefined: fmt
1 error(s)
```

There is no `unwrap()`: `m.get("a") or 0`, `?`, or `or panic("why")`.

```dx fails=reference/code/mistakes/unwrap.dx
fn main() {
    let m = Map[string, int]()
    print(f"{m.get("a").unwrap()}")
}
```

```text error
reference/code/mistakes/unwrap.dx:3:24: Option[int] has no method unwrap
1 error(s)
```

There is no `nil` but for raw pointers: `None`.

```dx fails=reference/code/mistakes/nilopt.dx
fn main() {
    let p: Option[int] = nil
    print(f"{p or 0}")
}
```

```text error
reference/code/mistakes/nilopt.dx:2:26: nil exists only for raw pointers inside unsafe; use Option for an absent value
reference/code/mistakes/nilopt.dx:2:26: cannot use untyped nil constant as Option[int] in let
2 error(s)
```

An index is a `size`: `xs[i as size]`, or declare `i: size`.

```dx fails=reference/code/mistakes/intsize.dx
fn main() {
    let xs = [1, 2, 3]
    let i: int = 1
    print(f"{xs[i]}")
}
```

```text error
reference/code/mistakes/intsize.dx:4:17: cannot use a value of type int as size in index
1 error(s)
```

A moved value is gone: copy it first, `keep(s.copy())`.

```dx fails=reference/code/mistakes/moved.dx
fn keep(s: own string) -> size { return s.len() }

fn main() {
    let s = "hi"
    let n = keep(s)
    print(f"{s} {n}")
}
```

```text error
reference/code/mistakes/moved.dx:6:14: s was moved at line 5 and cannot be used again; call s.copy() at line 5 if both uses are needed
1 error(s)
```

A `mut` parameter is passed with `&`: `bump(&n)`.

```dx fails=reference/code/mistakes/ampmut.dx
fn bump(n: mut int) { n += 1 }

fn main() {
    let mut n = 0
    bump(n)
    print(f"{n}")
}
```

```text error
reference/code/mistakes/ampmut.dx:5:10: parameter n of bump is mut; pass it as &n
1 error(s)
```

An element of a borrowed slice is a borrow: keep a copy, `let mut b =
xs[0].copy()`.

```dx fails=reference/code/mistakes/borrowkept.dx
fn best(xs: []string) -> string {
    let mut b = xs[0]
    return b
}

fn main() { print(best(["a"])) }
```

```text error
reference/code/mistakes/borrowkept.dx:2:5: b holds a borrow and cannot be mut; a borrow is read-only
reference/code/mistakes/borrowkept.dx:3:5: cannot return a borrow as an owned value; return a .copy(), or declare the result '-> borrow string'
2 error(s)
```

A `Result` must be used: `discard half(4)`, `half(4)?`, or `let h = half(4) or 0`.

```dx fails=reference/code/mistakes/dropped.dx
fn half(n: int) -> Result[int, Error] { return Ok(n / 2) }

fn main() {
    half(4)
}
```

```text error
reference/code/mistakes/dropped.dx:4:9: this Result is unused; propagate it with ?, match on it, use or, or write discard in front of it
1 error(s)
```
