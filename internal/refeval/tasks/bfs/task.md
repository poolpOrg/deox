# The shortest path in a graph

Write one file, `bfs.dx`, a package with:

```
pub fn Graph.new() -> Graph
pub fn (g: mut Graph) connect(a: string, b: string)               // an edge both ways
pub fn (g: Graph) path(from: string, to: string) -> Option[List[string]]
```

`path` returns a shortest path from `from` to `to`, both included, by
breadth-first search; when several are shortest, the one that takes,
at each step, the neighbour connected first. A path from a node to
itself is that node alone, even one with no edges. None when there is
no path.
