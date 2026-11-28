# A configuration file, with errors that say where

Write one file, `config.dx`, a package with:

```
pub enum ConfigError {
    Syntax(line: int)               // a line that is not blank, a comment or key = value
    Duplicate(line: int, key: string)
    BadPort(line: int, value: string)
}

pub fn parse(text: string) -> Result[Map[string, string], ConfigError]
pub fn port(text: string) -> Result[int, ConfigError]
```

The text is lines of `key = value`, with white space around the key
and the value trimmed. A blank line and a line whose first non-blank
character is `#` are skipped. Lines count from 1. A key given twice is
`Duplicate` at its second line. `port` parses the text and returns the
value of the key `port` as an integer from 1 to 65535, `8080` when the
key is absent, and `BadPort` at its line when it is anything else.

`ConfigError` is an `Error`: its message is `line N: expected key =
value`, `line N: duplicate key KEY` or `line N: bad port VALUE`.
