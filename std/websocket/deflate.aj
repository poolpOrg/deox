// permessage-deflate (RFC 7692): the negotiation, and the two ends of
// the compressed stream.

import "flate"
import "strings"

let extension_name = "permessage-deflate"

// The four bytes that end a deflate block flushed to a byte boundary;
// a message goes without them and the reader puts them back.
let flush_tail = "\x00\x00\xff\xff"

// The window of DEFLATE: how far back a match may reach.
let window: size = 32768

// What the two sides agreed on.
struct Agreed {
    // The server compresses every message from an empty window.
    server_no_takeover: bool
    // The client does.
    client_no_takeover: bool
}

// One extension of a Sec-WebSocket-Extensions header: its name and
// its parameters, a value being "" when the parameter has none.
struct Extension {
    name: string
    params: List[(string, string)]
}

// The extensions a header's values list, in order; None when they
// cannot be read as a list of extensions.
fn parse_extensions(values: List[string]) -> Option[List[Extension]] {
    var out = List[Extension]()
    for value in values {
        for item in strings.split(value, ",") {
            let parts = strings.split(item, ";")
            let name = strings.to_lower(strings.trim(parts.get(0) or "", " \t"))
            if !is_token(name) { return None }
            var params = List[(string, string)]()
            for i in 1..parts.len() {
                let p = strings.trim(parts.get(i) or "", " \t")
                var key = p.copy()
                var val = ""
                if let Some(eq) = strings.index(p, "=") {
                    key = strings.trim(p[..eq], " \t")
                    val = strings.trim(p[eq + 1..], " \t")
                    // A value may be a token in quotes.
                    if val.len() >= 2 && val[0] == '"' && val[val.len() - 1] == '"' { val = val[1..val.len() - 1].copy() }
                    if !is_token(val) { return None }
                }
                key = strings.to_lower(key)
                if !is_token(key) { return None }
                params.push((key, val))
            }
            out.push(Extension{ name: name, params: params })
        }
    }
    return Some(out)
}

// Whether s is a token of RFC 9110.
fn is_token(s: string) -> bool {
    if s.len() == 0 { return false }
    for i in 0..s.len() {
        let b = s[i]
        let alnum = (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
        if !alnum && !strings.contains("!#$%&'*+-.^_`|~", s[i..i + 1]) { return false }
    }
    return true
}

// A window size as a parameter carries it: 8 to 15, plain digits.
fn window_bits(v: string) -> Option[int] {
    if v.len() == 0 || v.len() > 2 { return None }
    var n = 0
    for i in 0..v.len() {
        if v[i] < '0' || v[i] > '9' { return None }
        n = n * 10 + int(v[i] - '0')
    }
    if n < 8 || n > 15 || (v.len() == 2 && v[0] == '0') { return None }
    return Some(n)
}

// What a server makes of one offer of permessage-deflate: None when
// the offer cannot be taken as it stands, so that the next is tried.
// A window smaller than DEFLATE's own is the one thing declined: the
// compressor of `flate` always uses all of it. The client's window
// needs no limit, since this side reads any.
fn accept_offer(offer: Extension, no_takeover: bool) -> Option[Agreed] {
    var agreed = Agreed{ server_no_takeover: no_takeover, client_no_takeover: no_takeover }
    var seen = List[string]()
    for (key, val) in offer.params {
        if seen.contains(key) { return None }
        seen.push(key.copy())
        if key == "server_no_context_takeover" {
            if val.len() > 0 { return None }
            agreed.server_no_takeover = true
        } else if key == "client_no_context_takeover" {
            if val.len() > 0 { return None }
            agreed.client_no_takeover = true
        } else if key == "server_max_window_bits" {
            if (window_bits(val) or return None) != 15 { return None }
        } else if key == "client_max_window_bits" {
            if val.len() > 0 { discard window_bits(val) or return None }
        } else {
            return None
        }
    }
    return Some(agreed)
}

// The extension as the server's response names it.
fn (a: Agreed) header() -> string {
    var out = extension_name.copy()
    if a.server_no_takeover { out = out + "; server_no_context_takeover" }
    if a.client_no_takeover { out = out + "; client_no_context_takeover" }
    return out
}

// The offer a client makes. It does not say client_max_window_bits:
// a server could then ask for a window this side cannot keep to.
fn offer_header(no_takeover: bool) -> string {
    if no_takeover { return extension_name + "; client_no_context_takeover; server_no_context_takeover" }
    return extension_name.copy()
}

// What a client makes of the server's answer to its offer, or what is
// wrong with the answer.
fn check_answer(answer: Extension, asked_no_takeover: bool) -> Result[Agreed, string] {
    var agreed = Agreed{ server_no_takeover: false, client_no_takeover: false }
    var seen = List[string]()
    for (key, val) in answer.params {
        if seen.contains(key) { return Err(f"extension parameter {key} twice") }
        seen.push(key.copy())
        if key == "server_no_context_takeover" && val.len() == 0 {
            agreed.server_no_takeover = true
        } else if key == "client_no_context_takeover" && val.len() == 0 {
            agreed.client_no_takeover = true
        } else if key == "server_max_window_bits" {
            discard window_bits(val) or return Err("extension parameter server_max_window_bits")
        } else {
            // client_max_window_bits among them: it was not offered.
            return Err(f"extension parameter {key}")
        }
    }
    if asked_no_takeover && !agreed.server_no_takeover { return Err("the server kept its context though asked not to") }
    return Ok(agreed)
}

// The compressing end.
struct Packer {
    d: flate.Deflater
    level: int
    takeover: bool
}

fn packer(level: int, takeover: bool) -> Packer {
    return Packer{ d: flate.deflater(level), level: level, takeover: takeover }
}

// The compressed form of a piece of a message; it may be empty, the
// bits waiting for the next piece.
fn (p: inout Packer) part(data: string) -> string {
    var out = strbuf()
    p.d.add(&out, data, false)
    return out.into_string()
}

// The end of a message: what is still to be sent of it.
fn (p: inout Packer) finish() -> string {
    var out = strbuf()
    p.d.sync(&out)
    let all = out.into_string()
    if !p.takeover { p.d = flate.deflater(p.level) }
    return all[..all.len() - flush_tail.len()].copy()
}

// A whole message compressed.
fn (p: inout Packer) message(data: string) -> string {
    let head = p.part(data)
    return head + p.finish()
}

// The decompressing end. tail is the last of what it produced, up to
// a window of it, which the next message may reach back into.
struct Unpacker {
    z: flate.Inflater
    tail: string
    takeover: bool
}

fn unpacker(takeover: bool) -> Unpacker {
    return Unpacker{ z: flate.inflater(), tail: "", takeover: takeover }
}

// The message that data is the compressed form of, or what is wrong:
// TooLarge when it would be longer than max, which is found out
// without producing more than max bytes and a few.
fn (u: inout Unpacker) message(data: string, max: size) -> Result[string, Error] {
    var out = strbuf()
    out.push(u.tail)
    let base = out.len()
    u.z.feed(data)
    u.z.feed(flush_tail)
    let progress = match u.z.run(&out, base + max + 1) {
        Ok(p)  => p
        Err(e) => return Err(Error.Protocol(what: f"compressed message: {e.message()}"))
    }
    if out.len() - base > max { return Err(Error.TooLarge(limit: max)) }
    var ended = false
    match progress {
        Full      => return Err(Error.TooLarge(limit: max))
        NeedInput => { }
        // A block marked as the last: the stream starts over.
        Done      => ended = true
    }
    let all = out.into_string()
    let text = all[base..].copy()
    if ended || !u.takeover {
        u.z = flate.inflater()
        u.tail = ""
    }
    if u.takeover {
        u.tail = if all.len() > window { all[all.len() - window..].copy() } else { all }
    }
    return Ok(text)
}
