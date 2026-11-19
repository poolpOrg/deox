// The LZMA decoder that .xz and .lzma share: a range coder over
// adaptive probabilities, and matches into the bytes decoded before.

// Where each group of probabilities starts in the one list that holds
// them all.
let p_match: size = 0
let p_rep: size = 192
let p_rep_g0: size = 204
let p_rep_g1: size = 216
let p_rep_g2: size = 228
let p_rep0_long: size = 240
let p_slot: size = 432
let p_special: size = 688
let p_align: size = 816
let p_len: size = 832
let p_rep_len: size = 1346
let p_literal: size = 1860

// What the decoder carries from one call of run to the next.
struct Coder {
    state: size
    rep0: size
    rep1: size
    rep2: size
    rep3: size
    range: u32
    code: u32
    /// The byte decoded last, which the next literal's probabilities
    /// depend on.
    prev: u8
    lc: u64
    lp: u64
    pb: u64
}

struct Lzma {
    probs: List[u16]
    c: Coder
}

fn lzma() -> Lzma {
    return Lzma{ probs: List[u16](), c: Coder{ state: 0, rep0: 0, rep1: 0, rep2: 0, rep3: 0, range: 0xFFFFFFFF, code: 0, prev: 0, lc: 0, lp: 0, pb: 0 } }
}

// set_props reads the byte that holds lc, lp and pb; false when it is
// out of range. LZMA2 allows lc + lp of 4 at most.
fn (z: inout Lzma) set_props(b: u8, lzma2: bool) -> bool {
    if b >= 225 { return false }
    let lc = u64(b % 9)
    let lp = u64((b / 9) % 5)
    let pb = u64(b / 45)
    if lzma2 && lc + lp > 4 { return false }
    z.c.lc = lc
    z.c.lp = lp
    z.c.pb = pb
    return true
}

// reset sets every probability to one half and the state to its start.
fn (z: inout Lzma) reset() {
    let n = p_literal + (size(768) << (z.c.lc + z.c.lp))
    if z.probs.len() == n {
        for i in 0..n { z.probs[i] = 1024 }
    } else {
        z.probs.clear()
        for _ in 0..n { z.probs.push(1024) }
    }
    z.c.state = 0
    z.c.rep0 = 0
    z.c.rep1 = 0
    z.c.rep2 = 0
    z.c.rep3 = 0
}

// start reads the five bytes that open a range-coded stream at
// inp[at..]; false when the first is not zero.
fn (z: inout Lzma) start(inp: string, at: size) -> bool {
    if inp[at] != 0 { return false }
    z.c.range = 0xFFFFFFFF
    z.c.code = u32(inp[at + 1]) << 24 | u32(inp[at + 2]) << 16 | u32(inp[at + 3]) << 8 | u32(inp[at + 4])
    return true
}

// What run reports.
let lz_more: int = 0
let lz_end: int = 1
let lz_short: int = 2
let lz_reach: int = 3
let lz_long: int = 4

fn lz_message(code: int) -> string {
    return match code {
        2 => "the compressed data ends inside a symbol"
        3 => "a match reaches before the start of the data"
        _ => "a match runs past the end of its chunk"
    }
}

// run decodes symbols from inp[ip0..] onto the pieces (see xz.aj)
// until it has made `soft` bytes or more, or `hard` bytes exactly, or
// meets the end marker, or, when `last` is false, fewer than 64 bytes
// of input are left: a symbol never takes more. A match that would
// pass `hard` is an error. floor is the position of the first byte
// since the dictionary was reset, and dict how far back a match may
// reach. It returns the piece being filled, a code (lz_more when it
// stopped for input or a limit), the input position and the bytes
// made.
//
// This is the one function where all of the time goes, which is why
// it is long: the range coder's state lives in locals, and decoding a
// bit is written out wherever one is decoded, since a call for each
// bit would cost more than the bit.
fn run(p: inout List[u16], c: inout Coder, cur0: own strbuf, chunks: inout List[string], dropped: size, floor: size, dict: size, inp: string, ip0: size, last: bool, soft: size, hard: size) -> (strbuf, int, size, size) {
    var cur = cur0
    var cbase = (dropped + chunks.len()) << 14
    let n = inp.len()
    var ip = ip0
    var rng = c.range
    var cod = c.code
    var state = c.state
    var rep0 = c.rep0
    var rep1 = c.rep1
    var rep2 = c.rep2
    var rep3 = c.rep3
    var prev = size(c.prev)
    let lc = c.lc
    let lp_mask = (size(1) << c.lp) - 1
    let pb_mask = (size(1) << c.pb) - 1
    var made: size = 0
    var result = lz_more
    var pr: u32 = 0
    var bound: u32 = 0
    var bit: u32 = 0
    var pi: size = 0
    main:
    loop {
        if made >= soft || made >= hard { break }
        if !last && n - ip < 64 { break }
        let pos = cbase + cur.len() - floor
        let pstate = pos & pb_mask
        pi = p_match + (state << 4) + pstate
        if rng < 16777216 {
            if ip >= n {
                result = lz_short
                break main
            }
            rng = rng << 8
            cod = cod << 8 | u32(inp[ip])
            ip += 1
        }
        pr = u32(p[pi])
        bound = (rng >> 11) * pr
        if cod < bound {
            rng = bound
            p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
            // A literal: eight bits down a tree chosen by the byte
            // before and the position.
            let lbase = p_literal + 768 * (((pos & lp_mask) << lc) + (prev >> (8 - lc)))
            var sym: size = 1
            if state < 7 {
                while sym < 256 {
                    pi = lbase + sym
                    if rng < 16777216 {
                        if ip >= n {
                            result = lz_short
                            break main
                        }
                        rng = rng << 8
                        cod = cod << 8 | u32(inp[ip])
                        ip += 1
                    }
                    pr = u32(p[pi])
                    bound = (rng >> 11) * pr
                    if cod < bound {
                        rng = bound
                        p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                        sym = sym << 1
                    } else {
                        rng -= bound
                        cod -= bound
                        p[pi] = u16.truncate(pr - (pr >> 5))
                        sym = sym << 1 | 1
                    }
                }
            } else {
                // After a match, the byte the match would have given
                // next steers the tree until the literal departs from
                // it.
                if rep0 >= pos {
                    result = lz_reach
                    break main
                }
                let q = cbase + cur.len() - rep0 - 1
                var mb = size(if q >= cbase { cur.get(q - cbase) or 0 } else { chunks[(q >> 14) - dropped][q & 16383] })
                var offs: size = 256
                while sym < 256 {
                    mb = mb << 1
                    let mbit = mb & offs
                    pi = lbase + offs + mbit + sym
                    if rng < 16777216 {
                        if ip >= n {
                            result = lz_short
                            break main
                        }
                        rng = rng << 8
                        cod = cod << 8 | u32(inp[ip])
                        ip += 1
                    }
                    pr = u32(p[pi])
                    bound = (rng >> 11) * pr
                    if cod < bound {
                        rng = bound
                        p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                        sym = sym << 1
                        offs = offs & ~mbit
                    } else {
                        rng -= bound
                        cod -= bound
                        p[pi] = u16.truncate(pr - (pr >> 5))
                        sym = sym << 1 | 1
                        offs = offs & mbit
                    }
                }
            }
            prev = sym & 255
            cur.push_byte(u8.truncate(sym))
            made += 1
            if cur.len() == 16384 {
                chunks.push(cur.into_string())
                cur = strbuf()
                cbase += 16384
            }
            state = if state < 4 { 0 } else if state < 10 { state - 3 } else { state - 6 }
            continue
        }
        rng -= bound
        cod -= bound
        p[pi] = u16.truncate(pr - (pr >> 5))
        // A match: a new distance, or one of the four used last.
        pi = p_rep + state
        if rng < 16777216 {
            if ip >= n {
                result = lz_short
                break main
            }
            rng = rng << 8
            cod = cod << 8 | u32(inp[ip])
            ip += 1
        }
        pr = u32(p[pi])
        bound = (rng >> 11) * pr
        var lb = p_len
        var fresh = false
        if cod < bound {
            rng = bound
            p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
            fresh = true
            rep3 = rep2
            rep2 = rep1
            rep1 = rep0
        } else {
            rng -= bound
            cod -= bound
            p[pi] = u16.truncate(pr - (pr >> 5))
            lb = p_rep_len
            pi = p_rep_g0 + state
            if rng < 16777216 {
                if ip >= n {
                    result = lz_short
                    break main
                }
                rng = rng << 8
                cod = cod << 8 | u32(inp[ip])
                ip += 1
            }
            pr = u32(p[pi])
            bound = (rng >> 11) * pr
            if cod < bound {
                rng = bound
                p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                pi = p_rep0_long + (state << 4) + pstate
                if rng < 16777216 {
                    if ip >= n {
                        result = lz_short
                        break main
                    }
                    rng = rng << 8
                    cod = cod << 8 | u32(inp[ip])
                    ip += 1
                }
                pr = u32(p[pi])
                bound = (rng >> 11) * pr
                if cod < bound {
                    rng = bound
                    p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                    // One byte from the last distance.
                    if rep0 >= pos {
                        result = lz_reach
                        break main
                    }
                    let q = cbase + cur.len() - rep0 - 1
                    let b = if q >= cbase { cur.get(q - cbase) or 0 } else { chunks[(q >> 14) - dropped][q & 16383] }
                    prev = size(b)
                    cur.push_byte(b)
                    made += 1
                    if cur.len() == 16384 {
                        chunks.push(cur.into_string())
                        cur = strbuf()
                        cbase += 16384
                    }
                    state = if state < 7 { 9 } else { 11 }
                    continue
                }
                rng -= bound
                cod -= bound
                p[pi] = u16.truncate(pr - (pr >> 5))
            } else {
                rng -= bound
                cod -= bound
                p[pi] = u16.truncate(pr - (pr >> 5))
                pi = p_rep_g1 + state
                if rng < 16777216 {
                    if ip >= n {
                        result = lz_short
                        break main
                    }
                    rng = rng << 8
                    cod = cod << 8 | u32(inp[ip])
                    ip += 1
                }
                pr = u32(p[pi])
                bound = (rng >> 11) * pr
                var dist = rep1
                if cod < bound {
                    rng = bound
                    p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                } else {
                    rng -= bound
                    cod -= bound
                    p[pi] = u16.truncate(pr - (pr >> 5))
                    pi = p_rep_g2 + state
                    if rng < 16777216 {
                        if ip >= n {
                            result = lz_short
                            break main
                        }
                        rng = rng << 8
                        cod = cod << 8 | u32(inp[ip])
                        ip += 1
                    }
                    pr = u32(p[pi])
                    bound = (rng >> 11) * pr
                    if cod < bound {
                        rng = bound
                        p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                        dist = rep2
                    } else {
                        rng -= bound
                        cod -= bound
                        p[pi] = u16.truncate(pr - (pr >> 5))
                        dist = rep3
                        rep3 = rep2
                    }
                    rep2 = rep1
                }
                rep1 = rep0
                rep0 = dist
            }
        }
        // The length: 2 to 9, 10 to 17 or 18 to 273, by two choices.
        pi = lb
        if rng < 16777216 {
            if ip >= n {
                result = lz_short
                break main
            }
            rng = rng << 8
            cod = cod << 8 | u32(inp[ip])
            ip += 1
        }
        pr = u32(p[pi])
        bound = (rng >> 11) * pr
        var tb = lb + 2 + (pstate << 3)
        var nb: size = 3
        var len: size = 2
        if cod < bound {
            rng = bound
            p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
        } else {
            rng -= bound
            cod -= bound
            p[pi] = u16.truncate(pr - (pr >> 5))
            pi = lb + 1
            if rng < 16777216 {
                if ip >= n {
                    result = lz_short
                    break main
                }
                rng = rng << 8
                cod = cod << 8 | u32(inp[ip])
                ip += 1
            }
            pr = u32(p[pi])
            bound = (rng >> 11) * pr
            if cod < bound {
                rng = bound
                p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                tb = lb + 130 + (pstate << 3)
                len = 10
            } else {
                rng -= bound
                cod -= bound
                p[pi] = u16.truncate(pr - (pr >> 5))
                tb = lb + 258
                nb = 8
                len = 18
            }
        }
        var m: size = 1
        for _ in 0..nb {
            pi = tb + m
            if rng < 16777216 {
                if ip >= n {
                    result = lz_short
                    break main
                }
                rng = rng << 8
                cod = cod << 8 | u32(inp[ip])
                ip += 1
            }
            pr = u32(p[pi])
            bound = (rng >> 11) * pr
            if cod < bound {
                rng = bound
                p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                m = m << 1
            } else {
                rng -= bound
                cod -= bound
                p[pi] = u16.truncate(pr - (pr >> 5))
                m = m << 1 | 1
            }
        }
        len += m - (size(1) << nb)
        if fresh {
            // The distance: a slot of six bits, then the bits the
            // slot calls for.
            tb = p_slot + ((if len < 6 { len - 2 } else { 3 }) << 6)
            m = 1
            for _ in 0..6 {
                pi = tb + m
                if rng < 16777216 {
                    if ip >= n {
                        result = lz_short
                        break main
                    }
                    rng = rng << 8
                    cod = cod << 8 | u32(inp[ip])
                    ip += 1
                }
                pr = u32(p[pi])
                bound = (rng >> 11) * pr
                if cod < bound {
                    rng = bound
                    p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                    m = m << 1
                } else {
                    rng -= bound
                    cod -= bound
                    p[pi] = u16.truncate(pr - (pr >> 5))
                    m = m << 1 | 1
                }
            }
            let slot = m - 64
            if slot < 4 {
                rep0 = slot
            } else {
                let direct = (slot >> 1) - 1
                var d = 2 | (slot & 1)
                if slot < 14 {
                    d = d << direct
                    tb = p_special + d - slot
                    m = 1
                    for i in 0..direct {
                        pi = tb + m - 1
                        if rng < 16777216 {
                            if ip >= n {
                                result = lz_short
                                break main
                            }
                            rng = rng << 8
                            cod = cod << 8 | u32(inp[ip])
                            ip += 1
                        }
                        pr = u32(p[pi])
                        bound = (rng >> 11) * pr
                        if cod < bound {
                            rng = bound
                            p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                            m = m << 1
                        } else {
                            rng -= bound
                            cod -= bound
                            p[pi] = u16.truncate(pr - (pr >> 5))
                            m = m << 1 | 1
                            d |= size(1) << i
                        }
                    }
                } else {
                    // Bits of even odds, then four more down a tree.
                    for _ in 0..direct - 4 {
                        if rng < 16777216 {
                            if ip >= n {
                                result = lz_short
                                break main
                            }
                            rng = rng << 8
                            cod = cod << 8 | u32(inp[ip])
                            ip += 1
                        }
                        rng = rng >> 1
                        if cod >= rng {
                            cod -= rng
                            d = d << 1 | 1
                        } else {
                            d = d << 1
                        }
                    }
                    d = d << 4
                    m = 1
                    for i in 0..size(4) {
                        pi = p_align + m
                        if rng < 16777216 {
                            if ip >= n {
                                result = lz_short
                                break main
                            }
                            rng = rng << 8
                            cod = cod << 8 | u32(inp[ip])
                            ip += 1
                        }
                        pr = u32(p[pi])
                        bound = (rng >> 11) * pr
                        if cod < bound {
                            rng = bound
                            p[pi] = u16.truncate(pr + ((2048 - pr) >> 5))
                            m = m << 1
                        } else {
                            rng -= bound
                            cod -= bound
                            p[pi] = u16.truncate(pr - (pr >> 5))
                            m = m << 1 | 1
                            d |= size(1) << i
                        }
                    }
                    if d == 0xFFFFFFFF {
                        result = lz_end
                        break main
                    }
                }
                rep0 = d
            }
            state = if state < 7 { 7 } else { 10 }
        } else {
            state = if state < 7 { 8 } else { 11 }
        }
        if rep0 >= pos || rep0 >= dict {
            result = lz_reach
            break main
        }
        if len > hard - made {
            result = lz_long
            break main
        }
        made += len
        let fill = cur.len()
        var src = cbase + fill - rep0 - 1
        if src < dropped << 14 {
            result = lz_reach
            break main
        }
        var rest = len
        while rest > 0 {
            var k = 16384 - cur.len()
            if k > rest { k = rest }
            if src >= cbase {
                var from = src - cbase
                for _ in 0..k {
                    cur.push_byte(cur.get(from) or 0)
                    from += 1
                }
            } else {
                let o = src & 16383
                if k > 16384 - o { k = 16384 - o }
                cur.push(chunks[(src >> 14) - dropped][o..o + k])
            }
            src += k
            rest -= k
            if cur.len() == 16384 {
                chunks.push(cur.into_string())
                cur = strbuf()
                cbase += 16384
            }
        }
        // The byte before the next literal is the match's last.
        let q = cbase + cur.len() - 1
        prev = size(if q >= cbase { cur.get(q - cbase) or 0 } else { chunks[(q >> 14) - dropped][q & 16383] })
    }
    c.range = rng
    c.code = cod
    c.state = state
    c.rep0 = rep0
    c.rep1 = rep1
    c.rep2 = rep2
    c.rep3 = rep3
    c.prev = u8.truncate(prev)
    return (cur, result, ip, made)
}
