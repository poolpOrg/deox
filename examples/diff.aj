// diff: the lines that differ between two files, as hunks with context.
//
//   diff OLD NEW    print the hunks; exit 1 when the files differ
//   diff selftest   diff a few built-in texts
//
// The edit script comes from a longest-common-subsequence table over
// the lines that are left once the common prefix and suffix are set
// aside, so two large files that differ in one place cost little.
import "os"
import "strings"

enum Edit {
    Keep(string)
    Del(string)
    Add(string)
}

fn same(a: List[string], i: size, b: List[string], j: size) -> bool {
    return (a.get(i) or "") == (b.get(j) or "")
}

// edits returns the script that turns a into b.
fn edits(a: List[string], b: List[string]) -> List[Edit] {
    var out = List[Edit]()
    var lo: size = 0
    while lo < a.len() && lo < b.len() && same(a, lo, b, lo) { lo += 1 }
    var ea = a.len()
    var eb = b.len()
    while ea > lo && eb > lo && same(a, ea - 1, b, eb - 1) {
        ea -= 1
        eb -= 1
    }
    for i in 0..lo { out.push(Edit.Keep((a.get(i) or "").copy())) }

    // t[i*w + j] is the length of the longest common subsequence of
    // a[lo+i..ea] and b[lo+j..eb].
    let n = ea - lo
    let m = eb - lo
    let w = m + 1
    var t = List[size]()
    for _ in 0..(n + 1) * w { t.push(0) }
    var i = n
    while i > 0 {
        i -= 1
        var j = m
        while j > 0 {
            j -= 1
            if same(a, lo + i, b, lo + j) {
                t[i * w + j] = t[(i + 1) * w + j + 1] + 1
            } else {
                let down = t[(i + 1) * w + j]
                let right = t[i * w + j + 1]
                t[i * w + j] = if down >= right { down } else { right }
            }
        }
    }
    i = 0
    var j: size = 0
    while i < n || j < m {
        if i < n && j < m && same(a, lo + i, b, lo + j) {
            out.push(Edit.Keep((a.get(lo + i) or "").copy()))
            i += 1
            j += 1
        } else if i < n && (j == m || t[(i + 1) * w + j] >= t[i * w + j + 1]) {
            out.push(Edit.Del((a.get(lo + i) or "").copy()))
            i += 1
        } else {
            out.push(Edit.Add((b.get(lo + j) or "").copy()))
            j += 1
        }
    }
    for k in ea..a.len() { out.push(Edit.Keep((a.get(k) or "").copy())) }
    return out
}

fn is_keep(e: Edit) -> bool {
    return match e {
        Keep(_) => true
        _       => false
    }
}

// A hunk is a run of edits with at most `context` kept lines around
// each change; start_a and start_b are the first lines it covers.
struct Hunk {
    start_a: size
    start_b: size
    lines: List[string]
    len_a: size
    len_b: size
}

fn (h: Hunk) header() -> string {
    return f"@@ -{h.start_a + 1},{h.len_a} +{h.start_b + 1},{h.len_b} @@"
}

fn hunks(script: List[Edit], context: size) -> List[Hunk] {
    var out = List[Hunk]()
    // near[k] says edit k is a change or within `context` of one.
    var near = List[bool]()
    for _ in 0..script.len() { near.push(false) }
    for k in 0..script.len() {
        match script.get(k) {
            Some(e) => {
                if is_keep(e) { continue }
            }
            None    => continue
        }
        let from = if k > context { k - context } else { 0 }
        var to = k + context + 1
        if to > script.len() { to = script.len() }
        for x in from..to { near[x] = true }
    }
    var line_a: size = 0
    var line_b: size = 0
    var open: Option[Hunk] = None
    for k in 0..script.len() {
        let e = script.get(k) or break
        if !near[k] {
            if let Some(h) = own open { out.push(h) }
            open = None
        } else {
            var h = open or Hunk{ start_a: line_a, start_b: line_b, lines: List[string](), len_a: 0, len_b: 0 }
            match e {
                Keep(s) => {
                    h.lines.push(f" {s}")
                    h.len_a += 1
                    h.len_b += 1
                }
                Del(s)  => {
                    h.lines.push(f"-{s}")
                    h.len_a += 1
                }
                Add(s)  => {
                    h.lines.push(f"+{s}")
                    h.len_b += 1
                }
            }
            open = Some(h)
        }
        match e {
            Keep(_) => {
                line_a += 1
                line_b += 1
            }
            Del(_)  => { line_a += 1 }
            Add(_)  => { line_b += 1 }
        }
    }
    if let Some(h) = own open { out.push(h) }
    return out
}

// show prints the hunks between two texts and reports whether there
// were any.
fn show(old: string, new: string, context: size) -> bool {
    let found = hunks(edits(strings.lines(old), strings.lines(new)), context)
    for h in found {
        print(h.header())
        for l in h.lines { print(l) }
    }
    return found.len() > 0
}

fn selftest() {
    let old = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\ntwelve\n"
    let new = "one\ntwo\n3\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\ntwelve\nthirteen\n"
    print("== a change and an addition")
    print(f"differ: {show(old, new, 1)}")
    print("== the same text")
    print(f"differ: {show(old, old, 3)}")
    print("== everything removed")
    print(f"differ: {show("a\nb\n", "", 3)}")
    print("== everything added")
    print(f"differ: {show("", "a\nb\n", 3)}")
    print("== moved and repeated lines, context joins the hunks")
    print(f"differ: {show("a\nb\nc\nd\ne\nf\ng\n", "b\na\nc\nd\ne\ng\ng\n", 2)}")
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        selftest()
        return Ok(())
    }
    if args.len() != 3 {
        eprint("usage: diff OLD NEW | diff selftest")
        os.exit(2)
    }
    let old = os.read_file(args.get(1) or "").wrap("reading the old file")?
    let new = os.read_file(args.get(2) or "").wrap("reading the new file")?
    if show(old, new, 3) { os.exit(1) }
    return Ok(())
}
