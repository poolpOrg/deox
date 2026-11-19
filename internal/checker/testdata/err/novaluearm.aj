// A match or an if used as a value needs a value from every arm: the
// error is at the arm that yields none, and says what the arm is.

fn log(s: string) {
    print(s)
}

fn main() {
    var n = 0
    let o: Option[int] = Some(1)
    let ch = chan int(1)
    let a = match o {
        Some(x) => n += x  // ERROR "this arm yields no value: it is an assignment, and the others yield int; used as a value in let, every arm must yield one"
        None    => 2
    }
    let b = match o {
        Some(x) => n = x  // ERROR "this arm yields no value: it is an assignment, and no arm yields one"
        None    => n = 0
    }
    let c = match o {
        Some(x) => x
        None    => { }  // ERROR "this arm yields no value: it is an empty block, and the others yield int"
    }
    let d = match o {
        Some(x) => "some"
        None    => log("none")  // ERROR "this arm yields no value: it is a call that returns nothing, and the others yield string"
    }
    let e = match o {
        Some(x) => ch <- x  // ERROR "this arm yields no value: it is a send, and the others yield f64"
        None    => 1.5
    }
    let f = match o {
        Some(x) => {  // ERROR "this arm yields no value: it is a block that ends in a statement, not in a value, and the others yield int"
            let y = x
        }
        None    => 0
    }
    let g = if n > 0 { 1 } else { n = 1 }  // ERROR "this branch yields no value: it is a block that ends in an assignment, and the others yield int; used as a value in let, every branch must yield one"
    let h = log("x")  // ERROR "this call returns nothing and cannot be used as a value in let"
    // As a statement, a match may mix arms that yield a value and arms that do not.
    match o {
        Some(x) => n += x
        None    => log("none")
    }
}
