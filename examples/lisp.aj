// A small Lisp: numbers, symbols, lists, define, lambda, if, quote, and a
// few builtins. Environments are shared mutable boxes, so a lambda stored
// in the environment it closes over is a reference cycle for the
// collector to reclaim.
import "strings"

enum Value {
    Num(int)
    Sym(string)
    Bool(bool)
    List(List[Value])
    Lambda(ref Closure)
    Builtin(string)
}

struct Closure {
    params: List[string]
    body: Value
    env: ref mut Env
}

struct Env {
    vars: Map[string, Value]
    parent: Option[ref mut Env]
}

fn show(v: Value) -> string {
    return match v {
        Num(n)     => f"{n}"
        Sym(s)     => s.copy()
        Bool(b)    => if b { "#t" } else { "#f" }
        List(xs)   => {
            var parts = List[string]()
            for x in xs { parts.push(show(x)) }
            f"({strings.join(parts, " ")})"
        }
        Lambda(_)  => "<lambda>"
        Builtin(n) => f"<builtin {n}>"
    }
}

// ---- reading

fn tokenize(src: string) -> List[string] {
    let spaced = strings.replace(strings.replace(src, "(", " ( "), ")", " ) ")
    var out = List[string]()
    var it = strings.fields(spaced)
    while let Some(t) = it.next() { out.push(t) }
    return out
}

fn parse(tokens: List[string], pos: inout size) -> Result[Value, string] {
    let tok = match tokens.get(pos) {
        Some(t) => t.copy()
        None    => return Err("unexpected end of input")
    }
    pos += 1
    if tok == "(" {
        var items = List[Value]()
        loop {
            match tokens.get(pos) {
                Some(t) => { if t == ")" { pos += 1; break } }
                None    => return Err("missing )")
            }
            items.push(parse(tokens, &pos)?)
        }
        return Ok(Value.List(items))
    }
    if tok == ")" { return Err("unexpected )") }
    if tok == "#t" { return Ok(Value.Bool(true)) }
    if tok == "#f" { return Ok(Value.Bool(false)) }
    match strings.parse_int(tok) {
        Some(n) => return Ok(Value.Num(n))
        None    => return Ok(Value.Sym(tok))
    }
}

// ---- environments

fn lookup(env: ref mut Env, name: string) -> Option[Value] {
    match env.vars.get(name) {
        Some(v) => return Some(v.copy())
        None    => { }
    }
    return match env.parent {
        Some(p) => lookup(p.copy(), name)
        None    => None
    }
}

fn child_env(parent: own ref mut Env) -> ref mut Env {
    return ref mut Env{ vars: Map[string, Value](), parent: Some(parent) }
}

// ---- evaluation

fn eval_list(items: List[Value], env: ref mut Env) -> Result[List[Value], string] {
    var out = List[Value]()
    for x in items { out.push(eval(x.copy(), env.copy())?) }
    return Ok(out)
}

fn num(v: Value) -> Result[int, string] {
    return match v {
        Num(n) => Ok(n)
        _      => Err(f"not a number: {show(v)}")
    }
}

fn apply_builtin(name: string, args: own List[Value]) -> Result[Value, string] {
    if name == "+" || name == "*" || name == "-" {
        var acc = if name == "*" { 1 } else { 0 }
        var first = true
        for a in args {
            let n = num(a.copy())?
            if name == "+" { acc += n }
            else if name == "*" { acc *= n }
            else if first { acc = n }
            else { acc -= n }
            first = false
        }
        return Ok(Value.Num(acc))
    }
    if name == "<" || name == "=" {
        let a = num(args.get(0) or Value.Num(0))?
        let b = num(args.get(1) or Value.Num(0))?
        return Ok(Value.Bool(if name == "<" { a < b } else { a == b }))
    }
    if name == "car" || name == "cdr" || name == "null?" {
        let xs = match args.get(0) {
            Some(List(xs)) => xs.copy()
            _              => return Err(f"{name} needs a list")
        }
        if name == "null?" { return Ok(Value.Bool(xs.len() == 0)) }
        if xs.len() == 0 { return Err(f"{name} of an empty list") }
        if name == "car" { return Ok((xs.get(0) or Value.Num(0)).copy()) }
        var rest = List[Value]()
        for i in 1..xs.len() { rest.push((xs.get(i) or Value.Num(0)).copy()) }
        return Ok(Value.List(rest))
    }
    if name == "cons" {
        let head = (args.get(0) or Value.Num(0)).copy()
        var out = List[Value]()
        out.push(head)
        match args.get(1) {
            Some(List(xs)) => { for x in xs { out.push(x.copy()) } }
            _              => return Err("cons needs a list")
        }
        return Ok(Value.List(out))
    }
    if name == "list" { return Ok(Value.List(args)) }
    return Err(f"unknown builtin {name}")
}

fn eval(expr: own Value, env: ref mut Env) -> Result[Value, string] {
    match expr {
        Num(_) | Bool(_) | Lambda(_) | Builtin(_) => return Ok(expr)
        Sym(name)   => return Ok(lookup(env, name) or return Err(f"unbound symbol {name}"))
        List(items) => {
            if items.len() == 0 { return Ok(Value.List(List[Value]())) }
            let head = (items.get(0) or Value.Num(0)).copy()
            match head {
                Sym(form) => {
                    if form == "quote" { return Ok((items.get(1) or Value.Num(0)).copy()) }
                    if form == "if" {
                        let test = eval((items.get(1) or Value.Num(0)).copy(), env.copy())?
                        let branch: size = match test {
                            Bool(false) => 3
                            _           => 2
                        }
                        return eval((items.get(branch) or Value.Num(0)).copy(), env)
                    }
                    if form == "define" {
                        match items.get(1) {
                            Some(Sym(name)) => {
                                let v = eval((items.get(2) or Value.Num(0)).copy(), env.copy())?
                                env.vars.insert(name.copy(), v)
                                return Ok(Value.Sym(name.copy()))
                            }
                            Some(List(sig)) => {
                                // (define (name params...) body)
                                let name = match sig.get(0) {
                                    Some(Sym(n)) => n.copy()
                                    _            => return Err("define needs a name")
                                }
                                var params = List[string]()
                                for i in 1..sig.len() {
                                    match sig.get(i) {
                                        Some(Sym(p)) => params.push(p.copy())
                                        _            => return Err("parameters must be symbols")
                                    }
                                }
                                let body = (items.get(2) or Value.Num(0)).copy()
                                let f = Value.Lambda(ref Closure{ params: params, body: body, env: env.copy() })
                                env.vars.insert(name.copy(), f)
                                return Ok(Value.Sym(name))
                            }
                            _               => return Err("bad define")
                        }
                    }
                    if form == "lambda" {
                        var params = List[string]()
                        match items.get(1) {
                            Some(List(ps)) => {
                                for p in ps {
                                    match p {
                                        Sym(s) => params.push(s.copy())
                                        _      => return Err("parameters must be symbols")
                                    }
                                }
                            }
                            _              => return Err("lambda needs a parameter list")
                        }
                        let body = (items.get(2) or Value.Num(0)).copy()
                        return Ok(Value.Lambda(ref Closure{ params: params, body: body, env: env.copy() }))
                    }
                    if form == "begin" {
                        var last = Value.List(List[Value]())
                        for i in 1..items.len() {
                            last = eval((items.get(i) or Value.Num(0)).copy(), env.copy())?
                        }
                        return Ok(last)
                    }
                }
                _         => { }
            }
            // A call: evaluate the operator and the operands.
            let op = eval(head, env.copy())?
            var args = List[Value]()
            for i in 1..items.len() {
                args.push(eval((items.get(i) or Value.Num(0)).copy(), env.copy())?)
            }
            match op {
                Builtin(name) => return apply_builtin(name.copy(), args)
                Lambda(c)     => {
                    if c.params.len() != args.len() {
                        return Err(f"expected {c.params.len()} arguments, got {args.len()}")
                    }
                    let frame = child_env(c.env.copy())
                    for i in 0..args.len() {
                        frame.vars.insert((c.params.get(i) or "?").copy(), (args.get(i) or Value.Num(0)).copy())
                    }
                    return eval(c.body.copy(), frame)
                }
                _             => return Err(f"not a function: {show(op)}")
            }
        }
    }
}

fn global_env() -> ref mut Env {
    let env = ref mut Env{ vars: Map[string, Value](), parent: None }
    for name in ["+", "-", "*", "<", "=", "car", "cdr", "cons", "list", "null?"] {
        env.vars.insert(name.copy(), Value.Builtin(name.copy()))
    }
    return env
}

fn run(src: string, env: ref mut Env) -> Result[string, string] {
    let tokens = tokenize(src)
    var pos: size = 0
    var last = ""
    while pos < tokens.len() {
        let expr = parse(tokens, &pos)?
        let v = eval(expr, env.copy())?
        last = show(v)
    }
    return Ok(last)
}

fn main() {
    let env = global_env()
    let programs = [
        "(define (fact n) (if (< n 2) 1 (* n (fact (- n 1))))) (fact 10)",
        "(define add (lambda (a b) (+ a b))) (add 2 3)",
        "(define (map f xs) (if (null? xs) (quote ()) (cons (f (car xs)) (map f (cdr xs))))) (map (lambda (x) (* x x)) (list 1 2 3 4))",
        "(define (fib n) (if (< n 2) n (+ (fib (- n 1)) (fib (- n 2))))) (fib 20)",
        "(car (quote ()))",
        "(undefined 1 2)",
    ]
    for p in programs {
        match run(p.copy(), env.copy()) {
            Ok(out)  => print(out)
            Err(msg) => print(f"error: {msg}")
        }
    }
}
