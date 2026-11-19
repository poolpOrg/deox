enum Tok {
    Num(int)
    End
}
struct Token {
    tok: Tok
    pos: size
}
struct P {
    toks: List[Token]
    at: size
}
fn (p: P) peek() -> borrow Token {
    return p.toks.get(p.at) or panic("past the end")
}
fn main() {
    var p = P{ toks: List[Token](), at: 0 }
    p.toks.push(Token{ tok: Tok.Num(7), pos: 0 })
    match p.peek().tok {
        Num(v) => print(f"num {v}")
        End    => print("end")
    }
}
