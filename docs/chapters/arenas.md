# Arenas

A chapter of the reference (docs/reference.md): what an arena is for,
its rules, and the errors it raises. Why it is built this way, and how,
is in its design sketch, docs/arenas.md.

## What it is for

An arena is memory taken in large chunks, handed out a value at a time,
and released all at once. Building a syntax tree, a graph or the
answer to one request out of many small values is then one allocation
per chunk and one release at the end, with no count kept on each value
and no collector looking at them.

The price is that what an arena made cannot outlive it, and the checker
proves that it does not. Most programs never need an arena: reach for
one when a profile shows the time going to allocating and freeing many
small linked values that live and die together.

## The rules

- **`std/arena`** gives `arena.new()`, `arena.with_capacity(n)`,
  `a.make(v)`, `a.reset()` and `a.used()`. The arena releases its memory
  when it is dropped.
- **A value made in an arena is a `borrow T` of it.** `a.make(v)`
  builds `v` there and returns a borrow, which the borrow rules keep
  inside the scope of `a` (SPEC §2.9): it cannot be stored outside the
  arena, sent, captured by a task, or returned, except from a function
  that was given the arena.
- **Only an `@arena` struct or enum lives in an arena, and only there.**
  Its literal is written as the argument of `make`. Its fields and
  payloads hold plain values, owned values with no destructor (a
  `string`, a `List[int]`), and `borrow T` or `Option[borrow T]` of
  `@arena` types made in the same arena. A type with a destructor, a
  file or a lock, is refused: the arena would close it when it is
  released, not when it is last used.
- **A field declared `mut` can be assigned through any borrow** of the
  value, if it holds a `borrow` or a plain value. That is how a tree
  gets its parent links and a graph its cycles.
- **`a.reset()` releases everything and keeps the memory** for the next
  round. It needs `a` as `mut`, so it is refused while anything made in
  `a` is still in use.
- **An arena belongs to one task.** It is not shareable, and what it
  made cannot cross a task.
- `with a = arena.new() { ... }` shows where the arena ends, and keeps
  it from being moved out of the block; `let` is just as safe.

## An example

An expression tree built and evaluated three times in one arena, reset
between rounds, and a parent link set after both nodes exist:

```dx file=code/arenas_tree.dx
import "arena"

@arena enum Expr {
    Num(int)
    Add(borrow Expr, borrow Expr)
    Mul(borrow Expr, borrow Expr)
}

fn eval(e: borrow Expr) -> int {
    match e {
        Num(n)    => return n
        Add(a, b) => return eval(a) + eval(b)
        Mul(a, b) => return eval(a) * eval(b)
    }
}

// Builds (1 + 2) * k in the arena it is given, and hands the tree back.
fn build(a: arena.Arena, k: int) -> borrow Expr {
    return a.make(Mul(a.make(Add(a.make(Num(1)), a.make(Num(2)))), a.make(Num(k))))
}

@arena struct Node {
    name: string
    mut parent: Option[borrow Node]
}

fn main() {
    with a = arena.new() {
        let root = a.make(Node{ name: "root", parent: None })
        let kid = a.make(Node{ name: "kid", parent: None })
        kid.parent = Some(root)
        match kid.parent {
            Some(p) => println(f"{kid.name}'s parent is {p.name}")
            None    => println("no parent")
        }
    }

    let mut a = arena.new()
    for k in 1..=3 {
        let total = eval(build(a, k))
        println(f"round {k}: {total}")
        a.reset()
    }
}
```

```text output=code/arenas_tree.dx
kid's parent is root
round 1: 3
round 2: 6
round 3: 9
```

`build` returns a `borrow Expr` because it is given the arena it builds
in. `eval` needs no arena at all: it only reads.

## Errors

A resource in an `@arena` struct:

```dx fails=code/arenas_resource.dx
import "arena"
import "os"

@arena struct Log {
    out: os.File
}

fn main() {
    with a = arena.new() {
        discard a
    }
}
```

```text error
code/arenas_resource.dx:5:10: field out of the @arena struct Log is os.File, which closes what it holds when it is dropped; the arena would drop it when it is released, not when it is last used. Keep the os.File as an ordinary owner beside the arena, and give the node what it needs to find it, such as an index; see docs/chapters/arenas.md
1 error(s)
```

A reset while something made in the arena is still in use:

```dx fails=code/arenas_reset.dx
import "arena"

@arena struct Cell {
    n: int
}

fn main() {
    let mut a = arena.new()
    let c = a.make(Cell{ n: 1 })
    a.reset()
    println(f"{c.n}")
}
```

```text error
code/arenas_reset.dx:10:5: cannot call reset on a while c borrows from it (declared at line 9); a is read-only until c goes out of scope
1 error(s)
```

An `@arena` value built outside an arena:

```dx fails=code/arenas_outside.dx
import "arena"

@arena struct Cell {
    n: int
}

fn main() {
    let c = Cell{ n: 1 }
    println(f"{c.n}")
}
```

```text error
code/arenas_outside.dx:8:17: Cell is an @arena struct, which an arena makes: write the literal in a.make(Cell{ ... }), for an arena a; see docs/chapters/arenas.md
1 error(s)
```
