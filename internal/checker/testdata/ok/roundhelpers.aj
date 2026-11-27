// A loop of rounds written with one-expression helpers, as a hash is
// written before anyone tunes it. The helpers are leaves, so they
// carry no stack check; the C compiler inlines them; and the loop is
// weighed for unrolling as if they were written out, so the plain form
// costs what the hand-inlined one does.
fn add(a: u32, b: u32) -> u32 { return u32.wrapping_add(a, b) }

fn rotr(x: u32, n: u32) -> u32 { return (x >> n) | (x << (32 - n)) }

fn ch(e: u32, f: u32, g: u32) -> u32 { return (e & f) ^ ((~e) & g) }

fn maj(a: u32, b: u32, c: u32) -> u32 { return (a & b) ^ (a & c) ^ (b & c) }

fn rounds(state: inout [8]u32, w: [64]u32) {
    mut a = state[0]
    mut b = state[1]
    mut c = state[2]
    mut d = state[3]
    mut e = state[4]
    mut f = state[5]
    mut g = state[6]
    mut h = state[7]
    for i in 0..size(64) {
        let s1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25)
        let t1 = add(add(add(h, s1), ch(e, f, g)), w[i])
        let s0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22)
        let t2 = add(s0, maj(a, b, c))
        h = g
        g = f
        f = e
        e = add(d, t1)
        d = c
        c = b
        b = a
        a = add(t1, t2)
    }
    state[0] = add(state[0], a)
    state[1] = add(state[1], b)
    state[2] = add(state[2], c)
    state[3] = add(state[3], d)
    state[4] = add(state[4], e)
    state[5] = add(state[5], f)
    state[6] = add(state[6], g)
    state[7] = add(state[7], h)
}

fn main() {
    mut state = [8]u32{ 1, 2, 3, 4, 5, 6, 7, 8 }
    mut w = [64]u32{}
    for i in 0..size(64) { w[i] = u32.wrapping_mul(u32(i), 2654435761) }
    for _ in 0..3 { rounds(&state, w) }
    print(f"{state[0]:08x} {state[3]:08x} {state[7]:08x}")
}
