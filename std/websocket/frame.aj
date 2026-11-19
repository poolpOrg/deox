// Frames (RFC 6455 §5): the header, the mask, close payloads, and the
// check that text is UTF-8.

import "binary"

let op_continuation: u8 = 0
let op_text: u8 = 1
let op_binary: u8 = 2
let op_close: u8 = 8
let op_ping: u8 = 9
let op_pong: u8 = 10

// The most a control frame carries.
let control_max: size = 125

// A frame's header as it was read.
struct Header {
    fin: bool
    rsv1: bool
    opcode: u8
    masked: bool
    key: [4]u8
    // The length of the payload.
    len: size
    // The length of the header itself.
    size: size
}

fn no_header() -> Header {
    return Header{ fin: false, rsv1: false, opcode: 0, masked: false, key: [4]u8{}, len: 0, size: 0 }
}

fn (h: Header) is_control() -> bool {
    return h.opcode >= 8
}

// The header that starts at buf[at], None when buf does not hold all
// of it yet, or what is wrong with it. Everything that can be told
// from the header alone is told here, and as early as the bytes allow:
// a reserved bit or opcode from the first byte, a control frame that
// is fragmented or too long from the second.
fn parse_header(buf: string, at: size) -> Result[Option[Header], string] {
    if at >= buf.len() { return Ok(None) }
    let avail = buf.len() - at
    let b0 = buf[at]
    let opcode = b0 & 0x0f
    if b0 & 0x30 != 0 { return Err("a reserved bit is set") }
    if (opcode > 2 && opcode < 8) || opcode > 10 { return Err(f"reserved opcode {opcode}") }
    let fin = b0 & 0x80 != 0
    let rsv1 = b0 & 0x40 != 0
    if opcode >= 8 {
        if !fin { return Err("fragmented control frame") }
        if rsv1 { return Err("a reserved bit is set on a control frame") }
    }
    if avail < 2 { return Ok(None) }
    let b1 = buf[at + 1]
    let masked = b1 & 0x80 != 0
    let short = size(b1 & 0x7f)
    if opcode >= 8 && short > control_max { return Err("control frame longer than 125 bytes") }
    var len = short
    var used: size = 2
    if short == 126 {
        if avail < 4 { return Ok(None) }
        len = size(binary.u16_be(buf, at + 2))
        if len < 126 { return Err("a length that is not in its shortest form") }
        used = 4
    } else if short == 127 {
        if avail < 10 { return Ok(None) }
        let wide = binary.u64_be(buf, at + 2)
        if wide >> 63 != 0 { return Err("a length with its highest bit set") }
        if wide < 65536 { return Err("a length that is not in its shortest form") }
        len = size(wide)
        used = 10
    }
    var key = [4]u8{}
    if masked {
        if avail < used + 4 { return Ok(None) }
        for i in 0..size(4) { key[i] = buf[at + used + i] }
        used += 4
    }
    return Ok(Some(Header{ fin: fin, rsv1: rsv1, opcode: opcode, masked: masked, key: key, len: len, size: used }))
}

// data with the mask applied, as if it started offset bytes into the
// payload: masking and unmasking are the same.
fn mask(data: string, key: [4]u8, offset: size) -> string {
    var sb = strbuf()
    var k = offset & 3
    for i in 0..data.len() {
        sb.push_byte(data[i] ^ key[k])
        k = (k + 1) & 3
    }
    return sb.into_string()
}

// One frame on the wire. key is the mask of a client's frame, which
// must be fresh from rand for each; None for a server's.
fn encode(opcode: u8, fin: bool, rsv1: bool, payload: string, key: Option[[4]u8]) -> string {
    var sb = strbuf()
    var b0 = opcode
    if fin { b0 |= 0x80 }
    if rsv1 { b0 |= 0x40 }
    sb.push_byte(b0)
    let m: u8 = match key {
        Some(_) => 0x80
        None    => 0
    }
    let n = payload.len()
    if n < 126 {
        sb.push_byte(m | u8(n))
    } else if n < 65536 {
        sb.push_byte(m | 126)
        binary.push_u16_be(&sb, u16(n))
    } else {
        sb.push_byte(m | 127)
        binary.push_u64_be(&sb, u64(n))
    }
    match key {
        Some(k) => {
            for i in 0..size(4) { sb.push_byte(k[i]) }
            sb.push(mask(payload, k, 0))
        }
        None    => sb.push(payload)
    }
    return sb.into_string()
}

// Where a UTF-8 text stands between two pieces of it: how many bytes
// the character in progress still needs, and the range the next one
// must be in, which is what keeps out overlong forms, surrogates and
// what lies past U+10FFFF.
struct Utf8 {
    need: u8
    lo: u8
    hi: u8
}

fn utf8() -> Utf8 {
    return Utf8{ need: 0, lo: 0x80, hi: 0xbf }
}

// Takes the next piece; false as soon as the text cannot be UTF-8.
fn (u: inout Utf8) feed(data: string) -> bool {
    var need = u.need
    var lo = u.lo
    var hi = u.hi
    for i in 0..data.len() {
        let b = data[i]
        if need == 0 {
            if b < 0x80 { continue }
            lo = 0x80
            hi = 0xbf
            if b >= 0xc2 && b <= 0xdf {
                need = 1
            } else if b >= 0xe0 && b <= 0xef {
                need = 2
                if b == 0xe0 { lo = 0xa0 }
                if b == 0xed { hi = 0x9f }
            } else if b >= 0xf0 && b <= 0xf4 {
                need = 3
                if b == 0xf0 { lo = 0x90 }
                if b == 0xf4 { hi = 0x8f }
            } else {
                return false
            }
        } else {
            if b < lo || b > hi { return false }
            need -= 1
            lo = 0x80
            hi = 0xbf
        }
    }
    u.need = need
    u.lo = lo
    u.hi = hi
    return true
}

// Whether the text may end here: no character is half read.
fn (u: Utf8) complete() -> bool {
    return u.need == 0
}

fn valid_utf8(s: string) -> bool {
    var u = utf8()
    return u.feed(s) && u.complete()
}

// Whether a close code may arrive in a close frame (RFC 6455 §7.4):
// the codes the protocol defines for the wire, those registered since,
// and the ranges left to libraries and applications. 1005, 1006 and
// 1015 are for reporting only and never sent.
fn receivable(code: int) -> bool {
    if code >= 3000 && code <= 4999 { return true }
    return (code >= 1000 && code <= 1003) || (code >= 1007 && code <= 1014)
}

// The payload of a close frame; a code of 1005, "no code", gives the
// empty one.
fn close_payload(code: int, reason: string) -> string {
    if code == no_status { return "" }
    var sb = strbuf()
    binary.push_u16_be(&sb, u16(code))
    sb.push(reason)
    return sb.into_string()
}

// The code and the reason of a close frame's payload, or the error the
// payload is: one byte, a code that may not be sent, a reason that is
// not UTF-8.
fn parse_close(payload: string) -> Result[(int, string), Error] {
    if payload.len() == 0 { return Ok((no_status, "")) }
    if payload.len() == 1 { return Err(Error.Protocol(what: "close frame of one byte")) }
    let code = int(binary.u16_be(payload, 0))
    if !receivable(code) { return Err(Error.Protocol(what: f"close code {code}")) }
    let reason = payload[2..].copy()
    if !valid_utf8(reason) { return Err(Error.InvalidUtf8) }
    return Ok((code, reason))
}
