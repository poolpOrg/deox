// Frame-level cases, after the case list of the Autobahn TestSuite:
// a server's connection is fed scripted bytes and what it writes back
// is compared exactly, close code included. The bytes come through a
// stream in memory, so the cases are the same on every run.
import "binary"
import "http"
import "io"
import "random"
import "strings"
import "time"

// A stream that hands out a script a few bytes at a time and sends
// what is written to it down a channel, closed when the stream is.
struct Wire {
    input: string
    pos: size
    step: size
    out: chan string
}

fn (w: inout Wire) read(max: size) -> Result[string, io.Error] {
    mut n = if w.step < max { w.step } else { max }
    if w.input.len() - w.pos < n { n = w.input.len() - w.pos }
    let piece = w.input[w.pos..w.pos + n].copy()
    w.pos += n
    return Ok(piece)
}

fn (w: inout Wire) write(data: string) -> Result[(), io.Error] {
    w.out <- data.copy()
    return Ok(())
}

fn (w: inout Wire) set_stop(stop: chan ()) { }

fn (w: inout Wire) close_write() { }

fn (w: own Wire) close() {
    close(w.out)
}

fn echo_all(conn: own Conn) -> string {
    mut c = conn
    loop {
        let m = match c.read() {
            Ok(m)  => m
            Err(e) => return e.message()
        }
        c.write(m) or return "write failed"
    }
}

// One line for what an endpoint wrote: each frame as its kind and
// payload, a close frame as its code. A frame that is not final ends
// in "+"; a compressed one starts with "z".
fn summary(wire: string, masked: bool) -> string {
    mut u = unpacker(true)
    return summary_with(wire, masked, &u)
}

// summary, with the compressed frames inflated by u, which only reads
// messages of one frame.
fn summary_with(wire: string, masked: bool, u: inout Unpacker) -> string {
    mut parts = List[string]()
    mut at: size = 0
    while at < wire.len() {
        let h = match parse_header(wire, at) {
            Ok(h)     => h or break
            Err(what) => return "unreadable: " + what
        }
        if h.masked != masked { return "masked the wrong way round" }
        mut payload = wire[at + h.size..at + h.size + h.len].copy()
        if h.masked { payload = mask(payload, h.key, 0) }
        if h.rsv1 && h.fin {
            payload = match u.message(payload, 1 << 20) {
                Ok(text) => text
                Err(e)   => return e.message()
            }
        }
        at += h.size + h.len
        mut item = match h.opcode {
            0  => "+:" + payload
            1  => "T:" + payload
            2  => "B:" + payload
            8  => if payload.len() >= 2 { f"C:{binary.u16_be(payload, 0)}" + payload[2..] } else { "C:" }
            9  => "PING:" + payload
            10 => "P:" + payload
            _  => "?"
        }
        if h.rsv1 { item = "z" + item }
        if !h.fin { item = item + "+" }
        parts.push(item)
    }
    if at != wire.len() { parts.push("(cut)") }
    return strings.join(parts, "|")
}

// What a server's connection writes when it is fed input, step bytes
// at a time, and echoes; and how its reading ended.
fn served(input: string, step: size, opts: Options, agreed: Option[Agreed]) -> (string, string) {
    let out = chan string(4096)
    // The server's compressor keeps its context unless the agreement
    // says otherwise, and so must whoever reads it.
    mut u = unpacker(match agreed {
        Some(a) => !a.server_no_takeover
        None    => true
    })
    let raw = http.take(Wire{ input: input.copy(), pos: 0, step: step, out: out.copy() }, "")
    let end = echo_all(connect(raw, true, opts, "", agreed))
    mut wire = strbuf()
    while let Some(piece) = <-out { wire.push(piece) }
    return (summary_with(wire.into_string(), false, &u), end)
}

let key: [4]u8 = [0x37, 0xfa, 0x21, 0x3d]

// A client's frame.
fn cf(opcode: u8, fin: bool, payload: string) -> string {
    return encode(opcode, fin, false, payload, Some(key))
}

// A close frame with any code, the ones that may not be sent among
// them.
fn close_frame(code: int, reason: string) -> string {
    mut sb = strbuf()
    binary.push_u16_be(&sb, u16(code))
    sb.push(reason)
    return cf(op_close, true, sb.into_string())
}

// A frame with its first byte as given: reserved bits and opcodes.
fn odd(b0: u8, payload: string) -> string {
    let f = cf(op_text, true, payload)
    mut sb = strbuf()
    sb.push_byte(b0)
    sb.push(f[1..])
    return sb.into_string()
}

fn expect(name: string, input: string, want: string) {
    mut o = options()
    o.write_timeout = time.Duration(0)
    // All at once, a few bytes at a time, and a byte at a time: where
    // the frames are cut on the wire changes nothing.
    for step in [65536, 7, 1] {
        let (got, _) = served(input, size(step), o, None)
        assert(got == want, f"{name} (in steps of {step}): wrote {got}, want {want}")
    }
}

@test fn rfc_examples_parse_and_encode() {
    // RFC 6455 §5.7.
    assert(encode(op_text, true, false, "Hello", None) == "\x81\x05Hello", "a single-frame unmasked text message")
    assert(encode(op_text, true, false, "Hello", Some(key)) == "\x81\x85\x37\xfa\x21\x3d\x7f\x9f\x4d\x51\x58", "a single-frame masked text message")
    assert(encode(op_text, false, false, "Hel", None) + encode(op_continuation, true, false, "lo", None) == "\x01\x03Hel\x80\x02lo", "a fragmented unmasked text message")
    assert(encode(op_ping, true, false, "Hello", None) == "\x89\x05Hello", "an unmasked ping")
    assert(encode(op_pong, true, false, "Hello", Some(key)) == "\x8a\x85\x37\xfa\x21\x3d\x7f\x9f\x4d\x51\x58", "a masked pong")
    assert(strings.starts_with(encode(op_binary, true, false, strings.repeat("x", 256), None), "\x82\x7e\x01\x00"), "256 bytes in an unmasked binary message")
    assert(strings.starts_with(encode(op_binary, true, false, strings.repeat("x", 65536), None), "\x82\x7f\x00\x00\x00\x00\x00\x01\x00\x00"), "64 KiB in an unmasked binary message")
    let h = (parse_header("\x81\x85\x37\xfa\x21\x3d\x7f\x9f\x4d\x51\x58", 0) or panic("bad")) or panic("short")
    assert(h.fin && !h.rsv1 && h.opcode == op_text && h.masked && h.len == 5 && h.size == 6, "the masked example's header")
    assert(mask("\x7f\x9f\x4d\x51\x58", h.key, 0) == "Hello", "and its payload")
    // Every prefix of a header is a header not all there yet.
    let long = encode(op_binary, true, false, strings.repeat("x", 70000), Some(key))
    for n in 0..14 {
        match parse_header(long[..size(n)], 0) {
            Ok(got)   => match got { Some(_) => panic(f"a header from {n} bytes"), None => { } }
            Err(what) => panic(what)
        }
    }
    let whole = (parse_header(long, 0) or panic("bad")) or panic("short")
    assert(whole.len == 70000 && whole.size == 14, "the long form")
    // A length is in its shortest form, and below 2^63.
    for bad in [
        "\x82\x7e\x00\x7d",
        "\x82\x7f\x00\x00\x00\x00\x00\x00\xff\xff",
        "\x82\x7f\x80\x00\x00\x00\x00\x00\x00\x00",
    ] {
        match parse_header(bad, 0) {
            Ok(_)  => panic("a length that is not one")
            Err(_) => { }
        }
    }
}

@test fn utf8_is_checked_across_pieces() {
    for good in [
        "",
        "plain",
        "κόσμε",
        "\xed\x9f\xbf",
        "\xee\x80\x80",
        "\xf4\x8f\xbf\xbf",
        "\xef\xbf\xbe",
        "\x00",
        "\xf0\x90\x80\x80",
    ] {
        assert(valid_utf8(good), f"valid: {good}")
        // Cut anywhere, it is the same text.
        for cut in 0..good.len() + 1 {
            mut u = utf8()
            assert(u.feed(good[..cut]) && u.feed(good[cut..]) && u.complete(), "valid in two pieces")
        }
    }
    let bad = [
        "\x80", "\xbf", "\xc0\xaf", "\xc1\xbf", "\xe0\x80\xaf", "\xe0\x9f\xbf", "\xf0\x80\x80\xaf", "\xf0\x8f\xbf\xbf",
        "\xed\xa0\x80", "\xed\xbf\xbf", "\xf4\x90\x80\x80", "\xf5\x80\x80\x80", "\xf8\x88\x80\x80\x80", "\xfe", "\xff",
        "\xc2", "\xe2\x82", "\xf0\x9f\x98", "\xc2\x20", "\xe2\x28\xa1", "ok\xc3\x28",
    ]
    for s in bad { assert(!valid_utf8(s), "invalid text passed") }
    // An invalid byte is refused when it arrives, not at the end.
    mut u = utf8()
    assert(u.feed("κόσμε\xf4") && !u.complete(), "half a character")
    assert(!u.feed("\x90"), "the byte that cannot follow")
}

@test fn a_server_echoes_messages_of_every_shape() {
    let bye = close_frame(1000, "")
    expect("text", cf(op_text, true, "Hello") + bye, "T:Hello|C:1000")
    expect("binary", cf(op_binary, true, "\x00\xff\xfe") + bye, "B:\x00\xff\xfe|C:1000")
    expect("empty", cf(op_text, true, "") + bye, "T:|C:1000")
    for n in [125, 126, 127, 128, 65535, 65536] {
        let body = strings.repeat("*", size(n))
        let (got, _) = served(cf(op_text, true, body) + bye, 997, options(), None)
        assert(got == "T:" + body + "|C:1000", f"a text message of {n} bytes")
    }
    expect("two fragments", cf(op_text, false, "fragment1") + cf(op_continuation, true, "fragment2") + bye, "T:fragment1fragment2|C:1000")
    expect("empty fragments", cf(op_text, false, "") + cf(op_continuation, false, "") + cf(op_continuation, true, "") + bye, "T:|C:1000")
    expect(
        "a ping inside a fragmented message",
        cf(op_text, false, "fragment1") + cf(op_ping, true, "ping payload") + cf(op_continuation, true, "fragment2") + bye,
        "P:ping payload|T:fragment1fragment2|C:1000",
    )
    expect(
        "five fragments and two pings",
        cf(op_text, false, "f1") + cf(op_continuation, false, "f2") + cf(op_ping, true, "one") + cf(op_continuation, false, "f3") + cf(op_continuation, false, "f4") + cf(op_ping, true, "two") + cf(op_continuation, true, "f5") + bye,
        "P:one|P:two|T:f1f2f3f4f5|C:1000",
    )
    expect("a character cut between fragments", cf(op_text, false, "\xce\xba\xe1\xbd") + cf(op_continuation, true, "\xb9\xcf\x83") + bye, "T:\xce\xba\xe1\xbd\xb9\xcf\x83|C:1000")
}

@test fn pings_are_answered_and_pongs_ignored() {
    let bye = close_frame(1000, "")
    expect("ping", cf(op_ping, true, "") + bye, "P:|C:1000")
    expect("ping with payload", cf(op_ping, true, "Hello, world!") + bye, "P:Hello, world!|C:1000")
    expect("ping of 125 bytes", cf(op_ping, true, strings.repeat("\xfe", 125)) + bye, "P:" + strings.repeat("\xfe", 125) + "|C:1000")
    expect("pong nobody asked for", cf(op_pong, true, "unsolicited") + bye, "C:1000")
    expect("pong, then ping", cf(op_pong, true, "x") + cf(op_ping, true, "y") + bye, "P:y|C:1000")
    mut ten = ""
    mut want = ""
    for i in 0..10 {
        ten = ten + cf(op_ping, true, f"payload-{i}")
        want = want + f"P:payload-{i}|"
    }
    expect("ten pings", ten + bye, want + "C:1000")
    // 126 bytes: the frame is written with the long form, as a peer
    // that ignores the limit would.
    let long = encode(op_ping, true, false, strings.repeat("\xfe", 126), Some(key))
    expect("ping of 126 bytes", long, "C:1002")
}

@test fn what_breaks_the_protocol_ends_with_1002() {
    let hello = cf(op_text, true, "Hello")
    let ping = cf(op_ping, true, "")
    // Reserved bits, alone and after a message that is still answered.
    for rsv in [0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70] {
        expect(f"text with reserved bits {rsv}", odd(0x81 | u8(rsv), "Hello"), "C:1002")
        expect(f"reserved bits {rsv} after a message", hello + odd(0x81 | u8(rsv), "Hello") + ping, "T:Hello|C:1002")
    }
    expect("ping with a reserved bit", odd(0x89 | 0x40, "x"), "C:1002")
    expect("close with reserved bits", odd(0x88 | 0x70, "\x03\xe8"), "C:1002")
    // Reserved opcodes.
    for op in [3, 4, 5, 6, 7, 11, 12, 13, 14, 15] {
        expect(f"opcode {op}", odd(0x80 | u8(op), ""), "C:1002")
        expect(f"opcode {op} after a message", hello + odd(0x80 | u8(op), "payload") + ping, "T:Hello|C:1002")
    }
    // Fragmentation gone wrong.
    expect("a fragmented ping", cf(op_ping, false, "a") + cf(op_continuation, true, "b"), "C:1002")
    expect("a fragmented pong", cf(op_pong, false, "a") + cf(op_continuation, true, "b"), "C:1002")
    expect("a continuation of nothing, final", cf(op_continuation, true, "x") + hello, "C:1002")
    expect("a continuation of nothing, not final", cf(op_continuation, false, "x") + hello, "C:1002")
    expect("a new message inside a fragmented one", cf(op_text, false, "a") + cf(op_text, true, "b"), "C:1002")
    expect("a binary message inside a fragmented text", cf(op_text, false, "a") + cf(op_binary, true, "b"), "C:1002")
    expect(
        "a stray continuation after a whole message",
        cf(op_text, false, "fragment1") + cf(op_continuation, true, "fragment2") + cf(op_continuation, false, "fragment3") + cf(op_text, true, "x"),
        "T:fragment1fragment2|C:1002",
    )
    // The mask: a client's frames have one.
    expect("a frame without a mask", encode(op_text, true, false, "Hello", None), "C:1002")
    // A length that is not in its shortest form.
    expect("126 for a length of 5", "\x81\xfe\x00\x05" + cf(op_text, true, "Hello")[2..], "C:1002")
    expect("a length past 2^63", "\x82\xff\xff\xff\xff\xff\xff\xff\xff\xff" + "\x00\x00\x00\x00", "C:1002")
}

@test fn text_that_is_not_utf8_ends_with_1007() {
    let bad = "\xce\xba\xe1\xbd\xb9\xcf\x83\xce\xbc\xce\xb5\xed\xa0\x80edited"
    expect("invalid text", cf(op_text, true, bad), "C:1007")
    mut by_byte = ""
    for i in 0..bad.len() { by_byte = by_byte + cf(if i == 0 { op_text } else { op_continuation }, i == bad.len() - 1, bad[i..i + 1]) }
    expect("invalid text in fragments of one byte", by_byte, "C:1007")
    // The message is refused at the fragment that goes wrong: its end
    // is never sent here, and the connection has ended all the same.
    expect("fail fast", cf(op_text, false, "\xce\xba\xe1\xbd\xb9\xcf\x83\xce\xbc\xce\xb5") + cf(op_continuation, false, "\xf4\x90\x80\x80"), "C:1007")
    expect("fail fast in the middle of a character", cf(op_text, false, "\xce\xba\xf4") + cf(op_continuation, false, "\x90"), "C:1007")
    expect("a message that ends in half a character", cf(op_text, true, "\xce\xba\xe1\xbd"), "C:1007")
    expect("binary may hold anything", cf(op_binary, true, bad) + close_frame(1000, ""), "B:" + bad + "|C:1000")
}

@test fn close_frames_are_checked_and_answered() {
    expect("close after a message", cf(op_text, true, "Hello") + close_frame(1000, ""), "T:Hello|C:1000")
    expect("two close frames", close_frame(1000, "") + close_frame(1000, ""), "C:1000")
    expect("a ping after close", close_frame(1000, "") + cf(op_ping, true, ""), "C:1000")
    expect("a message after close", close_frame(1000, "") + cf(op_text, true, "Hello"), "C:1000")
    expect("close inside a fragmented message", cf(op_text, false, "fragment1") + close_frame(1000, "") + cf(op_continuation, true, "fragment2"), "C:1000")
    expect("close without a code", cf(op_close, true, ""), "C:1000")
    expect("close of one byte", cf(op_close, true, "a"), "C:1002")
    expect("close with a reason", close_frame(1000, "Hello World!"), "C:1000")
    expect("a reason of 123 bytes", close_frame(1000, strings.repeat("*", 123)), "C:1000")
    expect("a reason of 124 bytes", encode(op_close, true, false, close_payload(1000, strings.repeat("*", 124)), Some(key)), "C:1002")
    expect("a reason that is not UTF-8", close_frame(1000, "\xce\xba\xed\xa0\x80"), "C:1007")
    for code in [
        1000,
        1001,
        1002,
        1003,
        1007,
        1008,
        1009,
        1010,
        1011,
        1012,
        1013,
        1014,
        3000,
        3999,
        4000,
        4999,
    ] {
        expect(f"the code {code}", close_frame(code, ""), f"C:{code}")
    }
    for code in [0, 999, 1004, 1005, 1006, 1015, 1016, 1100, 2000, 2999, 5000, 65535] {
        expect(f"the code {code}", close_frame(code, ""), "C:1002")
    }
    // How the reader is told.
    let (_, end) = served(close_frame(1001, "going"), 100, options(), None)
    assert(end == "websocket: closed (1001: going)", end)
    let (_, none) = served(cf(op_close, true, ""), 100, options(), None)
    assert(none == "websocket: closed (1005)", none)
    let (wrote, cut) = served(cf(op_text, true, "Hello") + cf(op_text, false, "half"), 100, options(), None)
    assert(wrote == "T:Hello" && cut == "websocket: closed (1006)", f"a connection that just ends: {wrote}, {cut}")
    let (_, broken) = served(odd(0xf1, ""), 100, options(), None)
    assert(broken == "websocket: protocol error: a reserved bit is set", broken)
}

@test fn a_client_refuses_masked_frames() {
    let out = chan string(64)
    let script = encode(op_text, true, false, "from the server", None) + encode(op_text, true, false, "masked", Some(key))
    let raw = http.take(Wire{ input: script, pos: 0, step: 3, out: out.copy() }, "")
    mut c = connect(raw, false, options(), "", None)
    match c.read() {
        Ok(m)  => assert(text_of(m) == "T:from the server", "an unmasked frame is a server's")
        Err(e) => panic(e.message())
    }
    match c.read() {
        Ok(_)  => panic("a masked frame from a server was read")
        Err(e) => assert(e.message() == "websocket: protocol error: a masked frame from a server", e.message())
    }
    // What the client wrote is masked, each frame with a key of its own.
    mut wire = strbuf()
    while let Some(piece) = <-out { wire.push(piece) }
    assert(summary(wire.into_string(), true) == "C:1002", "the client's close frame, masked")
    mut keys = List[string]()
    for _ in 0..16 {
        let f = encode(op_text, true, false, "x", (Sender{ raw: http.take(Wire{ input: "", pos: 0, step: 1, out: chan string(1) }, ""), box: no_box(), closing: no_flag(), client: true, frame_size: 0, compress_min: 0, never: chan ()() }).key())
        let k = f[2..6].copy()
        assert(!keys.contains(k), "a mask used twice")
        keys.push(k)
    }
}

fn no_box() -> sync.Mutex[Outbox] {
    return sync.mutex(Outbox{ packer: packer(6, true), packing: false, streaming: false })
}

fn no_flag() -> sync.AtomicInt {
    return sync.atomic(0)
}

// A compressed client frame.
fn zf(p: inout Packer, opcode: u8, payload: string) -> string {
    return encode(opcode, true, true, p.message(payload), Some(key))
}

@test fn compressed_frames_are_read_and_bounded() {
    mut o = options()
    o.compression = true
    o.compress_min = 0
    o.max_message = 5000
    let both = Agreed{ server_no_takeover: false, client_no_takeover: false }
    let bye = close_frame(1000, "")
    // RFC 7692 §7.2.3.1: "Hello" compressed, in one frame and in two.
    let hello = "\xf2\x48\xcd\xc9\xc9\x07\x00"
    let (one, _) = served(encode(op_text, true, true, hello, Some(key)) + bye, 100, o, Some(both.copy()))
    assert(one == "zT:Hello|C:1000", "the RFC's compressed Hello, echoed compressed: " + one)
    let (two, _) = served(encode(op_text, false, true, hello[..3], Some(key)) + encode(op_continuation, true, false, hello[3..], Some(key)) + bye, 100, o, Some(both.copy()))
    assert(two == "zT:Hello|C:1000", "in two fragments")
    // §7.2.3.2: the second Hello reaches back into the first.
    let again = "\xf2\x00\x11\x00\x00"
    let (shared, _) = served(encode(op_text, true, true, hello, Some(key)) + encode(op_text, true, true, again, Some(key)) + bye, 100, o, Some(both.copy()))
    assert(shared == "zT:Hello|zT:Hello|C:1000", "context taken over, both ways: " + shared)
    // §7.2.3.3: a block without compression; §7.2.3.4: a final block.
    let (stored, _) = served(encode(op_text, true, true, "\x00\x05\x00\xfa\xffHello\x00", Some(key)) + bye, 100, o, Some(both.copy()))
    assert(stored == "zT:Hello|C:1000", "a stored block: " + stored)
    let (final, _) = served(encode(op_text, true, true, "\xf3\x48\xcd\xc9\xc9\x07\x00\x00", Some(key)) + encode(op_text, true, true, hello, Some(key)) + bye, 100, o, Some(both.copy()))
    assert(final == "zT:Hello|zT:Hello|C:1000", "a block marked final, and the message after it: " + final)
    // Without takeover on the server's side every answer stands alone.
    let (alone, _) = served(encode(op_text, true, true, hello, Some(key)) + encode(op_text, true, true, again, Some(key)) + bye, 100, o, Some(Agreed{ server_no_takeover: true, client_no_takeover: false }))
    assert(alone == "zT:Hello|zT:Hello|C:1000", "no takeover for the server: " + alone)
    // A reserved bit where it does not belong.
    let (cont, _) = served(encode(op_text, false, true, hello[..3], Some(key)) + encode(op_continuation, true, true, hello[3..], Some(key)), 100, o, Some(both.copy()))
    assert(cont == "C:1002", "RSV1 on a continuation: " + cont)
    let (plain, _) = served(encode(op_text, true, true, hello, Some(key)), 100, o, None)
    assert(plain == "C:1002", "RSV1 when nothing was agreed: " + plain)
    let (ctl, _) = served(encode(op_ping, true, true, hello, Some(key)), 100, o, Some(both.copy()))
    assert(ctl == "C:1002", "RSV1 on a ping: " + ctl)
    // What is not DEFLATE, and text that is not UTF-8 once inflated.
    let (junk, _) = served(encode(op_text, true, true, "\xff\xff\xff\xff", Some(key)), 100, o, Some(both.copy()))
    assert(junk == "C:1002", "a corrupt stream: " + junk)
    mut p = packer(6, true)
    let (bad, _) = served(zf(&p, op_text, "\xed\xa0\x80"), 100, o, Some(both.copy()))
    assert(bad == "C:1007", "invalid text, compressed: " + bad)
    // A bomb: 70 bytes on the wire, 60000 once inflated, limit 5000.
    mut q = packer(9, true)
    let bomb = zf(&q, op_binary, strings.repeat("\x00", 60000))
    assert(bomb.len() < 200, f"the bomb is {bomb.len()} bytes")
    let (boom, end) = served(bomb, 100, o, Some(both.copy()))
    assert(boom == "C:1009" && end == "websocket: message or frame longer than 5000 bytes", f"{boom}, {end}")
    mut r = packer(9, true)
    let (fits, _) = served(zf(&r, op_binary, strings.repeat("\x00", 5000)) + bye, 100, o, Some(both.copy()))
    assert(strings.starts_with(fits, "zB:") && strings.ends_with(fits, "|C:1000"), "a message at the limit")
}

@test fn limits_hold_before_anything_is_kept() {
    mut o = options()
    o.max_frame = 100
    o.max_message = 250
    o.write_timeout = time.Duration(0)
    // Only the header of the big frame is sent: the verdict needs no more.
    let (big, _) = served("\x82\xff\x00\x00\x00\x00\x7f\xff\xff\xff\x00\x00\x00\x00", 100, o, None)
    assert(big == "C:1009", "a frame of 2 GiB announced: " + big)
    let (frame, _) = served(cf(op_binary, true, strings.repeat("x", 101)), 100, o, None)
    assert(frame == "C:1009", "a frame of 101 bytes: " + frame)
    let f = cf(op_continuation, false, strings.repeat("x", 100))
    let (msg, _) = served(cf(op_binary, false, strings.repeat("x", 100)) + f + f, 1000, o, None)
    assert(msg == "C:1009", "a message of 300 bytes in frames of 100: " + msg)
    let (fits, _) = served(cf(op_binary, false, strings.repeat("x", 100)) + f + cf(op_continuation, true, strings.repeat("x", 50)) + close_frame(1000, ""), 1000, o, None)
    assert(strings.starts_with(fits, "B:xxx") && strings.ends_with(fits, "|C:1000"), "a message of 250")
    // Control frames do not count against the message.
    let (ctl, _) = served(cf(op_binary, false, strings.repeat("x", 100)) + f + cf(op_ping, true, strings.repeat("p", 100)) + cf(op_continuation, true, strings.repeat("x", 50)) + close_frame(1000, ""), 1000, o, None)
    assert(strings.starts_with(ctl, "P:ppp") && strings.ends_with(ctl, "|C:1000"), "a ping inside a message at the limit")
}

// A stream of valid client frames to mutate.
fn sample(r: inout random.Rng, p: inout Packer) -> string {
    mut sb = strbuf()
    for _ in 0..r.between(1, 6) {
        let n = size(r.below(300))
        let body = strings.repeat("ab\xce\xba", n / 4)
        match r.below(7) {
            0 => sb.push(cf(op_text, true, body))
            1 => sb.push(cf(op_binary, true, body))
            2 => {
                sb.push(cf(op_text, false, body))
                sb.push(cf(op_ping, true, "p"))
                sb.push(cf(op_continuation, true, body))
            }
            3 => sb.push(cf(op_ping, true, body[..if body.len() < 100 { body.len() } else { 100 }]))
            4 => sb.push(zf(&p, op_text, body))
            5 => sb.push(cf(op_pong, true, ""))
            _ => sb.push(encode(op_binary, true, false, strings.repeat("\x00", 70000), Some(key)))
        }
    }
    sb.push(close_frame(1000, "bye"))
    return sb.into_string()
}

@test fn mutated_streams_end_cleanly_and_stay_bounded() {
    mut r = random.seed(20261119)
    mut o = options()
    o.compression = true
    o.max_message = 100000
    o.max_frame = 80000
    o.write_timeout = time.Duration(0)
    mut ended = 0
    for round in 0..1500 {
        mut p = packer(1, true)
        let clean = sample(&r, &p)
        mut sb = strbuf()
        let kind = r.below(6)
        let at = size(r.below(int(clean.len())))
        if kind == 0 {
            // One byte changed.
            sb.push(clean[..at])
            sb.push_byte(u8.truncate(r.next()))
            sb.push(clean[at + 1..])
        } else if kind == 1 {
            // Cut short.
            sb.push(clean[..at])
        } else if kind == 2 {
            // Bytes inserted.
            sb.push(clean[..at])
            for _ in 0..r.between(1, 12) { sb.push_byte(u8.truncate(r.next())) }
            sb.push(clean[at..])
        } else if kind == 3 {
            // A bit flipped in each of several places.
            mut flips = List[size]()
            for _ in 0..r.between(1, 5) { flips.push(size(r.below(int(clean.len())))) }
            for i in 0..clean.len() {
                sb.push_byte(if flips.contains(i) { clean[i] ^ (u8(1) << u8(r.below(8))) } else { clean[i] })
            }
        } else if kind == 4 {
            // Noise.
            for _ in 0..r.between(1, 64) { sb.push_byte(u8.truncate(r.next())) }
        } else {
            sb.push(clean)
        }
        let input = sb.into_string()
        let step = size(r.between(1, 5000))
        let out = chan string(4096)
        let raw = http.take(Wire{ input: input.copy(), pos: 0, step: step, out: out.copy() }, "")
        let end = echo_all(connect(raw, true, o, "", Some(Agreed{ server_no_takeover: false, client_no_takeover: false })))
        mut wrote: size = 0
        mut wire = strbuf()
        while let Some(piece) = <-out {
            wrote += piece.len()
            wire.push(piece)
        }
        // An echo never writes more than it read, a header per frame
        // and a few bytes of deflate's framing aside.
        assert(wrote <= input.len() + 40 * 16 + 4096, f"round {round}: {input.len()} bytes in, {wrote} out")
        let said = summary(wire.into_string(), false)
        assert(!strings.starts_with(said, "unreadable") && !strings.ends_with(said, "(cut)"), f"round {round}: wrote what is no frame: {said}")
        assert(strings.starts_with(end, "websocket: "), f"round {round}: {end}")
        if kind == 5 { assert(end == "websocket: closed (1000: bye)", f"round {round}: an untouched stream ended with {end}") }
        ended += 1
    }
    assert(ended == 1500, "every round ended")
}
