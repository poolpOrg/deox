// A second file adds a paragraph to the overview.

/// The layer above this one.
pub fn (l: Layer) above() -> Layer {
    return l + 1
}

/// A method declared in another file than its type.
pub fn (p: Point) is_origin() -> bool {
    return p.x == 0.0 && p.y == 0.0
}
