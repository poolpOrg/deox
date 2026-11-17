// A large growable array of flags with checked indexing: the sieve.
import "os"
import "strings"

fn main() {
    let args = os.args()
    let n = strings.parse_int(args.get(1) or "50000000") or 50000000
    let limit = size(n)
    var composite = List[bool]()
    for _ in 0..=limit { composite.push(false) }
    var count = 0
    var i: size = 2
    while i <= limit {
        if !composite[i] {
            count += 1
            var j = i * i
            while j <= limit {
                composite[j] = true
                j += i
            }
        }
        i += 1
    }
    print(f"primes up to {n}: {count}")
}
