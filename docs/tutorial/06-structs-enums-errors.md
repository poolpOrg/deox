# 6. Structs, enums, match and errors

A small bank account, driven by text commands. The whole program first;
the sections below walk through it.

```dx file=code/06_types.dx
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

fn (a: Account) describe() -> string => f"{a.owner}: {a.balance}"

fn (a: mut Account) apply(c: Command) -> Result[(), BankError] {
    match c {
        Deposit(amount)  => a.balance += amount
        Withdraw(amount) => {
            if amount > a.balance {
                return Err(Insufficient(needed: amount, available: a.balance))
            }
            a.balance -= amount
        }
        Rename(to)       => a.owner = to
        Close            => return Err(Closed)
    }
    return Ok
}

fn amount(text: string) -> Result[int, BankError] {
    let n = strings.parse_int(text) or return Err(BadAmount(text: text))
    if n <= 0 { return Err(BadAmount(text: text)) }
    return Ok(n)
}

fn Command.parse(line: string) -> Result[Command, BankError] {
    let words = strings.split(line, " ")
    let verb = words.get(0) or ""
    let arg = words.get(1) or ""
    return match verb {
        "deposit"  => Ok(Deposit(amount: amount(arg)?))
        "withdraw" => Ok(Withdraw(amount: amount(arg)?))
        "rename"   => Ok(Rename(to: arg))
        "close"    => Ok(Close)
        other      => Err(UnknownCommand(word: other))
    }
}

fn run(a: mut Account, line: string) -> Result[(), BankError] {
    let c = Command.parse(line)?
    a.apply(c)?
    return Ok
}

fn main() {
    let mut acct = Account{ owner: "ada", balance: 100 }
    for line in ["deposit 50", "withdraw 500", "withdraw ten", "rename grace", "audit", "close"] {
        match run(&acct, line) {
            Ok(_)  => println(f"{line}: ok, {acct.describe()}")
            Err(e) => println(f"{line}: {e.message()}")
        }
    }

    let missing: Option[int] = None
    let n = missing or 7
    if let Some(v) = strings.parse_int("42") {
        println(f"parsed {v}, default {n}")
    }
}
```

```text output=code/06_types.dx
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
`fn (a: Account) describe()` reads the account. `fn (a: mut Account)
apply(...)` changes it; `mut` is explained in the next chapter.

A function that belongs with a type and has no value of it to be called
on, most often one that makes a value, is declared on the type: `fn
Command.parse(line: string)` is called as `Command.parse(line)`. It is
an ordinary function under the type's name. The library's types have
them too: `List[int].with_capacity(64)` is an empty list with room for
64 elements, and `List.filled(64, 0)` is 64 zeros.

## Enums carry data

An `enum` is one of several variants, and a variant may carry fields.
`Command.Deposit(amount: 50)` builds one. This is a C tagged union
whose tag the compiler keeps for you, Rust's `enum`, and what Python
spells with a union of dataclasses; Go has nothing like it.

Where the type wanted is already the enum, the variant is written
alone: a function that returns `Result[Command, BankError]` writes
`Ok(Deposit(amount: n))` and `Err(Closed)`. Where nothing says which
enum, as in `let c = Command.Close`, name it.

`match` takes an enum apart. The patterns name the variants and bind
their fields:

```dx part=code/06_types.dx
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

## More of match, and operators of your own

```dx file=code/06_patterns.dx
struct Money {
    cents: i64
}

fn (a: Money) add(b: Money) -> Money => Money{ cents: a.cents + b.cents }

fn (a: Money) neg() -> Money => Money{ cents: -a.cents }

fn (m: Money) format() -> string => f"{m.cents / 100}.{m.cents % 100:02}"

enum Order {
    Open(items: int, total: Money)
    Paid(total: Money)
    Cancelled
}

fn describe(code: int) -> string {
    return match code {
        200               => "ok"
        n @ 300..=399     => f"redirect {n}"
        n if n % 100 == 0 => f"round {n}"
        _                 => "other"
    }
}

fn add_item(o: mut Order, price: Money) {
    match mut o {
        Open(items, total) => {
            items += 1
            total += price
        }
        Paid(_)            => { }
        Cancelled          => o = Open(items: 1, total: price)
    }
}

fn main() {
    println(f"{describe(200)}, {describe(302)}, {describe(500)}, {describe(418)}")

    let coffee = Money{ cents: 350 }
    let tip = Money{ cents: 50 }
    println(f"{coffee + tip} and back: {coffee + tip + -tip}")

    let mut order = Order.Cancelled
    add_item(&order, coffee)
    add_item(&order, tip)
    if let Open(items, total) = order {
        println(f"{items} items, {total}")
    }
    println(f"an i8 holds {i8.min} to {i8.max}")
}
```

```text output=code/06_patterns.dx
ok, redirect 302, round 500, other
4.00 and back: 3.50
2 items, 4.00
an i8 holds -128 to 127
```

An arm may carry a guard, `n if n % 100 == 0`: it is taken when the
pattern matches and the condition holds, and the arms below are tried
when it does not. An arm with a guard covers nothing as far as the
compiler is concerned, so the match still ends in a `_`. `n @ 300..=399`
gives a name to what a pattern matched.

`match order` only reads. `match mut o` changes the value where it
lies: `items` and `total` are the fields of `o` itself, so `items += 1`
is all it takes, and the arm that binds nothing may replace `o` whole.
`if let Open(items, total) = mut order` does the same for one case.

`coffee + tip` is `coffee.add(tip)`. A type has an operator when it has
the method of that name in the one shape the operator needs: both sides
of the type, borrowed, and a new value of it returned. `-tip` is
`neg`, and `total += price` is `total = total + price`. Arithmetic
that can fail, a method that returns a `Result`, stays a method call.

Equality, ordering, hashing and formatting need no method: a struct or
an enum whose fields have them has them too. Without its `format()`,
`f"{total}"` would print `Money{cents: 400}`, and `Order` values
compare with `==` and `<`, variant by variant and then field by field.
`Money` declares `format()` because a price reads better as `4.00`;
a declared method replaces the derived one.

Every numeric type has its limits as constants: `i8.min`, `u32.max`,
`float.epsilon`.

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

```dx part=code/06_types.dx
fn run(a: mut Account, line: string) -> Result[(), BankError] {
    let c = Command.parse(line)?
    a.apply(c)?
    return Ok
}
```

`()` is the unit type, for a function that succeeds with nothing to
return, and a bare `Ok` is `Ok(())`, its success. `or` works on a `Result` as it does on an `Option`.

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
way out. A caller that does care reads it back: `err as? ParseError`
is the error itself when it is one, and `errors.find[ParseError](err)`
looks through the wraps for it. `fn main() -> Result[(), Error]` prints the error and exits
with a non-zero status. The last chapter uses all of this;
[`examples/errors.dx`](../../examples/errors.dx) is a tour of it.

Next: [ownership](07-ownership.md).
