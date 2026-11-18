import "strings"

@test fn file_round_trip() -> Result[(), Error] {
    let tmp = env("TMPDIR") or "/tmp"
    let path = tmp + "/aljuna_os_test.txt"
    write_file(path, "one\ntwo\n")?
    let text = read_file(path)?
    assert(text == "one\ntwo\n", "read back what was written")
    let f = open(path)?
    let again = f.read_all()?
    assert(strings.trim_space(again) == "one\ntwo", "read through a File")
    remove(path)?
    match read_file(path) {
        Ok(_)  => panic("the file should be gone")
        Err(_) => { }
    }
    return Ok(())
}

@test fn environment() {
    match env("ALJUNA_SURELY_UNSET_VARIABLE") {
        Some(v) => panic(f"unexpected value {v}")
        None    => { }
    }
}
