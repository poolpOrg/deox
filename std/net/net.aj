// TCP and UDP sockets. An address is "host:port", the host a name or
// an IPv4 address, and an empty host every interface. Waiting for a
// connection or for data parks the task, never its worker thread; a
// host name is looked up with the system's resolver, which does block.
//
//   let l = net.listen("127.0.0.1:8080")?
//   let conn = l.accept()?
//   let c = net.dial("example.com:80")?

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
/// The address the listener is bound to, as "ip:port" with the real
/// port when 0 was asked for; "" if the system cannot tell.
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

/// Reads up to max bytes, parking the task until some arrive; an
/// empty string means the peer closed. A max of 0 reads nothing and
/// returns "" at once, closed or not (io.Reader).
@builtin pub fn (c: Conn) read(max: size) -> Result[string, io.Error]
/// Sends all of data, parking the task while the peer is slow to take
/// it. An error leaves an unknown part of data sent.
@builtin pub fn (c: Conn) write(data: string) -> Result[(), io.Error]
/// From now on a read or write that would wait fails with
/// io.Error.Cancelled once stop receives or closes.
@builtin pub fn (c: inout Conn) set_stop(stop: chan ())
/// Closes the connection now instead of when it is dropped.
@builtin pub fn (c: own Conn) close()

/// A UDP socket; closed when dropped.
@builtin @shareable
pub struct Udp { }

/// Binds a UDP socket to "host:port"; port 0 picks a free one.
@builtin pub fn bind_udp(addr: string) -> Result[Udp, io.Error]
/// The address the socket is bound to, as "ip:port" with the real port
/// when 0 was asked for; "" if the system cannot tell.
@builtin pub fn (u: Udp) addr() -> string
/// Sends one datagram to "host:port".
@builtin pub fn (u: Udp) send_to(data: string, addr: string) -> Result[(), io.Error]
/// Receives one datagram of up to max bytes, with the sender's
/// "host:port"; a longer datagram is cut. A max of 0 is taken as 1: a
/// datagram is always received.
@builtin pub fn (u: Udp) recv_from(max: size) -> Result[(string, string), io.Error]
/// Closes the socket now instead of when it is dropped.
@builtin pub fn (u: own Udp) close()
