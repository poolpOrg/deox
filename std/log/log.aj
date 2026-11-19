// Logging: lines with a level, a time and a prefix, to stderr through
// the package's functions or to any io.Writer through a Logger.
//
//   log.info("listening on :8080")
//   log.set_level(log.Level.Debug)
//   var l = log.new(file, "worker")
//   l.warn("retrying")
import "io"
import "time"

/// How much a line matters, least first. A logger drops the lines below
/// the level it is set to.
pub enum Level {
    /// Detail for whoever is debugging; dropped unless asked for.
    Debug
    /// What the program is doing, in normal running.
    Info
    /// Something is off, and the program carries on.
    Warn
    /// Something failed.
    Error
}

/// The level's rank: Debug is 0, Error 3.
pub fn (l: Level) rank() -> int {
    return match l {
        Debug => 0
        Info  => 1
        Warn  => 2
        Error => 3
    }
}

/// The level in capitals, as a line shows it: "DEBUG", "INFO", "WARN",
/// "ERROR".
pub fn (l: Level) name() -> string {
    return match l {
        Debug => "DEBUG"
        Info  => "INFO"
        Warn  => "WARN"
        Error => "ERROR"
    }
}

/// One line: the time in RFC 3339 when stamped, the level, the prefix
/// and the message.
pub fn format(level: Level, prefix: string, msg: string, stamped: bool) -> string {
    var sb = strbuf()
    if stamped {
        sb.push(time.now_utc().format())
        sb.push(" ")
    }
    sb.push(level.name())
    sb.push(" ")
    if prefix.len() > 0 {
        sb.push(prefix)
        sb.push(": ")
    }
    sb.push(msg)
    sb.push("\n")
    return sb.into_string()
}

/// A logger over a Writer: lines below its level are dropped.
pub struct Logger[W: io.Writer] {
    /// Where the lines go.
    pub dst: W
    /// Printed after the level, followed by a colon; nothing when empty.
    pub prefix: string
    /// The lowest level written.
    pub level: Level
    /// Whether a line starts with the UTC time in RFC 3339.
    pub stamped: bool
}

/// A logger writing to w at Info and above, stamped.
pub fn new[W: io.Writer](w: own W, prefix: string) -> Logger[W] {
    return Logger[W]{ dst: w, prefix: prefix.copy(), level: Level.Info, stamped: true }
}

/// Writes the line when level is at or above the logger's. A failed
/// write is dropped: a log has nowhere to report one.
pub fn (l: inout Logger[W]) log(level: Level, msg: string) {
    if level.rank() < l.level.rank() { return }
    discard l.dst.write(format(level, l.prefix, msg, l.stamped))
}

/// Logs msg at Debug.
pub fn (l: inout Logger[W]) debug(msg: string) { l.log(Level.Debug, msg) }
/// Logs msg at Info.
pub fn (l: inout Logger[W]) info(msg: string) { l.log(Level.Info, msg) }
/// Logs msg at Warn.
pub fn (l: inout Logger[W]) warn(msg: string) { l.log(Level.Warn, msg) }
/// Logs msg at Error.
pub fn (l: inout Logger[W]) error(msg: string) { l.log(Level.Error, msg) }

// The default logger: stderr, Info and above, stamped, no prefix.
var threshold = 1
var stamps = true

/// Sets the level the package's functions log from.
pub fn set_level(level: Level) {
    threshold = level.rank()
}

/// Whether the package's functions stamp lines with the time.
pub fn set_stamped(on: bool) {
    stamps = on
}

/// Writes a line to stderr when level is at or above the package's.
/// The line goes to the descriptor itself, in one write: nothing is
/// opened for it, so it is not lost when the process has run out of
/// file descriptors, which is when a server has most to say.
pub fn log(level: Level, msg: string) {
    if level.rank() < threshold { return }
    let line = format(level, "", msg, stamps)
    // eprint ends the line itself.
    eprint(line[0..line.len() - 1])
}

/// Logs msg to stderr at Debug, which the package drops until
/// set_level(Level.Debug).
pub fn debug(msg: string) { log(Level.Debug, msg) }
/// Logs msg to stderr at Info.
pub fn info(msg: string) { log(Level.Info, msg) }
/// Logs msg to stderr at Warn.
pub fn warn(msg: string) { log(Level.Warn, msg) }
/// Logs msg to stderr at Error. It does not exit or panic.
pub fn error(msg: string) { log(Level.Error, msg) }
