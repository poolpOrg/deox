@build(os == "windows")

// What Windows answers where POSIX has something it has not. Files
// have no numeric owners: uid and gid read as -1, which is no id and
// chown's word for "as it is", so leaving a file with them succeeds;
// giving it to anybody is refused as it is to a user who is not root. The file system holds no named pipes:
// mkfifo says "not supported" (ENOSYS, 40 in the C runtime Windows
// programs are built with). Of a mode one thing is kept, whether the
// file may be written.

let enosys = 40

@test fn windows_has_no_owners_and_no_named_pipes() -> Result[(), io.Error] {
    let root = scratch("windows")?
    let path = root + "/f"
    write_file(path, "hello")?
    let info = stat(path)?
    assert(info.uid == -1 && info.gid == -1, "no numeric owner")
    assert(info.nlink == 1 && info.inode != 0 && info.is_file && info.size == 5, "links, file index, size")
    assert(info.accessed > 1600000000000000000 && info.modified > 1600000000000000000 && info.block_size > 0, "times and blocks")
    hard_link(path, root + "/h")?
    assert(stat(root + "/h")?.nlink == 2 && stat(root + "/h")?.inode == info.inode, "a hard link is the same file")
    chown(path, -1, -1)?
    lchown(path, info.uid, info.gid)?
    assert(code_of(chown(path, 1000, -1)) == -13 && code_of(lchown(path, -1, 0)) == -13, "a file cannot be given away")
    assert(code_of(chown(root + "/missing", -1, -1)) == -2, "chown of nothing is NotFound")
    assert(mode_kept(0o640, false) == 0o666 && mode_kept(0o400, false) == 0o444 && mode_kept(0o700, true) == 0o777, "what is kept of a mode")
    assert(info.mode == 0o666, "a file that may be written")
    chmod(path, 0o400)?
    assert(stat(path)?.mode == 0o444, "and one that may not")
    chmod(path, 0o600)?
    assert(code_of(mkfifo(root + "/fifo", 0o600)) == enosys, "mkfifo is not supported")
    assert(!exists(root + "/fifo"), "and makes nothing")
    return remove_all(root)
}

@test fn windows_read_dir_knows_files_and_directories() -> Result[(), io.Error] {
    let root = scratch("windows_readdir")?
    write_file(root + "/b_file", "x")?
    mkdir(root + "/a_dir")?
    let entries = read_dir(root)?
    assert(entries.len() == 2, f"{entries.len()} entries")
    assert(entries[0].name == "a_dir" && entries[0].kind == EntryKind.Dir, "a directory")
    assert(entries[1].name == "b_file" && entries[1].kind == EntryKind.File, "a file")
    assert(read_dir(root + "/a_dir")?.len() == 0, "an empty directory")
    assert(code_of(read_dir(root + "/missing")) == -2 && code_of(read_dir(root + "/b_file")) != 0, "not a directory")
    return remove_all(root)
}
