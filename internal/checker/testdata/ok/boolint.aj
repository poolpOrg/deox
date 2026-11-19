// A bool converts to an integer type, false to 0 and true to 1
// (SPEC §4.4), so a comparison becomes a mask without a branch. The
// way back is a comparison, x != 0.
type Flag = bool

type Mask = u64

// mask is all ones when pick is true and zero when it is not.
fn mask(pick: bool) -> u64 { return u64.wrapping_sub(0, u64(pick)) }

// choose is a when pick is true and b when it is not, with no branch on
// pick.
fn choose(pick: bool, a: u64, b: u64) -> u64 {
    let m = mask(pick)
    return (a & m) | (b & ~m)
}

fn count(xs: []int, limit: int) -> size {
    var n: size = 0
    for x in xs { n += size(x > limit) }
    return n
}

fn main() {
    let yes = 3 > 2
    let no = !yes
    print(f"{u8(yes)} {u8(no)} {i8(yes)} {int(no)} {u128(yes)} {i128(yes)} {size(yes)}")
    print(f"{mask(yes):x} {mask(no):x} {choose(yes, 7, 9)} {choose(no, 7, 9)}")
    print(f"{count([1, 5, 9, 2, 8], 4)} {u16(Flag(yes))} {Mask(u64(yes)) == Mask(1)} {u32(true) + u32(false)}")
    print(f"{int(yes) != 0} {u8(1 > 2) != 0}")
}
