// A descriptor is closed while a task waits on it, and its number goes
// to the next descriptor made. No safe program can do this to a
// net.Conn, which stays open while anything holds it, so the
// descriptor is closed here through the runtime's own close, by
// number: the lowest free number is found with dup, and the listener,
// the dialed socket and the accepted one take it and the two after.
import "ffi"
import "net"
import "os"
import "time"

extern "c" fn dup(fd: ffi.c_int) -> ffi.c_int
extern "c" fn close(fd: ffi.c_int) -> ffi.c_int
extern "c" fn aj_rt_close(fd: ffi.c_int)

fn reader(c: own ref net.Conn, got: own chan string) {
    match c.read(10) {
        Ok(s)  => got <- "read \"" + s + "\""
        Err(e) => got <- "error: " + e.message()
    }
}

fn main() -> Result[(), Error] {
    mut low = 0
    unsafe {
        low = int(dup(ffi.c_int(0)))
        discard close(ffi.c_int(low))
    }
    let l = net.listen("127.0.0.1:0")?
    let far = net.dial(l.addr())?
    let near = ref l.accept()?
    let got = chan string(1)
    spawn reader(near.copy(), got.copy())
    time.sleep(100 * time.millisecond)
    unsafe { aj_rt_close(ffi.c_int(low + 2)) }
    select {
        case s := <-got:
            print("first: " + (s or "?"))
        case <-time.after(2 * time.second):
            print("first: still parked")
    }
    // The number is taken by the next socket. Its reader is woken by
    // what is sent to that socket, not by anything left over from the
    // one that had the number before.
    let again = ref net.dial(l.addr())?
    let peer = l.accept()?
    let got2 = chan string(1)
    spawn reader(again.copy(), got2.copy())
    discard far.write("to the closed one")
    select {
        case s := <-got2:
            print("second: woken early: " + (s or "?"))
        case <-time.after(200 * time.millisecond):
            print("second: waits")
    }
    peer.write("y")?
    select {
        case s := <-got2:
            print("second: " + (s or "?"))
        case <-time.after(2 * time.second):
            print("second: still parked")
    }
    // near still names the number that again now has: neither is
    // dropped.
    if true { os.exit(0) }
    return Ok(())
}
