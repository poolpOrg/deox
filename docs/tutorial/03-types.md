# 3. Types

Every value has one type, known when the program is compiled, and
nothing changes type by itself. This chapter is the list of them, with
a program that uses each kind once.

```dx file=code/03_types.dx
import "strings"

type Celsius = float  // a type of its own, stored as a float

fn twice(f: fn(int) -> int, x: int) -> int => f(f(x))

fn inc(x: int) -> int => x + 1

fn main() {
    // Integers: sized ones, and four for everyday use.
    let a: i8 = -128
    let b: u16 = 65535
    let c: int = 1 << 40
    let n: int = 3
    let d: int = -1
    println(f"{a} {b} {c} {n} {d}")
    println(f"a u8 holds {u8.min} to {u8.max}; i64.max is {i64.max}")

    // Floats, booleans and runes.
    let pi: float = 3.14159
    let half: f32 = 0.5
    let yes = true
    let r = 'é'
    println(f"{pi:.2f} {half} {yes && !false} {r} is U+{r as u32:04X}")

    // Text: string is immutable bytes, string builds one, bytes is not text.
    let s = "héllo"
    let mut sb = ""
    sb.push(s)
    sb.push_rune('!')
    let raw = strings.to_bytes(s)
    println(f"{s.len()} bytes, {sb}, the first is {raw[0]}")

    // Arrays, slices and tuples.
    let grid: [3]int = [1, 2, 3]
    let middle: []int = grid[1..3]
    let pair: (string, int) = ("age", 36)
    println(f"{grid.len()} {middle.len()} {middle[0]} {pair.0}={pair.1}")

    // Absence and failure are types.
    let maybe: Option[int] = None
    let parsed: Result[int, string] = Ok(7)
    println(f"{maybe or -1} {parsed or 0}")

    // Collections from the prelude.
    let mut ages = [string, int]{}
    ages["ada"] = 36
    let mut tags = [string]{}
    discard tags.insert("math")
    let squares = List.filled(4, 0)
    println(f"{ages["ada"]} {tags.contains("math")} {squares.len()}")

    // A counted handle: two owners of one list.
    let shared = ref List.filled(3, 1)
    let other = shared.copy()
    println(f"{other.len()} elements, seen through two handles")

    // Functions are values.
    println(f"{twice(inc, 5)} {twice(fn(x) => x * 3, 2)}")

    // A named type converts both ways, and only on request.
    let t: Celsius = 21.5
    println(f"{t as float + 0.5}")

    // Default values are asked for.
    let zero = int()
    let blank = [4]u8{}
    let nobody = [string][]
    println(f"{zero} {blank[3]} {nobody.len()}")
}
```

```text output=code/03_types.dx
-128 65535 1099511627776 3 -1
a u8 holds 0 to 255; i64.max is 9223372036854775807
3.14 0.5 true é is U+00E9
6 bytes, héllo!, the first is 104
3 2 2 age=36
-1 7
36 true 4
3 elements, seen through two handles
7 18
22
0 0 0
```

## Numbers

| Type | What | Range |
|---|---|---|
| `i8` `i16` `i32` `i64` `i128` | signed integers of that many bits | `i8.min` to `i8.max`, and so on |
| `u8` `u16` `u32` `u64` `u128` | unsigned integers | 0 to `u8.max`, and so on |
| `int` | the everyday signed integer, and lengths, indices and counts, 64 bits | `int.min` to `int.max` |
| `float` | the everyday float, IEEE 754, 64 bits | `float.max`, `float.epsilon` |
| `f32` `f64` | IEEE 754 floats of 32 and 64 bits, for a layout that fixes the width | `f64.max`, `f64.epsilon` |

`int` is a distinct type, not a name for `i64`, and `float` one,
not a name for `f64`: `x as f64` converts, exactly. There is no everyday
unsigned type: bits, masks and hashes are a `u64`.
A length is an `int`: `xs.len()` is one, and `for i in 0..xs.len()`
makes `i` one, so indexing needs no conversion. An index below zero
is out of range, as one past the end is.

A number literal has no type of its own. It takes the one it is used
as, `let b: u16 = 65535`, and must fit:

```dx fails=code/03_fit.dx
fn main() {
    let level: u8 = 300
    println(f"{level}")
}
```

```text error
code/03_fit.dx:2:21: the constant 300 does not fit in u8, which holds 0 to 255; use u16, which holds it
1 error(s)
```

With nothing to say, a whole number is an `int` and one with a point
or an exponent a `float`. `0xff`, `0o755`, `0b1010` and `1_000_000`
are integers; `1.5`, `2.5e-3` are floats. Every number type has its
limits as constants: `u8.max`, `i64.min`, `float.epsilon`.

## bool and rune

A `bool` is `true` or `false`, and is not a number: `if n` is an error,
`if n != 0` is what is meant. `&&`, `||` and `!` work on it.

A `rune` is one Unicode character, `'é'`, held as its code point.
`r as u32` is the number and `n as rune` the way back. A rune literal
below 128, such as `'a'`, is also a `u8` where a byte is wanted, which
is how a byte of a string is compared to a character.

## Text

| Type | What |
|---|---|
| `string` | text: bytes, UTF-8 by convention. `s.len()` counts bytes, `s[i]` is a `u8`; a `let mut` one grows: `s += t`, `push_byte`, `push_rune` |
| `bytes` | immutable bytes that are not text. `strings.to_bytes(s)` and `strings.from_bytes(b)` cross over without copying |

A string literal is `"..."` with escapes such as `\n`, `\t`, `\"`,
`\u{1F600}`; `r"..."` is raw, with no escapes, and may span lines;
`f"..."` interpolates. Chapter 8 has more on strings.

## Unit and never

`()` is the type with one value, also written `()`: what a function
that returns nothing returns, and what `Result[(), E]` succeeds with.
`never` is the type of an expression that does not finish: `return`,
`break`, `continue`, `panic(...)`. It fits anywhere, which is why
`x or return` type-checks.

## Arrays, slices and tuples

- `[3]int` is an array: three `int`s in place, the length part of the
  type. `[1, 2, 3]` is a literal of one, and `[4]u8{}` four zeros.
- `[]int` is a slice: a borrowed view of consecutive elements of an
  array or a list. `grid[1..3]` is the elements 1 and 2. A slice can be
  a parameter or a local, never a struct field (chapter 7).
- `(string, int)` is a tuple. `pair.0` and `pair.1` are its elements,
  and `let (k, v) = pair` takes it apart.

## Structs and enums

A `struct` groups named fields and an `enum` is one of several
variants, each of which may carry fields. They are the types you
declare most, and chapter 6 is about them.

## Option and Result

There is no null. A value that may be missing is an `Option[T]`,
`Some(x)` or `None`, and an operation that can fail returns a
`Result[T, E]`, `Ok(x)` or `Err(e)`. Neither can be used as the value
inside without saying what happens otherwise: `maybe or -1` is the
shortest way. Chapter 6 shows the others.

## Collections

From the prelude, which every file sees without an import:

| Type | What |
|---|---|
| `List[T]` | a growable array |
| `Map[K, V]` | a hash table, walked in no fixed order |
| `OrderedMap[K, V]` | a map walked in key order |
| `Set[T]` | a hash set |
| `Deque[T]` | a double-ended queue |
| `Heap[T]` | a priority queue |

`List[int]` is a list of `int`s: `[int][]` an empty one,
`List.filled(4, 0)` four zeros. Square brackets hold type arguments,
and they are inferred where they can be.
Chapter 8 is about collections.

## Handles

A value has one owner. When it needs several, it lives behind a
counted handle (chapter 10):

- `ref T`, a handle to a value that does not change;
- `ref mut T`, one to a value that may change through any handle;
- `weak T` and `weak mut T`, which do not keep the value alive;
- `chan T`, a channel between tasks (chapter 11).

`shared.copy()` above copies the handle, not the list.

## Functions

`fn(int) -> int` is the type of a function value: a named function, as
`inc`, or a closure, `fn(x) => x * 3`. Functions are passed like any
value.

## Interfaces

An `interface` is a set of methods, and a type that has them satisfies
it. It is also a type, whose values may be of any type that satisfies
it (chapter 9).

## Named types

`type Celsius = float` makes a new type stored as a `float`. It has the
arithmetic of a `float` and none of its methods, and it does not mix
with one: `t as float` converts, and `x as Celsius` goes back. A literal
needs no conversion, which is why `let t: Celsius = 21.5` is written
plainly. A distinct type is how a port number stays out of a byte
count.

## Default values

`T()` is the default value of a type that has one: zero for numbers,
`false`, an empty string or collection, `None` for an `Option`, and for
an array, tuple or struct the defaults of what it holds. `[4]u8{}` is
the array form. Enums other than `Option`, handles, channels,
functions and a type with a `drop` have none, nor has an array, a
tuple or a struct that holds one, and asking for one is an error: the
drop would run on a value nobody made. An `Option` of one is `None`,
and a list of them is empty.

## Copies and moves

The numbers, `bool`, `rune` and structs or tuples made only of them are
plain values: assigning one copies it. Everything else, a string, a
list, a handle, a struct that holds one, has one owner and moves when
it is assigned or given away; `.copy()` makes a second one. Chapter 7
is about this.

The full table, with sizes and which types compare, order and hash, is
SPEC §11.1 and §11.6.

Next: [operators and conversions](04-operators-and-conversions.md).
