# Roman numerals

Write one file, `roman.dx`, a package with:

```
pub fn to_roman(n: int) -> Option[string]       // None outside 1..=3999
pub fn from_roman(s: string) -> Option[int]
```

`to_roman` writes the usual form, with the subtractive pairs `IV IX XL
XC CD CM`. `from_roman` accepts exactly the strings `to_roman`
writes, upper case, and returns None for anything else: `IIII`, `VX`,
`IC`, `MMMM`, lower case and the empty string are all None.
