// Errors, with, defer, labels. SYNTAX.md §9-§10, §17.
enum LoadError {
    Io(io.Error)
    Parse(ParseError)
    Empty
}

fn load(path: string) -> Result[Config, LoadError] {
    let f = File.open(path)?
    let text = f.read_all()?
    let cfg = parse(text) or return Err(LoadError.Empty)
    return Ok(cfg)
}

fn main() -> Result[(), Error] {
    let cfg = load("app.conf").wrap("loading config")?
    let port = cfg.port or 8080
    let db = connect(cfg.db) or panic("db is required")
    discard risky()

    let fd = open(path)?
    defer close(fd)
    errdefer log(f"failed handling {path}")

    with f = File.open(path)? {
        let data = f.read_all()?
    }

    with db = pool.acquire()?, tx = db.begin()? {
        tx.exec(q1)?
        tx.exec(q2)?
        tx.commit()?
    }

    outer:
    for row in rows {
        for cell in row {
            if cell.bad() { continue outer }
            if cell.last() { break outer }
        }
    }

    match code {
        200 | 204  => ok()
        400..=499  => client_error(code)
        _          => other()
    }
    return Ok(())
}
