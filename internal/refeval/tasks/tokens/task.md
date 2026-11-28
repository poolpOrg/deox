# The tokens of an expression

Write one file, `tokens.dx`, a package that splits an arithmetic
expression into tokens:

```
pub enum Kind { Number, Ident, Op, LParen, RParen }

pub struct Token {
    pub kind: Kind
    pub text: string  // the token's text in the input
    pub at: size      // the byte offset where it starts
}

pub fn tokenize(src: string) -> Result[List[Token], Error]
```

A number is a run of ASCII digits, an identifier an ASCII letter or `_`
followed by letters, digits and `_`, an operator one of `+ - * / %`.
White space separates tokens and is skipped. Any other byte is an
error whose message is `unexpected 'C' at N`, C the byte and N its
offset.
