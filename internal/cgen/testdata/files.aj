import "io"
import "os"
import "strings"

// The file builtins of std/os under both backends.
//
//   files tour DIR          one of everything, in DIR; prints what it saw
//   files rewrite PATH      replaces PATH for ever, with write_file_atomic,
//                           by 300000 a's and by 700001 b's in turn

fn tour(dir: string) -> Result[(), io.Error] {
    let path = dir + "/data"
    var o = os.open_options()
    o.read = true
    o.write = true
    o.create_new = true
    let f = os.open_with(path, o)?
    f.write("0123456789")?
    f.write_at("xy", 12)?
    let end = f.seek(0, io.Whence.End)?
    let mid = f.seek(-10, io.Whence.Current)?
    let here = f.read(3)?
    let at = f.read_at(100, 8)?
    f.truncate(5)?
    f.sync()?
    f.datasync()?
    let size = f.size()?
    let info = f.stat()?
    print(f"{end} {mid} {here} {at.len()} {at[4]} {size} {f.tell()?} {info.is_file} {info.nlink} {info.size} {info.inode != 0}")
    let again = match os.open_with(path, o) {
        Ok(_)  => "opened"
        Err(e) => e.message()
    }
    let g = os.open(path)?
    print(f"{again} {f.try_lock()?} {g.try_lock()?} {g.try_lock_shared()?}")
    f.unlock()?
    g.lock_shared()?
    print(f"{f.try_lock()?} {f.try_lock_shared()?}")
    g.close()
    f.close()

    os.hard_link(path, dir + "/hard")?
    os.symlink("data", dir + "/soft")?
    os.mkfifo(dir + "/pipe", 0o600)?
    os.mkdir(dir + "/sub")?
    let both = os.stat(dir + "/hard")?
    os.chown(path, both.uid, -1)?
    os.lchown(dir + "/soft", -1, both.gid)?
    print(f"{both.nlink} {both.inode == os.stat(path)?.inode} {os.lstat(dir + "/soft")?.is_link} {both.modified > 0 && both.accessed > 0 && both.changed > 0} {both.block_size > 0}")
    var line = strbuf()
    for e in os.read_dir(dir)? {
        let kind = match e.kind {
            File => "file"
            Dir  => "dir"
            Link => "link"
            Fifo => "fifo"
            _    => "other"
        }
        line.push(f"{e.name}:{kind} ")
    }
    print(line.into_string())

    let (t, tpath) = os.create_temp(dir, "t-*.tmp")?
    t.write("temp")?
    t.close()
    let made = os.mkdir_temp(dir, "d-*")?
    print(f"{strings.starts_with(tpath, dir + "/t-")} {os.read_file(tpath)?} {os.stat(tpath)?.mode:o} {os.is_dir(made)} {os.stat(made)?.mode:o}")
    os.remove(tpath)?
    os.rmdir(made)?

    os.write_file_atomic(dir + "/state", "one")?
    os.chmod(dir + "/state", 0o640)?
    os.write_file_atomic(dir + "/state", "two")?
    os.write_file_atomic_mode(dir + "/secret", "s", 0o600)?
    os.sync_dir(dir)?
    print(f"{os.read_file(dir + "/state")?} {os.stat(dir + "/state")?.mode:o} {os.stat(dir + "/secret")?.mode:o} {os.list_dir(dir)?.len()}")
    return Ok(())
}

fn main() {
    let args = os.args()
    if args.len() == 3 && args[1] == "tour" {
        if let Err(e) = tour(args[2]) {
            print(f"failed: {e.message()}")
            os.exit(1)
        }
        return
    }
    if args.len() == 3 && args[1] == "rewrite" {
        let a = strings.repeat("a", 300000)
        let b = strings.repeat("b", 700001)
        var n = 0
        loop {
            let r = if n % 2 == 0 { os.write_file_atomic(args[2], b) } else { os.write_file_atomic(args[2], a) }
            if let Err(e) = r {
                print(f"failed: {e.message()}")
                os.exit(1)
            }
            n += 1
        }
    }
    print("usage: files tour DIR | files rewrite PATH")
    os.exit(2)
}
