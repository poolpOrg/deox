# Post-quantum cryptography: a design sketch

Status: built. Steps 1 to 6 of "How it would be built" are done, and
their *Done* paragraphs say what was built; step 6, the optional
SLH-DSA, was built for #562. It is
written to find out whether ML-KEM (FIPS 203) and ML-DSA (FIPS 204)
can be written in deox under `Secret[T]` (docs/secrets.md), so that
the checker holds them to constant time, and checked against NIST's
own vectors, as the library's other cryptography is checked against
published answers (issue #71).

Issue: [#71](https://github.com/poolpOrg/deox/issues/71).

## Why

A key agreed today by `x25519` or `ecdh`, and recorded by whoever
watched the wire, is read the day a large enough quantum computer
factors the discrete logarithm away. Signatures have longer to wait,
since a forged signature must be made before it is checked, but
whatever has to be trusted for decades (firmware, a root, a document)
has the same problem. NIST published its answers in August 2024:
ML-KEM, a key encapsulation mechanism from Kyber, and ML-DSA, a
signature from Dilithium, both over module lattices; and SLH-DSA, a
signature from SPHINCS+ that rests on hashes alone.

The rest of the world has moved. Chrome, Firefox, Cloudflare and
OpenSSL 3.5 offer X25519MLKEM768 first in a TLS 1.3 handshake, and
OpenSSL 3.5 and later have ML-KEM, ML-DSA and SLH-DSA behind EVP. Go
has `crypto/mlkem` (768 and 1024) in its standard library since 1.24,
written in Go, and negotiates the hybrid in `crypto/tls` by default;
ML-DSA is in its FIPS module. Rust has the RustCrypto `ml-kem` and
`ml-dsa` crates, and `aws-lc-rs` binds AWS-LC's. BoringSSL and AWS-LC
carry their own C; liboqs collects every candidate for experiments.
Python's `cryptography` reaches them through OpenSSL.

A cryptographer looking at deox today finds the classical
algorithms and none of these: `htdocs/personas.html` says so in its
"Not yet a fit" list.

## Where it goes

SPEC §8.2 draws the line: "what is small, fixed and checkable against
published answers is written in the language, and what is large and
attacked through its edge cases is the system's". ML-KEM and ML-DSA
are on the first side. Each is a few hundred lines over SHA-3, with
no parsing of hostile formats beyond fixed-length byte strings, three
parameter sets, and NIST's ACVP vectors to check every one against.
They are exactly the kind of code `Secret[T]` was written for:
straight-line arithmetic on secrets, where the known attacks were
timing ones (KyberSlash, a division by `q` of a secret, in 2024; and
the clang that turned the reference decoding's mask into a branch).

Binding OpenSSL's instead, through `pkey`, would be less code and is
the wrong trade. It needs OpenSSL 3.5, which no LTS distribution
shipped until 2025 and LibreSSL does not have; it makes a program
that only wants a KEM link libcrypto; and it gives up the one thing
deox can offer that the others cannot, a constant-time promise
the compiler checks. OpenSSL remains the reference the tests compare
with.

So: `std/crypto/mlkem` and `std/crypto/mldsa`, in deox, beside
`x25519` and `ed25519`. The hybrid in TLS is OpenSSL's, since `tls`
is OpenSSL's; what `tls` needs is a way to name groups and to say
which one was used. SLH-DSA came later, as step 6.

## The idea

Both packages take the shape of the ones beside them: keys as typed
values made from seeds, bytes in and out as strings at the boundary,
secrets inside, and a doc comment that says what is promised about
time and lists every `declassify`.

```
import "crypto/mlkem"

// The receiver: a key pair from 64 random bytes.
let dk = mlkem.generate768()
let ek = dk.encapsulation_key()
send(ek.bytes())                                    // 1184 bytes

// The sender, with the receiver's encapsulation key.
let ek = mlkem.encapsulation_key768(received)?      // checked, FIPS 203 §7.2
let (secret, ct) = ek.encapsulate()                 // 32 bytes, 1088 bytes
send(ct)

// The receiver again.
let secret = dk.decapsulate(ct)?                    // the same 32 bytes
```

```
import "crypto/mldsa"

let sk = mldsa.generate65()
let pk = sk.public_key()
let sig = sk.sign(msg, "")?                         // hedged; "" is the context
assert(mldsa.verify65(pk.bytes(), msg, sig, ""))
```

### ML-KEM

- **All three parameter sets**, 512, 768 and 1024, as three key types
  each (`DecapsulationKey768`, `EncapsulationKey768`, and so on) over
  one implementation generic over `K: int`, the module's rank. Go
  leaves 512 out; here it costs a type and a table of vectors, and
  ACVP tests it.
- **A decapsulation key is its seed**, `d || z`, 64 bytes, as FIPS 203
  §7.1 allows and the IETF's key formats prefer: `dk.seed()` gives it,
  `mlkem.decapsulation_key768(seed)` takes it. The expanded key of
  FIPS 203 (2400 bytes for 768) is what the key holds in memory, and
  `dk.bytes()` gives it for the protocols that want it, with
  `mlkem.decapsulation_key768_expanded(b)` running the check of §7.3
  (the hash of the encapsulation key inside it).
- **An encapsulation key is checked when it is read**: the modulus
  check of §7.2, that every coefficient decodes below `q`. A key that
  fails is an `Error`, not a panic.
- **Decapsulation never fails on a well-formed ciphertext.** A
  ciphertext of the right length that was tampered with gives the
  implicit rejection key `J(z || c)`, as §6.3 says, picked by a mask;
  `?` is only for a ciphertext of the wrong length.
- **The randomness is `rand`'s.** The deterministic forms that ACVP
  needs, key generation from `(d, z)` and encapsulation from `m`, are
  private functions the package's tests call; only seeds are public.

Inside, a polynomial is `[256]Secret[i16]` for a secret one and
`[256]i16` for the public matrix and keys, in Montgomery form as the
reference implementation and Go's are. The arithmetic is `i16` and
`i32` wrapping forms with Barrett and Montgomery reduction; the NTT is
the reference's, its zetas a table of public constants. What the
checker refuses is what the attacks used:

- **Compression divides by `q`.** `Compress_d(x)` is
  `round(2^d * x / q)`; written with `/` on a secret it is refused
  (§"Division and remainder" of docs/secrets.md), and the fix is the
  multiplication by `floor(2^k / q)` and a shift that the patched
  reference uses. The package's test of every `x` below `q` for every
  `d` holds the two to the same answer.
- **The final selection of decapsulation** compares the re-encrypted
  ciphertext with the one received by `subtle.equal_secrets`, a mask,
  and chooses `K'` or `K̄` with `subtle.choose_secret`; written as
  `if c == c2` it does not compile.
- **Sampling.** `SampleNTT` rejects candidates from SHAKE128 of the
  public `ρ`, and branches on them, which is fine: the matrix is
  public. `SamplePolyCBD` of a secret seed is bit counting, without a
  branch.

### ML-DSA

- **All three parameter sets**, 44, 65 and 87, as with ML-KEM: a
  private key is its 32-byte seed `ξ` (`sk.seed()`,
  `mldsa.private_key65(seed)`), with the expanded encoding of FIPS 204
  §7.2 as `sk.bytes()` for the protocols that want it.
- **Signing is hedged by default**, with 32 fresh random bytes as
  §3.4 recommends, and `sign_deterministic` for the protocols that
  want the same signature twice. Both take the context string of
  §5.2, up to 255 bytes, `""` for none; a longer one is an `Error`.
- **Pure ML-DSA only.** HashML-DSA and the external-μ form are an
  open question below.
- **Verification is public** and takes bytes, like `ed25519.verify`:
  `mldsa.verify65(public, msg, sig, ctx) -> bool`.

Under `Secret[T]` the signing loop is where the care goes. A candidate
`z` is rejected when its norm or that of `r0` is too large, and the
loop runs again: FIPS 204 notes that the decision to reject may be
made public, since a rejected candidate is thrown away. So each
attempt computes both norms by masks and declassifies one bit, the
only `declassify` in the loop; the count of attempts is public, as it
is in every implementation. `Decompose` divides by `2γ2`, and is
written by multiplication and shift for both values of `γ2`, as Go's
is. `MakeHint` is over secrets, and the hints become public with the
signature they are part of.

A private key of ML-DSA-87 holds `s1`, `s2` and `t0` in NTT form, some
23 KiB, and the matrix `A` is 56 KiB more. A task's stack is 256 KiB,
192 KiB of it above the overflow check's margin (SPEC §6.1), and a key
is a value that is passed and copied, so the key keeps its vectors in
`List`s, which `Secret[T]`'s step 4 wipes when they are dropped, and
`A` is not stored at all: it is expanded from `ρ` a row at a time
where it is used, as the reference's low-memory forms do. The cost is
SHAKE128 over `ρ` on every signature, which Go also pays. Key
generation, signing and verification keep their own vectors, and the
row of `A` they are at, in one workspace on the heap, made to its full
size first and wiped before they return, and each row of their work
is a call of its own (#2405). A fast build, which gives every
temporary a stack slot of its own, held up to 200 KiB of them on the
stack before, past a task's 192 KiB with clang; now each operation
goes under 64 KiB deep at every set, with gcc or clang, which
cmd/deox's TestCryptoStackDepth holds, and a release build less.

### SHA-3 over secrets

Both standards feed secrets to SHA-3: ML-KEM's `G(d || k)` and
`J(z || c)` and its PRF, and nearly every call of ML-DSA's `H`.
`std/crypto/sha3` today holds its state in `[25]u64`, so a secret fed
to it must be declassified first, which is the one thing a
`declassify` must not be used for. Keccak-f is xors, ands, nots and
rotations by constants, every one of which `Secret[T]` allows, so the
change is the state's type: `[25]Secret[u64]` and a buffer of
`Secret[u8]`, with secret forms to feed and read it:

```
let mut h = sha3.new512()
h.update_secret(seed[..])                 // []Secret[u8]
let mut out: [64]Secret[u8] = [64]Secret[u8]{}
h.sum_secret_into(&out)

let mut x = sha3.new_shake256()
x.update_secret(key[..])
let mut o = x.xof()
o.read_secret(buf[..])                    // fills a []Secret[u8]
```

The public functions are unchanged and declassify where their output
leaves, once each; `update` of a public string takes it into the
secret state as any public value is taken where a secret is wanted.
The state is then wiped at the end of every scope that held a hasher,
which closes the gap the package's doc admits today ("the state,
which holds the key of a KMAC, is not wiped"). The cost of the wipe is
a 200-byte store per hasher, measured in step 1.

## Hybrid key exchange

In TLS the hybrid is OpenSSL's business: X25519MLKEM768 is a named
group, and OpenSSL 3.5 and later offer it first by default. What `tls`
lacks is a way to choose the groups and to see the outcome:

```
let mut cfg = tls.config()
cfg.groups = ["X25519MLKEM768", "X25519"]   // OpenSSL's names, in order
let conn = tls.dial("example.com:443", cfg)?
println(conn.group())                          // "X25519MLKEM768"
```

`groups` empty means the library's default, as today.
`SSL_CTX_set1_groups_list` takes the list; an unknown name is an
error at `dial` or `listen` with the library's reason, so a program
that demands the hybrid from an OpenSSL older than 3.5 hears so
rather than silently getting X25519. `conn.group()` is
`SSL_group_to_name(SSL_get_negotiated_group())`, both OpenSSL 3.0.

A program that builds its own protocol and wants the hybrid outside
TLS has `mlkem` and `x25519` and an `hkdf`: the combination is three
lines, and which one to offer as a function (the TLS concatenation,
or the CFRG's X-Wing) is an open question.

## Testing

Every table is written by a script, as the others are
(`scripts/crypto_vectors.py`), from published files named with their
commit:

- **ACVP.** The JSON of NIST's ACVP server (`gen-val/json-files`):
  `ML-KEM-keyGen-FIPS203`, `ML-KEM-encapDecap-FIPS203` (encapsulation,
  decapsulation, and the key checks of §7.2 and §7.3),
  `ML-DSA-keyGen-FIPS204`, `ML-DSA-sigGen-FIPS204` (deterministic and
  hedged with the given `rnd`, pure, with contexts) and
  `ML-DSA-sigVer-FIPS204`. Every case of every parameter set the
  packages implement passes; the cases of interfaces they do not
  (HashML-DSA, external μ) are counted and named as skipped.
- **C2SP/CCTV.** The accumulated vectors of ML-KEM, ten thousand
  pseudo-random key generations, encapsulations and decapsulations
  hashed into one SHAKE128 digest, and the "unlucky" vectors that
  reach the rare rejection paths of `SampleNTT`; and for ML-DSA the
  vectors for the rare paths of signing, where they exist.
- **Wycheproof.** Its `mlkem_*` and `mldsa_*` files: malformed keys,
  ciphertexts and signatures, each with the answer it expects.
- **OpenSSL.** Where `openssl` is 3.5 or later, a Go test in
  internal/cgen beside `pubkey_interop_test.go` generates keys on one
  side and uses them on the other, both ways: OpenSSL decapsulates
  what `mlkem` encapsulated and the reverse; OpenSSL verifies what
  `mldsa` signed and the reverse. Older, it skips, saying why, and CI
  installs one that is new enough.
- **Constant time.** `TestSecrets` holds the checker to refusing a
  copy of the decapsulation with `/` in `Compress` and one with the
  final selection as an `if`. `@ct_test` (docs/secrets.md, step 5)
  times decapsulation of valid against tampered ciphertexts, and
  signing of two keys, once that step exists.
- **Speed.** Key generation, encapsulation and decapsulation of
  ML-KEM-768, and signing and verifying of ML-DSA-65, as benchmarks
  against OpenSSL's on the same machine, in bench/RESULTS.md. Portable
  code with no SIMD is not expected to match AVX2 assembly; within a
  factor of two of Go's portable code is the aim.

## Alternatives not taken

- **Bind OpenSSL's, through `pkey`.** Above: a new dependency for a
  small, fixed algorithm, no checked constant time, and no answer on
  older systems.
- **Generate the code** from the reference C or from a verified
  implementation (libcrux's, extracted from F*). It would bring
  proofs, but of the C or Rust it was extracted to, not of deox;
  the checker's rules are the proof here, and vectors the rest.
- **Kyber and Dilithium as submitted.** The round-3 versions differ
  from the standards in their hashing and their encodings, and
  interoperate with nothing deployed; only the FIPS versions.
- **One package, `pq`.** The library names packages by algorithm
  (`x25519`, `ed25519`); `mlkem` and `mldsa` are what Go and OpenSSL
  call them.

## How it would be built

Each step is one pull request, and stands alone with its own tests.

1. **SHA-3 over secrets.** `Sponge` holds `[25]Secret[u64]` and a
   buffer of `Secret[u8]`; `update_secret`, `sum_secret_into`,
   `read_secret` and their kin on `Hasher`, `Shake` and `Output`; the
   public forms unchanged, each declassifying its output once; the
   doc comment's line on wiping replaced by what is now true. Test:
   std/crypto/sha3's vectors pass unchanged; a new test feeds every
   function of the package the same inputs as public and as secret
   bytes, in one piece and split at every boundary of a block, and
   compares the outputs; `TestSecretWipe`'s pattern finds the wipe of
   a local `Hasher`; the benchmarks of `sha3` before and after are in
   the pull request, and a slowdown over 5% is a reason to stop.

   *Done.* `Sponge` and `Output` hold `[25]Secret[u64]` and the
   buffer `[168]Secret[u8]`; `keccak` changed only in its parameter's
   type, and the C made of it is the same, line for line. The secret
   forms are `Hasher.update_secret`, `Hasher.sum_secret_into`,
   `Shake.update_secret` and `Output.read_secret`, which continues the
   same stream as `take`. The public outputs leave through one
   function, `public_lane`, the package's only `declassify`. A local
   hasher, Shake or Output is now wiped where its scope ends, by step
   4 of docs/secrets.md, which is the one change to the code a public
   hash runs: one store of some 200 bytes for each. The package's
   descriptors (`hash`, `hash512`, ...) are `Hasher`s built by a
   function and were static data; for them to stay so, the evaluator
   of docs/consteval.md now makes a `Secret[T]` from a constant or as
   a default and copies it, while an operator on one still leaves the
   value to start-up, since a comparison of secrets is a mask.
   Tests: sha3's vectors unchanged; `secret_bytes_hash_as_public_ones`
   and `secret_bytes_through_a_shake` in sha3_test.dx, every hash and
   both SHAKEs fed secret, public and mixed at both sides of every
   block boundary, read in secret and public pieces, and a cSHAKE;
   `TestSecretHasher` (internal/cgen/secret_test.go) finds the wipe of
   a local Hasher and Shake under both backends, holds `sha3.hash` to
   static data, and runs the digests; `TestEvalSecrets` in
   internal/checker holds the evaluator to the line above. The
   benchmarks could not be measured to 5% while this was built (load
   averages of 150 to 240); a release build hashing 64 KiB, run six
   times each way, interleaved, gave medians of 190 µs before and
   after.
2. **ML-KEM.** `std/crypto/mlkem`, all three parameter sets, as above,
   with `scripts/crypto_vectors.py pq` writing
   `vectors_test.dx` from ACVP, CCTV and Wycheproof. Test: every
   vector; `Compress` and `Decompress` against exact rationals for
   every input; the OpenSSL interop test; `TestSecrets` refusing the
   two broken copies; the benchmarks.

   *Done.* `std/crypto/mlkem` holds the three sets as
   `DecapsulationKey512`, `768` and `1024` and their
   `EncapsulationKey`s (sets.dx), over `Ek[K]` and `Dk[K]`, generic over
   the rank, in mlkem.dx; what takes randomness is in mlkem_rand.dx, as
   `x25519` keeps its own. The field follows Go's crypto/mlkem rather
   than the reference's Montgomery form: coefficients are `Secret[u16]`
   in [0, q), reduced by a conditional subtraction made of the top bit
   of a wrapped difference, and by Barrett's multiplication by 5039
   and a shift by 24, which is also how `compress` divides by q. The
   public parts, t̂ and the matrix Â, are `[256]u16`, and an
   encapsulation key keeps Â expanded so that each encapsulation does
   not sample it again; a decapsulation key is wiped where its scope
   ends, since it holds nothing to drop. `seed()` is an `Option`: a
   key read from its expanded form has none. Reading the expanded form
   checks the encapsulation key inside it for the modulus too, which
   §7.3 does not ask and nothing valid fails. The package declassifies
   at three places: ρ and t̂ in key generation, the public key, and
   `reveal`, for what leaves as a string. `sha3.Shake` gained `update_bytes`, which `Hasher` had.
   `scripts/crypto_vectors.py pq` (scripts/pq_vectors.py) writes the
   tables, 1.5 MB though the files are ten: an output is kept as its
   SHA3-256, and an input that another case computes (a seed's key, a
   key with coefficients raised by q, a message's ciphertext, one with
   a byte changed) as what it is computed from. Every case of ACVP's
   keyGen and encapDecap files passes for the three sets, every case of
   Wycheproof's `mlkem_*` files (key generation, encapsulation with its
   malformed keys, decapsulation with its malformed ciphertexts and
   seeds, and expanded keys), and CCTV's modulus and strcmp vectors.
   CCTV's unlucky and accumulated vectors were made for the draft of
   FIPS 203, whose key generation hashed d without the rank, and are
   not used; Go's accumulated vectors stand in: a hundred rounds in
   mlkem_test.dx for ML-KEM-768, against the hash Go's test publishes,
   and for 1024 against Go's own run, and ten thousand of each in
   `TestMLKEMAccumulated` (internal/testrun), against Go's crypto/mlkem
   computed beside it. Wycheproof's seeds whose matrix needs many
   rejections take the place of the unlucky ones. Tests besides:
   `compression_is_exact` holds `Compress_d` and `Decompress_d` to
   exact rationals for every input and every d; the field against the
   integers; the NTT's tables, its round trip and its product against
   schoolbook multiplication in the ring; the public API and its
   messages. `TestMLKEMOpenSSL` (internal/cgen) checks the keys of
   openssl's seed, decapsulates openssl's ciphertext, hands openssl our
   seed as PKCS #8 and has it decapsulate ours, at each set; it needs
   OpenSSL 3.5, and CI's Ubuntu has 3.0, so the cgen job allows its
   skip and it runs on macOS's Homebrew OpenSSL. `TestSecretsMLKEM`
   (internal/checker) checks the package clean, and a copy with
   compression as a division by q and a copy that picks the result
   with an `if` each refused with the one error. The benchmarks are in
   bench/RESULTS.md: on a machine at a load of 90 to 140, ML-KEM-768
   took 237, 135 and 283 µs to make a key, encapsulate and
   decapsulate, against OpenSSL's 76, 49 and 77 and Go's 187, 591 and
   653.
3. **ML-DSA.** `std/crypto/mldsa`, all three parameter sets, pure,
   hedged and deterministic, with contexts. Test: every ACVP vector of
   the pure interface; Wycheproof's; the OpenSSL interop test both
   ways; a test that signing in a spawned task with the default stack
   succeeds for ML-DSA-87; the benchmarks.

   *Done.* `std/crypto/mldsa` holds the three sets as `PrivateKey44`,
   `65` and `87` and their `PublicKey`s (sets.dx), over `Sk[K, L]` and
   `Pk[K, L]`, generic over the matrix's dimensions, in mldsa.dx; what
   takes randomness, key generation from `rand` and hedged signing, is
   in mldsa_rand.dx. Coefficients are `Secret[u32]` in [0, q),
   multiplied by Montgomery reduction with one operand in Montgomery
   form: the zetas, the key's vectors and the mask y, so that a product
   with the plain matrix or challenge comes out plain. The public key
   keeps its bytes and reads t1 from them where it verifies; the
   private key keeps ŝ1, ŝ2 and t̂0 in `List`s and its expanded bytes,
   and neither keeps Â, which is sampled an entry at a time where it is
   used. Signing computes its four checks on every candidate as masks
   and declassifies one bit, `accepted`; the challenge is secret until
   then, so SampleInBall finds the coefficient it moves by reading
   every place below i under a mask, and like the sampler of s1 and s2
   it declassifies only whether a byte is rejected (`rejected`), which
   FIPS 204 lets be known. Decompose is the reference's multiplication
   and shift for each γ2. Reading an expanded key recomputes t from s1
   and s2 and refuses it, `PrivateKey`, when s1 or s2 is out of range
   or t0 or tr is not what they give, which the standard does not ask
   and Wycheproof's malformed keys need. Verification runs on the same
   arithmetic and declassifies its answer, so the package's
   `declassify` calls are in eight functions, which its doc comment
   names. `scripts/crypto_vectors.py mldsa` (scripts/mldsa_vectors.py)
   writes the tables. They are 2.9 MB, though ACVP's files are 25: an
   output is kept as its SHA3-256; an ACVP private key as ρ, K, s1 and
   s2, from which the test computes t0, tr and the public key, checked
   against their hashes; a valid signature of sigVer as the
   deterministic signature it is; a Wycheproof expanded key as its seed,
   with the bytes that differ; and messages, which nothing computes, in
   base64, which is most of the size. Wycheproof's verification files
   would have been 2.3 MB more, of signatures made by hand, and need
   only the public `verify`: `TestWycheproofMLDSA` (internal/cgen) runs
   them from the directory CI fetches, and the ledger counts them by
   name.
   Signing and verifying from μ, the external μ form, are private
   functions (`sign_mu`, `verify_mu`) that the internal forms call, so
   that the vectors of that form run although the package does not
   offer it. Every case of ACVP's keyGen, sigGen and sigVer files but
   HashML-DSA's passes, external, internal and from μ, deterministic and
   hedged, for the three sets; the 135 cases of HashML-DSA are counted
   as not run in the tables' comment. Every case of Wycheproof's
   `mldsa_*` files, at the commit CI fetches, passes: signing from seeds
   and from expanded keys, NIST's vectors for each path of rejection
   given by μ, seeds, keys and contexts of the wrong length or out of
   range, and the 631 cases of verification, with modified signatures,
   z at the edge of its norm, hints out of order or past ω, and keys of
   the wrong length. Tests besides: the field against the
   integers; the zetas; the NTT's round trip and its product against
   schoolbook multiplication in the ring; Decompose and Power2Round
   against their definitions at every place r1 changes; UseHint of
   MakeHint recovering the high bits (Lemma 1); challenges with τ
   coefficients of ±1; the public API and its messages; and
   `signing_in_a_task`, ML-DSA-87 signing in a spawned task on the
   default stack. `TestMLDSAOpenSSL` (internal/cgen) checks the keys of
   openssl's seed, verifies openssl's signature, matches its
   deterministic one byte for byte, and hands openssl our seed as
   PKCS #8 and has it verify our signature, at each set, all in a
   context; like ML-KEM's it needs OpenSSL 3.5 and runs on macOS.
   `TestSecretsMLDSA` (internal/checker) checks the package clean, and
   a copy with Decompose as a division and a copy that keeps a
   candidate by an `if` on its mask each refused with the one error.
   The benchmarks are in bench/RESULTS.md: at a load of 80 to 115,
   ML-DSA-65 took 263, 2301 and 234 µs to make a key, sign and verify,
   against OpenSSL's 184, 1054 and 199. Go's ML-DSA is internal to its
   FIPS module and was not measured.
4. **TLS groups.** `Config.groups` and `Conn.group()` in
   std/crypto/tls. Test: a handshake between `tls.dial` and
   `openssl s_server -groups X25519MLKEM768`, and between `tls.listen`
   and `openssl s_client`, that negotiates the hybrid and says so;
   one where the lists share nothing and the handshake fails with the
   library's reason; an unknown name refused at `dial`. Skipped below
   OpenSSL 3.5, saying why.

   *Done.* `Config.groups` is a `List[string]` of OpenSSL's names,
   joined by colons for `SSL_CTX_set1_groups_list` (the control 92 of
   `SSL_CTX_ctrl`) when the Config is made into a Context, so `dial`,
   `client_context` and `listen` refuse a name the library does not
   know with a `Config` error naming the list, before anything is
   sent; a name with a colon or a NUL in it, which would split the
   list, is refused before the library sees it. OpenSSL 3 queues no
   reason for an unknown group, so the error carries one only where a
   library does. Empty is the library's default. `Conn.group()` is
   `SSL_group_to_name` of `SSL_get_negotiated_group` (the control
   134 of `SSL_ctrl`), both OpenSSL 3.0: the library's name, which is
   "X25519MLKEM768" for the hybrid but "x25519" and "secp384r1" for
   the classic groups, in lower case where `groups` takes either, as
   the doc comment says; "" before the handshake, without asking the
   library, since OpenSSL 3.0 reads a session that is not there yet
   (CI's arm64 runner found it). Tests in
   std/crypto/tls/tls_test.dx: `the_group_asked_for_is_used`, both
   ends this package on any OpenSSL 3, each preferring a different
   group of the two they share, and none before a handshake;
   `negotiates_the_hybrid_with_openssl_s_server` and
   `negotiates_the_hybrid_with_openssl_s_client`, which see
   X25519MLKEM768 from the client's side and from the server's;
   `groups_that_share_nothing_fail`, a client that offers only
   secp384r1 to an `s_server -groups X25519MLKEM768`, refused with the
   library's error queue; and `unknown_groups_are_refused` at `dial`,
   at `listen` and for a colon. The three that need the hybrid skip,
   saying which of the library and the command lacks it, below OpenSSL
   3.5, as Ubuntu 24.04's 3.0 does in CI; they run on macOS against
   Homebrew's.
5. **Timing tests.** Once `@ct_test` exists (docs/secrets.md, step 5):
   decapsulation of valid against tampered ciphertexts, and one
   attempt at a signature, with ρ and μ fixed and K, s1 and s2 from
   the input, each a `@ct_test` that passes under both backends at the
   release level. Signing as a whole is not timed: how many attempts
   it makes depends on the key and the message, as FIPS 204 lets it,
   and a test of two keys would measure that. For an attempt to be
   constant time, SampleInBall first reads a fixed two blocks of
   SHAKE256 under masks, and makes public only whether they held the
   challenge, in place of a public bit for each rejected byte; its
   cost is measured. (Settled on #71.)

   *Done.* `sample_in_ball` reads two blocks, 272 bytes, and treats
   every byte after the signs alike: whether it is taken is the mask
   `i < 256 & j <= i`, with i the next place to fill now a secret, and
   the two places it reads and writes are found by reading all 256
   under masks. Only whether the two blocks held the challenge is made
   public, through `rejected`, and a third is read when not, which
   needs more than 200 of 264 bytes rejected (a probability below
   2^-200). Verification's c̃ is public, so it samples with
   `sample_in_ball_public`, the algorithm as FIPS 204 writes it, which
   `challenges_agree` holds to the masked one over 600 c̃ of the three
   lengths. Signing's loop is split: `attempt` computes a candidate
   into a `Candidate` and returns the mask of its four checks, and
   `sign_mu` declassifies it, as before, and encodes. Tests:
   `decapsulation_takes_the_same_time` in mlkem_test.dx, `@ct_test(1088)`,
   decapsulates under a fixed ML-KEM-768 key its own ciphertext xored
   with the input, so zeros leave it valid and random bytes tamper with
   it; `an_attempt_takes_the_same_time` in mldsa_test.dx,
   `@ct_test(2848)`, makes an ML-DSA-65 key of a fixed ρ and of K, s1
   and s2 from the input (the low three bits of a byte for each
   coefficient), and runs one attempt for a fixed μ. Under `deox test
   -ct -cttime=10s` both pass in both backends: |t| of 1.2 and 0.6
   with the C backend, 0.3 and 0.1 with LLVM's, against the runner's
   10. They catch only what is large on a machine as loaded as this
   one was (load averages of 80 to 140): the attempt with the old
   sampler, a public bit for each rejected byte, also passed (|t| 0.9),
   and one with an early return once z failed its bound reached 3.0 in
   ten seconds and 5.0 in sixty, short of 10. The cost, from `deox test
   -bench` of main's package and this one interleaved three times:
   signing ML-DSA-65 took a median of 1735 µs before and 3629 after,
   roughly twice, the masked sampler reading 264 bytes over 256 places
   twice for each in place of some 70 bytes over i; verification,
   which keeps the sampler with branches, is unchanged by construction,
   and its runs were too noisy at that load to show more.

   *Reduction hardening (#1817).* The timing finding of 2026-12-15
   affected Clang builds on both backends: generic functions also pass
   through the C unit under LLVM. Scalar `reduce_once` expressed a
   conditional subtraction as a top-bit multiply. Clang 23's x86-64
   output folded it into a conditional move on the secret. It now forms
   a full-width mask, passes it through the existing `subtle.barrier`,
   and adds `mask & q`. The arithmetic and public API are unchanged.
   `TestSecretNoBranch` reads this actual library body and checks the
   C and LLVM output for amd64 and arm64; removing the barriers is the
   existing positive control. Its assembly reader also accepts native
   Darwin GCC's symbol prefix.

   The controlled comparison on 2026-12-16 used the same original
   signing-attempt harness on the x86-64 lab, with Clang 18.1.3 and GCC
   13.3.0, three ten-second runs per build. Before the change, C/Clang
   failed three of three runs (|t| 10.1, 10.1, 10.2), LLVM two of three
   (5.6, 10.1, 10.0), and C/GCC passed all three (0.7, 0.2, 0.1).
   Changing only the reduction made all nine pass: C/Clang 0.9, 0.7,
   1.2; LLVM 0.0, 1.4, 0.3; C/GCC 1.5, 1.7, 1.3. The load average
   before each run was below 1.5. These measurements are
   [recorded before](https://github.com/poolpOrg/deox/actions/runs/49816101833)
   and [after](https://github.com/poolpOrg/deox/actions/runs/49817855124).

   The native tests now measure key construction separately from a
   signing attempt, using one shared setup with fixed public rho and
   variable private K, s1 and s2. This prevents the attempt's longer
   runtime from diluting a construction regression. Functional tests
   retain ACVP and Wycheproof coverage. A
   [final quiet matrix on 2026-12-19](https://github.com/poolpOrg/deox/actions/runs/50419138829)
   ran both native timing tests three times under C/Clang, C/GCC and
   LLVM, with native CPU dispatch and with AVX2 disabled: all 36 runs
   passed, the largest |t| 1.89. Statistical passes and assembly
   checks are bounded evidence for these builds and inputs, not a proof
   of constant time on every CPU. CI checks the assembly and functional
   behavior; timing verdicts require a quiet machine.

   *ML-KEM's reduction (#1862).* ML-KEM reduced with the same
   top-bit multiply, and `TestSecretNoBranch` found Clang, on amd64
   and arm64 and both backends, folding it into a select on the
   secret (`cmov`, `csel`); GCC did not (corrected on #1862),
   although its timing tests, three of them added by #1872 to vary
   the key, the seed and the message, read clean on 2026-12-20. Its
   scalar `reduce_once` now takes the barrier as ML-DSA's does.
   That alone stopped the compilers vectorizing the
   per-coefficient loops it sat in and cost up to 16% of encapsulation's
   instructions under LLVM, so those loops, sampling's, `add_to`, and
   encryption's and decryption's sums, reduce on `lanes.dx`'s eight
   lanes instead, as the NTT does. The guard reads the lanes'
   reduction too and holds it with vectors and as scalars
   (`DX_SIMD_PORTABLE`). `compress` had the same kind of select,
   which the guard did not see until it knew `cinc`, the name arm64's
   conditional increment is printed under: Clang and the LLVM backend
   made its two rounding fix-ups a compare and a `cinc` on the secret
   remainder on arm64 (#1938), and each bit now takes the barrier
   too, at no measurable cost on amd64, where it was counted.
6. **SLH-DSA (optional).** FIPS 205 over `sha3` and `sha256`, the
   twelve parameter sets or the few a protocol names. It is hashes
   alone and needs little of `Secret[T]` beyond step 1; it waits for
   someone who needs a signature whose security does not rest on
   lattices.

   *Done* (#562). `std/crypto/slhdsa` has the twelve sets: the
   keys, `slh_sign` with a context, hedged (`sign`) or deterministic
   (`sign_deterministic`), `slh_verify`, and the internal functions
   NIST's tests call. Everything from SK.seed and SK.prf is
   `Secret[u8]` until it leaves as a signature's or a key's bytes. The
   SHAKE sets use `sha3`'s secret sponge; the SHA2 sets, the package's
   own SHA-256 and SHA-512 over secret words (sha2.dx), checked against
   std's, with HMAC for PRF_msg. A WOTS+ chain's length is the digit it
   signs, which is public, as the tree indices are. The package
   declassifies in six places: the bytes that leave, the digest whose
   indices pick the trees, and the verify answer. `keygen`, FORS's
   signing, an XMSS signature (WOTS+ and its authentication path) over
   a fixed node and leaf with SK.seed the secret, and PRF_msg over a
   fixed message with SK.prf the secret are `@ct_test`s, each on
   SHAKE-128f and SHA2-128f (#1783). A whole signature is not: its time
   follows the digest R picks and each layer's WOTS+ digits, derived
   from SK.seed and public in the signature, so a zero seed and a
   random one take different times by design. `sign_with`'s own body
   reads only public values and those steps' outputs.
   `scripts/crypto_vectors.py slhdsa`
   (scripts/slhdsa_vectors.py) writes the tables from ACVP's keyGen,
   sigGen and sigVer, 260 KB of 69 MB, as a sample: a test build takes
   most of a second to sign with a fast set and seconds with a small
   one, and a sample of 2.1 MB took thirteen minutes, twice in CI. It
   keeps every key generation of the fast sets and one of each 128s
   set; of each fast set, the sigGen case with the shortest message of
   each interface and form of signing, and the first valid and one
   changed sigVer case of each interface, the change differing from
   one to the next. HashSLH-DSA is not implemented. A signature made is
   kept as its SHA3-256. A signature to verify is made again by the
   test, from its key, its message and its randomness, and kept as the
   bytes that differ, with its hash; the script finds those bytes with
   a plain FIPS 205 of its own, which reproduces ACVP's signature of
   one sigGen case of every set. Where sigVer changes the message, the
   signature is that of a message the file does not give, kept in full
   for the 128f sets. The small sets sign in the package's own round
   trips. The package's tests take about 50 seconds in a test build.

## Open questions

- **Secrets at the boundary.** The shared secret of `decapsulate` and
  the seeds of `seed()` leave as strings, declassified, as
  `x25519.agree` returns a string today. When docs/secrets.md's step
  7 settles how a migrated package hands a secret to its caller (a
  `[32]Secret[u8]` that `hkdf` takes, say), both packages follow; the
  functions here are written so that only their last line changes.
- **A hybrid KEM outside TLS.** Whether `mlkem` offers the
  combination as a function, and which: the concatenation of
  X25519MLKEM768 as TLS uses it, or X-Wing, the CFRG's KEM that hashes
  both secrets with the ciphertext and is what new protocols are being
  told to use. Neither blocks a step above.
- **HashML-DSA and external μ.** FIPS 204 §5.4 signs a digest of the
  message, with the hash's OID bound in; the IETF's certificate
  profiles prefer pure ML-DSA, and external μ (the hash of the key and
  message computed elsewhere, as an HSM is given it) is what large
  messages use instead. Leaving both out until a user names one is the
  proposal.
- **Key formats.** PKCS #8 and SubjectPublicKeyInfo for both, as the
  LAMPS documents define them (the seed form of a private key, the
  expanded form, or both), as `ed25519` reads and writes RFC 8410's.
  It needs only DER, which the library writes in the language, and is
  a step after 3 if wanted; certificates signed with ML-DSA are
  `x509`'s, and so OpenSSL's.
- **ML-KEM-512.** Included above because it is free; if nothing ever
  uses it, it is three types and a table to maintain.

## HPKE's post-quantum suites

`std/crypto/hpke` (#562) has RFC 9180's suites and, besides, the
KEMs ML-KEM-512, ML-KEM-768 and ML-KEM-1024 (0x0040 to 0x0042) and
MLKEM768-X25519 (0x647a) and the one-stage KDFs SHAKE128 (0x0010)
and SHAKE256 (0x0011) of draft-ietf-hpke-pq-05. These are drafts, not
RFCs, and may change before they are: a key or a message of these
suites is what the revisions below make, and a later version of the
package that follows a later revision may not read it. What it follows:

- draft-ietf-hpke-pq-05, for the KEMs' place in HPKE: the hybrid's
  DeriveKeyPair, a 32-byte seed from SHAKE256's LabeledDerive whatever
  the suite's KDF, and the encapsulation's 64 bytes of randomness;
  ML-KEM's (its 3), the 64-byte decapsulation key in the seed format,
  d and z, from the same LabeledDerive, and its encapsulation, FIPS
  203's Encaps_internal of 32 bytes of randomness as m; and the KDFs'
  identifiers. It gives these KEMs no auth modes (its 7.2), so with
  them a sender's key is `NoAuth`: the base and psk modes only.
- draft-ietf-hpke-hpke-03, the revision of HPKE that draft builds on,
  for LabeledDerive, lengthPrefixed and the one-stage key schedule and
  export (CombineSecrets_OneStage, Export_OneStage). Its two-stage key
  schedule is RFC 9180's.
- draft-irtf-cfrg-concrete-hybrid-kems-03 (4.2) and
  draft-irtf-cfrg-hybrid-kems-12 (5.5, and appendix A for the
  derandomized encapsulation), for the KEM: ML-KEM-768 and X25519 in
  the CG framework, the seed through SHAKE256 to ML-KEM's d and z and
  X25519's scalar, and SHA3-256 over ss_PQ, ss_T, ct_T, ek_T and the
  label `\.//^\` to combine, which is X-Wing. Nothing is refused on
  decapsulation: a tampered ciphertext gives ML-KEM's implicit
  rejection secret, and that goes into the combination.

`mlkem` gained `encapsulate_derand`, ML-KEM.Encaps_internal of a given
m, which the hybrid's encapsulation calls and which every ACVP
encapsulation case of `mlkem`'s tables now also goes through.
`scripts/crypto_vectors.py hpke` reads the draft's test-vectors.json
(github.com/hpkewg/hpke-pq at its tag draft-ietf-hpke-pq-05,
6433c8fce0b8) beside RFC 9180's: the six vectors of what the package
has, ML-KEM-512 and ML-KEM-768 under HKDF-SHA256, ML-KEM-1024 under
HKDF-SHA384, MLKEM768-X25519 under HKDF-SHA256 and under SHAKE256 and
DHKEM(P-256) under SHAKE128, each derived, encapsulated, scheduled,
sealed and opened at its ten sequence numbers and exported five
times; the draft's seven others (the P-256 and P-384 hybrids,
TurboSHAKE) are counted as not run. It also reads Wycheproof's twelve
hpke_ files (at the commit the CI pins, 65ca494727a5), every case:
DHKEM(X25519) and the three ML-KEMs, under HKDF-SHA256, HKDF-SHA384
(which the package gained for them), HKDF-SHA512, AES-GCM and
ChaCha20-Poly1305; decryption, with tampered encs, tags and
ciphertexts and ML-KEM's implicit rejection; encapsulation to bad
keys (small order, FIPS 203's modulus check, wrong lengths); and
sequences of messages opened out of order, replayed, retried after a
failure, and 257 long. 367 cases: 153 valid, 200 invalid and 14
acceptable, which the package takes, as RFC 9180 read to the letter
does (info of 1024 bytes, an X25519 key with bit 255 set, a point on
the twist); hpke's wycheproof_test.dx says so case by case. The hybrid's recipient is
a `@ct_test` over the enc it is given, as `mlkem`'s decapsulation is:
|t| of 0.5 in fifteen seconds.
