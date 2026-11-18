// rx: regular expressions, and a grep built on them. A pattern is
// parsed into a tree, compiled to a small instruction set, and run by
// a Pike VM: every thread of the non-deterministic machine advances in
// lock step over the input, so the time is linear in the text times the
// pattern, with leftmost-first matching and capture groups as in Perl.
//
//   rx PATTERN [FILE...]   print the lines that match, from the files or
//                          standard input; exit 1 when none did
//   rx selftest            run a table of patterns and print each result
//
// Syntax: literals, . [abc] [a-z] [^...] * + ? | (...) ^ $ and the
// escapes \d \w \s \D \W \S plus \ before any other character.
import "io"
import "os"
import "strings"

enum RxError {
    Syntax(at: size, msg: string)
}

fn (e: RxError) message() -> string {
    return match e {
        Syntax(at, msg) => f"rx: {msg} at offset {at}"
    }
}

// ---------------------------------------------------------------------
// The tree

enum Node {
    Lit(byte: u8)
    Any
    Class(ranges: List[(u8, u8)], negate: bool)
    Start
    End
    Group(inner: ref Node, index: int)
    Concat(parts: List[Node])
    Alt(parts: List[Node])
    Repeat(inner: ref Node, min: int, max: int)   // max -1: unbounded
}

struct Parser {
    pat: string
    pos: size
    groups: int
}

fn fail[T](at: size, msg: string) -> Result[T, RxError] {
    return Err(RxError.Syntax(at: at, msg: msg.copy()))
}

fn (p: Parser) peek() -> Option[u8] {
    if p.pos < p.pat.len() { return Some(p.pat[p.pos]) }
    return None
}

fn class_escape(c: u8) -> Option[Node] {
    var ranges = List[(u8, u8)]()
    if c == 100 || c == 68 {            // d D
        ranges.push((48, 57))
        return Some(Node.Class(ranges: ranges, negate: c == 68))
    }
    if c == 119 || c == 87 {            // w W
        ranges.push((48, 57))
        ranges.push((65, 90))
        ranges.push((97, 122))
        ranges.push((95, 95))
        return Some(Node.Class(ranges: ranges, negate: c == 87))
    }
    if c == 115 || c == 83 {            // s S
        ranges.push((32, 32))
        ranges.push((9, 13))
        return Some(Node.Class(ranges: ranges, negate: c == 83))
    }
    return None
}

fn (p: inout Parser) parse_class() -> Result[Node, RxError] {
    let open = p.pos
    p.pos += 1
    var negate = false
    if (p.peek() or 0) == 94 {          // ^
        negate = true
        p.pos += 1
    }
    var ranges = List[(u8, u8)]()
    var first = true
    loop {
        let c = p.peek() or return fail(open, "unterminated [")
        if c == 93 && !first {          // ]
            p.pos += 1
            break
        }
        first = false
        p.pos += 1
        var lo = c
        if c == 92 {                    // a backslash: the next byte literally, or a class
            let e = p.peek() or return fail(p.pos, "dangling backslash")
            p.pos += 1
            match class_escape(e) {
                Some(n) => {
                    match n {
                        Class(rs, _) => { for r in rs { ranges.push(r) } }
                        _            => { }
                    }
                    continue
                }
                None => { lo = e }
            }
        }
        var hi = lo
        if (p.peek() or 0) == 45 && p.pos + 1 < p.pat.len() && p.pat[p.pos + 1] != 93 {
            p.pos += 1
            hi = p.pat[p.pos]
            p.pos += 1
            if hi < lo { return fail(p.pos, "range out of order") }
        }
        ranges.push((lo, hi))
    }
    return Ok(Node.Class(ranges: ranges, negate: negate))
}

fn (p: inout Parser) parse_atom() -> Result[Node, RxError] {
    let c = p.peek() or return fail(p.pos, "expected an atom")
    if c == 40 {                        // (
        p.pos += 1
        p.groups += 1
        let index = p.groups
        let inner = p.parse_alt()?
        if (p.peek() or 0) != 41 { return fail(p.pos, "expected )") }
        p.pos += 1
        return Ok(Node.Group(inner: ref inner, index: index))
    }
    if c == 91 { return p.parse_class() }
    p.pos += 1
    if c == 46 { return Ok(Node.Any) }
    if c == 94 { return Ok(Node.Start) }
    if c == 36 { return Ok(Node.End) }
    if c == 92 {
        let e = p.peek() or return fail(p.pos, "dangling backslash")
        p.pos += 1
        if let Some(n) = class_escape(e) { return Ok(n) }
        return Ok(Node.Lit(byte: e))
    }
    if c == 41 || c == 124 || c == 42 || c == 43 || c == 63 {
        return fail(p.pos - 1, "unexpected operator")
    }
    return Ok(Node.Lit(byte: c))
}

fn (p: inout Parser) parse_repeat() -> Result[Node, RxError] {
    var node = p.parse_atom()?
    loop {
        let c = p.peek() or 0
        if c == 42 { node = Node.Repeat(inner: ref node, min: 0, max: -1) }
        else if c == 43 { node = Node.Repeat(inner: ref node, min: 1, max: -1) }
        else if c == 63 { node = Node.Repeat(inner: ref node, min: 0, max: 1) }
        else { break }
        p.pos += 1
    }
    return Ok(node)
}

fn (p: inout Parser) parse_concat() -> Result[Node, RxError] {
    var parts = List[Node]()
    loop {
        let c = p.peek() or 0
        if c == 0 || c == 41 || c == 124 { break }
        parts.push(p.parse_repeat()?)
    }
    if parts.len() == 1 { return Ok(parts.pop() or Node.Any) }
    return Ok(Node.Concat(parts: parts))
}

fn (p: inout Parser) parse_alt() -> Result[Node, RxError] {
    var parts = List[Node]()
    parts.push(p.parse_concat()?)
    while (p.peek() or 0) == 124 {      // |
        p.pos += 1
        parts.push(p.parse_concat()?)
    }
    if parts.len() == 1 { return Ok(parts.pop() or Node.Any) }
    return Ok(Node.Alt(parts: parts))
}

fn parse(pat: string) -> Result[(Node, int), RxError] {
    var p = Parser{ pat: pat.copy(), pos: 0, groups: 0 }
    let node = p.parse_alt()?
    if p.pos < pat.len() { return fail(p.pos, "unmatched )") }
    return Ok((node, p.groups))
}

// ---------------------------------------------------------------------
// The program

enum Inst {
    Byte(b: u8)
    Any
    Class(ranges: List[(u8, u8)], negate: bool)
    Split(x: int, y: int)     // try x first, then y
    Jmp(to: int)
    Save(slot: int)
    Start
    End
    Match
}

struct Program {
    insts: List[Inst]
    slots: int
}

fn (prog: inout Program) emit(i: own Inst) -> int {
    prog.insts.push(i)
    return int(prog.insts.len()) - 1
}

fn (prog: inout Program) compile(n: Node) {
    match n {
        Lit(b)         => { discard prog.emit(Inst.Byte(b: b)) }
        Any            => { discard prog.emit(Inst.Any) }
        Class(rs, neg) => { discard prog.emit(Inst.Class(ranges: rs.copy(), negate: neg)) }
        Start          => { discard prog.emit(Inst.Start) }
        End            => { discard prog.emit(Inst.End) }
        Group(inner, index) => {
            discard prog.emit(Inst.Save(slot: 2 * index))
            prog.compile_ref(inner)
            discard prog.emit(Inst.Save(slot: 2 * index + 1))
        }
        Concat(parts) => { for part in parts { prog.compile(part) } }
        Alt(parts) => {
            // Split to each alternative in turn; every branch jumps past the rest.
            var jumps = List[int]()
            for i in 0..parts.len() {
                if i + 1 < parts.len() {
                    let split = prog.emit(Inst.Split(x: 0, y: 0))
                    prog.compile(parts.get(i) or Node.Any)
                    jumps.push(prog.emit(Inst.Jmp(to: 0)))
                    let next = int(prog.insts.len())
                    prog.insts[size(split)] = Inst.Split(x: split + 1, y: next)
                } else {
                    prog.compile(parts.get(i) or Node.Any)
                }
            }
            let end = int(prog.insts.len())
            for j in jumps { prog.insts[size(j)] = Inst.Jmp(to: end) }
        }
        Repeat(inner, min, max) => {
            for _ in 0..min { prog.compile_ref(inner) }
            if max < 0 {
                // L1: split L2, L3; L2: inner; jmp L1; L3:
                let split = prog.emit(Inst.Split(x: 0, y: 0))
                prog.compile_ref(inner)
                discard prog.emit(Inst.Jmp(to: split))
                prog.insts[size(split)] = Inst.Split(x: split + 1, y: int(prog.insts.len()))
            } else {
                for _ in min..max {
                    let split = prog.emit(Inst.Split(x: 0, y: 0))
                    prog.compile_ref(inner)
                    prog.insts[size(split)] = Inst.Split(x: split + 1, y: int(prog.insts.len()))
                }
            }
        }
    }
}

fn (prog: inout Program) compile_ref(n: ref Node) {
    match n {
        Lit(b)         => { discard prog.emit(Inst.Byte(b: b)) }
        Any            => { discard prog.emit(Inst.Any) }
        Class(rs, neg) => { discard prog.emit(Inst.Class(ranges: rs.copy(), negate: neg)) }
        Start          => { discard prog.emit(Inst.Start) }
        End            => { discard prog.emit(Inst.End) }
        Group(inner, index) => {
            discard prog.emit(Inst.Save(slot: 2 * index))
            prog.compile_ref(inner)
            discard prog.emit(Inst.Save(slot: 2 * index + 1))
        }
        Concat(parts) => { for part in parts { prog.compile(part) } }
        Alt(parts) => {
            var jumps = List[int]()
            for i in 0..parts.len() {
                if i + 1 < parts.len() {
                    let split = prog.emit(Inst.Split(x: 0, y: 0))
                    prog.compile(parts.get(i) or Node.Any)
                    jumps.push(prog.emit(Inst.Jmp(to: 0)))
                    let next = int(prog.insts.len())
                    prog.insts[size(split)] = Inst.Split(x: split + 1, y: next)
                } else {
                    prog.compile(parts.get(i) or Node.Any)
                }
            }
            let end = int(prog.insts.len())
            for j in jumps { prog.insts[size(j)] = Inst.Jmp(to: end) }
        }
        Repeat(inner, min, max) => {
            for _ in 0..min { prog.compile_ref(inner) }
            if max < 0 {
                let split = prog.emit(Inst.Split(x: 0, y: 0))
                prog.compile_ref(inner)
                discard prog.emit(Inst.Jmp(to: split))
                prog.insts[size(split)] = Inst.Split(x: split + 1, y: int(prog.insts.len()))
            } else {
                for _ in min..max {
                    let split = prog.emit(Inst.Split(x: 0, y: 0))
                    prog.compile_ref(inner)
                    prog.insts[size(split)] = Inst.Split(x: split + 1, y: int(prog.insts.len()))
                }
            }
        }
    }
}

pub struct Regex {
    prog: Program
    groups: int
}

fn compile(pat: string) -> Result[Regex, RxError] {
    let (node, groups) = parse(pat)?
    var prog = Program{ insts: List[Inst](), slots: 2 * (groups + 1) }
    discard prog.emit(Inst.Save(slot: 0))
    prog.compile(node)
    discard prog.emit(Inst.Save(slot: 1))
    discard prog.emit(Inst.Match)
    return Ok(Regex{ prog: prog, groups: groups })
}

// ---------------------------------------------------------------------
// The Pike VM

struct Thread {
    pc: int
    caps: List[int]
}

struct Threads {
    list: List[Thread]
    seen: List[int]    // per instruction: the step that last added it
}

fn in_class(ranges: List[(u8, u8)], negate: bool, b: u8) -> bool {
    var hit = false
    for r in ranges {
        let (lo, hi) = r
        if b >= lo && b <= hi { hit = true }
    }
    return hit != negate
}

// add follows the instructions that consume nothing, in priority order,
// and queues the threads that wait on a byte.
fn add(prog: Program, ts: inout Threads, step: int, pc: int, caps: List[int], text: string, pos: size) {
    if (ts.seen.get(size(pc)) or 0) == step { return }
    ts.seen[size(pc)] = step
    match prog.insts.get(size(pc)) or Inst.Match {
        Jmp(to)     => add(prog, &ts, step, to, caps, text, pos)
        Split(x, y) => {
            add(prog, &ts, step, x, caps, text, pos)
            add(prog, &ts, step, y, caps, text, pos)
        }
        Save(slot) => {
            var c = caps.copy()
            c[size(slot)] = int(pos)
            add(prog, &ts, step, pc + 1, c, text, pos)
        }
        Start => { if pos == 0 { add(prog, &ts, step, pc + 1, caps, text, pos) } }
        End   => { if pos == text.len() { add(prog, &ts, step, pc + 1, caps, text, pos) } }
        _     => ts.list.push(Thread{ pc: pc, caps: caps.copy() })
    }
}

/// The leftmost match in text from `from` on, as capture offsets: slot
/// 2i and 2i+1 bound group i, group 0 being the whole match; -1 for a
/// group that did not take part.
fn (re: Regex) find_from(text: string, from: size) -> Option[List[int]] {
    let n = re.prog.insts.len()
    var clist = Threads{ list: List[Thread](), seen: List[int]() }
    var nlist = Threads{ list: List[Thread](), seen: List[int]() }
    for _ in 0..n { clist.seen.push(-1) }
    for _ in 0..n { nlist.seen.push(-1) }
    var empty = List[int]()
    for _ in 0..re.prog.slots { empty.push(-1) }
    var best: Option[List[int]] = None
    var step = 0
    var pos = from
    loop {
        // A fresh thread at this position has the lowest priority, and
        // only while nothing has matched yet.
        step += 1
        var matched = false
        match best {
            Some(_) => { }
            None    => add(re.prog, &clist, step, 0, empty, text, pos)
        }
        if clist.list.len() == 0 { break }
        step += 1
        for t in clist.list {
            match re.prog.insts.get(size(t.pc)) or Inst.Match {
                Byte(b)        => { if pos < text.len() && text[pos] == b { add(re.prog, &nlist, step, t.pc + 1, t.caps, text, pos + 1) } }
                Any            => { if pos < text.len() { add(re.prog, &nlist, step, t.pc + 1, t.caps, text, pos + 1) } }
                Class(rs, neg) => { if pos < text.len() && in_class(rs, neg, text[pos]) { add(re.prog, &nlist, step, t.pc + 1, t.caps, text, pos + 1) } }
                Match => {
                    best = Some(t.caps.copy())
                    matched = true
                }
                _ => { }
            }
            if matched { break }
        }
        clist.list.clear()
        let tmp = clist
        clist = nlist
        nlist = tmp
        if pos >= text.len() { break }
        pos += 1
    }
    return best
}

fn (re: Regex) find(text: string) -> Option[List[int]] {
    return re.find_from(text, 0)
}

// add_pc is add without captures, for a yes-or-no answer.
fn add_pc(prog: Program, pcs: inout List[int], seen: inout List[int], step: int, pc: int, text: string, pos: size) {
    if (seen.get(size(pc)) or 0) == step { return }
    seen[size(pc)] = step
    match prog.insts.get(size(pc)) or Inst.Match {
        Jmp(to)     => add_pc(prog, &pcs, &seen, step, to, text, pos)
        Split(x, y) => {
            add_pc(prog, &pcs, &seen, step, x, text, pos)
            add_pc(prog, &pcs, &seen, step, y, text, pos)
        }
        Save(_) => add_pc(prog, &pcs, &seen, step, pc + 1, text, pos)
        Start   => { if pos == 0 { add_pc(prog, &pcs, &seen, step, pc + 1, text, pos) } }
        End     => { if pos == text.len() { add_pc(prog, &pcs, &seen, step, pc + 1, text, pos) } }
        _       => pcs.push(pc)
    }
}

/// Whether text contains a match: the same machine without captures,
/// so a thread is one integer and nothing is copied.
fn (re: Regex) matches(text: string) -> bool {
    let n = re.prog.insts.len()
    var clist = List[int]()
    var nlist = List[int]()
    var cseen = List[int]()
    var nseen = List[int]()
    for _ in 0..n { cseen.push(-1) }
    for _ in 0..n { nseen.push(-1) }
    var step = 0
    var pos: size = 0
    loop {
        step += 1
        add_pc(re.prog, &clist, &cseen, step, 0, text, pos)
        if clist.len() == 0 { break }
        step += 1
        for pc in clist {
            match re.prog.insts.get(size(pc)) or Inst.Match {
                Byte(b)        => { if pos < text.len() && text[pos] == b { add_pc(re.prog, &nlist, &nseen, step, pc + 1, text, pos + 1) } }
                Any            => { if pos < text.len() { add_pc(re.prog, &nlist, &nseen, step, pc + 1, text, pos + 1) } }
                Class(rs, neg) => { if pos < text.len() && in_class(rs, neg, text[pos]) { add_pc(re.prog, &nlist, &nseen, step, pc + 1, text, pos + 1) } }
                Match          => return true
                _              => { }
            }
        }
        clist.clear()
        let tmp = clist
        clist = nlist
        nlist = tmp
        let tseen = cseen
        cseen = nseen
        nseen = tseen
        if pos >= text.len() { break }
        pos += 1
    }
    return false
}

// ---------------------------------------------------------------------
// grep, and the self-test

fn grep(re: Regex, lines: inout io.BufReader[os.File], label: string) -> Result[int, Error] {
    var hits = 0
    while let Some(line) = lines.read_line()? {
        if re.matches(line) {
            hits += 1
            if label.len() > 0 { print(f"{label}:{line}") } else { print(line) }
        }
    }
    return Ok(hits)
}

fn show(re: Regex, text: string) -> string {
    return match re.find(text) {
        Some(caps) => {
            var sb = strbuf()
            let s = caps.get(0) or -1
            let e = caps.get(1) or -1
            sb.push(f"[{s},{e}) \"{text[size(s)..size(e)]}\"")
            for g in 1..=re.groups {
                let gs = caps.get(size(2 * g)) or -1
                let ge = caps.get(size(2 * g + 1)) or -1
                if gs < 0 { sb.push(f" {g}=-") } else { sb.push(f" {g}=\"{text[size(gs)..size(ge)]}\"") }
            }
            sb.into_string()
        }
        None => "no match"
    }
}

fn selftest() -> Result[(), Error] {
    var cases = List[(string, string)]()
    cases.push(("abc", "xxabcxx"))
    cases.push(("a.c", "abc"))
    cases.push(("a*", "aaab"))
    cases.push(("a+b", "caaab"))
    cases.push(("colou?r", "the colour and the color"))
    cases.push(("^abc$", "abc"))
    cases.push(("^abc$", "abcd"))
    cases.push(("(a|b)+c", "xababc"))
    cases.push(("(\\d+)-(\\d+)", "tel 123-4567 ok"))
    cases.push(("[a-c]+", "zzabcabz"))
    cases.push(("[^a-c]+", "abcxyzabc"))
    cases.push(("\\w+@\\w+\\.com", "mail bob@example.com now"))
    cases.push(("(a*)(a*)", "aaa"))
    cases.push(("(a|ab)(c|bcd)(d*)", "abcd"))
    cases.push(("x(y)?z", "xz"))
    cases.push(("x(y)?z", "xyz"))
    cases.push(("\\s+", "no  spaces"))
    cases.push(("a\\.b", "a.b axb"))
    cases.push(("(a+)+b", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaac"))
    cases.push(("", "anything"))
    for c in cases {
        let (pat, text) = c
        match compile(pat) {
            Ok(re)  => print(f"{pat} ~ {text}: {show(re, text)}")
            Err(e)  => print(f"{pat} ~ {text}: {e.message()}")
        }
    }
    var bad = List[string]()
    bad.push("(ab")
    bad.push("ab)")
    bad.push("[ab")
    bad.push("*a")
    bad.push("a\\")
    for pat in bad {
        match compile(pat) {
            Ok(_)  => print(f"{pat}: accepted")
            Err(e) => print(f"{pat}: {e.message()}")
        }
    }
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() >= 2 && (args.get(1) or "") == "selftest" {
        selftest()?
        return Ok(())
    }
    if args.len() < 2 {
        eprint("usage: rx PATTERN [FILE...] | rx selftest")
        os.exit(2)
    }
    let re = compile(args.get(1) or "")?
    var hits = 0
    if args.len() == 2 {
        var lines = io.buffered(os.stdin())
        hits += grep(re, &lines, "")?
    } else {
        for i in 2..args.len() {
            let name = args.get(i) or ""
            var lines = io.buffered(os.open(name)?)
            hits += grep(re, &lines, if args.len() > 3 { name.copy() } else { "" })?
        }
    }
    if hits == 0 { os.exit(1) }
    return Ok(())
}
