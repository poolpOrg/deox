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
