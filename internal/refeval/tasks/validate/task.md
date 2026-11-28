# Checks in a task scope

Write one file, `validate.dx`, a package with:

```
pub fn check(n: int) -> Result[int, Error]
pub fn check_all(nums: List[int]) -> Result[int, Error]
```

`check` returns `n * n`, or an error with the message `negative: N`
for a negative `n`. `check_all` runs `check` on every number, each as
a task of one task scope from the package `task`, and returns the sum
of the squares, or the first error the scope reports.
