// What is and is not a terminal, sizes, the raw-mode guard and the
// escape sequences, on a pseudo-terminal made for the test. A program
// that reads a password and one that panics in raw mode run from
// internal/cgen, each on a terminal of its own.

@build(os != "windows")

import "io"
import "os"
import "process"
import "pty"
import "time"

@test fn what_is_a_terminal() -> Result[(), io.Error] {
    let path = f"{os.temp_dir()}/aljuna-term-{os.pid()}"
    os.write_file(path, "not a terminal")?
    let file = os.open(path)?
    assert(!is_terminal(file), "a file is not")
    assert(!colors(file), "and is not coloured")
    match size(file) {
        Ok(_)  => panic("a file has no size in rows and columns")
        Err(_) => { }
    }
    match make_raw(file) {
        Ok(_)  => panic("nor a raw mode")
        Err(_) => { }
    }
    os.remove(path)?
    let m = pty.open()?
    let tty = os.open(m.slave_name())?
    assert(is_terminal(tty) && fd(tty) > 2, "the slave end of a pseudo-terminal is")
    set_size(tty, Size{ rows: 30, cols: 100 })?
    let s = size(tty)?
    assert(s.rows == 30 && s.cols == 100, "and has the size it was given")
    match set_size(tty, Size{ rows: -1, cols: 100000 }) {
        Ok(_)  => panic("a size that fits no terminal")
        Err(_) => { }
    }
    return Ok(())
}

// Where two readings of a terminal's settings differ, for the message
// of a test that fails on a system this was not written on.
fn differ(a: string, b: string) -> string {
    if a.len() != b.len() { return f"{a.len()} bytes and {b.len()}" }
    var out = strbuf()
    for i in 0..a.len() {
        if a[i] != b[i] { out.push(f" byte {i}: {a[i]:02x} became {b[i]:02x};") }
    }
    return out.into_string()
}

@test fn raw_mode_is_given_back() -> Result[(), io.Error] {
    let m = pty.open()?
    let name = m.slave_name()
    let tty = os.open(name)?
    let before = rt_get_attrs(fd(tty))?
    if true {
        let raw = make_raw(os.open(name)?)?
        assert(rt_get_attrs(fd(tty))? != before, "raw mode changes the settings")
        assert(raw.active, "while the guard lives")
    }
    let restored = rt_get_attrs(fd(tty))?
    assert(restored == before, f"the end of the scope restores them: {differ(before, restored)}")
    let again = make_raw(os.open(name)?)?
    again.restore()?
    assert(rt_get_attrs(fd(tty))? == before, "and so does restore")
    assert(leaves_early(os.open(name)?) && rt_get_attrs(fd(tty))? == before, "and an early return")
    rt_set_echo(fd(tty), false)?
    assert(rt_get_attrs(fd(tty))? != before, "echo off is a change")
    rt_set_echo(fd(tty), true)?
    assert(rt_get_attrs(fd(tty))? == before, "and echo on undoes it")
    return Ok(())
}

fn leaves_early(tty: own os.File) -> bool {
    let raw = make_raw(tty) or return false
    if raw.active { return true }
    return false
}

@test fn keys_arrive_as_typed_in_raw_mode() -> Result[(), io.Error] {
    let m = pty.open()?
    let raw = make_raw(os.open(m.slave_name())?)?
    m.write("a")?
    assert(raw.read(8)? == "a", "one key, without waiting for Enter")
    m.write("\x03")?
    assert(raw.read(8)? == "\x03", "Ctrl-C is a byte")
    return Ok(())
}

@test fn a_window_change_is_heard() -> Result[(), io.Error] {
    let changes = window_changes()
    var args = List[string]()
    args.push("-WINCH")
    args.push(f"{os.pid()}")
    discard process.command("kill", args).run()?
    select {
        case <-changes:
            discard 0
        case <-time.after(time.seconds(5)):
            panic("no SIGWINCH in five seconds")
    }
    return Ok(())
}

@test fn escape_sequences() {
    assert(fg(Color.Red) == "\x1b[31m" && fg(Color.BrightWhite) == "\x1b[97m" && bg(Color.Blue) == "\x1b[44m" && bg(Color.BrightBlack) == "\x1b[100m", "colours")
    assert(paint("x", Color.Green, true) == "\x1b[32mx\x1b[0m" && paint("x", Color.Green, false) == "x", "painted only when asked")
    assert(bold() == "\x1b[1m" && underline() == "\x1b[4m" && reset() == "\x1b[0m", "styles")
    assert(move_to(3, 7) == "\x1b[3;7H" && up(2) == "\x1b[2A" && down(1) == "\x1b[1B" && right(5) == "\x1b[5C" && left(9) == "\x1b[9D", "the cursor")
    assert(clear_screen() == "\x1b[2J\x1b[H" && clear_line() == "\x1b[2K\r" && hide_cursor() == "\x1b[?25l" && show_cursor() == "\x1b[?25h", "clearing")
}
