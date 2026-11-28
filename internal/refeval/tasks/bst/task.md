# A binary search tree

Write one file, `bst.dx`, a package with a binary search tree of `int`
keys, without balancing:

```
pub fn Tree.new() -> Tree
pub fn (t: mut Tree) insert(k: int) -> bool    // false when k was already there
pub fn (t: Tree) contains(k: int) -> bool
pub fn (t: Tree) len() -> size
pub fn (t: Tree) height() -> size              // 0 for an empty tree, 1 for a single node
pub fn (t: Tree) in_order() -> List[int]       // the keys, ascending
pub fn (t: Tree) min() -> Option[int]
```
