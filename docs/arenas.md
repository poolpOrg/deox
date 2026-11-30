# Arenas: a design sketch

Status: built, whose four steps are in (below, "How
it would be built"), with `@arena enum` and a rule for functions that
the building called for. It is written to find out whether a region
allocator can be added to deoxlang safely, with nothing for its users
to annotate, and what it would cost the checker.

Issue: [#7](https://github.com/poolpOrg/deox/issues/7).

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
    first: Option[borrow Node]       // the first child
    next: Option[borrow Node]        // the next sibling
}

fn leaves(n: borrow Node) -> int {
    let mut k = n.first or return 1
    let mut total = 0
    loop {
        total += leaves(k)
        k = k.next or return total
    }
}

fn main() {
    with a = arena.new() {
        let y = a.make(Node{ name: "y", first: None, next: None })
        let x = a.make(Node{ name: "x", first: None, next: Some(y) })
        let root = a.make(Node{ name: "root", first: Some(x), next: None })
        print(f"{leaves(root)}")         // 2
    }                                    // released: one call, no counts
}
```

The sketch first wrote the children as `kids: List[borrow Node]`; a
`List` holds no borrow as built (below, "A list of borrows"), so they
are a first child and a next sibling.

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
  `List` and `Map`: `Option[borrow Node]`, `List[borrow Node]`. As
  built, only `Option` may hold one.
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
    mut parent: Option[borrow Node]
    mut visits: int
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
        answers.push(handle(a, req)?)  // builds in a, returns an owned answer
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

   *Since.* `arena.with_capacity(n)` takes a first chunk of at least
   `n` bytes at once, and a reset starts the sizes again from it. A
   `-g` build compiles the runtime with `DX_DEBUG`, which fills what a
   reset or a release gives back with `0xdb`.
2. **Owned fields, and the drop list.** Test: strings and lists in
   nodes are freed at release, under the leak checker; a type with a
   destructor refused.

   *Done.* An `@arena` type may hold anything without a destructor: a
   `string`, a `List[int]`, a `Map`, a `ref T` of such a type. `make`
   puts a value whose type has anything to drop on the arena's drop
   list, an entry of three words bumped in the arena itself, and a type
   with nothing to drop costs nothing; `reset` and the release run the
   list, the newest first, before the chunks are kept or freed. A type
   that declares `fn drop`, a file, a connection or a child process,
   directly or anywhere in what the field holds, is refused with the
   fix, and so are an interface and a closure, which may hold one
   without their type saying so. What a node owns is read through its
   borrow as a borrow: `let s = n.name` borrows, and passing it `own`
   is refused. `TestArenaOwnedFields`, std/arena's
   `owned_fields_are_read_and_dropped`, and cmd/deox's valgrind case
   `arena`, which builds rings of nodes owning strings, lists and boxes
   over three resets and wants nothing lost, hold it. Without the drop
   list, LeakSanitizer finds 1.1 MiB lost in the same program.
3. **`mut` fields.** Test: a graph with cycles and parent links; an
   owned `mut` field refused; borrowing into a `mut` field refused.

   *Done.* `mut name: T` declares a field of an `@arena` struct that is
   assigned through any borrow of the value, `kid.parent = Some(root)`
   and `n.visits += 1`, when `T` is a borrow, an `Option` of one or a
   plain value; anywhere else `mut` on a field is refused. Reading the
   field copies it: it is no place, so `&n.visits`, a `mut` method on
   it and an assignment to a part of it (`n.at.x = 1`) are refused,
   each with the fix (copy, change, assign back). An owned `mut` field
   is refused, as is storing a borrow of another arena in one; a field
   without `mut` says to declare it. The backends compile the
   assignment as a store through the pointer; a field read through a
   borrow is copied before it is passed, so a callee that replaces the
   field does not change what it was given. `TestArenaMutFields` and
   std/arena's `mut_fields_make_cycles`, a ring with parent links on
   both backends, hold it.
4. **Something real moved onto it,** such as `examples/lisp`'s or
   `examples/md`'s tree, measured against counted boxes: allocations,
   time, peak memory, and the cycle collector's work, which should be
   zero.

   A first measure is `bench/binarytrees/arena`, the benchmark's
   program over arenas, one reset a tree: 173 ms and 20 MiB, against
   395 ms and 66 MiB for counted boxes and 701 ms and 34 MiB for C's
   malloc (bench/RESULTS.md).

   *Done,* with `examples/lisp.dx`. `examples/md` has no tree, a flat
   list of blocks, so the Lisp it is; and its tree is an enum, so this
   step first settled the open question of enums (below). The Lisp now
   lives in an arena whole, one for each program it runs: the code as
   it is read (`@arena enum Value`, lists as pairs), the values it
   computes, and the environments, `@arena struct Env` whose bindings
   are a `mut` list head that `define` replaces. A lambda stored in the
   environment it closes over is the cycle that made the old version a
   job for the collector; here it is two pointers. Errors are a value,
   `Fail(msg)`, which every step hands up, since a `Result` holds no
   borrow.

   `bench/lisp` measures it: `arena/` is the example, and `deox/` the
   same interpreter, line for line, over counted boxes (`ref Value`
   pairs, `ref mut Env`), which needs a `.copy()` at every step down a
   list. On `(fib 25)` and the sum of the squares of a list of 2500:

   | | allocations | time | peak RSS | cycle collections |
   |---|---:|---:|---:|---:|
   | counted boxes | 3,544,344 | 218 ms | 78 MiB | 15, over 2,097,103 candidates |
   | arenas | 63, 25 of them chunks | 90 ms | 176 MiB | none |

   The arena version is 2.4 times as fast and asks the allocator for
   memory 63 times; but nothing it makes is given back before the
   program ends, intermediate numbers and argument lists included, so
   it peaks at 176 MiB where the boxes, freed as they go, peak at 78.
   An arena fits what dies together; an evaluator's temporaries do not,
   and an interpreter that runs long would make them in an arena of
   their own, reset between top-level forms, and copy out what a
   `define` keeps. bench/RESULTS.md has the run.

   What the port called for, besides enums, is a rule for functions.
   An evaluator's helpers take the arena and nodes made in it, and
   build with both: `define(a, env, name, v)` makes a binding holding
   `v` and stores it in `env`. Checked as `make` checked in step 1,
   `v` and `env` are parameters, not borrows of `a`, and that was
   refused. Now what a function is given of arenas, an `Arena` and
   borrows of what arenas made, is taken to be one arena: inside, they
   may be stored in one another and any of them returned (the elided
   source of `-> borrow T` or `-> Option[borrow T]` is the `Arena`
   parameter if there is one), and each call is checked to give values
   of one arena, `link(x_of_a, z_of_b)` refused where it is written.
   A closure's own parameters are not part of it, since a call through
   a function value is not checked, and a function with two or more
   such parameters cannot be one. `TestArenaOneArena` holds it, with
   the escapes this opened and closed: a result that views an arena
   made in the function, through `or` or an `if`, is refused.

## Open questions

- **Strings and lists in the arena itself.** As step 2 built it,
  a node's `string` lives on the general heap. Allocating it in the arena
  too (`a.string(...)`, `a.list[T]()`) would mean containers with an
  allocator, which the standard library does not have. Worth it only
  if measurements say the general heap is still where the time goes:
  in `bench/lisp` it is not, 38 of the 63 allocations are the
  general heap's.
- **Enums.** *Settled:* `@arena enum Expr { Num(int), Add(borrow Expr,
  borrow Expr) }` is in, with no rule that a struct does not have. A
  variant is built only in `make`, `a.make(Add(l, r))`, where a bare
  name is the variant of the `@arena enum` the call is wanted as, or
  of the one `@arena enum` of the package that has it; its payloads
  follow the rules of an `@arena` struct's fields. `match`, `if let`
  and `while let` read it through its borrow, and the bindings are
  borrows of the arena, as its fields are (`MatchArena`, which both
  backends compile as a read through the pointer). `TestArenaEnums`
  and std/arena's `an_arena_enum_is_a_syntax_tree` hold it.
- **A list of borrows.** The first example above was written with
  `kids: List[borrow Node]`; a `List` still holds no borrow, only
  `Option` does. A tree with any number of children is written as
  pairs, a first child and a next sibling, as the example now is and
  as the Lisp's lists are.
- **Generic code over arena types.** `fn walk[T: arena](n: borrow T)`
  needs an `arena` bound so that `make` can be written generically.
  Whether anything beyond `make` needs one is unclear.
- **Debuggers and profiles.** The memory profiler counts by allocation
  site. An arena is one site that makes many values; it should report
  per `make` call site instead.
