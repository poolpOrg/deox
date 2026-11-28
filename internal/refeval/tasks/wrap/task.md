# Wrapping text

Write one file, `wrap.dx`, a package with:

```
pub fn wrap(text: string, width: size) -> List[string]
```

It splits `text` into words at white space and fills lines of at most
`width` runes (not bytes), one space between words, as many words on
a line as fit. A word longer than `width` stands on a line of its own,
unbroken. No line is empty: a text with no words gives no lines.
