# deox — syntax

Status: draft. Semantics are in SPEC.md; this document only decides how they
are spelled. It describes the language after #608, whose steps bring the
compiler to it one at a time; until a step lands, the compiler accepts the
earlier spelling and SPEC.md's implementation-status notes say which. Last updated: 2026-12-06.

## 1. Principles

1. **Braces and newlines, no semicolons.** C family, Go's lexer rules for
   newline termination.
2. **`name: Type` order everywhere.** Parses unambiguously, reads left to
   right, and is what Rust, Swift, Python annotations, and TypeScript do.
3. **The shortest learning curve.** One way to write each thing, words
   where a word says what happens (`onexit`, `onerror`, `shared`), and a
   short form only for what is written constantly: `T?` and `T!` for the
   two types every function returns, postfix `?` for propagation, `&` for
   a mutable borrow at a call site, and channel arrows. Resemblance to
   another language is not a reason for a spelling; this document is
   what people and models read.
4. **`pub` for export.** Explicit and greppable.
5. **Tooling is part of the syntax design.** A single reference document
   that fits in a context window, compiler errors written as instructions
   with the edit that fixes them, one formatter with no options, and a
   context-free grammar. These are design constraints, not follow-ups.

## 2. Lexical

- Source: a file is UTF-8. A byte-order mark is an error, as is
  invalid UTF-8 outside a string, rune or comment; inside a string
  literal the bytes are kept as written.
- Identifiers: a letter or `_`, then letters, digits and `_`, where a
  letter is any Unicode letter and a digit any Unicode decimal digit.
  Names are compared as written, with no normalisation, so `café`
  spelled with a combining accent is another name. There are no raw
  identifiers: a C name that is a keyword is reached through `deox
  bind`'s renaming.
- Line ends: a newline ends a statement when the token before it is an
  identifier, a literal, `return`, `break`, `continue`, `nil`, `true`,
  `false`, `)`, `]`, `}` or `?`, and is ignored otherwise. It is also
  ignored when the next line begins with `.` (a selector, not `..` or
  `..=`), so a chain of calls may be split before its dots:

  ```
  let names = users
      .filter(fn(u) => u.active)
      .map(fn(u) => u.name)
  ```

  Otherwise a line that continues an expression ends with an operator
  or a comma, and a line may not begin with a binary operator. The
  decision is the next token's, which keeps the grammar context-free. Newlines are also ignored between the
  elements of a bracketed list, after `(`, `[` or `{` of a literal, an
  argument list or a parameter list, before its closing bracket, and
  before `else`. `;` separates two statements on one line.
- A `{` after an expression in the header of an `if`, `while`, `for`,
  `match` or `select` opens the block, never a struct literal: a struct
  literal there is written in parentheses, `if p == (Point{ x: 0, y: 0 }) {`.
- Comments: `//` to end of line, `/* */` block (they do not nest), `///` doc comment attached
  to the following declaration. In a doc comment, a line that is
  `Example:` and nothing else opens an example: the lines under it
  indented further, blank comment lines among them, are code run as a
  test of the package (SPEC §8.5). The first line of a file may be a `#!`
  line, `#!/usr/bin/env deox`, which is a comment: a file that has one
  is a script, and `deox FILE ARG...` is `deox run FILE ARG...`. In a
  script, a statement may stand at the top level, where any other file
  has only declarations, and a `let` there is a statement, a local of
  the script's implicit `main` (SPEC §11.15). Whether a file is a
  script is its first two bytes, so the grammar stays context-free.
- Integer literals: `42`, `0xff`, `0o755`, `0b1010`, with `_` separators.
  Untyped until context types them (SPEC §4.2). Grammar:

  ```
  int_lit   = decimal | "0x" hex { ["_"] hex } | "0o" oct { ["_"] oct }
            | "0b" bin { ["_"] bin }
  decimal   = "0" | nonzero { ["_"] digit }
  float_lit = digits "." digits [ exponent ] | digits exponent
  digits    = digit { ["_"] digit }
  exponent  = ("e" | "E") ["+" | "-"] digits
  ```

  The prefixes are lower case; hex digits are either case. `_` stands
  only between two digits. A decimal integer does not start with `0`
  unless it is `0`: `0755` is an error that says to write `0o755`. A
  float has digits on both sides of the point, so `1.` and `.5` are not
  floats, and `1e5` is one. There are no hex floats and no suffixes: a
  literal's type comes from where it stands.
- Float literals: `1.0`, `2.5e-3`.
- Escapes, in rune and string literals alike: `\n` newline, `\t` tab,
  `\r` carriage return, `\\` backslash, `\0` NUL, the enclosing quote
  (`\'` in a rune, `\"` in a string), `\xHH` one byte (in a string; in a
  rune, below `\x80` only), and `\u{H...}` with one to six hex digits,
  a Unicode scalar value: a surrogate or a value above `10FFFF` is an
  error. No other escape exists.
- Rune literals: `'a'`, `'\n'`, `'\u{1F600}'`. One below 128 is a `u8`
  where a byte is wanted: `s[i] == '*'`, `let b: u8 = 'x'`, a `'0'..='9'`
  arm over a byte.
- String literals: `"..."` with escapes, on one line; `r"..."` raw: no
  escapes, may span lines, cannot hold a `"`; `f"..."` with `{expr}`
  interpolation (§19). The string of `process.command("...")`, closed
  directly by its `)`, is a command (§19b).
- Keywords (reserved): `fn let mut pub if else for while loop match
  return break continue select chan onexit onerror unsafe asm extern
  own ref shared discard or in as with where true false nil`. Using one
  as a name is an error that says so. `var` is reserved too, so that a
  `var x = ...` is told it is written `let mut x = ...`.
  `in`, `as`, `with` and `where` each stand in one place of the grammar
  and are reserved all the same: a word that reads as part of a
  statement is not also a name in it, so `for in in xs` is an error and
  not a loop over a variable `in`. Two forms keep their word: an `asm`
  operand's direction, `in(reg) x` (§12), and a build condition's
  `with("name")` (§16).
- Contextual keywords: `link`, and
  the words that open a declaration, `type struct enum interface
  import unit const`. Each is a keyword in the one place the grammar expects it,
  where no name can stand, and an ordinary name everywhere else:
  `link "lib"` opening a declaration. A declaration stands at package level, where nothing
  begins with a name, so `type Port = u16` and `struct Token {` are
  declarations there (as `type Item` is in an interface) and `type` is
  a name in a struct's fields, a parameter list and a function body. So
  a function, a field or a parameter may be called `link`, `type` or
  `unit`: `struct Token { type: Kind }`, `fn (t: Token) type()`,
  `fn parse(type: Kind)`. The reserved
  ones stay reserved because they open an expression, a type or a
  statement, where a name can stand too: `own x`, `shared T`,
  `onexit f()`, `loop {`, `discard x`, `chan T`, `extern "c" fn(...)`
  as a type.
  `select` is one of them: it opens a statement where a call
  `select(...)` could stand, so a function is not named `select`
  (`subtle` has `choose`).
  The two lists are the language after #608. The compiler differs in
  two words: `from` and `borrow` are contextual, in a borrowed result,
  `-> borrow T from p`, which step 11 refuses wherever the function's
  body says it: what stays is a cycle of calls, a hook, a function
  with no body and what an arena made (`borrow T` is its type).
  `close`, `print`, `println`, `panic` and the like are ordinary
  functions, not keywords. `println(s)` writes a line and `print(s)`
  the text alone, each to standard output or, with `to: w`, to
  anything with a `write` method (SPEC §5.5); `eprintln(s)` and
  `eprint(s)` are the same pair for standard error. Each takes any
  number of things to print, joined by one space and written as an
  f-string writes them: `println("x =", x)`.

A doc comment is one or more `///` lines directly above what it
documents, with no blank line between: a declaration, above its
attributes when it has any, a struct field, an enum variant, or an
interface method. A `///` that shares its line with code, and a line of
four or more slashes, are ordinary comments.

The package overview is the `//` comment that opens a file: the lines
from the first line of the file down to the first line that is not a
`//` comment alone on its line. A `///` there documents the first
declaration instead. When several files of a package open with one, the
file named after the package leads and the others follow in name order,
a paragraph each.

`deox doc` reads doc text as a small subset of Markdown. Blocks are
separated by blank lines. A block whose first line is indented by two
spaces is code, as are the lines between two ``` fences; a block whose
first line starts with `- `, `* ` or `1. ` is a list, one item per
marker; anything else is a paragraph, in which `` `x` `` is a code
span. Nothing else is markup.

```
// Hexadecimal text for bytes.
//
//   hex.encode("hi")       // "6869"

/// The bytes of a hex string; None on an odd length or a bad digit.
pub fn decode(s: string) -> Option[string]
```

## 3. Declarations

```
import "net/http"
import json "encoding/json"       // alias

let limit = 10                    // immutable binding, inferred int
let mut count: int = 0            // mutable binding, explicit type
const crc32_of: [256]u32 = crc32_table()  // computed when the program is built

pub fn abs(x: int) -> int {
    if x < 0 { return -x }
    return x
}

fn log(msg: string) {             // no arrow: returns nothing, cannot fail
    ...
}

fn area(r: float) -> float => 3.14159 * r * r   // an expression body
fn greet(name: string) => println(f"hello, {name}")
fn count() => for i in 0..10 => println(f"{i}")   // a loop, with no result

pub type Port = u16               // distinct named type, not an alias

pub unit m                        // a base unit: a dimension of its own (docs/units.md)
pub unit N = kg * m / s**2        // an alias of a unit expression
unit rad = 1                      // an alias of no unit at all
unit km = 1000 * m                // a scaled unit: a symbol of its own, 1000 m
unit deg = (math.pi / 180.0) * rad // a factor: literals and lets of constants
```

After a function's or a method's signature, the body is a block or
`=> expression`, as a closure's is (§15). `=> e` is the block
`{ return e }`, or `{ e }` in a function with no result, and is checked
and compiled as that block; after `=>`, a `{` opens a block, as in a
`match` arm. What follows `=>` is what an arm takes: an expression, or
in a function with no result one assignment or one send,
`fn inc() => n += 1`, or a loop, `fn count() => for i in 0..10 => f(i)`,
which is the block `{ for i in 0..10 { f(i) } }`. A function with a
result does not take a loop after `=>`: a loop is not an expression,
and yields no value to return.

A binding is declared with `let`, and one that changes with `let mut`:
`mut` is the word for a place that changes in a `mut` parameter and
`*mut T` as well. A bare `mut x = ...` is an error that says to
write `let mut`, and `deox fix` writes it.

A local does not take the name of another local or a parameter of the
same function, a closure's enclosing ones included: a `let`, a `for`
variable, a pattern's binding and a closure's parameter each have a
name of their own (SPEC §8, #1479). A package-level or a prelude name
may be hidden. The one exception is a binding of an `if let`, a
`while let` or a `match` that takes the name of the local its subject
is, `if let Some(x) = x`, `while let Some(it) = it.next()`. The error
names both declarations, and `deox fix` renames the inner one `x2`
where no better name is written.

A package-level name is declared only once in a package, across all its
files. Two declarations of a name, types, functions or values, are errors
at both declarations, each naming the other, even when only one takes type
parameters. A directory whose files each declare `main` is a set of
programs, not a package: it is one error, naming the files, and each file
is checked or built on its own.

Package-level `let` and `let mut` are allowed and initialised in import order
(SPEC §8). A package-level `const`, with or without `pub`, is a `let`
whose value the compiler must compute when the program is built, by
running the functions it calls (docs/consteval.md): it is read-only
static data, and what keeps the compiler from computing it is an error
that says why (SPEC §8). It has a value written; `const mut` is
refused with the `let mut` that replaces it. `const _ = check(...)`
is a check made when the program is built, whose panic is a build
error. Every task can reach them: a `let` must be shareable, so not a
`shared T` nor anything that holds one, and a `mut` trivially copyable. Names share one namespace and an inner declaration hides an
outer one, except where a type is written: there a name means the
nearest type of that name, so `fn u64() -> u64` is allowed and hides
only `u64` used as a value, `u64.max` and `u64.truncate(x)`, in its
own package; `x as u64` names the type where a type is written, and
still converts.

A named type is declared over any type, and `x as T` converts to it and
back (SPEC §3.3). The conversion moves its argument. A literal written
where the named type is wanted needs no conversion, as `8080` needs none
to be a `Port`:

```
type Pair = (int, string)
type Quad = [4]u8

let a: Pair = (1, "one")              // a literal adapts
let b = Pair(make_tuple())            // a value is converted
let (n, s) = b                        // and taken apart as a tuple
let t = a as (int, string)            // or converted back
let q = Quad([1, 2, 3, 4]) as [4]u8
```

## 4. Types

```
int  float       // the defaults: 64 bits on every target; every length and index is an int
i8 i16 i32 i64 i128  u8 u16 u32 u64 u128  f32 f64  f16 bf16
float[m / s]  i64[eur_cent]   // a number with a unit of measure: a type of its own,
                 // erased before code generation (SPEC §3.3, docs/units.md);
                 // the brackets hold names of units, *, /, ** with an integer, 1
bool  rune  string  bytes
never            // no value: the type of return, break, continue, panic(...)

[4]u8            // fixed array, length is part of the type: [3]int{1, 2, 3}, [4]u8{} zeroed;
                 // not for a type with a drop, which has no default (SPEC §11.2)
[block_size]u8   // the length a const of an integer type, computed by the compiler,
                 // of this package or another, [sizes.block]u8 (SPEC §4.2)
[]u8             // slice: a view of contiguous elements of an array or a list,
                 // for a parameter or a local (SPEC §2.9); xs[a..b] views part of xs,
                 // and a list or an array passed to a []T parameter is viewed whole
List[T]          // generic type arguments in square brackets
Set[T]
Map[K, V]
Simd[f32, 4]     // a constant argument for a parameter N: int; four lanes of f32 (SPEC §4.3)
Mask[f32, 4]     // a lane comparison's result: a.lt(b)
                 // v.shuffle([3, 2, 1, 0]): a shuffle's lanes are a literal
(int, string)    // tuple; t.0 and t.1 are its elements, places like a struct's fields
()               // unit

T?               // Option[T]: Some(x) or None
T!               // Result[T, Error]: Ok(x) or Err(e), with the boxed error (SPEC §7.1)
Option[T]        // the long forms, the same types
Result[T, E]     // an error type of its own is written in full

shared T         // counted handle to one mutable object (SPEC §2.3)
chan T
fn(int) -> bool  // function type; fn(own Conn) where a resource parameter is kept

*T  *mut T       // raw pointers, unsafe regions only
```

A suffix applies to the whole type to its left, prefixes included:
`List[int]?` is an optional list and `List[int?]` a list of optional
ints, `chan T?` an optional channel and `chan Option[T]` a channel of
optional values, `[]int?` an optional slice, and `shared Node?` an
optional handle. A function type's result takes the suffix,
`fn() -> int?`, and `T?!` is a `Result` of an `Option`.

Collection literals put the element types in brackets before the
elements (SPEC §4.2):

```
[int][1, 2, 3]            // List[int]
[string]{"a", "b"}        // Set[string]
[string, int]{"ann": 31}  // Map[string, int]
[int][]  [string, int]{}  // empty ones
[1, 2, 3]                 // a List[int], or an array where an array is wanted
[]{"a", "b"}  []{"a": 1}  // a set and a map, their types from the elements
```

`[A][B]` at the start of an expression is a collection literal unless
what follows the second `]` begins a type, as in `[2][3]u8{}`, a fixed
array of arrays: the next token decides, so the grammar stays
context-free. An array literal is not indexed where it is written;
`([a, b])[i]` says it.

Square brackets for generics because `[N]T` and `[]T` already use them for
arrays and the two coexist without ambiguity, and because `>>` never needs
special lexing.

After an expression, the brackets hold type arguments or indexes, and a
type there is written as in an annotation: `Gs[(int, shared N)]{...}`,
`f[(u8, fn(int) -> int)](x)`, `none[[3]u8]()`. What could also be a value,
`*p` or a tuple such as `(1, *p)`, is read as one where the brackets
index and as the type it spells where they take type arguments.

## 5. Parameter modes

A parameter is borrowed, the default, unmarked, or `mut`, lent to be
changed, exclusively. `mut` is the keyword of `let mut x = ...` and
`*mut T` as well, and means the same in each: this may change. A
mutable borrow is also visible at the call site, as `&`.

```
fn length(s: string) -> int               // reads s
fn push(buf: mut string, s: string)       // changes the caller's buf
fn serve(conn: Connection)                // keeps conn, a resource: the caller loses it

push(&buf, "hello")                       // & marks the mutable borrow
zero(&block[16..32])                      // a view to write through, for a mut []u8
serve(conn)
conn.close()                              // error: conn was moved into serve (line 12 keeps it)
```

A value passed to a function that keeps it is copied, and the caller
keeps its own (SPEC §2.2). A resource, a type with a `drop` or one that
holds one, moves when the function keeps it, which the compiler infers
from the body; `deox explain` and the editor show it. A body that
only reads a resource and means to take it says `drop(x)`, which ends
x there. There is no
`.copy()` and no `own` on a parameter. A function type, an interface
method and a `fn` bound have no body, so they say `own` for a resource
they keep: `fn(own Connection)`.

A field is assigned like any place, and reading one gives a value:

```
let old = conn.buf                        // a copy of the field
conn.buf = ""                             // old is unchanged
swap(&p.left, &p.right)                   // two places change values
let job = worker.current.take()           // a resource in an Option field: taken, None left
```

A function returns a value or a resource, never a borrow, so its
signature says nothing about where its result comes from:

```
fn (l: List[T]) get(i: int) -> T?         // a copy of the element, in practice a count
fn (m: mut Matrix) index_mut(i: int, j: int) -> mut float     // the place m[i, j] = x writes
```

## 5b. Arguments by name, defaults, and a variadic part

An argument may be passed by name, in any order, after the ones passed
by position: `connect(addr, retries: 5)`.

A parameter may have a default, `name: Type = expr`. A call that leaves
the argument out gets the value of the expression, evaluated for that
call, after the arguments it does write. The expression is written in
the scope of the function's package: it reads package-level names and
calls functions, and sees neither the other parameters nor anything of
the caller's. Once a parameter has a default, those after it have one
too, so arguments are left out from the end, or skipped by naming the
ones that follow.

```
fn connect(addr: string, timeout: Duration = 30 * time.second, retries: int = 3) -> Result[Conn, Error]

connect("db:5432")                        // 30 s, 3 tries
connect("db:5432", 5 * time.second)       // 3 tries
connect("db:5432", retries: 1)            // 30 s
```

The last parameter may be variadic, `name: ..Type`. The function sees
a slice, `[]Type`; a call passes any number of arguments there, none
included, or one list, array or slice spread with `..`:

```
fn join(first: string, rest: ..string) -> string { for part in rest { ... } }

join("usr")                               // rest is empty
join("usr", "local", "bin")               // rest views the two arguments
join(root, ..parts)                       // rest views parts; not both forms in one call
```

Each argument of the variadic part is borrowed for the call, as any
argument of a borrowed parameter is: `join(a, b)` moves neither, and a
temporary among them lives to the end of the statement (SPEC §3.4).

Both belong to the declaration of a function, a method or a function
on a type. A function type carries neither, so a call through a
function value or an interface passes every argument, the variadic
part as a slice; a `mut` parameter takes no default and is
not variadic; `extern "c"` functions have C's own `...` (§12).

## 6. Structs, enums, methods

Go's receiver syntax, because it reuses parameter modes without inventing
anything. Field visibility is per field.

```
pub struct Point {
    pub x: float
    pub y: float
}

pub enum Shape {
    Circle(r: float)
    Rect(w: float, h: float)
    Empty
}

@arena struct Node {                   // made in an arena (docs/arenas.md)
    name: string
    mut parent: Option[borrow Node]    // mut: assigned through any borrow of the node
}

fn (p: Point) norm() -> float => (p.x * p.x + p.y * p.y).sqrt()
fn (p: mut Point) scale(k: float) { p.x *= k; p.y *= k }
fn (p: Point) into_tuple() -> (float, float) => (p.x, p.y)

fn (s: Shape) area() -> float {
    match s {
        Circle(r)  => 3.14159 * r * r
        Rect(w, h) => w * h
        Empty      => 0.0
    }
}

let p = Point{ x: 1.0, y: 2.0 }
let c = Shape.Circle(r: 2.0)
let d: Shape = Circle(r: 2.0)           // the wanted type names the enum
```

A variant is written bare wherever the type wanted is its enum, as it
is in a pattern: in an annotated `let`, an assignment, an argument, a
field, a payload, a send, a `return` and an `or` fallback, and through
`Some`, `Ok`, `Err` and `shared`. There the variant comes before any other
name, so `Ok` is `Reply.Ok` where a `Reply` is wanted. An `if` or a
`match` with nothing wanted gives a bare variant one of its branches
ends in the enum another branch has, `let s = if big { c } else {
Square(1.0) }` (SPEC §3.1). Where nothing is wanted, as in `let c = ...`,
the enum is named: the error says which, and `deox fix` writes it.

A field and a method may share a name: `p.x` reads the field and
`p.x()` calls the method. A call looks for the method first, then for a
field that holds a function.

A function may be declared on a type instead of on a value of it. It
has no receiver, the type stands before its name, and it is called the
same way; a constructor is the usual one.

```
fn Point.origin() -> Point => Point{ x: 0.0, y: 0.0 }
fn Shape.parse(text: string) -> Option[Shape] { ... }

let o = Point.origin()
let s = Shape.parse("circle 2")
```

On a generic type the declaration names the type's parameters, as a
receiver does, and may add its own after the function's name. The call
writes the type's arguments or leaves them to inference, from the
arguments and from the type wanted:

```
fn Stack[T].of(x: T) -> Stack[T]
pub fn Stack[T].repeat(x: T, n: int) -> Stack[T] where T: copyable
fn (s: Stack[T]) total() -> T where T: ring   // a method of some instances only (SPEC §11.8)
fn Stack[T].mapped[U](from: List[U], f: fn(U) -> T) -> Stack[T]

let a = Stack[int].of(7)
let b = Stack.of("inferred")              // a Stack[string]
let c: Stack[u8] = Stack.repeat(0, 16)
```

It is declared in the package that declares the type, like a method,
and `pub` exports it. A type's functions and its methods are one set of
names: `Point.origin` and `p.origin()` cannot both exist. Nor can a
function take the name of a variant, or of what the language defines
on the type itself: `E.count()` and `E.from_ordinal(n)` on an enum
(§20), and on a type declared over a number the conversions and
arithmetic of §14 and its limits. Every numeric type has those:
`u32.max`, `i64.min`, `float.max`, `float.min` (the most negative finite
value) and `float.epsilon` are constants of the type.

A destructor is a method with a reserved name, and a type that has one
is a resource: it moves instead of being copied (SPEC §2.1).

```
fn (f: File) drop() => close(f.fd)
```

Equality, hashing, ordering and formatting are derived for a struct or
an enum whose fields have them (SPEC §3): `p == q`, a `Point` as a map
key, `points.sort()` and `f"{p}"` work with nothing declared, and a
type that declares `equals`, `hash`, `compare` or `format` uses its
own.

## 7. Interfaces and generics

```
pub interface Shape {
    fn area() -> float
}

pub interface Iterator {
    type Item
    fn next(mut) -> Option[Item]
}

pub interface Sender {
    type Failure: Error                  // a bound each implementer's Failure meets
    fn send(req: own Request) -> Result[Response, Failure]
}

struct Circle : Shape { r: float }       // optional claim; compiler checks it

pub fn largest[T: Shape](xs: []T) -> T?
pub fn collect[I, T](it: I) -> List[T] where I: Iterator, I.Item == T
fn status[S: Sender](s: S) -> Result[int, Error]     // ? boxes an S.Failure: it is an Error
fn show[I: Iterator](it: I) where I.Item: Formattable  // a bound this function alone asks
fn zeroed[N: int]() -> [N]u8             // N is also an int in the body: for i in 0..N
fn mean[U: unit](xs: []float[U]) -> float[U] // U is a unit in the body, inferred by matching (SPEC §3.3)
let v = mean[m / s](vs)                  // a unit argument written out: names, *, /, 1
struct Vec3[U: unit] { x: float[U], y: float[U], z: float[U] }
fn (a: Vec3[U]) dot(b: Vec3[U]) -> float[U**2] // U is a unit of the method
let p: Vec3[m / s] = Vec3{ x: 1.0, y: 0.0, z: 0.0 }

let xs = [int][]                       // an empty List[int]
let ys: List[int] = []                 // inferred from the type wanted
let zs = List.filled(64, 0)            // 64 zeros, allocated once
let ws = List[int].with_capacity(64)   // empty, with room for 64 pushes
let ms = Map[string, int].with_capacity(1000)
let mut sb = string.with_capacity(4096) // 4096 bytes pushed without growing
```

An interface is also a type (SPEC §3.1): a value whose type has the
methods is used where the interface is wanted. Borrowed, it is lent;
kept, a value is copied into it and a resource moves:

```
fn show(x: Named) -> string            // borrows an interface value
fn adopt(x: Named)                     // keeps one: a copy, or the resource itself

show(cat)                              // cat is lent for the call: nothing is allocated, cat is still yours
adopt(cat)                             // a copy of cat goes into the interface value
let n: Named = Cat{ name: "tom" }      // so does a value stored as one: a let, a field, an element, Some(c), a return
```

An interface may ask a type for a function declared on it, `fn
Self.name(...)`, with `Self` the type in its signature. A type
satisfies it with `fn T.name(...)`, and generic code calls it on the
type parameter. Nothing is dispatched: each instance calls its type's
own. Such an interface bounds type parameters and is not the type of a
value, which could not carry it:

```
interface Parse {
    fn Self.parse(s: string) -> Option[Self]
}

fn Port.parse(s: string) -> Option[Port] { ... }

fn read[T: Parse](s: string) -> Option[T] => T.parse(s)
```

Marker bounds use the inferred property names: `T: copyable`,
`T: shareable`, `T: trivial`, `T: equatable`, `T: hashable`, `T: ordered`,
`T: numeric`, `T: floating` (the float types, which are numeric), `T: ring` and
`T: field` (+ - * and unary -, and / for a field, with `T.zero()` and
`T.one()`, over numbers and types with those methods; SPEC §11.1), and `T: formattable`, what an f-string can interpolate: the
built-in types and any type with `format()`. The checked effects are markers too,
`T: noblock`, `T: noalloc`, `T: nopanic` and `T: realtime` (docs/effects.md): dropping,
copying and comparing a `T` keep the effect, and `F: fn(f32) -> f32 + realtime` is a
function value whose call keeps it. Several bounds join with `+`: `[T: HasArea + copyable]`.

Bounds are written on `pub` declarations, where a bare `T` can only be
moved (SPEC §3.1): a `pub` generic function that copies, compares,
hashes or shares a `T` says so. Elsewhere they are inferred from the
body, and a private function writes its type parameters bare:

```
pub struct Cache[K: hashable + equatable, V] { entries: Map[K, V] }

fn dedup[T](xs: []T) -> List[T] {      // inferred: T: hashable + equatable + copyable
    let mut seen = [T]{}
    let mut out = [T][]
    for x in xs { if !seen.contains(x) { seen.insert(x); out.push(x) } }
    return out
}
```

A call that gives a type without what the body asks is refused at the
call, the message naming the line of the body that asks for it. A
marker bound written on a function that is not `pub` is an error,
whose fix removes it; an interface bound, `[T: Named]`, a `numeric`
or `field` bound on a function that divides a `T`, and a `trivial`
bound on one whose body holds `unsafe` stay written (SPEC §3.1).

A bound `fields[B]` asks that `T` be a struct each of whose fields
satisfies `B`, and `for f in fields[T]` walks those fields
(docs/reflection.md). The body is checked once, with the field's type a
type parameter that `B` bounds; it is unrolled for each struct `T` is
given, a round a field, in declaration order. `f.name` is the field's
name, `f.index` its position, `f.get(v)` a borrow of that field of `v`.
The fields are the ones the loop's package can name: all of them in the
struct's own package, the `pub` ones elsewhere.

```
fn describe[T: fields[formattable]](v: T) -> string {
    let mut parts = [string][]
    for f in fields[T] { parts.push(f"{f.name}: {f.get(v)}") }
    return strings.join(parts, ", ")
}

describe(Point{ x: 1, y: 2 })          // "x: 1, y: 2"
```

A bound may give alternatives, joined by `|`, each requirements joined
by `+`: a type, alone, or interfaces and markers. `match type f.type`
picks, per field, the first arm whose types it is or satisfies; the arms
must cover the bound, and only the arm a field takes is compiled for it:

```
fn encode[T: fields[int | float | bool | string | Encode]](v: T, out: mut string) {
    for f in fields[T] {
        match type f.type {
            int | float | bool => out.push(f"{f.get(v)}")
            string           => out.push(quote(f.get(v)))
            Encode           => f.get(v).encode(&out)
        }
    }
}
```

`match type T` does the same on a type parameter of the function or
its receiver: each instance compiles the first arm that names its type,
in which `T` is that type, or the `_` arm, which is required:

```
fn (a: Tensor[T]) matmul(b: Tensor[T]) -> Tensor[T] {
    match type T {
        f32 => return matmul_f32(a, b)    // a and b are Tensor[f32] here
        f64 => return matmul_f64(a, b)
        _   => return matmul_any(a, b)
    }
}
```

A field may carry tags, `@tag(KEY, VALUE)`, data that only the library
reading `KEY` understands. `f.tag("json")` is the round's field's tag,
an `Option[string]` the build fixes; the key is a string literal:

```
struct User {
    @tag("json", "id") @tag("sql", "user_id")
    id: int
    @tag("json", "-")
    password_hash: string
}

let key = f.tag("json") or f.name      // in a fields loop
```

A literal of `T` may be filled by a loop over its fields. The body
gives the round's field its value with `f: value`, once, as a statement
of the body itself, and neither breaks nor continues the loop. `f.type`
is the field's type, on which a function its bound asks for is called:

```
fn decode[T: fields[int | string | Decode]](raw: json.Value) -> Result[T, Error] {
    return Ok(T{
        for f in fields[T] {
            let v = raw.get(f.tag("json") or f.name) or return Err(missing(f.name))
            f: match type f.type {
                int    => (v.as_number() or return Err(wrong(f.name))) as int
                string => v.as_string() or return Err(wrong(f.name))
                Decode => f.type.decode(v)?
            }
        }
    })
}
```

An alternative of a bound, and the type of an arm, may name the element
of a generic type, `List[E: Encode]`: any `List` whose element meets
the bounds, named `E` in the arm:

```
fn count[T: fields[int | List[E: Show]]](v: T) -> int {
    let mut n = 0
    for f in fields[T] {
        n += match type f.type {
            int           => 1
            List[E: Show] => f.get(v).len() as int
        }
    }
    return n
}
```

In such a literal, an arm of `match type f.type` gives a value of the
type it narrows the field to. Every field of the struct must be one the
literal's package can name. A failure part way drops the fields already
made.

`variants[B]` is the bound for an enum: each field of each variant's
payload satisfies `B`. `for v in variants[T]` walks the variants, in
declaration order. `v.name` is the variant's name, `v.index` its
position, `v.is(x)` whether `x` is that variant, `v.tag("proto")` its
tag of that key, an `Option[string]` the build fixes, as a field's
is (§16). `for p in fields[v]`
walks its payload, the fields named as declared or `_0`, `_1` by
position. `p.get(x)` borrows that field of `x`, and panics when `x` is
another variant. `v{ for p in fields[v] { p: value } }` makes the
variant, as a literal a loop fills makes a struct:

```
fn describe[T: variants[formattable]](x: T) -> string {
    for v in variants[T] {
        if v.is(x) {
            let mut parts = [string][]
            for p in fields[v] { parts.push(f"{p.name}={p.get(x)}") }
            return f"{v.name}({strings.join(parts, ", ")})"
        }
    }
    return ""
}
```

`deox expand PATH describe[Point]` prints the function as it is for
`Point`, unrolled, and checks what it prints.

## 8. Control flow

```
if cond { } else if other { } else { }

for x in xs { }                        // borrows xs for the loop
for i in 0..n { }                      // i: int
for (k, v) in m { }                   // a map's pairs, a set's members, borrowed; the order is not fixed (SPEC §8.2)
for (i, x) in enumerate(xs) { }       // each element with its index, xs borrowed as above
while cond { }
loop { break }
@bound(64) while err > eps { }         // at most 64 rounds, which @realtime asks of a while (§16, SPEC §6.1)

if let Some(v) = lookup(key) { use(v) } else { }
while let Some(x) = it.next() { consume(x) }

for x in xs => total += x              // a body of one statement
while n > 0 => n -= 1
if n < 0 => return "neg" else if n == 0 => return "zero" else => return "pos"
let size = if total > 10 => "big" else => "small"

match code {
    200 | 204         => ok()
    400..=499         => client_error(code)
    n if n % 100 == 0 => round(n)         // a guard: taken when it holds
    n @ 500..=599     => server_error(n)  // n is what the range matched
    _                 => other()
}
```

The body of an `if`, an `else`, a `for` or a `while` is a block or
`=> statement`, as a function's is (§3): the block of that one
statement, checked and compiled as it. What follows `=>` is what a
`match` arm takes, an expression (a call, a `return`, a `break`, a
`continue`), one assignment or one send, or a statement that has a
body of its own, an `if`, a `for`, a `while` or a `loop`:
`for x in xs => for y in ys => f(x, y)`. A `let` does not follow `=>`:
it is written in a block, and after `=>`, a `{` opens one. A function's
`=>` takes a loop too where it has no result (§3), and so does an arm
of a `match` used as a statement, where the arm is the block of the
loop; an arm of a `match` used as a value does not, as a loop yields no
value, and `let x = for ...` and `break v` are errors for the same
reason. The two forms mix, `if c { ... } else => x`, and an
`else` may begin the next line after either. An `else` belongs to the
nearest `if` that has none: in `if a => if b => x else => y`, the inner
one, and braces give it to the outer, `if a { if b => x } else => y`. `loop`, `with` and `unsafe` take a block only.

An arm may carry a guard, `pattern if cond =>`: the arm is taken when
the pattern matches and the condition holds, and the arms below are
tried when it does not. A guard only reads. What its pattern binds is
borrowed in it, also where the arm's body will own it (`match own x`, a
temporary subject): the bindings take their values once the guard has
held. So a guard moves nothing, and it does not leave the function or
a loop (`?`, `return`, `break`, `continue`). `name @ pattern` binds the
whole value that the pattern matched; when that value is owned, the
pattern beside it binds nothing more.

The patterns, in full:

```
pattern  = alt { "|" alt }
alt      = [ name "@" ] simple
simple   = "_"                              // matches anything, binds nothing
         | name                             // binds, or names a variant (below)
         | name "." name { "." name }       // a qualified variant, or a constant, compared
         | path "(" [ pattern { "," pattern } ] ")"   // a variant's payload, by position
         | path "{" field { "," field } "}" // a struct, every field named
         | "(" pattern "," pattern { "," pattern } ")" // a tuple
         | literal                          // int, float, rune, string, raw string, bool; a leading - on numbers
         | literal ".." literal | literal "..=" literal  // a range of integers or runes
field    = name [ ":" pattern ]
path     = name { "." name }
```

- A bare name is a variant of the subject's enum without payload when
  the enum has one of that name, and otherwise a binding. A constant
  compared in a pattern is qualified: `config.LIMIT`, or `Self.LIMIT`
  for one of this package (§20).
- A binding that matches every value, alone in its arm, and is not used
  in the arm is an error: it names the nearest variant, in case the
  binding is a misspelled one, and says to write `_` to match anything.
- A variant's payload is matched by position, `Deposit(n)`, even where
  it is built by name, `Deposit(amount: n)`.
- Alternatives joined by `|` bind no names: `A(x) | B(x)` is refused.
- A range pattern takes integers and runes, with literal bounds. One
  that matches nothing, `5..3`, is an error.
- A `let` pattern must be irrefutable: a binding, `_`, a tuple or
  struct of irrefutable patterns, or the variant of an enum that has
  only one.

Blocks are expressions where it matters: `match` arms, `if` used as a
value. `return` is explicit everywhere else. `return`, `break`, and
`continue` are also expressions of type `never`, so a match arm or an `or`
fallback can be `None => return Err(e)`. An arm may also be one assignment
or one send without braces, `Err(_) => bad += 1`: it is the block
`{ bad += 1 }` and yields nothing. An `else` may begin a line. Bindings in `match`, `if let`,
and `while let` borrow from the matched variable; only a temporary subject
yields owned payloads (SPEC §2.9).

## 9. Errors

Propagation is postfix `?`. Fallbacks use `or`, which reads as English and
covers every operation listed in SPEC §7.5.

```
enum LoadError {
    Io(io.Error)
    Parse(ParseError)
    Empty
}

fn load(path: string) -> Result[Config, LoadError] {
    let f = File.open(path)?                        // io.Error lifts into Io
    let text = f.read_all()?
    let cfg = parse(text) or return Err(Empty)
    return Ok(cfg)
}

fn port_of(cfg: Config) -> int? {                   // Option[int]
    return cfg.port
}

fn main() -> ()! {                                  // Result[(), Error]
    let cfg = load("app.conf").wrap("loading config")?   // boxed, with context
    let port = port_of(cfg) or 8080                      // default
    let db = connect(cfg.db) or panic("db is required")  // failure is a bug
    discard risky()                                      // explicit, else error
    return Ok
}
```

`T?` is `Option[T]` and `T!` is `Result[T, Error]`, with `Error` as it is
named where the type is written: the prelude's boxed error, or the
package's own `Error` type where it declares one. A function that
succeeds with nothing or fails returns `()!`. There is no bare `!`:
`-> !` is refused, since in Rust it says the function never returns,
which deox writes `-> never`.
`Result[T, E]` with any other error type is written in full.

`or` accepts a value, `return ...`, `break`, `continue`, or `panic(...)`.

A bare `Ok` is `Ok(())`, the success of a `Result[(), E]`: `return Ok`.
Where the Result succeeds with a value it is an error that says to
write `Ok(x)`. A pattern still writes the payload, `Ok(_)`.

A package may declare a type named `Error` of its own, and many do:
there `Error` is that type, and the boxed interface is written
`prelude.Error`, as in `fn main() -> Result[(), prelude.Error]`. The
name `prelude` reaches whatever the prelude exports, for the package
that declares one of its names.

Scope exit (SPEC §7.7):

```
let fd = open(path)?
onexit close(fd)                         // at every exit of the block
onerror log(f"failed handling {path}")   // only at an exit through an error: a ? that propagates, or a return of an Err
```

## 10. Regions: `with`

`with` binds a value whose region nothing may escape, and ends it at the
closing brace: a task scope, whose tasks are joined there (§11), and an
arena, whose allocations are released there (docs/arenas.md). A `with`
of any other value is an error that says to write `let`.

```
with s = task.scope() {
    let a = s.start(fn() { return fetch(u1) })
    s.wait()?
    use(a.take())
}                                               // no task outlives this brace

with a = arena.new() {
    let root = a.make(Node{ name: "root", parent: None })
    walk(root)
}                                               // every node is released here
```

Everything else is bound with `let` and cleaned up by its destructor when
its block ends, or by `onexit`:

```
let tx = db.begin()?
tx.exec(q1)?
tx.exec(q2)?
tx.commit()?                                    // consumes tx: no rollback
                                                // an earlier exit drops tx, which rolls back
```

## 10b. Shared objects

`shared x` moves `x` into a new counted object and yields a `shared T`.
Every copy of the handle reaches the one object: fields and methods are
reached through the handle directly, and any handle may assign through
it. Copying the handle is implicit. A borrow kept through a handle
(`let a = h.name`, the bindings of a `match h.state`, a `for x in
h.items`) counts itself in the object until its scope ends, and a change
through another handle to the object meanwhile panics (SPEC §2.3); a
change through the same handle goes ahead.

```
let a = shared Node{ value: 1, next: None, prev: None }
let b = shared Node{ value: 2, next: None, prev: Some(a) }
a.next = Some(b)                        // a cycle: the collector reclaims it
b.value = 3
if let Some(n) = a.next { println(f"{n.value}") }   // 3: a.next and b are one object
```

A `match`, `if let` or `while let` whose subject is a handle to an enum
looks through the handle: the patterns name the enum's variants and the
bindings borrow through the handle, which stays alive for the match.

```
fn sum(t: shared Tree) -> int {
    return match t {
        Leaf(v)    => v
        Node(l, r) => sum(l) + sum(r)
    }
}
```

A tree or a list that is built and then read needs no handle: a value
type may contain itself (SPEC §11.7), as `enum Tree { Leaf(int),
Node(Tree, Tree) }` does. `shared` is for one object reached from
several places and changed through them. Cycles are collected by the
runtime (SPEC §2.4); `runtime.collect_cycles()` runs a collection now.
A `shared T` stays in the task that made it.

`ref x` moves `x` into a new counted object that never changes and
yields a `ref T`, the immutable handle that stays beside `shared T`
(docs/shared.md, decision 6). Fields and methods are read through it as
through a `shared T`; an assignment or a `mut` method through it is
refused. Since its object never changes, it keeps no exclusivity
count. A `ref T` whose `T` holds no `shared` handle cannot be part of a
cycle; one whose `T` holds one can, by that handle, and the collector
frees it as any other (SPEC §2.4). A
`ref T` is not copied where it is
taken: it moves, and `.copy()` makes a second handle. It may cross to
another task when its `T` is shareable (SPEC §6.3).

```
let cfg = ref Config{ name: "prod", retries: 3 }
let mine = cfg.copy()                   // a second handle to the same object
println(f"{mine.name} {cfg.retries}")   // read through either
```

## 11. Concurrency

Every task is started in a task scope (`import "task"`, SPEC §6.1), a
value bound by `with` whose tasks end at its brace. There is no detached
task. `s.start(f)` runs the closure `f` as a task; each closure returns
a `Result`, and its value comes back through the handle `start`
returns:

```
with s = task.scope() {
    let a = s.start(fn() { return fetch(u1) })
    let b = s.start(fn() { return fetch(u2) })
    s.wait()?                           // the first error, if any
    use(a.take(), b.take())
}                                       // left early: cancelled and joined
```

The block either waits on every path that falls off its end or leaves
by `?`, `return`, `break` or `continue`, which cancel and join; `take`
comes after the `wait`. A scope is not bound by `let` nor kept in a
field, and a function that starts tasks in its caller's scope takes it
by borrow: `fn fan(s: task.Scope[Error])`.

A task that must outlive the function that starts it, a server's
connection, a client's reader, belongs to a group: a value held by
`let` or in a field, which cancels and joins its tasks when it is
dropped (SPEC §6.1).

```
struct Server {
    conns: task.Group
}

fn (s: Server) accept_one(conn: Conn) {
    s.conns.start(fn() { serve(conn) })   // captures by move
}
                                          // the last copy of conns dropped: its tasks are cancelled and joined
```

Channels use Go's arrows:

```
let jobs = chan Job(100)                // buffered
let done = chan ()()                    // unbuffered: a send waits for its receiver

jobs <- job                             // sends a copy of job, or job itself when this was its last use
let j = <-jobs                          // Job?: None when closed
close(jobs)
```

`select` waits on several channel operations and is written as a
`match` is, one arm per operation, the first ready one taken (at random
among several, SPEC §6.4):

```
select {
    v = <-results => handle(v)          // v: T?, None if results is closed
    out <- v      => sent()
    <-done        => return
    _             => continue           // nothing ready: taken at once
}
```

An arm is a receive, `<-ch` or `name = <-ch` binding what it received,
or a send, `ch <- v`; `_` is taken when no other arm is ready, and
without it `select` waits. A receive that keeps nothing is `<-ch`:
`_ = <-ch` is refused, and `deox fix` takes the `_ = ` out. The bodies follow `=>` as a `match` arm's
do. `select` is not a loop: `break` and `continue` inside an arm refer
to the enclosing loop.

A task of a cancelled scope does not wait: a receive gives `None`, so
`let j = <-jobs or break` ends its loop, a sleep returns early, and a
`select` takes the arm that receives from `task.done()`:

```
select {
    j = <-jobs     => handle(j)         // None once jobs is closed
    <-task.done()  => return Err(task.Error.Cancelled)
}
```

A scope made in a task of another scope is cancelled with it, and
`s.within(d)` gives it a deadline its nested scopes inherit:

```
with s = task.scope() {
    s.within(time.seconds(5))
    let rows = s.start(fn() { return db.query_ctx(task.context(), q, []) })
    s.wait()?                           // DeadlineExceeded after five seconds
    show(rows.take())
}
```

## 12. Unsafe and foreign code

```
link "ssl"

extern "c" fn SSL_new(ctx: *SSL_CTX) -> *SSL

@c struct sockaddr_in {
    sin_family: c_ushort
    sin_port: c_ushort
    sin_addr: c_uint
}

fn wrap(ctx: ref SslContext) -> Option[Ssl] {
    unsafe {
        let p = SSL_new(ctx.raw)
        if p == nil { return None }
        return Some(Ssl{ raw: p })
    }
}
```

`nil` exists only for raw pointers and only inside `unsafe`. Inside
`unsafe`, `&x` is also a raw pointer to `x`: `*mut T` when `x` is mutable,
usable wherever a `*T` or `*mut T` is wanted, and `p.field` reads through
a pointer. C's types live in the `ffi` package under C's names, each a
distinct type: `x as ffi.c_int` converts. `ffi.to_cstring(s)` copies a
string into an owned NUL-terminated `ffi.cstring`; `.ptr()` is what C
receives, and `ffi.from_cstring(p)` copies back, in `unsafe`. For bytes
that are not text, `ffi.string_data(s)` is a pointer to the bytes of `s`
themselves, to pass with `s.len()`, and `ffi.string_from(p, n)`, in
`unsafe`, copies `n` bytes at `p` into a string. A `link "m"` anywhere in the program adds `-lm` to
the link; `link "pkg-config:gtk4"` adds what pkg-config says of gtk4,
and `link "framework:Cocoa"`, in a `_darwin.dx` file, `-framework
Cocoa` (SPEC §8.6).

A trailing `...` makes a C function variadic: `extern "c" fn printf(fmt:
*ffi.c_char, ...) -> ffi.c_int`. The extra arguments are values with C's
representation, each with its own type and C's promotions, so an `int`
arrives as a `long long` and an untyped float as a `double`; write
`x as ffi.c_int` for a `%d`. Both backends accept a C-compatible struct
as the result of a variadic call, as for a fixed-argument call.

A C function pointer type is `extern "c" fn(params) -> R`. A top-level
function whose parameters and result all have C's representation
converts to it by name, so C can call back into it; calling through such
a pointer needs `unsafe`. `ffi.as_ptr[T](p)` and `ffi.as_void[T](p)`, in
`unsafe`, cast between `*c_void` and a typed pointer.

```
fn compare(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int { ... }
extern "c" fn qsort(base: *ffi.c_void, n: ffi.c_size_t, width: ffi.c_size_t,
                    cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)
unsafe { qsort(ffi.as_void[ffi.c_int](&xs[0]), 5, 4, compare) }
```

The type may carry effects, written before `extern`: a call through a
value of `@noblock extern "c" fn(...)` keeps `@noblock`, and a function
converted to the type must keep it (SPEC §6.1). A named type over one
takes a function by name as the type itself does.

```
type NewStringUTF = @noblock extern "c" fn(*ffi.c_void, *ffi.c_char) -> *ffi.c_void
```

Device registers and memory shared with another processor are reached
through `volatile` and `atomic`, in `unsafe` (SPEC §2.7). The order of an
atomic is written at the call, as a variant of `atomic.Order`.
`ffi.ptr_at[T](addr)` is the pointer to an address; `ffi.address(p)` the
address a pointer holds; both in `unsafe` (SPEC §11.19).

```
import "atomic"
import "ffi"
import "volatile"

let UART: u64 = 0x0900_0000

unsafe {
    let fr = ffi.ptr_at[u32](UART + 0x18)
    while (volatile.read(fr) & 0x20) != 0 { }       // the FIFO is full
    volatile.write(ffi.ptr_at[u32](UART), b as u32)

    atomic.store(&ready, 1, atomic.Order.Release)
    let old = atomic.fetch_add(&count, 1, atomic.Order.Relaxed)
    if atomic.compare_swap(&owner, 0, me, atomic.Order.AcqRel) { ... }
}
atomic.fence(atomic.Order.SeqCst)                   // no pointer: no unsafe
```

Built for `wasi/wasm32` and run in a page, a program declares the
page's JavaScript the same way, `extern "js" fn now_ms() -> f64`, and
implements it in the file beside the declaring one, `app_wasi.js` for
`app_wasi.dx`, as `export function now_ms() { return performance.now(); }`;
the parameters and result are bools, numbers, strings, `[]u8` and
`js.Value`, a result may be a `js.Promise[T]` that a task waits for,
`@export("greet") fn greet(name: string) -> string` is called from
the page, and
a result `Result[T, js.Error]` catches a throw, `extern "js" fn
parse(s: string) -> Result[f64, js.Error]` (SPEC §9, docs/js.md).

Inline assembly is an `asm` statement, in `unsafe`, with a block per
architecture, `amd64`, `arm64`, `riscv64`, `386`, `arm` or `riscv32`
(docs/asm.md). A block is
its template, one or more strings joined by newlines and written
first, then a line per operand, a `clobber(...)` of the registers it
changes and does not output, and its `options(...)`:

```
let mut t: u64
unsafe {
    asm {
        amd64 {
            "rdtsc"
            "shl rdx, 32"
            "or rax, rdx"
            out("rax") t
            clobber("rdx")
            options(nomem, nostack)
        }
        arm64 {
            "mrs {t}, cntvct_el0"
            t = out(reg) t
            options(nomem, nostack, preserves_flags)
        }
    }
}
```

An operand is `in(R) e`, `out(R) p`, `lateout(R) p`, `inout(R) p` or
`inout(R) e => p`, where `R` is a register class, `reg` or the float
class (`xmm_reg`, `vreg`, `freg`), or one register by its whole name,
`"rax"`, `"x0"`, `"a0"`, and `p` is a mutable local, a field of one, or
`_` for a register the block loses. `name = in(reg) e` names an
operand for the template, which writes `{name}`, or `{name:e}` with a
modifier, and `{{` for a brace. The options are `nomem`, `readonly`,
`nostack`, `preserves_flags` and `noreturn`; without them a block is
taken to read and write memory, change the flags and use the stack.
Every block is checked whatever the target; a target whose
architecture has no block is an error. The instructions are Intel's
on amd64 and 386. Labels are numeric, `1:` and `jnz 1b`.

A whole function is written in assembly as a declaration that states
its convention and has `asm` blocks for a body: what a function with
a frame cannot be, a context switch, an entry point, an interrupt
entry.

```
extern "c" fn ctx_switch(from: *mut Ctx, to: *Ctx) asm {
    amd64 {
        "mov [rdi], rsp"
        "mov rsp, [rsi]"
        "ret"
        options(switches)
    }
}

extern "interrupt" fn timer_entry() asm {
    amd64 {
        "push rax"
        "call {handler}"
        "pop rax"
        "iretq"
        handler = sym(on_timer)
    }
}
```

`extern "c"` is called like any C function, inside `unsafe`, with its
arguments where C's convention puts them; `extern "interrupt"` takes
none, returns nothing, is entered by the CPU and is never called. The
compiler emits the symbol and the template and nothing else: no
prologue, no stack check, no return. A block has no operands. It may
end with `name = sym(f)`, the symbol of a function or a package-level
value that `@export` names or of an `extern` function, and
`name = const(e)`, an integer the build knows, each written `{name}`
in the template. Its `clobber(...)` lists registers the convention
lets a function change; one it must keep is refused unless the block
says `options(switches)`, and an interrupt entry may list none. The
other option is `noreturn`. `@section` places the function.

A C header is imported as a package: its path ends in `.h`, and what it
declares is read by clang when the program is built (SPEC §9), so no
declaration is written by hand.

```
import "zlib.h"                        // the package zlib: zlib.crc32, zlib.Z_OK
import c "stdlib.h"                    // under an alias

link "z"

unsafe { println(f"{zlib.crc32(0, nil, 0)} {c.abs(-1 as ffi.c_int)}") }
```

## 13. A complete program

A concurrent word counter over files (`examples/wordcount.dx`).

```
import "os"
import "io"
import "strings"
import "task"

enum CountError {
    Io(io.Error)
    Empty(path: string)
}

fn (e: CountError) format() -> string {
    return match e {
        Io(inner)   => inner.message()
        Empty(path) => f"{path}: empty"
    }
}

fn count_words(path: string) -> Result[int, CountError] {
    let f = os.open(path)?
    let text = f.read_all()?                // f is closed when the function returns
    if text.len() == 0 { return Err(Empty(path)) }
    let mut n = 0
    for _ in strings.fields(text) { n += 1 }
    return Ok(n)
}

fn main() -> ()! {
    let args = os.args()
    let mut counts = [task.Handle[(string, Result[int, CountError])]][]
    with s = task.scope() {
        for path in args[1..] {
            // A file that cannot be counted is a line of the report,
            // not a failure of the scope: its Result is the task's value.
            counts.push(s.start(fn() {
                return Ok((path, count_words(path)))
            }))
        }
        s.wait()?
    }

    let mut total = 0
    for h in counts {
        let (path, r) = h.take()
        match r {
            Ok(n)  => { total += n; println(f"{path}: {n}") }
            Err(e) => println(f"{path}: {e}")
        }
    }
    println(f"total: {total}")
    return Ok
}
```

## 14. Operators and precedence

Go's table, which is short enough to remember, plus `or` and ranges at the
bottom. Highest first; operators on one line bind equally and associate
left.

```
postfix   x.f   t.0   x[i]   f(x)   x?
unary     -x   !x   ~x   &x   *p   <-ch   shared x   ref x
                                        (& only at a call site; * only in unsafe)
as        x as T                        (-x as u8 converts -x; a * b as float converts b)
          x as? T                       (an interface value's concrete type: Option[T])
power     **                            (-x ** 2 and a ** b ** c refused)
mul       *   /   %   <<   >>   &
add       +   -   |   ^
compare   ==   !=   <   <=   >   >=
and       &&
or        ||
range     ..   ..=
fallback  or
```

- `!` is logical not, `~` is bitwise not, `^` is binary xor. There is no
  `&^` and no unary `+`. Postfix binds tighter than unary, so `-x?` is
  `-(x?)` and `<-ch or break` receives, then falls back. Comparisons
  associate left like the rest, so `a < b == c` compares a `bool`; a
  range is not an operand of another range.
- `x[i]` indexes an array, a slice, a list and a string by position,
  and a `Map` by key: `m[k]` is the value of a key that is there, to
  read or to change in place (`m[k] += 1`, `m[k].items.push(x)`), and a
  panic on a key that is not; `m[k] = v` inserts or replaces
  (SPEC §8.2). On a type of the program's own, `m[i]` and `m[i, j]`
  call its method `fn (m: Matrix) index(i: int, j: int) -> float`, with
  as many indices as it takes. Where the element is changed (`m[i, j]
  = x`, `m[i, j] += x`, `&m[i, j]`, a `mut` method on it) they call
  `fn (m: mut Matrix) index_mut(i: int, j: int) -> mut float` instead,
  whose result is the place to change (SPEC §3.1).
- `t.0`, `t.1` select a tuple's elements by position, counted from
  zero: places to read, to assign through a mutable tuple (`t.0 = 1`),
  and to borrow, each on its own (`f(&t.0, &t.1)`). They nest, `t.1.0`,
  and work through a handle and on a named tuple type.
- No `++` or `--`. Assignment and compound assignment (`+= -= *= /= %=
  <<= >>= &= |= ^=`) are statements, not expressions. A match arm may be
  one (§8); nothing else that takes an expression does. On a string,
  `s += t` is `s.push(t)`: it appends to a `mut` string (SPEC §5.3).
- `..` is exclusive, `..=` inclusive. A range binds looser than arithmetic,
  so `0..n+1` is `0..(n+1)`.
- `or` is lowest and right-associative, so `a or b or c` tries each in
  turn.
- Operands are evaluated left to right, as written: an operator's
  operands, a receiver and then its arguments (named ones in the order
  written), a literal's elements and fields, a collection before its
  index. An assignment evaluates its right side first. An operand that
  is read where it lies may not be followed by one that changes what it
  reads: `xs[0] == take(&xs)` is refused, `take(&xs) == xs[0]` is not
  (SPEC §2.9).
- On a type of the program's own, `+ - * / %` call its methods `add`,
  `sub`, `mul`, `div` and `rem`, and unary `-` calls `neg`, as `==` and
  `<` call `equals` and `compare`. Both operands have the type and are
  borrowed, and the result is a new value of it:

  ```
  fn (a: Vec) add(b: Vec) -> Vec { return Vec{ x: a.x + b.x, y: a.y + b.y } }
  fn (a: Vec) neg() -> Vec { return Vec{ x: -a.x, y: -a.y } }

  let c = a + b - -a          // a.add(b).sub(a.neg())
  total += c                  // total = total + c
  ```

  One method per operator and no conversion of an operand. A product
  by a number goes through one more method of a fixed shape: `fn (v:
  Vec) scale(k: f32) -> Vec` makes `f32` the type's scalar, and `v *
  k`, `k * v` and `v *= k` are `v.scale(k)`; with `fn (v: Vec)
  unscale(k: f32) -> Vec` beside it, `v / k` and `v /= k` are
  `v.unscale(k)`. The operands are still evaluated as written, `k`
  before `v` in `k * v`. `k / v` and `v % k` are refused, and so is a
  number of another type, `v * x as float` says which to write; a literal
  takes the scalar's type. A compound assignment is the assignment
  written out, so its target is a variable or a field. Nothing traps
  unless the method does (SPEC §3.1).
- On numbers with units (SPEC §3.3), `+ - %` and the comparisons need
  one unit on both sides, `*` and `/` combine the units, a shift keeps
  the left operand's, a literal takes the unit wanted of it beside
  `+ - %` and a comparison and none beside `*` and `/`, and a unit's
  name is the constant one of that unit: `x * m` attaches a unit,
  `(d / m) as float` and `d as float` strip one, `x as float[m]` attaches one.
  A change of scale is named on the type it goes to:
  `float[m].rescale(trip)` of a `float[km]` multiplies by 1000, and
  `i64[eur_cent].rescale(price)` of an `i64[EUR]` by 100.
- Arithmetic that does not trap is a call on the type (SPEC §4.3):
  `u64.wrapping_mul(a, b)`, `u8.saturating_add(a, b)`,
  `i32.checked_sub(a, b)`, each for `add`, `sub` and `mul`. The power
  is named the same way, `i64.pow(x, n)`, which traps, and
  `wrapping_pow`, `saturating_pow` and `checked_pow`, with `n` a `u64`.
- `x ** n` is the power (SPEC §4.3): `T.pow(x, n)` on an integer, with
  `n` a `u64` (`x ** k as u64` for a signed `k`), the library's `pow`
  on two floats of one type, and the method `fn (x: T) pow(n: u64) ->
  T` on a type of the program's own. It binds tighter than `*` and
  looser than `as` and the prefix operators, and the two readings
  other languages disagree on are refused rather than chosen: `-x ** 2`
  asks for `-(x ** 2)` or `(-x) ** 2`, and `a ** b ** c` for the
  parentheses. There is no `**=`. Where a type or an operand begins,
  `**` is two stars: `**T` is a pointer to a pointer and `**pp`
  dereferences twice, but `a**p` is a power, and `a * *p` the product.
- A conversion is written `x as T`, not as a call: `x as i32` widens
  or traps on narrowing (SPEC §4.4). The two that change the value are
  calls on the type: `i8.truncate(x)` chops bits; `u8.saturate(x)` clamps,
  and takes a float too; `x as float` and `x as int` cross between integers
  and floats under the rules of §4.4. `b as u64` of a `bool` is 0 or 1;
  the way back is `x != 0`. `xs as []f64` views a `[]float` as a
  `[]f64`, and `xs as []i64` a `[]int`, either way and for free;
  `&(w as []f64)` passes a mutable slice `w` to a `mut []f64`
  parameter. In an arm of `match type T` that names one type, a `[]T`
  is viewed as that type's slice is. No other slices convert.
- `x as? T` reads the concrete type an interface value holds, an
  `Option[T]` that borrows from the box (SPEC §3.1). The `?` right
  after `as` is the operator's: `x as? T?` is refused, and `(x as? T)?`
  is a `?` on the Option.

## 15. Closures

One form, Go's `fn` literal, with an expression-bodied short form that
reuses `=>` from `match`, as a named function's body may (§3):

```
xs.sort(fn(a, b) { return a.key < b.key })
xs.map(fn(x) => x * 2)
s.start(fn() { return worker(jobs) })
let show = fn(xs: []int) => for x in xs => println(f"{x}")   // a loop, with no result
```

Parameter types are inferred from the parameter the closure is passed to
and may be written when they cannot be. The result is inferred from the
body: where a generic function takes a `fn() -> T`, a block that
returns a value binds `T` to its type, and a block that returns none
binds `T` to `()`, so `timed("load", fn() { load(&db) })` needs no
second function for the case without a result. Only a closure literal
does this: a named `fn work()` is a `fn()`, not a `fn() -> ()`. A closure that
outlives the call it is passed to, one that is stored or kept, captures
values by copy and resources by move; one that does not, passed to a
borrowed parameter or to a scope's `start`, reads its captures where
they lie and may change a `let mut` variable outside it (SPEC §2.9).

A named function is a value of its `fn` type wherever one is wanted, and in
a `let` that names no type, from this package or another:

```
xs.sort(by_len)
let upper = strings.to_upper
steps.push(shout)
```

A method or a generic function is passed as a closure that calls it.

A named function and a closure without captures have no environment, so
they are shareable and copyable (SPEC §6.3). A closure whose captures
are all shareable, and which changes none of them, is shareable where it
is written and in a `let` of it, but not copyable. A type parameter may be
bounded by a `fn` type, with markers, to ask for one:

```
pub fn serve_fn[F: fn(Request) -> Response + shareable + copyable](l: net.Listener, f: F)
```

## 16. Attributes

`@name` or `@name(args)` immediately before the declaration it applies to.
A file-level attribute is the first non-comment line of the file. One
attribute goes before a statement: `@bound(n)` before a loop.

```
@c struct timeval { ... }              // C layout
@c @packed struct gdtr { ... }         // C layout, every field at the next byte
@c @align(64) struct line { ... }      // C layout, at a multiple of 64 bytes
@arena struct Node { ... }             // made by an arena, and may hold borrow Node (docs/arenas.md)
@arena enum Expr { ... }               // the same, as variants: a.make(Add(l, r))
@inline fn hot() { }
@noinline fn kept_apart() { }
@cold fn unlikely() { }
@deprecated("use open2") fn open() { }
@test fn parses_empty() { }            // part of the test build
@test(seeds: 500) fn replicates() { }  // run under the simulator with the seeds 1 to 500 (SPEC §8.5)
@bench fn hash_1k(n: int) { }          // runs n iterations under deox test -bench
@fuzz fn parse_never_panics(data: string) { }  // fed inputs by deox test -fuzz
@ct_test(32) fn sum_time(key: string) { }  // timed on 32 zero and 32 random bytes by deox test -ct
@embed("data/words.txt") let words: string   // the file's contents, read at build time
@steps(1_000_000_000) const big: [4096]u64 = make()  // the most steps its evaluation may take
@align(4096) let mut pml4: [512]u64 = [512]u64{}  // at a multiple of 4096 bytes
@section(".text.boot") fn early() { }        // in that section of the object
@export("kernel_main") fn kmain() { }        // a C symbol of that name, which C calls
struct User { @tag("json", "id") id: int }    // data on a field, for reflective code (§7)
enum Body { @tag("proto", "4") Text(string) }  // and on a variant
struct Login { user: string, @secret password: string }  // a key or a secret: never formatted, never reflected (SPEC §3.8)
@c @size(24) struct point { @offset(8) weight: f64 }  // C's layout, asserted: an error with the real figures when it differs
@bits(u64) struct Pte { present: bool, _: u11, frame: u40, _: u12 }  // one integer, its fields bits from bit 0 up
@wire(be) @size(8) struct Udp { src: u16, dst: u16, len: u16, @le sum: u16 }  // a byte form: Udp.get(xs, at), u.put(&xs, at)
@mmio struct Timer { @rw load: u32, @ro value: u32, @wo clear: u32 }  // a device's registers, through volatile.Regs[Timer]
@noblock fn poll(q: Queue) -> Option[Job] { } // nothing it reaches parks the task (docs/effects.md)
@noalloc fn fill(buf: mut []f32) { }          // nothing it reaches allocates or frees (docs/effects.md)
@nopanic fn step(x: f32) -> f32 { }           // nothing it reaches can panic, nor allocates (docs/effects.md)
@realtime fn render(buf: mut []f32) { }       // all three, no count, lock or system call, and no loop without a bound (docs/effects.md)
@bound(64) while err > eps { }                // a loop of at most 64 rounds, before its label if it has one (SPEC §6.1)
@realtime @bound(16) fn walk(n: Node) { }     // calls itself 16 deep at most, which @realtime and @nopanic then allow
@kernel fn saxpy(i: int, a: f32, xs: []f32, ys: mut []f32) { }  // run by a device, an invocation an index (docs/gpu.md)
@trap pub fn (a: Decimal) add(b: Decimal) -> Result[Decimal, Error] { }  // a + b calls it, and panics on Err (SPEC §3.1)
@clones("x86-64-v3") fn dot(xs: []f32, ys: []f32) -> f32 { }  // also compiled for that level, the copy run chosen at start (docs/simd.md)
@cpu("aes", "clmul") fn seal_blocks(...) { }  // compiled for those CPU features, in a file for one architecture (docs/hwcrypto.md)
interface Filter { @noblock fn run(mut, buf: mut []f32) }  // promised on the interface, for every type that claims it
type Hook = @noblock extern "c" fn(*ffi.c_void)  // promised on a C function pointer type, for every function converted to it (§12)

@build(os == "openbsd" || arch == "arm64")   // file-level build condition, above the first declaration
@build(with("blas"))                         // in a build run with -with blas (SPEC §8.5)
```

`@inline` asks that the function's body replace each call of it: both
backends inline it in an optimised build, and across packages (each
unit that calls it holds the body). A build without optimisation
(`-fast`, `-g`) keeps the calls, since there every inlined call's
locals would take their own slots in the caller's frame. A function
that reaches itself is inlined where the compiler finds it worth it.
`@noinline` asks the opposite, in both backends as well: the function stays a
function, every call of it is a call, and so it has a frame of its own
in a profile and a panic trace, and a benchmark measures the call it
is about. `@cold` says the function is rarely called: it is kept out
of line and its callers are laid out for the path that does not call
it. `@inline` beside `@noinline` or `@cold` is an error.

`@cpu("name", ...)` compiles a function for instructions the CPU may
lack: `aes`, `clmul`, `sha1`, `sha2` and `sha512` on amd64, and those and
`sha3` on arm64, the features std/internal/cpu asks about
(docs/hwcrypto.md). The function is declared in a file that builds for
one architecture, by its name (`_amd64.dx`) or by `@build`, and is a
function by name: not a method, a value, `@test`, `@bench`, `@fuzz`,
`@ct_test` or `@export`, nor `main`. Inside, it calls the intrinsics of
std/internal/cpu that need its features, and other `@cpu` functions
whose features it has, with no test; a closure in it is compiled
without them. A `@cpu` function that is `@inline` becomes part of each
caller, and is called, as an intrinsic is, only from functions
compiled with its features: a helper of a kernel. A call from a function that lacks one of the
callee's features tests the CPU first and panics if the CPU lacks it
(SPEC §2.6), unless it is under `if cpu.X()` for each one. A build
whose C compiler cannot compile them, tcc's or the portable form,
compiles each as its panic, and std/internal/cpu answers that the CPU
has none.

`@clones("x86-64-v3")` compiles the function for the baseline and for
each x86-64 level named, `"x86-64-v2"`, `"x86-64-v3"` or `"x86-64-v4"`,
once each, and a call runs the copy for the highest of them the CPU
has, chosen before `main` from what `cpuid` says, else the baseline's:
every copy gives the same result, since no level changes what an
operation means. On another architecture the function is compiled once.
A clone cannot be `@inline`, `@cpu` or `@kernel`, and has a body.

`@test` takes one optional argument, by name as a call's is (§5b):
`@test(seeds: N)`, N an integer literal of 1 or more, runs the test
under the simulated scheduler with each of the seeds 1 to N (SPEC §6.2,
§8.5). It is the only argument by name an attribute takes; another
attribute's arguments are written alone.

`@embed("PATH")` before a package-level `let NAME: string`, written
with no value, gives it the contents of the file at PATH when the
program is built: its bytes as they are, which need not be UTF-8. PATH
is relative to the directory of the file that declares it, written
with slashes, and stays below it: no `..`, no absolute path. The file
is part of what the build depends on, so a change to it alone rebuilds.
A `mut`, another type, or a value written as well is an error.

`@steps(n)` before a `const` replaces the budget of its evaluation, a
hundred million steps, with `n`, a positive integer literal: one step
is one expression evaluated. A `const` that needs more says so in its
source, so that no flag changes what a package means. Before a `let`,
which is evaluated as an optimization with a budget of its own, it is
an error.

`@tag(KEY, VALUE)` goes before a struct's field or an enum's variant,
on its line or on one of its own, and nowhere else: two string
literals, the key not empty, a key once per field or variant. The
compiler does not read tags; a fields loop does, with `f.tag(KEY)`
(§7). A tag no code reads is not an error. A variant carries `@tag` and
`@deprecated`, and no other attribute:

```deox
enum Body {
    @tag("proto", "4") Text(string)
    @tag("proto", "5") Blob(bytes)
}
```

`@secret` goes before a struct's field, on its line or on one of its
own, and takes no argument: the field holds a key or a secret (SPEC
§3.8). A type with one has no derived format, so formatting it is an
error that names the field unless the type declares `format()`, and it
meets no `fields[...]` bound:

```deox
struct Login {
    user: string
    @secret
    password: string
}
```

`@packed` and `@align(n)` lay out a `@c` struct (docs/freestanding.md):
`@packed` puts every field at the next byte and the struct at any
address, as C's `packed` does, so a field is a number, a bool, a raw
pointer or a value of alignment 1, and `&s.f` of a wider one is an
error; `@align(n)`, a power of two up to 65536, raises the alignment,
and alone is refused below what the fields need. `@align(n)` before a
package-level value aligns it. `@section("name")` before a function or
a package-level value puts it in that section, and keeps it there when
nothing in the program uses it. `@export("name")` before a top-level
function with C's representation throughout, or before a package-level
value of one, defines a C symbol of that name: C calls the function as
it calls a callback (SPEC §9), and reads and writes the value. A value
placed or exported is in the object with its value, which is a
constant. An exported name is a C identifier, not starting with `dx`
and not `main`, and is exported once in a program.

`@size(n)` before a `@c` struct and `@offset(n)` before one of its
fields state its C layout in bytes (docs/layout.md). Both are
assertions and neither moves anything: the checker computes the layout
C gives the struct and refuses an assertion that disagrees, with the
real size and every field's offset in the message, so a struct written
to match a format, a device or a C header is checked where it is
declared. `deox bind` writes them on every struct it binds, from the
layout clang reports. On a `@wire` struct they state its byte form.
On any other struct they are refused.

`@bits(uN)` before a struct, N one of 8, 16, 32, 64 and 128, makes it
one integer whose fields are bit ranges, placed from bit 0 up in the
order written and filling the integer exactly (SPEC §3.5). A field's
type is `bool`, a fixed-width integer, a payload-free enum of a power of
two variants, another `@bits` struct, or a width written as a type,
`u1` to `u127` or `i2` to `i127`, which is a type nowhere else. Gaps are
fields named `_`. `T.from_bits(raw)` and `v.bits()` convert from and to
the integer. `@size(n)` may state a `@bits` struct's size, and
`@offset(n)`, a byte offset, is refused on its fields. `deox bind` writes
each run of a C struct's bit-fields as `@bits` structs (SPEC §9).

`@wire(be)`, `@wire(le)` or `@wire` before a struct gives it a byte
form: its fields one after the other with no padding, each word in the
order the struct says, big-endian or little-endian, or the one `@be` or
`@le` before the field says (SPEC §3.6). `@wire` alone is for a struct
none of whose words is wider than a byte. A field is a fixed-width
integer of 8 to 64 bits, `f32`, `f64`, a `@bits` struct, another
`@wire` struct, or an array of these. `T.wire_size`, `T.get(xs, at)`,
`T.read(s, at)`, `v.put(&xs, at)` and `v.push(&sb)` are derived.
`@size(n)` and `@offset(n)` state the byte form, and `@be` and `@le`
are refused on a field of any other struct.

`@mmio` before a struct makes it a map of a device's registers (SPEC
§3.7), placed one after the other as written, gaps being fields named
`_`. Every other field says how it is reached, `@ro`, `@wo` or `@rw`,
which are refused on a field of any other struct. A register is an
unsigned integer of 8 to 64 bits, a `@bits` struct, or an array of
these, at an offset that is a multiple of its width. `@size(n)` and
`@offset(n)` state the map. `regs.f.read()` and `regs.f.write(v)`,
`regs` a `volatile.Regs[T]`, are the only uses of a register.

`@noblock`, `@noalloc`, `@nopanic` and `@realtime` are the checked
effects of docs/effects.md: each promises something of the function
and of everything it reaches, and the checker holds it to the promise
through every call, the ones the compiler inserts included. They go
before a function, a method, a builtin or C declaration, which is
trusted, or a method of an interface, which every type that claims the
interface must keep. All four are checked (SPEC §6.1): within a
package each effect is inferred over the call graph, so a function
without the attribute may be called by one with it when its own reach
keeps it; across packages only what is written counts. `@nopanic`
implies `@noalloc`, and `@realtime` the three others.

`@bound(n)` bounds what `@realtime` refuses unbounded: before a
`while`, a `while let`, a `loop` or a `for`, on the loop's line or the
lines above it and before its label, it promises at most `n` rounds;
before a function, at most `n` calls of itself under one another. `n`
is a constant `int` above 0: a literal, or a package-level `const` or
`let` that holds one. It is the only attribute a statement takes, and
`deox fmt` writes it on the loop's line. The checker trusts it; `deox
test -effects` aborts on a round or a call past it (SPEC §6.1).

`@kernel` goes before a top-level function whose first parameter is
the invocation's index, `i: int`: `gpu.Device.run(saxpy, n, a, xs,
&ys)` calls it for each index below `n`, a `[]T` parameter given a
`gpu.Buffer[T]` and a `mut []T` one `&b` of one (SPEC §6.5). The checker
holds it, and what it calls, to what a device runs, and writes its
`mut []T` parameters at `ys[i]` alone or through `std/gpu`'s atomics.
`@kernel(workgroup: 64)` runs its invocations in groups of 64, and a
parameter written `tile: group [64]f32` is the group's memory, which
`run` takes no argument for. `group` is a word only there, before an
array type, after a parameter's colon (`shared` names a handle, §10b); `gpu.barrier()` and
`gpu.local_index()` go with it (SPEC §6.5).

```
@kernel(workgroup: 64) fn sums(i: int, xs: []f32, out: mut []f32, tile: group [64]f32) { }
```

The set is closed: unknown attributes are errors, and new ones are added
to this document, not invented in code. An attribute before a
declaration it says nothing about, `@noinline struct`, is an error too.

## 17. Labels

Go's form. A label precedes a loop on its own line and is the target of
`break` or `continue`.

```
outer:
for row in rows {
    for cell in row {
        if cell.bad() { continue outer }
        if cell.last() { break outer }
    }
}
```

## 18. Blocks as values

`if` and `match` are expressions when used in value position. A block in
value position yields its final expression. `if` used as a value must have
an `else`. Used as a value, every arm or branch must yield one; the
error is at the one that does not and says what it is, an assignment
or an empty block. A function body is not a value position: `return`
stays explicit.

```
let sign = if x < 0 { -1 } else { 1 }
let label = match s {
    Circle(_) => "round"
    _         => "angular"
}
```

## 19. Interpolation

`f"..."` strings interpolate `{expr}` with any expression. `{{` and `}}`
are literal braces. A string or a rune inside the braces is written as
anywhere else, with plain quotes and its own escapes, and what it holds
is text: `f"{quote("a\"b")} {count(s, '}')} {tag("k:v")}"`. The quotes
are not escaped: `{f(\"a\")}` is an error that says so. A format spec follows a colon: `[0|-][width][.prec]
[type]`, where `0` pads numbers with zeros after the sign, `-` aligns
left, and the type is `x`, `X`, `o`, or `b` for integers in another base,
`f`, `e`, or `g` for floats; `.prec` is digits for floats and a maximum
length for strings. A string's width and length count runes, as
`strings.pad_left` does, and a length never cuts one; a byte that is
not UTF-8 counts as one. `{255:08x}` is `000000ff`, `{3.14159:.2f}` is `3.14`,
`{"ab":-4}` is `ab  `. Anything else in a spec is an error: an
alignment other than `-` (`>`, `^`), a fill, a sign, a precision on an
integer, zeros padding a string, a base on a float or `e`, `f`, `g`
on an integer. A width or a precision is at most 1000000, and a
larger one is an error. A float with a precision prints its digits
exactly, the same on every backend and target, at any precision; the
form of one without a spec is below. An interpolated value must be a number, a string,
bytes, or satisfy `Formattable`, which a struct, an enum, a tuple, an
array, a slice and a collection do when their parts do; the compiler
reports the type that does not, and the part in the way.

Without a spec: an integer is decimal; a `bool` is `true` or `false`; a
`rune` is its character in UTF-8; a string is its bytes; `bytes` are
lowercase hex; a type with `format()` is what it returns. A type without
one derives its format from its parts (SPEC §3): `Point{x: 1, y: -2}`
for a struct, its name without its type arguments and every field,
private ones too; `Circle(1)` or `Dot` for an enum's variant, `Some(3)`
and `None` for an `Option`; `(1, "a")` for a tuple; `[1, 2]` for a
`List`, an array or a slice; `{1, 2}` for a `Set` and `{"a": 1}` for a
`Map`, in the order they iterate. Inside one, a string or a rune is
written as its literal is, quoted and escaped, `Person{name: "Ann",
initial: 'A'}`, and a part with its own `format()` is that text. A float is the shortest decimal that
reads back as the same value, as Go's `strconv` and Rust's `Display`
print it, in plain notation when its exponent is between -4 and 20 and
with `e` otherwise; `NaN`, `+Inf` and `-Inf` are spelled so. With
`.prec`, rounding is to nearest, ties to even. (Implementation status:
not yet. Without a spec a float prints as C's `%g` would, six
significant digits, so `{1.0 / 3.0}` is `0.333333` and does not read
back; the infinities are `inf` and `-inf`, and every NaN is `nan`,
whatever its sign, which is the target's and not the program's. The
digits are the same on every backend and target, as with a precision.)

## 19b. Command literals

`process.command("...")`, `os/process`'s `command` with one argument,
a string literal written in place, is a command to run, a
`process.Pipeline` (SPEC §5.4); with two, `process.command(cmd, args)`,
it is a `process.Command` built at run time. The literal's text is
split into words when the program is compiled, and nothing
interpolated is split again:

```
process.command("tar -czf {out} -C {dir} {..files}").run()?
let head = process.command("git rev-parse --short HEAD").output()?
process.command("journalctl -u app --since today | grep -c ERROR").output()?
process.command("pg_dump {db} > {path} 2>> {log}").run()?
process.command("LC_ALL=C sort -u {file}").run()?
process.command("awk '{print $1}' {file}").run()?
```

- The package is named as it is imported: `import proc "os/process"`
  makes it `proc.command("...")`.
- The argument is a string literal, written in place: a variable, an
  f-string or a concatenation there is refused, since only text known
  when the program is compiled can be split then. A method `command`
  of any other value is an ordinary call, its string a plain one.

- Spaces and tabs separate words. Text and interpolations written
  together are one word: `--out={path}`, `{host}:/srv/backup/`.
- `{x}` is one argument, formatted as in an f-string, a spec
  included: `{mode:o}`. `{..xs}` is one argument for each element of
  a list, an array or a slice, none for an empty one, and is a word
  of its own.
- `'...'` is text as it is, braces and operators included, and no
  escape but `\"`, which is the quote: `'{print $1}'`, `'*.log'`,
  `''` (an empty argument). Outside it the escapes of a string literal
  apply, `\'` is an apostrophe, and `{{` and `}}` are braces.
- Words of the form `NAME=value` before the program set that variable
  for the command. The program is the first other word.
- `|` joins two commands, standard output to standard input. `< p`,
  `> p`, `>> p`, `2> p`, `2>> p` redirect a stream to or from the
  file at the next word, which may be interpolated and need not be
  spaced: `2>/dev/null`. `2>&1` sends standard error where standard
  output goes, and is written after a redirection of standard output.
- What sh would read otherwise is an error that says what to write:
  `*`, `?` and `[` (globs), `$`, `` ` ``, `;`, `&`, `&&`, `||`, `(`,
  `)`, `<<`, `|&`, `>&`, and `~` or `#` at the start of a word. Quoted,
  each is text.

A command literal is one line, as a string is. `cmd"..."` is its old
spelling, refused with `process.command("...")` as the fix.

## 20. Enum variants

Variants are exported with their enum; there is no per-variant visibility.
Hiding a variant would make exhaustive matching impossible for callers.
A type that wants to add variants later without breaking callers is
declared `@nonexhaustive`, which forces callers to write a wildcard arm.

An enum without payloads has ordinals, its variants numbered from zero
in declaration order (SPEC §3.2): an integer conversion reads one,
`from_ordinal` on the type goes back, `count` says how many there are.

```
enum Op {
    Halt
    Add
    Jump
}

let code = Op.Jump as u8                  // 2
let op = Op.from_ordinal(code)            // Option[Op]: None when out of range
for i in 0..Op.count() { ... }            // 3 variants
```

A value is compared with a variant that carries nothing whatever its
other variants hold: `opt == None`, `opt != None`, `slot == Slot.Empty`
look at the tag alone, so they need no payload to have `==`. An
`Option` also answers `opt.is_none()` and `opt.is_some()`.

A `match` covers every value of its subject, and coverage is computed
through nested patterns: a variant's payload, a tuple's elements, a
struct's fields, `true` and `false`. A number, a rune or a string is only
covered by a wildcard or a binding. The error names a missing case, such
as `Ok(Full)` or `(A, Y)`. An arm that the arms above it already cover
is an error as well. An arm with a guard covers nothing, since its
guard may be false: it does not complete a match and hides no arm below
it, so `x if x > 0` and `x if x <= 0` still need a last arm.

`match x` reads a variable where it lies; a binding that is kept is a
copy of a value, which costs a count. A payload that is a resource
cannot be copied, so taking it out is asked for: `match own x` consumes
`x`, the payloads move into the bindings, and `x` is gone after the
match, as after any move.

```
let reply = match own msg {               // msg: Message, which holds a Conn
    Hello(conn) => serve(conn)            // conn is the resource itself
    Ping        => "pong"
}
```

A tuple written as the subject is matched element by element, each
binding reading the variable its element came from.

```
match (a.outcome, b.outcome) {
    (Digest(x), Digest(y)) => x == y
    _                      => false
}
```

A struct is taken apart by naming its fields; each binds under its own
name, or is matched against a pattern after a colon, and `field: _`
drops one. Every field is named. A type with a destructor is taken
apart only in the package that declares it, and its destructor then
does not run: that is how a method gives back what the value wrapped
(SPEC §2.8).

```
pub fn (w: Writer) into_inner() -> File {
    let mut last = w
    last.flush()
    let Writer{ file, buf: _ } = last     // file moves out; drop() does not run
    return file
}
```


```
let Timed{ at, seq: _, event } = t        // t is gone; at and event are owned
match t {
    Timed{ at: 0, seq: _, event: _ } => "at the start"
    Timed{ at, seq: _, event: _ }    => f"later, at {at}"
}
```

A bare name in a pattern is a variant of the subject's enum, or else a
binding. A constant is compared when it is qualified: by its package,
or by `Self` for one of this package.

```
const HALT: u8 = 3
match op {
    Self.HALT => stop()                   // op == 3
    other     => run(other)
}

match state {
    Running(pid) => stop(pid)
    Idel         => {}                    // error: `Idel` matches every State and is never used;
}                                         //   did you mean the variant `Idle`? to match anything, write `_`
```

`match mut x` changes `x` where it lies. Each binding is another
name for the part of `x` it matched, used as a `mut` parameter is:
assigned, changed with a compound assignment, passed with `&`, the
receiver of a `mut` method. `x` is a place the function may change,
a `mut`, a `mut` parameter, a field or an element of one, and it
stays what it is: nothing is moved out of it or copied.

```
match mut shape {
    Circle(r)  => r *= 2.0                // the radius of shape itself
    Rect(w, h) => { w += 1.0; h += 1.0 }
    Empty      => shape = Circle(r: 1.0)         // no binding: shape may be replaced
}

if let Some(buf) = mut conn.pending {     // also after the = of if let and while let
    buf.push(line)
}
```

While a binding lives, the part it names is reached through it alone:
the subject is not assigned, moved or passed along whole, and two
bindings of one arm name two parts, changed independently, of a
variable, a field, an element `xs[i]` or a map entry `m[k]`. The subject
is held by a variable: one reached through a `shared T` handle is
changed by assignment through the handle (§10b), since another handle
could reach it while the arm runs.

`if let` and `while let` take the same `own`, after the `=`, for a
resource. The subject
is consumed whether or not the pattern matches: when it does not, it is
dropped before the else branch runs, and it is gone after the `if`
either way. `while let pat = own x` consumes `x` each time round, so the
body must assign `x` a new value, and `x` is gone after the loop.

```
if let Hello(conn) = own msg {
    serve(conn)                           // conn is moved out of msg
}

let mut next = Some(first)
while let Some(job) = own next {
    next = job.run()                      // run takes the job, returns what follows
}
```

## 20b. Formatting

`deox fmt` prints one style and takes no options, and what it prints
formats to itself. Where the rules below leave a choice, the choice is
the author's and it is kept.

Indentation is four spaces. Binary operators and `=>` take a space on
each side; a comma takes one after. Blank lines are kept, several
collapsing to one, and none is added.

A body written on one line stays on one line: a block, a `struct`, an
`enum`, a one-method `interface`, a `match` (its arms joined by commas).
Written across lines, it takes one member to a line.

Anything written between brackets and separated by commas may break
after a comma, and may close on a line of its own after its last
element, with a trailing comma or without one: literals, arguments,
parameters, generic arguments, type lists and patterns alike.

A list is an array, list or tuple literal's elements, a call's
arguments, a struct literal's fields, or a function's parameters; the
formatter keeps its line breaks, and joins any other bracketed sequence
onto one line. Written on one line it stays on one.
When an element starts a line of its own the list is printed in rows:
the opening delimiter ends its line, each source line of elements makes
one row, indented, every row ends in a comma, and the closing delimiter
takes a line. When every row holds the same number of elements their
columns are aligned; a last row may run short once two full ones have
set the columns. An array or list literal written on one line that would
run past column 100 is wrapped, one element to a line; nothing else is
wrapped for width. A one-line block or `match` holding a literal so
wrapped takes one member to a line, as if written across lines.

```
let font: [10]u8 = [
    0xF0, 0x90, 0x90, 0x90, 0xF0,
    0x20, 0x60, 0x20, 0x20, 0x70,
]
```

A line break after a binary operator is kept, and what follows is
indented once.

The arrows of a `match` align on the longest pattern. A pattern more
than 24 columns longer than the shortest is set apart, so that it does
not push the others out; the patterns set apart align among themselves
by the same rule.

```
match e {
    Key(k) => name(k)
    Click(Left, x, y) | Click(Middle, x, y) | Click(Right, x, y) => at(x, y)
    Quit   => "quit"
}
```

A function's or a method's body that is one `return` of a value, or in a
function with no result one call, assignment or send, is written `=> x`
when the whole declaration then fits in 100 columns; any other body is a
block, and an expression body too long for one line opens into the
block it stands for (§3). A comment inside the block keeps it. A
`match` arm's `=> { x }`, with `x` an expression, an assignment or a
send, loses its braces when `x` prints on one line. The body of an
`if`, an `else`, a `for` or a `while` stays in the form it was written
in, a block or `=> statement` (§8): neither is rewritten into the other.
A closure's body stays as written too, `fn(x) { return x * 2 }` or
`fn(x) => x * 2`.

```
fn area(r: float) -> float => 3.14159 * r * r
fn log(s: string) => println(s)
```

A `select` arm whose body is a single statement that began on the
arm's line keeps it there, unless the line would pass column 100; any
other body is indented below the case. The bodies kept on adjacent arm
lines align, under the rule for arrows. A loop label is printed directly
above its loop.

A comment stays with what it was written beside. One on a line of its
own stays above the declaration, statement, field, variant, arm, case or
row that follows it. One that ends a line stays at the end of that line,
two spaces after the code, including after an opening brace and after a
block written on one line. Trailing comments on adjacent lines at the
same indentation align on the longest of those lines. A block comment
written before something on its line stays before it, a space between:
`a + /* inside */ b`, `/* between */ Green`, `/* x */ Blue => 3`.

```
struct Machine {
    mem: [4096]u8        // the program starts at 0x200
    display: [2048]bool  // 64 x 32, row-major
}
```

## 21. Open syntax questions

None open. Everything here has survived a parser, a type checker, a
backend and twenty-nine programs; the next thing one of them disagrees with
gets rewritten.
