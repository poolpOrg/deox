import "os"

struct Node {
    value: int
    next: Option[ref mut Node]
}

@test fn live_boxes_counts_handles() {
    let before = live_boxes()
    {
        let a = ref mut Node{ value: 1, next: None }
        let b = a.copy()
        assert(live_boxes() == before + 1, "a copy of a handle is the same box")
        assert(b.value == 1, "the copy reads the object")
    }
    assert(live_boxes() == before, "the box dies with its last handle")
}

@test fn collect_cycles_frees_a_ring() {
    let before = live_boxes()
    for i in 0..10 {
        let a = ref mut Node{ value: i, next: None }
        let b = ref mut Node{ value: i + 1, next: Some(a.copy()) }
        a.next = Some(b.copy())
    }
    collect_cycles()
    assert(live_boxes() == before, f"{live_boxes()} boxes after the collection, {before} before the rings")
}

// A recursion that uses its stack: every level calls the next, comes
// back and adds one. At the bottom it notes how much stack is left.
fn sound(n: int, low: inout size, marks: inout List[int]) -> int {
    if n == 0 {
        low = stack_remaining()
        return 0
    }
    let below = sound(n - 1, &low, &marks)
    if n % 100000 == 0 { marks.push(n) }
    return below + 1
}

fn depth(n: int) -> int {
    mut low: size = 0
    mut marks = List[int]()
    return sound(n, &low, &marks)
}

// What one level of sound costs in bytes of stack, in this build: an
// instrumented or unoptimised one spends several times what a release
// build does, so the tests below ask instead of assuming.
fn level_cost() -> size {
    mut low: size = 0
    mut marks = List[int]()
    let before = stack_remaining()
    sound(64, &low, &marks)
    return (before - low) / 64 + 1
}

// The levels of sound that fit in three quarters of the stack this is
// called on.
fn levels_that_fit(cost: size) -> int {
    return int(stack_remaining() / 4 * 3 / cost)
}

@test fn stack_remaining_follows_the_stack() {
    let here = stack_remaining()
    assert(here > 65536, f"a test starts with room: {here}")
    mut low: size = 0
    mut marks = List[int]()
    sound(64, &low, &marks)
    assert(low < here && here - low < 65536, f"sixty-four levels down there is less, by what they cost: {here} then {low}")
    assert(stack_remaining() == here, "and the same again once they have returned")
    let big = with_stack_get(32 << 20, fn() => stack_remaining())
    assert(big > 31 << 20 && big <= 32 << 20, f"a stack of 32 MiB has nearly that left: {big}")
}

@test fn with_stack_makes_room() {
    // Far deeper than a test's own stack holds: as deep as 64 MiB allow.
    let cost = level_cost()
    let mine = levels_that_fit(cost)
    let deep = with_stack_get(64 << 20, fn() => levels_that_fit(cost))
    assert(deep > 4 * mine && deep > 100000, f"64 MiB hold {deep} levels of {cost} bytes, the test's own stack {mine}")
    assert(with_stack_get(64 << 20, fn() => depth(deep)) == deep, f"{deep} levels on 64 MiB")
    mut marks = List[int]()
    mut low: size = 0
    with_stack(64 << 20, fn() { sound(deep, &low, &marks) })
    assert(marks.len() == size(deep / 100000) && (marks.get(0) or 0) == 100000, "the closure wrote to a borrowed local")
    assert(depth(100) == 100, "and the task is back on its own stack")
}

@test fn with_stack_returns_what_the_closure_returns() -> Result[(), string] {
    let words = with_stack_get(1 << 20, fn() {
        mut out = List[string]()
        out.push("an owned value")
        out.push("crosses back")
        return out
    })
    assert(words.len() == 2 && (words.get(1) or "") == "crosses back", "a list built on the other stack")
    let r: Result[int, string] = with_stack_get(1 << 20, fn() => Err("carried out"))
    match r {
        Ok(_)    => return Err("the error was lost")
        Err(msg) => assert(msg == "carried out", "an error comes back as the value it is")
    }
    return Ok(())
}

@test fn with_stack_nests_and_parks() {
    // unit levels fit on 1 MiB, in this build.
    let cost = level_cost()
    let unit = with_stack_get(1 << 20, fn() => levels_that_fit(cost))
    let inner = with_stack_get(1 << 20, fn() => depth(unit / 2) + with_stack_get(8 << 20, fn() => depth(4 * unit)))
    assert(inner == unit / 2 + 4 * unit, "a larger stack inside a smaller one")
    // The task waits for another while it is on the larger stack.
    let ch = chan int()
    let tx = ch.copy()
    spawn fn() {
        for i in 0..50 { tx <- with_stack_get(4 << 20, fn() => depth(2 * unit + i)) }
        close(tx)
    }
    let total = with_stack_get(4 << 20, fn() {
        mut sum = 0
        for v in ch { sum += v + depth(2 * unit) - 2 * unit }
        return sum
    })
    assert(total == 50 * 2 * unit + 1225, f"fifty hand-offs, each side on a stack of its own: {total}")
}

@test fn cycles_and_counts() {
    let before = live_boxes()
    collect_cycles()
    assert(live_boxes() <= before, "a collection frees or keeps, never adds")
}

fn burn(n: int) -> int {
    mut x = 1
    for i in 0..n {
        x = (x * 1103515245 + 12345 + i) % 2147483648
    }
    return x
}

@test fn heap_profile_needs_recording() -> Result[(), string] {
    if let Some(_) = os.env("ALJUNA_MEMPROFILE") { return Ok(()) }
    let path = f"{os.temp_dir()}/aljuna-runtime-test-{os.pid()}.heap"
    match write_heap_profile(path) {
        Ok(_)  => return Err("a heap profile was written though nothing was recorded")
        Err(e) => return Ok(())
    }
}
