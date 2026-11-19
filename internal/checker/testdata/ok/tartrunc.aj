import "flate"
import "gzip"
import "io"
import "strings"
import "tar"
import "zstd"

struct Mem { sb: strbuf }

fn (m: inout Mem) write(data: string) -> Result[(), io.Error] {
    m.sb.push(data)
    return Ok(())
}

fn archive() -> Result[string, tar.Error] {
    var w = tar.writer(Mem{ sb: strbuf() })
    for i in 0..4 { w.add(tar.file(f"member-{i}", 0), strings.repeat(f"line {i}\n", 3000))? }
    let mem = w.into_inner()?
    let Mem{ sb } = mem
    return Ok(sb.into_string())
}

fn list(packed: string) -> string {
    var r = tar.reader(zstd.reader(io.string_reader(packed)))
    var n = 0
    loop {
        match r.next() {
            Ok(Some(h)) => {
                n += 1
                match io.read_all(&r) {
                    Ok(_)  => { }
                    Err(e) => return f"after {n}, in {h.name}: {e.message()}"
                }
            }
            Ok(None)    => return f"{n} members"
            Err(e)      => return f"after {n}: {e.message()}"
        }
    }
}

fn main() {
    let plain = archive() or panic("archive")
    let packed = zstd.compress(plain, 3)
    print(list(packed))
    print(list(packed[..packed.len() / 2]))
    print(list(packed[..packed.len() - 3]))
    var gz = gzip.reader(io.string_reader(gzip.compress(plain, 6)[..200]))
    match io.read_all(&gz) {
        Ok(_)  => print("gzip ok")
        Err(e) => print(e.message())
    }
}
