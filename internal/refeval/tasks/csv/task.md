# Fields of a CSV line

Write one file, `csv.dx`, a package with:

```
pub fn parse_line(line: string) -> Result[List[string], Error]
```

The fields are separated by commas. A field may be quoted with `"`; a
quoted field may hold commas, and `""` inside it stands for one `"`.
Outside quotes, characters are taken as they are, spaces included. An
empty line is one empty field. A quote that is not closed, or a
closing quote followed by anything but a comma or the end, is an
error.
