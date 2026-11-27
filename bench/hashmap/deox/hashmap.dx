// Hash maps with integer and with string keys: insert, hit, miss.
import "os"
import "strings"

fn main() {
    let args = os.args()
    let n = strings.parse_int(args.get(1) or "2000000") or 2000000
    mut ints = Map[int, int]()
    for i in 0..n { ints.insert(i, i * 2) }
    mut sum = 0
    for i in 0..n { sum += ints.get(i) or 0 }
    mut misses = 0
    for i in n..(2 * n) { if !ints.contains(i) { misses += 1 } }
    print(f"ints: {ints.len()} sum {sum} misses {misses}")

    let m = n / 8
    mut strs = Map[string, int]()
    for i in 0..m { strs.insert(f"key-{i}", i) }
    mut hits = 0
    for i in 0..m { hits += strs.get(f"key-{i}") or 0 }
    print(f"strings: {strs.len()} hits {hits}")
}
