# Coming from Rust

<!-- snippets: tutorial/code/from_rust.dx -->

The model is the one you know: one owner per value, moves, shared and
exclusive borrows, `Option` and `Result`, enums with payloads, `match`
that must be exhaustive, monomorphised generics. What differs is how
much of it you write down. Every snippet in the right-hand column is a
line of [`tutorial/code/from_rust.dx`](tutorial/code/from_rust.dx),
which the test suite compiles.

| In Rust | Here |
| --- | --- |
| `let x = 5;` | `let x = 5` |
| `let mut count = 0;` | `let mut count = 0` |
| `let ratio: f64 = 0.5;` | `let ratio: float = 0.5` |
| `fn length(s: &str) -> usize` | `fn length(s: string) -> int` |
| `fn append(buf: &mut String, s: &str)` | `fn append(buf: mut string, s: string)` |
| `append(&mut buf, &s)` | `append(&buf, s)` |
| `fn consume(s: String) -> usize` | `fn consume(s: string) -> int` |
| `fn first<'a>(xs: &'a [String]) -> &'a str` | `fn first(xs: []string) -> string`: the body says the result is a part of xs |
| a builder or `Option<Duration>` for an argument most callers leave out | `fn dial(addr: string, timeout: int = 30)` |
| a macro, or `&[&str]`, for any number of arguments | `fn join(parts: ..string) -> string`, `join(a, b)`, `join(..list)` |
| `let t = s.clone();` | `let t = s` |
| `impl Point { fn norm2(&self) -> f64 }` | `fn (p: Point) norm2() -> float` |
| `fn scale(&mut self, k: f64)` | `fn (p: mut Point) scale(k: float)` |
| `fn into_tuple(self) -> (f64, f64)` | `fn (p: Point) into_tuple() -> (float, float)` |
| `enum Shape { Circle { r: f64 }, ... }` | `Circle(r: float)` |
| `Shape::Circle { r: 1.0 }` | `Shape.Circle(r: 1.0)` |
| `Shape::Circle { r } => ...` | `Circle(r)  => 3.14159 * r * r` |
| `trait Area { fn area(&self) -> f64; }` | `interface Area {` with `fn area() -> float` inside |
| `impl Area for Shape` | nothing: having `fn (s: Shape) area() -> float` is enough |
| `fn total<T: Area>(xs: &[T]) -> f64` | `fn total[T: Area](xs: []T) -> float` |
| `T: PartialOrd + Clone` | `pub fn largest[T: ordered + copyable](xs: []T) -> Option[T]` |
| `Result<i32, ParseError>` | `Result[int, ParseError]` |
| `let x = digits(a)?;` | `let x = digits(a)?` |
| `digits("42").unwrap_or(0)` | `let n = digits("42") or 0` |
| `let Ok(m) = digits("4x") else { return };` | `let m = digits("4x") or return` |
| `digits("7").expect("7 is a number")` | `let big = digits("7") or panic("7 is a number")` |
| `if let Some(i) = "a=b".find('=') {` | `if let Some(i) = strings.index("a=b", "=") {` |
| `let mut xs = Vec::new(); xs.push(1);` | `let mut xs = [int][]` |
| `xs.iter().map(\|v\| v * 2).collect()` | `let doubled = xs.map(fn(v) => v * 2)` |
| `for v in &xs {` | `for v in xs {` |
| `250u8.wrapping_add(10)` | `u8.wrapping_add(250, 10)` |
| `x as i32` (checked: `i32::try_from(x)`) | `x as i32`, which traps where Rust's wraps |
| `Rc::new(Point { .. })` / `Arc::new` | `let point = ref Point{ x: 0.0, y: 0.0 }` |
| `Rc::clone(&point)` | `let also = point.copy()` |
| `Rc<RefCell<Node>>` | `shared Node` |
| `Weak<RefCell<Node>>`, `Rc::downgrade(&root)` | `Option[shared Node]`, `Some(root)`: no weak handle; the cycle is collected |
| `child.borrow_mut().value += 1;` | `child.value += 1` |
| `thread::scope(\|scope\| { scope.spawn(\|\| ..); })` | `with scope = task.scope() {`, `scope.start(fn() {`, `scope.wait()` |

## Three things that will surprise you

**There are no lifetimes, because a borrow cannot escape.** A borrow
lasts until the end of the block it was made in, not until its last
use, and it can only be a parameter, a local or a result that is a
part of a parameter, which the function lends with nothing written
(the compiler reads it from the body).
A struct cannot hold one, and neither can a collection or a channel.
There is no `'a` to write and nothing to elide. The price is that a
type like `struct Parser<'a> { input: &'a str }` has no direct
translation: the struct owns its string, which is cheap because a
`string` is an immutable counted buffer and a substring shares it, or
it holds a `ref`.

**Borrowing is the default and it is unmarked.** `f(x)` borrows `x`.
A value, such as a string or a list, is copied where it is kept, for a
count; a resource, a type with a destructor, moves when the function
keeps it, which the compiler reads from its body. `&x` at a call site means
what `&mut x` means in Rust. There is no `Copy` or `Clone` to derive:
the compiler works out from a type's fields whether it is `copyable`,
`equatable`, `ordered`, `hashable` and `shareable` (that last one is
`Send`), and nobody writes a copy: `let t = s` is one. There are no traits to
implement for someone else's type and no `impl` blocks: an interface is
satisfied by having its methods.

**`shared` is `Rc<RefCell<T>>` in the language, and tasks are green.**
A `shared T` is a counted handle to a mutable object; fields are read
and assigned through it with no `borrow()` or `borrow_mut()`, and the
exclusivity check that `RefCell` makes is made by the runtime, which
panics on a change made while a borrow through another handle is alive.
Cycles of `shared` are collected, and there is no weak handle: a back
link is a `shared T`, and the cycle it closes is freed at the
collector's threshold, at `runtime.collect_cycles()` or when the task
ends, its drops running then. A `ref T` is immutable and may cross
tasks, with atomic counts only once it has. And concurrency has no
colour: `s.start` in a task scope, or `g.start` in a task group,
starts a stackful task, every blocking call parks the task, and there
is no `async`, no `await` and no executor to pick.

Smaller differences: integer overflow panics in every build, not only
in debug; `x[i]` on a string is a byte; `match x` on a variable borrows
its payloads and `match own x` moves them; there are no macros, and
`f"..."` is the formatting syntax.
