struct Worker {
    name: string
    job: Option[string]
    log: List[string]
}

fn zero(part: inout []int) {
    for i in 0..part.len() { part[i] = 0 }
}

fn main() {
    mut w = Worker{ name: "ada", job: Some("compile"), log: List[string].with_capacity(8) }

    // A field cannot be moved out of its struct; it is exchanged.
    let old = replace(&w.name, "grace")
    let job = w.job.take()
    w.log.push(f"{old} left {job or "nothing"} to {w.name}")
    print(f"{w.log[0]}; job is none: {w.job == None}")

    mut a = "left"
    mut b = "right"
    swap(&a, &b)
    print(f"{a} {b}")

    // A view to write through: part of a list, passed with &.
    mut xs = List.filled(6, 7)
    zero(&xs[1..4])
    mut text = strbuf.with_capacity(16)
    for x in xs { text.push(f"{x}") }
    print(text.into_string())
}
