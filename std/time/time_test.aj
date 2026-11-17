@test fn sleep_parks_and_wakes() {
    let t0 = now()
    sleep(15)
    let elapsed = millis(now() - t0)
    assert(elapsed >= 15, f"slept only {elapsed} ms")
    assert(elapsed < 1000, f"slept {elapsed} ms")
}

@test fn clocks_advance() {
    let a = now()
    let b = now()
    assert(b >= a, "monotonic")
    assert(unix_nanos() > 1600000000000000000, "wall clock is after 2020")
}
