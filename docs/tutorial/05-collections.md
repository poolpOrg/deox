# 5. Collections, strings and slices

```aj file=code/05_collections.aj
import "strings"

fn sum(xs: []int) -> int {
    var total = 0
    for x in xs { total += x }
    return total
}

fn main() {
    // A fixed array has its length in its type; a slice borrows part of one.
    let primes: [5]int = [2, 3, 5, 7, 11]
    print(f"{sum(primes[1..4])} {sum(primes)} {primes.len()}")

    // A List grows.
    var names = List[string]()
    for n in ["grace", "ada", "edsger"] { names.push(n.copy()) }
    names.sort(fn(a, b) { return a < b })
    print(strings.join(names, ", "))
    let lengths = names.map(fn(n) => n.len())
    print(f"{lengths[0]} {lengths.get(7) or 0} {names.contains("ada")}")

    // A Map is indexed by key; m[k] is a place once the key is there.
    var count = Map[string, int]()
    for w in strings.fields("the cat and the hat and the bat") {
        if count.contains(w) { count[w] += 1 } else { count[w] = 1 }
    }
    var words = count.keys()
    words.sort(fn(a, b) { return a < b })
    for w in words { print(f"{w}: {count[w]}") }
    print(f"{count.get("dog") or 0} dogs")

    var seen = Set[int]()
    for x in [3, 1, 3, 2, 1] { discard seen.insert(x) }
    print(f"{seen.len()} distinct")

    // A string is bytes. Indexing gives a u8, slicing a substring.
    let s = "naïve café"
    print(f"{s.len()} bytes, {strings.rune_count(s)} runes, starts with {s[0..2]}")
    if s[0] == 'n' { print("s[0] is the byte 'n'") }
    var upper = strbuf()
    for r in strings.runes(s) { upper.push_rune(strings.rune_upper(r)) }
    print(upper.into_string())

    // Iterator adapters are lazy; collect makes a List.
    let squares: List[int] = collect(map(filter(range(1, 10), fn(x) => x % 2 == 1), fn(x) => x * x))
    print(f"{squares.len()} odd squares, the last is {squares.last() or 0}")
}
```

```text output=code/05_collections.aj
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
prelude too; `aljuna doc prelude` lists them.

`sort` takes the comparison as a closure. `fn(a, b) { return a < b }`
is the long form and `fn(n) => n.len()` the short one, for a body that
is one expression. Parameter types are inferred from what the closure
is passed to.

The loop `for n in [...] { names.push(n.copy()) }` copies each string
because `push` takes its argument by `own` and `n` is a borrow. The
compiler says so if you forget.

## Strings are bytes

A `string` is immutable UTF-8 text, and its length and indices count
bytes. `s[0]` is a `u8`, and `s[0..2]` a substring. A rune literal
below 128, such as `'n'`, is a `u8` where one is wanted, so comparing a
byte to a character needs no conversion.

Decoding into runes (code points) is explicit: `strings.runes(s)`
iterates them and `strings.rune_count(s)` counts them.

Text is assembled in a `strbuf`: `push`, `push_byte`, `push_rune`, then
`into_string()`, which consumes the buffer. `+` concatenates two
strings, and an f-string is often clearer than either.

## Iterators

`range`, `map`, `filter`, `take`, `enumerate` and `zip` are lazy
adapters over anything with a `next` method; `collect` makes a `List`,
and `fold`, `count`, `any` and `all` consume one. A plain `for` loop is
just as good and often reads better.

Next: [generics and interfaces](06-generics-and-interfaces.md).
