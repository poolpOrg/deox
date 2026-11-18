import "io"

/// A listening TCP socket; closed when dropped.
@builtin @shareable
pub struct Listener { }

/// A TCP connection; closed when dropped.
@builtin @shareable
pub struct Conn { }

/// Listens on "host:port". Port 0 picks a free port; addr() tells which.
@builtin pub fn listen(addr: string) -> Result[Listener, io.Error]
@builtin pub fn (l: Listener) accept() -> Result[Conn, io.Error]
@builtin pub fn (l: Listener) addr() -> string

/// Connects to "host:port".
@builtin pub fn dial(addr: string) -> Result[Conn, io.Error]

/// Reads up to max bytes; an empty string means the peer closed.
@builtin pub fn (c: Conn) read(max: size) -> Result[string, io.Error]
@builtin pub fn (c: Conn) write(data: string) -> Result[(), io.Error]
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
