import "math"
import "os"
import "flag"

fn main() {
    mut sb = strbuf()
    sb.push("abc")
    let last = sb.get(2) or 0
    let none = sb.get(3) or 0
    print(f"{math.fmod(7.5, 2.0)} {math.fmod(-7.5, 2.0)} {last} {none}")
    let p = f"{os.temp_dir()}/aljuna-chmod-{os.pid()}"
    os.write_file(p, "x") or panic("write")
    os.chmod(p, 0o600) or panic("chmod")
    let info = os.stat(p) or panic("stat")
    // 600 where the system keeps what it was given, as far as it keeps
    // modes at all (Windows knows only whether a file may be written).
    let kept = info.mode & 0o777 == os.mode_kept(0o600, false)
    print(if kept { "600" } else { f"{info.mode & 0o777:o}" })
    os.remove(p) or panic("remove")
    mut f = flag.set("demo", "about")
    f.bool("desc", "d", "largest first")
    print(f.usage())
}
