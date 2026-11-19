// How a program ends while its tasks are busy. The runtime stops and
// joins its threads before the process exits, and that must never hold
// the exit: a task inside a call into C that blocks, or one that never
// parks, is left where it is.
//
//   exits sleep     main returns while a task sleeps in C for a minute
//   exits spin      main returns while a task loops without parking
//   exits code      os.exit(7) from a spawned task, main waiting on it
//   exits both      main returns while another task calls os.exit(9)

import "os"
import "time"

extern "c" fn sleep(seconds: u32) -> u32

fn nap() {
    unsafe { discard sleep(60) }
}

fn spin(n: int) -> int {
    var x = n
    loop {
        x = (x * 31 + 7) % 1000003
        if x < 0 { return x }
    }
}

fn main() {
    let args = os.args()
    let mode = args.get(1) or ""
    let ready = chan ()()
    if mode == "sleep" {
        for _ in 0..3 { spawn nap() }
    } else if mode == "spin" {
        for i in 0..3 { spawn fn() { discard spin(i) } }
    } else if mode == "code" {
        spawn fn() {
            print("leaving")
            os.exit(7)
        }
        discard <-ready
    } else if mode == "both" {
        spawn fn() { os.exit(9) }
    }
    // Long enough for the tasks to be where they will stay.
    time.sleep(20 * time.millisecond)
    print("main returns")
}
