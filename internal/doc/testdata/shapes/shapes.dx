// Shapes on a plane: the fixture of the documentation generator. It
// declares one of everything a package can export.
//
// A list follows a blank line:
//
// - points and sizes are plain structs;
// - a Shape is an enum over them,
//   and this line continues the item.
//
// Indented lines are code:
//
//   let p = shapes.origin()
//   if p.x < 1.0 { print("<left>") }
//
// Markup in a comment stays text: <script>alert("x")</script> & `a < b`.
import "io"

/// The number of sides of a rectangle.
pub let sides: int = 4

/// A value too long to show is elided.
pub let names = ["circle", "rect", "empty"]

let hidden_limit = 10

/// How many shapes were drawn. Not synchronised.
pub mut drawn = 0

mut cache_hits = 0

/// A point of the plane.
pub struct Point {
    /// Distance from the left edge.
    pub x: f64
    pub y: f64
}

/// A grid of cells with a hidden store.
///
/// ```
/// let g = shapes.grid[int](4)
/// g.get(0) or panic("<empty>")
/// ```
@shareable
pub struct Grid[T: copyable] : Sized {
    /// Cells per row.
    pub width: size
    cells: List[T]
}

/// An opaque handle.
pub struct Handle { }

/// What can be drawn.
@nonexhaustive
pub enum Shape {
    /// A circle of radius r.
    Circle(r: f64)
    Rect(w: f64, h: f64)
    Tagged(string, Point)
    Empty
}

/// Anything with an extent.
pub interface Sized {
    /// The area covered.
    fn area() -> f64
}

/// A source of items.
pub interface Source {
    type Item
    fn next(inout) -> Option[Item]
    /// Consumes the source; f sees what was left.
    fn close(own, f: fn(Item) -> bool)
}

/// A distinct integer for layers.
pub type Layer = u16

pub type Pair[T] = (T, T)

struct secret {
    n: int
}

/// Exported, but its type is not: hidden with it.
pub fn (s: secret) leak() -> int {
    return s.n
}

/// The origin.
pub fn origin() -> Point {
    return Point{ x: 0.0, y: 0.0 }
}

pub fn undocumented(a: int, b: int) -> int {
    return a + b
}

fn helper() -> int {
    return hidden_limit + cache_hits
}

/// The largest of xs by area, or None when there is none.
pub fn largest[T: Sized + copyable](xs: []T) -> Option[T] {
    return None
}

/// Drains a source into a list.
pub fn collect_all[S, T](it: own S) -> List[T] where S: Source, S.Item == T {
    return List()
}

/// N zero bytes.
pub fn zeroed[N: size]() -> [N]u8 {
    return [N]u8{}
}

/// A cell of a, never of b.
pub fn pick(a: Grid[int], b: Grid[int], i: size) -> borrow Option[int] from a {
    return a.get(i)
}

/// Fills g with v, then signals done.
pub fn fill(g: inout Grid[int], v: int, done: own chan ()) {
    done <- ()
}

/// Applies a function that can cross tasks.
pub fn apply[F: fn(Point) -> Point + shareable + copyable](f: own F, p: Point) -> Point {
    return f(p)
}

/// Every kind of handle in one signature.
pub fn handles(a: ref Point, b: ref mut Point, c: weak Point, d: weak mut Point) -> (ref Point, bool) {
    return (a.copy(), true)
}

/// Writes a shape's name to w.
pub fn write_to[W: io.Writer](w: inout W, s: Shape) -> Result[(), io.Error] {
    return w.write("shape")
}

/// The origin, under its old name.
@deprecated("use origin")
pub fn zero() -> Point {
    return origin()
}

/// C's printf.
pub extern "c" fn printf(fmt: *u8, ...) -> i32

/// C's qsort, with its callback.
pub extern "c" fn qsort(base: *mut u8, n: size, width: size, cmp: extern "c" fn(*u8, *u8) -> i32)

/// The square of the distance from the origin.
pub fn (p: Point) norm2() -> f64 {
    return p.x * p.x + p.y * p.y
}

pub fn (p: inout Point) scale(k: f64) {
    p.x *= k
    p.y *= k
}

/// Consumes the point.
pub fn (p: own Point) into_tuple() -> (f64, f64) {
    return (p.x, p.y)
}

fn (p: Point) private_method() -> bool {
    return p.x == p.y
}

/// The cell at i, borrowed from the grid.
pub fn (g: Grid[T]) get(i: size) -> borrow Option[T] {
    return g.cells.get(i)
}

/// The number of cells.
pub fn (g: Grid[T]) area() -> f64 {
    return f64(g.cells.len())
}

/// A grid of the same width over other cells.
pub fn (g: Grid[T]) reshape[U: copyable](f: fn(T) -> U) -> Grid[U] {
    return Grid{ width: g.width, cells: g.cells.map(f) }
}

/// The area covered by a shape.
pub fn (s: Shape) area() -> f64 {
    return match s {
        Circle(r)    => 3.14159 * r * r
        Rect(w, h)   => w * h
        Tagged(_, _) => 0.0
        Empty        => 0.0
    }
}
