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

@test fn directories() -> Result[(), Error] {
    let root = temp_dir() + "/aljuna_os_dirs"
    remove_all(root)?
    mkdir_all(root + "/a/b")?
    write_file(root + "/a/one.txt", "1")?
    write_file(root + "/a/b/two.txt", "22")?
    let names = list_dir(root + "/a")?
    assert(names.len() == 2 && (names.get(0) or "") == "b" && (names.get(1) or "") == "one.txt", "sorted names")
    let info = stat(root + "/a/b/two.txt")?
    assert(info.is_file && !info.is_dir && info.size == 2, "stat of a file")
    assert(stat(root + "/a")?.is_dir, "stat of a directory")
    assert(info.modified > 1600000000000000000, "modification time is after 2020")
    rename(root + "/a/one.txt", root + "/a/b/moved.txt")?
    assert(!exists(root + "/a/one.txt") && exists(root + "/a/b/moved.txt"), "renamed")
    assert(read_file(root + "/a/b/moved.txt")? == "1", "content survives the rename")
    mkdir(root + "/a")?
    remove_all(root)?
    assert(!exists(root), "removed recursively")
    assert(cwd().len() > 0, "cwd")
    return Ok(())
}
