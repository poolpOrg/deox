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
    let child = ref mut Folder{ name: name.copy(), parent: Some(weak parent), children: List() }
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
        None    => f.name.copy()
    }
}

fn main() {
    let two = ref Expr.Num(value: 2)
    let sum = ref Expr.Add(left: two.copy(), right: ref Expr.Num(value: 3))
    let product = ref Expr.Mul(left: sum, right: two)  // two is shared by both nodes
    print(f"(2 + 3) * 2 = {eval(product)}")

    let root = ref mut Folder{ name: "root", parent: None, children: List() }
    let src = add_child(root, "src")
    let std = add_child(src, "std")
    std.name = "lib"  // assignment through a ref mut
    print(path(std))
    print(f"{root.children.len()} child, {src.children.len()} grandchild")

    let back = weak std
    print(if let Some(_) = back.upgrade() { "still there" } else { "gone" })
}
