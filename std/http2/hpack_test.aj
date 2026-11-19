import "hex"
import "random"
import "strings"

fn field(name: string, value: string) -> Field {
    return Field{ name: name.copy(), value: value.copy(), sensitive: false }
}

fn show(fields: List[Field]) -> string {
    var parts = List[string]()
    for f in fields { parts.push(f.name + "=" + f.value + if f.sensitive { "!" } else { "" }) }
    return strings.join(parts, "&")
}

fn decoded(d: inout Decoder, wire: string) -> string {
    return match d.decode(wire, 1 << 20) {
        Ok(fields) => show(fields)
        Err(e)     => "error: " + e
    }
}

fn bytes(digits: string) -> string {
    return hex.decode(strings.replace(digits, " ", "")) or panic("bad hex in a test")
}

@test fn integers_take_the_rfcs_forms() {
    // RFC 7541 C.1: 10 in five bits, 1337 in five bits, 42 in eight.
    var a = strbuf()
    write_int(&a, 0, 5, 10)
    assert(a.into_string() == "\x0a", "10 with a prefix of 5 bits")
    var b = strbuf()
    write_int(&b, 0, 5, 1337)
    assert(b.into_string() == "\x1f\x9a\x0a", "1337 with a prefix of 5 bits")
    var c = strbuf()
    write_int(&c, 0, 8, 42)
    assert(c.into_string() == "\x2a", "42 with a prefix of 8 bits")
    assert((read_int("\x1f\x9a\x0a", 0, 5) or panic("1337")) == (1337, 3), "1337 read back")
    assert((read_int("\xea", 0, 5) or panic("10")) == (10, 1), "the bits above the prefix are not the integer's")
    // Every prefix, across the boundaries of each length.
    for n in 1..9 {
        for v in [
            0,
            1,
            30,
            31,
            32,
            126,
            127,
            128,
            254,
            255,
            256,
            16383,
            16384,
            2097151,
            2097152,
            0x7fffffff,
        ] {
            var sb = strbuf()
            write_int(&sb, 0, u8(n), size(v))
            let wire = sb.into_string()
            assert((read_int(wire, 0, u8(n)) or panic("round trip")) == (size(v), wire.len()), f"{v} with a prefix of {n} bits")
        }
    }
    // What is no integer: one that never ends, one that ends the block,
    // one past 2^31, however it is spelled.
    for bad in [
        "1f",
        "1f ff",
        "1f ff ff ff ff 0f",
        "1f ff ff ff ff ff ff ff ff ff 01",
        "1f 80 80 80 80 80 80 80 80 80 80 01",
        "1f e1 ff ff ff 0f",
    ] {
        match read_int(bytes(bad), 0, 5) {
            Ok((v, _)) => panic(f"{bad} read as {v}")
            Err(_)     => { }
        }
    }
    assert((read_int(bytes("1f e0 ff ff ff 07"), 0, 5) or panic("2^31-1")) == (0x7fffffff, 6), "the largest integer")
    assert((read_int(bytes("1f 00"), 0, 5) or panic("31")) == (31, 2), "31 needs a second byte")
    assert((read_int(bytes("1f 80 00"), 0, 5) or panic("31, long")) == (31, 3), "a longer spelling is still the number")
}

@test fn huffman_round_trips_and_refuses_bad_padding() {
    let h = huffman()
    var all = strbuf()
    for b in 0..256 { all.push_byte(u8(b)) }
    let texts = [
        "",
        "a",
        "www.example.com",
        "no-cache",
        "custom-key",
        "Mon, 21 Oct 2013 20:13:21 GMT",
        "\x00\xff\x7f\x80",
        all.into_string(),
    ]
    for t in texts {
        var sb = strbuf()
        huffman_encode(&sb, t)
        let coded = sb.into_string()
        assert(coded.len() == huffman_len(t), "the length is known before the bytes")
        assert((h.decode(coded) or panic("decoding what was encoded")) == t, "round trip")
    }
    // RFC 7541 C.4.1: www.example.com.
    var sb = strbuf()
    huffman_encode(&sb, "www.example.com")
    assert(sb.into_string() == bytes("f1e3 c2e5 f23a 6ba0 ab90 f4ff"), "the RFC's code for www.example.com")
    // "a" is 00011: three bits of padding. Each way to get it wrong.
    assert((h.decode("\x1f") or "?") == "a", "padded with ones")
    for (bad, why) in [
        ("\x18", "padding that is not ones"),
        ("\x1f\xff", "a whole byte of padding"),
        ("\x1f\xff\xff\xff\xff", "the end-of-string symbol"),
        ("\xff\xff\xff\xff", "the end-of-string symbol alone"),
        ("\xff", "eight bits of padding and no symbol"),
        ("\xfe", "half a code that is not padding"),
    ] {
        match h.decode(bad) {
            Ok(s)  => panic(f"{why}: decoded {s.len()} bytes")
            Err(e) => assert(strings.starts_with(e, "huffman: "), e)
        }
    }
    // Two five-bit symbols and six bits left that hold a third.
    var three = strbuf()
    huffman_encode(&three, "ace")
    assert((h.decode(three.into_string()) or "?") == "ace", "a symbol in the last bits")
    // Random strings, decoded a second time from the same decoder.
    var r = random.seed(7541)
    for _ in 0..500 {
        var text = strbuf()
        for _ in 0..r.below(40) { text.push_byte(u8.truncate(r.next())) }
        let t = text.into_string()
        var coded = strbuf()
        huffman_encode(&coded, t)
        assert((h.decode(coded.into_string()) or panic("random text")) == t, "random round trip")
    }
}

@test fn the_tables_are_the_rfcs() {
    assert(static_names[0] == ":authority" && static_values[1] == "GET" && static_names[60] == "www-authenticate", "the static table's ends")
    assert(static_names[7] == ":status" && static_values[7] == "200" && static_values[13] == "500", "the statuses")
    assert(huff_codes[0] == 0x1ff8 && huff_lens[0] == 13 && huff_codes[256] == 0x3fffffff && huff_lens[256] == 30, "the code's ends")
    assert(huff_codes[97] == 0x3 && huff_lens[97] == 5 && huff_codes[47] == 0x18 && huff_lens[47] == 6, "a and /")
    var d = decoder(4096)
    assert(decoded(&d, "\x82\x87\x84\xbd") == "error: index 61 past the end of the table" || decoded(&d, "\x82\x87\x84") == ":method=GET&:scheme=https&:path=/", "indexed fields")
    assert(decoded(&d, "\xbd") == "www-authenticate=", "the last static entry")
    assert(decoded(&d, "\xbe") == "error: index 62 past the end of the table", "an empty dynamic table")
    assert(decoded(&d, "\x80") == "error: index 0", "index 0")
}

@test fn the_dynamic_table_evicts_and_resizes() {
    var d = decoder(4096)
    // Literal with indexing: x-a: 1 is 36 bytes of table.
    assert(decoded(&d, "\x40\x03x-a\x011") == "x-a=1", "a literal that enters the table")
    assert(decoded(&d, "\xbe") == "x-a=1" && d.table.size == 36, "and is found there")
    // A size update shrinks the table, and only at the start of a block.
    assert(decoded(&d, "\x20\xbe") == "error: index 62 past the end of the table", "a table of no bytes holds nothing")
    assert(d.table.max == 0 && d.table.size == 0, "resized to nothing")
    assert(decoded(&d, "\x3f\xe1\x1f") == "" && d.table.max == 4096, "back to 4096")
    assert(decoded(&d, "\x3f\xe2\x1f") == "error: a table size of 4097 where 4096 is allowed", "past what was allowed")
    assert(decoded(&d, "\x82\x20") == "error: a table size update after a field", "an update after a field")
    // An entry larger than the table empties it.
    var small = decoder(64)
    assert(decoded(&small, "\x40\x03x-a\x011") == "x-a=1" && small.table.entries.len() == 1, "one entry fits")
    assert(decoded(&small, "\x40\x03x-b\x012") == "x-b=2" && small.table.entries.len() == 1 && decoded(&small, "\xbe") == "x-b=2", "the older one is evicted")
    assert(decoded(&small, "\x40\x03x-c\x40" + strings.repeat("v", 64)) == "x-c=" + strings.repeat("v", 64) && small.table.entries.len() == 0, "an entry too large empties the table")
    // Never indexed and without indexing leave the table alone.
    assert(decoded(&small, "\x10\x03x-s\x01s\x00\x03x-n\x01n") == "x-s=s!&x-n=n" && small.table.entries.len() == 0, "literals that stay out")
}

@test fn blocks_that_cannot_be_decoded_are_errors() {
    for bad in [
        "40", "40 03 78", "40 03 78 2d 61", "40 03 78 2d 61 05 31", "00 7f", "7f", "be", "ff ff ff ff ff ff",
        "40 81 ff 01 31", "00 01 78 83 ff ff ff", "40 7f ff ff ff ff 7f",
    ] {
        var d = decoder(4096)
        assert(strings.starts_with(decoded(&d, bytes(bad)), "error: "), f"{bad}: {decoded(&d, bytes(bad))}")
    }
}

@test fn a_header_list_is_capped_and_the_table_kept() {
    // One entry of 4000 bytes, then a block that names it 20000 times:
    // 20 KiB on the wire for 80 MB of headers.
    var d = decoder(4096)
    let big = strings.repeat("v", 4000)
    var first = strbuf()
    first.push("\x40\x01b\x7f\xa1\x1e")
    first.push(big)
    assert(decoded(&d, first.into_string()) == "b=" + big, "the entry")
    let bomb = strings.repeat("\xbe", 20000)
    let got = d.decode(bomb, 65536) or panic("the bomb decodes")
    assert(d.overflow && got.len() == 16, f"{got.len()} fields kept of 20000, overflow {d.overflow}")
    // The table went on being kept: what was indexed in a block that
    // overflowed is there afterwards.
    let more = d.decode(strings.repeat("\xbe", 100) + "\x40\x03x-a\x011", 4096) or panic("decodes")
    assert(d.overflow && more.len() == 1, "overflow again")
    assert(decoded(&d, "\xbe") == "x-a=1", "the entry added by the block that overflowed")
    assert(!d.overflow, "a small block after it is whole")
}

@test fn the_encoder_and_the_decoder_agree() {
    var e = encoder(4096)
    var d = decoder(4096)
    var r = random.seed(9113)
    let names = [
        ":method",
        ":path",
        ":status",
        "accept",
        "cookie",
        "x-request-id",
        "user-agent",
        "content-type",
        "authorization",
        "x-long",
    ]
    for round in 0..300 {
        var fields = List[Field]()
        for _ in 0..r.between(1, 12) {
            let name = names[size(r.below(10))]
            var value = strbuf()
            for _ in 0..r.below(if name == "x-long" { 5000 } else { 30 }) { value.push_byte(u8(r.between(32, 126))) }
            // A value from a few, so that entries repeat and are found.
            let v = if r.chance(0.5) { f"v{r.below(4)}" } else { value.into_string() }
            fields.push(Field{ name: name.copy(), value: v, sensitive: name == "authorization" })
        }
        if round % 37 == 5 {
            let n = size(r.below(4097))
            e.resize(n)
        }
        let wire = e.encode(fields)
        let back = d.decode(wire, 1 << 24) or panic("the decoder refuses the encoder")
        assert(show(back) == show(fields), f"round {round}")
        assert(d.table.size == e.table.size && d.table.max == e.table.max && d.table.entries.len() == e.table.entries.len(), f"round {round}: the two tables differ")
    }
    // A sensitive field never enters a table, and says so on the wire.
    var s = encoder(4096)
    let wire = s.encode([Field{ name: "authorization", value: "Basic secret", sensitive: true }])
    assert(wire[0] == 0x1f && s.table.entries.len() == 0, "never indexed, with the static name")
    // Two resizes between blocks: the lowest is announced, then the last.
    var z = encoder(4096)
    z.resize(0)
    z.resize(1024)
    assert(strings.starts_with(z.encode([field(":method", "GET")]), "\x20\x3f\xe1\x07\x82"), "both sizes, then the field")
    assert(z.encode([field(":method", "GET")]) == "\x82", "and not again")
}
