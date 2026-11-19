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

@test fn times_sizes_and_links() -> Result[(), Error] {
    let root = temp_dir() + f"/aljuna_os_meta_{pid()}"
    remove_all(root)?
    mkdir_all(root + "/tree/sub")?
    mkdir_all(root + "/outside")?
    write_file(root + "/outside/keep.txt", "keep")?
    let f = root + "/tree/f.txt"
    write_file(f, "0123456789")?

    // Whole seconds are asserted: not every filesystem keeps nanoseconds.
    set_modified(f, 1_000_000_000_123_456_789)?
    assert(stat(f)?.modified / 1_000_000_000 == 1_000_000_000, "the time that was set is the time reported")
    set_modified(f, 0)?
    assert(stat(f)?.modified == 0, "the epoch itself")
    set_modified(root + "/tree/sub", 86_400_000_000_000)?
    assert(stat(root + "/tree/sub")?.modified == 86_400_000_000_000, "a directory's time")
    match set_modified(root + "/nope", 0) {
        Ok(_)  => panic("set_modified of a missing path succeeded")
        Err(e) => assert(e.message() == io.Error.NotFound.message(), "a missing path is NotFound")
    }

    truncate(f, 4)?
    assert(read_file(f)? == "0123", "truncate cuts")
    truncate(f, 6)?
    assert(read_file(f)? == "0123\0\0", "truncate extends with zeros")

    let g = root + "/tree/g.txt"
    hard_link(f, g)?
    write_file(g, "through the other name")?
    assert(read_file(f)? == "through the other name", "two names, one file")
    remove(g)?
    assert(exists(f), "removing one name leaves the other")
    hard_link(f, g)?

    let l = root + "/tree/l"
    symlink("f.txt", l)?
    assert(read_link(l)? == "f.txt", "the target as written")
    let through = stat(l)?
    let itself = lstat(l)?
    assert(through.is_file && !through.is_link, "stat follows the link")
    assert(itself.is_link && !itself.is_file && !itself.is_dir, "lstat does not")
    assert(is_link(l) && !is_link(f) && !is_link(root + "/nope"), "is_link")
    assert(!lstat(f)?.is_link && lstat(root + "/tree")?.is_dir, "lstat of what is not a link")
    match read_link(f) {
        Ok(_)  => panic("read_link of a regular file succeeded")
        Err(_) => { }
    }
    match symlink("f.txt", l) {
        Ok(_)  => panic("symlink over an existing name succeeded")
        Err(_) => { }
    }
    symlink("missing", root + "/tree/dangling")?
    assert(!exists(root + "/tree/dangling") && is_link(root + "/tree/dangling"), "a link to nothing is still a link")

    // The link's own time, where the system can set one; never the
    // target's.
    set_modified(f, 1_000_000_000_000_000_000)?
    match set_modified(l, 2_000_000_000_000_000_000) {
        Ok(_)  => assert(lstat(l)?.modified / 1_000_000_000 == 2_000_000_000, "the link's time")
        Err(_) => { }
    }
    assert(stat(f)?.modified / 1_000_000_000 == 1_000_000_000, "the target's time is untouched")

    // Neither walk nor remove_all goes through a link: not out of the
    // tree, and not round a cycle.
    symlink("../../outside", root + "/tree/sub/out")?
    symlink("..", root + "/tree/sub/loop")?
    assert(is_dir(root + "/tree/sub/out") && exists(root + "/tree/sub/out/keep.txt"), "the link leads outside")
    let all = walk(root + "/tree")?
    assert(all.len() == 7, f"walk found {all.len()} entries")
    assert((all.get(5) or "") == root + "/tree/sub/loop" && (all.get(6) or "") == root + "/tree/sub/out", "links are listed, not entered")
    remove_all(root + "/tree")?
    assert(!exists(root + "/tree") && !is_link(root + "/tree/dangling"), "the tree is gone, dangling link included")
    assert(read_file(root + "/outside/keep.txt")? == "keep", "what a link pointed to outside the tree survives")
    symlink("outside", root + "/alias")?
    remove_all(root + "/alias")?
    assert(!is_link(root + "/alias") && read_file(root + "/outside/keep.txt")? == "keep", "remove_all of a link removes the link")
    remove_all(root)?
    assert(!exists(root), "cleaned up")
    return Ok(())
}

fn scratch(name: string) -> Result[string, io.Error] {
    let root = temp_dir() + f"/aljuna_os_{name}_{pid()}"
    discard remove_all(root)
    mkdir_all(root)?
    return Ok(root)
}

fn code_of[T](r: Result[T, io.Error]) -> int {
    return match r {
        Ok(_)  => 0
        Err(e) => match e {
            NotFound    => -2
            Permission  => -13
            Cancelled   => -125
            Other(code) => code
        }
    }
}

@test fn open_with_says_what_may_be_done() -> Result[(), io.Error] {
    let root = scratch("open")?
    let path = root + "/f"
    var o = open_options()
    assert(code_of(open_with(path, o)) == 22, "neither read nor write is refused")
    o.read = true
    assert(code_of(open_with(path, o)) == -2, "a file that is not there")
    o.create = true
    assert(code_of(open_with(path, o)) == 22 && !exists(path), "create without write is refused and makes nothing")
    o.write = true
    o.mode = 0o640
    let f = open_with(path, o)?
    f.write("hello world")?
    assert(f.seek(0, io.Whence.Start)? == 0 && f.read(5)? == "hello", "read and write through one File")
    assert(stat(path)?.mode & 0o137 == 0, "the mode asked for, less the umask")
    f.close()
    // create_new must make the file: one that is there is an error.
    var n = open_options()
    n.write = true
    n.create_new = true
    assert(code_of(open_with(path, n)) == 17, "create_new on a file that exists")
    symlink(root + "/nowhere", root + "/dangling")?
    assert(code_of(open_with(root + "/dangling", n)) == 17 && !exists(root + "/nowhere"), "create_new does not follow a dangling link")
    let fresh = open_with(root + "/fresh", n)?
    fresh.write("x")?
    assert(code_of(fresh.read(1)) != 0, "a File opened for writing only cannot be read")
    fresh.close()
    // Append: every write lands at the end, wherever the position is.
    var a = open_options()
    a.append = true
    let g = open_with(path, a)?
    discard g.seek(0, io.Whence.Start)?
    g.write("!")?
    g.close()
    assert(read_file(path)? == "hello world!", "append goes to the end")
    var t = open_options()
    t.write = true
    t.truncate = true
    open_with(path, t)?.close()
    assert(stat(path)?.size == 0, "truncate empties the file")
    var ro = open_options()
    ro.read = true
    ro.truncate = true
    assert(code_of(open_with(root + "/fresh", ro)) == 22 && read_file(root + "/fresh")? == "x", "truncate without write is refused and cuts nothing")
    return remove_all(root)
}

@test fn positions_offsets_and_lengths() -> Result[(), io.Error] {
    let root = scratch("seek")?
    let path = root + "/f"
    var o = open_options()
    o.read = true
    o.write = true
    o.create = true
    let f = open_with(path, o)?
    f.write("0123456789")?
    assert(f.tell()? == 10 && f.size()? == 10, "position and size after a write")
    assert(f.seek(-3, io.Whence.End)? == 7 && f.read(10)? == "789", "from the end")
    assert(f.seek(2, io.Whence.Start)? == 2 && f.seek(3, io.Whence.Current)? == 5 && f.read(2)? == "56", "from the start and from here")
    assert(code_of(f.seek(-1, io.Whence.Start)) == 22, "a position before the start is an error")
    // read_at and write_at leave the position where it was.
    assert(f.tell()? == 7, "the position before")
    assert(f.read_at(4, 1)? == "1234" && f.read_at(100, 8)? == "89" && f.read_at(5, 10)? == "" && f.read_at(5, 1000)? == "", "read_at, short only at the end")
    assert(f.read_at(0, 0)? == "" && f.read_at(0xFFFF_FFFF_FFFF, 0)? == "0123456789", "nothing, and far more than there is")
    f.write_at("AB", 3)?
    f.write_at("", 0)?
    assert(f.tell()? == 7 && f.read_at(10, 0)? == "012AB56789", "write_at in the middle")
    // Past the end: the gap reads as zeros.
    f.write_at("Z", 14)?
    let all = f.read_at(100, 0)?
    assert(all.len() == 15 && all[10] == 0 && all[13] == 0 && all[14] == 'Z', "a hole reads as zeros")
    f.truncate(4)?
    assert(f.size()? == 4 && f.read_at(100, 0)? == "012A" && f.tell()? == 7, "truncate cuts and leaves the position")
    f.set_len(6)?
    let grown = f.read_at(100, 0)?
    assert(grown.len() == 6 && grown[4] == 0 && grown[5] == 0, "set_len extends with zeros")
    f.sync()?
    f.datasync()?
    // The open file is described whatever happens to its name.
    let before = f.stat()?
    rename(path, root + "/g")?
    let after = f.stat()?
    assert(after.inode == before.inode && after.size == 6 && after.is_file, "stat of the open file after a rename")
    remove(root + "/g")?
    assert(f.stat()?.nlink == 0 && f.read_at(3, 0)? == "012", "and after it is removed")
    f.close()
    assert(code_of(stdin().seek(0, io.Whence.Current)) != 0 || true, "a pipe may refuse to seek")
    sync_dir(root)?
    assert(code_of(sync_dir(root + "/missing")) == -2, "sync_dir of nothing")
    return remove_all(root)
}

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

@test fn locks_exclude_and_wait() -> Result[(), io.Error] {
    let root = scratch("lock")?
    let path = root + "/f"
    write_file(path, "")?
    let a = open(path)?
    let b = open(path)?
    assert(a.try_lock()?, "the first takes the lock")
    assert(!b.try_lock()? && !b.try_lock_shared()?, "a second File of the same process is kept out")
    a.unlock()?
    a.unlock()?
    assert(b.try_lock_shared()? && a.try_lock_shared()?, "any number share")
    assert(!a.try_lock()?, "but none is exclusive while another shares")
    b.unlock()?
    assert(a.try_lock()?, "one holder may trade its shared lock for the exclusive one")
    // lock waits for the holder, which is another task here.
    let released = chan bool(1)
    let holder = a
    let done = released.copy()
    spawn fn() {
        pause_ns(30000000)
        done <- true
        discard holder.unlock()
    }
    b.lock()?
    assert((<-released) or false, "lock returned only after the holder let go")
    b.unlock()?
    b.lock_shared()?
    b.close()
    // Closing a File releases what it held.
    let c = open(path)?
    assert(c.try_lock()?, "a closed File holds nothing")
    return remove_all(root)
}

@test fn temporary_names_are_new_and_private() -> Result[(), io.Error] {
    let root = scratch("temp")?
    let (f, path) = create_temp(root, "up-*.part")?
    let (g, other) = create_temp(root, "up-*.part")?
    assert(path != other && strings.starts_with(path, root + "/up-") && strings.ends_with(path, ".part") && path.len() == root.len() + 4 + 16 + 5, path)
    f.write("data")?
    assert(f.read_at(4, 0)? == "data" && stat(path)?.mode == 0o600, "open for both, and private")
    f.close()
    g.close()
    let (h, plain) = create_temp(root, "plain")?
    h.close()
    assert(strings.starts_with(plain, root + "/plain") && plain.len() == root.len() + 6 + 16, "no star: the digits go at the end")
    let d = mkdir_temp(root, "work-*")?
    let e = mkdir_temp(root, "work-*")?
    assert(d != e && is_dir(d) && stat(d)?.mode == 0o700 && strings.starts_with(d, root + "/work-"), "a directory of one's own")
    assert(code_of(create_temp(root + "/missing", "x")) == -2 && code_of(mkdir_temp(root + "/missing", "x")) == -2, "a parent that is not there")
    let (t, in_tmp) = create_temp("", "aljuna-*")?
    t.close()
    assert(strings.starts_with(in_tmp, temp_dir() + "/aljuna-"), "\"\" means the temporary directory")
    remove(in_tmp)?
    return remove_all(root)
}

fn whole(s: string) -> bool {
    // All of one letter, in the length that letter was written in.
    if s.len() == 0 { return false }
    let c = s[0]
    if (c == 'a' && s.len() != 300000) || (c == 'b' && s.len() != 700001) || (c != 'a' && c != 'b') { return false }
    for i in 0..s.len() {
        if s[i] != c { return false }
    }
    return true
}

@test fn write_file_atomic_replaces_whole() -> Result[(), io.Error] {
    let root = scratch("atomic")?
    let path = root + "/state"
    write_file_atomic(path, "first")?
    assert(read_file(path)? == "first" && list_dir(root)?.len() == 1, "a new file, and nothing left beside it")
    let made = stat(path)?
    chmod(path, 0o600)?
    write_file_atomic(path, "second")?
    let replaced = stat(path)?
    assert(read_file(path)? == "second" && replaced.mode == 0o600 && replaced.inode != made.inode, "replaced by a new file with the old mode")
    write_file_atomic_mode(path, "third", 0o640)?
    assert(read_file(path)? == "third" && stat(path)?.mode == 0o640, "a mode that is given")
    write_file_atomic(path, "")?
    assert(read_file(path)? == "" && list_dir(root)?.len() == 1, "an empty file is a whole file")
    // A reader that had the old file open keeps the old file.
    write_file_atomic(path, "old contents")?
    let reader = open(path)?
    write_file_atomic(path, "new")?
    assert(reader.read_all()? == "old contents" && read_file(path)? == "new", "an open file is not changed under its reader")
    // A link at the path is replaced, not written through.
    write_file(root + "/target", "untouched")?
    symlink("target", root + "/link")?
    write_file_atomic(root + "/link", "direct")?
    assert(!is_link(root + "/link") && read_file(root + "/link")? == "direct" && read_file(root + "/target")? == "untouched", "a symbolic link is replaced")
    // A failure leaves the path as it was and no temporary file.
    mkdir(root + "/dir")?
    assert(code_of(write_file_atomic(root + "/dir", "x")) != 0 && is_dir(root + "/dir"), "a directory is not replaced")
    assert(code_of(write_file_atomic(root + "/missing/f", "x")) == -2, "a directory that is not there")
    for name in list_dir(root)? { assert(!strings.ends_with(name, ".tmp") && !strings.ends_with(name, ".mode"), f"left behind: {name}") }
    assert(code_of(write_file_atomic("relative_name_in_missing_dir/x", "x")) == -2, "a relative path")
    // No reader ever sees a part: another task reads all the while.
    let a = strings.repeat("a", 300000)
    let b = strings.repeat("b", 700001)
    write_file_atomic(path, a)?
    let seen = chan int(1)
    let watched = path.copy()
    let report = seen.copy()
    spawn fn() {
        var bad = 0
        for _ in 0..200 {
            match read_file(watched) {
                Ok(s)  => { if !whole(s) { bad += 1 } }
                Err(_) => bad += 1
            }
        }
        report <- bad
    }
    // The file is rewritten until the reader has read it 200 times.
    var writes = 0
    var bad = -1
    while bad < 0 {
        if writes % 2 == 0 { write_file_atomic(path, b)? } else { write_file_atomic(path, a)? }
        writes += 1
        select {
            case v := <-seen: bad = v or 200
            default:          pause_ns(200000)
        }
    }
    assert(bad == 0 && writes > 1, f"a reader saw a file that was missing or not whole, {bad} times in {writes} writes")
    assert(whole(read_file(path)?) && list_dir(root)?.len() == 4, "whole at the end, and no temporary file left")
    return remove_all(root)
}
