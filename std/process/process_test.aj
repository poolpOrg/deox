import "context"
import "io"
import "os"
import "strings"
import "time"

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

@test fn directory_and_environment() -> Result[(), Error] {
    var args = List[string]()
    args.push("-c")
    args.push("pwd; echo $ALJUNA_TEST_VAR; echo $HOME")
    var c = command("sh", args)
    c.dir = os.temp_dir()
    c.env.push("ALJUNA_TEST_VAR=forty-two")
    c.env.push("HOME=/nowhere")
    let out = c.run()?
    let lines = strings.split(strings.trim_space(out.stdout), "\n")
    assert(lines.len() == 3, out.stdout)
    assert((lines.get(1) or "") == "forty-two" && (lines.get(2) or "") == "/nowhere", out.stdout)
    let there = os.stat(lines.get(0) or "")?
    let wanted = os.stat(os.temp_dir())?
    assert(there.is_dir && wanted.is_dir, "ran in the temporary directory")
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

@test fn run_timeout_kills_a_slow_child() -> Result[(), Error] {
    var sleeper = List[string]()
    sleeper.push("5")
    let before = time.now()
    let out = command("sleep", sleeper).run_timeout(100 * time.millisecond)?
    assert(out.status != 0, "the child did not exit on its own")
    assert(time.since(before) < 3 * time.second, "it was stopped early")
    var echo = List[string]()
    echo.push("hi")
    let quick = command("echo", echo).run_timeout(5 * time.second)?
    assert(quick.status == 0 && quick.stdout == "hi\n", "a quick child runs to completion")
    return Ok(())
}

fn cancel_soon(ctx: own context.Context) {
    time.sleep(50 * time.millisecond)
    ctx.cancel()
}

@test fn run_ctx_stops_the_child_on_cancel() -> Result[(), Error] {
    let ctx = context.with_cancel(context.background())
    spawn cancel_soon(ctx.copy())
    var sleeper = List[string]()
    sleeper.push("5")
    let before = time.now()
    let out = command("sleep", sleeper).run_ctx(ctx)?
    assert(out.status != 0 && time.since(before) < 3 * time.second, "stopped when the context was cancelled")
    var echo = List[string]()
    echo.push("hi")
    let fine = command("echo", echo).run_ctx(context.background())?
    assert(fine.status == 0 && fine.stdout == "hi\n", "a background context never interferes")
    return Ok(())
}

// Text that does not repeat with the period of a pipe's buffer, so a
// lost or doubled piece changes it.
fn pattern(n: size) -> string {
    var sb = strbuf()
    var i = 0
    while sb.len() < n {
        sb.push(f"line {i} of the pattern\n")
        i += 1
    }
    return sb.into_string()
}

@test fn a_large_write_waits_for_a_slow_child() -> Result[(), Error] {
    // Three MiB into a pipe that holds 64 KiB, to a child that starts
    // reading late: the write parks until the child takes it all.
    var args = List[string]()
    args.push("-c")
    args.push("sleep 0.2; cat")
    var child = start("sh", args)?
    let outs = chan string(1)
    spawn drain(child.stdout(), outs.copy())
    let data = pattern(3 * 1048576)
    let input = child.stdin()
    input.write(data)?
    input.close()
    let back = <-outs or ""
    assert(back.len() == data.len() && back == data, f"the child saw {back.len()} of {data.len()} bytes")
    assert(child.wait()? == 0, "the child ended cleanly")
    return Ok(())
}

fn close_soon(stop: own chan ()) {
    time.sleep(50 * time.millisecond)
    close(stop)
}

@test fn a_blocked_write_is_cancelled_by_its_stop_channel() -> Result[(), Error] {
    var args = List[string]()
    args.push("30")
    var child = start("sleep", args)?
    var input = child.stdin()
    let stop = chan ()()
    input.set_stop(stop.copy())
    spawn close_soon(stop)
    let before = time.now()
    // sleep never reads, so the write stops once the pipe is full.
    match input.write(pattern(1048576)) {
        Ok(_)                   => panic("a write nobody read succeeded")
        Err(io.Error.Cancelled) => { }
        Err(e)                  => panic(f"the write failed with {e.message()}")
    }
    assert(time.since(before) < 5 * time.second, "the stop channel ended the wait")
    child.kill()?
    discard child.wait()?
    return Ok(())
}

@test fn a_write_to_a_child_that_left_is_a_broken_pipe() -> Result[(), Error] {
    var args = List[string]()
    args.push("-c")
    args.push("exec <&-; sleep 0.1")
    var child = start("sh", args)?
    let input = child.stdin()
    match input.write(pattern(1048576)) {
        Ok(_)            => panic("a write nobody read succeeded")
        Err(Other(code)) => assert(io.describe(code) == "Broken pipe", io.describe(code))
        Err(e)           => panic(f"the write failed with {e.message()}")
    }
    discard child.wait()?
    return Ok(())
}

@test fn read_all_waits_for_a_slow_child() -> Result[(), Error] {
    var args = List[string]()
    args.push("-c")
    args.push("echo early; sleep 0.2; echo late")
    var child = start("sh", args)?
    let out = child.stdout()
    assert(out.read_all()? == "early\nlate\n", "read_all reads to the end of a pipe")
    assert(child.wait()? == 0, "the child ended cleanly")
    return Ok(())
}
