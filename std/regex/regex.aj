// Regular expressions: a pattern is parsed into a tree, compiled to a
// small instruction set, and run by a Pike VM, so every thread of the
// non-deterministic machine advances in lock step over the input and
// the time is linear in the text times the pattern, with leftmost-first
// matching and capture groups as in Perl (SPEC §8).
//
// Syntax: literals, . [abc] [a-z] [^...] * + ? | (...) ^ $ and the
// escapes \d \w \s \D \W \S plus \ before any other character. Matching
// is over bytes; a UTF-8 sequence in the pattern matches itself.
//
//   let re = regex.compile(r"(\w+)@(\w+)\.com")?
//   re.is_match(line)
//   if let Some(m) = re.find(line) { print(m.text(line)) }

/// A pattern that did not parse.
pub enum Error {
    /// What is wrong with the pattern and the byte offset in it.
    Syntax(at: size, msg: string)
}

/// The error as one line: "regex: MSG at offset AT".
pub fn (e: Error) message() -> string {
    return match e {
        Syntax(at, msg) => f"regex: {msg} at offset {at}"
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

fn fail[T](at: size, msg: string) -> Result[T, Error] {
    return Err(Error.Syntax(at: at, msg: msg.copy()))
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

fn (p: inout Parser) parse_class() -> Result[Node, Error] {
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

fn (p: inout Parser) parse_atom() -> Result[Node, Error] {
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

fn (p: inout Parser) parse_repeat() -> Result[Node, Error] {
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

fn (p: inout Parser) parse_concat() -> Result[Node, Error] {
    var parts = List[Node]()
    loop {
        let c = p.peek() or 0
        if c == 0 || c == 41 || c == 124 { break }
        parts.push(p.parse_repeat()?)
    }
    if parts.len() == 1 { return Ok(parts.pop() or Node.Any) }
    return Ok(Node.Concat(parts: parts))
}

fn (p: inout Parser) parse_alt() -> Result[Node, Error] {
    var parts = List[Node]()
    parts.push(p.parse_concat()?)
    while (p.peek() or 0) == 124 {      // |
        p.pos += 1
        parts.push(p.parse_concat()?)
    }
    if parts.len() == 1 { return Ok(parts.pop() or Node.Any) }
    return Ok(Node.Alt(parts: parts))
}

fn parse(pat: string) -> Result[(Node, int), Error] {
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

/// A compiled pattern. It is not changed by matching, so one Regex
/// serves any number of texts.
pub struct Regex {
    prog: Program
    groups: int
}

/// Compiles a pattern, or says where it is malformed. Compile once and
/// keep the Regex: matching does not compile again.
pub fn compile(pat: string) -> Result[Regex, Error] {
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
fn (re: Regex) run_from(text: string, from: size) -> Option[List[int]] {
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

fn (re: Regex) run(text: string) -> Option[List[int]] {
    return re.run_from(text, 0)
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
pub fn (re: Regex) is_match(text: string) -> bool {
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


// ---------------------------------------------------------------------
// The API

/// Where a match and its groups lie in the text: byte offsets.
pub struct Match {
    start: size
    end: size
    groups: List[Option[(size, size)]]
}

/// The offsets of the whole match.
pub fn (m: Match) span() -> (size, size) {
    return (m.start, m.end)
}

/// The matched text.
pub fn (m: Match) text(s: string) -> string {
    return s[m.start..m.end].copy()
}

/// The number of capture groups in the pattern.
pub fn (m: Match) group_count() -> size {
    return m.groups.len()
}

/// The offsets of group i, counted from 1; None when it did not take
/// part in the match.
pub fn (m: Match) group(i: size) -> Option[(size, size)] {
    if i == 0 { return Some((m.start, m.end)) }
    return match m.groups.get(i - 1) {
        Some(g) => g.copy()
        None    => None
    }
}

/// The text of group i, or None.
pub fn (m: Match) group_text(s: string, i: size) -> Option[string] {
    return match m.group(i) {
        Some(span) => {
            let (a, b) = span
            Some(s[a..b].copy())
        }
        None => None
    }
}

/// The number of capture groups in the pattern.
pub fn (re: Regex) group_count() -> size {
    return size(re.groups)
}

fn (re: Regex) to_match(caps: List[int]) -> Match {
    var groups = List[Option[(size, size)]]()
    for g in 1..=re.groups {
        let gs = caps.get(size(2 * g)) or -1
        let ge = caps.get(size(2 * g + 1)) or -1
        if gs < 0 || ge < 0 { groups.push(None) } else { groups.push(Some((size(gs), size(ge)))) }
    }
    return Match{ start: size(caps.get(0) or 0), end: size(caps.get(1) or 0), groups: groups }
}

/// The leftmost match in text, if any.
pub fn (re: Regex) find(text: string) -> Option[Match] {
    return match re.run_from(text, 0) {
        Some(caps) => Some(re.to_match(caps))
        None       => None
    }
}

/// The leftmost match starting at or after byte offset from.
pub fn (re: Regex) find_from(text: string, from: size) -> Option[Match] {
    if from > text.len() { return None }
    return match re.run_from(text, from) {
        Some(caps) => Some(re.to_match(caps))
        None       => None
    }
}

/// Every non-overlapping match, left to right; an empty match advances
/// by one byte.
pub fn (re: Regex) find_all(text: string) -> List[Match] {
    var out = List[Match]()
    var pos: size = 0
    while pos <= text.len() {
        let m = re.find_from(text, pos) or break
        let next = if m.end > m.start { m.end } else { m.end + 1 }
        out.push(m)
        pos = next
    }
    return out
}

/// text with every match replaced by with.
pub fn (re: Regex) replace(text: string, with: string) -> string {
    return re.replace_with(text, fn(m) => with.copy())
}

/// text with every match replaced by what f makes of it.
pub fn (re: Regex) replace_with(text: string, f: fn(Match) -> string) -> string {
    var sb = strbuf()
    var last: size = 0
    for m in re.find_all(text) {
        sb.push(text[last..m.start])
        sb.push(f(m))
        last = m.end
    }
    sb.push(text[last..])
    return sb.into_string()
}

/// The pieces of text between its matches.
pub fn (re: Regex) split(text: string) -> List[string] {
    var out = List[string]()
    var last: size = 0
    for m in re.find_all(text) {
        if m.end == m.start && m.start == last && last < text.len() && m.start == 0 { continue }
        out.push(text[last..m.start].copy())
        last = m.end
    }
    out.push(text[last..].copy())
    return out
}
