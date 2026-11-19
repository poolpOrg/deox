// URLs: parsing into parts, assembling, percent-encoding and query
// strings, after RFC 3986.
//
//   let u = url.parse("https://example.com/a%20b?q=1")?
//   u.host                         // "example.com"
//   u.query_get("q")               // Some("1")
//   url.query_escape("a b&c")      // "a+b%26c"
import "strings"

/// Why a string is not a URL, or not escaped text.
pub enum Error {
    /// The string to parse is empty.
    Empty
    /// What stands before the first colon is not a scheme; scheme is the
    /// text up to and including the offending character, "" when the colon
    /// comes first.
    BadScheme(scheme: string)
    /// The port is not a number from 0 to 65535, or an IPv6 host is not
    /// closed by a bracket.
    BadPort(port: string)
    /// The host holds a colon outside brackets, as an IPv6 address
    /// written bare does, the brackets hold something that is not an
    /// IPv6 address, or the host holds a space or a control character.
    BadHost(host: string)
    /// A `%` at byte offset at is not followed by two hex digits.
    BadEscape(at: size)
}

/// The error as one line starting with "url: ".
pub fn (e: Error) message() -> string {
    return match e {
        Empty             => "url: empty"
        BadScheme(scheme) => f"url: bad scheme {scheme}"
        BadPort(port)     => f"url: bad port {port}"
        BadHost(host)     => f"url: bad host {host}"
        BadEscape(at)     => f"url: bad escape at offset {at}"
    }
}

/// The parts of a URL. path and user are decoded; query and fragment
/// are kept as written, since their escapes mean something to whoever
/// reads them. port is 0 when the URL names none.
pub struct Url {
    /// The scheme in lower case, without the colon; "" for a relative
    /// reference.
    pub scheme: string
    /// What stands before the `@`, decoded: "name" or "name:password".
    pub user: string
    /// The host in lower case; an IPv6 address keeps its brackets and its
    /// case, "[::1]", so that host and port join with a colon.
    pub host: string
    /// The port, or 0 when the URL names none: effective_port() fills in
    /// the scheme's.
    pub port: int
    /// The path, decoded, with its leading slash when it has one.
    pub path: string
    /// What follows the `?`, without it, still escaped.
    pub query: string
    /// What follows the `#`, without it, still escaped.
    pub fragment: string
}

fn is_scheme_rune(r: rune, first: bool) -> bool {
    if strings.is_alpha(r) { return true }
    if first { return false }
    return strings.is_digit(r) || r == '+' || r == '-' || r == '.'
}

/// Parses an absolute URL or a relative reference: a scheme is
/// optional, so are the authority and every part after it.
pub fn parse(s: string) -> Result[Url, Error] {
    if s.len() == 0 { return Err(Error.Empty) }
    var rest = s.copy()
    var fragment = ""
    match strings.index(rest, "#") {
        Some(i) => { fragment = rest[i + 1..].copy(); rest = rest[..i].copy() }
        None    => { }
    }
    var query = ""
    match strings.index(rest, "?") {
        Some(i) => { query = rest[i + 1..].copy(); rest = rest[..i].copy() }
        None    => { }
    }
    var scheme = ""
    {
        var i: size = 0
        while i < rest.len() {
            let r = rune(rest[i])
            if r == ':' {
                if i == 0 { return Err(Error.BadScheme("")) }
                scheme = strings.to_lower(rest[..i])
                rest = rest[i + 1..].copy()
                break
            }
            if r == '/' { break }
            if !is_scheme_rune(r, i == 0) {
                if i == 0 { break }
                return Err(Error.BadScheme(rest[..i + 1].copy()))
            }
            i += 1
        }
    }
    var user = ""
    var host = ""
    var port = 0
    if strings.starts_with(rest, "//") {
        var authority = rest[2..].copy()
        rest = ""
        match strings.index(authority, "/") {
            Some(i) => { rest = authority[i..].copy(); authority = authority[..i].copy() }
            None    => { }
        }
        match strings.last_index(authority, "@") {
            Some(i) => { user = unescape(authority[..i])?; authority = authority[i + 1..].copy() }
            None    => { }
        }
        if strings.starts_with(authority, "[") {
            let close = strings.index(authority, "]") or return Err(Error.BadPort(authority))
            host = authority[..close + 1].copy()
            if !is_ipv6_literal(authority[1..close]) { return Err(Error.BadHost(host)) }
            let tail = authority[close + 1..]
            if tail.len() > 0 {
                if !strings.starts_with(tail, ":") { return Err(Error.BadPort(tail.copy())) }
                port = parse_port(tail[1..])?
            }
        } else {
            match strings.last_index(authority, ":") {
                Some(i) => { host = strings.to_lower(authority[..i]); port = parse_port(authority[i + 1..])? }
                None    => { host = strings.to_lower(authority) }
            }
            // An IPv6 address without brackets: no telling its port from
            // its last group.
            if strings.contains(host, ":") || strings.contains(host, "]") { return Err(Error.BadHost(host)) }
            // A host is what a client connects to and names in a header:
            // nothing in it may end a line or a word there.
            for i in 0..host.len() {
                if host[i] <= 0x20 || host[i] == 0x7f { return Err(Error.BadHost(host)) }
            }
        }
    }
    let path = unescape(rest)?
    return Ok(Url{ scheme: scheme, user: user, host: host, port: port, path: path, query: query, fragment: fragment })
}

// Whether s could stand between brackets: hex digits, colons (one at
// least) and the dots of an embedded IPv4 address, then perhaps a zone
// after a percent sign. Whether the groups add up is the resolver's
// business.
fn is_ipv6_literal(s: string) -> bool {
    var colons = 0
    for i in 0..s.len() {
        let b = s[i]
        if b == '%' { return colons > 0 && i + 1 < s.len() }
        if b == ':' {
            colons += 1
        } else if b != '.' && !(b >= '0' && b <= '9') && !(b >= 'a' && b <= 'f') && !(b >= 'A' && b <= 'F') {
            return false
        }
    }
    return colons > 0
}

fn parse_port(s: string) -> Result[int, Error] {
    if s.len() == 0 { return Ok(0) }
    for i in 0..s.len() {
        if !strings.is_digit(rune(s[i])) { return Err(Error.BadPort(s.copy())) }
    }
    let n = strings.parse_int(s) or return Err(Error.BadPort(s.copy()))
    if n > 65535 { return Err(Error.BadPort(s.copy())) }
    return Ok(n)
}

/// The URL written out again, with the path escaped, and in the query
/// and the fragment what could not stand in a URL: spaces, control
/// characters and bytes past ASCII.
pub fn (u: Url) to_string() -> string {
    var sb = strbuf()
    if u.scheme.len() > 0 {
        sb.push(u.scheme)
        sb.push(":")
    }
    if u.host.len() > 0 || u.user.len() > 0 || u.scheme == "file" {
        sb.push("//")
        if u.user.len() > 0 {
            sb.push(escape_user(u.user))
            sb.push("@")
        }
        sb.push(u.host)
        if u.port != 0 { sb.push(f":{u.port}") }
    }
    sb.push(escape_path(u.path))
    if u.query.len() > 0 {
        sb.push("?")
        sb.push(as_written(u.query))
    }
    if u.fragment.len() > 0 {
        sb.push("#")
        sb.push(as_written(u.fragment))
    }
    return sb.into_string()
}

// A query or a fragment for output: as it was written, its escapes
// untouched, except that a space, a control character or a byte past
// ASCII is percent-encoded, so that no URL written out can end the
// line or the word it is written into.
fn as_written(s: string) -> string {
    var clean = true
    for i in 0..s.len() {
        if s[i] <= 0x20 || s[i] >= 0x7f { clean = false; break }
    }
    if clean { return s.copy() }
    var sb = strbuf()
    for i in 0..s.len() {
        let b = s[i]
        if b <= 0x20 || b >= 0x7f {
            sb.push_byte(37)
            sb.push_byte(hexdigit(int(b) / 16))
            sb.push_byte(hexdigit(int(b) % 16))
        } else {
            sb.push_byte(b)
        }
    }
    return sb.into_string()
}

/// The port named, else the scheme's: 80 for http, 443 for https, 21
/// for ftp, 0 otherwise.
pub fn (u: Url) effective_port() -> int {
    if u.port != 0 { return u.port }
    return match u.scheme {
        "http"  => 80
        "https" => 443
        "ftp"   => 21
        _       => 0
    }
}

/// "host:port" for dialing, with the scheme's port when none is named;
/// an IPv6 host is in its brackets, "[::1]:80", as net.dial wants it.
pub fn (u: Url) host_port() -> string {
    return f"{u.host}:{u.effective_port()}"
}

/// The path and query as a request line carries them: "/" at least.
/// The path is escaped; the query is as it was written, but for
/// spaces, control characters and bytes past ASCII, which are escaped
/// too: the result is one word whatever the URL held.
pub fn (u: Url) request_uri() -> string {
    var out = if u.path.len() == 0 { "/" } else { escape_path(u.path) }
    if u.query.len() > 0 { out = out + "?" + as_written(u.query) }
    return out
}

/// The query's key=value pairs, decoded, in order; a key without = has
/// an empty value.
pub fn (u: Url) query_pairs() -> List[(string, string)] {
    return parse_query(u.query)
}

/// The first value of a query key, decoded.
pub fn (u: Url) query_get(key: string) -> Option[string] {
    for (k, v) in parse_query(u.query) {
        if k == key { return Some(v.copy()) }
    }
    return None
}

/// Decodes a query string into its pairs; malformed escapes are kept
/// as written.
pub fn parse_query(q: string) -> List[(string, string)] {
    var out = List[(string, string)]()
    if q.len() == 0 { return out }
    for part in strings.split(q, "&") {
        if part.len() == 0 { continue }
        let kv = strings.split_n(part, "=", 2)
        let k = (kv.get(0) or "").copy()
        let v = (kv.get(1) or "").copy()
        out.push((query_unescape(k) or k.copy(), query_unescape(v) or v.copy()))
    }
    return out
}

/// Pairs joined as a query string, with every key and value escaped.
pub fn encode_query(pairs: List[(string, string)]) -> string {
    var sb = strbuf()
    for (k, v) in pairs {
        if sb.len() > 0 { sb.push("&") }
        sb.push(query_escape(k))
        sb.push("=")
        sb.push(query_escape(v))
    }
    return sb.into_string()
}

/// A reference resolved against this URL, as a browser follows a link
/// or a client a redirect: absolute references replace it, others
/// replace from the authority, the path or the query down.
pub fn (u: Url) resolve(reference: string) -> Result[Url, Error] {
    var out = parse(reference)?
    if out.scheme.len() > 0 { return Ok(out) }
    out.scheme = u.scheme.copy()
    if out.host.len() > 0 { return Ok(out) }
    out.user = u.user.copy()
    out.host = u.host.copy()
    out.port = u.port
    if out.path.len() == 0 {
        out.path = u.path.copy()
        if out.query.len() == 0 { out.query = u.query.copy() }
        return Ok(out)
    }
    if !strings.starts_with(out.path, "/") {
        var base = u.path.copy()
        match strings.last_index(base, "/") {
            Some(i) => { base = base[..i + 1].copy() }
            None    => { base = "/" }
        }
        out.path = base + out.path
    }
    out.path = remove_dot_segments(out.path)
    return Ok(out)
}

fn remove_dot_segments(p: string) -> string {
    var parts = List[string]()
    let segs = strings.split(p, "/")
    for i in 0..segs.len() {
        let seg = segs.get(i) or ""
        if seg == "." {
            if i == segs.len() - 1 { parts.push("") }
            continue
        }
        if seg == ".." {
            if parts.len() > 1 { discard parts.pop() }
            if i == segs.len() - 1 { parts.push("") }
            continue
        }
        parts.push(seg.copy())
    }
    return strings.join(parts, "/")
}

fn is_unreserved(r: rune) -> bool {
    return strings.is_alnum(r) || r == '-' || r == '_' || r == '.' || r == '~'
}

fn hexdigit(v: int) -> u8 {
    if v < 10 { return u8(48 + v) }
    return u8(55 + v)
}

fn hexval(r: rune) -> Option[int] {
    if r >= '0' && r <= '9' { return Some(int(r) - 48) }
    if r >= 'a' && r <= 'f' { return Some(int(r) - 87) }
    if r >= 'A' && r <= 'F' { return Some(int(r) - 55) }
    return None
}

fn escape_with(s: string, keep: string, plus: bool) -> string {
    var sb = strbuf()
    for i in 0..s.len() {
        let b = s[i]
        let r = rune(b)
        if b < 0x80 && (is_unreserved(r) || strings.contains(keep, s[i..i + 1])) {
            sb.push_byte(b)
        } else if plus && r == ' ' {
            sb.push_byte(43)
        } else {
            sb.push_byte(37)
            sb.push_byte(hexdigit(int(b) / 16))
            sb.push_byte(hexdigit(int(b) % 16))
        }
    }
    return sb.into_string()
}

/// Percent-encodes everything but the unreserved characters.
pub fn escape(s: string) -> string {
    return escape_with(s, "", false)
}

/// Percent-encodes a path, keeping / and the characters a path segment
/// may hold.
pub fn escape_path(s: string) -> string {
    return escape_with(s, "/!$&'()*+,;=:@", false)
}

fn escape_user(s: string) -> string {
    return escape_with(s, "!$&'()*+,;=:", false)
}

/// Percent-encodes a query key or value, with + for a space.
pub fn query_escape(s: string) -> string {
    return escape_with(s, "", true)
}

fn unescape_with(s: string, plus: bool) -> Result[string, Error] {
    if !strings.contains(s, "%") && !(plus && strings.contains(s, "+")) { return Ok(s.copy()) }
    var sb = strbuf()
    var i: size = 0
    while i < s.len() {
        let b = s[i]
        if b == 37 {
            if i + 2 >= s.len() { return Err(Error.BadEscape(i)) }
            let hi = hexval(rune(s[i + 1])) or return Err(Error.BadEscape(i))
            let lo = hexval(rune(s[i + 2])) or return Err(Error.BadEscape(i))
            sb.push_byte(u8(hi * 16 + lo))
            i += 3
            continue
        }
        if plus && b == 43 { sb.push_byte(32) } else { sb.push_byte(b) }
        i += 1
    }
    return Ok(sb.into_string())
}

/// Decodes %XX escapes.
pub fn unescape(s: string) -> Result[string, Error] {
    return unescape_with(s, false)
}

/// Decodes a query key or value: %XX escapes and + as a space.
pub fn query_unescape(s: string) -> Result[string, Error] {
    return unescape_with(s, true)
}
