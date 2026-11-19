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
