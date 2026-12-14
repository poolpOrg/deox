# 12. The project: a calculator

The course ends with a program of three parts that uses most of what
came before: a calculator that reads `2 * (3 + 4)` and answers 14, or
says what is wrong with the text and where.

It works as a compiler does, in three steps. The text is cut into
pieces, called tokens: numbers, operators, parentheses. The tokens are
arranged into a tree that says which operation applies to what. The
tree is evaluated. Each step is an exercise, and each exercise begins
with the code of the ones before it.

## A worked example

An expression is a tree because an operation has two sides, and each
side is an expression. An enum can hold values of itself:

```dx file=code/12_tree.dx
/// One of two operations.
enum Op {
    Add
    Multiply
}

/// An expression, as a tree: a number, or an operation on two smaller
/// expressions.
enum Expr {
    Literal(value: int)
    Binary(op: Op, left: Expr, right: Expr)
}

/// show writes a tree with every operation in parentheses.
fn show(e: Expr) -> string {
    return match e {
        Literal(value)                => f"{value}"
        Binary(Add, left, right)      => f"({show(left)} + {show(right)})"
        Binary(Multiply, left, right) => f"({show(left)} * {show(right)})"
    }
}

/// eval computes a tree's value: the value of a number is the number,
/// and the value of an operation comes from the values of its two sides.
fn eval(e: Expr) -> int {
    return match e {
        Literal(value)                => value
        Binary(Add, left, right)      => eval(left) + eval(right)
        Binary(Multiply, left, right) => eval(left) * eval(right)
    }
}

fn main() {
    // 1 + 2 * 3: the multiplication is one side of the addition.
    let product = Expr.Binary(op: Op.Multiply, left: Expr.Literal(value: 2), right: Expr.Literal(value: 3))
    let sum = Expr.Binary(op: Op.Add, left: Expr.Literal(value: 1), right: product)
    println(f"{show(sum)} = {eval(sum)}")

    // (1 + 2) * 3: the addition is one side of the multiplication.
    let first = Expr.Binary(op: Op.Add, left: Expr.Literal(value: 1), right: Expr.Literal(value: 2))
    let other = Expr.Binary(op: Op.Multiply, left: first, right: Expr.Literal(value: 3))
    println(f"{show(other)} = {eval(other)}")
}
```

- `Binary(op: Op, left: Expr, right: Expr)` is a case of `Expr` that
  holds two values of `Expr`. A `Literal` holds none, which is where a
  tree ends.
- The two trees hold the same three numbers and the same two
  operations. What differs is which operation is inside the other,
  and that decides the value.
- `show` and `eval` call themselves on the two sides. A function on a
  tree is most often written this way: a case for the leaf, and a
  case that does the same work on each side.
- A pattern may name a case inside a case: `Binary(Add, left, right)`
  takes an addition and no other operation.

Built and run, it prints:

```text output=code/12_tree.dx
(1 + (2 * 3)) = 7
((1 + 2) * 3) = 9
```

## Exercises

### Exercise 1: tokens

Write `tokens`, which cuts a text into its pieces. A number may have
several digits: `'7' - '0'` is 7, and a number is built digit by digit,
`value * 10 + digit`. Each token keeps the place where it starts, which
the later steps use to say where an error is.

```dx exercise=code/12_tokens
/// What a piece of an expression is.
enum Kind {
    Number(value: int)
    Plus
    Minus
    Times
    Over
    Open
    Close
}

/// A piece of an expression, and where it starts in the text.
struct Token {
    kind: Kind
    at: int
}

/// What can go wrong, and where in the text.
enum CalcError {
    BadCharacter(at: int)
    Expected(what: string, at: int)
    DivideByZero(at: int)
}

/// tokens cuts a text into its pieces: numbers, the four operators and
/// the two parentheses. Spaces separate pieces and are left out. Any
/// other character is an error, with its place.
fn tokens(text: string) -> Result[List[Token], CalcError] {
    panic("todo: tokens")
}
```

The tests:

```dx file=code/12_tokens/tokens_test.dx
fn kinds(text: string) -> List[Kind] {
    let mut out = [Kind][]
    for t in tokens(text) or [Token][] { out.push(t.kind) }
    return out
}

@test fn reads_a_number() => assert(kinds("42") == [Kind.Number(value: 42)], f"{kinds("42")}")

@test fn reads_the_operators_and_the_parentheses() {
    let want = [Kind.Plus, Kind.Minus, Kind.Times, Kind.Over, Kind.Open, Kind.Close]
    assert(kinds("+-*/()") == want, f"{kinds("+-*/()")}")
}

@test fn reads_an_expression() {
    let want = [
        Kind.Number(value: 1),
        Kind.Plus,
        Kind.Number(value: 20),
        Kind.Times,
        Kind.Number(value: 3),
    ]
    assert(kinds("1+20*3") == want, f"{kinds("1+20*3")}")
}

@test fn leaves_the_spaces_out() {
    assert(kinds(" 7  - 2 ") == kinds("7-2") && kinds("7-2").len() == 3, f"{kinds(" 7  - 2 ")}")
}

@test fn says_where_each_piece_starts() {
    let got = tokens("12 + (3)") or [Token][]
    let mut places = [int][]
    for t in got { places.push(t.at) }
    assert(places == [0, 3, 5, 6, 7], f"{places}")
}

@test fn refuses_another_character_and_says_where() {
    assert(tokens("2 x 3") == Err(CalcError.BadCharacter(at: 2)), "tokens of 2 x 3")
    assert(tokens("1 + 2 = 3") == Err(CalcError.BadCharacter(at: 6)), "tokens of 1 + 2 = 3")
}
```

### Exercise 2: parse

The tokens become a tree. `1 + 2 * 3` must become an addition whose
right side is a multiplication, and `10 - 4 - 3` a subtraction whose
left side is a subtraction. Three methods that call each other do it:

- a *factor* is a number, or a parenthesis, a whole expression, and
  the closing parenthesis;
- a *term* is a factor, and then, as long as a `*` or a `/` follows,
  another factor, each joined to what was read so far;
- an *expression* is the same thing with terms and `+` or `-`.

Multiplication binds tighter because a term is read whole before an
expression looks for its `+`. The tokenizer, the tree, a `Parser` with
`peek` and `here`, and `parse` itself are given; write `factor`,
`term` and `expression`. When what follows is not what a method needs,
it returns `Expected` with what it needed and the place.

```dx exercise=code/12_parse
/// What a piece of an expression is.
enum Kind {
    Number(value: int)
    Plus
    Minus
    Times
    Over
    Open
    Close
}

/// A piece of an expression, and where it starts in the text.
struct Token {
    kind: Kind
    at: int
}

/// What can go wrong, and where in the text.
enum CalcError {
    BadCharacter(at: int)
    Expected(what: string, at: int)
    DivideByZero(at: int)
}

/// tokens cuts a text into its pieces: numbers, the four operators and
/// the two parentheses. Spaces separate pieces and are left out. Any
/// other character is an error, with its place.
fn tokens(text: string) -> Result[List[Token], CalcError] {
    let mut out = [Token][]
    let mut i = 0
    while i < text.len() {
        let c = text[i]
        if c == ' ' {
            i += 1
            continue
        }
        if c >= '0' && c <= '9' {
            let start = i
            let mut value = 0
            while i < text.len() && text[i] >= '0' && text[i] <= '9' {
                value = value * 10 + (text[i] - '0') as int
                i += 1
            }
            out.push(Token{ kind: Number(value: value), at: start })
            continue
        }
        let kind = match c {
            '+' => Kind.Plus
            '-' => Kind.Minus
            '*' => Kind.Times
            '/' => Kind.Over
            '(' => Kind.Open
            ')' => Kind.Close
            _   => return Err(BadCharacter(at: i))
        }
        out.push(Token{ kind: kind, at: i })
        i += 1
    }
    return Ok(out)
}

/// One of the four operations.
enum Op {
    Add
    Subtract
    Multiply
    Divide
}

/// An expression, as a tree: a number, or an operation on two smaller
/// expressions. An operation keeps the place of its sign in the text,
/// for the error it may give.
enum Expr {
    Literal(value: int)
    Binary(op: Op, left: Expr, right: Expr, at: int)
}

/// sign returns the character an operation is written with.
fn sign(op: Op) -> string {
    return match op {
        Add      => "+"
        Subtract => "-"
        Multiply => "*"
        Divide   => "/"
    }
}

/// show writes an expression with every operation in parentheses, which
/// shows the shape of its tree.
fn show(e: Expr) -> string {
    return match e {
        Literal(value)             => f"{value}"
        Binary(op, left, right, _) => f"({show(left)} {sign(op)} {show(right)})"
    }
}

/// A parser reads the tokens from left to right. next counts the ones it
/// has read, and end is where the text ends.
struct Parser {
    tokens: List[Token]
    next: int
    end: int
}

/// peek returns the kind of the token the parser is at, and None when
/// it has read them all.
fn (p: Parser) peek() -> Kind? {
    if p.next >= p.tokens.len() { return None }
    return Some(p.tokens[p.next].kind)
}

/// here returns the place in the text of the token the parser is at.
fn (p: Parser) here() -> int {
    if p.next >= p.tokens.len() { return p.end }
    return p.tokens[p.next].at
}

/// parse turns a text into the tree of its expression.
fn parse(text: string) -> Result[Expr, CalcError] {
    let mut p = Parser{ tokens: tokens(text)?, next: 0, end: text.len() }
    let e = p.expression()?
    if p.next < p.tokens.len() { return Err(Expected(what: "an operator", at: p.here())) }
    return Ok(e)
}

/// factor reads a number, or an expression in parentheses.
fn (p: mut Parser) factor() -> Result[Expr, CalcError] {
    panic("todo: factor")
}

/// term reads factors joined by * and /, from left to right.
fn (p: mut Parser) term() -> Result[Expr, CalcError] {
    panic("todo: term")
}

/// expression reads terms joined by + and -, from left to right.
fn (p: mut Parser) expression() -> Result[Expr, CalcError] {
    panic("todo: expression")
}
```

The tests:

```dx file=code/12_parse/parse_test.dx
/// shown is the tree of a text, written by show, or "error".
fn shown(text: string) -> string {
    return match parse(text) {
        Ok(e)  => show(e)
        Err(_) => "error"
    }
}

@test fn a_number_is_a_tree_of_one() => assert(shown("42") == "42", shown("42"))

@test fn an_addition_has_two_sides() => assert(shown("1 + 2") == "(1 + 2)", shown("1 + 2"))

@test fn the_same_operators_group_from_the_left() {
    assert(shown("10 - 4 - 3") == "((10 - 4) - 3)", shown("10 - 4 - 3"))
    assert(shown("8 / 4 / 2") == "((8 / 4) / 2)", shown("8 / 4 / 2"))
}

@test fn times_and_over_come_before_plus_and_minus() {
    assert(shown("1 + 2 * 3") == "(1 + (2 * 3))", shown("1 + 2 * 3"))
    assert(shown("8 / 2 - 1") == "((8 / 2) - 1)", shown("8 / 2 - 1"))
}

@test fn parentheses_come_first() {
    assert(shown("(1 + 2) * 3") == "((1 + 2) * 3)", shown("(1 + 2) * 3"))
    assert(shown("2 * (3 + (4 - 1))") == "(2 * (3 + (4 - 1)))", shown("2 * (3 + (4 - 1))"))
}

@test fn a_missing_number_is_an_error_with_its_place() {
    assert(parse("1 + ") == Err(CalcError.Expected(what: "a number or (", at: 4)), "parse of 1 + ")
    assert(parse("2 * * 3") == Err(CalcError.Expected(what: "a number or (", at: 4)), "parse of 2 * * 3")
}

@test fn a_missing_parenthesis_is_an_error_with_its_place() {
    assert(parse("(1 + 2") == Err(CalcError.Expected(what: ")", at: 6)), "parse of (1 + 2")
}

@test fn two_numbers_side_by_side_are_an_error() {
    assert(parse("1 2") == Err(CalcError.Expected(what: "an operator", at: 2)), "parse of 1 2")
}
```

### Exercise 3: calculate

Write `eval`, which computes a tree's value and refuses a division by
zero, with the place of its `/`. Write `calculate`, which goes from a
text to a value through the two steps before, and `message`, which
turns an error into a sentence for a person, counting columns from
1.

```dx exercise=code/12_calculate
/// What a piece of an expression is.
enum Kind {
    Number(value: int)
    Plus
    Minus
    Times
    Over
    Open
    Close
}

/// A piece of an expression, and where it starts in the text.
struct Token {
    kind: Kind
    at: int
}

/// What can go wrong, and where in the text.
enum CalcError {
    BadCharacter(at: int)
    Expected(what: string, at: int)
    DivideByZero(at: int)
}

/// tokens cuts a text into its pieces: numbers, the four operators and
/// the two parentheses. Spaces separate pieces and are left out. Any
/// other character is an error, with its place.
fn tokens(text: string) -> Result[List[Token], CalcError] {
    let mut out = [Token][]
    let mut i = 0
    while i < text.len() {
        let c = text[i]
        if c == ' ' {
            i += 1
            continue
        }
        if c >= '0' && c <= '9' {
            let start = i
            let mut value = 0
            while i < text.len() && text[i] >= '0' && text[i] <= '9' {
                value = value * 10 + (text[i] - '0') as int
                i += 1
            }
            out.push(Token{ kind: Number(value: value), at: start })
            continue
        }
        let kind = match c {
            '+' => Kind.Plus
            '-' => Kind.Minus
            '*' => Kind.Times
            '/' => Kind.Over
            '(' => Kind.Open
            ')' => Kind.Close
            _   => return Err(BadCharacter(at: i))
        }
        out.push(Token{ kind: kind, at: i })
        i += 1
    }
    return Ok(out)
}

/// One of the four operations.
enum Op {
    Add
    Subtract
    Multiply
    Divide
}

/// An expression, as a tree: a number, or an operation on two smaller
/// expressions. An operation keeps the place of its sign in the text,
/// for the error it may give.
enum Expr {
    Literal(value: int)
    Binary(op: Op, left: Expr, right: Expr, at: int)
}

/// sign returns the character an operation is written with.
fn sign(op: Op) -> string {
    return match op {
        Add      => "+"
        Subtract => "-"
        Multiply => "*"
        Divide   => "/"
    }
}

/// show writes an expression with every operation in parentheses, which
/// shows the shape of its tree.
fn show(e: Expr) -> string {
    return match e {
        Literal(value)             => f"{value}"
        Binary(op, left, right, _) => f"({show(left)} {sign(op)} {show(right)})"
    }
}

/// A parser reads the tokens from left to right. next counts the ones it
/// has read, and end is where the text ends.
struct Parser {
    tokens: List[Token]
    next: int
    end: int
}

/// peek returns the kind of the token the parser is at, and None when
/// it has read them all.
fn (p: Parser) peek() -> Kind? {
    if p.next >= p.tokens.len() { return None }
    return Some(p.tokens[p.next].kind)
}

/// here returns the place in the text of the token the parser is at.
fn (p: Parser) here() -> int {
    if p.next >= p.tokens.len() { return p.end }
    return p.tokens[p.next].at
}

/// parse turns a text into the tree of its expression.
fn parse(text: string) -> Result[Expr, CalcError] {
    let mut p = Parser{ tokens: tokens(text)?, next: 0, end: text.len() }
    let e = p.expression()?
    if p.next < p.tokens.len() { return Err(Expected(what: "an operator", at: p.here())) }
    return Ok(e)
}

/// factor reads a number, or an expression in parentheses.
fn (p: mut Parser) factor() -> Result[Expr, CalcError] {
    match p.peek() {
        Some(Number(value)) => {
            p.next += 1
            return Ok(Literal(value: value))
        }
        Some(Open)          => {
            p.next += 1
            let inside = p.expression()?
            if p.peek() != Some(Kind.Close) { return Err(Expected(what: ")", at: p.here())) }
            p.next += 1
            return Ok(inside)
        }
        _                   => return Err(Expected(what: "a number or (", at: p.here()))
    }
}

/// term reads factors joined by * and /, from left to right.
fn (p: mut Parser) term() -> Result[Expr, CalcError] {
    let mut left = p.factor()?
    loop {
        let at = p.here()
        let op = match p.peek() {
            Some(Times) => Op.Multiply
            Some(Over)  => Op.Divide
            _           => return Ok(left)
        }
        p.next += 1
        left = Binary(op: op, left: left, right: p.factor()?, at: at)
    }
}

/// expression reads terms joined by + and -, from left to right.
fn (p: mut Parser) expression() -> Result[Expr, CalcError] {
    let mut left = p.term()?
    loop {
        let at = p.here()
        let op = match p.peek() {
            Some(Plus)  => Op.Add
            Some(Minus) => Op.Subtract
            _           => return Ok(left)
        }
        p.next += 1
        left = Binary(op: op, left: left, right: p.term()?, at: at)
    }
}

/// eval computes the value of a tree. A division by zero is an error,
/// with the place of its / in the text.
fn eval(e: Expr) -> Result[int, CalcError] {
    panic("todo: eval")
}

/// calculate computes the value of the expression a text holds.
fn calculate(text: string) -> Result[int, CalcError] {
    panic("todo: calculate")
}

/// message says what went wrong, with the place counted from 1 as
/// a person counts: "column 5: cannot divide by zero".
fn message(e: CalcError) -> string {
    panic("todo: message")
}
```

The tests:

```dx file=code/12_calculate/calculate_test.dx
@test fn evaluates_a_tree() {
    let product = Expr.Binary(op: Op.Multiply, left: Expr.Literal(value: 3), right: Expr.Literal(value: 4), at: 0)
    let tree = Expr.Binary(op: Op.Add, left: Expr.Literal(value: 2), right: product, at: 0)
    assert(eval(tree) == Ok(14), "eval of 2 + 3 * 4")
}

@test fn calculates_with_the_four_operators() {
    assert(calculate("1 + 2") == Ok(3), "1 + 2")
    assert(calculate("10 - 4 - 3") == Ok(3), "10 - 4 - 3")
    assert(calculate("6 * 7") == Ok(42), "6 * 7")
    assert(calculate("17 / 5") == Ok(3), "17 / 5")
}

@test fn calculates_in_the_right_order() {
    assert(calculate("1 + 2 * 3") == Ok(7), "1 + 2 * 3")
    assert(calculate("(1 + 2) * 3") == Ok(9), "(1 + 2) * 3")
    assert(calculate("2 * (3 + (4 - 1)) / 4") == Ok(3), "2 * (3 + (4 - 1)) / 4")
}

@test fn refuses_to_divide_by_zero_and_says_where() {
    assert(calculate("8 / 0") == Err(CalcError.DivideByZero(at: 2)), "8 / 0")
    assert(calculate("1 + 6 / (3 - 3)") == Err(CalcError.DivideByZero(at: 6)), "1 + 6 / (3 - 3)")
}

@test fn passes_on_the_errors_of_the_earlier_steps() {
    assert(calculate("2 x 3") == Err(CalcError.BadCharacter(at: 2)), "2 x 3")
    assert(calculate("(1 + 2") == Err(CalcError.Expected(what: ")", at: 6)), "(1 + 2")
}

@test fn writes_a_message_for_each_error() {
    assert(message(CalcError.DivideByZero(at: 4)) == "column 5: cannot divide by zero", message(CalcError.DivideByZero(at: 4)))
    assert(message(CalcError.Expected(what: ")", at: 6)) == "column 7: expected )", message(CalcError.Expected(what: ")", at: 6)))
    assert(message(CalcError.BadCharacter(at: 0)) == "column 1: this character has no meaning here", message(CalcError.BadCharacter(at: 0)))
}
```
