// Contexts across tasks: workers that stop when cancelled or when a
// deadline passes, a tree of them, and a child process under one.
import "context"
import "process"
import "time"

fn worker(name: own string, ctx: own context.Context, out: own chan string) {
    var ticks = 0
    loop {
        select {
            case <-ctx.done(): {
                out <- f"{name} stopped: {(ctx.err() or context.Error.Cancelled).message()}"
                return
            }
            case <-time.after(time.millisecond): ticks += 1
        }
    }
}

fn main() -> Result[(), Error] {
    let root = context.background()
    let out = chan string(8)
    let team = context.with_cancel(root)
    let a = context.with_cancel(team)
    let b = context.with_cancel(team)
    spawn worker("a", a, out.copy())
    spawn worker("b", b, out.copy())
    time.sleep(5 * time.millisecond)
    team.cancel()
    let first = <-out or "?"
    let second = <-out or "?"
    print(if first < second { first.copy() } else { second.copy() })
    print(if first < second { second } else { first })
    let quick = context.with_timeout(root, 10 * time.millisecond)
    spawn worker("c", quick.copy(), out.copy())
    print(<-out or "?")
    print(f"{root.is_done()} {team.is_done()} {(quick.remaining() or time.seconds(1)) == time.seconds(0)}")
    var args = List[string]()
    args.push("hi")
    let r = process.command("echo", args).run_ctx(root)?
    print(f"{r.status} {r.stdout}")
    var sleeper = List[string]()
    sleeper.push("5")
    let cut = process.command("sleep", sleeper).run_ctx(context.with_timeout(root, 20 * time.millisecond))?
    print(f"{cut.status != 0}")
    return Ok(())
}
