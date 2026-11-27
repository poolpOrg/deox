// A package of one file.

/// Twice x.
pub fn twice(x: int) -> int {
    return 2 * x
}

/// A doc comment may hold markup: <script>alert(1)</script> and "quotes".
///
/// 1. first
/// 2. second, with `code < span`
///
/// A lone ` stays.
pub fn marked() { }

// An ordinary comment is not a doc comment.
pub fn plain() { }

/// Separated from its declaration by a blank line: not its doc.

pub fn detached() { }

/// A default is part of the signature, and so is a variadic part.
pub fn dial(addr: string, timeout: int = 30 * 1000, retries: int = marked_count()) -> int { return timeout }

/// Any number of parts.
pub fn join(first: string, rest: ..string) -> string { return first.copy() }

fn marked_count() -> int { return 3 }
