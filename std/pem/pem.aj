// PEM, the textual encoding of keys and certificates (RFC 7468): bytes
// in base64 between a `-----BEGIN label-----` and an `-----END
// label-----` line.
//
//   let text = pem.encode("PUBLIC KEY", der)
//   let block = pem.decode(text)?                  // the first block
//   for b in pem.decode_all(bundle)? { ... }       // every block of a file
//
// A file may hold several blocks, a certificate chain or a bundle of
// roots, with text between them, which is ignored. Inside a block the
// reader is strict, and says in which line it stopped: the base64 is
// in lines of 64 characters, the last one shorter or full, with no
// spaces, no blank line and no character outside the alphabet; the
// padding is exactly what the length asks for and the bits it leaves
// unused are zero, so a block has one text and a text one block; the
// END line carries the label of the BEGIN line. Lines end in a line
// feed, with or without a carriage return before it.
//
// What is refused on purpose: the headers of RFC 1421 ("Proc-Type:
// 4,ENCRYPTED" and a "DEK-Info" line), which is how OpenSSL's legacy
// format encrypts a private key under a password. Decoding them here
// would hand back ciphertext as if it were a key. An encrypted
// PKCS #8 key has the label "ENCRYPTED PRIVATE KEY" and no header, and
// decodes like any block; what is in it is the business of the
// package that reads keys.
//
// The package knows nothing about what a label means or what the
// bytes are. `x25519`, `ed25519`, `rsa`, `ecdsa` and `x509` read and
// write their own blocks through it.
import "base64"
import "strings"

/// One block: its label and the bytes it carries.
pub struct Block {
    /// The label of the BEGIN and END lines, such as "CERTIFICATE".
    pub label: string
    /// The bytes, decoded.
    pub data: string
}

/// Why a text is not PEM.
pub enum Error {
    /// There is no BEGIN line in the text.
    NoBlock
    /// The BEGIN or END line at `line` (counted from 1) is malformed:
    /// a label with a character it may not have, or text after the
    /// closing dashes.
    Boundary(line: size)
    /// The block that begins at `line` never ends.
    Unterminated(line: size)
    /// The END line at `line` does not carry the label of its BEGIN
    /// line, which is `label`.
    Mismatch(line: size, label: string)
    /// The line at `line` is not base64 as a block holds it: a
    /// character outside the alphabet, a space, a blank line, a line
    /// longer than 64 characters or a short line that is not the last.
    Line(line: size)
    /// The base64 that ends at `line` is not the encoding of any
    /// bytes: wrong padding, or stray bits under it.
    Base64(line: size)
    /// The block that begins at `line` has the headers of RFC 1421: a
    /// private key encrypted in OpenSSL's legacy format.
    LegacyEncryption(line: size)
    /// A label given to `encode` is not one a BEGIN line may carry.
    Label(label: string)
}

/// The error as one line starting with "pem: ".
pub fn (e: Error) message() -> string {
    return match e {
        NoBlock                => "pem: no BEGIN line"
        Boundary(line)         => f"pem: line {line}: malformed BEGIN or END line"
        Unterminated(line)     => f"pem: line {line}: the block has no END line"
        Mismatch(line, label)  => f"pem: line {line}: the END line does not match BEGIN {label}"
        Line(line)             => f"pem: line {line}: not a line of base64"
        Base64(line)           => f"pem: line {line}: the base64 does not decode"
        LegacyEncryption(line) => f"pem: line {line}: a key encrypted in the legacy format (Proc-Type header) is not supported"
        Label(label)           => f"pem: {label} cannot be a label"
    }
}

// A label is words of printable characters other than '-', joined by
// single spaces or dashes (RFC 7468 §3); it may be empty.
fn valid_label(label: string) -> bool {
    var joined = true
    for i in 0..label.len() {
        let b = label[i]
        if b == ' ' || b == '-' {
            if joined { return false }
            joined = true
        } else if b < 0x21 || b > 0x7E {
            return false
        } else {
            joined = false
        }
    }
    return label.len() == 0 || !joined
}

/// The PEM text of data under a label: the two boundary lines around
/// base64 in lines of 64 characters, every line ended by a line feed.
pub fn encode(label: string, data: string) -> Result[string, Error] {
    if !valid_label(label) { return Err(Error.Label(label: label.copy())) }
    let b64 = base64.encode(data)
    var sb = strbuf()
    sb.push(f"-----BEGIN {label}-----\n")
    var at: size = 0
    while at < b64.len() {
        let end = if at + 64 < b64.len() { at + 64 } else { b64.len() }
        sb.push(b64[at..end])
        sb.push_byte('\n')
        at = end
    }
    sb.push(f"-----END {label}-----\n")
    return Ok(sb.into_string())
}

// The label of a boundary line that starts with `open` ("-----BEGIN "
// or "-----END "): None when the line does not close with five dashes
// or the label is not one.
fn boundary(line: string, open: string) -> Option[string] {
    if !strings.ends_with(line, "-----") || line.len() < open.len() + 5 { return None }
    let label = line[open.len()..line.len() - 5]
    if !valid_label(label) { return None }
    return Some(label.copy())
}

fn is_base64(line: string) -> bool {
    for i in 0..line.len() {
        let b = line[i]
        let ok = (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '+' ||
            b == '/' || b == '='
        if !ok { return false }
    }
    return true
}

/// Every block of the text, in order. Text outside the blocks is
/// ignored; a text without any block is `NoBlock`, and one malformed
/// block is the error for the whole text.
pub fn decode_all(text: string) -> Result[List[Block], Error] {
    var out = List[Block]()
    let lines = strings.split(text, "\n")
    var i: size = 0
    while i < lines.len() {
        let first = strings.trim_suffix(lines[i], "\r")
        i += 1
        if !strings.starts_with(first, "-----BEGIN ") { continue }
        let begin = i
        let label = boundary(first, "-----BEGIN ") or return Err(Error.Boundary(line: begin))
        var body = strbuf()
        var short = false
        var closed = false
        while i < lines.len() {
            let line = strings.trim_suffix(lines[i], "\r")
            i += 1
            if strings.starts_with(line, "-----END ") {
                let end = boundary(line, "-----END ") or return Err(Error.Boundary(line: i))
                if end != label { return Err(Error.Mismatch(line: i, label: label)) }
                closed = true
                break
            }
            // What follows the last line feed of the text is not a line.
            if line.len() == 0 && i == lines.len() { break }
            if strings.contains(line, ":") && body.len() == 0 { return Err(Error.LegacyEncryption(line: begin)) }
            if line.len() == 0 || line.len() > 64 || short || !is_base64(line) { return Err(Error.Line(line: i)) }
            short = line.len() < 64
            body.push(line)
        }
        if !closed { return Err(Error.Unterminated(line: begin)) }
        let b64 = body.into_string()
        let data = base64.decode(b64) or return Err(Error.Base64(line: i - 1))
        // One text per block: stray bits under the padding would give
        // two texts the same bytes.
        if base64.encode(data) != b64 { return Err(Error.Base64(line: i - 1)) }
        out.push(Block{ label: label, data: data })
    }
    if out.len() == 0 { return Err(Error.NoBlock) }
    return Ok(out)
}

/// The first block of the text.
pub fn decode(text: string) -> Result[Block, Error] {
    var all = decode_all(text)?
    return Ok(all.remove(0))
}

/// The bytes of the first block of the text that carries the label,
/// or None when no block does: the certificate of a file that also
/// holds its key, for instance.
pub fn find(text: string, label: string) -> Result[Option[string], Error] {
    let all = decode_all(text)?
    for b in all {
        if b.label == label { return Ok(Some(b.data.copy())) }
    }
    return Ok(None)
}
