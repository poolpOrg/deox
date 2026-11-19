@build(os != "windows")

// The CPU profile is taken with a signal that interrupts each thread
// (SIGPROF), which Windows has not: there the functions say so
// (windows_test.aj).

import "os"

@test fn cpu_profile_of_a_window() -> Result[(), string] {
    // A run that is itself being profiled has its one profile taken.
    if let Some(_) = os.env("ALJUNA_CPUPROFILE") { return Ok(()) }
    match stop_cpu_profile() {
        Ok(_)  => { }
        Err(e) => return Err("stopping when nothing was started is an error")
    }
    match start_cpu_profile("/nonexistent-directory/cpu.prof") {
        Ok(_)  => return Err("a profile was started into a file that cannot be created")
        Err(e) => { }
    }
    let path = f"{os.temp_dir()}/aljuna-runtime-test-{os.pid()}.prof"
    match start_cpu_profile(path) {
        Ok(_)  => { }
        Err(e) => return Err(f"cannot start a profile into {path}")
    }
    match start_cpu_profile(path) {
        Ok(_)  => return Err("a second profile was started while the first was being taken")
        Err(e) => { }
    }
    assert(burn(20000000) >= 0, "work to sample")
    match stop_cpu_profile() {
        Ok(_)  => { }
        Err(e) => return Err("the profile could not be written")
    }
    let data = os.read_file(path) or ""
    let removed = os.remove(path)
    // A pprof profile opens with its first sample type: field 1, a
    // message.
    assert(data.len() > 16 && data[0] == 10, f"{data.len()} bytes written, not a profile")
    match removed {
        Ok(_)  => return Ok(())
        Err(e) => return Err("the profile was not where it was written")
    }
}
