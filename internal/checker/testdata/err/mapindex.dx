// m[k] on a Map follows the rules of a list element (SPEC §2.9): a
// borrow from it freezes the map, and what holds the map by inout keeps
// everything else away from it.
fn grow(m: inout Map[int, List[int]]) -> int {
    for i in 0..100 { m.insert(i + 10, List[int]()) }
    return 1
}

fn main() {
    mut m = Map[int, List[int]]()
    m[1] = List[int]()

    // The closure of update and upsert gets the value and nothing else:
    // it cannot grow the map under the value it was handed.
    discard m.update(1, fn(v) {
        m.insert(2, List[int]())  // ERROR "this closure uses m, which the call holds by inout"
    })
    m.upsert(1, List[int](), fn(v) {
        v.push(int(m.len()))  // ERROR "this closure uses m, which the call holds by inout"
    })
    discard m.update(1, fn(v) { v.push(1) })

    {
        let row = m[1]
        m[2] = List[int]()  // ERROR "cannot assign through m while row borrows"
        m[1].push(1)  // ERROR "cannot call push on m while row borrows"
        m.insert(3, List[int]())  // ERROR "cannot call insert on m while row borrows"
        m.clear()  // ERROR "cannot call clear on m while row borrows"
        print(f"{row.len()}")
    }
    m[1].push(grow(&m))  // ERROR "m is changed here while another operand of the same call borrows from it"

    let fixed = Map[int, int]()
    fixed[1] = 2  // ERROR "cannot assign through fixed: it is immutable"
    fixed[1] += 2  // ERROR "cannot assign through fixed: it is immutable"

    // A store keeps its key; a lookup borrows it.
    mut names = Map[string, int]()
    let key = "k"
    names[key] = 1
    print(key)  // ERROR "key was moved"
    let other = "o"
    {
        let view = other[..1]
        names[view] = 1  // ERROR "cannot store the key of this assignment with a borrow of view"
        names[view] += 1
    }
    names[7] = 1  // ERROR "cannot use untyped int constant as string in key"
    let n = names["a".."b"]  // ERROR "a map has no ranges"
    for (k, v) in names {
        names[k.copy()] = v  // ERROR "cannot assign through names while k borrows"
    }

    mut fns = Map[int, fn() -> int]()
    let fs = fns.values()  // ERROR "values() copies the values, and fn() -> int cannot be copied"
}
