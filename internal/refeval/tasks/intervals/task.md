# Merging intervals

Write one file, `intervals.dx`, a package with:

```
pub struct Interval {
    pub lo: int
    pub hi: int  // included
}

pub fn merge(xs: List[Interval]) -> List[Interval]
```

`merge` returns the union of the intervals, sorted by `lo`, with
intervals that overlap or touch (`[1, 3]` and `[4, 6]` touch, as
integers) merged into one. An interval with `hi < lo` is empty and
left out. The input is not changed.
