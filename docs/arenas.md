# Arenas: a design sketch

Status: a sketch, not a decision, whose first step is in (below, "How
it would be built"). It is written to find out whether a region
allocator can be added to deoxlang safely, with nothing for its users
to annotate, and what it would cost the checker.

## Why

Every value that outlives a scope lives in a counted box (SPEC §2.3).
That is right for most programs, but it costs the most where
programs allocate the most: a syntax tree, a graph, the working state
of one request. Each node is then:

- a box with a header and a count, allocated on its own and freed on its own;
- a count that moves wherever a node is shared, as in a parent and a
  list of uses;
- a candidate for the cycle collector as soon as a node can reach its
  own type (§2.4), which a tree with parent links, or any graph, can.

All of the nodes die together, when the parse or the request ends. A
region allocator fits that shape: allocation is a pointer bump, there
is no count, and the whole region is released at once. In C an arena is
the classic way to get a use after free. The question is whether
deoxlang's rules make one safe.

## The idea

A value made in an arena is a **borrow of the arena**. Nothing else
about it is new. SPEC §2.2 already forbids a borrow:

- to be stored in a struct, a global or a collection outside;
- to be sent on a channel;
- to be captured by an escaping closure or a spawned task;
- to outlive the scope that made it.

§2.9 lets a function return a borrow derived from a borrowed
parameter, so a function that takes the arena can build in it and hand
the result back. And a place cannot be moved, or changed through
`mut`, while a borrow derived from it lives. Together, these rules
are what an arena needs: nothing made in it can be reached after it is
released, because nothing made in it can leave the scope where the
arena lives. This is checked as borrows are checked today, without
lifetimes.

```
import "arena"

@arena struct Node {
    name: string
    kids: List[borrow Node]
}

fn leaves(n: borrow Node) -> int {
    if n.kids.len() == 0 { return 1 }
    let mut total = 0
    for k in n.kids { total += leaves(k) }
    return total
}

fn main() {
    with a = arena.new() {
        let x = a.make(Node{ name: "x", kids: [] })
        let y = a.make(Node{ name: "y", kids: [] })
        let root = a.make(Node{ name: "root", kids: [x, y] })
        print(f"{leaves(root)}")         // 2
    }                                    // released: one call, no counts
}
```

`make` is an ordinary method of the arena: it takes the arena by
borrow and returns a borrow of it, the elided case of §2.9. The
`with` block is not what makes this safe; the borrow rules are, and a
`let a = arena.new()` is just as safe. `with` is the idiom because it
shows where the arena's lifetime ends, and forbids moving the arena
out of the block (SYNTAX.md §10).

## The one new thing: a struct that holds borrows

§2.9 says "no struct ever holds a borrow", and the arena is only worth
having if one can: a node that cannot point at another node gives a
list of scalars, not a tree. So this sketch makes one exception:

- A type marked `@arena` may have fields of type `borrow T`, where `T`
  is itself an `@arena` type. They may also appear inside `Option`,
  `List` and `Map`: `Option[borrow Node]`, `List[borrow Node]`.
- A value of an `@arena` type exists only in an arena. Its literal may
  appear only as the argument of `make`; anywhere else, it is an error
  that says so.
- Every `borrow` a literal stores must derive from the same arena that
  `make` is called on. The checker already records which places a
  borrow derives from (§2.9). Here it compares them: a node of `a`
  holding a node of `b` is refused, as is a node holding a borrow of
  a local.

That gives each `@arena` value one implicit region: the arena that
made it. It is never written, and a type has no lifetime parameters.
This is the difference from Rust's `Node<'a>`: one region per value,
always the arena's, is all this design can express, and all an arena
needs.

What a `borrow Node` costs at run time is a pointer. `List[borrow Node]`
is a list of pointers, trivially copyable.

## What may live in an arena

- **Trivially copyable fields** (scalars, plain structs) and `borrow`
  fields: nothing to drop.
- **Owned fields without a destructor** (`string`, `List[int]`, a
  `ref T`): they keep their own storage on the ordinary heap. The
  arena keeps a drop list of what it made that has anything to drop,
  and runs it at release, in reverse order. A type with nothing to
  drop does not appear in the list and costs nothing.
- **Types with a destructor** (`fn drop`) are refused. A file or a lock
  in an arena would be closed when the arena is released, not when it
  is no longer used, and that is easy to miss. Making it an error
  costs little: such a value can still be an ordinary owner beside the
  arena.

An arena is not shareable (§6.3): it is used by one task, so the bump
needs no atomics. Its borrows cannot be captured by a spawn in any case.

## Changing what was made

Everything reached through a shared borrow is read-only, so a node is
fixed once made. That is enough to build trees and DAGs bottom-up,
which covers most syntax trees. A graph with cycles, or a tree with
parent links, needs to set a field after the node exists.

The proposal: in an `@arena` type, a field declared `mut` may be
assigned through a shared borrow, under two conditions:

- the field is a `borrow` or trivially copyable;
- an assignment replaces the whole field, and nothing borrows into it:
  reading the field copies it.

This is safe here, and only here. Replacing a `borrow` field cannot
leave a dangling pointer, because what it pointed at stays in the
arena until release. Replacing a scalar destroys nothing. An owned
field (a `string`) is refused: replacing it would drop the old string
while a borrow of it might still live. And an arena belongs to one
task, so two assignments cannot race.

```
@arena struct Node {
    name: string
    let mut parent: Option[borrow Node]
    let mut visits: int
}

let root = a.make(Node{ name: "root", parent: None, visits: 0 })
let kid = a.make(Node{ name: "kid", parent: None, visits: 0 })
kid.parent = Some(root)                // a cycle, and no collector involved
root.visits += 1
```

This is Rust's `Cell`, without a wrapper type: the restriction is the
one that makes `Cell` sound, stated on the field.

## Reuse

`a.reset()` releases everything and keeps the chunks for reuse: one
arena serves a loop of requests. It takes the arena by `mut`, so the
exclusivity rule (§2.9) refuses it while any borrow made from the arena
lives. That is exactly the rule a reset needs, and it is already in the
checker.

```
with a = arena.new() {
    for req in requests {
        handle(a, req)?                // builds in a, returns an owned answer
        a.reset()                      // nothing from the last round is live
    }
}
```

A function that builds in the arena and returns something owned, such
as a string, an int or a `List[string]`, hands back a value with no tie
to the arena. Only results whose type holds a `borrow` stay inside.

## The runtime

- `std/arena`: `new()`, `with_capacity(n)`, `make`, `reset`, and a
  destructor that releases.
- Chunks of 64 KiB, doubling up to a cap, from the allocator a build
  has (`dx_host_alloc` in a freestanding build). A value larger than
  half a chunk gets a chunk of its own.
- A drop list: pairs of a pointer and a drop function, appended by
  `make` only for types that need it.
- No checks at run time: the checker has proven that nothing is used
  after release. A `-g` build fills released chunks with a pattern, so
  that a bug in the checker shows up as garbage and not as stale data
  that still looks plausible.

Panics unwind through the `with` block and drop the arena, which
releases it (§2.8).

## Alternatives not taken

- **Handles into a pool** (an index, maybe with a generation): this is
  safe with no language change and works today as a library. But every
  access is a bounds check and a generation check, a handle can outlive
  its pool (it is caught at run time, not at compile time), and a
  handle from one pool can be used in another. It stays a good library
  for what must outlive a scope.
- **Lifetime parameters** (Rust, Cyclone's regions): they express more,
  such as two regions in one type, or a region chosen by the caller.
  This is the vocabulary §2.2 was written to avoid.
- **An allocator for everything inside a block** (Odin's context
  allocator, Zig's allocator parameter, made implicit): it is easy to
  use and unsafe. A function called from the block may store what it
  allocates in a global or a cache, and that value would dangle once
  the block is released. The checker cannot see into every callee to
  prevent it.

## How it would be built

Each step stands alone, with its own test:

1. **The runtime, `std/arena`, and `@arena` types with `borrow`
   fields.** Test: a tree built bottom-up, read through its borrows,
   and released; an escape through a return, a field, a channel, a
   spawn or a global refused, with messages that say it is an arena's
   value; a node of one arena in another refused; `reset` refused
   while a borrow lives.

   This was two steps, and the first alone was hollow: a struct of
   plain values lives inline, wherever it is, so an arena of them saves
   no allocation, and a borrow of a value with nothing in it to point
   at protects nothing. The arena pays for itself only once a value
   can point to another, so the two were built as one.

   *Done.* `borrow T`, for an `@arena` struct `T`, is a type: a pointer
   at run time (`types.Ptr` marked `Arena`, which both backends
   compile as they compile a raw pointer, field reads included), and to
   the checker a view of the arena, as a slice is a view of what it
   slices. Everything the checker does with views it does with these
   (SPEC §2.2): a variable that holds one is a borrow local of the
   arena, a function returns one only from a parameter
   (`-> borrow Node`), and none is kept in a struct, an enum, a
   collection, a channel, a package-level value or a closure that
   outlives its scope. `Option[borrow T]` is a view too, since a tree's
   links are optional, and `Some(n)` views what `n` views. An `@arena`
   struct holds plain values, `borrow T` and `Option[borrow T]` of
   `@arena` structs; its literal is written only in `a.make(...)`, for
   a variable `a`, which checks that every borrow in it is of `a`. The
   runtime is a bump allocator in the freestanding core
   (`dx_arena_*`), so every target has it: chunks of 64 KiB doubling to
   16 MiB, a value larger than half a chunk in a chunk of its own,
   memory zeroed, the bump inline where `make` is called. A reset
   keeps every chunk and the rounds after it take them back, so an
   arena that serves a loop asks for memory in its first round only.
   `Option[borrow T]` is a pointer that is null for `None`, as an
   `Option[ref T]` is. `TestArenas` (the checker) and std/arena's tests,
   under wasmtime too, hold it. Not in it: `with_capacity`, the `-g`
   poisoning of released chunks, and the `examples/` measurement.
2. **Owned fields, and the drop list.** Test: strings and lists in
   nodes are freed at release, under the leak checker; a type with a
   destructor refused.
3. **`mut` fields.** Test: a graph with cycles and parent links; an
   owned `mut` field refused; borrowing into a `mut` field refused.
4. **Something real moved onto it,** such as `examples/lisp`'s or
   `examples/md`'s tree, measured against counted boxes: allocations,
   time, peak memory, and the cycle collector's work, which should be
   zero.

   A first measure is `bench/binarytrees/arena`, the benchmark's
   program over arenas, one reset a tree: 173 ms and 20 MiB, against
   395 ms and 66 MiB for counted boxes and 701 ms and 34 MiB for C's
   malloc (bench/RESULTS.md).

## Open questions

- **Strings and lists in the arena itself.** In step 3 a node's
  `string` still lives on the general heap. Allocating it in the arena
  too (`a.string(...)`, `a.list[T]()`) would mean containers with an
  allocator, which the standard library does not have. Worth it only
  if step 5's measurements say the general heap is still where the
  time goes.
- **Enums.** `@arena enum Expr { Num(int), Add(borrow Expr, borrow Expr) }`
  is the natural way to write a syntax tree. It should follow from
  step 2 without new rules; this needs checking.
- **Generic code over arena types.** `fn walk[T: arena](n: borrow T)`
  needs an `arena` bound so that `make` can be written generically.
  Whether anything beyond `make` needs one is unclear.
- **Debuggers and profiles.** The memory profiler counts by allocation
  site. An arena is one site that makes many values; it should report
  per `make` call site instead.
