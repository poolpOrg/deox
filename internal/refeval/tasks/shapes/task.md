# Shapes

Write one file, `shapes.dx`, a package with an enum of shapes and
three functions over it:

```
pub enum Shape {
    Circle(r: f64)
    Rect(w: f64, h: f64)
    Triangle(a: f64, b: f64, c: f64)  // the lengths of the sides
}

pub fn area(s: Shape) -> f64
pub fn perimeter(s: Shape) -> f64
pub fn largest(shapes: []Shape) -> Option[size]  // the index of the largest area; the first on a tie; None when empty
```

Use 3.141592653589793 for pi, and Heron's formula for a triangle.
