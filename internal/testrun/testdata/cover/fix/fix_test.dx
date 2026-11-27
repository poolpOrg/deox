// The tests of the coverage fixture. Nothing here is counted, branches
// included.

@test fn branches() {
    assert(sign(-3) == -1, "sign")
    assert(grade(70) == "b", "grade")
    assert(name(Op.Add) == "add", "name")
    assert(tally([Op.Add, Op.Add]) == 2, "tally")
    assert(drain(0) == 0, "drain")
    assert(clamp(500) == 100, "clamp")
    assert(size_of(0) == "none" && size_of(5) == "few", "size_of")
    assert(padded("ab", fill: "--") == 8, "padded")
    assert(count_of() == 0 && count_of("a", "b") == 2, "count_of")
    if clamp(101) != 100 {
        print("not counted")
    }
}

@test fn closures() {
    assert(lazy(false) == 0, "lazy")
    assert(bump(1) == 2, "bump")
    assert(deferred() == 10, "deferred")
}

@test fn fallbacks() {
    assert((add_digits("1", "x") or -1) == -1, "add_digits")
    assert((mul_digits("1", "x") or -1) == -1, "mul_digits")
    assert(digit_or_zero("x") == 0, "digit_or_zero")
}

@test fn tasks() {
    assert(in_task(21) == 42, "in_task")
    assert(poll(chan int(1)) == -1, "poll")
}

@test fn generics() {
    let (n, s) = largest_of_each()
    assert(n == 2 && s == "b", "largest")
}

@test fn panics() {
    assert(explode(true) == 0, "unreachable")
}
