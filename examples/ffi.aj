// Unsafe, extern, attributes, channels, select. SYNTAX.md §11-§12, §16.
@build(os == "openbsd" || arch == "arm64")

link "ssl"

extern "c" fn SSL_new(ctx: *SSL_CTX) -> *SSL

@c struct sockaddr_in {
    sin_family: c_ushort
    sin_port: c_ushort
    sin_addr: c_uint
}

@inline fn hot() { }
@cold fn unlikely() { }
@deprecated("use open2") fn open() { }
@test fn parses_empty() { }

@nonexhaustive
pub enum Status { Open, Closed }

fn wrap(ctx: ref SslContext) -> Option[Ssl] {
    unsafe {
        let p = SSL_new(ctx.raw)
        if p == nil { return None }
        return Some(Ssl{ raw: p })
    }
}

fn pump(jobs: chan Job, results: chan Result[int, Error], done: chan ()) {
    let jobs2 = chan Job(100)
    spawn worker(jobs2)
    jobs <- job
    let j = <-jobs
    close(jobs)

    loop {
        select {
            case v := <-results: handle(v)
            case out <- v:       sent()
            case <-done:         return
            default:             continue
        }
    }
}

fn types(a: ref mut Node, w: weak Node, f: fn(int) -> bool, p: *mut u8, buf: [4]u8, s: []u8, t: (int, string), u: ()) {
    let x: ref T = make()
    let m = Map[string, List[int]]()
    let big = 1_000_000 + 0xff + 0o755 + 0b1010
    let fl = 2.5e-3
    let r = 'a'
    let raw = r"C:\path"
    let esc = f"{{literal}} {x:08x} {f("q")}"
    let neg = -x + !b + ~m + *p
    let sl = s[1..] + s[..3] + s[1..=2]
}
