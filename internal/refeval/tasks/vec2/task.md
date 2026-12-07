# Operators on a vector type

Write one file, `vec2.dx`, a package with a two-dimensional vector of
`float` on which the operators work:

```
pub struct Vec2 {
    pub x: float
    pub y: float
}
```

- `a + b`, `a - b` and `-a`, component by component;
- `a * k` for an `float` `k`, scaling;
- `a == b` when both components are equal;
- `a < b` comparing by length, then by `x`, then by `y`;
- and the functions `pub fn dot(a: Vec2, b: Vec2) -> float` and
  `pub fn (v: Vec2) len() -> float`, the Euclidean length.
