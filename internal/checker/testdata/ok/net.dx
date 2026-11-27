// An echo server and its client in one program. Every wait parks the
// task, so this runs with a single worker thread.
import "net"

fn serve(l: own net.Listener, done: own chan int) {
    let conn = l.accept() or return
    loop {
        let data = conn.read(1024) or break
        if data.len() == 0 { break }
        discard conn.write(data)
    }
    done <- 1
}

fn main() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let done = chan int(1)
    let dc = done.copy()
    spawn serve(l, dc)
    let c = net.dial(addr)?
    c.write("ping")?
    let reply = c.read(1024)?
    print(reply)
    c.write("pong")?
    let again = c.read(1024)?
    print(again)
    c.close()
    let _ = <-done or panic("server died")
    print("done")
    return Ok(())
}
