// Allocation and release: the binary-trees benchmark. Every node is a
// counted box; a tree is freed when its last handle goes, with no
// collector involved since nothing here forms a cycle.
import "os"
import "strings"

struct Node {
    l: Option[ref Node]
    r: Option[ref Node]
}

fn make(d: int) -> ref Node {
    if d == 0 { return ref Node{ l: None, r: None } }
    return ref Node{ l: Some(make(d - 1)), r: Some(make(d - 1)) }
}

fn check(t: ref Node) -> int {
    var n = 1
    if let Some(l) = t.l { n += check(l) }
    if let Some(r) = t.r { n += check(r) }
    return n
}

fn main() {
    let args = os.args()
    let n = strings.parse_int(args.get(1) or "18") or 18
    let min_depth = 4
    let max_depth = if n > min_depth + 2 { n } else { min_depth + 2 }
    let stretch = make(max_depth + 1)
    print(f"stretch tree of depth {max_depth + 1}\t check: {check(stretch)}")
    let long_lived = make(max_depth)
    var d = min_depth
    while d <= max_depth {
        let iterations = 1 << (max_depth - d + min_depth)
        var sum = 0
        for _ in 0..iterations {
            let t = make(d)
            sum += check(t)
        }
        print(f"{iterations}\t trees of depth {d}\t check: {sum}")
        d += 2
    }
    print(f"long lived tree of depth {max_depth}\t check: {check(long_lived)}")
}
