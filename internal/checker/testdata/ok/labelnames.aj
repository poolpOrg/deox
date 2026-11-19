// Locals named as the LLVM backend names its blocks and temporaries:
// a variable and a block label never share a name, whatever the
// variable is called.
fn half(n: int) -> Result[int, string] {
    if n % 2 != 0 { return Err("odd") }
    return Ok(n / 2)
}

fn count(xs: List[int]) -> Result[int, string] {
    var bad = 0
    var ok = 0
    var arm = 0
    var body = 0
    var then = 0
    var tryok = 0
    var endif = 0
    var t1 = 0
    var t2 = 0
    var for1 = 0
    for x in xs {
        let none = x % 3
        let some = match half(x) {
            Ok(h) if h > 2 => h
            Ok(_)          => 0
            Err(_)         => { bad += 1; -1 }
        }
        if some >= 0 { ok += 1 } else { arm += 1 }
        while body < x { body += 2 }
        if none == 0 { then += 1 } else { endif += 1 }
        tryok += half(x * 2)?
        t1 += x
        t2 += t1
        for1 += xs.get(0) or 0
    }
    var loop1 = 0
    loop {
        loop1 += 1
        if loop1 > 3 { break }
    }
    return Ok(bad + ok * 10 + arm * 100 + body * 1000 + then + endif + tryok + t1 + t2 + for1 + loop1)
}

fn main() {
    var xs = List[int]()
    for i in 1..8 { xs.push(i) }
    match count(xs) {
        Ok(n)  => print(f"{n}")
        Err(e) => print(e)
    }
}
