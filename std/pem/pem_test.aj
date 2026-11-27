import "base64"
import "hex"
import "strings"

fn kind(e: Error) -> string {
    return match e {
        NoBlock                => "no block"
        Boundary(line)         => f"boundary {line}"
        Unterminated(line)     => f"unterminated {line}"
        Mismatch(line, label)  => f"mismatch {line} {label}"
        Line(line)             => f"line {line}"
        Base64(line)           => f"base64 {line}"
        LegacyEncryption(line) => f"legacy {line}"
        Label(label)           => f"label {label}"
    }
}

fn refused(text: string, want: string) {
    match decode_all(text) {
        Ok(_)  => panic(f"decoded, wanted {want}: {text}")
        Err(e) => assert(kind(e) == want, f"{kind(e)}, wanted {want}: {text}")
    }
}

fn noise(n: size) -> string {
    mut sb = strbuf()
    mut x: u32 = 7
    for _ in 0..n {
        x = u32.wrapping_add(u32.wrapping_mul(x, 1664525), 1013904223)
        sb.push_byte(u8.truncate(x >> 24))
    }
    return sb.into_string()
}

// An Ed25519 public key as Project Wycheproof's ed25519_test.json
// gives it in both forms.
@test fn known_block() -> Result[(), Error] {
    let der = hex.decode("302a300506032b65700321007d4d0e7f6153a69b6242b522abbee685fda4420f8834b108c3bdae369ef549fa") or panic("hex")
    let text = "-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEAfU0Of2FTpptiQrUiq77mhf2kQg+INLEIw72uNp71Sfo=\n-----END PUBLIC KEY-----\n"
    assert(encode("PUBLIC KEY", der)? == text, encode("PUBLIC KEY", der)?)
    let b = decode(text)?
    assert(b.label == "PUBLIC KEY" && b.data == der, "the block back")
    return Ok(())
}

@test fn every_length_round_trips() -> Result[(), Error] {
    for n in 0..size(200) {
        let data = noise(n)
        let text = encode("X", data)?
        let b = decode(text)?
        assert(b.data == data && b.label == "X", f"{n} bytes")
        // Lines of 64 characters, the last one shorter or full.
        let lines = strings.split(text, "\n")
        assert(lines[lines.len() - 1] == "" && lines[0] == "-----BEGIN X-----", "the frame")
        for i in 1..lines.len() - 2 {
            assert(lines[i].len() <= 64 && lines[i].len() > 0, f"{n} bytes: a line of {lines[i].len()}")
            if i + 3 < lines.len() { assert(lines[i].len() == 64, f"{n} bytes: a short line before the last") }
        }
    }
    assert(encode("EMPTY", "")? == "-----BEGIN EMPTY-----\n-----END EMPTY-----\n", "an empty block")
    return Ok(())
}

@test fn several_blocks_and_text_between() -> Result[(), Error] {
    let a = encode("CERTIFICATE", "first")?
    let b = encode("CERTIFICATE", noise(100))?
    let c = encode("PRIVATE KEY", "third")?
    let text = "Subject: someone\n# a comment\n" + a + "\nbetween the blocks\n\n" + strings.replace(b, "\n", "\r\n") + c + "trailing text"
    let all = decode_all(text)?
    assert(all.len() == 3, f"{all.len()} blocks")
    assert(all[0].data == "first" && all[1].data == noise(100) && all[2].data == "third", "the three blocks")
    assert(all[2].label == "PRIVATE KEY", all[2].label)
    assert(decode(text)?.data == "first", "the first block")
    assert(find(text, "PRIVATE KEY")? == Some("third"), "the key of the bundle")
    match find(text, "PUBLIC KEY")? {
        Some(_) => panic("a public key in it")
        None    => { }
    }
    return Ok(())
}

@test fn labels() -> Result[(), Error] {
    for good in ["CERTIFICATE", "RSA PRIVATE KEY", "X509 CRL", "a-b c", "", "X"] {
        assert(decode(encode(good, "d")?)?.label == good, good)
    }
    for bad in [" X", "X ", "A  B", "-X", "X-", "A--B", "A\nB", "A\tB", "caf\xc3\xa9"] {
        match encode(bad, "d") {
            Ok(_)  => panic(f"the label {bad}")
            Err(e) => assert(kind(e) == f"label {bad}", kind(e))
        }
    }
    return Ok(())
}

@test fn malformed_blocks_are_refused() {
    let body = base64.encode(noise(60))  // 80 characters
    let l1 = body[0..64]
    let l2 = body[64..]
    refused("", "no block")
    refused("just text\n", "no block")
    refused("-----BEGIN X----\nAAAA\n-----END X-----\n", "boundary 1")
    refused("-----BEGIN X----- \nAAAA\n-----END X-----\n", "boundary 1")
    refused("-----BEGIN  X-----\nAAAA\n-----END  X-----\n", "boundary 1")
    refused("-----BEGIN X-----\nAAAA\n-----END X----\n", "boundary 3")
    refused("-----BEGIN X-----\nAAAA\n-----END Y-----\n", "mismatch 3 X")
    refused("-----BEGIN X-----\nAAAA\n", "unterminated 1")
    refused("text\n-----BEGIN X-----\nAAAA\n-----BEGIN X-----\nAAAA\n-----END X-----\n", "line 4")
    // The lines of the base64.
    refused(f"-----BEGIN X-----\n{l1}\n\n{l2}\n-----END X-----\n", "line 3")
    refused(f"-----BEGIN X-----\n{l1} \n{l2}\n-----END X-----\n", "line 2")
    refused(f"-----BEGIN X-----\n {l1}\n{l2}\n-----END X-----\n", "line 2")
    refused(f"-----BEGIN X-----\n{l2}\n{l1}\n-----END X-----\n", "line 3")
    refused(f"-----BEGIN X-----\n{body}\n-----END X-----\n", "line 2")
    refused("-----BEGIN X-----\nAA_A\n-----END X-----\n", "line 2")
    refused("-----BEGIN X-----\nAA\tA\n-----END X-----\n", "line 2")
    // Base64 that is no encoding: bad padding, stray bits, a bad length.
    refused("-----BEGIN X-----\nAAA\n-----END X-----\n", "base64 2")
    refused("-----BEGIN X-----\nAA=A\n-----END X-----\n", "base64 2")
    refused("-----BEGIN X-----\nA===\n-----END X-----\n", "base64 2")
    refused("-----BEGIN X-----\nAAAA====\n-----END X-----\n", "base64 2")
    refused("-----BEGIN X-----\nAB==\n-----END X-----\n", "base64 2")
    refused("-----BEGIN X-----\nAAB=\n-----END X-----\n", "base64 2")
    // One bad block spoils the file.
    refused("-----BEGIN X-----\nAAAA\n-----END X-----\n-----BEGIN Y-----\n!\n-----END Y-----\n", "line 5")
    // OpenSSL's legacy encryption of a private key.
    refused("-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-256-CBC,00\n\nAAAA\n-----END RSA PRIVATE KEY-----\n", "legacy 1")
}

@test fn messages() {
    assert(Error.NoBlock.message() == "pem: no BEGIN line", "no block")
    assert(Error.Line(line: 7).message() == "pem: line 7: not a line of base64", "a line")
    assert(Error.Mismatch(line: 3, label: "X").message() == "pem: line 3: the END line does not match BEGIN X", "a mismatch")
}
