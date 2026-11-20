import "time"

fn worker(ctx: own Context, ticks: own chan int) {
    var n = 0
    loop {
        select {
            case <-ctx.done():                   { ticks <- n; return }
            case <-time.after(time.millisecond): n += 1
        }
    }
}

@test fn cancel_reaches_children() {
    let root = background()
    assert(!root.is_done() && (root.deadline() or -1) == -1, "a fresh root")
    match root.err() { Some(_) => panic("a fresh root has a reason"), None => { } }
    let child = with_cancel(root)
    let grandchild = with_cancel(child)
    let sibling = with_cancel(root)
    child.cancel()
    assert(child.is_done() && (child.err() or Error.DeadlineExceeded) == Error.Cancelled, "the child is cancelled")
    discard <-grandchild.done()
    assert(grandchild.is_done() && (grandchild.err() or Error.DeadlineExceeded) == Error.Cancelled, "the grandchild follows")
    assert(!root.is_done() && !sibling.is_done(), "the parent and a sibling do not")
    child.cancel()
    assert(child.is_done(), "cancelling twice is harmless")
    let late = with_cancel(child)
    assert(late.is_done(), "a child of a done context is done at once")
    root.cancel()
    discard <-sibling.done()
    assert(sibling.is_done(), "the root reaches the rest")
}

@test fn deadlines_pass() {
    let root = background()
    let ctx = with_timeout(root, 20 * time.millisecond)
    assert(!ctx.is_done() && (ctx.deadline() or 0) != 0, "not yet")
    let left = ctx.remaining() or time.seconds(0)
    assert(left > time.seconds(0) && left <= 20 * time.millisecond, "remaining")
    let ticks = chan int(1)
    spawn worker(ctx.copy(), ticks.copy())
    let n = <-ticks or -1
    assert(ctx.is_done() && (ctx.err() or Error.Cancelled) == Error.DeadlineExceeded, "the deadline passed")
    assert(n >= 0, f"the worker ran {n} ticks and stopped")
    assert((ctx.remaining() or time.seconds(1)) == time.seconds(0), "nothing remains")
    let inner = with_timeout(ctx, time.hours(1))
    assert(inner.is_done(), "a child of a done context is done")
    let shorter = with_timeout(root, time.hours(1))
    let shortest = with_deadline(shorter, time.unix_nanos() + 5000000)
    assert((shortest.deadline() or 0) < (shorter.deadline() or 0), "the earlier deadline stands")
    let longer = with_timeout(shortest, time.hours(2))
    assert(longer.deadline() == shortest.deadline(), "a parent's earlier deadline wins")
    let past = with_deadline(root, time.unix_nanos() - 1)
    assert(past.is_done() && (past.err() or Error.Cancelled) == Error.DeadlineExceeded, "a deadline already passed")
}
