// An `if` expression that picks one of two borrowed lists as a call
// argument frees the picked list at the call, and its owner frees it
// again.
enum Node {
    Text(string)
    If(then: List[Node], otherwise: List[Node])
}
fn count(nodes: List[Node]) -> size {
    mut n: size = 0
    for node in nodes {
        match node {
            Text(_)             => { n += 1 }
            If(then, otherwise) => { n += count(if then.len() > 0 { then } else { otherwise }) }
        }
    }
    return n
}
fn main() {
    mut then = List[Node]()
    then.push(Node.Text("yes"))
    mut tree = List[Node]()
    tree.push(Node.If(then: then, otherwise: List[Node]()))
    print(f"{count(tree)}")
    print(f"{count(tree)}")
}
