// Ordinals of a payload-free enum: to an integer, back, and the count.
enum Op {
    Halt
    Add
    Sub
    Jump
}

enum Wide {
    A
    B
}

fn name(op: Op) -> string {
    return match op {
        Halt => "halt"
        Add  => "add"
        Sub  => "sub"
        Jump => "jump"
    }
}

fn decode(b: u8) -> Option[Op] {
    return Op.from_ordinal(b)
}

fn main() {
    let n = int(Op.Add)
    let b = u8(Op.Jump)
    let op = Op.Sub
    let s: size = size(op)
    print(f"{n} {b} {s} {i8(Wide.B)} {u128(op)}")
    print(f"count {Op.count()} {Wide.count()}")
    for i in 0..Op.count() {
        let o = Op.from_ordinal(i) or Op.Halt
        print(f"{i} {name(o)} {int(o)}")
    }
    mut table = [4]int{}
    table[size(Op.Sub)] = 7
    print(f"{table[2]}")
    let neg = -1
    let big: u64 = 0xFFFF_FFFF_0000_0001
    let w: i128 = 3
    let small: i8 = -128
    let hits = [
        Op.from_ordinal(neg),
        Op.from_ordinal(4),
        Op.from_ordinal(big),
        Op.from_ordinal(w),
        Op.from_ordinal(small),
        Op.from_ordinal(0),
        decode(1),
        decode(200),
    ]
    for h in hits {
        match h {
            Some(o) => print(name(o))
            None    => print("none")
        }
    }
    if let Some(o) = Op.from_ordinal(u8(Op.Jump)) { print(f"round trip {name(o)}") }
}
