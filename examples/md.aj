// md: a subset of Markdown to HTML.
//
//   md [FILE]     convert the file, or standard input
//   md selftest   convert a built-in document
//
// Blocks: # headings, paragraphs, ``` fenced code, - and 1. lists,
// > quotes, --- rules. Inline: `code`, **strong**, *emphasis*,
// [text](url), and a backslash before a character that would otherwise
// mean something. Everything else is escaped for HTML.
import "io"
import "os"
import "strings"

enum Block {
    Heading(level: size, text: string)
    Para(string)
    Code(lang: string, body: string)
    Items(ordered: bool, items: List[string])
    Quote(string)
    Rule
}

fn escape_into(out: inout strbuf, c: u8) {
    match c {
        '<' => out.push("&lt;")
        '>' => out.push("&gt;")
        '&' => out.push("&amp;")
        '"' => out.push("&quot;")
        _   => out.push_byte(c)
    }
}

fn escape(s: string) -> string {
    var out = strbuf()
    for i in 0..s.len() { escape_into(&out, s[i]) }
    return out.into_string()
}

// find returns the offset of `mark` in s at or after `from`.
fn find(s: string, mark: string, from: size) -> Option[size] {
    if from > s.len() { return None }
    let at = strings.index(s[from..], mark) or return None
    return Some(from + at)
}

// inline renders the markup inside a line of text.
fn inline(s: string) -> string {
    var out = strbuf()
    var i: size = 0
    while i < s.len() {
        let c = s[i]
        if c == '\\' && i + 1 < s.len() {
            escape_into(&out, s[i + 1])
            i += 2
            continue
        }
        if c == '`' {
            if let Some(end) = find(s, "`", i + 1) {
                out.push(f"<code>{escape(s[i + 1..end])}</code>")
                i = end + 1
                continue
            }
        }
        if c == '*' && i + 1 < s.len() && s[i + 1] == '*' {
            if let Some(end) = find(s, "**", i + 2) {
                out.push(f"<strong>{inline(s[i + 2..end])}</strong>")
                i = end + 2
                continue
            }
        }
        if c == '*' {
            if let Some(end) = find(s, "*", i + 1) {
                if end > i + 1 {
                    out.push(f"<em>{inline(s[i + 1..end])}</em>")
                    i = end + 1
                    continue
                }
            }
        }
        if c == '[' {
            if let Some(mid) = find(s, "](", i + 1) {
                if let Some(end) = find(s, ")", mid + 2) {
                    out.push(f"<a href=\"{escape(s[mid + 2..end])}\">{inline(s[i + 1..mid])}</a>")
                    i = end + 1
                    continue
                }
            }
        }
        escape_into(&out, c)
        i += 1
    }
    return out.into_string()
}

// item returns what follows a list marker, and whether the list is
// numbered.
fn item(line: string) -> Option[(bool, string)] {
    if strings.starts_with(line, "- ") || strings.starts_with(line, "* ") {
        return Some((false, strings.trim_space(line[2..])))
    }
    var i: size = 0
    while i < line.len() && line[i] >= '0' && line[i] <= '9' { i += 1 }
    if i > 0 && i + 1 < line.len() && line[i] == '.' && line[i + 1] == ' ' {
        return Some((true, strings.trim_space(line[i + 2..])))
    }
    return None
}

fn heading(line: string) -> Option[Block] {
    var level: size = 0
    while level < line.len() && line[level] == '#' { level += 1 }
    if level == 0 || level > 6 || level >= line.len() || line[level] != ' ' { return None }
    return Some(Block.Heading(level: level, text: strings.trim_space(line[level..])))
}

// starts_block says a line cannot continue a paragraph.
fn starts_block(line: string) -> bool {
    if line.len() == 0 || line == "---" || strings.starts_with(line, "```") || strings.starts_with(line, ">") {
        return true
    }
    if let Some(_) = heading(line) { return true }
    if let Some(_) = item(line) { return true }
    return false
}

fn parse(text: string) -> List[Block] {
    let lines = strings.lines(text)
    var out = List[Block]()
    var i: size = 0
    while i < lines.len() {
        let raw = lines.get(i) or break
        let line = strings.trim_right(raw, " \t\r")
        if line.len() == 0 {
            i += 1
            continue
        }
        if strings.starts_with(line, "```") {
            var body = strbuf()
            i += 1
            while i < lines.len() {
                let l = lines.get(i) or break
                i += 1
                if strings.starts_with(l, "```") { break }
                body.push(l)
                body.push("\n")
            }
            out.push(Block.Code(lang: strings.trim_space(line[3..]), body: body.into_string()))
            continue
        }
        if line == "---" {
            out.push(Block.Rule)
            i += 1
            continue
        }
        if let Some(h) = heading(line) {
            out.push(h)
            i += 1
            continue
        }
        if let Some((ordered, first)) = item(line) {
            var items = List[string]()
            items.push(first)
            i += 1
            while i < lines.len() {
                let (same, next) = item(strings.trim_right(lines.get(i) or "", " \t\r")) or break
                if same != ordered { break }
                items.push(next)
                i += 1
            }
            out.push(Block.Items(ordered: ordered, items: items))
            continue
        }
        // A quote or a paragraph runs until a line that starts
        // something else.
        let quoted = strings.starts_with(line, ">")
        var parts = List[string]()
        while i < lines.len() {
            let l = strings.trim_right(lines.get(i) or "", " \t\r")
            if quoted {
                if !strings.starts_with(l, ">") { break }
                parts.push(strings.trim_space(l[1..]))
            } else {
                if parts.len() > 0 && starts_block(l) { break }
                parts.push(strings.trim_space(l))
            }
            i += 1
        }
        let joined = strings.join(parts, " ")
        out.push(if quoted { Block.Quote(joined) } else { Block.Para(joined) })
    }
    return out
}

fn render(blocks: own List[Block]) -> string {
    var out = strbuf()
    var it = blocks.into_iter()
    while let Some(b) = it.next() {
        match own b {
            Heading(level, text)  => out.push(f"<h{level}>{inline(text)}</h{level}>\n")
            Para(text)            => out.push(f"<p>{inline(text)}</p>\n")
            Quote(text)           => out.push(f"<blockquote>{inline(text)}</blockquote>\n")
            Rule                  => out.push("<hr>\n")
            Code(lang, body)      => {
                if lang.len() > 0 {
                    out.push(f"<pre><code class=\"language-{escape(lang)}\">{escape(body)}</code></pre>\n")
                } else {
                    out.push(f"<pre><code>{escape(body)}</code></pre>\n")
                }
            }
            Items(ordered, items) => {
                let tag = if ordered { "ol" } else { "ul" }
                out.push(f"<{tag}>\n")
                for x in items { out.push(f"<li>{inline(x)}</li>\n") }
                out.push(f"</{tag}>\n")
            }
        }
    }
    return out.into_string()
}

fn selftest() {
    let doc = "# md, a *small* converter\n\nA paragraph that runs\nover two lines, with `a < b` in code,\n**strong *and nested* text** and a [link](https://example.org/?a=1&b=2).\n\n## Lists\n- one\n- two with **weight**\n* three\n1. first\n2. second\n\n> quoted & escaped,\n> on two lines\n\n```aj\nfn main() { print(\"<hi>\") }\n```\n---\n\\*Escaped\\* stars stay, as does one * alone and a [broken link(.\n####### seven hashes is a paragraph\n"
    print(render(parse(doc)))
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        selftest()
        return Ok(())
    }
    if args.len() > 2 {
        eprint("usage: md [FILE] | md selftest")
        os.exit(2)
    }
    let text = if args.len() == 2 {
        os.read_file(args.get(1) or "").wrap("reading the document")?
    } else {
        var input = os.stdin()
        io.read_all(&input).wrap("reading standard input")?
    }
    os.stdout().write(render(parse(text)))?
    return Ok(())
}
