// Leaf functions run without a stack check, in the margin their caller
// was checked for. A recursion that goes through a chain of them, each
// with a frame of its own, still ends in the stack overflow panic and
// not in a fault: the chain is entered at every depth, the deepest
// included.
struct Block {
    w: [16]u64
}

@inline fn rotr(x: u64, n: u64) -> u64 { return (x >> n) | (x << (64 - n)) }

fn mix(a: u64, b: u64) -> u64 { return rotr(u64.wrapping_add(a, b), 7) ^ b }

fn round(b: Block, k: u64) -> Block {
    mut out = b
    for i in 0..size(16) {
        out.w[i] = mix(b.w[i], u64.wrapping_add(k, u64(i)))
    }
    return out
}

fn fold(b: Block) -> u64 {
    mut acc: u64 = 0
    for i in 0..size(16) { acc = mix(acc, b.w[i]) }
    return acc
}

fn chain(seed: u64) -> u64 {
    mut b = Block{ w: [16]u64{} }
    for i in 0..size(16) { b.w[i] = u64.wrapping_mul(seed, u64(i) + 1) }
    let r1 = round(b, 1)
    let r2 = round(r1, 2)
    return fold(round(r2, 3))
}

@cold fn rare(n: int) -> int { return n * 2 }

fn deep(n: int, acc: u64) -> u64 {
    // A frame of some size, then the leaves, then one level deeper.
    mut pad = [32]u64{}
    pad[size(n % 32)] = acc
    let h = chain(acc + u64(n))
    return deep(n + 1, h ^ pad[size(n % 32)]) + 1
}

fn on_a_task(done: own chan u64) { done <- deep(0, 1) }

fn main() {
    print(f"{chain(1)} {mix(1, 2)} {rotr(1, 1)} {rare(21)}")
    // On a task's stack, the smallest there is.
    let done = chan u64(1)
    spawn on_a_task(done.copy())
    print(f"{<-done or 0}")
}
