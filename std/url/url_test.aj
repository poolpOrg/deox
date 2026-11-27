import "strings"

@test fn parses_the_parts() -> Result[(), Error] {
    let u = parse("HTTP://user:p%40ss@Example.com:8080/a%20b/c?x=1&y=two#frag")?
    assert(u.scheme == "http" && u.host == "example.com" && u.port == 8080, f"authority {u.scheme} {u.host} {u.port}")
    assert(u.user == "user:p@ss", "userinfo decoded")
    assert(u.path == "/a b/c" && u.query == "x=1&y=two" && u.fragment == "frag", f"path {u.path} query {u.query}")
    assert(u.to_string() == "http://user:p%40ss@example.com:8080/a%20b/c?x=1&y=two#frag", u.to_string())
    assert(u.request_uri() == "/a%20b/c?x=1&y=two", u.request_uri())
    let bare = parse("https://example.com")?
    assert(bare.path == "" && bare.request_uri() == "/" && bare.host_port() == "example.com:443", "defaults")
    let v6 = parse("http://[::1]:8000/x")?
    assert(v6.host == "[::1]" && v6.port == 8000, f"ipv6 {v6.host} {v6.port}")
    assert(v6.host_port() == "[::1]:8000" && v6.to_string() == "http://[::1]:8000/x", f"ipv6 written back: {v6.to_string()}")
    let v6bare = parse("https://user@[2001:DB8::7]/")?
    assert(v6bare.host == "[2001:DB8::7]" && v6bare.port == 0 && v6bare.host_port() == "[2001:DB8::7]:443", "ipv6 without a port")
    assert(parse("http://[::ffff:192.0.2.1]:80/")?.host == "[::ffff:192.0.2.1]" && parse("http://[fe80::1%25eth0]/")?.host == "[fe80::1%25eth0]", "an embedded IPv4 address, a zone")
    assert(parse("http://a/")?.resolve("//[::1]:81/y")?.host_port() == "[::1]:81", "a reference to an IPv6 host")
    let mail = parse("mailto:someone@example.com")?
    assert(mail.scheme == "mailto" && mail.path == "someone@example.com" && mail.host == "", "no authority")
    let rel = parse("/just/a/path?q")?
    assert(rel.scheme == "" && rel.path == "/just/a/path" && rel.query == "q", "a relative reference")
    return Ok(())
}

@test fn rejects_what_it_cannot_read() {
    match parse("") {
        Ok(_)  => panic("accepted empty")
        Err(e) => assert(e.message() == "url: empty", e.message())
    }
    match parse("http://host:abc/") {
        Ok(_)  => panic("accepted a port")
        Err(e) => assert(e.message() == "url: bad port abc", e.message())
    }
    match parse("http://::1:8080/") {
        Ok(u)  => panic(f"took a bare IPv6 address as host {u.host} port {u.port}")
        Err(e) => assert(e.message() == "url: bad host ::1", e.message())
    }
    match parse("http://::1/") {
        Ok(_)  => panic("took a bare IPv6 address")
        Err(e) => assert(e.message() == "url: bad host :", e.message())
    }
    match parse("http://[host]:80/") {
        Ok(_)  => panic("took a name in brackets")
        Err(e) => assert(e.message() == "url: bad host [host]", e.message())
    }
    match parse("http://[127.0.0.1]/") {
        Ok(_)  => panic("took IPv4 in brackets")
        Err(e) => assert(e.message() == "url: bad host [127.0.0.1]", e.message())
    }
    match parse("http://[]/") {
        Ok(_)  => panic("took empty brackets")
        Err(e) => assert(e.message() == "url: bad host []", e.message())
    }
    match parse("http://[::1/") {
        Ok(_)  => panic("took an open bracket")
        Err(e) => assert(e.message() == "url: bad port [::1", e.message())
    }
    match parse("http://[::1]80/") {
        Ok(_)  => panic("took a port without its colon")
        Err(e) => assert(e.message() == "url: bad port 80", e.message())
    }
    match parse("http://host/%zz") {
        Ok(_)  => panic("accepted an escape")
        Err(e) => assert(e.message() == "url: bad escape at offset 1", e.message())
    }
    match parse("1http://host/") {
        Ok(u)  => assert(u.scheme == "" && u.path == "1http://host/", "a digit cannot start a scheme")
        Err(e) => panic(e.message())
    }
}

@test fn nothing_written_out_can_end_a_line() -> Result[(), Error] {
    // What a careless caller may put after the question mark.
    let u = parse("http://example.com/a b?q=1 HTTP/1.1\r\nX-Injected: yes\r\n\r\n#frag ment\x7f")?
    assert(u.request_uri() == "/a%20b?q=1%20HTTP/1.1%0D%0AX-Injected:%20yes%0D%0A%0D%0A", u.request_uri())
    assert(u.to_string() == "http://example.com/a%20b?q=1%20HTTP/1.1%0D%0AX-Injected:%20yes%0D%0A%0D%0A#frag%20ment%7F", u.to_string())
    assert(parse("/s?k=caf\xc3\xa9&x=%41+b")?.request_uri() == "/s?k=caf%C3%A9&x=%41+b", "bytes past ASCII are escaped, escapes are left alone")
    assert(parse("/p\r\nX: y")?.request_uri() == "/p%0D%0AX:%20y", "and the path always was")
    match parse("http://exa mple.com/") {
        Ok(_)  => panic("took a space in a host")
        Err(e) => assert(e.message() == "url: bad host exa mple.com", e.message())
    }
    match parse("http://example.com\r\nHost: other/") {
        Ok(_)  => panic("took a line break in a host")
        Err(e) => assert(e.message() == "url: bad port  other", e.message())
    }
    match parse("http://example.com\r\nX/") {
        Ok(_)  => panic("took a line break in a host")
        Err(e) => assert(strings.starts_with(e.message(), "url: bad host example.com"), e.message())
    }
    match parse("http://a\x00b/") {
        Ok(_)  => panic("took a NUL in a host")
        Err(_) => { }
    }
    return Ok(())
}

@test fn escapes_and_queries() -> Result[(), Error] {
    assert(escape("a b/c?d") == "a%20b%2Fc%3Fd", escape("a b/c?d"))
    assert(escape_path("/a b/c:d") == "/a%20b/c:d", escape_path("/a b/c:d"))
    assert(query_escape("a b&c=d") == "a+b%26c%3Dd", query_escape("a b&c=d"))
    assert(unescape("a%20b%2F")? == "a b/", "unescape")
    assert(query_unescape("a+b%26")? == "a b&", "query_unescape")
    assert(unescape("caf%C3%A9")? == "café", "utf-8 survives")
    let u = parse("/s?q=a+b&n=1&empty&q=second")?
    let pairs = u.query_pairs()
    assert(pairs.len() == 4, f"{pairs.len()} pairs")
    let (k0, v0) = pairs.get(0) or ("", "")
    assert(k0 == "q" && v0 == "a b", f"first pair {k0}={v0}")
    let (k2, v2) = pairs.get(2) or ("", "")
    assert(k2 == "empty" && v2 == "", "a key without a value")
    assert((u.query_get("n") or "?") == "1" && (u.query_get("q") or "?") == "a b" && (u.query_get("zz") or "?") == "?", "query_get")
    mut out = List[(string, string)]()
    out.push(("k 1", "v&2"))
    out.push(("x", ""))
    assert(encode_query(out) == "k+1=v%262&x=", encode_query(out))
    return Ok(())
}

@test fn resolves_references() -> Result[(), Error] {
    let base = parse("http://a/b/c/d;p?q")?
    assert(base.resolve("g")?.to_string() == "http://a/b/c/g", base.resolve("g")?.to_string())
    assert(base.resolve("./g")?.to_string() == "http://a/b/c/g", "dot segment")
    assert(base.resolve("g/")?.to_string() == "http://a/b/c/g/", "trailing slash")
    assert(base.resolve("/g")?.to_string() == "http://a/g", "absolute path")
    assert(base.resolve("//g")?.to_string() == "http://g", "network path")
    assert(base.resolve("?y")?.to_string() == "http://a/b/c/d;p?y", "query only")
    assert(base.resolve("#s")?.to_string() == "http://a/b/c/d;p?q#s", "fragment only")
    assert(base.resolve("../g")?.to_string() == "http://a/b/g", "up one")
    assert(base.resolve("../../g")?.to_string() == "http://a/g", "up two")
    assert(base.resolve("../../../g")?.to_string() == "http://a/g", "cannot climb past the root")
    assert(base.resolve("g/../h")?.to_string() == "http://a/b/c/h", "up inside")
    assert(base.resolve("https://other/x?y")?.to_string() == "https://other/x?y", "absolute")
    return Ok(())
}
