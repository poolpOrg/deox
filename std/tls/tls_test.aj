// Every test here is offline: a throwaway authority and its
// certificates are made with the `openssl` command in a temporary
// directory, and the peers are this package against itself or against
// `openssl s_server` and `openssl s_client` on the loopback. Without
// the command a test says so and passes.
import "context"
import "io"
import "net"
import "os"
import "process"
import "strings"
import "time"

// ---------------------------------------------------------------------------
// A throwaway PKI

// The configuration the certificates are made under, one line an entry.
fn openssl_cnf() -> string {
    let lines = [
        "[req]",
        "distinguished_name = dn",
        "prompt = no",
        "[dn]",
        "CN = unused",
        "[ca_ext]",
        "basicConstraints = critical,CA:TRUE",
        "keyUsage = critical,keyCertSign,cRLSign",
        "subjectKeyIdentifier = hash",
        "[server_ext]",
        "basicConstraints = CA:FALSE",
        "subjectAltName = DNS:localhost,IP:127.0.0.1,IP:::1",
        "[other_ext]",
        "basicConstraints = CA:FALSE",
        "subjectAltName = DNS:other.example",
        "[client_ext]",
        "basicConstraints = CA:FALSE",
        "extendedKeyUsage = clientAuth",
        "[ca]",
        "default_ca = testca",
        "[testca]",
        "database = index.txt",
        "new_certs_dir = .",
        "serial = serial",
        "default_md = sha256",
        "policy = anything",
        "unique_subject = no",
        "[anything]",
        "commonName = supplied",
        "organizationName = optional",
    ]
    var sb = strbuf()
    for line in lines {
        sb.push(line)
        sb.push("\n")
    }
    return sb.into_string()
}

fn openssl(dir: string, line: string) {
    var cmd = process.command("openssl", strings.split(line, " "))
    cmd.dir = dir.copy()
    match cmd.run() {
        Ok(out) => assert(out.status == 0, f"openssl {line}: {out.stderr}")
        Err(e)  => panic(f"openssl {line}: {e.message()}")
    }
}

// The directory of a fresh PKI, or None, with a line saying so, when
// there is no openssl command to make one. In it:
//
//   ca.pem                 the authority the tests trust
//   server.pem             localhost, 127.0.0.1 and ::1, signed by it
//   other.pem              CN localhost, but valid for other.example only
//   expired.pem            a server certificate that ended in 2020
//   client.pem             a client certificate signed by it
//   rogue.pem, unknown.pem another authority, and a server and client
//                          certificate signed by that one
//   self.pem               a self-signed server certificate
//
// each with its .key.
fn pki() -> Option[string] {
    match process.run("openssl", strings.split("version", " ")) {
        Ok(out) => {
            if out.status != 0 {
                print("skipped: the openssl command does not run")
                return None
            }
        }
        Err(_)  => {
            print("skipped: no openssl command to make certificates with")
            return None
        }
    }
    let dir = f"{os.temp_dir()}/aljuna-tls-test-{os.pid()}"
    discard os.remove_all(dir)
    os.mkdir_all(dir) or panic("creating " + dir)
    os.write_file(dir + "/cnf", openssl_cnf()) or panic("writing the openssl configuration")
    os.write_file(dir + "/index.txt", "") or panic("writing index.txt")
    os.write_file(dir + "/serial", "01\n") or panic("writing serial")
    let key = "-newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -config cnf"
    openssl(dir, f"req -x509 {key} -keyout ca.key -out ca.pem -days 2 -subj /O=AljunaTest/CN=TestCA -extensions ca_ext")
    openssl(dir, f"req -x509 {key} -keyout rogue.key -out rogue.pem -days 2 -subj /O=Rogue/CN=RogueCA -extensions ca_ext")
    openssl(dir, f"req -x509 {key} -keyout self.key -out self.pem -days 2 -subj /CN=localhost -extensions server_ext")
    for name in strings.split("server other expired unknown", " ") {
        openssl(dir, f"req -new {key} -keyout {name}.key -out {name}.csr -subj /O=AljunaTest/CN=localhost")
    }
    openssl(dir, f"req -new {key} -keyout client.key -out client.csr -subj /O=AljunaTest/CN=client")
    let sign = "x509 -req -days 2 -extfile cnf -CAcreateserial"
    openssl(dir, f"{sign} -in server.csr -CA ca.pem -CAkey ca.key -out server.pem -extensions server_ext")
    openssl(dir, f"{sign} -in other.csr -CA ca.pem -CAkey ca.key -out other.pem -extensions other_ext")
    openssl(dir, f"{sign} -in client.csr -CA ca.pem -CAkey ca.key -out client.pem -extensions client_ext")
    openssl(dir, f"{sign} -in unknown.csr -CA rogue.pem -CAkey rogue.key -out unknown.pem -extensions server_ext")
    // Only `openssl ca` takes explicit dates in every version.
    openssl(dir, "ca -config cnf -batch -notext -startdate 20200101000000Z -enddate 20200102000000Z -cert ca.pem -keyfile ca.key -in expired.csr -out expired.pem -extensions server_ext")
    return Some(dir)
}

fn server_cfg(dir: string, name: string) -> Config {
    return server_config(f"{dir}/{name}.pem", f"{dir}/{name}.key")
}

// A client that trusts the test authority and nothing else.
fn client_cfg(dir: string) -> Config {
    var c = config()
    c.roots_file = dir + "/ca.pem"
    return c
}

fn port_of(addr: string) -> string {
    return match strings.last_index(addr, ":") {
        Some(i) => addr[i + 1..].copy()
        None    => panic("no port in " + addr)
    }
}

// The variant of an error, with what it carries.
fn kind(e: Error) -> string {
    return match e {
        Io(err)             => f"io: {err.message()}"
        Closed              => "closed"
        Truncated           => "truncated"
        Certificate(reason) => f"certificate: {reason}"
        Protocol(detail)    => f"protocol: {detail}"
        Config(detail)      => f"config: {detail}"
    }
}

fn recv_exactly(c: inout Conn, n: size) -> Result[string, Error] {
    var sb = strbuf()
    while sb.len() < n {
        let chunk = c.recv(n - sb.len())?
        if chunk.len() == 0 { break }
        sb.push(chunk)
    }
    return Ok(sb.into_string())
}

fn recv_line(c: inout Conn) -> Result[string, Error] {
    var sb = strbuf()
    loop {
        let b = c.recv(1)?
        if b.len() == 0 || b == "\n" { break }
        sb.push(b)
    }
    return Ok(sb.into_string())
}

// ---------------------------------------------------------------------------
// This client against this server

fn echo_once(l: own Listener) -> Result[string, Error] {
    var c = l.accept()?
    c.handshake()?
    c.send("server speaks first\n")?
    let line = recv_line(&c)?
    c.send(strings.to_upper(line) + "\n")?
    let seen = match c.peer_certificate() {
        Some(_) => "a client certificate"
        None    => "no client certificate"
    }
    let rest = c.recv(10)?
    c.close()
    return Ok(f"{line}|{seen}|{rest.len()}")
}

fn report(r: Result[string, Error]) -> string {
    return match r {
        Ok(s)  => "ok: " + s
        Err(e) => "err: " + kind(e)
    }
}

fn run_echo(l: own Listener, out: own chan string) {
    out <- report(echo_once(l))
}

@test fn client_and_server_talk_both_ways() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    let served = chan string(1)
    spawn run_echo(l, served.copy())

    var cfg = client_cfg(dir)
    cfg.server_name = "localhost"
    var c = dial(addr, cfg)?
    assert(c.version() == "TLSv1.3", f"version {c.version()}")
    assert(strings.starts_with(c.cipher(), "TLS_"), f"cipher {c.cipher()}")
    assert(recv_line(&c)? == "server speaks first", "the server's line")
    c.send("hello from the client\n")?
    assert(recv_line(&c)? == "HELLO FROM THE CLIENT", "the echo")
    match c.alpn() { Some(p) => panic("ALPN without asking: " + p), None => { } }

    let cert = c.peer_certificate() or panic("the server has a certificate")
    assert(cert.subject == "CN=localhost,O=AljunaTest", cert.subject)
    assert(cert.issuer == "CN=TestCA,O=AljunaTest", cert.issuer)
    assert(cert.dns_names.len() == 1 && (cert.dns_names.get(0) or "") == "localhost", "the DNS names")
    assert(cert.ip_addresses.len() == 2 && (cert.ip_addresses.get(0) or "") == "127.0.0.1" && (cert.ip_addresses.get(1) or "") == "0:0:0:0:0:0:0:1", "the IP addresses")
    assert(cert.not_before.len() == 20 && cert.not_after.len() == 20 && cert.not_before < cert.not_after, f"{cert.not_before} to {cert.not_after}")
    assert(strings.starts_with(cert.not_before, "20") && strings.ends_with(cert.not_after, "Z"), cert.not_before)

    c.close()
    let verdict = <-served or "nothing"
    assert(verdict == "ok: hello from the client|no client certificate|0", verdict)
    discard os.remove_all(dir)
    return Ok(())
}

fn greet(l: own Listener, n: int) {
    for _ in 0..n {
        var c = l.accept() or return
        if let Ok(_) = c.send("hi") { c.close() }
    }
}

@test fn the_address_is_verified_when_no_name_is_given() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    spawn greet(l, 3)
    // dial takes the name from the address: 127.0.0.1 is in the
    // certificate as an IP address.
    var c = dial(addr, client_cfg(dir))?
    assert(c.recv(10)? == "hi", "greeting")
    assert(c.recv(10)? == "", "a clean end after close()")
    assert(c.recv(10)? == "", "and it stays the end")
    assert(c.recv(0)? == "" && c.read(0)? == "", "a read of nothing reads nothing")
    // Through io's interfaces.
    var again = dial(addr, client_cfg(dir))?
    assert(io.read_all(&again)? == "hi", "read_all ends at close_notify")
    match again.last_error() { Some(e) => panic(kind(e)), None => { } }
    // A name to verify is required.
    let tcp = net.dial(addr)?
    match client(tcp, client_cfg(dir), "") {
        Ok(_)  => panic("a client without a name to verify")
        Err(e) => assert(kind(e) == "config: no server name to verify the certificate against", kind(e))
    }
    discard os.remove_all(dir)
    return Ok(())
}

@test fn names_and_addresses_are_told_apart() {
    assert(host_of("example.com:443") == "example.com" && host_of("127.0.0.1:8443") == "127.0.0.1", "the host of host:port")
    assert(host_of("[::1]:443") == "::1" && host_of("[2001:db8::7]:8443") == "2001:db8::7", "an IPv6 host comes out of its brackets")
    assert(host_of("::1:443") == "" && host_of("example.com") == "", "what net.dial refuses has no host")
    assert(bare_name("[::1]") == "::1" && bare_name("::1") == "::1" && bare_name("example.com") == "example.com" && bare_name("[") == "[" && bare_name("") == "", "bare_name")
    assert(is_ip("::1") && is_ip("2001:db8::7") && is_ip("127.0.0.1"), "addresses")
    assert(!is_ip("example.com") && !is_ip("localhost") && !is_ip("1.example") && !is_ip(""), "names")
    var cfg = config()
    assert(dial_name("[::1]:443", cfg) == "::1" && dial_name("example.com:443", cfg) == "example.com", "dial verifies the address's host")
    cfg.server_name = "other.example"
    assert(dial_name("[::1]:443", cfg) == "other.example", "unless the Config names one")
}

// ---------------------------------------------------------------------------
// Verification failures

fn handshake_verdict(l: own Listener, out: own chan string) {
    var c = match l.accept() {
        Ok(c)  => c
        Err(e) => { out <- "accept: " + kind(e); return }
    }
    match c.handshake() {
        Ok(_)  => {
            // TLS 1.3 lets a client finish before it has judged the
            // server's answer; wait for its verdict.
            match c.recv(1) {
                Ok(_)  => out <- "ok"
                Err(e) => out <- kind(e)
            }
        }
        Err(e) => out <- kind(e)
    }
}

// What a client that trusts the test authority says of a server with
// the named certificate when it looks for server_name, and what the
// server says of the client.
fn refusal(dir: string, cert: string, cfg: Config, server_name: string) -> (string, string) {
    let l = listen("127.0.0.1:0", server_cfg(dir, cert)) or panic("listen")
    let addr = l.addr()
    let seen = chan string(1)
    spawn handshake_verdict(l, seen.copy())
    let tcp = net.dial(addr) or panic("dial")
    let verdict = match client(tcp, cfg, server_name) {
        Ok(c)  => {
            c.close()
            "ok"
        }
        Err(e) => kind(e)
    }
    return (verdict, <-seen or "nothing")
}

@test fn bad_certificates_are_refused() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let trusting = client_cfg(dir)

    let (good, good_server) = refusal(dir, "server", trusting, "localhost")
    assert(good == "ok" && good_server == "ok", f"the good certificate: {good} / {good_server}")
    let (by_ip, _) = refusal(dir, "server", trusting, "127.0.0.1")
    assert(by_ip == "ok", f"the good certificate by address: {by_ip}")

    let (unknown, unknown_server) = refusal(dir, "unknown", trusting, "localhost")
    assert(unknown == "certificate: unable to get local issuer certificate", f"an unknown authority: {unknown}")
    assert(strings.starts_with(unknown_server, "protocol: ") && strings.contains(unknown_server, "alert unknown ca"), f"the server is told: {unknown_server}")

    let (wrong_name, _) = refusal(dir, "server", trusting, "example.org")
    assert(wrong_name == "certificate: hostname mismatch", f"the wrong name: {wrong_name}")
    let (wrong_ip, _) = refusal(dir, "server", trusting, "127.0.0.2")
    assert(wrong_ip == "certificate: IP address mismatch", f"the wrong address: {wrong_ip}")
    // An IPv6 address is verified the same way, in the brackets a URL
    // keeps it in or out of them. The connection itself is IPv4 here:
    // what is under test is the name, not the route.
    let (v6, _) = refusal(dir, "server", trusting, "::1")
    assert(v6 == "ok", f"an IPv6 address: {v6}")
    let (v6_brackets, _) = refusal(dir, "server", trusting, "[::1]")
    assert(v6_brackets == "ok", f"an IPv6 address in brackets: {v6_brackets}")
    let (v6_long, _) = refusal(dir, "server", trusting, "[0:0:0:0:0:0:0:1]")
    assert(v6_long == "ok", f"the same address written out: {v6_long}")
    let (wrong_v6, _) = refusal(dir, "server", trusting, "[::2]")
    assert(wrong_v6 == "certificate: IP address mismatch", f"the wrong IPv6 address: {wrong_v6}")
    let (not_v6, _) = refusal(dir, "server", trusting, "[localhost]")
    assert(not_v6 == "certificate: hostname mismatch", f"a name in brackets is not the name: {not_v6}")
    let (prefix, _) = refusal(dir, "server", trusting, "localhost.example.org")
    assert(prefix == "certificate: hostname mismatch", f"a name that only starts right: {prefix}")

    let (expired, _) = refusal(dir, "expired", trusting, "localhost")
    assert(expired == "certificate: certificate has expired", f"an expired certificate: {expired}")

    let (self_signed, _) = refusal(dir, "self", trusting, "localhost")
    assert(strings.starts_with(self_signed, "certificate: self") && strings.ends_with(self_signed, "signed certificate"), f"a self-signed certificate: {self_signed}")

    // CN says localhost, but the certificate names other.example, and
    // where there are names the CN does not count.
    let (other, _) = refusal(dir, "other", trusting, "localhost")
    assert(other == "certificate: hostname mismatch", f"a certificate for another name: {other}")
    let (other_ok, _) = refusal(dir, "other", trusting, "other.example")
    assert(other_ok == "ok", f"the same certificate under its own name: {other_ok}")

    // The system's roots do not know the test authority.
    let (system, _) = refusal(dir, "server", config(), "localhost")
    assert(strings.starts_with(system, "certificate: "), f"the system's roots: {system}")

    // Trusting the certificate itself is trusting its self-signature.
    var pinned = config()
    pinned.roots_file = dir + "/self.pem"
    let (pin, _) = refusal(dir, "self", pinned, "localhost")
    assert(pin == "ok", f"a self-signed certificate that is trusted: {pin}")

    // The switch that turns it all off, for this test and no program.
    var blind = config()
    blind.insecure_skip_verify = true
    let (skipped, _) = refusal(dir, "expired", blind, "whatever.example")
    assert(skipped == "ok", f"insecure_skip_verify: {skipped}")
    discard os.remove_all(dir)
    return Ok(())
}

@test fn bad_configurations_are_refused() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    match server_context(config()) {
        Ok(_)  => panic("a server without a certificate")
        Err(e) => assert(kind(e) == "config: a server needs a certificate", kind(e))
    }
    match server_context(server_config(dir + "/nope.pem", dir + "/server.key")) {
        Ok(_)  => panic("a certificate that is not there")
        Err(e) => assert(strings.starts_with(kind(e), f"config: loading the certificate {dir}/nope.pem: error:"), kind(e))
    }
    match server_context(server_config(dir + "/server.pem", dir + "/client.key")) {
        Ok(_)  => panic("a key that is another certificate's")
        Err(e) => assert(strings.starts_with(kind(e), "config: ") && strings.contains(kind(e), "key"), kind(e))
    }
    var roots = config()
    roots.roots_file = dir + "/missing.pem"
    match client_context(roots) {
        Ok(_)  => panic("roots that are not there")
        Err(e) => assert(strings.starts_with(kind(e), "config: loading the roots"), kind(e))
    }
    var half = config()
    half.cert_file = dir + "/client.pem"
    match client_context(half) {
        Ok(_)  => panic("a certificate without its key")
        Err(e) => assert(kind(e) == "config: a certificate and its key go together", kind(e))
    }
    var alpn = config()
    alpn.alpn.push("")
    match client_context(alpn) {
        Ok(_)  => panic("an empty protocol name")
        Err(e) => assert(kind(e) == "config: ALPN protocol of 0 bytes", kind(e))
    }
    // A failed load leaves nothing behind on the error queue: the next
    // context is made as if nothing had happened.
    let ctx = client_context(client_cfg(dir))?
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    spawn greet(l, 2)
    var c = ctx.client(net.dial(addr)?, "localhost")?
    assert(c.recv(10)? == "hi", "a good context after bad ones")
    match ctx.server(net.dial(addr)?) {
        Ok(_)  => panic("a client's context made a server")
        Err(e) => assert(strings.starts_with(kind(e), "config: "), kind(e))
    }
    discard os.remove_all(dir)
    return Ok(())
}

// ---------------------------------------------------------------------------
// Client certificates

fn who(l: own Listener, n: int, out: own chan string) {
    for _ in 0..n {
        var c = match l.accept() {
            Ok(c)  => c
            Err(e) => { out <- "accept: " + kind(e); return }
        }
        match c.handshake() {
            Ok(_)  => {
                let name = match c.peer_certificate() {
                    Some(cert) => cert.subject.copy()
                    None       => "nobody"
                }
                out <- name
                if let Ok(_) = c.send("welcome") { c.close() }
            }
            Err(e) => out <- kind(e)
        }
    }
}

@test fn a_server_can_require_a_client_certificate() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    var cfg = server_cfg(dir, "server")
    cfg.require_client_cert = true
    cfg.roots_file = dir + "/ca.pem"
    let l = listen("127.0.0.1:0", cfg)?
    let addr = l.addr()
    let seen = chan string(3)
    spawn who(l, 3, seen.copy())

    var with_cert = client_cfg(dir)
    with_cert.cert_file = dir + "/client.pem"
    with_cert.key_file = dir + "/client.key"
    var c = client(net.dial(addr)?, with_cert, "localhost")?
    assert(c.recv(10)? == "welcome", "a client with a certificate is served")
    let first = <-seen or "nothing"
    assert(first == "CN=client,O=AljunaTest", f"the server knows who: {first}")

    // Without one, the server refuses. A TLS 1.3 client learns it when
    // it reads, a TLS 1.2 client in the handshake: an error either way.
    let outcome = match client(net.dial(addr)?, client_cfg(dir), "localhost") {
        Ok(anonymous) => {
            var a = anonymous
            match a.recv(10) {
                Ok(data) => "served " + data
                Err(e)   => kind(e)
            }
        }
        Err(e)        => kind(e)
    }
    assert(strings.starts_with(outcome, "protocol: ") && strings.contains(outcome, "certificate required"), f"the client without a certificate: {outcome}")
    let second = <-seen or "nothing"
    assert(strings.starts_with(second, "protocol: ") && strings.contains(second, "peer did not return a certificate"), f"the server said: {second}")

    // One from an authority the server does not trust is no better.
    var stranger = client_cfg(dir)
    stranger.cert_file = dir + "/unknown.pem"
    stranger.key_file = dir + "/unknown.key"
    let strange = match client(net.dial(addr)?, stranger, "localhost") {
        Ok(conn) => {
            var a = conn
            match a.recv(10) {
                Ok(data) => "served " + data
                Err(e)   => kind(e)
            }
        }
        Err(e)   => kind(e)
    }
    assert(strings.starts_with(strange, "protocol: ") && strings.contains(strange, "alert unknown ca"), f"the client with a stranger's certificate: {strange}")
    let third = <-seen or "nothing"
    assert(third == "certificate: unable to get local issuer certificate", f"the server said: {third}")
    discard os.remove_all(dir)
    return Ok(())
}

// ---------------------------------------------------------------------------
// ALPN

fn alpn_seen(l: own Listener, n: int, out: own chan string) {
    for _ in 0..n {
        var c = match l.accept() {
            Ok(c)  => c
            Err(e) => { out <- "accept: " + kind(e); return }
        }
        match c.handshake() {
            Ok(_)  => {
                out <- (c.alpn() or "none")
                c.close()
            }
            Err(e) => out <- kind(e)
        }
    }
}

@test fn alpn_picks_the_servers_first_common_protocol() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    var cfg = server_cfg(dir, "server")
    cfg.alpn.push("h2")
    cfg.alpn.push("http/1.1")
    let l = listen("127.0.0.1:0", cfg)?
    let addr = l.addr()
    let seen = chan string(3)
    spawn alpn_seen(l, 3, seen.copy())

    var both = client_cfg(dir)
    both.alpn.push("http/1.1")
    both.alpn.push("h2")
    let a = client(net.dial(addr)?, both, "localhost")?
    assert((a.alpn() or "none") == "h2", f"the client sees {a.alpn() or "none"}")
    assert((<-seen or "nothing") == "h2", "the server sees the same")

    var old = client_cfg(dir)
    old.alpn.push("http/1.1")
    let b = client(net.dial(addr)?, old, "localhost")?
    assert((b.alpn() or "none") == "http/1.1", f"the only common one: {b.alpn() or "none"}")
    assert((<-seen or "nothing") == "http/1.1", "the server sees the same")

    var odd = client_cfg(dir)
    odd.alpn.push("gopher")
    match client(net.dial(addr)?, odd, "localhost") {
        Ok(_)  => panic("a handshake without a common protocol")
        // Alert 120, no_application_protocol, which OpenSSL 3.0 has
        // a number for and no words.
        Err(e) => assert(strings.starts_with(kind(e), "protocol: ") && (strings.contains(kind(e), "no application protocol") || strings.contains(kind(e), "reason(1120)")), kind(e))
    }
    let refused = <-seen or "nothing"
    assert(strings.starts_with(refused, "protocol: "), f"the server refused: {refused}")
    discard os.remove_all(dir)
    return Ok(())
}

// ---------------------------------------------------------------------------
// Large transfers

// n bytes that depend on seed and do not repeat on any power of two.
fn pattern(seed: int, n: size) -> string {
    var unit = strbuf()
    for i in 0..251 {
        unit.push_byte(u8.truncate(i * 7 + seed * 13 + 1))
    }
    let block = unit.into_string()
    return strings.repeat(block, n / 251 + 1)[..n].copy()
}

// Sends data in uneven pieces, changing the keys along the way.
fn send_in_pieces(c: inout Conn, data: string) -> Result[(), Error] {
    var off: size = 0
    var piece: size = 1
    var updates = 0
    while off < data.len() {
        var n = piece
        if off + n > data.len() { n = data.len() - off }
        c.send(data[off..off + n])?
        off += n
        piece = piece * 3 + 1
        if piece > 400000 {
            piece = 1
            c.key_update()?
            updates += 1
        }
    }
    assert(updates > 0, "the transfer was long enough to change keys")
    return Ok(())
}

let transfer: size = 3 * 1024 * 1024

fn big_serve(conn: own Conn) -> Result[string, Error] {
    var c = conn
    let id = c.recv(1)?
    if id.len() != 1 { return Ok("no id") }
    let seed = int(id[0])
    let got = recv_exactly(&c, transfer)?
    if got != pattern(seed, transfer) { return Ok(f"connection {seed}: the server read something else") }
    send_in_pieces(&c, pattern(seed + 100, transfer))?
    // The client closes first: it has the answers to this side's key
    // updates still to send.
    if c.recv(1)?.len() != 0 { return Ok("more than was sent") }
    c.close()
    return Ok("fine")
}

fn big_serve_task(conn: own Conn, out: own chan string) {
    out <- report(big_serve(conn))
}

fn big_accept(l: own Listener, n: int, out: own chan string) {
    for _ in 0..n {
        match l.accept() {
            Ok(c)  => { spawn big_serve_task(c, out.copy()) }
            Err(e) => out <- "accept: " + kind(e)
        }
    }
}

fn big_client(ctx: own Context, addr: own string, seed: int) -> Result[string, Error] {
    var c = ctx.client(net.dial(addr)?, "localhost")?
    var id = strbuf()
    id.push_byte(u8(seed))
    c.send(id.into_string())?
    send_in_pieces(&c, pattern(seed, transfer))?
    let got = recv_exactly(&c, transfer)?
    if got != pattern(seed + 100, transfer) { return Ok(f"connection {seed}: the client read something else") }
    c.close()
    return Ok("fine")
}

fn big_client_task(ctx: own Context, addr: own string, seed: int, out: own chan string) {
    out <- report(big_client(ctx, addr, seed))
}

@test fn megabytes_cross_many_connections_at_once() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let conns = 8
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    let results = chan string(size(2 * conns))
    spawn big_accept(l, conns, results.copy())
    // One context for every client: it crosses tasks.
    let ctx = client_context(client_cfg(dir))?
    for i in 0..conns {
        spawn big_client_task(ctx.copy(), addr.copy(), i + 1, results.copy())
    }
    for _ in 0..2 * conns {
        let r = <-results or "nothing"
        assert(r == "ok: fine", r)
    }
    discard os.remove_all(dir)
    return Ok(())
}

// ---------------------------------------------------------------------------
// The openssl command as the peer

// A port nobody listens on, for now.
fn free_addr() -> string {
    let probe = net.listen("127.0.0.1:0") or panic("listen")
    return probe.addr()
}

// Runs body with the address of an `openssl s_server` started for it
// and stopped after it; what the server printed meanwhile, which must
// fit a pipe. "" with body not run, when this openssl will not start
// one, as a build without an old protocol version will not.
fn with_s_server(dir: string, options: string, body: fn(string) -> Result[(), Error]) -> Result[string, Error] {
    // The port is free when it is chosen and may not be a moment later,
    // with other tests running: a server that does not start is tried
    // again on another.
    for _ in 0..3 {
        let printed = s_server_once(dir, options, body)?
        if printed.len() > 0 { return Ok(printed) }
    }
    return Ok("")
}

fn s_server_once(dir: string, options: string, body: fn(string) -> Result[(), Error]) -> Result[string, Error] {
    let addr = free_addr()
    var cmd = process.command("openssl", strings.split(f"s_server -accept {addr} -cert server.pem -key server.key {options}", " "))
    cmd.dir = dir.copy()
    var child = cmd.start() or panic("starting openssl s_server")
    var out = io.buffered(child.stdout())
    var accepting = false
    loop {
        let line = (out.read_line() or None) or break
        if strings.starts_with(line, "ACCEPT") {
            accepting = true
            break
        }
    }
    let outcome = if accepting { body(addr) } else { Ok(()) }
    // Give the server the time to print what it has just read.
    if accepting { time.sleep(100 * time.millisecond) }
    discard child.kill()
    let printed = out.read_all() or ""
    discard child.wait()
    outcome?
    return Ok(if accepting { "ACCEPT\n" + printed } else { "" })
}

@test fn talks_to_openssl_s_server() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    for version in strings.split("TLSv1.3 TLSv1.2", " ") {
        let flag = if version == "TLSv1.3" { "-tls1_3" } else { "-tls1_2" }
        // -rev answers every line with the line reversed.
        let started = with_s_server(dir, f"-rev {flag}", fn(addr) {
            var c = client(net.dial(addr)?, client_cfg(dir), "localhost")?
            assert(c.version() == version, f"wanted {version}, speaking {c.version()}")
            c.send("stressed\n")?
            assert(recv_line(&c)? == "desserts", "the line reversed")
            // Many lines in one write, as many records in one read.
            var lines = strbuf()
            for i in 0..2000 {
                lines.push(f"line {i} of a longer conversation\n")
            }
            c.send(lines.into_string())?
            for i in 0..2000 {
                let back = recv_line(&c)?
                assert(back == strings.reverse(f"line {i} of a longer conversation"), f"line {i} came back as {back}")
            }
            c.close()
            return Ok(())
        })?
        assert(started.len() > 0, "openssl s_server did not start")
    }
    discard os.remove_all(dir)
    return Ok(())
}

@test fn key_updates_reach_the_peer() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    // -msg prints every handshake message the server sends or reads.
    let printed = with_s_server(dir, "-rev -msg", fn(addr) {
        var c = client(net.dial(addr)?, client_cfg(dir), "localhost")?
        c.send("before\n")?
        assert(recv_line(&c)? == "erofeb", "a line under the first keys")
        c.key_update()?
        c.send("after\n")?
        assert(recv_line(&c)? == "retfa", "a line under the next keys, both ways")
        c.key_update()?
        c.key_update()?
        c.send("again\n")?
        assert(recv_line(&c)? == "niaga", "and under the ones after")
        c.close()
        return Ok(())
    })?
    assert(printed.len() > 0, "openssl s_server did not start")
    // Three from this client, read by the server, and the server's
    // three answers.
    assert(strings.count(printed, "<<< TLS 1.3, Handshake [length 0005], KeyUpdate") == 3, f"the server read: {printed}")
    assert(strings.count(printed, ">>> TLS 1.3, Handshake [length 0005], KeyUpdate") == 3, f"the server sent: {printed}")

    // TLS 1.2 has no such thing, and the session goes on without it.
    let started = with_s_server(dir, "-rev -tls1_2", fn(addr) {
        var c = client(net.dial(addr)?, client_cfg(dir), "localhost")?
        match c.key_update() {
            Ok(_)  => panic("a key update in TLS 1.2")
            Err(e) => assert(strings.starts_with(kind(e), "protocol: "), kind(e))
        }
        c.send("still here\n")?
        assert(recv_line(&c)? == "ereh llits", "the session survived the refusal")
        c.close()
        return Ok(())
    })?
    assert(started.len() > 0, "openssl s_server did not start")
    discard os.remove_all(dir)
    return Ok(())
}

fn line_server(l: own Listener, out: own chan string) {
    var c = match l.accept() {
        Ok(c)  => c
        Err(e) => { out <- "accept: " + kind(e); return }
    }
    match recv_line(&c) {
        Ok(line) => {
            out <- line
            if let Ok(_) = c.send("from aljuna\n") { c.close() }
        }
        Err(e)   => out <- kind(e)
    }
}

// Runs `openssl s_client` against addr with a line on its input; its
// status and outputs once it has ended.
fn s_client(dir: string, addr: string, options: string, line: string) -> (int, string, string) {
    var cmd = process.command("openssl", strings.split(f"s_client -connect {addr} -CAfile ca.pem -verify_return_error {options}", " "))
    cmd.dir = dir.copy()
    var child = cmd.start() or panic("starting openssl s_client")
    var input = child.stdin()
    discard input.write(line)
    var out = child.stdout()
    var errs = child.stderr()
    let stdout = io.read_all(&out) or ""
    let stderr = io.read_all(&errs) or ""
    input.close()
    let status = child.wait() or -1
    return (status, stdout, stderr)
}

@test fn talks_to_openssl_s_client() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    let seen = chan string(1)
    spawn line_server(l, seen.copy())
    // s_client verifies the chain and the name, and ends with status 0
    // only when the server's close_notify ended the session.
    let (status, stdout, stderr) = s_client(dir, addr, "-verify_hostname localhost -servername localhost -quiet", "from openssl\n")
    assert((<-seen or "nothing") == "from openssl", "the server read s_client's line")
    assert(strings.contains(stdout, "from aljuna"), f"s_client read: {stdout} {stderr}")
    assert(status == 0, f"s_client ended with {status}: {stderr}")
    discard os.remove_all(dir)
    return Ok(())
}

// ---------------------------------------------------------------------------
// Versions

@test fn old_versions_are_refused() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    // A server with the default minimum, and a TLS 1.1 client.
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    let seen = chan string(1)
    spawn handshake_verdict(l, seen.copy())
    let (old_status, _, old_stderr) = s_client(dir, addr, "-tls1_1 -cipher DEFAULT@SECLEVEL=0", "")
    let verdict = <-seen or "nothing"
    assert(strings.starts_with(verdict, "protocol: ") && strings.contains(verdict, "unsupported protocol"), f"the server said of a TLS 1.1 client: {verdict}")
    assert(old_status != 0 && strings.contains(old_stderr, "alert protocol version"), f"s_client -tls1_1: status {old_status}: {old_stderr}")

    // A server that wants TLS 1.3, and a TLS 1.2 client.
    var strict = server_cfg(dir, "server")
    strict.min_version = Version.Tls13
    let l13 = listen("127.0.0.1:0", strict)?
    let addr13 = l13.addr()
    let seen13 = chan string(1)
    spawn handshake_verdict(l13, seen13.copy())
    let (middle_status, _, _) = s_client(dir, addr13, "-tls1_2", "")
    let verdict13 = <-seen13 or "nothing"
    assert(strings.starts_with(verdict13, "protocol: "), f"the server said of a TLS 1.2 client: {verdict13}")
    assert(middle_status != 0, f"s_client -tls1_2 against a 1.3 server: status {middle_status}")

    // This client, with the default minimum, and a TLS 1.1 server.
    let old_server = with_s_server(dir, "-rev -tls1_1 -cipher DEFAULT@SECLEVEL=0", fn(old_addr) {
        match client(net.dial(old_addr)?, client_cfg(dir), "localhost") {
            Ok(c)  => panic("spoke " + c.version())
            Err(e) => assert(strings.starts_with(kind(e), "protocol: "), kind(e))
        }
        return Ok(())
    })?
    if old_server.len() == 0 { print("note: this openssl cannot serve TLS 1.1; the client side of the refusal was not tested") }
    // And one that wants 1.3 against a 1.2 server.
    var modern = client_cfg(dir)
    modern.min_version = Version.Tls13
    let started = with_s_server(dir, "-rev -tls1_2", fn(addr12) {
        match client(net.dial(addr12)?, modern, "localhost") {
            Ok(c)  => panic("spoke " + c.version())
            Err(e) => assert(strings.starts_with(kind(e), "protocol: "), kind(e))
        }
        return Ok(())
    })?
    assert(started.len() > 0, "openssl s_server did not start")
    discard os.remove_all(dir)
    return Ok(())
}

// ---------------------------------------------------------------------------
// Cancellation

// Accepts connections and says nothing, until told to stop.
fn mute(l: own net.Listener, stop: own chan ()) {
    var held = List[net.Conn]()
    var listening = l
    listening.set_stop(stop)
    loop {
        match listening.accept() {
            Ok(c)  => held.push(c)
            Err(_) => return
        }
    }
}

fn talk_later(l: own Listener, go: own chan ()) {
    var c = l.accept() or return
    c.handshake() or return
    discard <-go
    c.send("at last") or return
    discard <-go
    c.close()
}

@test fn a_context_ends_a_handshake_and_a_read() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let stop = chan ()(1)
    let silent = net.listen("127.0.0.1:0")?
    let silent_addr = silent.addr()
    spawn mute(silent, stop.copy())

    // A handshake with a server that never answers.
    let before = time.now()
    let ctx = context.with_timeout(context.background(), 50 * time.millisecond)
    match dial_ctx(silent_addr, client_cfg(dir), ctx) {
        Ok(_)  => panic("a handshake with a mute server")
        Err(e) => assert(e.is_cancelled(), kind(e))
    }
    assert(time.since(before) < 5 * time.second, "the handshake ended with its context")
    close(stop)

    // A read that waits for a server with nothing to say.
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    let go = chan ()(1)
    spawn talk_later(l, go.copy())
    var c = client(net.dial(addr)?, client_cfg(dir), "localhost")?
    let reading = context.with_timeout(context.background(), 50 * time.millisecond)
    c.set_stop(reading.done())
    match c.recv(10) {
        Ok(data) => panic("read " + data)
        Err(e)   => assert(e.is_cancelled(), kind(e))
    }
    // Through io.Reader it is io's Cancelled, and nothing is broken:
    match c.read(10) {
        Ok(data) => panic("read " + data)
        Err(e)   => assert(e.message() == "cancelled", e.message())
    }
    match c.last_error() { Some(e) => panic("a cancelled read ended the session: " + kind(e)), None => { } }
    // the same connection reads on under a channel that is not done.
    c.set_stop(chan ()(1))
    go <- ()
    assert(c.recv(10)? == "at last", "the session survived the cancelled reads")
    go <- ()
    assert(c.recv(10)? == "", "and ended cleanly")
    discard os.remove_all(dir)
    return Ok(())
}

// ---------------------------------------------------------------------------
// Truncation

// Sends a message and then hangs up without a close_notify.
fn hang_up(l: own Listener, n: int) {
    for _ in 0..n {
        var c = l.accept() or return
        c.send("half a mess") or return
        // Dropped, not closed.
    }
}

// Speaks something that is not TLS, or nothing at all.
fn not_tls(l: own net.Listener) {
    let rude = l.accept() or return
    rude.close()
    let wrong = l.accept() or return
    discard wrong.write("HTTP/1.1 400 Bad Request\r\n\r\n")
    discard wrong.read(1000)
}

@test fn a_stream_cut_short_is_an_error() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    spawn hang_up(l, 2)

    var c = client(net.dial(addr)?, client_cfg(dir), "localhost")?
    assert(recv_exactly(&c, 11)? == "half a mess", "what was sent arrives")
    match c.recv(10) {
        Ok(data) => panic(f"a cut stream read as {data.len()} bytes: an end, not an error")
        Err(e)   => assert(kind(e) == "truncated", kind(e))
    }
    // A read of nothing asks the session nothing, dead or not.
    assert(c.recv(0)? == "" && c.read(0)? == "", "a read of zero bytes on a dead session")
    match c.recv(10) {
        Ok(_)  => panic("the error did not stay")
        Err(e) => assert(kind(e) == "truncated", kind(e))
    }
    match c.send("anyone?") {
        Ok(_)  => panic("wrote to a dead session")
        Err(e) => assert(kind(e) == "truncated", kind(e))
    }

    // io.read_all must not take the cut for the end.
    var again = client(net.dial(addr)?, client_cfg(dir), "localhost")?
    match io.read_all(&again) {
        Ok(data) => panic(f"read_all took a cut stream for a whole one: {data}")
        Err(e)   => assert(e.message() == io.Error.Other(code: econnreset).message(), e.message())
    }
    assert(kind(again.last_error() or panic("no cause kept")) == "truncated", "last_error names the cause")

    // A peer that hangs up, or is not TLS, during the handshake.
    let plain = net.listen("127.0.0.1:0")?
    let plain_addr = plain.addr()
    spawn not_tls(plain)
    match client(net.dial(plain_addr)?, client_cfg(dir), "localhost") {
        Ok(_)  => panic("a handshake with nobody")
        Err(e) => assert(kind(e) == "truncated", kind(e))
    }
    match client(net.dial(plain_addr)?, client_cfg(dir), "localhost") {
        Ok(_)  => panic("a handshake with an HTTP server")
        Err(e) => assert(strings.starts_with(kind(e), "protocol: ") && strings.contains(kind(e), "wrong version number"), kind(e))
    }
    discard os.remove_all(dir)
    return Ok(())
}

fn never_reads(l: own Listener, go: own chan ()) {
    var c = l.accept() or return
    c.handshake() or return
    discard <-go
}

@test fn close_does_not_wait_for_a_peer_that_is_gone_or_stuck() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let l = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr = l.addr()
    let go = chan ()(1)
    spawn never_reads(l, go.copy())
    var c = client(net.dial(addr)?, client_cfg(dir), "localhost")?
    // Fill the socket towards a peer that does not read, until a write
    // would wait; then close.
    let stop = chan ()(1)
    close(stop)
    c.set_stop(stop)
    let chunk = pattern(1, 65536)
    var stuck = false
    for _ in 0..2000 {
        match c.send(chunk) {
            Ok(_)  => { }
            Err(e) => {
                assert(e.is_cancelled(), kind(e))
                stuck = true
                break
            }
        }
    }
    assert(stuck, "the socket filled up")
    let before = time.now()
    c.close()
    assert(time.since(before) < 2 * time.second, "close returned")
    go <- ()

    // A peer that is gone altogether.
    let l2 = listen("127.0.0.1:0", server_cfg(dir, "server"))?
    let addr2 = l2.addr()
    spawn hang_up(l2, 1)
    var d = client(net.dial(addr2)?, client_cfg(dir), "localhost")?
    assert(recv_exactly(&d, 11)? == "half a mess", "the message")
    time.sleep(50 * time.millisecond)
    let again = time.now()
    d.close()
    assert(time.since(again) < 2 * time.second, "close returned with the peer gone")
    discard os.remove_all(dir)
    return Ok(())
}
