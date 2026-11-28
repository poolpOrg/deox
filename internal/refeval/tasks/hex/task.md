# Hexadecimal, by hand

Write one file, `hex.dx`, a package with:

```
pub fn encode(data: string) -> string               // each byte as two lower-case hex digits
pub fn decode(text: string) -> Result[string, Error]
```

`decode` accepts upper and lower case digits. Its errors, by message:
`odd length` for an odd number of digits, and `invalid digit 'C' at
N` for a byte C at offset N that is not a hex digit. Write the
conversion yourself rather than with a package of the library.
