// Tasks, channels, a select, a timer and a socket pair, small enough to
// run under valgrind: every stack switch the runtime makes and each of
// its threads has something to do. The argument says how the program
// ends: "return" from main, or "exit" through os.exit while a task is
// still parked.

import "net"
import "os"
import "time"

fn square(jobs: own chan int, out: own chan (int, string)) {
    for n in jobs {
        out <- (n * n, f"{n} squared")
    }
}

fn echo(l: own net.Listener) {
    let conn = l.accept() or return
    let line = conn.read(64) or return
    discard conn.write(f"echo {line}")
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let mode = args.get(1) or "return"
    let jobs = chan int(4)
    let out = chan (int, string)()
    for _ in 0..4 { spawn square(jobs.copy(), out.copy()) }
    spawn fn() {
        for n in 1..=40 { jobs <- n }
        close(jobs)
    }
    var sum = 0
    var chars: size = 0
    for _ in 0..40 {
        let (sq, text) = <-out or break
        sum += sq
        chars += text.len()
    }
    print(f"{sum} {chars}")

    let tick = time.after(5 * time.millisecond)
    let never = chan int()
    select {
        case <-tick:       print("timer")
        case v := <-never: print(f"never {v or 0}")
    }

    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    spawn echo(l)
    let c = net.dial(addr)?
    c.write("hi")?
    print(c.read(64)?)

    if mode == "exit" {
        // A task that will never be woken is still there at the end.
        spawn fn() {
            discard <-never
        }
        time.sleep(time.millisecond)
        os.exit(3)
    }
    return Ok(())
}
