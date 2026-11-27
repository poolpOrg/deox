// The constants of a numeric type: T.max and T.min of every integer
// type, the largest and the most negative finite value of a float
// type, and its epsilon. Each is a literal of the type.
type Port = u16

let top: u32 = u32.max
let table: [3]i16 = [i16.min, 0, i16.max]

fn clamp_add(a: u8, b: u8) -> u8 {
    if a > u8.max - b {
        return u8.max
    }
    return a + b
}

fn main() {
    print(f"{u8.min} {u8.max} {i8.min} {i8.max}")
    print(f"{u16.max} {i16.min} {u32.max} {i32.min} {i32.max}")
    print(f"{u64.max} {i64.min} {i64.max}")
    print(f"{int.min} {int.max} {uint.max} {size.max} {offset.min}")
    print(f"{u128.max} {i128.min} {i128.max}")
    print(f"{Port.max} {Port.min} {top} {table[0]} {table[2]}")
    print(f"{clamp_add(200, 100)} {clamp_add(1, 2)}")
    print(f"{f64.max} {f64.min} {f64.epsilon}")
    print(f"{f32.max == f32(3.4028235e38)} {f32.min == -f32.max} {f64(f32.epsilon) == 1.1920928955078125e-7}")
    print(f"{1.0 + f64.epsilon > 1.0} {1.0 + f64.epsilon / 2.0 > 1.0} {f64.max * 2.0 > f64.max}")
    // A float literal that an f32 does not hold exactly is rounded to one.
    let tenth: f32 = 0.1
    print(f"{tenth == f32(0.1)} {f64(tenth) > 0.1}")
    mut lowest = int.max
    for x in [5, -3, 9] {
        if x < lowest {
            lowest = x
        }
    }
    print(f"{lowest} {u64.wrapping_add(u64.max, 1)} {i32.checked_add(i32.max, 1) == None}")
}
