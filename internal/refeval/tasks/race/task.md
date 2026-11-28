# The first to finish, with a deadline

Write one file, `race.dx`, a package with:

```
pub fn first_done(delays_ms: List[int], timeout_ms: int) -> Option[size]
```

It starts one task per delay; task `i` sleeps `delays_ms[i]`
milliseconds and reports `i`. It returns the index of the first task
to report, or `None` when none has reported after `timeout_ms`
milliseconds. It does not wait for the others to finish.
