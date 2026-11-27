@build(os == "windows")

// The directory and the environment of a child, asked of cmd.exe, which
// every Windows has; and a signal, which on Windows a program can send
// only to itself and have arrive on a channel.

import "os"
import "strings"

@test fn directory_and_environment() -> Result[(), Error] {
    mut args = List[string]()
    args.push("/c")
    args.push("cd & echo %ALJUNA_TEST_VAR%")
    mut c = command("cmd.exe", args)
    c.dir = os.temp_dir()
    c.env.push("ALJUNA_TEST_VAR=forty-two")
    let out = c.run()?
    let lines = strings.split(strings.trim_space(out.stdout), "\n")
    assert(lines.len() == 2, out.stdout)
    assert(strings.trim_space(lines.get(1) or "") == "forty-two", out.stdout)
    let there = os.stat(strings.trim_space(lines.get(0) or ""))?
    let wanted = os.stat(os.temp_dir())?
    assert(there.is_dir && wanted.is_dir && there.inode == wanted.inode, "ran in the temporary directory")
    return Ok(())
}

@test fn a_signal_to_oneself_arrives_on_the_channel() -> Result[(), Error] {
    let ch = os.notify(os.Signal.Interrupt)
    os.kill(os.pid(), os.Signal.Interrupt)?
    let got = <-ch or panic("the channel closed")
    assert(got == os.Signal.Interrupt, "the signal arrived")
    return Ok(())
}

@test fn a_batch_file_is_not_run() -> Result[(), Error] {
    let path = os.temp_dir() + f"/aljuna_process_{os.pid()}.bat"
    os.write_file(path, "@echo off\r\necho ran\r\n")?
    match run(path, List[string]()) {
        Ok(out) => panic(f"a batch file ran: {out.stdout}")
        Err(_)  => { }
    }
    os.remove(path)?
    return Ok(())
}
