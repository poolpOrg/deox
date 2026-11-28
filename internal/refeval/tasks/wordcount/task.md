# Word counts in a file

Write one file, `wordcount.dx`, a package with this function:

```
pub fn count_words(path: string) -> Result[Map[string, int], Error]
```

It reads the file at `path` and counts how many times each word
occurs. A word is a run of characters between white space, compared in
lower case, with any of `.,;:!?"()` removed from its two ends; a word
that is left empty is not counted. A file that cannot be read is an
error whose message starts with `reading PATH: `, PATH being the path
as given.
