// Reference cycles are collected; weak handles observe death.
import "runtime"

struct Node {
    value: int
    next: Option[ref mut Node]
    prev: Option[weak mut Node]
}

fn ring(n: int) -> ref mut Node {
    let head = ref mut Node{ value: 0, next: None, prev: None }
    var tail = head.copy()
    for i in 1..n {
        let node = ref mut Node{ value: i, next: None, prev: Some(weak tail) }
        tail.next = Some(node.copy())
        tail = node
    }
    tail.next = Some(head.copy())
    return head
}

fn main() {
    for i in 0..1000 {
        let a = ref mut Node{ value: i, next: None, prev: None }
        let b = ref mut Node{ value: i + 1, next: None, prev: None }
        a.next = Some(b.copy())
        b.next = Some(a.copy())
        b.prev = Some(weak a)
    }
    runtime.collect_cycles()
    print(f"{runtime.live_boxes()}")

    let r = ring(50)
    var sum = 0
    var cur = r.copy()
    for _ in 0..50 {
        sum += cur.value
        let next = match cur.next {
            Some(n) => n.copy()
            None    => panic("broken ring")
        }
        cur = next
    }
    print(f"{sum} {runtime.live_boxes()}")

    let a = ref mut Node{ value: 7, next: None, prev: None }
    let w = weak a
    match w.upgrade() {
        Some(n) => print(f"{n.value}")
        None    => print("gone")
    }
    var w2: Option[weak mut Node] = None
    {
        let a2 = ref mut Node{ value: 9, next: None, prev: None }
        w2 = Some(weak a2)
    }
    match w2 {
        Some(wk) => match wk.upgrade() {
            Some(_) => print("alive")
            None    => print("gone")
        }
        None     => print("none")
    }
    print(f"{runtime.live_boxes()}")
}
