// The common shape of authenticated encryption with associated data:
// the errors every AEAD in the library reports, and a value that holds
// one algorithm, so that a program can pick one at run time.
//
//   let a = if fast_aes { aesgcm.algorithm() } else { chacha20poly1305.algorithm() }
//   let sealed = a.seal(key, nonce, plaintext, header)?
//   let plaintext = a.open(key, nonce, sealed, header)?
//
// An AEAD encrypts a plaintext and authenticates it together with
// associated data that travels in the clear, a header for instance.
// `seal` returns the ciphertext followed by a tag, `overhead` bytes
// longer than the plaintext; `open` returns the plaintext only when
// the key, the nonce, the ciphertext, the tag and the associated data
// are all the ones `seal` had, and otherwise the error
// `Authentication` and nothing else.
//
// The algorithms themselves are in their own packages, each with the
// same `seal` and `open` as functions and with a constructor for this
// value: `chacha20poly1305.algorithm()`, `chacha20poly1305.algorithm_x()` for
// XChaCha20-Poly1305, `aesgcm.algorithm()` and `aesgcm.algorithm128()`. Which to
// use, and what each asks of its nonces, is said there. In short: a
// nonce must never be used twice under one key, and XChaCha20-Poly1305
// is the one whose nonces are long enough to be drawn at random.

/// Why a message could not be sealed or opened.
pub enum Error {
    /// The key does not have the length the algorithm takes; `got` is
    /// its length.
    KeyLength(got: size)
    /// The nonce does not have the length the algorithm takes; `got`
    /// is its length.
    NonceLength(got: size)
    /// What was given to `open` is shorter than a tag, so it is not
    /// something `seal` returned; `got` is its length.
    TooShort(got: size)
    /// The message is longer than the algorithm can encrypt under one
    /// key and nonce.
    TooLong
    /// The message is not authentic: the key, the nonce, the
    /// ciphertext, the tag or the associated data is not what it was
    /// when the message was sealed. No plaintext is returned.
    Authentication
}

/// The error as one line.
pub fn (e: Error) message() -> string {
    return match e {
        KeyLength(got)   => f"the key is {got} bytes, which is not a key length of this cipher"
        NonceLength(got) => f"the nonce is {got} bytes, which is not the nonce length of this cipher"
        TooShort(got)    => f"{got} bytes is shorter than an authentication tag"
        TooLong          => "the message is too long for one key and nonce"
        Authentication   => "the message is not authentic"
    }
}

/// One AEAD algorithm: its sizes and its two operations.
pub struct Aead {
    /// The name of the algorithm, such as "ChaCha20-Poly1305".
    pub name: string
    /// The size of a key in bytes.
    pub key_size: size
    /// The size of a nonce in bytes.
    pub nonce_size: size
    /// How many bytes longer than the plaintext a sealed message is:
    /// the size of the tag.
    pub overhead: size
    sealer: fn(string, string, string, string) -> Result[string, Error]
    opener: fn(string, string, string, string) -> Result[string, Error]
}

/// An Aead from its parts, for the package that implements one: `seal`
/// and `open` take the key, the nonce, the text and the associated
/// data, in that order.
pub fn new(
    name: string,
    key_size: size,
    nonce_size: size,
    overhead: size,
    seal: own fn(string, string, string, string) -> Result[string, Error],
    open: own fn(string, string, string, string) -> Result[string, Error],
) -> Aead {
    return Aead{
        name: name.copy(),
        key_size: key_size,
        nonce_size: nonce_size,
        overhead: overhead,
        sealer: seal,
        opener: open,
    }
}

/// The ciphertext of plaintext followed by the tag, which authenticates
/// both the plaintext and aad. The nonce must never be used for
/// another message under the same key.
pub fn (a: Aead) seal(key: string, nonce: string, plaintext: string, aad: string) -> Result[string, Error] {
    return a.sealer(key, nonce, plaintext, aad)
}

/// The plaintext of what `seal` returned, given the same key, nonce
/// and aad; `Authentication` when anything is not as it was.
pub fn (a: Aead) open(key: string, nonce: string, sealed: string, aad: string) -> Result[string, Error] {
    return a.opener(key, nonce, sealed, aad)
}
