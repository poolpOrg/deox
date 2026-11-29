# A pool of workers on channels

Write one file, `workers.dx`, a package with:

```
pub fn word_lengths(words: List[string], workers: int) -> List[size]
```

It returns the length in bytes of every word, in the order of
`words`, computed by `workers` tasks (at least one, even when
`workers` is zero or less) that take the words from one channel and
send their results on another.
