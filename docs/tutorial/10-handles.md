# 10. Handles: ref and shared

One owner per value covers most programs. It does not cover a tree
whose nodes are shared, a graph, or a child that points back at its
parent. For those there are counted handles.

- `ref x` moves `x` into a counted box and gives a `ref T`: a handle to
  an object that will not change. Copying the handle is cheap and makes
  one more owner. The object is freed when the last handle goes.
- `shared x` gives a `shared T`: the same, for an object that can be
  changed through any of its handles. A `shared T` stays in the task
  that made it.

Fields and methods are reached through a handle directly, with no
dereference to write.

```dx file=code/10_handles.dx
// An expression tree: each node is shared, never changed. That is a ref.
enum Expr {
    Num(value: int)
    Add(left: ref Expr, right: ref Expr)
    Mul(left: ref Expr, right: ref Expr)
}

fn eval(e: ref Expr) -> int {
    return match e {
        Num(value)       => value
        Add(left, right) => eval(left) + eval(right)
        Mul(left, right) => eval(left) * eval(right)
    }
}

// A tree of folders: a parent holds its children and a child points back.
// Both ways are shared handles, so a folder and its parent keep each
// other alive: the cycle collector frees them once nothing else does.
struct Folder {
    name: string
    parent: Option[shared Folder]
    children: List[shared Folder]
}

fn add_child(parent: shared Folder, name: string) -> shared Folder {
    let child = shared Folder{ name: name, parent: Some(parent), children: [] }
    parent.children.push(child)
    return child
}

fn path(f: shared Folder) -> string {
    return match f.parent {
        Some(p) => f"{path(p)}/{f.name}"
        None    => f.name
    }
}

fn main() {
    let two = ref Expr.Num(value: 2)
    let sum = ref Expr.Add(left: two.copy(), right: ref Num(value: 3))
    let product = ref Expr.Mul(left: sum, right: two)  // two is shared by both nodes
    println(f"(2 + 3) * 2 = {eval(product)}")

    let root = shared Folder{ name: "root", parent: None, children: [] }
    let src = add_child(root, "src")
    let std = add_child(src, "std")
    std.name = "lib"  // assignment through a shared handle
    println(path(std))
    println(f"{root.children.len()} child, {src.children.len()} grandchild")
}
```

```text output=code/10_handles.dx
(2 + 3) * 2 = 10
root/src/lib
1 child, 1 grandchild
```

## Reading the example

`Expr` is recursive, and it could hold its children by value,
`Add(left: Expr, right: Expr)`: the compiler keeps a recursive field
in a counted cell of its own (SPEC §11.7). It holds them behind a
handle here because a node is an object that several parents share:
`two` is one node used by two, and `two.copy()` copies the handle, not
the node. `match e` on a `ref Expr` looks through the handle.

`Folder` is the classic parent and child shape. The way down and the
way up are both `shared` handles, so a folder and its parent keep each
other alive: they form a cycle. The runtime's cycle collector frees it
once nothing outside holds it: when enough candidates have gathered,
when the program calls `runtime.collect_cycles()`, or when the task
ends. So an object in such a cycle is dropped then, not when its last
outside handle goes. For folders that is fine. When the object's
`drop` lets go of something at a time that matters, a file or a lock,
break the cycle by hand (set the back link to `None`) or call
`runtime.collect_cycles()` where it must be let go.

`std.name = "lib"` assigns through a `shared` handle. Two handles to
the same object can both do this, so the exclusivity the compiler
proves for plain values is checked while the program runs: changing an
object through one handle while a borrow taken through another is
still alive panics. A `let` of a value read through a handle is a copy
from the start (`let name = h.name`) and is never in the way; the
bindings of a `match` and a `for` loop through a handle are borrows, to
keep short.

## When to reach for one

Start without. A struct that owns its fields, passed by borrow or
`mut`, needs no handle and has no count to maintain.

Use `ref` when several places must hold the same immutable thing: a
configuration, a parsed tree, a large table shared between tasks.

Use `shared` when a thing is changed from several places in one task:
nodes of a graph, an environment shared by closures, a cache entry on
two lists at once; and for the pointer that goes against ownership, to
the parent or to the previous node, which the collector frees with its
cycle.

Between tasks, prefer a channel (next chapter). A `ref` to shareable
data may cross tasks; mutable state shared between tasks goes in a
`sync.Mutex`, which is itself a handle.

Next: [tasks, channels, select and context](11-tasks.md).
