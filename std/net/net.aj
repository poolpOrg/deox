import "context"
import "io"

/// A listening TCP socket; closed when dropped.
@builtin @shareable
pub struct Listener { }

/// A TCP connection; closed when dropped.
@builtin @shareable
pub struct Conn { }

/// Listens on "host:port". Port 0 picks a free port; addr() tells which.
@builtin pub fn listen(addr: string) -> Result[Listener, io.Error]
/// Waits for a connection; one accepted watches the listener's stop
/// channel too.
@builtin pub fn (l: Listener) accept() -> Result[Conn, io.Error]
@builtin pub fn (l: Listener) addr() -> string
/// From now on accept() fails with io.Error.Cancelled once stop
/// receives or closes; a context's done() is the usual channel.
@builtin pub fn (l: inout Listener) set_stop(stop: chan ())

/// Connects to "host:port".
@builtin pub fn dial(addr: string) -> Result[Conn, io.Error]
/// Connects, giving up with io.Error.Cancelled once stop receives or
/// closes; the connection keeps watching stop (set_stop).
@builtin pub fn dial_until(addr: string, stop: chan ()) -> Result[Conn, io.Error]
/// dial_until with a context's done channel.
pub fn dial_ctx(addr: string, ctx: context.Context) -> Result[Conn, io.Error] {
    return dial_until(addr, ctx.done())
}

/// Reads up to max bytes; an empty string means the peer closed.
@builtin pub fn (c: Conn) read(max: size) -> Result[string, io.Error]
@builtin pub fn (c: Conn) write(data: string) -> Result[(), io.Error]
/// From now on a read or write that would wait fails with
/// io.Error.Cancelled once stop receives or closes.
@builtin pub fn (c: inout Conn) set_stop(stop: chan ())
@builtin pub fn (c: own Conn) close()

/// A UDP socket; closed when dropped.
@builtin @shareable
pub struct Udp { }

/// Binds a UDP socket to "host:port"; port 0 picks a free one.
@builtin pub fn bind_udp(addr: string) -> Result[Udp, io.Error]
@builtin pub fn (u: Udp) addr() -> string
/// Sends one datagram to "host:port".
@builtin pub fn (u: Udp) send_to(data: string, addr: string) -> Result[(), io.Error]
/// Receives one datagram of up to max bytes, with the sender's
/// "host:port"; a longer datagram is cut.
@builtin pub fn (u: Udp) recv_from(max: size) -> Result[(string, string), io.Error]
@builtin pub fn (u: own Udp) close()
