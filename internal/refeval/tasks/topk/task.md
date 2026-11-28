# The most frequent words, with a heap

Write one file, `topk.dx`, a package with:

```
pub fn top(words: List[string], k: size) -> List[(string, int)]
```

It returns the `k` most frequent words with their counts, the most
frequent first, words of equal count in alphabetical order; fewer
when there are fewer than `k` distinct words. Use the prelude's
`Heap`.
