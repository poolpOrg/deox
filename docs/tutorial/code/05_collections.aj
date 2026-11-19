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
