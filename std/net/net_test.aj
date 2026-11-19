import "context"
import "io"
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
    var l = listen("127.0.0.1:0")?
    let stop = chan ()(1)
    l.set_stop(stop.copy())
    spawn close_soon(stop.copy())
    let before = time.now()
    match l.accept() {
        Ok(_)  => panic("accepted without a peer")
        Err(e) => assert(e.message() == "cancelled", e.message())
    }
    assert(time.since(before) < time.second, "accept woke when the channel closed")

    var l2 = listen("127.0.0.1:0")?
    let peer = dial(l2.addr())?
    var srv = l2.accept()?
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
    var src = c
    var n: size = 0
    var sum: size = 0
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
    var sb = strbuf()
    var i = 0
    while sb.len() < 4 * 1048576 {
        sb.push(f"line {i}\n")
        i += 1
    }
    let data = sb.into_string()
    var sum: size = 0
    for j in 0..data.len() { sum = (sum * 31 + size(data[j])) % 1000003 }
    c.write(data)?
    c.close()
    assert((<-got or 0) == data.len(), "every byte arrived")
    assert((<-got or 0) == sum, "and in order")
    return Ok(())
}

@test fn a_blocked_write_is_cancelled() -> Result[(), Error] {
    let l = listen("127.0.0.1:0")?
    var c = dial(l.addr())?
    let peer = l.accept()?
    let stop = chan ()(1)
    c.set_stop(stop.copy())
    spawn close_soon(stop.copy())
    // The peer never reads, so the write stops when the buffers are full.
    var big = strbuf()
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
