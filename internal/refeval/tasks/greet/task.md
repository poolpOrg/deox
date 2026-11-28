# A command with flags

Write one file, `greet.dx`, a package for a command:

```
pub fn run(args: List[string]) -> Result[string, Error]
fn main() -> Result[(), Error]   // prints what run(os.args()) returns
```

`args` is the command line as `os.args()` gives it, the program's name
first. The flags, parsed with the package `flag`:

- `--name NAME` or `-n NAME`, the name to greet, `world` by default;
- `--count N` or `-c N`, how many lines to write, 1 by default;
- `--shout`, which writes the lines in upper case.

`run` returns `count` lines `hello, NAME`, each ending in a newline,
followed by one line `and A` for each positional argument A, in
order. An unknown flag, or a count below zero, is an error; a negative
count's message is `count must not be negative`.
