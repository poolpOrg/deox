# Shapes

Write one file, `shapes.dx`, a package with an enum of shapes and
three functions over it:

```
pub enum Shape {
    Circle(r: float)
    Rect(w: float, h: float)
    Triangle(a: float, b: float, c: float)  // the lengths of the sides
}

pub fn area(s: Shape) -> float
pub fn perimeter(s: Shape) -> float
pub fn largest(shapes: []Shape) -> Option[int]  // the index of the largest area; the first on a tie; None when empty
```

Use 3.141592653589793 for pi, and Heron's formula for a triangle.
