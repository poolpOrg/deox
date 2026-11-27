// Timeouts that are not reached: N contexts with a deadline an hour
// away, each cancelled as soon as it is made, the way a server bounds
// every request and most requests end in a millisecond. Prints how long
// that took and what the process holds afterwards (Linux).
//
//   timeouts [N]         contexts, 100000 by default
//   timeouts [N] timer   the same with time.timer and stop
import "context"
import "os"
import "strings"
import "time"

// The resident set of the process in kB, 0 where the system does not
// say.
fn resident() -> int {
    let status = os.read_file("/proc/self/status") or return 0
    for line in strings.split(status, "\n") {
        if strings.starts_with(line, "VmRSS:") {
            return strings.parse_int(strings.trim_space(strings.trim_suffix(line[6..], "kB"))) or 0
        }
    }
    return 0
}

fn main() {
    let args = os.args()
    let n = strings.parse_int(args.get(1) or "") or 100000
    let timers = (args.get(2) or "") == "timer"
    let root = context.background()
    let from = time.now()
    for i in 0..n {
        if timers {
            let t = time.timer(time.hours(1))
            t.stop()
        } else {
            let ctx = context.with_timeout(root, time.hours(1))
            ctx.cancel()
        }
        // The tasks behind them get to run and end.
        if i % 64 == 0 { time.sleep(time.nanoseconds(0)) }
    }
    time.sleep(time.milliseconds(50))
    print(f"{n} timeouts in {time.since(from).millis()} ms, {resident() / 1024} MB resident")
}
