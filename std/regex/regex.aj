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
// A pattern from anywhere can be compiled and run: compile returns an
// error, never a panic, groups and stacked repeats nest at most
// max_nesting deep, and matching does not recurse, so neither a deep
// pattern nor a long one can overflow the stack. Time stays linear in
// the text, but a thread carries its captures, so a pattern with very
// many groups costs time and memory in proportion to their number
// times the pattern's length: bound the length of a pattern that is
// not your own.
//
//   let re = regex.compile(r"(\w+)@(\w+)\.com")?
//   re.is_match(line)
//   if let Some(m) = re.find(line) { print(m.text(line)) }
//
// Where no thread is in flight, the machine skips to where a match can
// start: the next occurrence of the bytes every match begins with, or
// the next byte one can begin with. A pattern that can match the empty
// string, or begins with an anchor or ., tries every position.

import "strings"

/// A pattern that did not parse.
pub enum Error {
    /// What is wrong with the pattern and the byte offset in it.
    Syntax(at: size, msg: string)
    /// The group opening at byte at, or the repeat operator there, would
    /// be nested deeper than limit.
    TooDeep(at: size, limit: size)
}

/// The error as one line: "regex: MSG at offset AT".
pub fn (e: Error) message() -> string {
    return match e {
        Syntax(at, msg)    => f"regex: {msg} at offset {at}"
        TooDeep(at, limit) => f"regex: nested deeper than {limit} at offset {at}"
    }
}

/// How deep groups may nest in a pattern, a repeat operator applied to
/// a repeat counting as a level too: `((a)*)*` is 2 deep, `a*?+` 3.
/// The parser and the compiler recurse once per level, and this keeps
/// them to a fraction of a task's stack, so compile returns an error
/// for any pattern instead of overflowing on a hostile one.
pub let max_nesting: size = 32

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
    Repeat(inner: ref Node, min: int, max: int)  // max -1: unbounded
}

struct Parser {
    pat: string
    pos: size
    groups: int
    // How many groups and stacked repeats are open around pos.
    depth: size
}

// One level deeper, for the group or the repeat at byte at.
fn (p: inout Parser) enter(at: size) -> Result[(), Error] {
    if p.depth >= max_nesting { return Err(Error.TooDeep(at: at, limit: max_nesting)) }
    p.depth += 1
    return Ok(())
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
    if c == 100 || c == 68 {
        // d D
        ranges.push((48, 57))
        return Some(Node.Class(ranges: ranges, negate: c == 68))
    }
    if c == 119 || c == 87 {
        // w W
        ranges.push((48, 57))
        ranges.push((65, 90))
        ranges.push((97, 122))
        ranges.push((95, 95))
        return Some(Node.Class(ranges: ranges, negate: c == 87))
    }
    if c == 115 || c == 83 {
        // s S
        ranges.push((32, 32))
        ranges.push((9, 13))
        return Some(Node.Class(ranges: ranges, negate: c == 83))
    }
    return None
}

// Every byte outside rs, as ranges: what \D, \W or \S adds to a class.
fn push_complement(ranges: inout List[(u8, u8)], rs: List[(u8, u8)]) {
    var start = -1
    for b in 0..256 {
        var inside = false
        for r in rs {
            if b >= int(r.0) && b <= int(r.1) { inside = true }
        }
        if inside {
            if start >= 0 { ranges.push((u8.truncate(start), u8.truncate(b - 1))) }
            start = -1
        } else if start < 0 {
            start = b
        }
    }
    if start >= 0 { ranges.push((u8.truncate(start), 255)) }
}

fn (p: inout Parser) parse_class() -> Result[Node, Error] {
    let open = p.pos
    p.pos += 1
    var negate = false
    if (p.peek() or 0) == 94 {
        // ^
        negate = true
        p.pos += 1
    }
    var ranges = List[(u8, u8)]()
    var first = true
    loop {
        let c = p.peek() or return fail(open, "unterminated [")
        if c == 93 && !first {
            // ]
            p.pos += 1
            break
        }
        first = false
        p.pos += 1
        var lo = c
        if c == 92 {
            // a backslash: the next byte literally, or a class
            let e = p.peek() or return fail(p.pos, "dangling backslash")
            p.pos += 1
            match class_escape(e) {
                Some(n) => {
                    match n {
                        Class(rs, neg) => {
                            if neg { push_complement(&ranges, rs) } else { for r in rs { ranges.push(r) } }
                        }
                        _              => { }
                    }
                    continue
                }
                None    => { lo = e }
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
    if c == 40 {
        // (
        p.enter(p.pos)?
        p.pos += 1
        p.groups += 1
        let index = p.groups
        let inner = p.parse_alt()?
        if (p.peek() or 0) != 41 { return fail(p.pos, "expected )") }
        p.pos += 1
        p.depth -= 1
        return Ok(Node.Group(inner: ref inner, index: index))
    }
    return p.parse_leaf(c)
}

// An atom that is not a group: it holds no other node, so its frame
// is not one the nesting multiplies.
fn (p: inout Parser) parse_leaf(c: u8) -> Result[Node, Error] {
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
    // The first operator repeats the atom; each one after it repeats a
    // repeat, a level deeper for the compiler and for the tree's drop.
    var stacked: size = 0
    loop {
        let c = p.peek() or 0
        if c != 42 && c != 43 && c != 63 { break }
        if stacked > 0 { p.enter(p.pos)? }
        stacked += 1
        if c == 42 { node = Node.Repeat(inner: ref node, min: 0, max: -1) }
        else if c == 43 { node = Node.Repeat(inner: ref node, min: 1, max: -1) }
        else { node = Node.Repeat(inner: ref node, min: 0, max: 1) }
        p.pos += 1
    }
    if stacked > 1 { p.depth -= stacked - 1 }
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
    while (p.peek() or 0) == 124 {
        // |
        p.pos += 1
        parts.push(p.parse_concat()?)
    }
    if parts.len() == 1 { return Ok(parts.pop() or Node.Any) }
    return Ok(Node.Alt(parts: parts))
}

fn parse(pat: string) -> Result[(Node, int), Error] {
    var p = Parser{ pat: pat.copy(), pos: 0, groups: 0, depth: 0 }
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
    Split(x: int, y: int)  // try x first, then y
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

// compile and compile_ref recurse once per level of the tree, so each
// keeps its frame small: what an alternation or a repeat needs lives
// in compile_alt and compile_repeat.

fn (prog: inout Program) compile(n: Node) {
    match n {
        Lit(b)                  => { discard prog.emit(Inst.Byte(b: b)) }
        Any                     => { discard prog.emit(Inst.Any) }
        Class(rs, neg)          => { discard prog.emit(Inst.Class(ranges: rs.copy(), negate: neg)) }
        Start                   => { discard prog.emit(Inst.Start) }
        End                     => { discard prog.emit(Inst.End) }
        Group(inner, index)     => prog.compile_group(inner, index)
        Concat(parts)           => { for part in parts { prog.compile(part) } }
        Alt(parts)              => prog.compile_alt(parts)
        Repeat(inner, min, max) => prog.compile_repeat(inner, min, max)
    }
}

fn (prog: inout Program) compile_ref(n: ref Node) {
    match n {
        Lit(b)                  => { discard prog.emit(Inst.Byte(b: b)) }
        Any                     => { discard prog.emit(Inst.Any) }
        Class(rs, neg)          => { discard prog.emit(Inst.Class(ranges: rs.copy(), negate: neg)) }
        Start                   => { discard prog.emit(Inst.Start) }
        End                     => { discard prog.emit(Inst.End) }
        Group(inner, index)     => prog.compile_group(inner, index)
        Concat(parts)           => { for part in parts { prog.compile(part) } }
        Alt(parts)              => prog.compile_alt(parts)
        Repeat(inner, min, max) => prog.compile_repeat(inner, min, max)
    }
}

fn (prog: inout Program) compile_group(inner: ref Node, index: int) {
    discard prog.emit(Inst.Save(slot: 2 * index))
    prog.compile_ref(inner)
    discard prog.emit(Inst.Save(slot: 2 * index + 1))
}

fn (prog: inout Program) compile_alt(parts: List[Node]) {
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

fn (prog: inout Program) compile_repeat(inner: ref Node, min: int, max: int) {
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

/// A compiled pattern. It is not changed by matching, so one Regex
/// serves any number of texts.
pub struct Regex {
    prog: Program
    groups: int
    // Where a match can start, for skipping the text where none can:
    // the bytes every match begins with, or failing that, which bytes
    // a match can begin with. filter is false when a match can start
    // anywhere: an empty match, an anchor or . before the first byte.
    filter: bool
    prefix: string
    first: List[bool]
}

/// Compiles a pattern, or says where it is malformed. Compile once and
/// keep the Regex: matching does not compile again. Any pattern gives a
/// Regex or an Error, never a panic: one nested deeper than max_nesting
/// is TooDeep.
pub fn compile(pat: string) -> Result[Regex, Error] {
    let (node, groups) = parse(pat)?
    var prog = Program{ insts: List[Inst](), slots: 2 * (groups + 1) }
    discard prog.emit(Inst.Save(slot: 0))
    prog.compile(node)
    discard prog.emit(Inst.Save(slot: 1))
    discard prog.emit(Inst.Match)
    let prefix = literal_prefix(prog)
    var first = List.filled(256, false)
    let filter = first_bytes(prog, &first)
    return Ok(Regex{ prog: prog, groups: groups, filter: filter, prefix: prefix, first: first })
}

// The bytes every match begins with: the Byte instructions the program
// runs from its start before anything that branches, waits on a class
// or asserts, Saves passed over. Empty when the first thing a match
// does is not one fixed byte.
fn literal_prefix(prog: Program) -> string {
    var sb = strbuf()
    var pc: size = 0
    while pc < prog.insts.len() {
        match prog.insts[pc] {
            Byte(b) => sb.push_byte(b)
            Save(_) => { }
            _       => break
        }
        pc += 1
    }
    return sb.into_string()
}

// first_bytes marks in first every byte a match can begin with,
// following from the start what consumes nothing, as add does. It
// returns false, and the marks mean nothing, when a match can start
// at any position: the program reaches Match, an anchor or Any before
// consuming a byte, or a class that takes every byte.
fn first_bytes(prog: Program, first: inout List[bool]) -> bool {
    var seen = List.filled(prog.insts.len(), false)
    var work = List[int]()
    work.push(0)
    while let Some(pc) = work.pop() {
        if seen[size(pc)] { continue }
        seen[size(pc)] = true
        match prog.insts[size(pc)] {
            Byte(b)        => first[size(b)] = true
            Class(rs, neg) => {
                for c in 0..256 {
                    if in_class(rs, neg, u8(c)) { first[size(c)] = true }
                }
            }
            Split(x, y)    => {
                work.push(y)
                work.push(x)
            }
            Jmp(to)        => work.push(to)
            Save(_)        => work.push(pc + 1)
            _              => return false
        }
    }
    for c in 0..256 {
        if !first[size(c)] { return true }
    }
    return false
}

// skip is where a match can next start, at pos or after it, or None
// when none can: the next occurrence of the prefix, or the next byte
// a match can begin with. Only for a Regex whose filter is on.
fn (re: Regex) skip(text: string, pos: size) -> Option[size] {
    if re.prefix.len() > 0 {
        return match strings.index(text[pos..], re.prefix) {
            Some(i) => Some(pos + i)
            None    => None
        }
    }
    var p = pos
    while p < text.len() {
        if re.first[size(text[p])] { return Some(p) }
        p += 1
    }
    return None
}

// ---------------------------------------------------------------------
// The Pike VM

struct Thread {
    pc: int
    caps: size  // where its captures start in Threads.caps
}

// The captures of the threads lie end to end in caps, slots ints each,
// and a thread names where its own start: a step allocates nothing,
// the lists being cleared and refilled in the storage they have.
struct Threads {
    list: List[Thread]
    caps: List[int]
    seen: List[int]  // per instruction: the step that last added it
    // add's own: the branches still to follow, each with where the set
    // it was reached under starts in sets, or -1 for the caller's; and
    // those sets, end to end. Both are empty between calls.
    work: List[(int, int)]
    sets: List[int]
}

fn threads(n: size) -> Threads {
    return Threads{ list: List[Thread](), caps: List[int](), seen: List.filled(n, -1), work: List[(int, int)](), sets: List[int]() }
}

// The set a branch of add runs under: the caller's, at `at` in src, or
// one a Save made on the way, at `set` in ts.sets. keep appends a copy
// to ts.caps, for a thread; fork to ts.sets, for a Save to write into.
fn (ts: inout Threads) keep(set: int, src: List[int], at: size, slots: size) {
    for i in 0..slots {
        let v = if set < 0 { src.get(at + i) or -1 } else { ts.sets.get(size(set) + i) or -1 }
        ts.caps.push(v)
    }
}

fn (ts: inout Threads) fork(set: int, src: List[int], at: size, slots: size) {
    for i in 0..slots {
        let v = if set < 0 { src.get(at + i) or -1 } else { ts.sets.get(size(set) + i) or -1 }
        ts.sets.push(v)
    }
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
// and queues the threads that wait on a byte. It walks with a list of
// the branches not yet taken instead of recursing: a pattern of ten
// thousand alternatives is a chain of ten thousand such instructions,
// and must not be ten thousand frames. The captures it starts under are
// the slots ints at `at` in src.
fn add(prog: Program, ts: inout Threads, step: int, start: int, src: List[int], at: size, text: string, pos: size) {
    let slots = size(prog.slots)
    var pc = start
    var set = -1
    // Whether a waiting branch may also run under the current set: if
    // none does, a Save writes into it instead of copying it, so a run
    // of groups costs one copy and not one each.
    var shared = true
    loop {
        var next = -1
        if (ts.seen.get(size(pc)) or 0) != step {
            ts.seen[size(pc)] = step
            match prog.insts.get(size(pc)) or Inst.Match {
                Jmp(to)     => next = to
                Split(x, y) => {
                    // x first; y waits, under the captures of this moment.
                    ts.work.push((y, set))
                    shared = true
                    next = x
                }
                Save(slot)  => {
                    if shared {
                        let n = ts.sets.len()
                        ts.fork(set, src, at, slots)
                        set = int(n)
                        shared = false
                    }
                    ts.sets[size(set) + size(slot)] = int(pos)
                    next = pc + 1
                }
                Start       => { if pos == 0 { next = pc + 1 } }
                End         => { if pos == text.len() { next = pc + 1 } }
                _           => {
                    let c = ts.caps.len()
                    ts.keep(set, src, at, slots)
                    ts.list.push(Thread{ pc: pc, caps: c })
                }
            }
        }
        if next < 0 {
            let (p, c) = ts.work.pop() or break
            next = p
            set = c
            shared = true
        }
        pc = next
    }
    ts.sets.clear()
}

// One step of the machine: every thread of cur waits on the byte at
// pos, and those it is go on into nxt at pos + 1. The captures of the
// first thread to match, if one does; the threads after it are dropped,
// having lower priority.
fn (re: Regex) step(cur: Threads, nxt: inout Threads, step: int, text: string, pos: size) -> Option[List[int]] {
    for t in cur.list {
        match re.prog.insts.get(size(t.pc)) or Inst.Match {
            Byte(b)        => { if pos < text.len() && text[pos] == b { add(re.prog, &nxt, step, t.pc + 1, cur.caps, t.caps, text, pos + 1) } }
            Any            => { if pos < text.len() { add(re.prog, &nxt, step, t.pc + 1, cur.caps, t.caps, text, pos + 1) } }
            Class(rs, neg) => { if pos < text.len() && in_class(rs, neg, text[pos]) { add(re.prog, &nxt, step, t.pc + 1, cur.caps, t.caps, text, pos + 1) } }
            Match          => {
                var caps = List[int]()
                for i in 0..size(re.prog.slots) { caps.push(cur.caps.get(t.caps + i) or -1) }
                return Some(caps)
            }
            _              => { }
        }
    }
    return None
}

// The leftmost match from `from` on, run in the lists a and b, which
// are empty before and after, with step counting on from the last
// search so that seen never needs resetting: find_all keeps one pair
// over all its matches. empty is a set of slots -1s.
fn (re: Regex) run_in(a: inout Threads, b: inout Threads, step: inout int, empty: List[int], text: string, from: size) -> Option[List[int]] {
    var best: Option[List[int]] = None
    var pos = from
    var flip = false  // whether b holds the current threads and a the next
    loop {
        // A fresh thread at this position has the lowest priority, and
        // only while nothing has matched yet.
        step += 1
        match best {
            Some(_) => { }
            None    => {
                // No thread in flight: a match can only start here, so
                // go on to where one can, or stop if none can.
                let idle = if flip { b.list.len() == 0 } else { a.list.len() == 0 }
                if idle && re.filter {
                    pos = re.skip(text, pos) or break
                }
                if flip { add(re.prog, &b, step, 0, empty, 0, text, pos) } else { add(re.prog, &a, step, 0, empty, 0, text, pos) }
            }
        }
        let live = if flip { b.list.len() } else { a.list.len() }
        if live == 0 { break }
        step += 1
        let found = if flip { re.step(b, &a, step, text, pos) } else { re.step(a, &b, step, text, pos) }
        if found.is_some() { best = found }
        if flip { b.list.clear(); b.caps.clear() } else { a.list.clear(); a.caps.clear() }
        flip = !flip
        if pos >= text.len() { break }
        pos += 1
    }
    a.list.clear()
    a.caps.clear()
    b.list.clear()
    b.caps.clear()
    return best
}

/// The leftmost match in text from `from` on, as capture offsets: slot
/// 2i and 2i+1 bound group i, group 0 being the whole match; -1 for a
/// group that did not take part.
fn (re: Regex) run_from(text: string, from: size) -> Option[List[int]] {
    let n = re.prog.insts.len()
    var a = threads(n)
    var b = threads(n)
    var step = 0
    let empty = List.filled(size(re.prog.slots), -1)
    return re.run_in(&a, &b, &step, empty, text, from)
}

fn (re: Regex) run(text: string) -> Option[List[int]] {
    return re.run_from(text, 0)
}

// add_pc is add without captures, for a yes-or-no answer; work is its
// list of branches not yet taken, empty between calls.
fn add_pc(prog: Program, pcs: inout List[int], seen: inout List[int], work: inout List[int], step: int, start: int, text: string, pos: size) {
    var pc = start
    loop {
        var next = -1
        if (seen.get(size(pc)) or 0) != step {
            seen[size(pc)] = step
            match prog.insts.get(size(pc)) or Inst.Match {
                Jmp(to)     => next = to
                Split(x, y) => {
                    work.push(y)
                    next = x
                }
                Save(_)     => next = pc + 1
                Start       => { if pos == 0 { next = pc + 1 } }
                End         => { if pos == text.len() { next = pc + 1 } }
                _           => pcs.push(pc)
            }
        }
        if next < 0 { next = work.pop() or break }
        pc = next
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
    var work = List[int]()
    for _ in 0..n { cseen.push(-1) }
    for _ in 0..n { nseen.push(-1) }
    var step = 0
    var pos: size = 0
    loop {
        step += 1
        if clist.len() == 0 && re.filter {
            pos = re.skip(text, pos) or break
        }
        add_pc(re.prog, &clist, &cseen, &work, step, 0, text, pos)
        if clist.len() == 0 { break }
        step += 1
        for pc in clist {
            match re.prog.insts.get(size(pc)) or Inst.Match {
                Byte(b)        => { if pos < text.len() && text[pos] == b { add_pc(re.prog, &nlist, &nseen, &work, step, pc + 1, text, pos + 1) } }
                Any            => { if pos < text.len() { add_pc(re.prog, &nlist, &nseen, &work, step, pc + 1, text, pos + 1) } }
                Class(rs, neg) => { if pos < text.len() && in_class(rs, neg, text[pos]) { add_pc(re.prog, &nlist, &nseen, &work, step, pc + 1, text, pos + 1) } }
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
        None       => None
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
    let n = re.prog.insts.len()
    var a = threads(n)
    var b = threads(n)
    var step = 0
    let empty = List.filled(size(re.prog.slots), -1)
    var pos: size = 0
    while pos <= text.len() {
        let caps = re.run_in(&a, &b, &step, empty, text, pos) or break
        let m = re.to_match(caps)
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
