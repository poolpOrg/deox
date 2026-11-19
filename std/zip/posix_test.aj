@build(os != "windows")

// What a file system that keeps every permission bit gives back, and
// what is said of a path that begins with a slash: Windows keeps one
// bit of a mode and names an absolute path by its drive.
import "os"

@test fn extracts_a_tree() -> Result[(), Error] {
    let base = scratch("tree")?
    os.write_file(base + "/a.zip", unhex(by_zip))?
    let a = open(base + "/a.zip")?
    var all = options()
    all.umask = 0
    let rep = extract(a, base + "/out", all)?
    assert(rep.entries == 5 && rep.bytes == 220 && rep.failed.len() == 0, f"{rep.entries} members, {rep.bytes} bytes, {failures(rep)}")
    same(tree(base + "/out")?, "d0755 1700000000 t\n-0640 1700000000 t/hello.txt 220:2105250\nl t/link -> hello.txt\nd0750 1700000000 t/sub\n-0644 1700000000 t/sub/empty 0:0\n")
    let masked = extract(a, base + "/masked", options())?
    assert(masked.failed.len() == 0 && os.stat(base + "/masked/t/sub")?.mode & 0o777 == 0o750 && os.stat(base + "/masked/t/hello.txt")?.mode & 0o777 == 0o640, "modes less the umask")
    os.remove_all(base)?
    return Ok(())
}

@test fn extraction_stays_inside() -> Result[(), Error] {
    let base = scratch("jail")?
    os.mkdir_all(base + "/beside")?
    os.write_file(base + "/beside/victim", "intact\n")?
    same(attempt(base, [('f', "../escaped", "")])?, "0 written; ../escaped: a .. element in the name\nbeside: beside jail")
    same(attempt(base, [('f', "ok/../../escaped", ""), ('f', "fine", "")])?, "1 written; ok/../../escaped: a .. element in the name\nbeside: beside jail")
    same(attempt(base, [('f', base + "/absolute", "")])?, f"0 written; {base}/absolute: an absolute name\nbeside: beside jail")
    same(attempt(base, [
        ('f', "..\\escaped", ""),
        ('f', "C:\\escaped", ""),
        ('f', "c:escaped", ""),
        ('f', "nul\0name", ""),
    ])?, "0 written; ..\\escaped: a backslash in the name\nC:\\escaped: a name with a drive letter\nc:escaped: a name with a drive letter\nnul\0name: a NUL byte in the name\nbeside: beside jail")
    same(attempt(base, [('l', "door", "../beside"), ('f', "door/through", "")])?, "1 written; door/through: the path leads through the symbolic link door\nbeside: beside jail")
    same(attempt(base, [('l', "door", base + "/beside"), ('f', "door/through", "")])?, "1 written; door/through: the path leads through the symbolic link door\nbeside: beside jail")
    same(attempt(base, [
        ('d', "ok", ""),
        ('l', "ok/door", "../../beside"),
        ('f', "ok/door/sub/through", ""),
    ])?, "2 written; ok/door/sub/through: the path leads through the symbolic link ok/door\nbeside: beside jail")
    same(attempt(base, [('l', "door", "../beside"), ('d', "door/", "")])?, "1 written; door/: a symbolic link is in the place of the directory\nbeside: beside jail")
    same(attempt(base, [('l', "door", "../beside/victim"), ('f', "door", "")])?, "2 written; beside: beside jail")
    assert(os.read_file(base + "/beside/victim")? == "intact\n" && os.is_file(base + "/jail/door") && !os.is_link(base + "/jail/door"), "the victim is intact")
    same(attempt(base, [
        ('f', "twice", ""),
        ('f', "twice", ""),
        ('f', "d/child", ""),
        ('d', "d", ""),
        ('f', "d", ""),
        ('d', "twice", ""),
        ('l', "bad", "a\0b"),
    ])?, "4 written; d: a directory is in its place\ntwice/: a file is in the place of the directory\nbad: a NUL byte in the target of the link\nbeside: beside jail")
    assert(os.list_dir(base + "/beside")?.len() == 1, "beside holds only the victim")
    os.remove_all(base)?
    return Ok(())
}
