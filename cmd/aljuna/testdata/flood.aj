// What keys chosen to collide cost a Map, next to keys that were not
// chosen. For each workload a line: its name, and how many times the
// time of the plain workload of its kind it took, rounded up.
//
// The JSON files are written by the test: plain.json has 20 000
// ordinary keys, hostile.json and hostile2.json as many keys whose
// FNV-1a hashes share their low sixteen bits. The integer workloads
// are the progressions a hash that keeps the structure of its input
// sends to one run of slots.

import "json"
import "os"
import "time"

fn parse(name: string) -> int {
    let text = os.read_file(name) or panic(f"cannot read {name}")
    var best = 0
    for round in 0..3 {
        let t0 = time.now()
        match json.parse(text) {
            Ok(v)  => { if v.len() != 20000 { panic(f"{name}: {v.len()} keys") } }
            Err(e) => panic(e.message())
        }
        let took = time.since(t0).nanos()
        if round == 0 || took < best { best = took }
    }
    return best
}

fn fill(n: int, shift: int, step: int) -> int {
    var best = 0
    for round in 0..3 {
        let t0 = time.now()
        var m = Map[int, int]()
        for i in 0..n { m.insert((i * step) << shift, i) }
        var sum = 0
        for i in 0..n { sum += m.get((i * step) << shift) or 0 }
        if m.len() != size(n) || sum != n * (n - 1) / 2 { panic("the map lost keys") }
        let took = time.since(t0).nanos()
        if round == 0 || took < best { best = took }
    }
    return best
}

fn times(cost: int, base: int) -> int {
    return (cost + base - 1) / (if base > 0 { base } else { 1 })
}

fn main() {
    let plain = parse("plain.json")
    print(f"keys colliding under the old hash: {times(parse("hostile.json"), plain)}")
    print(f"keys colliding under FNV-1a: {times(parse("hostile2.json"), plain)}")
    let n = 60000
    let base = fill(n, 0, 1)
    for shift in [8, 16, 24, 32, 40] {
        print(f"multiples of 2^{shift}: {times(fill(n, shift, 1), base)}")
    }
    print(f"multiples of 0x10001: {times(fill(n, 0, 65537), base)}")
    print(f"multiples of 2^32 + 1: {times(fill(n, 0, 4294967297), base)}")
}
