// Small things on which the two backends gave different answers: ~ on
// an integer narrower than C's int, a slice with an inclusive upper
// bound, a width on a bool or a rune in an f-string, and a 128-bit
// integer handed to generic code.
fn wide(n: u64) -> u128 { return u128(n) << 64 | u128(n) }

fn first[T: copyable](xs: List[T]) -> Option[T] {
    return match xs.get(0) {
        Some(x) => Some(x.copy())
        None    => None
    }
}

fn main() {
    let a: u8 = 5
    let b: u16 = 5
    let c: i8 = 5
    print(f"{~a} {~b} {~c} {~a >> 1} {u32(~a) + 1}")
    let arr = [1, 2, 3, 4, 5]
    var list = List[int]()
    for x in arr { list.push(x * 10) }
    let text = "hello"
    let view = arr[1..]
    print(f"{arr[1..=2].len()} {arr[..=0].len()} {list[2..=4].len()} {text[1..=3]} {view[0..=1].len()}")
    print(f"{true:6}|{false:-6}|{'x':3}|{'y':-3}|")
    var m = Map[u128, i128]()
    let k = wide(7)
    m[k] = 0 - i128(wide(3))
    m[k + 1] = 5
    let v = m.get(k) or 0
    print(f"{m.len()} {v} {m.contains(k)} {m.contains(u128(7))} {m[k + 1]}")
    var ws = List[u128]()
    ws.push(wide(1))
    ws.push(wide(2))
    let w = first(ws) or 0
    let top: Option[u128] = ws.pop()
    print(f"{w} {top or 0} {ws.len()}")
}
