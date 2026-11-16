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
