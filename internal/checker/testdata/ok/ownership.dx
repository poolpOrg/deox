// Moves, borrows, copies, with, defer, channels, select, Result flow.
import "os"
import "io"

enum AppError {
    Io(io.Error)
    Bad(reason: string)
}

fn (e: AppError) message() -> string {
    return match e {
        Io(inner)   => inner.message()
        Bad(reason) => reason.copy()
    }
}

fn read(path: string) -> Result[string, AppError] {
    let f = os.open(path)?
    defer f.close()
    let text = f.read_all()?
    if text.len() == 0 { return Err(AppError.Bad(reason: "empty")) }
    return Ok(text)
}

fn first_line(text: string) -> borrow string {
    return text[..1]
}

fn pick(a: string, b: string, k: int) -> borrow string from a {
    return a[..1]
}

fn takes(s: own string) -> size { return s.len() }
fn borrows(s: string) -> size { return s.len() }
fn fill(buf: inout strbuf, s: string) { buf.push(s) }

fn boxed() -> Result[(), Error] {
    let t = read("x").wrap("reading x")?
    print(t)
    return Ok(())
}

fn worker(jobs: own chan int, out: own chan int) {
    loop {
        let j = <-jobs or break
        out <- j * 2
    }
}

fn main() -> Result[(), Error] {
    let s = "hello"
    let n1 = borrows(s)
    let n2 = borrows(s)
    let copy = s.copy()
    let n3 = takes(s)
    let n4 = takes(copy)
    mut b = strbuf()
    fill(&b, "x")
    b.push("y")
    let built = b.into_string()
    let fl = first_line(built)
    let p = pick(built, "z", 1)
    print(f"{n1} {n2} {n3} {n4} {fl} {p}")

    with f = os.open("a")? {
        let text = f.read_all()?
        print(text)
    }

    let jobs = chan int(4)
    let out = chan int(4)
    let j2 = jobs.copy()
    let o2 = out.copy()
    spawn worker(j2, o2)
    jobs <- 1
    jobs <- 2
    select {
        case v := <-out:
            print(f"{v or 0}")
        case jobs <- 3:
            print("sent")
        case <-out:
            print("got one")
        default:
            print("nothing")
    }
    close(jobs)

    let r = read("b")
    let text = r or return Err(AppError.Bad(reason: "no b"))
    print(text)
    let port = Some(8080) or 80
    let line = read("c") or panic("c is required")
    print(f"{port} {line}")

    mut maybe: Option[string] = None
    maybe = Some("now")
    if let Some(v) = maybe { print(v) }

    mut owned = "a"
    for _ in 0..3 {
        let t = owned
        owned = t
    }
    boxed()?
    return Ok(())
}

// A move on a path that leaves the loop, and a move made good before the
// next iteration, are both fine.
fn loop_moves(n: int) -> size {
    mut s = "x".copy()
    mut total: size = 0
    mut i = 0
    while i < n {
        i += 1
        total += eat(s)
        s = "y".copy()
        if i == 2 { continue }
    }
    let last = "z".copy()
    loop {
        total += eat(last)
        break
    }
    return total + eat(s)
}

fn eat(s: own string) -> size { return s.len() }
