# Groups of anagrams

Write one file, `anagrams.dx`, a package with:

```
pub fn groups(words: List[string]) -> List[List[string]]
```

It puts together the words that are anagrams of one another, compared
in lower case ASCII. Within a group the words keep their order in the
input; the groups are in the order of their first word in the input.
A word given twice appears twice.
