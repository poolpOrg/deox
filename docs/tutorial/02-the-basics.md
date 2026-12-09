# 2. The basics

What a source file holds, how names are bound, and how a function is
written.

```dx file=code/02_basics.dx
// A comment runs to the end of the line.
/* A block comment
   can span lines. */

/// A doc comment documents what follows it: here, a package-level value.
let greeting = "hello"

/// A package-level let mut is shared by every function of the package.
let mut calls = 0

fn add(a: int, b: int) -> int => a + b

fn divmod(a: int, b: int) -> (int, int) => (a / b, a % b)

fn shout(text: string) {
    calls += 1
    println(f"{text}!")
}

fn main() {
    let x = 40     // let: bound once
    let mut y = 1  // let mut: may be assigned again
    y = y + 1
    println(f"{greeting}: {add(x, y)}")

    let (q, r) = divmod(17, 5)
    println(f"17 = 5 * {q} + {r}")

    let mut size_word: string  // declared here, assigned on every path below
    if x > 10 {
        size_word = "big"
    } else {
        size_word = "small"
    }
    println(size_word)

    let n = 1
    {
        let label = "inner"  // a name of its own: n is still in scope
        println(label)
    }
    println(f"{n}")

    shout("hey")
    shout("ho")
    println(f"shout ran {calls} times")
}
```

```text output=code/02_basics.dx
hello: 42
17 = 5 * 3 + 2
big
inner
1
hey!
ho!
shout ran 2 times
```

## A file

A program is one or more `.dx` files in a directory, one of which
declares `fn main()`. The order of the declarations does not matter:
`main` may call a function declared below it. A statement ends at the
end of its line, so there are no semicolons to write, though `;` may
put two statements on one line. A line that carries on to the next
ends with an operator or a comma; it never begins with one.

Comments run from `//` to the end of the line, or sit between `/*` and
`*/`, which do not nest. `///` documents the declaration below it, and
it is what `deox doc` prints.

Names are made of letters, digits and `_`, start with a letter or `_`,
and any Unicode letter counts. Case means nothing to the compiler:
`pub`, not a capital letter, is what exports a name (chapter 12). The
reserved words are listed in [SYNTAX.md](../../SYNTAX.md) §2, and using
one as a name is an error that says so.

## let and let mut

`let` binds a name to a value once. `let mut` binds a variable, which may
be assigned again. The type follows the name after a colon, or is
inferred from the value.

```dx fragment
let limit = 10           // an int, never reassigned
let ratio: float = 0.5     // the type written out
let mut count = 0        // a variable
count += 1
```

A `let` always has a value. A `let mut` may be declared with its type and
no value, as `size_word` is above, but every path must assign it before
it is read, and the compiler checks that every path does.

There are no zero values: a variable holds what was put in it. When a
default is what you want, ask for it: `int()` is 0 and `string()` is
empty (next chapter).

## Scope

A name lives until the end of the block that declares it. A local
does not take the name of another local of its function, even in an
inner block: it gets a name of its own, as `label` does above, and a
reader never has to work out which `n` a line means. The one exception
is a pattern that narrows the local it matches, `if let Some(x) = x`
(chapter 5). Two declarations of one name in the same block are
refused too, so a value is never silently replaced by another of the
same name:

```dx fails=code/02_redeclare.dx
fn main() {
    let total = 10
    let total = total + 1
    println(f"{total}")
}
```

```text error
code/02_redeclare.dx:3:9: total is already declared at 2:9; rename one of them
1 error(s)
```

Write `let mut total = 10` and then `total += 1`, or give the second value
a name of its own.

A `let` or `let mut` outside any function is package-level, like `greeting`
and `calls` above, and every function of the package sees it. A
package-level `let` is computed once, before `main` starts. A
package-level `let mut` holds only plain values such as numbers, since
every task of the program can reach it.

## Functions

`fn name(param: Type, ...) -> Result` declares a function, and one with
no arrow returns nothing. In a block, a value is returned with
`return`, which is always written. A body that is one expression may be
written `=> expression` instead, as `add` is above: it is the block
`{ return a + b }`, and `deox fmt` writes it that way when the
declaration fits on one line. Several values come back as a tuple,
`-> (int, int)`, which the caller takes apart with `let (q, r) = ...`.

Parameters are borrowed by default: the function reads them and the
caller keeps them. Chapter 7 covers `mut`, which lets a function change
the caller's value, and what happens when a body keeps a parameter, and
chapter 6 covers methods.

## Printing

`println(s)` writes a string and a newline to standard output, and
`eprintln(s)` writes them to standard error. `print(s)` and
`eprint(s)` write the string alone, for a line made of several pieces.
All four take as many things to print as you give them and put one
space between them: `println("total:", n, "of", max)`. A number, a
bool, a list or a struct of yours is written as an f-string writes
it. An f-string is for the rest: text without the spaces, or a format,
`println(f"{n}/{max}")`. The braces hold any expression, followed by a
format after a colon if you want one: `{x:.2f}`, `{n:08b}`, `{s:-10}`.

`println` and `print` take a destination too, by name: `to:` is
anything with a `write` method, as a file, a socket and standard error
have. The line is written there by one call of it.

```dx fragment
println("listening on 8080")
println("cannot bind 8080", to: os.stderr())    // import "os"
println("hello", to: conn)                      // a net.Conn
println("a line of the report", to: &buffer)    // & when write changes it
```

A write that fails is dropped, as one to standard output is. Where
that matters, call `write` and read its result (chapter 6).

Next: [types](03-types.md).
