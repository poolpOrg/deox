import "context"
import "io"
import "strings"
import "time"
@test fn udp_round_trip() -> Result[(), Error] {
    let a = bind_udp("127.0.0.1:0")?
    let b = bind_udp("127.0.0.1:0")?
    a.send_to("ping", b.addr())?
    let (data, sender) = b.recv_from(64)?
    assert(data == "ping", f"got {data}")
    assert(sender == a.addr(), f"from {sender}, expected {a.addr()}")
    b.send_to("pong", sender)?
    let (reply, _) = a.recv_from(2)?
    assert(reply == "po", "a long datagram is cut to max")
    return Ok(())
}

@test fn bad_address_is_an_error() {
    match bind_udp("no-port-here") {
        Ok(_)  => panic("bound without a port")
        Err(_) => { }
    }
}

fn close_soon(stop: own chan ()) {
    time.sleep(20 * time.millisecond)
    close(stop)
}

fn expect_cancelled(r: Result[string, io.Error], what: string) {
    match r {
        Ok(_)  => panic(what + ": not cancelled")
        Err(e) => match e {
            Cancelled => { }
            _         => panic(what + ": " + e.message())
        }
    }
}

@test fn stops_wake_blocked_calls() -> Result[(), Error] {
    mut l = listen("127.0.0.1:0")?
    let stop = chan ()(1)
    l.set_stop(stop.copy())
    spawn close_soon(stop.copy())
    let before = time.now()
    match l.accept() {
        Ok(_)  => panic("accepted without a peer")
        Err(e) => assert(e.message() == "cancelled", e.message())
    }
    assert(time.since(before) < time.second, "accept woke when the channel closed")

    mut l2 = listen("127.0.0.1:0")?
    let peer = dial(l2.addr())?
    mut srv = l2.accept()?
    let stop2 = chan ()(1)
    srv.set_stop(stop2.copy())
    spawn close_soon(stop2.copy())
    expect_cancelled(srv.read(16), "read")
    peer.write("x")?
    time.sleep(10 * time.millisecond)
    assert(srv.read(16)? == "x", "data already there is read even with the channel closed")

    let ctx = context.with_cancel(context.background())
    let c2 = dial_ctx(l2.addr(), ctx)?
    let srv2 = l2.accept()?
    ctx.cancel()
    expect_cancelled(c2.read(16), "a connection dialed under a context")
    srv2.write("still fine")?
    time.sleep(10 * time.millisecond)
    assert(c2.read(16)? == "still fine", "a read that need not wait goes through")
    return Ok(())
}

fn read_slowly(c: own Conn, out: own chan size) {
    time.sleep(100 * time.millisecond)
    mut src = c
    mut n: size = 0
    mut sum: size = 0
    loop {
        let chunk = src.read(65536) or break
        if chunk.len() == 0 { break }
        for i in 0..chunk.len() { sum = (sum * 31 + size(chunk[i])) % 1000003 }
        n += chunk.len()
    }
    out <- n
    out <- sum
}

@test fn a_large_write_waits_for_a_slow_peer() -> Result[(), Error] {
    let l = listen("127.0.0.1:0")?
    let c = dial(l.addr())?
    let got = chan size(2)
    spawn read_slowly(l.accept()?, got.copy())
    // Far more than the socket buffers hold.
    mut sb = strbuf()
    mut i = 0
    while sb.len() < 4 * 1048576 {
        sb.push(f"line {i}\n")
        i += 1
    }
    let data = sb.into_string()
    mut sum: size = 0
    for j in 0..data.len() { sum = (sum * 31 + size(data[j])) % 1000003 }
    c.write(data)?
    c.close()
    assert((<-got or 0) == data.len(), "every byte arrived")
    assert((<-got or 0) == sum, "and in order")
    return Ok(())
}

@test fn a_blocked_write_is_cancelled() -> Result[(), Error] {
    let l = listen("127.0.0.1:0")?
    mut c = dial(l.addr())?
    let peer = l.accept()?
    let stop = chan ()(1)
    c.set_stop(stop.copy())
    spawn close_soon(stop.copy())
    // The peer never reads, so the write stops when the buffers are full.
    mut big = strbuf()
    while big.len() < 16 * 1048576 { big.push("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef") }
    match c.write(big.into_string()) {
        Ok(_)  => panic("wrote 16 MiB that nobody read")
        Err(e) => assert(e.message() == "cancelled", e.message())
    }
    peer.close()
    return Ok(())
}

@test fn a_read_of_nothing_does_not_wait() -> Result[(), Error] {
    let l = listen("127.0.0.1:0")?
    let c = dial(l.addr())?
    let srv = l.accept()?
    // Nothing has been sent: a read of one byte would park for ever.
    assert(srv.read(0)? == "", "empty at once on a silent connection")
    c.write("wxyz")?
    time.sleep(10 * time.millisecond)
    assert(srv.read(0)? == "" && srv.read(16)? == "wxyz", "and no byte is taken")
    c.close()
    assert(srv.read(16)? == "" && srv.read(0)? == "", "the peer closed")
    return Ok(())
}

fn split(addr: string) -> string {
    return match split_host_port(addr) {
        Some((host, port)) => f"{host}|{port}"
        None               => "refused"
    }
}

@test fn host_and_port_split_and_join() {
    assert(split("example.com:80") == "example.com|80" && split("127.0.0.1:8080") == "127.0.0.1|8080", "names and IPv4")
    assert(split(":8080") == "|8080" && split("host:") == "host|" && split("host:0") == "host|0", "an empty host, an empty port")
    assert(split("[::1]:8080") == "::1|8080" && split("[2001:db8::7]:443") == "2001:db8::7|443", "IPv6 in brackets")
    assert(split("[::]:0") == "::|0" && split("[fe80::1%eth0]:22") == "fe80::1%eth0|22", "every interface, and a zone")
    assert(split("::1") == "refused" && split("::1:8080") == "refused" && split("2001:db8::7:443") == "refused", "a bare IPv6 address")
    assert(split("[::1]") == "refused" && split("[::1]8080") == "refused" && split("[::1:8080") == "refused", "brackets without a port")
    assert(split("[127.0.0.1]:80") == "refused" && split("[host]:80") == "refused" && split("[]:80") == "refused", "brackets around something else")
    assert(split("host") == "refused" && split("") == "refused" && split("a]b:80") == "refused", "no colon")
    assert(split("host:http") == "refused" && split("host:65536") == "refused" && split("host:-1") == "refused" && split("host: 80") == "refused", "ports")
    assert(split("host:65535") == "host|65535" && split("host:000080") == "refused", "the largest port, and too many digits")
    assert(join_host_port("example.com", 80) == "example.com:80" && join_host_port("::1", 8080) == "[::1]:8080" && join_host_port("", 0) == ":0", "join")
    assert(split(join_host_port("2001:db8::7", 443)) == "2001:db8::7|443", "what join writes, split reads")
}

fn refusal(addr: string) -> string {
    return match listen(addr) {
        Ok(l)  => "listening on " + l.addr()
        Err(e) => e.message()
    }
}

@test fn malformed_addresses_are_refused_before_any_lookup() {
    // Invalid, not NotFound: these never reach the resolver.
    for addr in [
        "::1",
        "::1:0",
        "[::1]",
        "[::1",
        "[::1]:0:0",
        "[127.0.0.1]:0",
        "[localhost]:0",
        "[]:0",
        "nocolon",
        "",
    ] {
        assert(refusal(addr) == "Invalid argument", f"{addr}: {refusal(addr)}")
        assert(split(addr) == "refused", f"split_host_port takes {addr}")
    }
    // The resolver would wrap 65616 around to port 80.
    for addr in [
        "127.0.0.1:65616",
        "127.0.0.1:+0",
        "127.0.0.1: 0",
        "127.0.0.1:http",
        "127.0.0.1:0x50",
    ] {
        assert(refusal(addr) == "Invalid argument", f"{addr}: {refusal(addr)}")
        assert(split(addr) == "refused", f"split_host_port takes {addr}")
    }
    match dial("localhost\x00.example.com:80") {
        Ok(_)  => panic("dialed a name with a NUL in it")
        Err(e) => assert(e.message() == "Invalid argument", e.message())
    }
    assert(strings.starts_with(refusal(":0"), "listening on 0.0.0.0:"), "an empty host is every interface")
    assert(strings.starts_with(refusal("127.0.0.1:"), "listening on 127.0.0.1:"), "an empty port is 0")
}

// Whether this machine has an IPv6 loopback to test over.
fn has_ipv6() -> bool {
    return match listen("[::1]:0") {
        Ok(_)  => true
        Err(_) => false
    }
}

@test fn tcp_over_ipv6_loopback() -> Result[(), Error] {
    if !has_ipv6() {
        print("skipped: no IPv6 loopback on this machine")
        return Ok(())
    }
    let l = listen("[::1]:0")?
    let addr = l.addr()
    assert(strings.starts_with(addr, "[::1]:") && addr != "[::1]:0", f"bound to {addr}")
    let (host, port) = split_host_port(addr) or panic(f"addr() gave {addr}, which does not split")
    assert(host == "::1" && port.len() > 0, "the parts of the bound address")
    // What addr() prints is what dial reads.
    let c = dial(addr)?
    let srv = l.accept()?
    c.write("over six")?
    assert(srv.read(64)? == "over six", "a round trip over ::1")
    srv.write("and back")?
    assert(c.read(64)? == "and back", "and the other way")
    let any = listen("[::]:0")?
    assert(strings.starts_with(any.addr(), "[::]:"), f"every interface: {any.addr()}")
    return Ok(())
}

@test fn udp_over_ipv6_loopback() -> Result[(), Error] {
    if !has_ipv6() {
        print("skipped: no IPv6 loopback on this machine")
        return Ok(())
    }
    let a = bind_udp("[::1]:0")?
    let b = bind_udp("[::1]:0")?
    a.send_to("ping", b.addr())?
    let (data, sender) = b.recv_from(64)?
    assert(data == "ping" && sender == a.addr() && strings.starts_with(sender, "[::1]:"), f"{data} from {sender}")
    b.send_to("pong", sender)?
    let (reply, _) = a.recv_from(64)?
    assert(reply == "pong", "the sender's address can be answered")
    return Ok(())
}

@test fn pauses_double_from_5_ms_to_a_second() {
    mut p = time.Duration(0)
    mut got = List[int]()
    for _ in 0..10 {
        p = retry_pause(p)
        got.push(p.millis())
    }
    let want = [5, 10, 20, 40, 80, 160, 320, 640, 1000, 1000]
    for i in 0..got.len() { assert(got[i] == want[i], f"pause {i} is {got[i]} ms") }
}

@test fn accept_retry_accepts_and_stops() -> Result[(), Error] {
    mut l = listen("127.0.0.1:0")?
    let stop = chan ()()
    l.set_stop(stop.copy())
    let c = dial(l.addr())?
    let srv = l.accept_retry()?
    c.write("hi")?
    assert(srv.read(2)? == "hi", "the accepted connection is the dialed one")
    close(stop)
    match l.accept_retry() {
        Ok(_)  => panic("accepted without a peer")
        Err(e) => assert(e.message() == "cancelled", "a fired stop channel ends accept_retry")
    }
    return Ok(())
}

// The port of a listener's address.
fn port_of(l: Listener) -> string {
    let a = l.addr()
    mut i = a.len()
    while i > 0 && a[i - 1] != ':' { i -= 1 }
    return a[i..].copy()
}

@test fn a_name_is_dialed_at_each_of_its_addresses() {
    // localhost is ::1 and 127.0.0.1, in an order that differs between
    // machines; a listener on one of them is reached whichever is first.
    let four = listen("127.0.0.1:0") or panic("listen")
    match dial("localhost:" + port_of(four)) {
        Ok(_)  => { }
        Err(e) => panic("localhost did not reach 127.0.0.1: " + e.message())
    }
    if !has_ipv6() { return }
    let six = listen("[::1]:0") or panic("listen on ::1")
    match dial("localhost:" + port_of(six)) {
        Ok(_)  => { }
        Err(e) => {
            // A machine whose localhost has no ::1 entry cannot reach it by name.
            assert(e.message() == "Connection refused", e.message())
        }
    }
}

// Reads to the end of what the peer sends, then answers with how much
// that was.
fn count_and_answer(l: own Listener, done: own chan ()) {
    if let Ok(c) = l.accept() {
        mut total: size = 0
        loop {
            let piece = c.read(4096) or break
            if piece.len() == 0 { break }
            total += piece.len()
        }
        discard c.write(f"{total} bytes")
    }
    close(done)
}

@test fn close_write_ends_one_direction_only() -> Result[(), io.Error] {
    let l = listen("127.0.0.1:0")?
    let addr = l.addr()
    let done = chan ()(1)
    spawn count_and_answer(l, done.copy())
    mut c = dial(addr)?
    c.set_stop(time.after(5 * time.second))
    c.write("ping")?
    c.write("pong")?
    // The peer reads the end, and what it says afterwards still arrives.
    c.close_write()
    assert(c.read(64)? == "8 bytes", "the answer to what was sent before the half close")
    assert(c.read(64)? == "", "then the peer's own end")
    // A second half close is harmless, and a write after one fails.
    c.close_write()
    match c.write("more") {
        Ok(_)  => panic("a write after close_write was taken")
        Err(_) => { }
    }
    discard <-done
    return Ok(())
}
