// A package that uses another, for links between pages.
import "example.com/docs/shapes"
import sh "example.com/docs/shapes"
import "io"

/// A drawing is shapes on layers.
pub struct Drawing {
    pub shapes: List[shapes.Shape]
    pub layer: sh.Layer
    /// Not in the generated set: no link.
    pub log: Option[io.Error]
}

/// The first point of a drawing.
pub fn first(d: Drawing) -> Option[shapes.Point] {
    return None
}

/// A type parameter named like a type elsewhere is not that type.
pub fn same[Point](a: Point, b: Point) -> Drawing {
    return Drawing{ shapes: List(), layer: sh.Layer(0), log: None }
}
