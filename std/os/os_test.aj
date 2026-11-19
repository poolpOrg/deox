import "strings"

@test fn file_round_trip() -> Result[(), Error] {
    let tmp = env("TMPDIR") or "/tmp"
    let path = tmp + f"/aljuna_os_test_{pid()}.txt"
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

@test fn walks_copies_lines_and_globs() -> Result[(), io.Error] {
    let root = (env("TMPDIR") or "/tmp") + f"/aljuna_os_walk_{pid()}"
    discard remove_all(root)
    mkdir_all(root + "/sub/deep")?
    write_file(root + "/a.txt", "one\ntwo\n")?
    write_file(root + "/sub/b.log", "x")?
    write_file(root + "/sub/deep/c.txt", "")?
    let n = copy_file(root + "/a.txt", root + "/c.txt")?
    assert(n == 8 && read_file(root + "/c.txt")? == "one\ntwo\n", "copied the whole file")
    assert(is_dir(root + "/sub") && !is_dir(root + "/a.txt"), "is_dir")
    assert(is_file(root + "/a.txt") && !is_file(root + "/sub") && !is_file(root + "/nope"), "is_file")
    let all = walk(root)?
    assert(all.len() == 6, f"walk found {all.len()} entries")
    assert((all.get(0) or "") == root + "/a.txt", "names in order")
    assert((all.get(3) or "") == root + "/sub/b.log", "depth first")
    assert((all.get(4) or "") == root + "/sub/deep", "the nested directory")
    let lines = read_lines(root + "/a.txt")?
    assert(lines.len() == 2 && (lines.get(1) or "") == "two", "read_lines strips the newlines")
    var out = List[string]()
    out.push("x")
    out.push("y")
    write_lines(root + "/l.txt", out)?
    assert(read_file(root + "/l.txt")? == "x\ny\n", "write_lines ends every line")
    let txt = glob(root + "/*.txt")?
    assert(txt.len() == 3, f"glob found {txt.len()} text files")
    assert((txt.get(0) or "") == root + "/a.txt", "sorted")
    assert(glob(root + "/*.zip")?.len() == 0, "no match is an empty list")
    assert(glob_match("*.aj", "main.aj") && !glob_match("*.aj", "main.ajx"), "star")
    assert(glob_match("[a-c]?x", "bzx") && !glob_match("[a-c]?x", "dzx"), "class and any")
    assert(glob_match("[!a-c]*", "dzx") && !glob_match("[!a-c]*", "azx"), "negated class")
    assert(glob_match("a\\*b", "a*b") && !glob_match("a\\*b", "axb"), "escaped star")
    remove_all(root)?
    return Ok(())
}
