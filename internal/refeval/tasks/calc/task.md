# A calculator

Write one file, `calc.dx`, a package with:

```
pub fn eval(src: string) -> Result[int, Error]
```

It evaluates an integer expression with `+ - * / %`, unary minus,
parentheses and white space, with the usual precedence (`*`, `/` and
`%` bind tighter than `+` and `-`, and each associates to the left).
`/` and `%` truncate toward zero, as in C. Errors, by their message:
`division by zero`, `unexpected end` when the expression stops short,
and `unexpected 'C' at N` for a byte C at offset N that cannot stand
there (a stray `)` included).
