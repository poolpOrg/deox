import "math"
import "xxhash"

// Package-level `let` numbers, bools and runes are constants of the
// program: each use below must compile to the value itself.

let prime_wide: u64 = 0x9E3779B185EBCA87
let prime_narrow: u32 = 2654435761
let lowest: i64 = -9223372036854775807 - 1
let small: i8 = -7
let limit: size = 1 << 20
let derived: size = limit * 2 + 3
let on: bool = true
let off: bool = !on
let letter: rune = 'é'
let byte_a: u8 = 'a'
let half: f64 = 0.5
let third: f32 = -0.25
let halt: u8 = 3

// Not constants: a `mut`, and a `let` whose value is computed.
mut counter: int = 40
let computed: int = twice(21)

fn twice(x: int) -> int {
    return x * 2
}

fn mix(x: u64) -> u64 {
    return u64.wrapping_mul(x ^ (x >> 29), prime_wide)
}

fn mix32(x: u32) -> u32 {
    return u32.wrapping_mul(x, prime_narrow)
}

fn name(op: u8) -> string {
    return match op {
        halt => "halt"
        _    => "other"
    }
}

fn show[T: copyable](x: T) -> T {
    return x.copy()
}

fn main() {
    counter += 2
    print(f"{mix(1)} {mix32(3)} {lowest} {small} {limit} {derived}")
    print(f"{on} {off} {u32(letter)} {byte_a} {half} {f64(third)} {name(3)} {name(4)}")
    print(f"{counter} {computed} {show(limit)} {show(prime_wide) == prime_wide} {math.pi > 3.14}")
    print(f"{xxhash.sum64("abc", 0):016x} {xxhash.sum32("abc", 0):08x}")
}
