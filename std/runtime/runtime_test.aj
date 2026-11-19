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

fn depth(n: int) -> int {
    if n == 0 { return 0 }
    return 1 + depth(n - 1)
}

fn sum_to(n: int, acc: inout List[int]) {
    if n == 0 { return }
    sum_to(n - 1, &acc)
    if n % 100000 == 0 { acc.push(n) }
}

@test fn with_stack_makes_room() {
    // Far deeper than a test's own stack holds.
    assert(with_stack_get(64 << 20, fn() => depth(500000)) == 500000, "half a million frames on 64 MiB")
    var marks = List[int]()
    with_stack(64 << 20, fn() { sum_to(300000, &marks) })
    assert(marks.len() == 3 && (marks.get(2) or 0) == 300000, "the closure wrote to a borrowed local")
    assert(depth(100) == 100, "and the task is back on its own stack")
}

@test fn with_stack_returns_what_the_closure_returns() -> Result[(), string] {
    let words = with_stack_get(1 << 20, fn() {
        var out = List[string]()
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
    let inner = with_stack_get(1 << 20, fn() => depth(2000) + with_stack_get(8 << 20, fn() => depth(100000)))
    assert(inner == 102000, "a larger stack inside a smaller one")
    // The task waits for another while it is on the larger stack.
    let ch = chan int()
    let tx = ch.copy()
    spawn fn() {
        for i in 0..50 { tx <- with_stack_get(4 << 20, fn() => depth(30000 + i)) }
        close(tx)
    }
    let total = with_stack_get(4 << 20, fn() {
        var sum = 0
        for v in ch { sum += v + depth(30000) - 30000 }
        return sum
    })
    assert(total == 50 * 30000 + 1225, f"fifty hand-offs, each side on a stack of its own: {total}")
}

@test fn cycles_and_counts() {
    let before = live_boxes()
    collect_cycles()
    assert(live_boxes() <= before, "a collection frees or keeps, never adds")
}

fn burn(n: int) -> int {
    var x = 1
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
