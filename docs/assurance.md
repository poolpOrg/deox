# Cryptographic assurance: a design sketch

Status: built. Steps 1 to 8 of "How it would be built" are done, and
their *Done* paragraphs say what was built and how it is tested; the
audit itself is not, and docs/threat-model.md says what it would take. It is written to find out what the standard library's cryptography can show
an auditor before one is hired: which published vectors run over
which primitive, what is measured of time and what is checked of the
machine code, what is fuzzed and against what, and what the code
promises in the first place. An audit cannot be produced by code. The
groundwork for one can, and most of it is tests.

Issue: [#73](https://github.com/poolpOrg/deox/issues/73).

## Why

std/crypto is written in the language for every primitive that is not
RSA, ECDSA, ECDH or X.509 (SPEC §8.2), and the website's page for
cryptographers ends on "not yet a fit if you need audited
implementations". An audit is a firm reading the code for weeks; what
it costs, and what it finds, depends on what it starts from. A firm
handed a list of promises, the evidence for each and the places the
evidence stops spends its time on the code. A firm handed a
repository spends the first week writing that list.

Much of the evidence exists already, in more places than one would
look:

| What | Where | Over |
| --- | --- | --- |
| Wycheproof, every case of the file | `TestWycheproof` (internal/cgen/crypto_test.go), and the same cases as tables in std (`scripts/crypto_vectors.py`) | ChaCha20-Poly1305, XChaCha20-Poly1305, AES-GCM, AES-CBC |
| Wycheproof, every case of the file | `TestWycheproofPublicKey` (internal/cgen/pubkey_test.go), and tables (`scripts/pubkey_vectors.py`) | X25519, Ed25519; and RSA, ECDSA, ECDH through libcrypto, where the glue is what is tested |
| Wycheproof, every case of the file, and every vector of the RFCs | the `vectors_test.dx` tables (`scripts/c448_vectors.py`) | X448 (RFC 7748), Ed448 and Ed448ph (RFC 8032) |
| Wycheproof, every case of the file, and every vector of RFC 9180 and of draft-ietf-hpke-pq-05 of a suite the package has | the `vectors_test.dx` tables (`scripts/hpke_vectors.py`) | HPKE: DHKEM(X25519), ML-KEM-512, ML-KEM-768, ML-KEM-1024; decryption, encapsulation and sequences of messages |
| NIST CAVP response files, RFC appendices | the `vectors_test.dx` tables, from the `cryptography_vectors` module | AES, AES-GCM, SHA-3, HKDF, Ed25519, X25519 and others |
| Comparison with OpenSSL, Python and libsodium | `TestCryptoInterop`, `TestHashesInterop`, `TestPasswordsInterop`, `TestPublicKeyInterop`, `TestPublicKeyOpenSSL` | every cipher, hash, MAC, KDF and password hash, on inputs of awkward sizes |
| No branch on a secret in the machine code | `TestSecretNoBranch` (docs/secrets.md, step 2) | the masks and selections of `subtle`, under both backends, gcc and clang |
| Time, statistically | `@ct_test`, docs/secrets.md step 5 | planned, not built |
| Fuzzing | `@fuzz` and `deox test -fuzz` (SPEC §8.5) | parsers in `encoding`, `net/url`, `math`, `time`; nothing in std/crypto |

What is missing is of four kinds. **Vectors that exist and are not
run:** Wycheproof's files for HMAC, HKDF, PBKDF2 and KMAC, whose
packages are written in the language, are not read by any test; nor
is NIST's ACVP, the successor to the CAVP files, with its Monte Carlo
and large-data tests. Nothing notices when a newer Wycheproof adds a
file for a primitive std has. **Constant time:** the static check
covers the code `Secret[T]` reaches, and that is `subtle` and,
step by step, the packages docs/secrets.md migrates; HMAC's
comparison, the password hashes' verification and the AEADs' tag
checks rest on `subtle` and are measured by nothing. **Fuzzing:**
no crypto package has a fuzz function, though X.509, TLS records, DER
signatures and PHC strings are parsers of hostile input, and nothing
compares the library with a reference on inputs a fuzzer chose.
**A statement of what is promised:** the doc comments promise
constant time here and there, SPEC §8.2 lists the packages, and no
page says which adversary, which targets, which inputs are secret, and
what is outside.

## How others do it

- **BoringSSL** runs Wycheproof in its tests, has fuzzers in `fuzz/`
  that OSS-Fuzz runs continuously, and validates constant time by
  marking secrets uninitialised for Valgrind or MemorySanitizer
  (`CONSTTIME_SECRET`, `BORINGSSL_CONSTANT_TIME_VALIDATION`): any
  branch or address that depends on one is reported on the paths the
  tests take. Its ACVP support is `acvptool`, which speaks to a
  "module wrapper" over a pipe, and a directory of vectors with their
  expected answers that runs offline.
- **Go** reuses that: `crypto/internal/fips140test` builds BoringSSL's
  `acvptool` at a pinned version and runs its vectors against a
  wrapper written in Go. Wycheproof runs in `x/crypto`'s tests. Go's cryptography was audited
  by Trail of Bits in 2025, after its FIPS 140-3 module was written;
  the audit's scope was the module.
- **RustCrypto** reads Wycheproof through `blobby`-packed files in
  each crate; several crates (`aes-gcm`, `chacha20poly1305`) were
  audited by NCC Group, crate by crate.
- **libsodium** was audited in 2017 with a scope written by the
  project; its tests are known answers, and constant time rests on
  review and on `sodium_memcmp`.
- **cryptofuzz** (Guido Vranken) fuzzes many libraries against each
  other on OSS-Fuzz, each through a module of its own: one input
  becomes an operation and its arguments, and every library that has
  the operation must give the same answer. It has found bugs in
  nearly every library it covers.
- **dudect** measures a function on two classes of input and compares
  the timings with Welch's t-test; **ctgrind** and SUPERCOP's
  **TIMECOP** are the Valgrind marking of BoringSSL's kind, for any C.
- **HACL\*, fiat-crypto, Jasmin** prove their code correct and
  constant time. That is a different project, and the section on what
  this is not comes back to it.

The pattern is the same everywhere: the published vectors, a fuzzer
against a second implementation, Valgrind or MSan over the tests with
secrets marked, a statistical test of time, and a scope document for
the auditor. deox has the pieces for all of them in tree: a C
backend that Valgrind runs (CI installs it), `@fuzz` with an engine,
libcrypto bound by `pkey` as a reference that is already linked in the
tests, the `answers` harness of internal/cgen, and the `@ct_test` that
docs/secrets.md plans.

## The idea

Five pieces, each something a test enforces or a page an auditor
reads, and one thing that stays the author's.

### 1. A ledger of vectors

Every file of Wycheproof's `testvectors_v1` is either run by a named
test or listed, with the reason it is not: "no package: ARIA", "no
package: ed448", "libcrypto's: RSA with three primes is refused by
`rsa`". `TestWycheproofLedger` reads the directory the vector tests
read (`$DEOX_WYCHEPROOF`), and fails on a file that is in neither
list, and on a listed file that is no longer there. Moving the pinned
commit in CI is then the act that says what a newer Wycheproof covers
that std does not test.

The files std has packages for and does not run today are run, by
`TestWycheproofMacs` beside `TestWycheproof`:

- `hmac_sha1`, `sha224`, `sha256`, `sha384`, `sha512`, `sha512_224`,
  `sha512_256`, `sha3_224` to `sha3_512`: a valid case's tag, which is
  the group's `tagSize` and may be truncated, against the head of
  `hmac.sum` over the package's hasher; an invalid one, a tag with a
  bit changed, never equal to it;
- `hkdf_sha1` to `sha512`: `hkdf.derive`, and the invalid cases (an
  output longer than 255 blocks) refused with `hkdf.Error`;
- `pbkdf2_hmacsha1` to `sha512`;
- `kmac128_no_customization` and `kmac256_no_customization`;
- `chacha20_counter`, through `chacha20`'s block counter, which is 32
  bits as RFC 8439's is: a case whose counter starts past 2^32 - 1 is
  outside the API, and one that would carry into bit 32 must be
  refused, not wrap.

The driver is a program of internal/cgen/testdata, as `crypt.dx` is
for the ciphers: one operation a line on standard input, one answer a
line out, so a file of thousands of cases is one process.

### 2. ACVP

NIST's ACVP server publishes, for each algorithm it validates, a
JSON file of test groups with the answers (`gen-val/json-files` of
github.com/usnistgov/ACVP-Server). Besides known answers it has the
two kinds of test the CAVP files read today only sample: **Monte
Carlo tests**, a thousand iterations each feeding the next, which
catch a state carried wrongly between calls; and **large data tests**
for the hashes, a message of up to 8 GiB given as a repeated pattern,
which catch a length counter that wraps.

`TestACVP` reads the files from `$DEOX_ACVP`, a checkout pinned in
CI as Wycheproof's is, and runs each group through a driver: SHA-1,
SHA-2 (all six), SHA-3 and SHAKE with their MCT and LDT; HMAC over
each; AES-ECB, CBC, CTR and GCM with their MCT; HKDF (the KDA HKDF
files) and PBKDF; EdDSA key generation, signing and verification on
Ed25519. The test reads the files directly rather than build
BoringSSL's `acvptool` (below, "Alternatives"). The large-data tests
are slow by nature and run only in the job that fetches the files.

It is the harness #71's ML-KEM and ML-DSA are checked by: their
ACVP files are of the same form.

### 3. Constant time, three ways

docs/secrets.md builds two instruments: the checker's rules with
`TestSecretNoBranch` over the machine code, for code written with
`Secret[T]`; and `@ct_test`, dudect's t-test run by `deox test -ct`
(its step 5). This sketch adds no third design of its own for either,
and asks two things of them.

**Coverage.** Every function whose doc comment promises constant time
has a `@ct_test`, whether or not its package is migrated to
`Secret[T]`: `hmac.verify` and `Mac.verify`, `subtle.equal`, the
AEADs' `open` on a forged tag (the time of a refusal must not say how
many bytes of the tag were right), `password.verify`, `bcrypt`,
`argon2` and `scrypt`'s verification, and the scalar multiplications
docs/secrets.md step 7 migrates. `TestCtCoverage` in internal/doc
holds the list to the doc comments: a promise without a test fails.

**A Valgrind run over the vectors.** `@ct_test` measures one machine;
`TestSecretNoBranch` checks the functions it is given. Between them is
what BoringSSL's validation does: run the tests with the secrets
marked undefined and let Memcheck report every branch and address
that depends on one. Memcheck's client requests are a fixed
instruction sequence that does nothing outside Valgrind, so a test
build can carry them. A test-only builtin, `poison(s)` and
`unpoison(s)` (where it lives is an open question), emits
`VALGRIND_MAKE_MEM_UNDEFINED` and `_DEFINED` around the bytes of a
key; the drivers of steps 1 and 2 poison each key, nonce and
plaintext as they read it and unpoison each answer before they print
it, and `TestCtValgrind` runs them under Memcheck at the release
level and fails on "Conditional jump or move depends on uninitialised
value" or "Use of uninitialised value" in a std/crypto function. It
covers every path the vectors take, including the packages the
checker does not yet reach, and costs nothing in a program that does
not import the package.

### 4. Fuzzing

Three kinds of fuzz function, all `@fuzz` of SPEC §8.5, all in the
packages' `fuzz_test.dx` with a corpus under `testdata/fuzz`:

- **Parsers never panic, and refuse what they cannot read:**
  `x509.parse`, the DER of `ecdsa.signature_to_raw`, `tls`'s record
  and handshake readers, the PHC strings of `password`, `argon2` and
  `bcrypt`, `pkey`'s key formats.
- **Properties hold on any input:** the input split into key, nonce,
  associated data and message; seal then open gives the message back
  and a flipped bit is refused; a hash in one piece equals the hash in
  pieces cut where the input says; a signature verifies and a flipped
  bit does not; X25519 agrees both ways.
- **The library agrees with libcrypto.** A fuzz function computes the
  operation in std and through libcrypto's EVP interface, bound in
  the test file with `extern "c"` as `pkey` binds it, and panics on a
  difference: SHA-2, SHA-3, HMAC, HKDF, PBKDF2, AES-GCM,
  ChaCha20-Poly1305, X25519, Ed25519. This is cryptofuzz's idea, with
  one reference, in tree.

The corpus runs with the tests, as for every `@fuzz`. Fuzzing itself
runs in a scheduled CI job, a few minutes per function, whose inputs
that fail are opened as issues with the crash file; whether that job
exists is the author's to decide (below).

### 5. The threat model

`docs/threat-model.md` is the page an auditor starts from. It
says, for std/crypto as a whole and then for each package:

- **The adversary:** remote, measuring the time of operations over a
  network; local and unprivileged, sharing caches and branch
  predictors. Out: physical access, power and electromagnetic
  analysis, fault injection, speculative execution beyond what
  branch-free code gives for free.
- **What is secret:** keys, nonces where they must be, plaintexts,
  passwords, the state derived from them. What is not: lengths
  (docs/secrets.md, "Secret lengths"), public keys, ciphertexts,
  signatures.
- **The promises, package by package:** constant time or not, on
  which targets (amd64 and arm64; wasi makes none, docs/secrets.md),
  with which backends; what is verified and what is refused; whether
  the package is in the language or libcrypto's, and for the latter
  what the glue is responsible for.
- **The evidence for each promise:** the tests above by name, the
  vectors by file and commit, the `declassify` calls of each package
  (where review starts, docs/secrets.md step 7), the fuzz functions.
- **The trust base:** the C compiler and its flags, the runtime's
  `dx_rt_wipe` and barriers, the operating system's random source
  behind `crypto/rand`, libcrypto for the four packages over it.
- **The known gaps:** what the evidence does not cover, kept true by
  whoever changes the code; the scalars left on the stack
  (docs/secrets.md's first open question) are the first entry.

It is tested as every page under docs/ is, and `TestCtCoverage`
reads its table of promises rather than the doc comments alone, so the
table cannot drift from the tests.

### And the audit

Commissioning one is not code: it is a scope, a budget and a firm, or
a programme that pays for open-source audits (OSTIF, the Sovereign
Tech Agency). The scope this sketch would propose is the packages
written in the language, the `pkey` glue, `subtle`, and the backends'
barriers and wipe; not libcrypto. The last step writes that proposal
into the threat model page, and stops.

## What this is not

- **Not formal verification.** HACL\* and fiat-crypto prove their
  code; every check here is a test, and a test shows the presence of
  a bug, not its absence. Proving deox's code would need a
  semantics of the language in a prover, which is a project of years.
  Generating C from a verified source (fiat-crypto emits C, Go and
  Rust) and binding it would trade "written in deox" for "proved",
  and is a choice for a package, not for this sketch.
- **Not a FIPS 140 validation.** ACVP is the test suite of the
  validation, and passing it is necessary, not sufficient: a
  validation is a module boundary, self-tests at start-up, a lab and a
  certificate. If a user needs one, that is an issue of its own.
- **Not new language.** No step adds syntax or a checker rule; the
  one builtin is in an internal package, for tests.

## Alternatives not taken

- **BoringSSL's `acvptool`, as Go does.** It brings the vectors with
  their expected answers and a protocol many modules speak. It is a
  Go program of another module, built at test time, and a wrapper in
  deox that speaks its pipe protocol; reading the server's JSON
  directly is a few hundred lines of Go in a test and a driver in
  deox, and depends on nothing but the files. If ACVP's
  JSON changes shape too often, the choice is revisited.
- **Vendoring the vector files.** Wycheproof's directory is 109 MB and
  ACVP's larger; the tables in std hold the cases that must run
  everywhere, and the full files are fetched at a pinned commit, as
  now.
- **A deox module for cryptofuzz, on OSS-Fuzz.** It would put the
  library beside every other one, continuously and for free. It needs
  a C ABI for each operation, which `@export` gives a function but no
  build mode yet packages as a library (SPEC §9), and a project
  accepted by OSS-Fuzz; it is the next step after the
  in-tree differential fuzzing, not instead of it, and is an open
  question.
- **MemorySanitizer instead of Valgrind.** It is faster, and needs
  every byte the program touches to be instrumented, libc included,
  which a C backend linking the system's libc does not give. Valgrind
  needs nothing.

## How it would be built

Each step is one pull request, with its tests:

1. **The ledger, and the MAC and KDF files.** `TestWycheproofLedger`
   in internal/cgen, its list of files run and files not run with the
   reasons; `TestWycheproofMacs` and its driver
   internal/cgen/testdata/macs.dx, for the HMAC, HKDF, PBKDF2, KMAC
   and ChaCha20 counter files above. Test: both, under the CI job that
   fetches Wycheproof; the ledger's own failure on a file in neither
   list and on a listed file missing, shown on lists of names.

   *Done.* internal/cgen/wycheproof_test.go. `wyLedger` sorts the
   names of the directory into the files a test runs (by name in
   `wyCipherFiles`, `wyMacFiles` and the counter file, or by
   `wyPublicKeyPatterns`) and those `wyNotRun` gives a reason for, by
   the start of their names; a file in neither, a file run by name
   that is missing, and a pattern or prefix that matches nothing are
   each an error. At the pinned commit it is 188 files run and 171 not,
   each with its reason. `TestWycheproofMacs` runs the 22 files of
   HMAC (eleven hashes), HKDF (four), PBKDF2 (five) and KMAC (two),
   2,370 cases, through testdata/macs.dx, which also computes each tag
   in pieces and verifies it. `TestWycheproofChaCha20Counter` runs the
   counter file through testdata/crypt.dx, which gained `xchacha20
   xor`: 28 cases run, the 14 whose counter starts past 32 bits not,
   and the XChaCha20 cases that carry into bit 32, which libsodium
   allows, held to `CounterOverflow`. Nothing in std changed: every
   case gave the file's answer. `TestWycheproofLedgerRefuses` shows
   each of the ledger's errors on lists of names. The lists of
   `TestWycheproof` and `TestWycheproofPublicKey` became the package
   variables the ledger reads.
2. **ACVP.** `TestACVP`, its driver, the pinned fetch in
   .github/workflows/ci.yml beside Wycheproof's, `$DEOX_ACVP` in
   CONTRIBUTING.md's list of what tests skip without. Test: every
   group of the files named above, MCT and LDT included; a count of
   cases per file logged, as `TestWycheproofPublicKey` logs its.

   *Done.* internal/cgen/acvp_test.go. `TestACVP` reads the
   `internalProjection.json` of 48 directories of ACVP-Server, pinned
   at 975de31e and fetched sparsely in CI: SHA-2 (six), SHA-3 (four),
   SHAKE (four), HMAC over each of eleven hashes in both revisions,
   KMAC, AES-ECB, CBC, CTR and GCM, the two KDA HKDF files, PBKDF and
   the three EdDSA files. ACVP has no file for SHA-1 itself, only for
   HMAC over it. Of 35,043 cases, 24,181 run, every one with the
   file's answer; each file logs its count and why the rest are not
   run: a length in bits that is not a whole number of bytes (10,720,
   most of SHA-3's, SHAKE's and KMAC's, which std's byte API cannot
   express), Ed448 (97), a GCM tag of 4 bytes for `aesgcm.open`
   (15), and the large data tests past the smallest of each hash
   (30). Those take 3 to 6 seconds of CPU a GiB here, and a file's four
   are 15 GiB, 150 GiB for all; the 1 GiB one, past what a 32-bit
   count of bits holds, runs, and `DEOX_ACVP_LDT=all` runs the others,
   which passed for SHA-256 and SHA3-256 before the pull request. The
   Monte Carlo tests run in testdata/acvp.dx, the new driver, a
   thousand calls each feeding the next, a hundred times: SHA-2's
   standard and alternate forms, SHA-3's, SHAKE's with its varying
   output length, and AES-ECB's and CBC's, where CBC is chained block by
   block through `cbc_encrypt` and `cbc_decrypt` with the padding cut
   off and given back. The validation cases (KDA's, KMAC's) must match
   exactly when the file says the answer is right; the forged GCM tags
   and Ed25519 signatures must be refused. The HMAC, HKDF, PBKDF2 and
   KMAC cases go through testdata/macs.dx, which gained KMAC's
   customisation and KMACXOF, and `hkdf-multi`, one extract and an
   expand for each of KDA's multi-expansion cases; the test builds
   KDA's fixed info (`uPartyInfo||vPartyInfo||l`, the one pattern the
   files use) and fails on one it does not know, as on a test type it
   does not know. AES-CTR and GCM go through testdata/crypt.dx. Nothing
   in std changed.
3. **Fuzz functions that need no reference.** The parsers and the
   properties of piece 4, with their corpora. Test: the corpora run
   with the tests; each function fuzzed for a minute on a desk before
   the pull request, and what it found fixed in the same one.

   *Done.* 22 fuzz functions in the `fuzz_test.dx` of thirteen
   packages, each with a corpus of seeds under `testdata/fuzz`: real
   certificates, requests, keys, points and DER signatures for the
   parsers, and for the properties inputs whose lengths sit around the
   blocks. The parsers: `x509.parse`, `parse_pem_all`,
   `parse_request` and `parse_request_pem`, where a certificate read
   reads again with the same fingerprint; `pkey`'s `tlv`, which stays
   inside its input, `spki`, the DER and PEM key readers, points and
   scalars on the three curves, and `signature_to_raw` and
   `signature_to_der`, each of which gives back what the other
   accepts, so that no second encoding of a signature is read;
   `password.verify_within` and `needs_rehash` on any stored string,
   under limits small enough that one input costs milliseconds; and
   `bcrypt.cost_of`, then `verify` at cost 4. The properties: seal then
   open, a flipped bit of the sealed message or of the associated data
   refused, and bytes never sealed refused, for ChaCha20-Poly1305,
   XChaCha20-Poly1305 and AES-128- and 256-GCM; SHA-2 (six), SHA-3
   (four), SHAKE, KMAC, BLAKE2b, keyed BLAKE2b, BLAKE2s, BLAKE3 and its
   `derive_key` fed in pieces cut where the input says, equal to the
   hash in one, and the output of SHAKE and BLAKE3 taken in the same
   pieces equal to it taken in one; Ed25519, Ed25519ctx and Ed25519ph
   signatures that verify, and fail on a flipped bit of the signature
   or the message, or under another context; X25519 agreeing both ways;
   a password and a bcrypt hash verifying and another password not;
   `verify` and the key readers of Ed25519 and X25519 on any bytes. Each
   was fuzzed for a minute on a desk, 10,000 to 60,000 runs (Ed25519's
   signing, which signs three times an input, 1,536; bcrypt's
   hash, 512). Nothing in std failed. The one failure was in a test:
   Ed25519ctx takes a context of 1 to 255 bytes, and the test had
   given it an empty one. `tls` has no reader of its own to fuzz,
   since libssl reads its records and handshakes, and the PHC strings
   of Argon2 are read by `password`, not by `argon2`.
4. **The Valgrind run.** `poison` and `unpoison`, the drivers
   of steps 1 and 2 marking their inputs, `TestCtValgrind`. Test: the
   run over every driver; a fixture with a branch on a poisoned byte
   and one with a table indexed by one, both reported; the
   `DX_CT_NO_BARRIER` build of docs/secrets.md step 2 reported where
   the barriers kept a select.

   *Done.* std/internal/ct has `poison(s)` and `unpoison(s)` for the
   bytes of a string, and `undefined(x)` and `defined(x)` for a value
   held in a register, over two functions of the runtime that issue
   Memcheck's client requests as the runtime does for its stacks. They
   are compiled in only when the C is compiled with
   `-DDX_CT_VALGRIND`; everywhere else each is nothing, and a program
   cannot import the package. In that build `declassify` marks what it
   returns defined too, and `subtle.equal` and `equal_bytes` mark their
   answer: the places where a secret's answer is public by the API are
   the places Memcheck is told so.

   The drivers did not move. Steps 1 and 2 run every case of the
   Wycheproof and ACVP files through programs fed by Go over standard
   input, and the full files stay there, unmarked; a `@test` cannot be
   fed so, and internal/cgen's tests cannot build a package's test
   binary without an import cycle between the two Go packages. What
   moved is the marking: each of sixteen packages has a
   `memcheck_test.dx` whose `memcheck_` test runs its operations with
   the secrets poisoned and the answers unpoisoned before they are
   compared, at the lengths around its blocks where the vector files
   put their edge cases: AES (CTR, CBC, a block), AES-GCM,
   ChaCha20 and XChaCha20, ChaCha20-Poly1305 and XChaCha20-Poly1305,
   Poly1305, HMAC over SHA-256, SHA-512 and SHA3-256, HKDF, PBKDF2,
   SHA-2, SHA-3 with SHAKE and KMAC, BLAKE2b and 2s keyed, BLAKE3
   keyed and `derive_key`, X25519, Ed25519 signing, and subtle's
   `equal`, `lookup` and `choose_secret`. Nonces and counters are not
   poisoned: they are public.

   `TestCtValgrind` (internal/testrun) runs each package's `memcheck_`
   tests at -O2 with `-g` and `#line` directives (testrun's `Exec`,
   `Run` and `Lines`, and `cgen.GenerateTestsLines`), each under
   Memcheck, and fails on any report, naming the first frame of
   deox source: in a package it is a leak, in a test a missing
   mark. It ran clean on the sixteen after two changes in std, the two
   reports it made: AES-CBC's decryption branched on the padding's
   verdict and sliced by the length, which the result makes public and
   which it now marks defined; and Ed25519's `signer` compared the
   public half of a 64-byte private key with `!=` against the one
   computed from the seed, and now compares with `subtle.equal`. The
   whole run takes under a minute; CI's fast job and the arm64 job
   install valgrind for it. The fixtures are std/internal/ct's own
   tests, a branch on a poisoned byte and a table indexed by one, each
   reported in ct_test.dx, and two marked computations that are not;
   with AES-CBC's mark taken out the aes test fails at the branch.
   subtle built with `-DDX_CT_NO_BARRIER` is run as well and what it
   reports logged rather than required: gcc 13 at -O2 keeps the masks'
   arithmetic without the barriers, as `TestSecretNoBranch` found, and
   a conditional move is no report. Under the LLVM backend the marks
   are the bridging C's, untested here.

   Valgrind's CPU has no AVX-512, VAES or VPCLMULQDQ, so the widest
   kernels of AES-GCM, Poly1305 and ChaCha20 are not run under it.
   `TestCtMsan` runs the same tests built under MemorySanitizer, with
   the same marks as its own, on the real CPU (docs/secrets.md, "The
   wide kernels on the real CPU"). Against the alternative below, the
   C library needed no instrumenting: its interceptors were enough.
   CI's `ct-msan` job runs it as the CPU is and under
   `DEOX_CPU=-avx512`. On every push to main (a prose-only push runs
   no job of ci.yml), on the local runners,
   whose CPUs have AVX-512, VAES and VPCLMULQDQ, it checks both widths
   of the wide kernels, or fails. On a pull request that touches what it
   checks, on GitHub's hosted
   runners, it checks the 256-bit width on a CPU with VAES, which every
   hosted runner sampled on 2026-12-14 had, and the 512-bit width when
   the runner has AVX-512; its log says which, in its "AES-GCM widths
   checked:" line or its warning (docs/threat-model.md, "The 512-bit
   kernels in CI"). As code, the `cpu-masks` job runs both widths.
   Both are checked too by `@ct_test`, by review, and by `TestCtMsan` on
   a machine of each kind.

   The checker's rule for internal imports compared a package's
   absolute directory with a relative root and refused every internal
   import of std under it, as testrun's tests name the library; it
   compares absolute paths now (`TestStdInternal`).
5. **Differential fuzzing against libcrypto.** The fuzz functions of
   piece 4's last kind, skipped as `TestPublicKeyOpenSSL` is where
   there is no libcrypto to link. Test: their corpora, which hold the
   edge cases of the vector files as seeds.

   *Done.* std/crypto/pkey/differential_test.dx, in `pkey` because it
   links libcrypto already: its tests are skipped where there is none,
   and the file binds what `pkey.dx` does not, EVP's one-shot digest,
   `HMAC`, `PKCS5_PBKDF2_HMAC`, HKDF through `EVP_PKEY_CTX`, the AEAD
   cipher contexts and raw X25519 and Ed25519 keys. Seven fuzz
   functions, each panicking on the first difference with both
   answers in hex: `digests_agree` (SHA-1, the six SHA-2, the four
   SHA-3), `hmac_agrees` (over SHA-1, SHA-256, SHA-384, SHA-512 and
   SHA3-256), `hkdf_agrees` (over SHA-256 and SHA-512, up to 160
   bytes; libcrypto refuses a key of no bytes, which std derives from,
   so that input is left out), `pbkdf2_agrees` (over SHA-1 and SHA-256,
   1 to 4 iterations), `aead_agrees` (AES-128-GCM, AES-256-GCM and
   ChaCha20-Poly1305: the sealed bytes, ciphertext and tag),
   `x25519_agrees` (the public key, and the shared secret with a peer of
   any 32 bytes, where both must agree or both refuse) and
   `ed25519_agrees` (the public key, and the signature byte for byte:
   Ed25519 is deterministic). Their seeds are the vector files' edge
   cases: lengths around SHA-2's blocks and SHA-3's rates, HMAC keys
   shorter and longer than a block, Wycheproof's X25519 peers of low
   order, past the field and with the top bit set, and RFC 8032's first
   two seeds. Each was fuzzed for a minute on a desk against OpenSSL
   4.1, 13,000 to 35,000 runs; nothing differed. SHAKE, KMAC, BLAKE2
   and XChaCha20 are left out: the first three need other EVP calls
   than these (an output length, a MAC context), and OpenSSL has no
   XChaCha20.
6. **`@ct_test` coverage.** Waits for docs/secrets.md step 5. A
   `@ct_test` for each promise of piece 3, and `TestCtCoverage`.
   Test: `deox test -ct` over std/crypto passing on a quiet machine,
   its figures in the pull request.

   *Done.* `TestCtCoverage` (internal/doc/ct_coverage_test.go) reads
   the doc comments of every exported function and method under
   std/crypto through internal/doc. A promise is "constant time",
   "takes the same time", "in time that does not depend on" or "in
   time that depends on ... alone", and "not constant time" is not
   one. Each promise must be called by a `@ct_test` of its package,
   found by walking the test's body for the call. The fifteen
   promises this piece names are kept in a list the test also checks,
   so that rewording one of those doc comments fails rather than
   dropping its test. The new timing tests are `subtle.equal`, `hmac`'s
   `verify`, `Mac.verify` and `equal`, the `open` of `aesgcm` (both
   forms) and `chacha20poly1305` on a forged tag, `bcrypt.verify`,
   `password.verify` over an Argon2id, a scrypt, a bcrypt and a PBKDF2
   string, `curve25519`'s `Point.plus` and `ed25519`'s `Signer.sign`.
   Those of a comparison take their input through `ct.forged` in
   std/internal/ct: from zero bytes a forgery right but for its last
   byte, from random bytes one wrong from its first, so that a
   comparison stopping at the first difference is slower on the first
   class. The AEADs' `open` now says that a forged tag is refused in
   time that does not depend on how many of its bytes are right.
   `deox test -ct DIR/...` did not reach the packages' runs, so it
   timed nothing: it now gives them `-ct` and `-cttime`, and times one
   package at a time unless `-p` says otherwise (TestTestTreeTimes).
   Run as `deox test -ct -cttime=10s std/crypto/...` on an AMD Ryzen
   AI MAX+ 395 under Linux with GCC 16.2, a desktop with other work
   on it, all 37 timing tests passed, |t| at most 5.3
   (`scalar_mul_add`) and 3.6 (`poly1305.verify`), the rest at most 2.0.
   That is one machine and one backend; a self-hosted quiet runner
   (the first open question) is still where it should run.
7. **The threat model page.** `docs/threat-model.md` as above,
   with the evidence of steps 1 to 6 by name, and the audit's scope.
   Test: internal/tutorial over it; `TestCtCoverage` reading its
   table.

   *Done.* docs/threat-model.md has the adversary, what is secret,
   the packages in the language and over libcrypto with what the glue
   answers for, the targets the promises hold on, and a table of the
   23 functions whose doc comments promise constant time with the
   timing tests that call each. It then gives the evidence by kind:
   the Wycheproof and ACVP commits and their tests, `TestSecretNoBranch`,
   `TestCtValgrind` and its sixteen packages, the fuzz and differential
   fuzz functions, and the `declassify` calls by package. It ends with
   the trust base, the known gaps (the scalars on the stack first) and
   the scope it proposes for an audit: the packages in the language,
   `pkey`'s glue, `subtle`, and the barriers and wipe, not libcrypto.
   `TestCtCoverage` now reads that table: a promise without a row, a
   row whose function no longer promises, and a test named that does
   not exist or does not call the function each fail it. The page is
   one of internal/tutorial's like every page under docs/. No audit is
   done or commissioned.
8. **Scheduled fuzzing**, if the author wants the job: a workflow on
   a schedule that fuzzes each function for a few minutes and keeps
   the corpus between runs. Test: one run, by hand.

   *Done.* .github/workflows/fuzz.yml runs `scripts/test.sh ci-job
   fuzz` on one `ubuntu-24.04` runner, Mondays at 04:17 UTC, and not
   on a fork's schedule. The job fuzzes each of the 30 `@fuzz`
   functions of std/crypto, in thirteen packages, for `FUZZTIME` (two
   minutes) one after another, goes on past a failure and fails at the
   end naming each; `FUZZ_PACKAGES` gives it other directories. The
   inputs that reach new code, under `$DEOX_CACHE/fuzz`, are restored
   from the Actions cache before a run and saved after it, failed or
   not, so a run starts where the last stopped. An input that fails is
   written to its package's `testdata/fuzz` and uploaded as the
   `fuzz-failures` artifact, to be committed so that the tests run it
   from then on. At two minutes a function the run is some seventy
   minutes a week of a public repository's free Linux minutes.
   `workflow_dispatch` takes the time per function, and a pull request
   that changes the workflow runs it at ten seconds a function: that
   was the run by hand, on the pull request of this step, in eleven
   minutes, each function 1,024 to 308,224 runs and none failing.

   Since #1091 it also runs after main's CI when its work last ran
   more than a day ago, in two jobs, std/crypto's functions and the
   rest of std's, each with a corpus of its own. #1091's way of
   telling that a run was due counted a run that was not as one that
   was, so from 7 December it did no work, until #1368 on 8 December
   (`scripts/ci-due.sh`, a stamp of the last run that worked).

## Open questions

- **Where `-ct` and fuzzing run.** GitHub's runners are shared and
  noisy, which dudect fails on; a quiet machine is a self-hosted
  runner. Scheduled fuzzing costs runner minutes. Both are the
  author's call, and neither blocks steps 1 to 5.
- **cryptofuzz and OSS-Fuzz.** Whether to apply, after step 5, once
  a package can be built as a C library.
- **Where the poison builtin lives.** *Settled on the issue:* in
  `std/internal/ct`, out of programs' reach (SPEC §8.4), and what marks
  secrets is `@test` files of the packages they test, which
  `TestCtValgrind` runs under Memcheck. Step 4 says how far the drivers
  of steps 1 and 2 moved.
- **The ACVP files' licence and size.** They are public domain, as
  NIST's works are; the job fetches a sparse checkout of the
  directories it reads.
- **A security policy.** A `SECURITY.md` saying how to report a
  vulnerability is what an auditor and a user look for first. It is a
  page of the repository, not of this sketch, and the author's to
  write.
