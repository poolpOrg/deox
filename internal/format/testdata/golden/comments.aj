// Comments inside every kind of list.
struct P {  // a point
    // the horizontal part
    x: int  // across

    count: int  // how many
    // nothing after
}

enum Shape {  // closed
    // round
    Circle(r: f64)        // one radius
    Rect(w: f64, h: f64)  // two sides
    // the rest
    Empty
    // done
}

interface Named {  // anything with a name
    // its name
    fn name() -> string  // borrowed
}

fn build(
    a: int,  // first
    b: int,
) -> P {  // opens
    let p = P{  // literal
        // lead x
        x: a,  // trail x
        // lead count
        count: b,
        // tail
    }
    let q = P{
        x: 1,  // one
        count: 2,
    }
    call(
        a,  // first arg
        // lead b
        b,
    )  // after call
    call(
        // lead a
        a, b,  // row one
        p.x,   // row two
        // before close
    )
    let xs = [  // opens
        1, 2,  // first row
        // the second half
        3, 4,
        // tail
    ]  // after
    let t = [3]u8{
        1,  // one
        2, 3,
    }
    match a {  // subject
        // zero
        0 => zero()  // nothing
        // one
        1 => {  // block arm
            one()
        }
        // the rest
        _ => many()
        // end of arms
    }
    select {  // waits
        // a value
        case v := <-results: handle(v)  // handled
        // sending
        case out <- v: sent()
        case <-done:  // stop
            return p
        case <-tick: { }
        // nothing ready
        default:
            a += 1
            continue
        // end of cases
    }
    if a > 0 { return p }  // positive
    if b > 0 {             // b
        return p
    } else {  // not b
        return q
    }  // done
    for i in 0..3 {
        work(i)  /* inside */
    }
    return p  /* block trailing */
}
