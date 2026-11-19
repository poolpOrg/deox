// The value of a branch, a match arm or a block owns what it holds, so
// it cannot be a field of a variable that is dropped whole, and a
// variable that is the value is moved.
struct Reply {
    status: int
    body: string
    tag: string
}

fn make(n: int) -> Result[Reply, string] {
    if n < 0 { return Err(f"negative {n}") }
    return Ok(Reply{ status: n, body: f"body {n}", tag: f"tag {n}" })
}

fn opt(n: int) -> Option[Reply] {
    if n < 0 { return None }
    return Some(Reply{ status: n, body: f"body {n}", tag: f"tag {n}" })
}

fn fresh(n: int) -> string { return f"fresh {n}" }

fn show(s: string) -> size { return s.len() }

fn keep(s: own string) -> size { return s.len() }

fn arm() -> string {
    return match make(7) {
        Ok(r)  => r.body  // ERROR "cannot move a field out of r to be the value of this branch"
        Err(e) => e
    }
}

fn arm_block() -> string {
    let got = match make(7) {
        Ok(r)  => {
            print(r.tag)
            r.body  // ERROR "cannot move a field out of r"
        }
        Err(e) => e
    }
    return got
}

fn if_let() -> string {
    return if let Some(x) = opt(3) { x.body } else { fresh(1) }  // ERROR "cannot move a field out of x"
}

fn outer_field() -> string {
    let r = Reply{ status: 3, body: fresh(3), tag: fresh(4) }
    let got = if r.status > 1 { r.body } else { fresh(1) }  // ERROR "cannot move a field out of r"
    print(r.tag)
    return got
}

fn block_field() -> size {
    return show({
        let r = Reply{ status: 3, body: fresh(3), tag: fresh(4) }
        r.body  // ERROR "cannot move a field out of r"
    })
}

fn as_argument() -> size {
    return keep(match make(3) {
        Ok(r)  => r.body  // ERROR "cannot move a field out of r"
        Err(e) => e
    })
}

fn in_literal() -> Reply {
    return Reply{ status: 1, tag: fresh(1), body: if let Some(x) = opt(3) { x.body } else { fresh(1) } }  // ERROR "cannot move a field out of x"
}

fn closure() -> string {
    let f = fn() -> string => match make(3) {
        Ok(r)  => r.body  // ERROR "cannot move a field out of r"
        Err(e) => e
    }
    return f()
}

fn moved_by_branch() {
    let a = fresh(3)
    let b = fresh(4)
    let got = if a.len() > 1 { a } else { b }
    print(got)
    print(a)  // ERROR "a was moved at line"
    print(b)  // ERROR "b was moved at line"
}

fn moved_by_borrowed_branch() {
    let a = fresh(3)
    let b = fresh(4)
    print(f"{show(if a.len() > 1 { a } else { b })}")
    print(a)  // ERROR "a was moved at line"
}

fn moved_by_arm() {
    let a = fresh(3)
    let b = fresh(4)
    let got = match a.len() > 1 {
        true  => a
        false => b
    }
    print(got)
    print(b)  // ERROR "b was moved at line"
}

fn main() {
    print(arm() + arm_block() + if_let() + outer_field() + closure())
    print(f"{block_field()} {as_argument()} {in_literal().status}")
    moved_by_branch()
    moved_by_borrowed_branch()
    moved_by_arm()
}
