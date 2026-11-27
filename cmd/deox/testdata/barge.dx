// A task releases a Mutex another task waits for, and takes it again
// before that task has run. With one worker thread the order is fixed:
// the waiter is woken by the release and cannot run until this task
// parks.
import "strings"
import "sync"
import "time"

fn first(cell: own sync.Mutex[List[string]], held: own chan (), go_on: own chan (), done: own sync.WaitGroup) {
    cell.lock(fn(log) {
        held <- ()
        discard <-go_on
        log.push("first")
    })
    cell.lock(fn(log) { log.push("first again") })
    done.done()
}

fn second(cell: own sync.Mutex[List[string]], done: own sync.WaitGroup) {
    cell.lock(fn(log) { log.push("second") })
    done.done()
}

fn main() {
    let cell = sync.mutex(List[string]())
    let held = chan ()(1)
    let go_on = chan ()(1)
    let done = sync.wait_group()
    done.add(2)
    spawn first(cell.copy(), held.copy(), go_on.copy(), done.copy())
    discard <-held
    spawn second(cell.copy(), done.copy())
    // Long enough for second to find the lock held and park.
    time.sleep(50 * time.millisecond)
    go_on <- ()
    done.wait()
    print(cell.get(fn(log) { return strings.join(log, ", ") }))
}
