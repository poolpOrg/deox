// A select case keeps a one-statement body on its line when it was
// written there; a loop label takes no blank line.

fn pump(results: chan int, out: chan int, done: chan (), stop: chan ()) {
    var n = 0
    outer:
    loop {
        select {
            case v := <-results: handle(v)
            case out <- n:       sent()
            case <-done:         return
            default:             continue outer
        }
    }
}

fn wait(ctx: Context, child: Context, pid: int) {
    select {
        case <-ctx.done():   child.finish(ctx.state.load())
        case <-child.done(): { }
    }
    select {
        case <-ctx.done():
            child.finish(1)
        case <-child.done(): {
            discard kill(pid)
            child.finish(2)
        }
        case <-after(10 * millisecond):
            log("late")
            child.finish(3)
        default:
    }
    select {
        case r := <-a_channel_with_a_long_name:
            assert(r == 1, "a body that would carry its line past the hundredth column moves below")
        case <-stop: { n += 1; return }
        default:     { }
    }
    let x = 1
    scan:
    for i in 0..3 {
        if i == x { break scan }
    }

    next:
    while x < 3 {
        continue next
    }
}
