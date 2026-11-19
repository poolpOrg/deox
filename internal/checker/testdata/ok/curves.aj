// Curve25519 in the standard library: key agreement with x25519,
// signatures with ed25519, and their keys as files carry them.
import "ed25519"
import "hex"
import "pem"
import "x25519"

fn raw(h: string) -> string {
    return hex.decode(h) or panic("hex")
}

fn yes(b: bool) -> string {
    return if b { "yes" } else { "no" }
}

// a + b, two little-endian numbers of the same length.
fn sum(a: string, b: string) -> string {
    var out = strbuf()
    var carry = 0
    for i in 0..a.len() {
        let v = int(a[i]) + int(b[i]) + carry
        out.push_byte(u8.truncate(v))
        carry = v >> 8
    }
    return out.into_string()
}

fn main() -> Result[(), Error] {
    // Two parties with fixed secrets: each one's public key, and the
    // secret both arrive at.
    let alice = raw("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
    let bob = raw("f0f1f2f3f4f5f6f7f8f9fafbfcfdfeff0f1e2d3c4b5a69788796a5b4c3d2e1f0")
    let alice_public = x25519.public_key(alice)?
    let bob_public = x25519.public_key(bob)?
    print(hex.encode(alice_public))
    print(hex.encode(bob_public))
    let shared = x25519.shared(alice, bob_public)?
    print(hex.encode(shared))
    print(yes(shared == x25519.shared(bob, alice_public)?))
    // A point of low order is not a public key, and four bytes are not
    // a secret.
    match x25519.shared(alice, raw("0100000000000000000000000000000000000000000000000000000000000000")) {
        Ok(s)  => print(hex.encode(s))
        Err(e) => print(e.message())
    }
    match x25519.public_key("four") {
        Ok(p)  => print(hex.encode(p))
        Err(e) => print(e.message())
    }
    print(x25519.public_pem(alice_public)?)

    // A signer with a fixed seed: its public key, a signature, which is
    // the same every time, and what verifies.
    let seed = raw("202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f")
    let msg = "The quick brown fox jumps over the lazy dog"
    let public = ed25519.public_key(seed)?
    print(hex.encode(public))
    let sig = ed25519.sign(seed, msg)?
    print(hex.encode(sig))
    print(yes(ed25519.sign(ed25519.private_key(seed)?, msg)? == sig))
    print(yes(ed25519.verify(public, msg, sig)))
    print(yes(ed25519.verify(public, msg + ".", sig)))
    print(yes(ed25519.verify(alice_public, msg, sig)))
    // S plus the group order is the same number to the curve and
    // another signature on the wire: refused.
    let order = raw("edd3f55c1a631258d69cf7a2def9de1400000000000000000000000000000010")
    print(yes(ed25519.verify(public, msg, sig[0..32] + sum(sig[32..64], order))))
    let signer = ed25519.signer(seed)?
    print(hex.encode(signer.sign("")))
    match ed25519.sign(seed + alice_public, msg) {
        Ok(s)  => print(hex.encode(s))
        Err(e) => print(e.message())
    }
    // The variants are bound to their context.
    let bound = ed25519.sign_ctx(seed, msg, "example v1")?
    print(hex.encode(bound))
    print(yes(ed25519.verify_ctx(public, msg, bound, "example v1")))
    print(yes(ed25519.verify_ctx(public, msg, bound, "example v2")))
    print(hex.encode(ed25519.sign_ph(seed, msg, "")?))
    // The key as PKCS #8, and back.
    let text = ed25519.private_pem(seed)?
    print(text)
    print(yes(ed25519.private_from_pem(text)? == seed))
    let block = pem.decode(ed25519.public_pem(public)?)?
    print(f"{block.label}: {hex.encode(block.data)}")
    return Ok(())
}
