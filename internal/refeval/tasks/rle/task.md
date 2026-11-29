# Run-length encoding

Write one file, `rle.dx`, a package with:

```
pub fn encode(s: string) -> string
pub fn decode(s: string) -> Result[string, Error]
```

`encode` writes each run of a repeated byte as its count in decimal
and the byte, `aaab` as `3a1b`. The input has no digits. `decode` does
the reverse, and fails on text that is not such an encoding: a byte
without a count before it, a count of zero, or a count at the end
without a byte. A count may have several digits, `12x`.
