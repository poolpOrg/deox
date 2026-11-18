import "io"
import "os"

@test fn run_captures_output_and_status() -> Result[(), Error] {
    var args = List[string]()
    args.push("hello")
    let out = run("echo", args)?
    assert(out.status == 0 && out.stdout == "hello\n" && out.stderr == "", f"echo gave {out.status} {out.stdout}")
    var sh = List[string]()
    sh.push("-c")
    sh.push("echo oops 1>&2; exit 3")
    let failed = run("sh", sh)?
    assert(failed.status == 3 && failed.stderr == "oops\n" && failed.stdout == "", f"sh gave {failed.status} {failed.stderr}")
    return Ok(())
}

@test fn missing_command_is_an_error() {
    match run("aljuna-surely-missing-command", List[string]()) {
        Ok(out) => assert(out.status != 0, "a missing command cannot succeed")
        Err(_)  => { }
    }
}

@test fn spawn_and_talk() -> Result[(), Error] {
    var child = start("cat", List[string]())?
    assert(child.pid() > 0, "has a pid")
    let input = child.stdin()
    input.write("first line\nsecond\n")?
    input.close()
    var r = io.buffered(child.stdout())
    assert((r.read_line()? or "") == "first line", "first line back")
    assert((r.read_line()? or "") == "second", "second line back")
    assert((r.read_line()? or "end") == "end", "then the end")
    assert(child.wait()? == 0, "cat exits cleanly")
    return Ok(())
}

@test fn kill_ends_the_child() -> Result[(), Error] {
    var args = List[string]()
    args.push("30")
    let child = start("sleep", args)?
    child.kill()?
    let status = child.wait()?
    assert(status == 128 + 9, f"status {status}")
    return Ok(())
}

@test fn signals_arrive_on_the_channel() -> Result[(), Error] {
    let ch = os.notify(os.Signal.User1)
    var args = List[string]()
    args.push("-USR1")
    args.push(f"{os.pid()}")
    let out = run("kill", args)?
    assert(out.status == 0, "kill succeeded")
    let got = <-ch or panic("the channel closed")
    assert(got == os.Signal.User1, "the signal arrived")
    return Ok(())
}
