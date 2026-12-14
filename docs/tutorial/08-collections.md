# 8. Collections, strings and slices

```dx file=code/08_collections.dx
import "strings"

fn sum(xs: []int) -> int {
    let mut total = 0
    for x in xs { total += x }
    return total
}

fn main() {
    // A fixed array has its length in its type; a slice borrows part of one.
    let primes: [5]int = [2, 3, 5, 7, 11]
    println(f"{sum(primes[1..4])} {sum(primes)} {primes.len()}")

    // A List grows.
    let mut names = [string][]
    for n in ["grace", "ada", "edsger"] { names.push(n) }
    names.sort(fn(a, b) { return a < b })
    println(strings.join(names, ", "))
    let lengths = names.map(fn(n) => n.len())
    println(f"{lengths[0]} {lengths.get(7) or 0} {names.contains("ada")}")

    // A Map is indexed by key; m[k] is a place once the key is there.
    let mut count = [string, int]{}
    for w in strings.fields("the cat and the hat and the bat") {
        if count.contains(w) { count[w] += 1 } else { count[w] = 1 }
    }
    let mut words = count.keys()
    words.sort(fn(a, b) { return a < b })
    for w in words { println(f"{w}: {count[w]}") }
    println(f"{count.get("dog") or 0} dogs")

    let mut seen = [int]{}
    for x in [3, 1, 3, 2, 1] { discard seen.insert(x) }
    println(f"{seen.len()} distinct")

    // A string is bytes. Indexing gives a u8, slicing a substring.
    let s = "naïve café"
    println(f"{s.len()} bytes, {strings.rune_count(s)} runes, starts with {s[0..2]}")
    if s[0] == 'n' { println("s[0] is the byte 'n'") }
    let mut upper = ""
    for r in strings.runes(s) { upper.push_rune(strings.rune_upper(r)) }
    println(upper)

    // Iterator adapters are lazy; collect makes a List.
    let squares: List[int] = collect(map(filter(range(1, 10), fn(x) => x % 2 == 1), fn(x) => x * x))
    println(f"{squares.len()} odd squares, the last is {squares.last() or 0}")
}
```

```text output=code/08_collections.dx
15 28 5
ada, edsger, grace
3 0 true
and: 2
bat: 1
cat: 1
hat: 1
the: 3
0 dogs
3 distinct
12 bytes, 10 runes, starts with na
s[0] is the byte 'n'
NAÏVE CAFÉ
5 odd squares, the last is 81
```

## Arrays and slices

`[5]int` is an array: five integers, stored in place, with the length
in the type. `[]int` is a slice: a borrowed view of consecutive
elements of an array or a list. `primes[1..4]` is a slice of three
elements, and an array or a `List` passed where a `[]int` parameter is
wanted is borrowed whole, as `sum(primes)` shows.

A slice is a borrow, so it follows the rules of the last chapter: it
can be a parameter or a local, never a struct field.

Indexing is checked: an index out of range panics, and never reads past
the end.

## List, Map, Set

These come from the prelude, which every file sees without an import.
`List[T]` grows with `push` and shrinks with `pop`; `xs[i]` panics when
`i` is out of range and `xs.get(i)` returns an `Option` instead.

`Map[K, V]` is a hash table. `m[k] = v` inserts or replaces. Once a key
is there, `m[k]` is a place like a variable: `count[w] += 1`. Reading a
key that is absent with `m[k]` panics; `m.get(k)` returns an `Option`.
A map is walked in no fixed order, which is why the example sorts the
keys before printing. `OrderedMap`, `Deque` and `Heap` are in the
prelude too; `deox doc prelude` lists them.

`sort` takes the comparison as a closure. `fn(a, b) { return a < b }`
is the long form and `fn(n) => n.len()` the short one, for a body that
is one expression. Parameter types are inferred from what the closure
is passed to.

The loop `for n in [...] { names.push(n) }` gives the list a copy of
each string: `push` keeps its argument, and a value is copied where it
is taken. Nobody writes the copy, and for a string it costs a count.

## Taking out and putting back

```dx file=code/08_places.dx
struct Worker {
    name: string
    job: Option[string]
    log: List[string]
}

fn zero(part: mut []int) {
    for i in 0..part.len() { part[i] = 0 }
}

fn main() {
    let mut w = Worker{ name: "ada", job: Some("compile"), log: List[string].with_capacity(8) }

    // A field cannot be moved out of its struct; it is exchanged.
    let old = replace(&w.name, "grace")
    let job = w.job.take()
    w.log.push(f"{old} left {job or "nothing"} to {w.name}")
    println(f"{w.log[0]}; job is none: {w.job == None}")

    let mut a = "left"
    let mut b = "right"
    swap(&a, &b)
    println(f"{a} {b}")

    // A view to write through: part of a list, passed with &.
    let mut xs = List.filled(6, 7)
    zero(&xs[1..4])
    let mut text = string.with_capacity(16)
    for x in xs { text.push(f"{x}") }
    println(text)
}
```

```text output=code/08_places.dx
ada left compile to grace; job is none: true
right left
700077
```

A struct owns its fields, and a field cannot be moved out and leave a
hole. It is exchanged: `replace(&w.name, "grace")` puts a new value in
and hands back the old one, `swap(&a, &b)` exchanges two places, and an
`Option` field gives up what it holds with `take()`, which leaves
`None` behind. `w.job == None` asks only which variant it is, whatever
the `Option` holds.

`&xs[1..4]` is a view of three elements that the callee may write
through: `zero` takes a `mut []int` and never sees the list.

`List[string].with_capacity(8)` is an empty list with room for eight
pushes, and `string.with_capacity(16)` an empty string with room for
sixteen bytes: nothing is allocated again until they are used up.

## Strings are bytes

A `string` is immutable UTF-8 text, and its length and indices count
bytes. `s[0]` is a `u8`, and `s[0..2]` a substring. A rune literal
below 128, such as `'n'`, is a `u8` where one is wanted, so comparing a
byte to a character needs no conversion.

Decoding into runes (code points) is explicit: `strings.runes(s)`
iterates them and `strings.rune_count(s)` counts them.

Text is assembled by pushing to a `let mut` string: `s += t`, which is
`s.push(t)`, `push_byte` and `push_rune`. The string grows in place
while it is the only one that holds its bytes, and is copied on its
first push otherwise. `+` makes a new string of two, and an f-string
is often clearer than either.

## Iterators

`range`, `map`, `filter`, `take`, `enumerate` and `zip` are lazy
adapters over anything with a `next` method; `collect` makes a `List`,
and `fold`, `count`, `any` and `all` consume one. A plain `for` loop is
just as good and often reads better. In a `for` loop, `enumerate` also
walks a list, a slice or an array where it lies, each element with its
index: `for (i, x) in enumerate(xs)`.

Next: [generics and interfaces](09-generics-and-interfaces.md).
