// The terminal a program runs in: whether there is one, its size, raw
// mode, a password read without echo, and the few escape sequences
// that colour text and move the cursor.
//
//   if term.is_terminal(os.stdout()) { ... }
//   let size = term.size(os.stdout())?           // rows and columns
//   let raw = term.make_raw(os.stdin())?         // restored when raw is dropped
//   let key = raw.read(8)?
//   let secret = term.read_password("Password: ")?
//   print(term.paint("failed", term.Color.Red, term.colors(os.stdout())))
//
// Raw mode is held by a guard: the terminal goes back to what it was
// when the guard is dropped, at the end of its scope, on an early
// return and on a panic, so a program that dies does not leave the
// user's shell without echo.
//
// POSIX terminals only. On a system without them every call that
// needs one returns an error, is_terminal is false, and the escape
// sequences are still the ANSI ones.

import "io"
import "os"
import "strings"

/// The descriptor number of a file, as the system knows it.
@builtin pub fn fd(f: os.File) -> int

@builtin fn rt_isatty(fd: int) -> bool
@builtin fn rt_get_size(fd: int) -> Result[int, io.Error]
@builtin fn rt_set_size(fd: int, rows: int, cols: int) -> Result[(), io.Error]
@builtin fn rt_get_attrs(fd: int) -> Result[string, io.Error]
@builtin fn rt_set_attrs(fd: int, saved: string) -> Result[(), io.Error]
@builtin fn rt_make_raw(fd: int) -> Result[(), io.Error]
@builtin fn rt_set_echo(fd: int, on: bool) -> Result[(), io.Error]

/// Whether the file is a terminal, and not a pipe or a file a program
/// was redirected to.
pub fn is_terminal(f: os.File) -> bool {
    return rt_isatty(fd(f))
}

/// The size of a terminal in characters.
pub struct Size {
    /// Lines.
    pub rows: int
    /// Columns.
    pub cols: int
}

/// The size of the terminal the file is; an error when it is none.
pub fn size(f: os.File) -> Result[Size, io.Error] {
    let packed = rt_get_size(fd(f))?
    return Ok(Size{ rows: packed >> 16, cols: packed & 0xFFFF })
}

/// Sets the size of the terminal the file is. The programs in its
/// foreground are told by SIGWINCH. This is for the master end of a
/// pseudo-terminal (std/pty): a real terminal's size is its window's.
pub fn set_size(f: os.File, s: Size) -> Result[(), io.Error] {
    return rt_set_size(fd(f), s.rows, s.cols)
}

/// A channel that receives a value each time the window of the
/// program's terminal changes size (SIGWINCH): read `size` again when
/// it does. Changes that arrive while sixteen are waiting are dropped,
/// which loses nothing: the size read is the current one.
@builtin pub fn window_changes() -> chan u32

/// A terminal in raw mode, until dropped. It holds the file it was
/// made from, and is how the program reads keys meanwhile.
pub struct Raw {
    file: os.File
    saved: string
    active: bool
}

fn (r: own Raw) drop() {
    if r.active { discard rt_set_attrs(fd(r.file), r.saved) }
}

/// Puts the terminal in raw mode: each key arrives as it is typed,
/// without echo, without line editing, and Ctrl-C is a byte, not a
/// signal. The settings it had come back when the result is dropped,
/// or restored. The file is kept by the result, which reads and
/// writes it: `term.make_raw(os.stdin())?`. An error when the file is
/// not a terminal.
pub fn make_raw(f: own os.File) -> Result[Raw, io.Error] {
    let saved = rt_get_attrs(fd(f))?
    let n = fd(f)
    // The guard exists before the change: a failure half way restores.
    let guard = Raw{ file: f, saved: saved, active: true }
    rt_make_raw(n)?
    return Ok(guard)
}

/// Up to max bytes typed at the terminal, as they come: one key is
/// one or a few bytes.
pub fn (r: Raw) read(max: size) -> Result[string, io.Error] {
    return r.file.read(max)
}

/// Writes to the terminal. In raw mode a line break is only a line
/// feed: write "\r\n" to start a line.
pub fn (r: Raw) write(data: string) -> Result[(), io.Error] {
    return r.file.write(data)
}

/// Puts the terminal back as it was, now, and says whether that
/// worked; dropping the Raw does the same without saying.
pub fn (r: own Raw) restore() -> Result[(), io.Error] {
    var done = r
    done.active = false
    return rt_set_attrs(fd(done.file), done.saved)
}

// Echo turned off on a descriptor, until dropped.
struct Silenced {
    fd: int
    saved: string
}

fn (s: own Silenced) drop() {
    discard rt_set_attrs(s.fd, s.saved)
}

/// Writes the prompt to standard error and reads a line from standard
/// input with echo off, so what is typed does not show; the line is
/// returned without its line break. Echo comes back whatever happens.
/// When standard input is not a terminal the line is read all the
/// same, as a password piped in.
pub fn read_password(prompt: string) -> Result[string, io.Error] {
    let input = os.stdin()
    let n = fd(input)
    if !rt_isatty(n) {
        os.stderr().write(prompt)?
        return read_line(input)
    }
    let saved = rt_get_attrs(n)?
    // Declared after input, so dropped before it: the descriptor is
    // still open when echo is put back.
    let quiet = Silenced{ fd: n, saved: saved }
    // Echo goes off before the prompt shows: what is typed the moment
    // it appears must not show either.
    rt_set_echo(n, false)?
    os.stderr().write(prompt)?
    let line = read_line(input)
    // The user's Enter was not echoed either.
    discard os.stderr().write("\n")
    return line
}

// One line from f, a byte at a time so that nothing past it is taken.
fn read_line(f: os.File) -> Result[string, io.Error] {
    var sb = strbuf()
    loop {
        let b = f.read(1)?
        if b.len() == 0 || b[0] == '\n' { break }
        sb.push_byte(b[0])
    }
    var line = sb.into_string()
    if strings.ends_with(line, "\r") { line = line[..line.len() - 1].copy() }
    return Ok(line)
}

// ---------------------------------------------------------------------
// Escape sequences

/// The eight colours every terminal has, and their bright forms.
pub enum Color {
    Black
    Red
    Green
    Yellow
    Blue
    Magenta
    Cyan
    White
    BrightBlack
    BrightRed
    BrightGreen
    BrightYellow
    BrightBlue
    BrightMagenta
    BrightCyan
    BrightWhite
}

/// Whether text written to the file should be coloured: it is a
/// terminal, the environment does not say NO_COLOR (no-color.org: set
/// to anything but the empty string), and TERM is not "dumb".
pub fn colors(f: os.File) -> bool {
    if !is_terminal(f) { return false }
    if (os.env("NO_COLOR") or "").len() > 0 { return false }
    return (os.env("TERM") or "") != "dumb"
}

/// The sequence that sets the colour of the text that follows.
pub fn fg(c: Color) -> string {
    let n = int(c)
    if n < 8 { return f"\x1b[{30 + n}m" }
    return f"\x1b[{90 + n - 8}m"
}

/// The sequence that sets the colour behind the text that follows.
pub fn bg(c: Color) -> string {
    let n = int(c)
    if n < 8 { return f"\x1b[{40 + n}m" }
    return f"\x1b[{100 + n - 8}m"
}

/// The sequence for bold text.
pub fn bold() -> string { return "\x1b[1m" }

/// The sequence for underlined text.
pub fn underline() -> string { return "\x1b[4m" }

/// The sequence that ends every colour and style.
pub fn reset() -> string { return "\x1b[0m" }

/// text in the colour, when enabled is true; text as it is otherwise.
/// Pass `colors(os.stdout())` so that output piped to a file, or read
/// by someone who set NO_COLOR, stays plain.
pub fn paint(text: string, c: Color, enabled: bool) -> string {
    if !enabled { return text.copy() }
    return fg(c) + text + reset()
}

/// The sequence that moves the cursor to a row and a column, both
/// counted from 1 at the top left.
pub fn move_to(row: int, col: int) -> string {
    return f"\x1b[{row};{col}H"
}

/// The sequence that moves the cursor up n lines.
pub fn up(n: int) -> string { return f"\x1b[{n}A" }

/// The sequence that moves the cursor down n lines.
pub fn down(n: int) -> string { return f"\x1b[{n}B" }

/// The sequence that moves the cursor right n columns.
pub fn right(n: int) -> string { return f"\x1b[{n}C" }

/// The sequence that moves the cursor left n columns.
pub fn left(n: int) -> string { return f"\x1b[{n}D" }

/// The sequence that clears the screen and moves the cursor to the top
/// left.
pub fn clear_screen() -> string { return "\x1b[2J\x1b[H" }

/// The sequence that clears the line the cursor is on and moves the
/// cursor to its start.
pub fn clear_line() -> string { return "\x1b[2K\r" }

/// The sequence that hides the cursor.
pub fn hide_cursor() -> string { return "\x1b[?25l" }

/// The sequence that shows the cursor again.
pub fn show_cursor() -> string { return "\x1b[?25h" }
