// Dials a name whose lookup takes most of a second (the test preloads
// a resolver that sleeps for "slow.test") and says what else happened
// meanwhile.
import "io"
import "net"
import "sync"
import "time"

fn tick(ticks: own sync.AtomicInt) {
    loop {
        time.sleep(10 * time.millisecond)
        discard ticks.add(1)
    }
}

fn close_soon(stop: own chan ()) {
    time.sleep(50 * time.millisecond)
    close(stop)
}

fn main() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let (_, port) = net.split_host_port(l.addr()) or panic("the listener's address")
    let ticks = sync.atomic(0)
    spawn tick(ticks.copy())

    let before = ticks.load()
    let c = net.dial(f"slow.test:{port}")?
    let during = ticks.load() - before
    if during >= 20 {
        print("other tasks ran during the lookup")
    } else {
        print(f"other tasks ran {during} times during the lookup")
    }
    c.write("x")?

    // A stop channel ends the wait; the lookup itself goes on and its
    // answer, when it comes, is nobody's.
    let stop = chan ()(1)
    spawn close_soon(stop.copy())
    let began = time.now()
    match net.dial_until(f"slow.test:{port}", stop) {
        Ok(_)  => print("dialed in spite of the stop")
        Err(e) => match e {
            Cancelled => {
                if time.since(began) < 400 * time.millisecond {
                    print("stopped during the lookup")
                } else {
                    print(f"stopped after {time.since(began).format()}")
                }
            }
            _         => print("failed: " + e.message())
        }
    }
    time.sleep(900 * time.millisecond)
    discard net.dial(f"slow.test:{port}")?
    print("the next lookup is answered")
    match net.dial(f"missing.test:{port}") {
        Ok(_)  => print("dialed a name that does not exist")
        Err(e) => print("a name that does not exist: " + e.message())
    }
    return Ok(())
}
