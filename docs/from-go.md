# Coming from Go

<!-- snippets: tutorial/code/from_go.dx -->

Much will feel familiar: packages are directories, methods have
receivers, interfaces are satisfied by having the methods, tasks and
channels work as goroutines and channels do, and there is one formatter.
Every snippet in the right-hand column is a line of
[`tutorial/code/from_go.dx`](tutorial/code/from_go.dx), which the test
suite compiles.

| In Go | Here |
| --- | --- |
| `x := 1` | `let x = 1` |
| `count := 0`, reassigned later | `let mut count = 0` |
| `var name string = "ada"` | `let name: string = "ada"` |
| `func add(a, b int) int` | `fn add(a: int, b: int) -> int` |
| `func (p Point) Name() string` | `fn (p: Point) name() -> string` |
| `func (p *Point) Scale(k int)` | `fn (p: mut Point) scale(k: int)` |
| `func Area(...)` (capital exports) | `pub fn area(s: Shape) -> int` |
| `type Named interface { Name() string }` | `interface Named {` with `fn name() -> string` inside |
| an interface and a type switch, for a closed set | `enum Shape {` and `match s {` |
| `func First[T any](xs []T)` | `pub fn first[T: copyable](xs: []T) -> Option[T]` |
| `func Join(parts ...string) string`, `Join(xs...)` | `fn join(parts: ..string) -> string`, `join(..xs)` |
| a second function or an options struct for one option | `fn dial(addr: string, timeout: int = 30)` |
| `xs := []int{}` | `let mut xs = [int][]` |
| `xs = append(xs, 4)` | `xs.push(4)` |
| `m := map[string]int{}` | `let mut m = [string, int]{}` |
| `m["k"] = x` | `m["k"] = x` |
| `v, ok := m["k"]` | `let v = m.get("k") or 0` |
| `for i := 0; i < 10; i++ {` | `for i in 0..10 {` |
| `for _, n := range xs {` | `for n in xs {` |
| `for key, val := range m {` | `for (key, val) in m {` |
| `for count > 40 {` | `while count > 40 {` |
| `for {` | `loop {` |
| `(int, error)` | `Result[int, MathError]` |
| `q, err := divide(7, 2); if err != nil { return err }` | `let q = divide(7, 2)?` |
| `fmt.Errorf("reading the host name: %w", err)` | `.wrap("reading the host name")` |
| `r, err := divide(1, 0); if err != nil { r = -1 }` | `let r = divide(1, 0) or -1` |
| `_, _ = divide(1, 1)` | `discard divide(1, 1)` |
| a `*Point` that may be nil | `Option[Point]` and `if let Some(hit) = found {` |
| `fmt.Sprintf("%s has %d", name, count)` | `f"{name} has {count}"` |
| `int(b)` | `b as int` |
| `func(n int) int { return n * 2 }` | `fn(n) => n * 2` |
| `ch := make(chan int, 1)` | `let ch = chan int(1)` |
| `go worker(ch)` | `g.start(fn() { worker(tx) })`, with `let g = task.group()` and `let tx = ch` |
| `v, ok := <-ch` | `let got = <-ch or 0` |
| `case n := <-ch:` | `n = <-ch =>` |
| `defer fmt.Println("done")` | `onexit println("done")` |

Tests are `@test fn` functions in `_test.dx` files, run by `deox
test DIR`; `deox.mod` and `deox.sum` play the parts of `go.mod` and
`go.sum`, with the dependency's URL written in full.

## Three things that will surprise you

**There is no garbage collector, and assignment copies.** `b := a` on a
slice gives Go two names for one array. Here `let b = a` gives `b` a
value of its own: a string, a list or a map is copied where it is
taken, the copy costs a count, and the buffer is duplicated only when
one of the two is changed. Parameters borrow by default, so most calls
look the same as in Go; a function that changes its argument says
`mut` and the call says `&x`. A resource, a type with a destructor
such as a file, has one owner and moves; a function that takes one
says `own`. When something really has several owners, there are
counted handles, `ref` and `shared`. [Chapter 7](tutorial/07-ownership.md) is the compiler's
side of this.

**There is no nil.** A value that may be
absent is an `Option`, a call that may fail returns a `Result`, and the
compiler refuses code that ignores either. A receive from a channel is
an `Option` too: `None` is what Go's `ok == false` is. `?` replaces
`if err != nil { return err }`, and an unused error is a compile error,
not a lint.

**A task owns what it uses.** A spawned function or closure takes its
arguments and captures by move, and only types that are safe to share
may cross. Two tasks appending to one list is not a race detected at
run time; it does not compile. Share through a channel, or wrap the
value in a `sync.Mutex`.

Smaller differences: integer overflow panics instead of wrapping,
`int` and `i64` do not mix without a conversion, a string index gives
a `u8` as in Go but there is no `rune` loop without asking
(`strings.runes(s)`), and `match` must cover every case.
