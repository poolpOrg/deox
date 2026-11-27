// Every task can reach a package-level value: a let must be shareable,
// as what a spawned task captures must be, and a mut trivially
// copyable.
import "sync"

struct M {
    n: int
    name: string
}

interface Named {
    fn label() -> string
}

fn (m: M) label() -> string { return m.name.copy() }

struct Holder {
    h: ref mut M
}

let limit = 10
let name = "a string is shared"
let table: [4]u8 = [1, 2, 3, 4]
let words: List[string] = List()
let frozen: ref M = ref M{ n: 1, name: "read by all".copy() }
let guarded: sync.Mutex[M] = sync.mutex(M{ n: 1, name: "locked".copy() })
let jobs: chan int = chan int(4)
mut count = 0

let g: ref mut M = ref mut M{ n: 1, name: "one task's".copy() }      // ERROR "package-level value g has type ref mut M, which is not shareable"
let held: Holder = Holder{ h: ref mut M{ n: 2, name: "x".copy() } }  // ERROR "package-level value held has type Holder, which is not shareable"
let boxed: (int, weak mut M) = (1, weak g)                                // ERROR "package-level value boxed has type (int, weak mut M), which is not shareable"
let iface: Named = M{ n: 3, name: "x".copy() }                       // ERROR "package-level value iface has type Named, which is not shareable"
mut names: List[string] = List()                                     // ERROR "package-level mut names has type List[string], which is not trivially copyable"
mut later: List[string]                                              // ERROR "package-level mut later has type List[string], which is not trivially copyable"

fn main() {
    count += limit
    print(f"{name} {table[0]} {words.len()} {frozen.n} {count}")
}
