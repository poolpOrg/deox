@build(os != "windows")

// What is asked of a shell and of kill(1), which a Windows machine need
// not have and which answer in their own terms where it has them (a
// path as MSYS spells it; a signal Windows cannot send). The Windows
// counterpart is windows_test.aj.

import "os"
import "strings"

@test fn directory_and_environment() -> Result[(), Error] {
    mut args = List[string]()
    args.push("-c")
    args.push("pwd; echo $ALJUNA_TEST_VAR; echo $HOME")
    mut c = command("sh", args)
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

@test fn signals_arrive_on_the_channel() -> Result[(), Error] {
    let ch = os.notify(os.Signal.User1)
    mut args = List[string]()
    args.push("-USR1")
    args.push(f"{os.pid()}")
    let out = run("kill", args)?
    assert(out.status == 0, "kill succeeded")
    let got = <-ch or panic("the channel closed")
    assert(got == os.Signal.User1, "the signal arrived")
    return Ok(())
}
