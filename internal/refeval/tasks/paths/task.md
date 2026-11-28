# Paths by extension

Write one file, `paths.dx`, a package with:

```
pub fn by_extension(paths: List[string]) -> List[string]
```

It cleans every path (`a//b/./c/../d.txt` is `a/b/d.txt`), drops
repeats of a cleaned path, and groups the file names by extension. It
returns one line per extension, `EXT: NAME NAME ...`, the extension
with its dot (`none` for a name without one), lines in alphabetical
order of their extension and names, which are the last element of the
path, in alphabetical order within a line. Use the package `path`.
