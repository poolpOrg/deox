# An iterator of one's own

Write one file, `fib.dx`, a package with an iterator over the
Fibonacci numbers, 0, 1, 1, 2, 3, 5 and so on, that works with the
prelude's iterator functions (`take`, `filter`, `collect` and the
others) and with `for`:

```
pub fn fibs() -> Fibs        // an iterator of i64 that ends before the first value that would overflow
pub fn even_sum(limit: i64) -> i64   // the sum of the even Fibonacci numbers not above limit
```
