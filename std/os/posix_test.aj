@build(os != "windows")

// What POSIX file systems have and Windows has not: owners, named
// pipes, inodes that outlive every name. The Windows counterpart is
// windows_test.aj.

@test fn stat_reports_owner_links_and_times() -> Result[(), io.Error] {
    let root = scratch("stat")?
    let path = root + "/f"
    write_file(path, "abc")?
    let info = stat(path)?
    let dir = stat(root)?
    assert(info.uid == dir.uid && info.nlink == 1 && info.inode != 0 && info.inode != dir.inode && info.device == dir.device, "owner, links, inode, device")
    assert(info.accessed > 1600000000000000000 && info.changed >= info.modified && info.block_size > 0 && info.allocated % 512 == 0, "times and blocks")
    hard_link(path, root + "/h")?
    let linked = stat(root + "/h")?
    assert(linked.nlink == 2 && linked.inode == info.inode && stat(path)?.nlink == 2, "a hard link is the same file")
    symlink("f", root + "/l")?
    assert(lstat(root + "/l")?.inode != info.inode && stat(root + "/l")?.inode == info.inode, "lstat is the link, stat what it leads to")
    // Giving a file to its own owner is always allowed; -1 keeps.
    chown(path, info.uid, info.gid)?
    chown(path, -1, -1)?
    lchown(root + "/l", info.uid, -1)?
    assert(stat(path)?.uid == info.uid && stat(path)?.gid == info.gid, "ids unchanged")
    assert(code_of(chown(root + "/missing", -1, -1)) == -2, "chown of nothing is NotFound")
    if info.uid != 0 {
        // Not permitted is an error value, not a crash.
        assert(code_of(chown(path, 0, 0)) == -13, "giving a file to root needs privilege")
    } else {
        chown(path, 12345, 23456)?
        let given = stat(path)?
        assert(given.uid == 12345 && given.gid == 23456, "root gives the file away")
        lchown(root + "/l", 12345, 23456)?
        assert(lstat(root + "/l")?.uid == 12345 && stat(path)?.uid == 12345, "lchown changes the link itself")
    }
    return remove_all(root)
}

@test fn read_dir_knows_the_kinds() -> Result[(), io.Error] {
    let root = scratch("readdir")?
    write_file(root + "/b_file", "x")?
    mkdir(root + "/a_dir")?
    symlink("b_file", root + "/c_link")?
    symlink("a_dir", root + "/d_dirlink")?
    mkfifo(root + "/e_fifo", 0o600)?
    assert(code_of(mkfifo(root + "/e_fifo", 0o600)) == 17, "mkfifo over something is an error")
    let entries = read_dir(root)?
    assert(entries.len() == 5, f"{entries.len()} entries")
    assert(entries[0].name == "a_dir" && entries[0].kind == EntryKind.Dir, "a directory")
    assert(entries[1].name == "b_file" && entries[1].kind == EntryKind.File, "a file")
    assert(entries[2].name == "c_link" && entries[2].kind == EntryKind.Link, "a link to a file is a link")
    assert(entries[3].name == "d_dirlink" && entries[3].kind == EntryKind.Link, "a link to a directory is a link")
    assert(entries[4].name == "e_fifo" && entries[4].kind == EntryKind.Fifo, "a named pipe")
    let info = lstat(root + "/e_fifo")?
    assert(!info.is_file && !info.is_dir && !info.is_link && info.mode & 0o177 == 0, "stat of a pipe")
    assert(read_dir(root + "/a_dir")?.len() == 0, "an empty directory")
    assert(code_of(read_dir(root + "/missing")) == -2 && code_of(read_dir(root + "/b_file")) != 0, "not a directory")
    // The same names, in the same order, as list_dir.
    let names = list_dir(root)?
    for i in 0..names.len() { assert(names[i] == entries[i].name, "list_dir agrees") }
    return remove_all(root)
}
