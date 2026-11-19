@build(os != "windows")

// What is said of a path that leaves the directory is worded by what
// an absolute path looks like, and here that is a path that begins
// with a slash: on Windows the same members are refused for their
// drive letter.
import "os"

@test fn extraction_stays_inside() -> Result[(), Error] {
    let base = scratch("jail")?
    os.mkdir_all(base + "/beside")?
    os.write_file(base + "/beside/victim", "intact\n")?
    let F = Kind.File
    let L = Kind.Symlink
    let D = Kind.Dir
    let H = Kind.Hardlink
    same(attempt(base, [(F, "../escaped", "")])?, "0 written; ../escaped: a .. element in the name\nbeside: beside jail")
    same(attempt(base, [(F, "ok/../../escaped", ""), (F, "fine", "")])?, "1 written; ok/../../escaped: a .. element in the name\nbeside: beside jail")
    same(attempt(base, [(F, base + "/absolute", "")])?, f"0 written; {base}/absolute: an absolute name\nbeside: beside jail")
    same(attempt(base, [(F, "..\\escaped", ""), (F, "C:\\escaped", ""), (F, "c:escaped", "")])?, "0 written; ..\\escaped: a backslash in the name\nC:\\escaped: a name with a drive letter\nc:escaped: a name with a drive letter\nbeside: beside jail")
    // A link, then a member through it.
    same(attempt(base, [(L, "door", "../beside"), (F, "door/through", "")])?, "1 written; door/through: the path leads through the symbolic link door\nbeside: beside jail")
    same(attempt(base, [(L, "door", base + "/beside"), (F, "door/through", "")])?, "1 written; door/through: the path leads through the symbolic link door\nbeside: beside jail")
    same(attempt(base, [
        (D, "ok", ""),
        (L, "ok/door", "../../beside"),
        (F, "ok/door/sub/through", ""),
    ])?, "2 written; ok/door/sub/through: the path leads through the symbolic link ok/door\nbeside: beside jail")
    assert(!os.exists(base + "/beside/through") && !os.exists(base + "/beside/sub"), "nothing went through")
    // A link, then a directory of the same name: its mode would land
    // on the link's target.
    same(attempt(base, [(L, "door", "../beside"), (D, "door/", "")])?, "1 written; door/: a symbolic link is in the place of the directory\nbeside: beside jail")
    assert(os.stat(base + "/beside")?.mode & 0o777 != 0, "the target kept its mode")
    // A link, then a file of the same name: the file replaces the
    // link and is not written where it points.
    same(attempt(base, [(L, "door", "../beside/victim"), (F, "door", "")])?, "2 written; beside: beside jail")
    assert(os.read_file(base + "/beside/victim")? == "intact\n" && os.is_file(base + "/jail/door") && !os.is_link(base + "/jail/door"), "the victim is intact")
    // Hard links: to outside, through a link, to nothing.
    same(attempt(base, [
        (H, "h1", "../beside/victim"),
        (H, "h2", base + "/beside/victim"),
        (L, "door", "../beside"),
        (H, "h3", "door/victim"),
        (H, "h4", "nothing"),
        (F, "real", ""),
        (H, "h5", "real"),
    ])?, "3 written; h1: the link target has a .. element in the name\nh2: the link target has an absolute name\nh3: the link target: the path leads through the symbolic link door\nh4: the link target is not in the archive before the link\nbeside: beside jail")
    assert(os.read_file(base + "/jail/h5")? == "gotcha\n", "a hard link inside")
    // Names with a NUL cannot be written by a Writer; duplicates, a
    // directory after its children, a file over a directory.
    same(attempt(base, [
        (F, "twice", ""),
        (F, "twice", ""),
        (F, "d/child", ""),
        (D, "d", ""),
        (F, "d", ""),
        (D, "twice", ""),
    ])?, "4 written; d: a directory is in its place\ntwice/: a file is in the place of the directory\nbeside: beside jail")
    assert(os.stat(base + "/jail/d")?.mode & 0o777 == 0o700, "the directory's mode came last")
    // Devices and pipes are reported, not made.
    same(attempt(base, [
        (Kind.Char, "null", ""),
        (Kind.Fifo, "pipe", ""),
        (D, "./", ""),
        (L, "empty", ""),
    ])?, "1 written; null: a device is not created\npipe: a named pipe is not created\nempty: a symbolic link to nothing\nbeside: beside jail")
    // A link already in the destination is not followed either.
    os.remove_all(base + "/jail")?
    os.mkdir_all(base + "/jail")?
    os.symlink("../beside", base + "/jail/old")?
    var r = over(hostile([(F, "old/through", "")])?)
    assert(failures(extract(&r, base + "/jail", options())?) == "old/through: the path leads through the symbolic link old\n", "a link that was there before")
    assert(os.list_dir(base + "/beside")?.len() == 1, "beside holds only the victim")
    os.remove_all(base)?
    return Ok(())
}
