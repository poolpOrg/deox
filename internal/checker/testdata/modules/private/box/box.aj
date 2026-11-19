// A type with methods that are exported and methods that are not.
pub struct Box {
    pub n: int
    secret: int
}

pub fn make() -> Box { return Box{ n: 1, secret: 42 } }

fn (b: Box) hidden() -> int { return b.secret }

pub fn (b: Box) shown() -> int { return b.hidden() }

fn Box.inner() -> Box { return Box{ n: 2, secret: 7 } }

fn (b: inout Box) bump() { b.n += 1 }

pub enum Kind { A, B }

fn (k: Kind) code() -> int { return 3 }
