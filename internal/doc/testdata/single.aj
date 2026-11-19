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
