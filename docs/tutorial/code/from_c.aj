// The snippets of docs/from-c.md, in one program that compiles.
import "ffi"
import "os"
link "m"

extern "c" fn sqrt(x: f64) -> f64
extern "c" fn puts(s: *ffi.c_char) -> ffi.c_int

let max_users: size = 64

struct Point {
    x: i32
    y: i32
}

@c struct Timeval {
    sec: ffi.c_long
    usec: ffi.c_suseconds_t
}

enum Op {
    Halt
    Add
    Jump
}

enum Token {
    Number(value: int)
    Word(text: string)
    End
}

type Port = u16

fn add(a: int, b: int) -> int { return a + b }

fn swap(a: inout int, b: inout int) {
    let t = a
    a = b
    b = t
}

fn sum(xs: []int) -> int {
    var total = 0
    for i in 0..xs.len() { total += xs[i] }
    return total
}

fn checksum(data: string) -> u8 {
    var c: u8 = 0
    for i in 0..data.len() { c = u8.wrapping_add(c, data[i]) }
    return c
}

fn find(xs: []int, want: int) -> Option[size] {
    for i in 0..xs.len() {
        if xs[i] == want { return Some(i) }
    }
    return None
}

fn apply(f: fn(int) -> int, x: int) -> int { return f(x) }

fn describe(t: Token) -> string {
    return match t {
        Number(value) => f"number {value}"
        Word(text)    => f"word {text}"
        End           => "end"
    }
}

fn main() -> Result[(), Error] {
    let x: int = 5
    var y = 7
    let big: u64 = 1 << 40
    let c: u8 = 'A'
    let ratio = f64(x) / 2.0
    let low = u8.truncate(big + 300)
    let port: Port = 8080

    var grid: [4]int = [4]int{}
    grid[0] = x
    let primes = [2, 3, 5, 7]
    swap(&grid[0], &y)
    let total = sum(primes) + sum(grid[1..3])
    let where_ = find(primes, 5) or 0

    var p = Point{ x: 1, y: 2 }
    p.x += 1
    let q = p.copy()
    let code = u8(Op.Jump)
    let op = Op.from_ordinal(code) or Op.Halt

    var names = List[string]()
    names.push("ada")
    let name = "grace"
    var buf = strbuf()
    buf.push(name)
    buf.push_byte('!')
    let shout = buf.into_string()
    let line = f"{name}: {x:5} 0x{big:x} {ratio:.2f}"

    let f = os.create("/tmp/aljuna-from-c.txt")?
    defer discard os.remove("/tmp/aljuna-from-c.txt")
    f.write(line)?
    f.close()

    let twice = apply(fn(v) => v * 2, x)
    let mask = (x & 0x0f) | (1 << 4) ^ ~0
    print(f"{add(x, y)} {low} {c} {port} {total} {where_} {q.x} {int(op)} {names.len()} {shout} {twice} {mask} {checksum(line)} {max_users}")
    print(describe(Token.Word(text: "hi")))

    unsafe {
        let msg = ffi.to_cstring("from C's puts")
        discard puts(msg.ptr())
        var tv = Timeval{ sec: 0, usec: 0 }
        let ptr = &tv
        print(f"{sqrt(2.0):.3f} {ptr != nil}")
    }
    return Ok(())
}

fn sum_all(xs: ..int) -> int {
    var s = 0
    for x in xs { s += x }
    return s
}
