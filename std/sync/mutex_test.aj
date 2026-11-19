import "time"

fn count_many(cell: own Mutex[int], rounds: int, done: own WaitGroup) {
    for _ in 0..rounds { cell.lock(fn(n) { n += 1 }) }
    done.done()
}

// Every lock is granted once and every waiter woken: a wake-up that
// is lost leaves a task parked and the test hung, one granted twice a
// count that is short.
@test fn a_contended_counter_is_exact() {
    let cell = mutex(0)
    let done = wait_group()
    done.add(8)
    for _ in 0..8 { spawn count_many(cell.copy(), 50000, done.copy()) }
    done.wait()
    assert(cell.get(fn(n) { return n }) == 400000, "a count was lost")
}

fn count_slowly(cell: own Mutex[int], inside: own AtomicInt, rounds: int, done: own WaitGroup) {
    for i in 0..rounds {
        cell.lock(fn(n) {
            assert(inside.add(1) == 1, "two tasks hold the lock")
            // The holder parks now and then, so the others find the
            // lock held for longer than they spin and park behind it.
            if i % 8 == 0 { time.sleep(50 * time.microsecond) }
            n += 1
            discard inside.add(-1)
        })
    }
    done.done()
}

@test fn a_lock_held_across_a_wait_excludes_and_wakes() {
    let cell = mutex(0)
    let inside = atomic(0)
    let done = wait_group()
    done.add(6)
    for _ in 0..6 { spawn count_slowly(cell.copy(), inside.copy(), 400, done.copy()) }
    done.wait()
    assert(cell.get(fn(n) { return n }) == 2400, "a count was lost")
}

fn hog(cell: own Mutex[u64], over: own AtomicInt, done: own WaitGroup) {
    while over.load() == 0 {
        // Held for most of the time, and taken again at once.
        cell.lock(fn(x) {
            for k in 0..size(2000) { x = u64.wrapping_add(u64.wrapping_mul(x, 6364136223846793005), u64(k)) }
        })
        // With one worker thread nothing else runs until a task gives
        // way, lock or no lock.
        time.sleep(time.Duration(0))
    }
    done.done()
}

// Tasks that take the lock again as soon as they have released it do
// not keep a waiter out for ever: one that has waited a millisecond
// is handed the lock.
@test fn a_waiter_is_not_starved() {
    let cell = mutex(u64(1))
    let over = atomic(0)
    let done = wait_group()
    done.add(3)
    for _ in 0..3 { spawn hog(cell.copy(), over.copy(), done.copy()) }
    time.sleep(5 * time.millisecond)
    var longest = time.Duration(0)
    for _ in 0..20 {
        let before = time.now()
        cell.lock(fn(x) { x = u64.wrapping_add(x, 1) })
        let waited = time.since(before)
        if waited > longest { longest = waited }
        time.sleep(time.millisecond)
    }
    over.store(1)
    done.wait()
    assert(longest < 250 * time.millisecond, f"waited {longest.format()} for a lock three tasks keep taking")
}
