// rnd: std/rand behind a command line, for the test that swaps the
// operating system's random source for ones that misbehave. It prints
// what must hold whatever the source: the lengths asked for, two draws
// that differ, a megabyte in which every byte value turns up, and a
// bounded number that is in range.
import "rand"

fn main() {
    let a = rand.bytes(32)
    let b = rand.bytes(32)
    let big = rand.bytes(1 << 20)
    var seen = [256]bool{}
    for i in 0..big.len() { seen[size(big[i])] = true }
    var values = 0
    for i in 0..size(256) { if seen[i] { values += 1 } }
    var salt = [16]u8{}
    rand.fill(&salt)
    print(f"{a.len()} {b.len()} {big.len()} {a != b} {values} {rand.below(10) < 10} {rand.hex(8).len()} {salt.len()}")
}
