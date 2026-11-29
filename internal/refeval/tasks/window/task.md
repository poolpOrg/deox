# The maximum of a sliding window

Write one file, `window.dx`, a package with:

```
pub fn window_max(xs: []int, k: size) -> List[int]
```

It returns the maximum of every window of `k` consecutive elements, in
order: `len - k + 1` values, none when `k` is 0 or more than the
length. It runs in linear time, keeping the candidates' indices in the
prelude's `Deque`.
