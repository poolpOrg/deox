// Indexing is always checked, except where the source alone proves the
// index within the collection: a constant, a mask, the variable of a
// range loop whose bound is a constant or the length of a collection
// that cannot change. Everything else keeps its check: the last loop
// here walks a list its body shortens, and traps.
fn sum_fixed(a: [16]u32) -> u32 {
    mut t: u32 = 0
    for i in 0..size(16) { t += a[i] }
    for i in 0..=size(15) { t += a[i] }
    for i in 4..size(8) { t += a[i] * 2 }
    return t + a[0] + a[15]
}

fn masked(a: [16]u32, k: size) -> u32 { return a[k & 15] + a[k % 16] + a[(k * 7) & 3] }

fn sum_slice(xs: []u32) -> u32 {
    mut t: u32 = 0
    for i in 0..xs.len() { t += xs[i] }
    return t
}

fn sum_list(xs: List[u32]) -> u32 {
    mut t: u32 = 0
    for i in 0..xs.len() { t += xs[i] }
    return t
}

fn count(s: string, c: u8) -> int {
    mut n = 0
    for i in 0..s.len() {
        if s[i] == c { n += 1 }
    }
    return n
}

fn signed(a: [8]int) -> int {
    mut t = 0
    for i in 0..8 { t += a[size(i)] }
    return t
}

fn fill(a: inout [16]u32) {
    for i in 0..size(16) { a[i] = u32(i) * 3 }
}

fn main() {
    mut a = [16]u32{}
    fill(&a)
    mut list = List[u32]()
    for i in 0..size(16) { list.push(a[i]) }
    let fixed = list.copy()
    let eight = [1, 2, 3, 4, 5, 6, 7, 8]
    print(f"{sum_fixed(a)} {masked(a, 21)} {sum_slice(a)} {sum_slice(a[4..9])} {sum_list(fixed)} {count("a,b,,c", ',')} {signed(eight)}")
    // The bound is read once and the body shortens the list: checked.
    mut t: u32 = 0
    for i in 0..list.len() {
        t += list[i]
        if i == 3 { list.truncate(6) }
    }
    print(f"not reached {t}")
}
