// The examples of RFC 7541 Appendix C, written out by a script from
// the RFC's source: for each, the bytes on the wire, the header list
// they decode to, and the dynamic table afterwards.

// One step of an example: the wire, the headers, and the table after
// it as name, value and the size the RFC gives the entry.
fn step(d: inout Decoder, name: string, wire: string, want: List[(string, string)], table: List[(string, string, size)], total: size) {
    let got = match d.decode(wire, 1 << 20) {
        Ok(fields) => fields
        Err(e)     => panic(name + ": " + e)
    }
    assert(got.len() == want.len(), f"{name}: {got.len()} fields, want {want.len()}")
    for i in 0..want.len() {
        let (n, v) = want.get(i) or panic("index")
        let g = got.get(i) or panic("index")
        assert(g.name == n && g.value == v, f"{name}: field {i} is {g.name}: {g.value}, want {n}: {v}")
    }
    assert(d.table.entries.len() == table.len() && d.table.size == total, f"{name}: the table holds {d.table.entries.len()} entries in {d.table.size} bytes, want {table.len()} in {total}")
    for i in 0..table.len() {
        let (n, v, s) = table.get(i) or panic("index")
        let e = d.table.get(i) or panic("index")
        assert(e.name == n && e.value == v && e.name.len() + e.value.len() + 32 == s, f"{name}: table entry {i + 1} is {e.name}: {e.value}")
    }
}

fn list_of[N: size](pairs: [N](string, string)) -> List[(string, string)] {
    var out = List[(string, string)]()
    for (a, b) in pairs { out.push((a.copy(), b.copy())) }
    return out
}

fn table_of[N: size](entries: [N](string, string, int)) -> List[(string, string, size)] {
    var out = List[(string, string, size)]()
    for (a, b, s) in entries { out.push((a.copy(), b.copy(), size(s))) }
    return out
}

// C.2 Header Field Representation Examples
@test fn rfc7541_header_field_representation_examples() {
    {
        var d = decoder(4096)
        step(&d, "C.2.1 Literal Header Field with Indexing", "\x40\x0a\x63\x75\x73\x74\x6f\x6d\x2d\x6b\x65\x79\x0d\x63\x75\x73\x74\x6f\x6d\x2d\x68\x65\x61\x64\x65\x72", list_of([
            ("custom-key", "custom-header"),
        ]), table_of([
            ("custom-key", "custom-header", 55),
        ]), 55)
    }
    {
        var d = decoder(4096)
        step(&d, "C.2.2 Literal Header Field without Indexing", "\x04\x0c\x2f\x73\x61\x6d\x70\x6c\x65\x2f\x70\x61\x74\x68", list_of([
            (":path", "/sample/path"),
        ]), List[(string, string, size)](), 0)
    }
    {
        var d = decoder(4096)
        step(&d, "C.2.3 Literal Header Field Never Indexed", "\x10\x08\x70\x61\x73\x73\x77\x6f\x72\x64\x06\x73\x65\x63\x72\x65\x74", list_of([
            ("password", "secret"),
        ]), List[(string, string, size)](), 0)
    }
    {
        var d = decoder(4096)
        step(&d, "C.2.4 Indexed Header Field", "\x82", list_of([(":method", "GET")]), List[(string, string, size)](), 0)
    }
}

// C.3 Request Examples without Huffman Coding
@test fn rfc7541_request_examples_without_huffman_coding() {
    var d = decoder(4096)
    var e = encoder(4096)
    e.huffman = false
    step(&d, "C.3.1 First Request", "\x82\x86\x84\x41\x0f\x77\x77\x77\x2e\x65\x78\x61\x6d\x70\x6c\x65\x2e\x63\x6f\x6d", list_of([
        (":method", "GET"),
        (":scheme", "http"),
        (":path", "/"),
        (":authority", "www.example.com"),
    ]), table_of([(":authority", "www.example.com", 57)]), 57)
    assert(e.encode(fields_of(list_of([
        (":method", "GET"),
        (":scheme", "http"),
        (":path", "/"),
        (":authority", "www.example.com"),
    ]))) == "\x82\x86\x84\x41\x0f\x77\x77\x77\x2e\x65\x78\x61\x6d\x70\x6c\x65\x2e\x63\x6f\x6d", "C.3.1 First Request: the encoder writes the RFC's bytes")
    step(&d, "C.3.2 Second Request", "\x82\x86\x84\xbe\x58\x08\x6e\x6f\x2d\x63\x61\x63\x68\x65", list_of([
        (":method", "GET"),
        (":scheme", "http"),
        (":path", "/"),
        (":authority", "www.example.com"),
        ("cache-control", "no-cache"),
    ]), table_of([("cache-control", "no-cache", 53), (":authority", "www.example.com", 57)]), 110)
    assert(e.encode(fields_of(list_of([
        (":method", "GET"),
        (":scheme", "http"),
        (":path", "/"),
        (":authority", "www.example.com"),
        ("cache-control", "no-cache"),
    ]))) == "\x82\x86\x84\xbe\x58\x08\x6e\x6f\x2d\x63\x61\x63\x68\x65", "C.3.2 Second Request: the encoder writes the RFC's bytes")
    step(&d, "C.3.3 Third Request", "\x82\x87\x85\xbf\x40\x0a\x63\x75\x73\x74\x6f\x6d\x2d\x6b\x65\x79\x0c\x63\x75\x73\x74\x6f\x6d\x2d\x76\x61\x6c\x75\x65", list_of([
        (":method", "GET"),
        (":scheme", "https"),
        (":path", "/index.html"),
        (":authority", "www.example.com"),
        ("custom-key", "custom-value"),
    ]), table_of([
        ("custom-key", "custom-value", 54),
        ("cache-control", "no-cache", 53),
        (":authority", "www.example.com", 57),
    ]), 164)
    assert(e.encode(fields_of(list_of([
        (":method", "GET"),
        (":scheme", "https"),
        (":path", "/index.html"),
        (":authority", "www.example.com"),
        ("custom-key", "custom-value"),
    ]))) == "\x82\x87\x85\xbf\x40\x0a\x63\x75\x73\x74\x6f\x6d\x2d\x6b\x65\x79\x0c\x63\x75\x73\x74\x6f\x6d\x2d\x76\x61\x6c\x75\x65", "C.3.3 Third Request: the encoder writes the RFC's bytes")
}

// C.4 Request Examples with Huffman Coding
@test fn rfc7541_request_examples_with_huffman_coding() {
    var d = decoder(4096)
    var e = encoder(4096)
    e.huffman = true
    step(&d, "C.4.1 First Request", "\x82\x86\x84\x41\x8c\xf1\xe3\xc2\xe5\xf2\x3a\x6b\xa0\xab\x90\xf4\xff", list_of([
        (":method", "GET"),
        (":scheme", "http"),
        (":path", "/"),
        (":authority", "www.example.com"),
    ]), table_of([(":authority", "www.example.com", 57)]), 57)
    assert(e.encode(fields_of(list_of([
        (":method", "GET"),
        (":scheme", "http"),
        (":path", "/"),
        (":authority", "www.example.com"),
    ]))) == "\x82\x86\x84\x41\x8c\xf1\xe3\xc2\xe5\xf2\x3a\x6b\xa0\xab\x90\xf4\xff", "C.4.1 First Request: the encoder writes the RFC's bytes")
    step(&d, "C.4.2 Second Request", "\x82\x86\x84\xbe\x58\x86\xa8\xeb\x10\x64\x9c\xbf", list_of([
        (":method", "GET"),
        (":scheme", "http"),
        (":path", "/"),
        (":authority", "www.example.com"),
        ("cache-control", "no-cache"),
    ]), table_of([("cache-control", "no-cache", 53), (":authority", "www.example.com", 57)]), 110)
    assert(e.encode(fields_of(list_of([
        (":method", "GET"),
        (":scheme", "http"),
        (":path", "/"),
        (":authority", "www.example.com"),
        ("cache-control", "no-cache"),
    ]))) == "\x82\x86\x84\xbe\x58\x86\xa8\xeb\x10\x64\x9c\xbf", "C.4.2 Second Request: the encoder writes the RFC's bytes")
    step(&d, "C.4.3 Third Request", "\x82\x87\x85\xbf\x40\x88\x25\xa8\x49\xe9\x5b\xa9\x7d\x7f\x89\x25\xa8\x49\xe9\x5b\xb8\xe8\xb4\xbf", list_of([
        (":method", "GET"),
        (":scheme", "https"),
        (":path", "/index.html"),
        (":authority", "www.example.com"),
        ("custom-key", "custom-value"),
    ]), table_of([
        ("custom-key", "custom-value", 54),
        ("cache-control", "no-cache", 53),
        (":authority", "www.example.com", 57),
    ]), 164)
    assert(e.encode(fields_of(list_of([
        (":method", "GET"),
        (":scheme", "https"),
        (":path", "/index.html"),
        (":authority", "www.example.com"),
        ("custom-key", "custom-value"),
    ]))) == "\x82\x87\x85\xbf\x40\x88\x25\xa8\x49\xe9\x5b\xa9\x7d\x7f\x89\x25\xa8\x49\xe9\x5b\xb8\xe8\xb4\xbf", "C.4.3 Third Request: the encoder writes the RFC's bytes")
}

// C.5 Response Examples without Huffman Coding
@test fn rfc7541_response_examples_without_huffman_coding() {
    var d = decoder(256)
    var e = encoder(256)
    e.huffman = false
    step(&d, "C.5.1 First Response", "\x48\x03\x33\x30\x32\x58\x07\x70\x72\x69\x76\x61\x74\x65\x61\x1d\x4d\x6f\x6e\x2c\x20\x32\x31\x20\x4f\x63\x74\x20\x32\x30\x31\x33\x20\x32\x30\x3a\x31\x33\x3a\x32\x31\x20\x47\x4d\x54\x6e\x17\x68\x74\x74\x70\x73\x3a\x2f\x2f\x77\x77\x77\x2e\x65\x78\x61\x6d\x70\x6c\x65\x2e\x63\x6f\x6d", list_of([
        (":status", "302"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT"),
        ("location", "https://www.example.com"),
    ]), table_of([
        ("location", "https://www.example.com", 63),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT", 65),
        ("cache-control", "private", 52),
        (":status", "302", 42),
    ]), 222)
    assert(e.encode(fields_of(list_of([
        (":status", "302"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT"),
        ("location", "https://www.example.com"),
    ]))) == "\x48\x03\x33\x30\x32\x58\x07\x70\x72\x69\x76\x61\x74\x65\x61\x1d\x4d\x6f\x6e\x2c\x20\x32\x31\x20\x4f\x63\x74\x20\x32\x30\x31\x33\x20\x32\x30\x3a\x31\x33\x3a\x32\x31\x20\x47\x4d\x54\x6e\x17\x68\x74\x74\x70\x73\x3a\x2f\x2f\x77\x77\x77\x2e\x65\x78\x61\x6d\x70\x6c\x65\x2e\x63\x6f\x6d", "C.5.1 First Response: the encoder writes the RFC's bytes")
    step(&d, "C.5.2 Second Response", "\x48\x03\x33\x30\x37\xc1\xc0\xbf", list_of([
        (":status", "307"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT"),
        ("location", "https://www.example.com"),
    ]), table_of([
        (":status", "307", 42),
        ("location", "https://www.example.com", 63),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT", 65),
        ("cache-control", "private", 52),
    ]), 222)
    assert(e.encode(fields_of(list_of([
        (":status", "307"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT"),
        ("location", "https://www.example.com"),
    ]))) == "\x48\x03\x33\x30\x37\xc1\xc0\xbf", "C.5.2 Second Response: the encoder writes the RFC's bytes")
    step(&d, "C.5.3 Third Response", "\x88\xc1\x61\x1d\x4d\x6f\x6e\x2c\x20\x32\x31\x20\x4f\x63\x74\x20\x32\x30\x31\x33\x20\x32\x30\x3a\x31\x33\x3a\x32\x32\x20\x47\x4d\x54\xc0\x5a\x04\x67\x7a\x69\x70\x77\x38\x66\x6f\x6f\x3d\x41\x53\x44\x4a\x4b\x48\x51\x4b\x42\x5a\x58\x4f\x51\x57\x45\x4f\x50\x49\x55\x41\x58\x51\x57\x45\x4f\x49\x55\x3b\x20\x6d\x61\x78\x2d\x61\x67\x65\x3d\x33\x36\x30\x30\x3b\x20\x76\x65\x72\x73\x69\x6f\x6e\x3d\x31", list_of([
        (":status", "200"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:22 GMT"),
        ("location", "https://www.example.com"),
        ("content-encoding", "gzip"),
        ("set-cookie", "foo=ASDJKHQKBZXOQWEOPIUAXQWEOIU; max-age=3600; version=1"),
    ]), table_of([
        ("set-cookie", "foo=ASDJKHQKBZXOQWEOPIUAXQWEOIU; max-age=3600; version=1", 98),
        ("content-encoding", "gzip", 52),
        ("date", "Mon, 21 Oct 2013 20:13:22 GMT", 65),
    ]), 215)
    assert(e.encode(fields_of(list_of([
        (":status", "200"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:22 GMT"),
        ("location", "https://www.example.com"),
        ("content-encoding", "gzip"),
        ("set-cookie", "foo=ASDJKHQKBZXOQWEOPIUAXQWEOIU; max-age=3600; version=1"),
    ]))) == "\x88\xc1\x61\x1d\x4d\x6f\x6e\x2c\x20\x32\x31\x20\x4f\x63\x74\x20\x32\x30\x31\x33\x20\x32\x30\x3a\x31\x33\x3a\x32\x32\x20\x47\x4d\x54\xc0\x5a\x04\x67\x7a\x69\x70\x77\x38\x66\x6f\x6f\x3d\x41\x53\x44\x4a\x4b\x48\x51\x4b\x42\x5a\x58\x4f\x51\x57\x45\x4f\x50\x49\x55\x41\x58\x51\x57\x45\x4f\x49\x55\x3b\x20\x6d\x61\x78\x2d\x61\x67\x65\x3d\x33\x36\x30\x30\x3b\x20\x76\x65\x72\x73\x69\x6f\x6e\x3d\x31", "C.5.3 Third Response: the encoder writes the RFC's bytes")
}

// C.6 Response Examples with Huffman Coding
@test fn rfc7541_response_examples_with_huffman_coding() {
    var d = decoder(256)
    var e = encoder(256)
    e.huffman = true
    step(&d, "C.6.1 First Response", "\x48\x82\x64\x02\x58\x85\xae\xc3\x77\x1a\x4b\x61\x96\xd0\x7a\xbe\x94\x10\x54\xd4\x44\xa8\x20\x05\x95\x04\x0b\x81\x66\xe0\x82\xa6\x2d\x1b\xff\x6e\x91\x9d\x29\xad\x17\x18\x63\xc7\x8f\x0b\x97\xc8\xe9\xae\x82\xae\x43\xd3", list_of([
        (":status", "302"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT"),
        ("location", "https://www.example.com"),
    ]), table_of([
        ("location", "https://www.example.com", 63),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT", 65),
        ("cache-control", "private", 52),
        (":status", "302", 42),
    ]), 222)
    assert(e.encode(fields_of(list_of([
        (":status", "302"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT"),
        ("location", "https://www.example.com"),
    ]))) == "\x48\x82\x64\x02\x58\x85\xae\xc3\x77\x1a\x4b\x61\x96\xd0\x7a\xbe\x94\x10\x54\xd4\x44\xa8\x20\x05\x95\x04\x0b\x81\x66\xe0\x82\xa6\x2d\x1b\xff\x6e\x91\x9d\x29\xad\x17\x18\x63\xc7\x8f\x0b\x97\xc8\xe9\xae\x82\xae\x43\xd3", "C.6.1 First Response: the encoder writes the RFC's bytes")
    step(&d, "C.6.2 Second Response", "\x48\x83\x64\x0e\xff\xc1\xc0\xbf", list_of([
        (":status", "307"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT"),
        ("location", "https://www.example.com"),
    ]), table_of([
        (":status", "307", 42),
        ("location", "https://www.example.com", 63),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT", 65),
        ("cache-control", "private", 52),
    ]), 222)
    assert(e.encode(fields_of(list_of([
        (":status", "307"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:21 GMT"),
        ("location", "https://www.example.com"),
    ]))) == "\x48\x83\x64\x0e\xff\xc1\xc0\xbf", "C.6.2 Second Response: the encoder writes the RFC's bytes")
    step(&d, "C.6.3 Third Response", "\x88\xc1\x61\x96\xd0\x7a\xbe\x94\x10\x54\xd4\x44\xa8\x20\x05\x95\x04\x0b\x81\x66\xe0\x84\xa6\x2d\x1b\xff\xc0\x5a\x83\x9b\xd9\xab\x77\xad\x94\xe7\x82\x1d\xd7\xf2\xe6\xc7\xb3\x35\xdf\xdf\xcd\x5b\x39\x60\xd5\xaf\x27\x08\x7f\x36\x72\xc1\xab\x27\x0f\xb5\x29\x1f\x95\x87\x31\x60\x65\xc0\x03\xed\x4e\xe5\xb1\x06\x3d\x50\x07", list_of([
        (":status", "200"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:22 GMT"),
        ("location", "https://www.example.com"),
        ("content-encoding", "gzip"),
        ("set-cookie", "foo=ASDJKHQKBZXOQWEOPIUAXQWEOIU; max-age=3600; version=1"),
    ]), table_of([
        ("set-cookie", "foo=ASDJKHQKBZXOQWEOPIUAXQWEOIU; max-age=3600; version=1", 98),
        ("content-encoding", "gzip", 52),
        ("date", "Mon, 21 Oct 2013 20:13:22 GMT", 65),
    ]), 215)
    assert(e.encode(fields_of(list_of([
        (":status", "200"),
        ("cache-control", "private"),
        ("date", "Mon, 21 Oct 2013 20:13:22 GMT"),
        ("location", "https://www.example.com"),
        ("content-encoding", "gzip"),
        ("set-cookie", "foo=ASDJKHQKBZXOQWEOPIUAXQWEOIU; max-age=3600; version=1"),
    ]))) == "\x88\xc1\x61\x96\xd0\x7a\xbe\x94\x10\x54\xd4\x44\xa8\x20\x05\x95\x04\x0b\x81\x66\xe0\x84\xa6\x2d\x1b\xff\xc0\x5a\x83\x9b\xd9\xab\x77\xad\x94\xe7\x82\x1d\xd7\xf2\xe6\xc7\xb3\x35\xdf\xdf\xcd\x5b\x39\x60\xd5\xaf\x27\x08\x7f\x36\x72\xc1\xab\x27\x0f\xb5\x29\x1f\x95\x87\x31\x60\x65\xc0\x03\xed\x4e\xe5\xb1\x06\x3d\x50\x07", "C.6.3 Third Response: the encoder writes the RFC's bytes")
}

fn fields_of(pairs: List[(string, string)]) -> List[Field] {
    var out = List[Field]()
    for (n, v) in pairs { out.push(Field{ name: n.copy(), value: v.copy(), sensitive: false }) }
    return out
}
