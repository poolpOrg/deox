# 10. Handles: ref, ref mut and weak

One owner per value covers most programs. It does not cover a tree
whose nodes are shared, a graph, or a child that points back at its
parent. For those there are counted handles.

- `ref x` moves `x` into a counted box and gives a `ref T`: a handle to
  an object that will not change. Copying the handle is cheap and makes
  one more owner. The object is freed when the last handle goes.
- `ref mut x` gives a `ref mut T`: the same, for an object that can be
  changed through any of its handles.
- `weak h` gives a handle that does not keep the object alive.
  `w.upgrade()` returns an `Option`: the object if it is still there,
  `None` once it is gone.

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

// A tree of folders: a parent owns its children and a child points back.
// The way down is ref mut, the way back is weak, so nothing keeps itself alive.
struct Folder {
    name: string
    parent: Option[weak mut Folder]
    children: List[ref mut Folder]
}

fn add_child(parent: ref mut Folder, name: string) -> ref mut Folder {
    let child = ref mut Folder{ name: name, parent: Some(weak parent), children: [] }
    parent.children.push(child.copy())
    return child
}

fn path(f: ref mut Folder) -> string {
    let up = match f.parent {
        Some(w) => w.upgrade()
        None    => None
    }
    return match up {
        Some(p) => f"{path(p)}/{f.name}"
        None    => f.name
    }
}

fn main() {
    let two = ref Expr.Num(value: 2)
    let sum = ref Expr.Add(left: two.copy(), right: ref Num(value: 3))
    let product = ref Expr.Mul(left: sum, right: two)  // two is shared by both nodes
    println(f"(2 + 3) * 2 = {eval(product)}")

    let root = ref mut Folder{ name: "root", parent: None, children: [] }
    let src = add_child(root, "src")
    let std = add_child(src, "std")
    std.name = "lib"  // assignment through a ref mut
    println(path(std))
    println(f"{root.children.len()} child, {src.children.len()} grandchild")

    let back = weak std
    println(if let Some(_) = back.upgrade() { "still there" } else { "gone" })
}
```

```text output=code/10_handles.dx
(2 + 3) * 2 = 10
root/src/lib
1 child, 1 grandchild
still there
```

## Reading the example

`Expr` is recursive, and it could hold its children by value,
`Add(left: Expr, right: Expr)`: the compiler keeps a recursive field
in a counted cell of its own (SPEC §11.7). It holds them behind a
handle here because a node is an object that several parents share:
`two` is one node used by two, and `two.copy()` copies the handle, not
the node. `match e` on a `ref Expr` looks through the handle.

`Folder` is the classic parent and child shape. The way down is strong
and the way up is weak. If both were strong the two objects would keep
each other alive. For `ref mut` the runtime does find and free such
cycles, but a weak back-pointer says what you mean and costs nothing.

`std.name = "lib"` assigns through a `ref mut`. Two handles to the same
object can both do this, so the exclusivity the compiler proves for
plain values is checked while the program runs: changing an object
through one handle while a borrow taken through another is still alive
panics. A `let` of a value read through a handle is a copy from the
start (`let name = h.name`) and is never in the way; the bindings of a
`match` and a `for` loop through a handle are borrows, to keep short.

## When to reach for one

Start without. A struct that owns its fields, passed by borrow or
`mut`, needs no handle and has no count to maintain.

Use `ref` when several places must hold the same immutable thing: a
configuration, a parsed tree, a large table shared between tasks.

Use `ref mut` when a thing is changed from several places in one task:
nodes of a graph, an environment shared by closures, a cache entry on
two lists at once.

Use `weak` for the pointer that goes against ownership: to the parent,
to the previous node, to an observer.

Between tasks, prefer a channel (next chapter). A `ref` to shareable
data may cross tasks; mutable state shared between tasks goes in a
`sync.Mutex`, which is itself a handle.

Next: [tasks, channels, select and context](11-tasks.md).
