# The threat model of std/crypto

This is the page an auditor of the standard library's cryptography
starts from (docs/assurance.md, piece 5). It says what the packages
defend against, what they hold secret, what each promises, what the
evidence for each promise is, what they trust, and what the evidence
does not cover. It describes the tree as it is: a change to a promise,
a test or a gap changes this page in the same pull request.

No audit has been done. Nothing here is a claim that the code is
correct; it is what the tests show and where they stop.

## The adversary

In scope:

- **A remote adversary** who sends inputs and measures how long the
  answers take, over a network, as many times as they like: forged
  tags, wrong passwords, chosen points and ciphertexts.
- **A local, unprivileged adversary** on the same machine, sharing
  caches and branch predictors with the process: the attacks that
  follow a secret through a branch or through an address in memory.

Out of scope:

- Physical access: power and electromagnetic analysis, fault
  injection, cold boot.
- Speculative execution beyond what branch-free code gives for free.
  No package has speculation barriers.
- A process that can read this one's memory, a debugger or a core
  file. The wipe of docs/secrets.md narrows what such a reader finds,
  and does not keep it out. A moved secret is wiped where it was at
  once (docs/secrets.md, step 12); a copy the C compiler made on its own
  (at `-O0`, or clang's at `-O2`) may stay in the holder's frame until
  the holder returns, where the scrub wipes it.

## What is secret

Secret: keys, the nonces that must be (ECDSA's are libcrypto's),
plaintexts, passwords, and the state derived from them, such as round
keys, hash states over a key and the limbs of a scalar.

Not secret: lengths (docs/secrets.md, "Secret lengths": a comparison of
two strings of different lengths answers at once), public keys,
ciphertexts, tags once computed, signatures, the parameters of a
password hash, and which of two values a protocol made public.

## The packages

Each package is written in the language or binds the system's
libcrypto (OpenSSL 3, or a library with its API). For the second kind
the promises are libcrypto's; the package is the glue, and the glue is
responsible for what crosses it: freeing each handle once, never
reading past a buffer libcrypto filled, clearing libcrypto's error
queue, and refusing what libcrypto would read leniently.

In the language: `aes`, `aesgcm`, `aesgcmsiv`, `aeskw`, `argon2`,
`bcrypt`, `blake2`, `blake3`, `chacha20`, `chacha20poly1305`,
`curve25519`, `ed25519`, `hkdf`, `hmac`, `md5`, `mldsa`, `mlkem`,
`password`, `pbkdf2`, `poly1305`, `scrypt`, `sha1`, `sha256`, `sha3`,
`sha512`, `subtle` and `x25519`. `aead` is the interface the AEADs share. `rand` reads the
operating system's generator.

Over libcrypto: `pkey`, the keys and signatures of every algorithm
libcrypto has, and over it `ecdh`, `ecdsa` and `rsa`; `x509`, whose
certificates libcrypto parses and verifies; `tls`, which is libssl.
`md5` and `sha1` are for the formats that still need them, not for new
designs, and promise nothing about time.

The promises of constant time are made for amd64 and arm64, under both
backends, at the release level. On wasi a 128-bit multiply is a call
of a compiler helper and the engine promises nothing about time, so the
wasi target keeps the checker's rules (docs/secrets.md) and makes no
promise about the machine.

## The promises of constant time

Each function below says in its doc comment that its time does not
depend on its secrets. Each is called by the timing tests named, which
`deox test -ct` times (docs/secrets.md, step 5): Welch's t of the
times of zeros and of a fixed pattern, each against random bytes,
which fails when either |t| is above 10.
`TestCtCoverage` (internal/doc) reads this table: a promise in a doc
comment that is not here, a row whose function no longer promises,
and a test that does not exist or does not call the function each
fail it. The last column names, for each test in its order, the
function's parameter (or receiver) the test varies, and
`TestCtCoverage` fails a test that does not pass its input on to that
parameter: a test that fixes the input a promise is about and varies
another is not that promise's test (#1862, #1866). It checks each test
against the input named beside it, not that every input a promise
names has a test: which inputs a promise covers is still read from its
doc comment, and the column makes that reading visible.

| Package | Function | Timing tests | What each varies |
|---|---|---|---|
| `crypto/aesgcm` | `open` | `open_refuses_a_forgery_in_the_same_time` | `sealed` |
| `crypto/aesgcm` | `Cipher.open` | `a_cipher_refuses_a_forgery_in_the_same_time` | `sealed` |
| `crypto/aesgcm` | `Cipher.open_to` | `a_cipher_refuses_a_forgery_into_out_in_the_same_time` | `sealed` |
| `crypto/aesgcmsiv` | `open` | `open_refuses_a_forgery_in_the_same_time` | `sealed` |
| `crypto/aesgcmsiv` | `Cipher.open` | `a_cipher_refuses_a_forgery_in_the_same_time` | `sealed` |
| `crypto/aeskw` | `wrap` | `wrap_takes_the_same_time_whatever_the_key` | `key` |
| `crypto/aeskw` | `unwrap` | `unwrap_takes_the_same_time_whatever_the_input` | `wrapped` |
| `crypto/aeskw` | `wrap_pad` | `wrap_pad_takes_the_same_time_whatever_the_secret` | `secret` |
| `crypto/aeskw` | `unwrap_pad` | `unwrap_pad_takes_the_same_time_whatever_the_input` | `wrapped` |
| `crypto/bcrypt` | `verify` | `verify_takes_the_same_time_whatever_the_password` | `password` |
| `crypto/chacha20poly1305` | `open` | `open_refuses_a_forgery_in_the_same_time` | `sealed` |
| `crypto/curve25519` | `x25519` | `x25519_takes_the_same_time_whatever_the_scalar`, `x25519_takes_the_same_time_whatever_the_point` | `scalar`, `u` |
| `crypto/curve25519` | `x25519_base` | `x25519_base_takes_the_same_time` | `scalar` |
| `crypto/curve25519` | `scalar_reduce` | `base_mul_takes_the_same_time`, `scalar_mul_add_takes_the_same_time` | `wide`, `wide` |
| `crypto/curve25519` | `scalar_mul_add` | `scalar_mul_add_takes_the_same_time` | `a` |
| `crypto/curve25519` | `base_mul` | `base_mul_takes_the_same_time` | `s` |
| `crypto/curve25519` | `Scalar.bytes` | `base_mul_takes_the_same_time` | `s` |
| `crypto/curve25519` | `Point.plus` | `plus_takes_the_same_time` | `p` |
| `crypto/curve25519` | `Point.encode` | `base_mul_takes_the_same_time` | `p` |
| `crypto/curve448` | `x448` | `x448_takes_the_same_time_whatever_the_scalar`, `x448_takes_the_same_time_whatever_the_point` | `scalar`, `u` |
| `crypto/curve448` | `x448_base` | `x448_base_takes_the_same_time` | `scalar` |
| `crypto/curve448` | `scalar_reduce` | `base_mul_takes_the_same_time`, `scalar_mul_add_takes_the_same_time` | `wide`, `wide` |
| `crypto/curve448` | `scalar_reduce57` | `scalar_reduce57_takes_the_same_time` | `b` |
| `crypto/curve448` | `scalar_mul_add` | `scalar_mul_add_takes_the_same_time` | `a` |
| `crypto/curve448` | `base_mul` | `base_mul_takes_the_same_time` | `s` |
| `crypto/curve448` | `Scalar.bytes` | `base_mul_takes_the_same_time` | `s` |
| `crypto/curve448` | `Point.encode` | `base_mul_takes_the_same_time` | `p` |
| `crypto/ed25519` | `public_key` | `public_key_takes_the_same_time` | `private` |
| `crypto/ed25519` | `sign` | `sign_takes_the_same_time_whatever_the_seed`, `sign_takes_the_same_time_whatever_the_message` | `private`, `msg` |
| `crypto/ed25519` | `Signer.sign` | `a_signer_signs_in_the_same_time_whatever_the_message` | `msg` |
| `crypto/ed448` | `public_key` | `public_key_takes_the_same_time` | `seed` |
| `crypto/ed448` | `sign` | `sign_takes_the_same_time_whatever_the_seed`, `sign_takes_the_same_time_whatever_the_message` | `seed`, `msg` |
| `crypto/hmac` | `verify` | `verify_takes_the_same_time_wherever_the_tag_differs` | `tag` |
| `crypto/hmac` | `Mac.verify` | `a_mac_verifies_in_the_same_time_wherever_the_tag_differs` | `tag` |
| `crypto/hmac` | `equal` | `equal_takes_the_same_time_wherever_the_tags_differ` | `a` |
| `crypto/password` | `verify` | `argon2id_verifies_in_the_same_time_whatever_the_password`, `scrypt_verifies_in_the_same_time_whatever_the_password`, `bcrypt_verifies_in_the_same_time_whatever_the_password`, `pbkdf2_verifies_in_the_same_time_whatever_the_password` | `pw`, `pw`, `pw`, `pw` |
| `crypto/poly1305` | `verify` | `verify_takes_the_same_time`, `verify_takes_the_same_time_wherever_the_tag_differs` | `key`, `tag` |
| `crypto/subtle` | `equal` | `equal_takes_the_same_time_wherever_they_differ` | `a` |
| `crypto/x25519` | `public_key` | `public_key_takes_the_same_time` | `secret` |
| `crypto/x25519` | `agree` | `agree_takes_the_same_time_whatever_the_secret`, `agree_takes_the_same_time_whatever_the_peer` | `secret`, `peer_public` |
| `crypto/x448` | `public_key` | `public_key_takes_the_same_time` | `secret` |
| `crypto/x448` | `agree` | `agree_takes_the_same_time_whatever_the_secret`, `agree_takes_the_same_time_whatever_the_peer` | `secret`, `peer_public` |

The tests of a comparison take their input through `ct.forged`
(std/internal/ct): zero bytes give a forgery that is right except in
its last byte, random bytes one that is wrong from its first, so a
comparison that stops at the first difference shows. The ciphers whose
time is a property of the whole package rather than of one function
have timing tests too: `aes` (the key schedule, a block either way by
key and by data, CTR, CBC decryption, and the removal of its padding
whatever is wrong with it), `chacha20` (by key and by data),
`poly1305.sum` (by key and by message), `hmac.sum` (by key and by
message), `subtle`'s `choose` (by the pick), `xor`, `equal_secrets`
(wherever they differ) and `lookup` (by the index),
`mlkem`'s key generation (by σ), encryption (by m and the coins) and
decapsulation (by the ciphertext, and by the key), `mldsa`'s key
construction and signing attempt (by K, s1 and s2), `hpke`'s
recipient over X25519 and, by the enc it is given, over
MLKEM768-X25519, and `slhdsa`'s key generation, FORS and XMSS
signatures, whatever SK.seed holds, and its PRF over SK.prf. These
promises are each package's, in its overview, and the column and
`TestCtCoverage`'s check of it reach only the functions of the table:
which input each of these tests varies is read from the test, which is
where #1862's mistake lay. The table below brings them under a check
of its own, `TestCtPackageCoverage` (internal/doc). A row names an
operation its package's time paragraph names, the exported function
that performs it (the entry), and for each timing test the function of
the package it times, which may be unexported, and the input it
varies, held as the first table's are. The check then walks the
package from the entry, by name, without entering the timed functions,
and every function it reaches that is given a secret (by a parameter,
its receiver, or a field of one of the package's types), and every
other package or other package's method a reached function gives a
secret to, must be either on the way to a timed function or listed
outside the promise with its reason: `declassify` or `public by
design`, each named in the package's time paragraph; `public parts
only`, with the sentence that says what it reads, which a reviewer
confirms; `untimed`, with the issue that will time it; or `timed in`
a package with timing tests of its own. A reason written `with what it
calls` speaks for the function's callees too, and the walk stops
there. A listed function the walk does not find fails, so the column
does not go stale.

By name, the walk finds more than the code does, never less: a call
through a function value, a method (every type's method of that name),
and the bodies of two functions of one name all count, and a name it
cannot place outside the package counts as another package's
(`TestCtGraph`), and a secret passed on through what a loop, a match,
an `if let` or a `while let` binds from it counts too. So it fails a
good row rather than passing a bad one. What it does not see: the work a
function on the way does in its own body, besides its calls (in
`mldsa`'s key generation, the bodies of `sample_boundeds` and
`take_bounded`, on the way to `bounded`, are the rejection, which FIPS
204 makes public); a secret inside a type parameter or a type of
another package; an input a test reaches its function through by more
than one helper; and which call of a function a row puts outside the
promise: the entry names the function, so the row's reason must hold
of every call of it the walk from the entry finds (mldsa's signing
reaches `centred` and `encode` only where the kept z is packed).

| Package | Operation | Entry | Timing tests | Functions | What each varies | Outside the promise |
|---|---|---|---|---|---|---|
| `crypto/mlkem` | key generation | `generate768` | `key_generation_takes_the_same_time_whatever_the_seed` | `keygen_from` | `sigma` | `.update_secret` (timed in: crypto/sha3); `.update_bytes` (timed in: crypto/sha3); `.sum_secret_into` (timed in: crypto/sha3) |
| `crypto/mlkem` | encapsulation | `EncapsulationKey768.encapsulate` | `encryption_takes_the_same_time_whatever_the_message` | `Ek.encrypt` | `m` | `reveal` (declassify); `.update_secret` (timed in: crypto/sha3); `.update_bytes` (timed in: crypto/sha3); `.sum_secret_into` (timed in: crypto/sha3) |
| `crypto/mlkem` | decapsulation | `DecapsulationKey768.decapsulate` | `decapsulation_takes_the_same_time`, `decapsulation_takes_the_same_time_whatever_the_key` | `Dk.decapsulate`, `Dk.decaps` | `c`, `dk` |  |
| `crypto/mlkem` | reading a key from its expanded bytes | `decapsulation_key768_expanded` | `reading_an_expanded_key_takes_the_same_time` | `from_expanded` | `b` |  |
| `crypto/mldsa` | key generation | `generate65` | `constructing_a_key_takes_the_same_time`, `bounded_takes_the_same_time_whatever_the_value`, `wiping_a_workspace_takes_the_same_time` | `make_key`, `bounded`, `Work.wipe` | `key`, `b`, `w` | `.update_secret` (timed in: crypto/sha3); `.update_bytes` (timed in: crypto/sha3); `.xof` (timed in: crypto/sha3); `.read_secret` (timed in: crypto/sha3); `.squeeze` (timed in: crypto/internal/keccak4); `crypto/internal/keccak4` (timed in: crypto/internal/keccak4); `rejected` (declassify) |
| `crypto/mldsa` | signing | `PrivateKey65.sign` | `an_attempt_takes_the_same_time`, `wiping_a_workspace_takes_the_same_time` | `Sk.attempt`, `Work.wipe` | `sk`, `w` | `Sk.private_seed` (timed in, with what it calls: crypto/sha3); `accepted` (declassify, with what it calls); `pack_hint` (declassify); `reveal` (declassify); `centred` (public by design, with what it calls); `encode` (public by design) |
| `crypto/mldsa` | reading a key from its expanded bytes | `private_key65_expanded` | `reading_an_expanded_key_takes_the_same_time` | `from_expanded` | `b` |  |
| `crypto/slhdsa` | key generation | `generate` | `keygen_takes_the_same_time_whatever_the_seed` | `keygen` | `sk_seed` |  |
| `crypto/slhdsa` | signing | `PrivateKey.sign` | `fors_takes_the_same_time_whatever_the_seed`, `xmss_sign_takes_the_same_time_whatever_the_seed`, `prf_msg_takes_the_same_time_whatever_the_key` | `Ctx.fors_sign`, `Ctx.xmss_sign`, `Ctx.prf_msg` | `c`, `c`, `c` | `Ctx.h_msg` (public parts only, with what it calls: it hashes R, which the signature reveals, with PK.seed, PK.root and the message, and reads neither SK.seed nor SK.prf); `Ctx.fors_pk_from_sig` (public parts only, with what it calls: it hashes the FORS signature just made, which the signature reveals, under PK.seed and the addresses); `Ctx.xmss_pk_from_sig` (public parts only, with what it calls: it hashes the WOTS+ signature and authentication path just made, which the signature reveals, under PK.seed and the addresses); `public_digest` (declassify); `reveal` (declassify); `crypto/rand` (public parts only: sign gives rand.bytes n, the set's public parameter) |
| `crypto/slhdsa` | reading a key from its bytes | `private_key` | `keygen_takes_the_same_time_whatever_the_seed` | `keygen` | `sk_seed` | `reveal` (declassify: of PK.root, which private_key compares with the key's last bytes; the seeds' bytes are copied into nodes as they are, no secret is decoded) |


The hashes and helpers the packages above give their secrets to make
promises of their own, in their overviews, and are timed too (#1888):
`sha3` over a secret absorbed and digested and a SHAKE stream read as
secrets past its first block, and over public data;
`crypto/internal/keccak4`'s four-lane squeeze over its seed; `sha1`
and `md5` over the data; `blake3`'s keyed mode over the key, short and
past one chunk, and over the data, and its derivation over the key
material; and `mldsa`'s `bounded`, the arithmetic on each value its
sampling keeps for s1 and s2, whose rejections FIPS 204 makes public;
and reading a private key from its expanded bytes, in `mldsa` (where
`centred` decodes s1, s2 and t0) and `mlkem`, over the key.
Others are timed through a caller's tests, which vary the secret that
reaches them: `sha256` by `hmac.sum` over the key and the message,
`sha512` by `ed25519`'s signing over the seed and the message,
`crypto/internal/aesgcm_hw`'s key expansion by `aesgcm`'s seal and
`aes`'s key schedule over the key, `crypto/internal/chacha` by
`chacha20` over the key and the data, and `argon2` by `password`'s
Argon2id verification over the password. `pkey`'s promise is OpenSSL's.

The hashes and helpers the packages above give their secrets to make
promises of their own, in their overviews, and are timed too (#1888):
`sha3` over a secret absorbed and digested and a SHAKE stream read as
secrets past its first block, and over public data;
`crypto/internal/keccak4`'s four-lane squeeze over its seed; `sha1`
and `md5` over the data; `blake3`'s keyed mode over the key, short and
past one chunk, and over the data, and its derivation over the key
material; and `mldsa`'s `bounded`, the arithmetic on each value its
sampling keeps for s1 and s2, whose rejections FIPS 204 makes public;
and reading a private key from its expanded bytes, in `mldsa` (where
`centred` decodes s1, s2 and t0) and `mlkem`, over the key.
Others are timed through a caller's tests, which vary the secret that
reaches them: `sha256` by `hmac.sum` over the key and the message,
`sha512` by `ed25519`'s signing over the seed and the message,
`crypto/internal/aesgcm_hw`'s key expansion by `aesgcm`'s seal and
`aes`'s key schedule over the key, `crypto/internal/chacha` by
`chacha20` over the key and the data, and `argon2` by `password`'s
Argon2id verification over the password. `pkey`'s promise is OpenSSL's.

What is verified and what is refused is each function's doc comment.
The AEADs and `hmac` refuse a tag of the wrong length at once, since
the length is public. `ed25519.verify` follows RFC 8032 without the
cofactor, with canonical S and encodings and no point of small order.
`x25519.agree` refuses an all-zero result. `password.verify_within`
refuses a stored hash that asks for more work than its limits, before
doing any.

## The evidence

By promise, the timing tests in the table. Beyond them, by kind:

- **Vectors.** Project Wycheproof at commit 65ca4947
  (`TestWycheproof`, `TestWycheproofPublicKey`, `TestWycheproofMacs`,
  `TestWycheproofChaCha20Counter`), with `TestWycheproofLedger`
  listing every file run and every file not run with its reason, 153
  and 206 at that commit. NIST's ACVP-Server at commit 975de31e
  (`TestACVP`): 24,181 of 35,043 cases, Monte Carlo tests included,
  and the reasons for the rest logged per file. All of these are in
  internal/cgen and run in CI's job that fetches the files.
- **The machine code.** `TestSecretNoBranch` (internal/cgen) looks for
  a branch on a secret in the compiled code of the functions it is
  given (docs/secrets.md). `TestCtValgrind` (internal/testrun) runs the
  `memcheck_` tests of eighteen packages under Valgrind's Memcheck with
  the secrets marked undefined, and fails on any branch or address
  that depends on one: `aes`, `aesgcm`, `aesgcmsiv`, `aeskw`, `blake2`,
  `blake3`, `chacha20`, `chacha20poly1305`, `ed25519`, `hkdf`, `hmac`,
  `pbkdf2`, `poly1305`, `sha256`, `sha3`, `sha512`, `subtle` and
  `x25519`. Valgrind's CPU has no VAES and no AVX-512, so
  `TestCtMsan` runs the same tests under MemorySanitizer on the real
  CPU, with a leak planted in a wide AES kernel that must be reported.
  CI's `ct-msan` job runs it twice, as the CPU is and under
  `DEOX_CPU=-avx512`, so that a CPU with AVX-512 and VAES checks both
  widths of the wide kernels (docs/secrets.md, "The wide kernels on the
  real CPU"). On every push to main (a push that changes only prose
  runs no job of ci.yml), it runs on the local runners,
  whose CPUs have them, and checks both, or fails. On a pull request it
  runs, when the pull request touches what it checks, on GitHub's
  hosted runners: the 256-bit width on a CPU with VAES,
  which every hosted runner sampled on 2026-12-14 had, and the 512-bit
  width when the runner has AVX-512, as eleven of twelve sampled had.
  The job's log says which, in its "AES-GCM widths checked:" line or its
  warning.
- **Fuzzing.** The `@fuzz` functions in the `fuzz_test.dx` of
  thirteen packages, with their corpora under `testdata/fuzz`: the
  parsers of `x509`, `pkey`, `password` and `bcrypt` never panic and
  refuse what they cannot read; seal then open, and a flipped bit
  refused, for the AEADs; hashes fed in pieces equal to the hash in
  one; signatures and key agreement that verify and agree. Seven
  differential fuzz functions in std/crypto/pkey/differential_test.dx
  hold the digests, HMAC, HKDF, PBKDF2, the AEADs, X25519 and Ed25519
  to libcrypto's answers byte for byte.
- **Where review starts.** The `declassify` calls, where a secret
  becomes public by design: ten in `curve25519`, eight in `mldsa`,
  seven in `curve448`, six in `slhdsa`, five in `aes` and in
  `chacha20`, three in `mlkem`, two in `poly1305`, in `x25519` and in
  `x448`, and one in `ed25519`, in `ed448` and in `sha3`. Each
  is a claim that what it releases is public by the protocol, and is
  the first thing to read in its package.

## The trust base

- **The C compiler and its flags.** Release builds are `-O2` in both
  backends. The value barriers of docs/secrets.md (`dx_ct_barrier_*`
  in `deox_core.h`, and their inline assembly in LLVM IR) keep a
  compiler from turning a mask back into a branch; no flag does, and
  a compiler that saw through an empty assembly statement would break
  them.
- **The runtime.** `dx_rt_wipe`, which clears the secret aggregates of
  a scope when it ends, and the barriers. Both are in the runtime's C.
- **The operating system's generator,** behind `crypto/rand`:
  `getrandom(2)` on Linux (`/dev/urandom` on a kernel without it),
  `arc4random_buf` on macOS and the BSDs.
- **libcrypto and libssl** for `pkey`, `ecdh`, `ecdsa`, `rsa`, `x509`
  and `tls`: their constant-time code, their parsers and their
  defaults.
- **The processor,** for multiplications that take the same time
  whatever their operands, true of the amd64 and arm64 processors in
  common use and not of every one.

## The known gaps

- **The scrub's reach.** A function that holds secrets has its stack
  zeroed when it returns to one that holds none (docs/secrets.md, step
  11), down to 1 KiB under the deepest frame of a function that holds
  secrets. A function that holds none, called from one that does, and
  deeper than that, keeps in its frame what it saved of its caller's
  registers and what it spilled of what it was handed; a function handed
  a secret-typed value is marked and reached, or, bounded within 512
  bytes by the compiler's estimate, reached by the slack (#1453), so
  this is code that sees secret bytes in public types (the CPU kernels
  of #1387) or the C library's. Since #1793's rule (2026-12-20) a
  secret number never crosses to C unmarked: C's side of a crossing is
  public and the program writes `declassify` there, so what C sees of
  a key is what a `grep declassify` lists. Across the C boundary, since
  #1793 (2026-12-14), the copies the generated code makes, an extern call's
  carrier and an `@export`'s wrapper with what it reaches its body
  through, are wiped once the call has returned
  (`TestSecretForeignBoundary`). What stays is the C side's: a C
  callee's by-value parameter, the argument area a C caller builds,
  what C code copies of a key it is given or gives, and the frames it
  runs on, which no scrub reaches. Before that fix a 60-word key left
  59 to 177 words for good through an `@export`; with it, the deox side
  leaves none at `-O2` on either backend under gcc 16 and clang 23.
  A secret returned by value through an `@export` or a C callback left
  three copies (177 words of the 59, counted thrice) in the dead stack
  the deox callback body ran on, measured on 2026-12-15; since #1811 the
  deox side leaves none, and the last copy, the one the C ABI returns
  in the wrapper's frame under its C caller's, is the C caller's to
  wipe. A secret an `extern "c"` returns to deox, which left 59 to 221
  words on the deox side, is written where the caller takes it, and
  the thunk it runs through scrubs under it (#1811). On an architecture whose stack pointer
  the runtime does not read (none of x86-64, i386, aarch64, arm, riscv
  and WebAssembly), built by a compiler without
  `__builtin_stack_address`, the mark is the top of the frame, and a
  frame wider than the slack leaves what lies under it (#1464). A task
  that parks inside such a function and wakes on another thread is
  scrubbed by a fixed 16 KiB. The scrub is checked on Linux and macOS; each build must
  first detect secrets in its unscrubbed control. A passing control
  establishes that the probe can see those patterns, not that every
  compiler-generated copy is clean. macOS findings are reported by
  the `macos-frames` CI job until individually resolved. On macOS arm64 with Apple clang 21, the
  C closure-argument probe found 59 live words in its entry wrapper's
  by-value parameter (#1837). The wrapper now wipes that copy after
  calling the body, including void-returning closures and owned arguments; the native
  regression holds it clean at both optimization levels. The thunk
  for a named function used as a value wipes its incoming copy too. The LLVM
  foreign-export probe found 59 dead words in the generated callback
  thunk's by-value argument copy (#1838). Callback thunks now scrub
  secret arguments as well as secret results; the export and C
  function-pointer callback probes hold both backends clean.
  Keyed BLAKE2's C fast message residue (#1836) is addressed by secret
  compression blocks, described below. A freestanding host that goes on after a panic keeps the dead
  frames of the functions the panic left, which never returned and so
  were never scrubbed, unless it calls `dx_panic_scrub` where control
  comes back (docs/freestanding.md): on 2026-12-14 a holder that
  panicked with a 32-word key in its frame left all 32 words below a
  host that did not, on both backends, with cleanups or without (#1792).
  A gap, as of 31 December 2026 (#2447): a panic in `runtime/switch`'s
  interrupt (its stack's overrun, a `runtime.Context` of another layout)
  does not unwind the context it stopped, so that context's drops do not
  wipe what they would: a heap-held secret stays. The stacks, secret
  locals and saved registers included, are zeroed before the host is
  told, the program's own where the host says it never returns into
  it, all but the panicking handler's own frames above the stack
  pointer it runs on; the boot kernels' are not (docs/secrets.md).
  A build under AddressSanitizer keeps instrumented frames on
  its fake stack (`detect_stack_use_after_return`, the default), which
  the scrub does not reach: sanitizer builds are for testing, and make
  no promise about the stack. The scrub runs where a function that holds a secret
  returns to one that holds none, not after each call it makes: a
  function that holds a cipher by value, in a local or a parameter, is
  a holder itself, so what the cipher's own methods leave below it, in
  its frame and theirs, stays until that function returns. AES-GCM's
  main kernels (`seal512`, `open512`, `seal256`, `open256`) are the
  exception: the dispatch that calls them holds no secret, so their
  frames are zeroed after each call whoever holds the cipher (#1520).
  Under the LLVM backend a seal or a forged open left a copy of the
  whole cipher, its key schedule included, above that scrub, until
  #2395's fix (found 2026-12-30, below).
  The tail kernel (`tail512`, a message's last 1 to 511 bytes) is not:
  its dispatch holds a secret, so its frame waits, as the cipher
  methods' do, for the holder's return.
  A loop that keeps a cipher for a connection's life keeps the rest of
  that residue as long. A moved secret leaves no copy behind it in the
  moves tested, the eight of `TestSecretMoveLeavesNothing`, a value
  received from a channel or picked by `select` since #1738, and one
  captured by a closure or a task since #1743: the
  move wipes its source on both backends, and on the C backend at -O2
  the temporaries and argument areas it went through are wiped or
  never made (#1509, #1725, docs/secrets.md step 12); what a C
  compiler copies at -O0 stays as long as the rest. A secret-holding
  value returned by value is written into a slot its caller owns,
  wiped where the statement ends, on both backends: for a direct call
  (#1688, #1705), and for one through a function value, a closure or
  a method table (#1744 on C, #1725 under LLVM). A plain struct of
  secrets passed through an interface method leaves no copy at -O2
  since #1762, nor, since #1725's fourth group, the single copies one C
  compiler kept at -O2: an `Option` passed by value under gcc, a
  closure's argument and a generic under clang. A scalar secret,
  travelling in registers, is not wiped copy by copy, and the scrub
  takes it when the holder returns. One that holds the cipher in a `sync.Frozen`, as
  QUIC does, is scrubbed after each call.
  A closure that holds a secret is scrubbed where it returns, as a
  function is (#1699): until it, on 2026-12-14, the scrub covered
  declared functions only, and a callback through a function value, a
  sort's comparator or a task's body left what it spilled when it
  returned to code that holds none.
  Until #1723, on 2026-12-14 (#1659), a task that parked inside a
  function that holds a secret, at a channel receive, a sleep or any
  wait, lost that function's scrub mark, one slot per thread, and at
  its return the function zeroed only 16 KiB below itself, or less; in
  a test of 32 rounds the mark was lost in 1 on one worker and in 17
  under C and 25 under LLVM on four. Since #1723 the mark follows the
  task and none is lost (docs/secrets.md, step 11).
- **A package-level secret `let` is never wiped.** It lives in static
  storage for the program's whole run (docs/secrets.md, "Ownership,
  and the wipe"), and the checker accepts it, so a program that keeps a
  key in one keeps it in memory until the process ends. std's four,
  `sha3.hash` and its three widths, hold a fresh hasher's zero state
  and never a key; one test holds FIPS 204's all-zero signing
  randomness (#1795). A kernel body, on `gpu.cpu()` too, that reads
  such a `let` is refused at check time (#1636, the user's decision of
  2026-12-14).
- **Keyed BLAKE2's state is wiped since #1794.** Until it, found on
  2026-12-14, `blake2.Blake2b` and `blake2.Blake2s` were both the
  unkeyed hashers and, made with a key, the keyed MAC, so a keyed one's
  chaining state, the key's block among it, was an ordinary copyable
  value that nothing wiped: a frame scan found 2 of a 32-byte key's 2
  pieces after a keyed BLAKE2s, on both backends, fast and release.
  A keyed hasher is now a `Keyed2b` or a `Keyed2s` (`new_b_keyed`,
  `new_s_keyed`, `new_b_keyed_with`, `new_s_keyed_with`): its state is
  secret storage, moves and is never copied, and is wiped where it ends;
  `new_b_with` and `new_s_with` refuse a key. The unkeyed hashers
  stay copyable for `hmac` and the package-level values.
  `TestBlake2Heap` (internal/cgen) and blake2's frame test in
  `TestCryptoFrames` hold it. The compression blocks are also private
  structs with secret word storage (#1836). Keeping only the outer keyed
  hasher secret left the shared compression helpers unmarked: clang's
  C fast build retained message blocks in temporary stack copies.
  The block types bring those helpers and their temporaries into the
  existing scrub, for both keyed and plain hashing. Native frame tests
  cover string and byte updates around both block sizes on both backends;
  these byte-pattern scans are evidence for those paths, not a proof of
  erasure of every derived value.

  What is wiped, since the keyed types moved, as #1221 moved ChaCha20's,
  Poly1305's and HPKE's: `aes.Cipher`, `aesgcm.Cipher`, `hmac.Mac` and `sha3.Kmac`
  each have a drop, so each moves and is never copied, and each is
  zeroed where it lies once its drop has run (SPEC §4.6, #1348): AES's
  bitsliced round keys, GCM's H and its inline powers, HMAC's two keyed
  states, KMAC's keyed sponge. Their boxes are wiped before they are
  freed: the round keys for AES-NI and ARMv8's instructions (secret
  lanes), and the schedule and powers of the 256- and 512-bit kernels,
  whose fields are `@secret` (`aesgcm_hw.Keys`, `aesgcm_hw.Powers`).
  HKDF and PBKDF2 restart one `hmac.Mac` for each block and round
  (`restart`, `finish_into`), wiped once where it ends; a tag that
  `sum_into` makes holds its outer state and inner digest as secret
  storage while it is made. QUIC's `quic.Keys` share
  their AES-suite ciphers in boxes (#1330), now wiped whole when the
  last holder lets them go. HPKE's context and key schedule (#1251,
  #1260) and QUIC's secrets (#1281) are wiped as before.

  Still not wiped: the copies of round keys and H's powers that the
  kernels other than the tail and the stitched ones take by value
  (`ctr512`, `ctr256`, the GHASH kernels, `gcm128`), until they take
  `Keys` and `Powers` by reference as those do; the round keys that `seal256`
  and `open256`, which take both by reference, read once a call into
  locals of their own, which nothing wipes and the scrub clears, as they
  mark the stack, once the call returns to code that holds no secret
  (#1520);
  and what a hash's own `sum_into` copies of its state to finish, under
  HMAC as anywhere.

- **AES-GCM's open after a forged tag can leave plaintext on the
  stack.** `open` and `open_to` refuse a forged tag with no plaintext
  in what they return: on a forgery, `open_to` zeroes what it decrypted
  into `out` before the tag was checked, the room past its end
  included. The promise is `out`'s, not the stack's (`open_to`'s doc,
  since #1381): the kernels wipe the block they decrypt into, but a
  vector the C compiler spills, or the four-block kernel's and the
  256-bit ones' frames, can keep some of it below the caller until it
  is overwritten. #1387 is open on it. The heap keeps none of it:
  `out` is reserved for the whole plaintext before the first block is
  decrypted, so no append moves it, and the portable path, which
  decrypts only an authentic message, zeroes the string it decrypts
  into once it is appended (`TestAesGcmHeap`, internal/cgen).
- **AES-GCM's tag check under clang (#1916), closed.** Built on the C
  backend with clang as the C compiler, `open`'s one-pass path on the
  CLMUL instructions compared the 16-byte tag as two 64-bit words with
  a branch on each. That was an early exit on the first 8 bytes, so the
  time to refuse a forgery depended on whether those bytes were right.
  gcc and the LLVM backend made one test. Found on 2026-12-21 by the
  re-read after #1903's sink, at |t| 10.0 under clang. Since the fix,
  the two words' differences reach the test through `subtle.barrier`
  (`tag_matches`), and `TestSecretNoBranch` builds that body on every
  build it makes, with a negative check that clang splits it again
  without the barrier. Without it, clang splits the check on amd64 and
  arm64, the portable builds included; gcc and the LLVM backend make
  one test on both. The sweep that went with it put the same barrier on
  every other verdict of that shape in std: AES-CBC's padding check,
  RFC 5649's unwrap check, HPKE's P-256 key check, and ML-DSA's key
  check and acceptance. `subtle.equal`, which every `hmac.equal`
  reaches, was not split on any build: with its verdict written as
  before, at 16 and 32 bytes inlined into a consumer that branches on
  it, all 8 builds make one test. As a precaution its joined
  difference is now tested in `none_differ`, a `@noinline` function, and
  `TestSecretNoBranch` holds that the consumers call it and that it is
  one test. The barrier was not used there because it holds a secret,
  which makes `equal` scrub its stack on every call: that cost
  ChaCha20-Poly1305's open 3 to 4%.
- **ML-KEM's compress under clang on arm64 (#1938), closed.** Clang and
  the LLVM backend compiled compress's two rounding fix-ups into a
  compare and a conditional increment (`cinc`) on the secret remainder
  on arm64: a select, which `TestSecretNoBranch` did not see because it
  knew `csinc` but not `cinc`, the name it is printed under. Found on
  2026-12-21. It breaks the rule, and is not a measured leak: CSINC is
  one of the instructions Arm guarantees to take a time independent of
  its data when the DIT bit is set, which deox does not set. The native
  arm64 gcc made no such select, and amd64 makes a flag into a value
  (`setge`, or a shift), which is not one. Each rounding bit now goes
  through `subtle.barrier`, and the guard knows `cinc`, `cinv` and `cneg`,
  with a planted conditional negate every build must report.
- **AES-GCM's key material below a call (#1520), closed: on the LLVM
  backend since #2395's fix.**
  Measured from a caller that holds the cipher in a `sync.Frozen`, as
  QUIC does, so that each call is scrubbed, at 64, 255, 511, 1400 and
  16384 bytes, on every kernel a CPU can run: the 512-bit ones, the
  256-bit ones (VAES without AVX-512), the four-block one (AES-NI
  alone) and the portable code. Every build of both backends, on amd64
  and on macOS arm64, leaves none of the round keys, of H's powers, of
  the plaintext or of the cipher's own bytes; the LLVM backend's left
  the whole cipher until #2395's fix (below). The C
  backend's fast build on the 512-bit kernels was the exception, from
  the tail kernel, which held the schedule only through its box and so
  made no mark, until a function that reads a `@secret` field, through
  a handle or a `sync.Frozen`'s `get()`, counted as one that holds a
  secret (#608 step 12, part 9): every kernel now marks the stack, and
  the scrub reaches its frame.
  `TestAesGcmFrames` (internal/testrun) holds every build of both
  backends to this on amd64, macOS arm64 and Linux arm64, each row with
  a read shown to cover the call (its reach) and the cipher's own bytes
  searched as well (#2395). Linux arm64's rows were logged, not held,
  until main's run of f9793ff61 (CI run 52843558830) read all eighty of
  them clean with a covering read, both backends, fast and release,
  with and without the CPU's instructions.
  Found on 2026-12-30 and fixed by #2395's second PR: on the LLVM
  backend a seal or a forged open left a copy of the whole cipher on
  the stack, at every size class, fast and release. On amd64 that was
  50 or 51 of the 1,240-byte object's sixteen-byte pieces with the
  hardware kernels (`DEOX_CPU` unset, `-avx512`, `-vaes,-vclmul`), its
  AES key schedule, its secret h fields and H's powers, and 49 with
  `DEOX_CPU=none`, the schedule and the h fields; on macOS arm64 the
  rows found pieces of H's powers (CI run 52821526163), and the C
  backend's rows, held there, none (CI run 52827610461). The bridge
  from LLVM-built code into the C entry of `Cipher.seal` and
  `Cipher.open_to` copied the cipher by value, above the entry's scrub:
  in a build with the LLVM backend the C functions took a large
  borrowed parameter by value. They take it by address now, as the C
  backend's do, and a bridge hands its pointer on; `TestBridgeCopies`
  (internal/cgen) holds the bridges of std's crypto packages and
  `net/quic` to no copy of a secret from a caller that does not scrub.
  The C backend left none, and no plaintext was found. The test had
  not seen it: its LLVM rows did not cover the call they scanned (its
  helper inlined a 64 KiB array, so the seal and the open ran below the
  scanned window, until #2395's first PR kept that array out of line),
  and the keys it searched for were the hardware round keys or the raw
  key, which the portable schedule does not contain. With the fix,
  every row of both backends is held and clean on amd64 and on macOS
  arm64 (CI run 52831265587), the cipher's own bytes among what is
  searched.
  With clang 23.1 as the C compiler, the C backend's fast build, which
  `deox test` and `deox run` make, left 1 piece of the round keys, 4 of
  H's powers and 4 to 5 of the plaintext about 11 KB down after a seal
  or a forged open of 64 or 255 bytes, found on 2026-12-14 where gcc
  had been measured (#1752): the kernels that take key material in
  public lane types, `gcm128` first, made no mark, and their frames
  lay below the scrub's reach. They hold a secret now and mark their
  own depth (#1761), and `TestAesGcmFrames` passes under clang 23 and
  gcc 16 on both backends, fast and release, its LLVM rows covering
  the call since #2395 (above). The
  macOS port also
  measures Apple clang 21, and CI has a clang-as-C-compiler leg.
  `TestCryptoFrames` scans Poly1305 and AES-GCM-SIV operations too;
  the additional #1823 probes and their limits are listed in
  [Cryptographic frame probes](crypto-frames.md).
- **Argon2's lanes on task stacks (#1797), closed.** With a
  parallelism above one, `argon2` computes each slice of each lane in a
  task of its own, whose code held no secret, so nothing scrubbed that
  task's stack, which goes back to the pool when the lane ends: found
  on 2026-12-15, a task started afterwards on such a stack read the
  permutation's output of the last block computed there, 64 of its 64
  16-byte pieces in the C backend's fast build and 3 under LLVM, fast
  and release (none in the C release build); with one lane the call's
  own scrub left nothing. The lane and the functions below it hold one
  byte of secret storage now, so the lane scrubs its task's stack as it
  returns and the permutation's frame is marked; argon2's frame test in
  `TestCryptoFrames` reads a pooled task stack after four lanes and
  holds it clean on both backends, fast and release. No other package
  of std/crypto starts tasks.
- **The 512-bit kernels in CI.** CI's jobs run on GitHub's hosted
  `ubuntu-24.04` runners (some, when the repository says so, on a
  self-hosted one whose CPU has AVX-512), and a hosted runner's CPU is
  whichever host the job lands on. Of twelve runs of one test job
  sampled on 2026-12-14, eleven had AVX-512 and VAES (Xeon 6975P-C, Xeon
  Platinum 8573C, EPYC 9V45 and 9V74) and one had no AVX-512 (an
  EPYC 7763, which has VAES). Under MemorySanitizer (`TestCtMsan`, the
  `ct-msan` job), both widths of the wide kernels, the 512-bit ones of
  AES-GCM (`ctr512`, `seal512`, `ghash512`, `ctrle512`), ChaCha20
  (`blocks16`) and Poly1305 (`poly8`) and their 256-bit ones, are
  checked on every push to main (a push that changes only prose runs
  no job of ci.yml): there it runs on the local
  runners, whose CPUs have AVX-512, VAES and VPCLMULQDQ, runs the test as
  the CPU is and under `DEOX_CPU=-avx512`, and fails on a runner without
  them. On a pull request that touches them the job runs on GitHub's
  hosted runners: the
  256-bit width is checked on a CPU with VAES, which every hosted runner
  sampled had, and the 512-bit width when the runner has AVX-512, which
  is not promised for a given one. As code,
  both run on every change that touches the kernels and on every push
  to main: the `cpu-masks` job (ci.yml, scripts/test.sh's
  `job_cpu_masks`) runs on the local runners, whose CPUs have every
  feature, takes AVX-512 away, then VAES and VPCLMULQDQ, then every
  feature, over the packages with kernels, and `TestCpuKernels` walks
  each kernel's paths. A run's log says which ran: `TestAesGcmFrames` has a
  `DEOX_CPU=-avx512` subtest only on a CPU with AVX-512 and VAES, and
  `TestCtMsan` prints "this CPU has:". Both widths are checked too by
  `@ct_test`, by review, and by `TestCtMsan` on a machine with the
  width's CPU, with clang and its MemorySanitizer runtime, from the
  repository's root:

  ```
  DEOX_CT_MSAN=1 go test ./internal/testrun -run 'TestCtMsan$' -count=1 -v
  ```

  where `TestCtMsan/planted`, the plant in `ctr512`, must pass, not
  skip, on a CPU with AVX-512, and `TestCtMsan/planted256`, in
  `ctr256`, on one with VAES and no AVX-512, or under
  `DEOX_CPU=-avx512`. CI's `ct-msan` job runs both where its runner has
  AVX-512, which on main it always does.
- **One machine.** The timing figures of docs/assurance.md, step 6,
  are from one desktop with one backend. GitHub's shared runners are
  too noisy for `-ct`, and no quiet runner runs it.
- **What the vectors do not reach.** A length in bits that is not a
  whole number of bytes (most of ACVP's SHA-3, SHAKE and KMAC cases),
  Ed448, a GCM tag of 4 bytes, and the large-data tests past the first
  are not run; `TestWycheproofLedger` lists the Wycheproof files left
  out and why.
- **Packages without a timing test** because they promise nothing
  about time: `argon2`, `scrypt` and `pbkdf2` themselves (their
  verification is `password.verify`'s), the hashes, `hkdf`, `md5`,
  `sha1`, and everything over libcrypto.
- **Fuzzing is short.** Every pull request runs each corpus with the
  tests, not a fuzzer. `.github/workflows/fuzz.yml` fuzzes each of
  std's fuzz functions for two minutes, after main's CI at most once a
  day and on Mondays, on Linux runners, keeping the inputs it finds
  between runs: far less than OSS-Fuzz would give, and nothing on
  arm64 or macOS. From #1091 on 7 December until #1368 on 8 December
  it did no work: a run that was not due counted as one that was.

## The audit

Commissioning an audit is a scope, a budget and a firm, or one of the
programmes that pay for audits of open-source code, such as OSTIF and
the Sovereign Tech Agency. The scope it would have:

- the packages written in the language, listed above;
- the glue of `pkey`, where the language meets libcrypto;
- `subtle`, and the backends' barriers and `dx_rt_wipe`.

libcrypto and libssl are not in it: they have audits of their own.

The package-by-package scope of the #1823 frame probes, including the
foreign OpenSSL operations, is documented in [Cryptographic frame probes](crypto-frames.md).
