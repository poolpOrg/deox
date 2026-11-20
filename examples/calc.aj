// calc: a calculator with variables and one-line functions.
//
//   calc            evaluate each line of standard input
//   calc selftest   run a fixed script, mistakes included
//
// A line is an expression, `name = expr`, or `f(a, b) = expr`. The
// operators are + - * / % and ^ (which binds tightest and to the
// right), unary minus, and the comparisons, which give 1 or 0. sqrt,
// abs, min and max are built in. A line is cut into tokens, parsed by
// precedence climbing into a tree, and the tree is evaluated; a
// mistake is reported with the column it was found at and the session
// goes on.
import "math"
import "os"
import "strings"

link "m"

enum Op {
    Add
    Sub
    Mul
    Div
    Mod
    Pow
    Lt
    Le
    Gt
    Ge
    Eq
}

enum Tok {
    Num(f64)
    Name(string)
    Oper(Op)
    Open
    Close
    Comma
    Assign
    End
}

struct Token {
    tok: Tok
    pos: size
    text: string
}

enum Expr {
    Num(f64)
    Var(name: string, pos: size)
    Neg(ref Expr)
    Bin(op: Op, lhs: ref Expr, rhs: ref Expr, pos: size)
    Call(name: string, args: List[ref Expr], pos: size)
}

enum CalcError {
    BadChar(pos: size, c: u8)
    Unexpected(pos: size, found: string, wanted: string)
    Unbound(pos: size, name: string)
    NoFunction(pos: size, name: string)
    Arity(pos: size, name: string, want: size, got: size)
    DivideByZero(pos: size)
    TooDeep(pos: size, name: string)
    BadTarget(pos: size)
}

// describe returns where the mistake is and what to say about it.
fn (e: CalcError) describe() -> (size, string) {
    return match e {
        BadChar(pos, c)                => (pos, f"unexpected character 0x{c:02x}")
        Unexpected(pos, found, wanted) => (pos, f"found {found} where {wanted} was expected")
        Unbound(pos, name)             => (pos, f"{name} has no value")
        NoFunction(pos, name)          => (pos, f"there is no function {name}")
        Arity(pos, name, want, got)    => (pos, f"{name} takes {want} argument{if want == 1 { "" } else { "s" }}, not {got}")
        DivideByZero(pos)              => (pos, "division by zero")
        TooDeep(pos, name)             => (pos, f"{name} calls itself without end")
        BadTarget(pos)                 => (pos, "only a name or a function of names can stand before =")
    }
}

// ---- tokens

fn is_digit(c: u8) -> bool {
    return c >= '0' && c <= '9'
}

fn is_letter(c: u8) -> bool {
    return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

fn lex(src: string) -> Result[List[Token], CalcError] {
    var out = List[Token]()
    var i: size = 0
    while i < src.len() {
        let c = src[i]
        let start = i
        if c == ' ' || c == '\t' || c == '\r' {
            i += 1
            continue
        }
        let tok = if is_digit(c) || c == '.' {
            while i < src.len() && (is_digit(src[i]) || src[i] == '.') { i += 1 }
            if i < src.len() && (src[i] == 'e' || src[i] == 'E') {
                i += 1
                if i < src.len() && (src[i] == '+' || src[i] == '-') { i += 1 }
                while i < src.len() && is_digit(src[i]) { i += 1 }
            }
            let text = src[start..i]
            Tok.Num(strings.parse_float(text) or return Err(CalcError.Unexpected(pos: start, found: text.copy(), wanted: "a number")))
        } else if is_letter(c) {
            while i < src.len() && (is_letter(src[i]) || is_digit(src[i])) { i += 1 }
            Tok.Name(src[start..i].copy())
        } else {
            let wide = (c == '<' || c == '>' || c == '=') && i + 1 < src.len() && src[i + 1] == '='
            i += if wide { 2 } else { 1 }
            match c {
                '+' => Tok.Oper(Op.Add)
                '-' => Tok.Oper(Op.Sub)
                '*' => Tok.Oper(Op.Mul)
                '/' => Tok.Oper(Op.Div)
                '%' => Tok.Oper(Op.Mod)
                '^' => Tok.Oper(Op.Pow)
                '(' => Tok.Open
                ')' => Tok.Close
                ',' => Tok.Comma
                '<' => Tok.Oper(if wide { Op.Le } else { Op.Lt })
                '>' => Tok.Oper(if wide { Op.Ge } else { Op.Gt })
                '=' => if wide { Tok.Oper(Op.Eq) } else { Tok.Assign }
                _   => return Err(CalcError.BadChar(pos: start, c: c))
            }
        }
        out.push(Token{ tok: tok, pos: start, text: src[start..i].copy() })
    }
    out.push(Token{ tok: Tok.End, pos: src.len(), text: "the end of the line" })
    return Ok(out)
}

// ---- parsing

struct Parser {
    toks: List[Token]
    at: size
}

fn (p: Parser) peek() -> borrow Token {
    return p.toks.get(p.at) or panic("calc: read past the end token")
}

fn (p: Parser) tok() -> borrow Tok {
    let t = p.peek()
    return t.tok
}

fn (p: Parser) unexpected(wanted: string) -> CalcError {
    let t = p.peek()
    return CalcError.Unexpected(pos: t.pos, found: t.text.copy(), wanted: wanted.copy())
}

// finish checks that the whole line was used.
fn (p: Parser) finish() -> Result[(), CalcError] {
    if p.at + 1 != p.toks.len() { return Err(p.unexpected("an operator")) }
    return Ok(())
}

// power returns how tightly an operator binds on its left and right;
// ^ binds its right side looser than its left, so it groups rightwards.
fn power(op: Op) -> (int, int) {
    return match op {
        Lt | Le | Gt | Ge | Eq => (1, 2)
        Add | Sub              => (3, 4)
        Mul | Div | Mod        => (5, 6)
        Pow                    => (10, 9)
    }
}

fn (p: inout Parser) primary() -> Result[ref Expr, CalcError] {
    let pos = p.peek().pos
    let tok = p.tok().copy()
    match own tok {
        Num(v)     => { p.at += 1; return Ok(ref Expr.Num(v)) }
        // Unary minus binds tighter than * and looser than ^: -2^2 is -4.
        Oper(Sub)  => { p.at += 1; return Ok(ref Expr.Neg(p.expr(7)?)) }
        Open       => {
            p.at += 1
            let inner = p.expr(0)?
            match p.tok() {
                Close => { p.at += 1 }
                _     => return Err(p.unexpected(")"))
            }
            return Ok(inner)
        }
        Name(name) => {
            p.at += 1
            match p.tok() {
                Open => { }
                _    => return Ok(ref Expr.Var(name: name, pos: pos))
            }
            p.at += 1
            var args = List[ref Expr]()
            loop {
                match p.tok() {
                    Close => break
                    Comma => { if args.len() == 0 { return Err(p.unexpected("an argument")) } else { p.at += 1 } }
                    _     => { if args.len() > 0 { return Err(p.unexpected(", or )")) } }
                }
                args.push(p.expr(0)?)
            }
            p.at += 1
            return Ok(ref Expr.Call(name: name, args: args, pos: pos))
        }
        _          => return Err(p.unexpected("a value"))
    }
}

fn (p: inout Parser) expr(min: int) -> Result[ref Expr, CalcError] {
    var lhs = p.primary()?
    loop {
        let pos = p.peek().pos
        let op = match p.tok() {
            Oper(op) => op
            _        => break
        }
        let (left, right) = power(op)
        if left < min { break }
        p.at += 1
        let rhs = p.expr(right)?
        lhs = ref Expr.Bin(op: op, lhs: lhs, rhs: rhs, pos: pos)
    }
    return Ok(lhs)
}

// ---- evaluation

struct Func {
    params: List[string]
    body: ref Expr
}

struct Session {
    vars: Map[string, f64]
    funcs: Map[string, Func]
}

fn truth(b: bool) -> f64 {
    return if b { 1.0 } else { 0.0 }
}

fn apply(op: Op, a: f64, b: f64, pos: size) -> Result[f64, CalcError] {
    return match op {
        Add => Ok(a + b)
        Sub => Ok(a - b)
        Mul => Ok(a * b)
        Div => if b == 0.0 { Err(CalcError.DivideByZero(pos)) } else { Ok(a / b) }
        Mod => if b == 0.0 { Err(CalcError.DivideByZero(pos)) } else { Ok(a - b * math.floor(a / b)) }
        Pow => Ok(math.pow(a, b))
        Lt  => Ok(truth(a < b))
        Le  => Ok(truth(a <= b))
        Gt  => Ok(truth(a > b))
        Ge  => Ok(truth(a >= b))
        Eq  => Ok(truth(a == b))
    }
}

fn builtin(name: string, args: List[f64], pos: size) -> Option[Result[f64, CalcError]] {
    let want: size = match name {
        "sqrt" | "abs" => 1
        "min" | "max"  => 2
        _              => return None
    }
    if args.len() != want {
        return Some(Err(CalcError.Arity(pos: pos, name: name.copy(), want: want, got: args.len())))
    }
    let a = args.get(0) or 0.0
    let b = args.get(1) or 0.0
    return Some(Ok(match name {
        "sqrt" => math.sqrt(a)
        "abs"  => math.abs(a)
        "min"  => math.fmin(a, b)
        _      => math.fmax(a, b)
    }))
}

// A function that calls itself has no way to stop, and the task's stack
// is small, so the depth of calls is bounded.
let max_depth = 64

// eval walks the tree. A name is a parameter of the function being
// applied before it is a variable of the session.
fn eval(e: ref Expr, s: Session, locals: Map[string, f64], depth: int) -> Result[f64, CalcError] {
    match e {
        Num(v)                 => return Ok(v)
        Neg(x)                 => return Ok(-eval(x, s, locals, depth)?)
        Var(name, pos)         => {
            if let Some(v) = locals.get(name) { return Ok(v) }
            return Ok(s.vars.get(name) or return Err(CalcError.Unbound(pos: pos, name: name.copy())))
        }
        Bin(op, lhs, rhs, pos) => return apply(op, eval(lhs, s, locals, depth)?, eval(rhs, s, locals, depth)?, pos)
        Call(name, args, pos)  => {
            var values = List[f64]()
            for a in args { values.push(eval(a, s, locals, depth)?) }
            if let Some(r) = builtin(name, values, pos) { return r }
            let f = s.funcs.get(name) or return Err(CalcError.NoFunction(pos: pos, name: name.copy()))
            if f.params.len() != values.len() {
                return Err(CalcError.Arity(pos: pos, name: name.copy(), want: f.params.len(), got: values.len()))
            }
            if depth >= max_depth { return Err(CalcError.TooDeep(pos: pos, name: name.copy())) }
            var frame = Map[string, f64]()
            for i in 0..values.len() {
                frame.insert((f.params.get(i) or "").copy(), values.get(i) or 0.0)
            }
            return eval(f.body, s, frame, depth + 1)
        }
    }
}

// ---- lines

// run_line evaluates one line and returns what to print. What stands
// before an = was parsed as an expression: a name there is a variable
// to set, a call of names is a function to define.
fn run_line(s: inout Session, line: string) -> Result[string, CalcError] {
    var p = Parser{ toks: lex(line)?, at: 0 }
    let head = p.expr(0)?
    let at = p.peek().pos
    let defines = match p.tok() {
        Assign => true
        _      => false
    }
    if !defines {
        p.finish()?
        return Ok(f"{eval(head, s, Map[string, f64](), 0)?:.10g}")
    }
    p.at += 1
    let body = p.expr(0)?
    p.finish()?
    match head {
        Var(name, _)        => {
            let v = eval(body, s, Map[string, f64](), 0)?
            s.vars.insert(name.copy(), v)
            return Ok(f"{name} = {v:.10g}")
        }
        Call(name, args, _) => {
            var params = List[string]()
            for a in args {
                match a {
                    Var(param, _) => params.push(param.copy())
                    _             => return Err(CalcError.BadTarget(at))
                }
            }
            let shown = f"{name}({strings.join(params, ", ")}) defined"
            s.funcs.insert(name.copy(), Func{ params: params, body: body })
            return Ok(shown)
        }
        _                   => return Err(CalcError.BadTarget(at))
    }
}

// report prints a line's result, or its mistake under a caret.
fn report(s: inout Session, line: string, echo: bool) {
    if strings.trim_space(line).len() == 0 { return }
    if echo { print(f"> {line}") }
    match run_line(&s, line) {
        Ok(text) => print(text)
        Err(e)   => {
            let (pos, what) = e.describe()
            if echo { print(f"  {strings.repeat(" ", pos)}^") }
            print(f"error at column {pos + 1}: {what}")
        }
    }
}

fn selftest() {
    var s = Session{ vars: Map[string, f64](), funcs: Map[string, Func]() }
    // The second half is mistakes: each is reported and the session goes on.
    let script = "1 + 2 * 3\n(1 + 2) * 3\n2 ^ 3 ^ 2\n-2 ^ 2\n2 * -3\n10 - 4 - 3\n7 % 3 + -7 % 3\n1 / 3\nx = 3 * (2 + 1)\ny = x ^ 0.5 + 1e2\nx < y\nx >= y == 0\n1.5e3 / 4\nsqrt(2) * sqrt(2) == 2\nmax(min(x, 4), abs(-2.5))\nf(a, b) = a * b + 1\nf(x, 2)\nhyp(a, b) = sqrt(a ^ 2 + b ^ 2)\nhyp(3, 4) + f(1, 1)\nzero() = 0\nzero() + 1\nx = x + 1\ng(x) = x * 2\ng(5) + x\n1 +\n2 * (3 + 4\n3 $ 4\n1.2.3 + 1\nnope + 1\nnope(1)\nf(1)\nsqrt(1, 2)\n1 / (x - x)\n5 % 0\n1 2\nf(1,, 2)\n()\nloop(n) = loop(n + 1)\nloop(0)\nx != 2\nf(a, = 3\nf(a, 2) = a\n3 = x\nx = 1 = 2\nx"
    for line in strings.lines(script) { report(&s, line, true) }
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        selftest()
        return Ok(())
    }
    if args.len() > 1 {
        eprint("usage: calc | calc selftest")
        os.exit(2)
    }
    var s = Session{ vars: Map[string, f64](), funcs: Map[string, Func]() }
    var lines = os.stdin_lines()
    while let Some(line) = lines.read_line()? {
        report(&s, line, false)
    }
    return Ok(())
}
