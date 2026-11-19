# 3. Structs, enums, match and errors

A small bank account, driven by text commands. The whole program first;
the sections below walk through it.

```aj file=code/03_types.aj
import "strings"

struct Account {
    owner: string
    balance: int
}

enum Command {
    Deposit(amount: int)
    Withdraw(amount: int)
    Rename(to: string)
    Close
}

enum BankError {
    Insufficient(needed: int, available: int)
    BadAmount(text: string)
    UnknownCommand(word: string)
    Closed
}

fn (e: BankError) message() -> string {
    return match e {
        Insufficient(needed, available) => f"need {needed}, have {available}"
        BadAmount(text)      => f"{text} is not an amount"
        UnknownCommand(word) => f"unknown command {word}"
        Closed               => "the account is closed"
    }
}

fn (a: Account) describe() -> string { return f"{a.owner}: {a.balance}" }

fn (a: inout Account) apply(c: Command) -> Result[(), BankError] {
    match c {
        Deposit(amount)  => a.balance += amount
        Withdraw(amount) => {
            if amount > a.balance {
                return Err(BankError.Insufficient(needed: amount, available: a.balance))
            }
            a.balance -= amount
        }
        Rename(to)       => a.owner = to.copy()
        Close            => return Err(BankError.Closed)
    }
    return Ok(())
}

fn amount(text: string) -> Result[int, BankError] {
    let n = strings.parse_int(text) or return Err(BankError.BadAmount(text: text.copy()))
    if n <= 0 { return Err(BankError.BadAmount(text: text.copy())) }
    return Ok(n)
}

fn Command.parse(line: string) -> Result[Command, BankError] {
    let words = strings.split(line, " ")
    let verb = words.get(0) or ""
    let arg = words.get(1) or ""
    return match verb {
        "deposit"  => Ok(Command.Deposit(amount: amount(arg)?))
        "withdraw" => Ok(Command.Withdraw(amount: amount(arg)?))
        "rename"   => Ok(Command.Rename(to: arg.copy()))
        "close"    => Ok(Command.Close)
        other      => Err(BankError.UnknownCommand(word: other.copy()))
    }
}

fn run(a: inout Account, line: string) -> Result[(), BankError] {
    let c = Command.parse(line)?
    a.apply(c)?
    return Ok(())
}

fn main() {
    var acct = Account{ owner: "ada", balance: 100 }
    for line in ["deposit 50", "withdraw 500", "withdraw ten", "rename grace", "audit", "close"] {
        match run(&acct, line) {
            Ok(_)  => print(f"{line}: ok, {acct.describe()}")
            Err(e) => print(f"{line}: {e.message()}")
        }
    }

    let missing: Option[int] = None
    let n = missing or 7
    if let Some(v) = strings.parse_int("42") {
        print(f"parsed {v}, default {n}")
    }
}
```

```text output=code/03_types.aj
deposit 50: ok, ada: 150
withdraw 500: need 500, have 150
withdraw ten: ten is not an amount
rename grace: ok, grace: 150
audit: unknown command audit
close: the account is closed
parsed 42, default 7
```

## Structs and methods

A `struct` has named fields. A value is built by naming them:
`Account{ owner: "ada", balance: 100 }`.

A method is a function with a receiver in front of its name, as in Go.
`fn (a: Account) describe()` reads the account. `fn (a: inout Account)
apply(...)` changes it; `inout` is explained in the next chapter.

A function that belongs with a type and has no value of it to be called
on, most often one that makes a value, is declared on the type: `fn
Command.parse(line: string)` is called as `Command.parse(line)`. It is
an ordinary function under the type's name. The library's types have
them too: `List[int].with_capacity(64)` is an empty list with room for
64 elements, and `List.filled(64, 0)` is 64 zeros.

## Enums carry data

An `enum` is one of several variants, and a variant may carry fields.
`Command.Deposit(amount: 50)` builds one. This is Rust's `enum` and
what Python spells with a union of dataclasses; Go has nothing like it.

`match` takes an enum apart. The patterns name the variants and bind
their fields:

```aj part=code/03_types.aj
fn (e: BankError) message() -> string {
    return match e {
        Insufficient(needed, available) => f"need {needed}, have {available}"
        BadAmount(text)      => f"{text} is not an amount"
        UnknownCommand(word) => f"unknown command {word}"
        Closed               => "the account is closed"
    }
}
```

Leave a variant out and the program does not compile; the error names
the missing case. Add a variant later and the compiler points at every
`match` that must learn about it.

## There is no null

A value that may be absent is an `Option[T]`: `Some(value)` or `None`.
`strings.parse_int` returns an `Option[int]`, and `words.get(0)` an
`Option[string]`. You cannot use the value without saying what happens
when it is missing. The short ways to say it:

- `x or default` is the value, or the default.
- `x or return ...`, `x or break`, `x or continue` leave instead.
- `x or panic("...")` when absence would be a bug.
- `if let Some(v) = x { ... }` runs the block when there is a value.

## Errors are values

A function that can fail returns `Result[T, E]`: `Ok(value)` or
`Err(error)`. The error type is yours, usually an enum with one variant
per way to fail, and a `message()` method for people.

`?` after a call propagates: if the result is an `Err`, the function
returns it at once; otherwise the expression is the value.

```aj part=code/03_types.aj
fn run(a: inout Account, line: string) -> Result[(), BankError] {
    let c = Command.parse(line)?
    a.apply(c)?
    return Ok(())
}
```

`()` is the unit type, for a function that succeeds with nothing to
return. `or` works on a `Result` as it does on an `Option`.

A `Result` cannot be dropped on the floor. Calling a fallible function
and ignoring what it returns is a compile error, shown in the next
chapter; `discard f()` says that you mean it.

When a function calls things that fail in different ways, the usual
shape is an enum with a variant per source: `Io(io.Error)`,
`Parse(ParseError)`. `?` lifts an `io.Error` into the variant whose
payload is that type, so no conversion is written. And when the caller
does not care which error it was, the function returns
`Result[T, Error]`: `Error` is the boxed interface that anything with a
`message()` satisfies, and `.wrap("while loading")` adds context on the
way out. `fn main() -> Result[(), Error]` prints the error and exits
with a non-zero status. The last chapter uses all of this;
[`examples/errors.aj`](../../examples/errors.aj) is a tour of it.

Next: [ownership](04-ownership.md).
