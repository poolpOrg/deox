// A literal inside a variant beside == or != is as untyped as one
// written bare: Some(65) compared with an Option[u8] is an Option[u8].

fn half(n: u16) -> Result[u16, string] {
    if n % 2 != 0 { return Err("odd") }
    return Ok(n / 2)
}

fn nested(n: u8) -> Option[Option[u8]] {
    if n == 0 { return None }
    return Some(Some(n))
}

fn main() {
    mut bytes = List[u8]()
    bytes.push(65)
    bytes.push(200)
    mut floats = List[f32]()
    floats.push(1.5)
    mut wide = List[i64]()
    wide.push(-3)

    print(f"{bytes.get(0) == Some(65)} {bytes.get(1) == Some(65)} {bytes.get(1) != Some(200)}")
    print(f"{Some(65) == bytes.get(0)} {Some(200) != bytes.get(0)}")
    print(f"{bytes.get(0) == Some('A')} {Some('B') == bytes.get(0)}")
    print(f"{bytes.get(7) == Some(0)} {bytes.get(7) == None}")
    print(f"{floats.get(0) == Some(1.5)} {floats.get(0) == Some(2)} {Some(1.5) != floats.get(0)}")
    print(f"{wide.get(0) == Some(-3)} {Some(-(3)) == wide.get(0)} {wide.get(0) == Some(3)}")
    print(f"{half(8) == Ok(4)} {half(8) == Ok(5)} {Ok(4) == half(8)} {half(7) == Ok(3)}")
    print(f"{nested(4) == Some(Some(4))} {nested(4) == Some(Some(5))} {nested(0) == Some(None)}")
    print(f"{Some(1) == Some(1)} {Some(1) == Some(2)}")
}
