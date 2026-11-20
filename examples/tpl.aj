// tpl: fill a text template from a JSON document.
//
//   tpl TEMPLATE.txt DATA.json   print the template with the data filled in
//   tpl selftest                 render built-in templates, broken ones too
//
// In a template, {{ user.name }} prints the value at a dotted path, a
// number in the path being an index into a list, and {{ name | upper }}
// passes it through filters first: upper, lower, length, json.
// {% if path %} ... {% else %} ... {% end %} keeps one of two parts,
// {% for item in path %} ... {% end %} repeats a part for each element
// of a list, and both nest. A block tag alone on its line takes the
// whole line. The template is cut into pieces, the pieces are parsed
// into a tree, and the tree is rendered against the data.
import "io"
import "json"
import "os"
import "strings"

enum Node {
    Text(string)
    Print(path: List[string], filters: List[string], line: size)
    If(cond: List[string], then: List[Node], otherwise: List[Node])
    For(item: string, list: List[string], body: List[Node], line: size)
}

enum TplError {
    Io(io.Error)
    Data(json.Error)
    Unclosed(line: size, open: string)
    BadTag(line: size, tag: string)
    Stray(line: size, tag: string)
    NoEnd(line: size, tag: string)
    Missing(line: size, path: string)
    NotAList(line: size, path: string)
    NoFilter(line: size, name: string)
}

fn (e: TplError) message() -> string {
    return match e {
        Io(err)              => f"cannot read a file: {err.message()}"
        Data(err)            => err.message()
        Unclosed(line, open) => f"line {line}: {open} is never closed"
        BadTag(line, tag)    => f"line {line}: cannot read the tag {{% {tag} %}}"
        Stray(line, tag)     => f"line {line}: {{% {tag} %}} closes nothing"
        NoEnd(line, tag)     => f"line {line}: this {tag} has no {{% end %}}"
        Missing(line, path)  => f"line {line}: the data has no {path}"
        NotAList(line, path) => f"line {line}: {path} is not a list"
        NoFilter(line, name) => f"line {line}: there is no filter {name}"
    }
}

// ---- pieces

enum Piece {
    Text(string)
    Expr(src: string, line: size)
    Tag(src: string, line: size)
}

fn is_blank(c: u8) -> bool {
    return c == ' ' || c == '\t' || c == '\r'
}

// alone says the tag at src[open..close] has its line to itself, and
// returns where that line starts and where the next one does.
fn alone(src: string, open: size, close: size) -> Option[(size, size)] {
    var a = open
    while a > 0 && is_blank(src[a - 1]) { a -= 1 }
    if a > 0 && src[a - 1] != '\n' { return None }
    var b = close
    while b < src.len() && is_blank(src[b]) { b += 1 }
    if b == src.len() { return Some((a, b)) }
    if src[b] != '\n' { return None }
    return Some((a, b + 1))
}

fn pieces(src: string) -> Result[List[Piece], TplError] {
    var out = List[Piece]()
    var line: size = 1
    var from: size = 0
    var i: size = 0
    while i + 1 < src.len() {
        if src[i] != '{' || (src[i + 1] != '{' && src[i + 1] != '%') {
            if src[i] == '\n' { line += 1 }
            i += 1
            continue
        }
        let tag = src[i + 1] == '%'
        let close = if tag { "%}" } else { "}}" }
        let end = i + 2 + (strings.index(src[i + 2..], close) or return Err(TplError.Unclosed(line: line, open: src[i..i + 2].copy())))
        let inner = strings.trim_space(src[i + 2..end])
        var before = i
        var after = end + 2
        if tag {
            if let Some((a, b)) = alone(src, i, after) {
                before = a
                after = b
            }
        }
        if before > from { out.push(Piece.Text(src[from..before].copy())) }
        out.push(if tag { Piece.Tag(src: inner, line: line) } else { Piece.Expr(src: inner, line: line) })
        line += strings.count(src[i..after], "\n")
        i = after
        from = after
    }
    if from < src.len() { out.push(Piece.Text(src[from..].copy())) }
    return Ok(out)
}

// ---- the tree

// What ended a run of nodes.
enum Stop {
    Else(line: size)
    End(line: size)
    Eof
}

struct Parser {
    pieces: List[Piece]
    at: size
}

fn path_of(s: string) -> List[string] {
    return strings.split(strings.trim_space(s), ".")
}

fn (p: inout Parser) nodes() -> Result[(List[Node], Stop), TplError] {
    var out = List[Node]()
    loop {
        let piece = (p.pieces.get(p.at) or return Ok((out, Stop.Eof))).copy()
        p.at += 1
        match own piece {
            Text(s)         => out.push(Node.Text(s))
            Expr(src, line) => {
                var parts = strings.split(src, "|")
                let path = path_of(parts.remove(0))
                var filters = List[string]()
                for f in parts { filters.push(strings.trim_space(f)) }
                out.push(Node.Print(path: path, filters: filters, line: line))
            }
            Tag(src, line)  => {
                var words = List[string]()
                var it = strings.fields(src)
                while let Some(w) = it.next() { words.push(w) }
                let word = (words.get(0) or "").copy()
                if word == "else" && words.len() == 1 { return Ok((out, Stop.Else(line))) }
                if word == "end" && words.len() == 1 { return Ok((out, Stop.End(line))) }
                if word == "if" && words.len() == 2 {
                    let (then, stop) = p.nodes()?
                    let otherwise = match stop {
                        Else(_) => p.rest(line, "if")?
                        End(_)  => List[Node]()
                        Eof     => return Err(TplError.NoEnd(line: line, tag: "if"))
                    }
                    out.push(Node.If(cond: path_of(words.get(1) or ""), then: then, otherwise: otherwise))
                } else if word == "for" && words.len() == 4 && (words.get(2) or "") == "in" {
                    let body = p.rest(line, "for")?
                    out.push(Node.For(item: (words.get(1) or "").copy(), list: path_of(words.get(3) or ""), body: body, line: line))
                } else {
                    return Err(TplError.BadTag(line: line, tag: src))
                }
            }
        }
    }
}

// rest parses up to the end tag of the block opened on `line`.
fn (p: inout Parser) rest(line: size, tag: string) -> Result[List[Node], TplError] {
    let (body, stop) = p.nodes()?
    match stop {
        End(_)   => return Ok(body)
        Else(at) => return Err(TplError.Stray(line: at, tag: "else"))
        Eof      => return Err(TplError.NoEnd(line: line, tag: tag.copy()))
    }
}

fn parse(src: string) -> Result[List[Node], TplError] {
    var p = Parser{ pieces: pieces(src)?, at: 0 }
    let (tree, stop) = p.nodes()?
    match stop {
        Eof      => return Ok(tree)
        Else(at) => return Err(TplError.Stray(line: at, tag: "else"))
        End(at)  => return Err(TplError.Stray(line: at, tag: "end"))
    }
}

// ---- rendering

// The loop variables in scope, innermost last, over the document.
struct Scope {
    root: json.Value
    names: List[string]
    values: List[json.Value]
}

// named finds what a name stands for: a loop variable before a member
// of the document.
fn (s: Scope) named(name: string) -> Option[json.Value] {
    var i = s.names.len()
    while i > 0 {
        i -= 1
        if (s.names.get(i) or "") == name { return Some((s.values.get(i) or return None).copy()) }
    }
    return Some((s.root.get(name) or return None).copy())
}

// member steps into a value by a key, or by an index when it is a number.
fn member(v: json.Value, key: string) -> Option[json.Value] {
    if let Some(n) = strings.parse_int(key) {
        if n < 0 { return None }
        return Some((v.at(size(n)) or return None).copy())
    }
    return Some((v.get(key) or return None).copy())
}

fn (s: Scope) lookup(path: List[string]) -> Option[json.Value] {
    var v = s.named(path.get(0) or "") or return None
    for i in 1..path.len() { v = member(v, path.get(i) or "") or return None }
    return Some(v)
}

fn truthy(v: json.Value) -> bool {
    return match v {
        Null      => false
        Bool(b)   => b
        Number(n) => n != 0.0
        String(s) => s.len() > 0
        _         => v.len() > 0
    }
}

fn text_of(v: json.Value) -> string {
    return match v {
        Null      => ""
        String(s) => s.copy()
        _         => v.encode()
    }
}

fn apply(name: string, v: own json.Value, line: size) -> Result[json.Value, TplError] {
    return match name {
        "upper"  => Ok(json.Value.String(strings.to_upper(text_of(v))))
        "lower"  => Ok(json.Value.String(strings.to_lower(text_of(v))))
        "json"   => Ok(json.Value.String(v.encode()))
        "length" => Ok(json.Value.Number(f64(match v {
            String(s) => strings.rune_count(s)
            _         => v.len()
        })))
        _        => Err(TplError.NoFilter(line: line, name: name.copy()))
    }
}

fn render(nodes: List[Node], s: inout Scope, out: inout strbuf) -> Result[(), TplError] {
    for node in nodes {
        match node {
            Text(t)                     => out.push(t)
            Print(path, filters, line)  => {
                var v = s.lookup(path) or return Err(TplError.Missing(line: line, path: strings.join(path, ".")))
                for f in filters { v = apply(f, v, line)? }
                out.push(text_of(v))
            }
            If(cond, then, otherwise)   => {
                let yes = match s.lookup(cond) {
                    Some(v) => truthy(v)
                    None    => false
                }
                if yes { render(then, &s, &out)? } else { render(otherwise, &s, &out)? }
            }
            For(item, list, body, line) => {
                let name = strings.join(list, ".")
                let items = match s.lookup(list) or return Err(TplError.Missing(line: line, path: name)) {
                    Array(xs) => xs
                    _         => return Err(TplError.NotAList(line: line, path: name))
                }
                for x in items {
                    s.names.push(item.copy())
                    s.values.push(x.copy())
                    render(body, &s, &out)?
                    discard s.names.pop()
                    discard s.values.pop()
                }
            }
        }
    }
    return Ok(())
}

fn expand(template: string, data: string) -> Result[string, TplError] {
    let tree = parse(template)?
    var scope = Scope{ root: json.parse(data)?, names: List[string](), values: List[json.Value]() }
    var out = strbuf()
    render(tree, &scope, &out)?
    return Ok(out.into_string())
}

fn show(template: string, data: string) {
    match expand(template, data) {
        Ok(text) => print(strings.trim_right(text, "\n"))
        Err(e)   => print(f"tpl: {e.message()}")
    }
}

fn selftest() {
    let data = "{\"site\": \"Aljuna\", \"user\": {\"name\": \"Ada\", \"admin\": true, \"langs\": [\"en\", \"fr\"]}, \"empty\": [], \"total\": 41.5, \"orders\": [{\"id\": 7, \"items\": [{\"what\": \"tea\", \"n\": 2}, {\"what\": \"cup\", \"n\": 1}], \"paid\": true}, {\"id\": 8, \"items\": [], \"paid\": false}]}"
    let page = "Hello, {{ user.name }}! Welcome to {{site|upper}}.\n{% if user.admin %}\nYou are an admin ({{ user.name | lower | length }} letters, first language {{ user.langs.0 }}).\n{% else %}\nYou are a guest.\n{% end %}\n{% for order in orders %}\nOrder {{ order.id }}{% if order.paid %} (paid){% end %}:\n  {% for item in order.items %}\n  - {{ item.n }} x {{ item.what }} for {{ user.name }}\n  {% end %}\n  {% if order.items %}\n  {{ order.items | length }} lines\n  {% else %}\n  nothing in it\n  {% end %}\n{% end %}\n{% if nobody %}unseen{% else %}Total: {{ total }}, raw: {{ user.langs | json }}{% end %}\n{% for x in empty %}never{% end %}A lone { and a } stay."
    show(page, data)
    let broken = [
        "one\ntwo {{ user.name",
        "{% if user %}\nyes\n",
        "a\n{% end %}",
        "{% if user %}a{% else %}b{% else %}c{% end %}",
        "{% for x in user.langs %}\n{% else %}\n{% end %}",
        "{% while x %}",
        "{% for x of orders %}{% end %}",
        "line\n\n{{ user.nme }}",
        "{{ user.name | shout }}",
        "{% for x in user %}{% end %}",
        "{% for x in missing %}{% end %}",
        "{{ orders.5.id }}",
    ]
    for t in broken { show(t, data) }
    show("{{ a }}", "{\"a\": 1,}")
}

fn run(template: string, data: string) -> Result[string, TplError] {
    return expand(os.read_file(template)?, os.read_file(data)?)
}

fn main() {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        selftest()
        return
    }
    if args.len() != 3 {
        eprint("usage: tpl TEMPLATE.txt DATA.json | tpl selftest")
        os.exit(2)
    }
    match run(args.get(1) or "", args.get(2) or "") {
        Ok(text) => { discard os.stdout().write(text) }
        Err(e)   => {
            eprint(f"tpl: {e.message()}")
            os.exit(1)
        }
    }
}
