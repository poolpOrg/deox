// TCP and UDP sockets. An address is "host:port", the host a name, an
// IPv4 address, or an IPv6 address in brackets as a URL writes it,
// "[::1]:8080"; an empty host is every IPv4 interface and "[::]" every
// IPv6 one. Without brackets nothing says which colon of an IPv6
// address ends it, so a bare one is refused, with or without a port,
// as is anything else in brackets. The port is decimal, 0 to 65535.
// Addresses come back in the same form, so what addr() prints can be
// dialed. A malformed address fails with Other(EINVAL), "Invalid
// argument"; a name that does not resolve is NotFound.
//
// Waiting for a connection or for data parks the task, never its
// worker thread. A host name is looked up with the system's resolver,
// which blocks, on a thread of its own: the task parks for that too,
// and dial_until's stop channel ends the wait for a name server that
// does not answer.
//
//   let l = net.listen("127.0.0.1:8080")?
//   let conn = l.accept()?
//   let c = net.dial("example.com:80")?
//   let six = net.dial("[2001:db8::1]:80")?

import "context"
import "io"
import "strings"
import "time"

/// The host and the port of "host:port", as text, the host without the
/// brackets of an IPv6 address. None for what listen and dial refuse:
/// no colon, an IPv6 address without brackets, brackets around
/// something else, or a port that is not a number up to 65535. The
/// port may be empty, which listen takes as 0.
pub fn split_host_port(addr: string) -> Option[(string, string)] {
    mut host = ""
    mut port = ""
    if strings.starts_with(addr, "[") {
        let end = strings.index(addr, "]")?
        host = addr[1..end].copy()
        if end + 1 >= addr.len() || addr[end + 1] != ':' { return None }
        port = addr[end + 2..].copy()
        if !strings.contains(host, ":") { return None }
    } else {
        let colon = strings.last_index(addr, ":")?
        host = addr[..colon].copy()
        port = addr[colon + 1..].copy()
        if strings.contains(host, ":") { return None }
    }
    if strings.contains(host, "[") || strings.contains(host, "]") { return None }
    if port.len() > 5 { return None }
    mut n = 0
    for i in 0..port.len() {
        if port[i] < '0' || port[i] > '9' { return None }
        n = n * 10 + int(port[i] - '0')
    }
    if n > 65535 { return None }
    return Some((host, port))
}

/// "host:port" from its parts, with brackets around a host that holds
/// a colon, an IPv6 address: what listen and dial read.
pub fn join_host_port(host: string, port: int) -> string {
    if strings.contains(host, ":") { return f"[{host}]:{port}" }
    return f"{host}:{port}"
}

/// A listening TCP socket; closed when dropped.
@builtin @shareable
pub struct Listener { }

/// A TCP connection; closed when dropped.
@builtin @shareable
pub struct Conn { }

/// Listens on "host:port", or "[v6]:port". Port 0 picks a free port;
/// addr() tells which.
@builtin pub fn listen(addr: string) -> Result[Listener, io.Error]
/// Waits for a connection; one accepted watches the listener's stop
/// channel too. A connection that its peer gave up before it was
/// accepted is passed over, not reported. An error that is_temporary()
/// (the process is out of file descriptors, say) leaves the listener
/// as good as it was: accept_retry is the accept of a loop that should
/// outlive it.
@builtin pub fn (l: Listener) accept() -> Result[Conn, io.Error]

/// The pause before trying again after a temporary failure, given the
/// last one: 5 ms after none, then twice as long each time, a second
/// at most.
pub fn retry_pause(last: time.Duration) -> time.Duration {
    if last <= time.Duration(0) { return 5 * time.millisecond }
    if last >= time.second / 2 { return time.second }
    return last * 2
}

/// accept for a loop that serves until it is stopped: a temporary
/// failure (io.Error.is_temporary) is waited out, with the pauses of
/// retry_pause, and what is returned is a connection or the error that
/// ends the loop: Cancelled once the stop channel has fired, which is
/// noticed between two tries, or whatever says the listener is broken.
pub fn (l: Listener) accept_retry() -> Result[Conn, io.Error] {
    mut pause = time.Duration(0)
    loop {
        match l.accept() {
            Ok(c)  => return Ok(c)
            Err(e) => {
                if !e.is_temporary() { return Err(e) }
                pause = retry_pause(pause)
                time.sleep(pause)
            }
        }
    }
}
/// The address the listener is bound to, as "ip:port" with the real
/// port when 0 was asked for and an IPv6 address in brackets, so it
/// can be dialed as it is; "" if the system cannot tell.
@builtin pub fn (l: Listener) addr() -> string
/// From now on accept() fails with io.Error.Cancelled once stop
/// receives or closes; a context's done() is the usual channel.
@builtin pub fn (l: inout Listener) set_stop(stop: chan ())

/// Connects to "host:port", or "[v6]:port".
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
/// Ends this side's sending and keeps the connection: the peer reads
/// what was written and then the end, and what it still sends can be
/// read. A side that has said its last word while the peer is still
/// talking does this, reads until the peer is done, and closes: a
/// close over bytes nobody read makes the system reset the connection,
/// and a reset can destroy the last word on its way.
@builtin pub fn (c: Conn) close_write()
/// Closes the connection now instead of when it is dropped.
@builtin pub fn (c: own Conn) close()

/// A UDP socket; closed when dropped.
@builtin @shareable
pub struct Udp { }

/// Binds a UDP socket to "host:port" or "[v6]:port"; port 0 picks a
/// free one.
@builtin pub fn bind_udp(addr: string) -> Result[Udp, io.Error]
/// The address the socket is bound to, as "ip:port" with the real port
/// when 0 was asked for and an IPv6 address in brackets; "" if the
/// system cannot tell.
@builtin pub fn (u: Udp) addr() -> string
/// Sends one datagram to "host:port" or "[v6]:port".
@builtin pub fn (u: Udp) send_to(data: string, addr: string) -> Result[(), io.Error]
/// Receives one datagram of up to max bytes, with the sender's
/// "ip:port", in the form send_to takes; a longer datagram is cut. A
/// max of 0 is taken as 1: a datagram is always received.
@builtin pub fn (u: Udp) recv_from(max: size) -> Result[(string, string), io.Error]
/// Closes the socket now instead of when it is dropped.
@builtin pub fn (u: own Udp) close()
