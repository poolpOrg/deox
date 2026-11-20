// Children on pseudo-terminals: what they see (a terminal, its size),
// what comes back, the end of the output when they exit, a resize they
// are told of, and that nothing is left open behind them.

@build(os != "windows")

import "io"
import "os"
import "process"
import "strings"
import "term"
import "time"

fn sh(script: string) -> process.Command {
    var args = List[string]()
    args.push("-c")
    args.push(script.copy())
    return process.command("sh", args)
}

fn standard() -> term.Size {
    return term.Size{ rows: 24, cols: 80 }
}

// Reads until the output so far ends with what is wanted, or ends.
fn read_until(s: Session, seen: inout strbuf, want: string) -> Result[bool, io.Error] {
    loop {
        var have = strbuf()
        for i in 0..seen.len() { have.push_byte(seen.get(i) or 0) }
        if strings.contains(have.into_string(), want) { return Ok(true) }
        let chunk = s.read(4096)?
        if chunk.len() == 0 { return Ok(false) }
        seen.push(chunk)
    }
}

@test fn a_child_sees_a_terminal() -> Result[(), io.Error] {
    var s = start(sh("tty; stty size; read x; echo got:$x"), standard())?
    let name = s.slave_name()
    assert(strings.starts_with(name, "/dev/"), f"the slave is a device: {name}")
    var seen = strbuf()
    assert(read_until(s, &seen, "24 80\r\n")?, "the child says where it is and how large")
    s.write("hello\n")?
    let rest = s.read_all()?
    seen.push(rest)
    // The whole transcript: the terminal's name, its size, the echo of
    // what was typed, the answer; line breaks as a terminal sends them.
    let transcript = seen.into_string()
    assert(transcript == f"{name}\r\n24 80\r\nhello\r\ngot:hello\r\n", f"the transcript is {transcript}")
    assert(s.wait()? == 0, "and the child exits 0")
    assert(s.read(100)? == "", "after the end, the end again")
    return Ok(())
}

@test fn the_child_is_told_of_a_resize() -> Result[(), io.Error] {
    var s = start(sh("trap 'stty size; exit 3' WINCH; echo ready; while :; do sleep 0.02; done"), standard())?
    var seen = strbuf()
    assert(read_until(s, &seen, "ready\r\n")?, "the child is running")
    assert((s.size()?).rows == 24 && (s.size()?).cols == 80, "the size it was started with")
    s.resize(term.Size{ rows: 40, cols: 120 })?
    seen.push(s.read_all()?)
    assert(strings.contains(seen.into_string(), "40 120\r\n"), "SIGWINCH arrived and the new size is the terminal's")
    assert(s.wait()? == 3, "the child's own exit code")
    return Ok(())
}

@test fn output_ends_when_the_child_does() -> Result[(), io.Error] {
    var s = start(sh("printf 'a\\nb'; exit 7"), standard())?
    assert(s.read_all()? == "a\r\nb", "everything it wrote, then the end")
    assert(s.wait()? == 7, "its exit code")
    var quiet = start(sh("exit 0"), standard())?
    assert(quiet.read_all()? == "" && quiet.wait()? == 0, "a child that writes nothing")
    var long = start(sh("sleep 100"), standard())?
    long.hangup()?
    assert(long.wait()? == 129, "a hangup ends it with SIGHUP")
    var stubborn = start(sh("trap '' HUP; sleep 100"), standard())?
    time.sleep(time.milliseconds(50))
    stubborn.kill()?
    assert(stubborn.wait()? == 137, "and a kill with SIGKILL")
    return Ok(())
}

@test fn a_command_that_cannot_run_is_an_error() {
    match start(process.command("no-such-program-anywhere", List[string]()), standard()) {
        Err(NotFound) => { }
        Err(e)        => panic(f"want not found, got {e.message()}")
        Ok(_)         => panic("want an error")
    }
    var c = sh("pwd")
    c.dir = "/no/such/directory"
    match start(c, standard()) {
        Err(NotFound) => { }
        _             => panic("a directory that is not there")
    }
}

@test fn directory_and_environment() -> Result[(), io.Error] {
    var c = sh("pwd; echo $PTY_TEST_VALUE")
    c.dir = "/"
    c.env.push("PTY_TEST_VALUE=forty two")
    var s = start(c, standard())?
    assert(s.read_all()? == "/\r\nforty two\r\n", "the command's directory and environment")
    discard s.wait()?
    return Ok(())
}

@test fn a_master_alone() -> Result[(), io.Error] {
    let m = open()?
    assert(strings.starts_with(m.slave_name(), "/dev/"), "it knows its slave")
    m.resize(term.Size{ rows: 10, cols: 20 })?
    let s = m.size()?
    assert(s.rows == 10 && s.cols == 20, "a size set is the size read")
    // The slave opened by path is a terminal, and of the size the
    // master gives it while it is open: macOS forgets the size of a
    // terminal nobody has open, so the size is set again with the
    // slave there (a child's is set as it starts).
    let tty = os.open(m.slave_name())?
    m.resize(term.Size{ rows: 10, cols: 20 })?
    assert(term.is_terminal(tty) && (term.size(tty)?).cols == 20, "the slave end")
    return Ok(())
}

@test fn a_read_can_be_stopped() -> Result[(), io.Error] {
    var s = start(sh("sleep 100"), standard())?
    let stop = chan ()()
    s.set_stop(stop.copy())
    let closer = stop.copy()
    spawn fn() {
        time.sleep(time.milliseconds(30))
        close(closer)
    }
    match s.read(100) {
        Err(Cancelled) => { }
        _              => panic("want the read cancelled")
    }
    return Ok(())
}

fn open_descriptors() -> size {
    let names = os.list_dir("/proc/self/fd") or return 0
    return names.len()
}

@test fn nothing_is_left_open() -> Result[(), io.Error] {
    if open_descriptors() == 0 {
        print("no /proc/self/fd here: descriptors are not counted")
        return Ok(())
    }
    // Once before counting: the first start may open what stays open.
    var first = start(sh("exit 0"), standard())?
    discard first.read_all()?
    discard first.wait()?
    let before = open_descriptors()
    for i in 0..200 {
        var s = start(sh("echo x"), standard())?
        if i % 2 == 0 {
            assert(s.read_all()? == "x\r\n", "each one runs")
            assert(s.wait()? == 0, "and exits")
        }
        // The odd ones are dropped unread and unwaited: the drop hangs
        // up, kills and reaps.
    }
    let after = open_descriptors()
    assert(after == before, f"{before} descriptors before 200 sessions, {after} after")
    return Ok(())
}
