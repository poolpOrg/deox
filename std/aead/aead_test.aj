import "strings"

// A stand-in for a cipher, enough to see what the value passes on: it
// "seals" by writing its four arguments down.
fn fake_seal(key: string, nonce: string, plaintext: string, aad: string) -> Result[string, Error] {
    if key.len() != 4 { return Err(Error.KeyLength(got: key.len())) }
    return Ok(f"seal|{key}|{nonce}|{plaintext}|{aad}")
}

fn fake_open(key: string, nonce: string, sealed: string, aad: string) -> Result[string, Error] {
    if sealed.len() < 2 { return Err(Error.TooShort(got: sealed.len())) }
    if sealed != "ok" { return Err(Error.Authentication) }
    return Ok(f"open|{key}|{nonce}|{sealed}|{aad}")
}

@test fn the_value_calls_its_functions() {
    let a = new("Fake", 4, 2, 16, fake_seal, fake_open)
    assert(a.name == "Fake" && a.key_size == 4 && a.nonce_size == 2 && a.overhead == 16, "the sizes are kept")
    assert((a.seal("kkkk", "nn", "text", "aad") or "") == "seal|kkkk|nn|text|aad", "seal passes its arguments in order")
    assert((a.open("kkkk", "nn", "ok", "aad") or "") == "open|kkkk|nn|ok|aad", "open passes its arguments in order")
    match a.seal("k", "nn", "text", "") {
        Err(KeyLength(got)) => assert(got == 1, "the error comes back as it is")
        _                   => panic("seal must pass the error on")
    }
    match a.open("kkkk", "nn", "no", "") {
        Err(Authentication) => { }
        _                   => panic("open must pass the error on")
    }
    match a.open("kkkk", "nn", "x", "") {
        Err(TooShort(got)) => assert(got == 1, "the length is reported")
        _                  => panic("open must pass the error on")
    }
}

// A value can be copied and picked at run time.
@test fn values_are_ordinary_values() {
    var list = List[Aead]()
    list.push(new("One", 4, 2, 16, fake_seal, fake_open))
    list.push(new("Two", 4, 3, 16, fake_seal, fake_open))
    var names = strbuf()
    for a in list {
        names.push(a.name)
        names.push(" ")
        assert((a.seal("kkkk", "n", "p", "") or "").len() > 0, "each one seals")
    }
    assert(names.into_string() == "One Two ", "both are there")
}

@test fn every_error_has_a_message_of_its_own() {
    let messages: [5]string = [
        Error.KeyLength(got: 5).message(),
        Error.NonceLength(got: 7).message(),
        Error.TooShort(got: 3).message(),
        Error.TooLong.message(),
        Error.Authentication.message(),
    ]
    for i in 0..messages.len() {
        assert(messages[i].len() > 0, "a message is not empty")
        for j in 0..i { assert(messages[i] != messages[j], "two errors share a message") }
    }
    assert(strings.contains(messages[0], "5 bytes"), "KeyLength names the length")
    assert(strings.contains(messages[1], "7 bytes"), "NonceLength names the length")
    assert(strings.contains(messages[4], "not authentic"), "Authentication says so")
}
