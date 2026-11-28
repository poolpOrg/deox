# A counter shared by tasks

Write one file, `counter.dx`, a package with:

```
pub fn count(tasks: int, each: int) -> int
```

It starts `tasks` tasks that each add one to a shared counter `each`
times, waits for all of them, and returns the counter. The counter is
a `sync.mutex`; the tasks are waited for with a `sync.wait_group`.
