@build(os == "windows")

// Profiling is not ported to Windows: starting and stopping a profile
// say "not supported", and nothing is written.

import "os"

@test fn profiling_is_not_supported() {
    let path = f"{os.temp_dir()}/aljuna-runtime-test-{os.pid()}.prof"
    match start_cpu_profile(path) {
        Ok(_)  => panic("a CPU profile was started")
        Err(_) => { }
    }
    match stop_cpu_profile() {
        Ok(_)  => panic("a CPU profile was stopped")
        Err(_) => { }
    }
    assert(!os.exists(path), "nothing was written")
}
