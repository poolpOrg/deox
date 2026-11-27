// What the types of std/tls allow: a session has one owner, and can be
// handed to a task but not duplicated; a context is shared by copying
// it; neither opens a way to the C objects inside.
import "net"
import "tls"

fn serve(c: own tls.Conn) {
    c.close()
}

fn dial_many(ctx: own tls.Context) { }

fn main() -> Result[(), tls.Error] {
    let ctx = tls.client_context(tls.config())?
    spawn dial_many(ctx.copy())
    let conn = ctx.client(net.dial("localhost:443")?, "localhost")?
    let twin = conn.copy()                          // ERROR "tls.Conn cannot be copied"
    let done = conn.shaken                          // ERROR "shaken of tls.Conn is not exported"
    spawn serve(conn)
    let version = conn.version()                    // ERROR "was moved at line 19"
    mut other = ctx.client(net.dial("localhost:443")?, "localhost")?
    other.close()
    discard other.recv(1)                           // ERROR "was moved at line 22"
    let l = tls.listen(":0", tls.config())?
    let second = l.copy()                           // ERROR "tls.Listener cannot be copied"
    return Ok(())
}
