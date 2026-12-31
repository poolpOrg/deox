# Cryptographic frame probes

The probes added for [#1823](https://github.com/poolpOrg/deox/issues/1823)
read the 64 KiB below a caller immediately after a cryptographic operation
returns. The caller holds ordinary strings, not a secret-bearing key
object that would defer the scrub until the caller returns. Key objects
are constructed and dropped inside a separate `@noinline` function.
`internal/frames` supplies the snapshot and the control: a plain
function plants markers at both ends of a frame, and the scan must see
its deep marker and a shallow marker within 512 bytes. The blind zone is
logged for each build.

The control proves the scan reads a frame, not that it reads the
operation's. Each probe's helper therefore calls `frames.calls()` first,
which records where the frames of the helper's own calls begin, and each
row prints that depth below the test's frame as `reach`. The Go tests
require a reach of 0 to 32 KiB, inside the 64 KiB read; a row read from
another task's stack has none. Before this, AES-GCM's helper inlined a
64 KiB array under LLVM, its seal and open ran below the read, and every
row was clean for that reason alone
([#2395](https://github.com/poolpOrg/deox/issues/2395)).

`TestCryptoFrames` runs each probe under C and LLVM, fast and release,
with native CPU features and with `DEOX_CPU=none`. Existing packages
also retain their intermediate amd64 kernel masks. Each package is
built once per backend and mode, and that binary runs under each mask,
its fuzz corpora too: the runtime reads `DEOX_CPU` when the program
starts, and no part of a build reads it
([#2436](https://github.com/poolpOrg/deox/issues/2436)). A clean row becomes
an assertion after measurement; a finding remains visible in the log
with its issue. No test treats a scanner failure as secret residue or
as a successful control.

The new probes cover these representative operations:

| Package | Operation | Patterns searched |
|---|---|---|
| mldsa | ML-DSA-44 key generation and deterministic signature | seed, message |
| mlkem | ML-KEM-768 key generation, encapsulation and decapsulation | seed, encapsulation randomness, shared secret |
| slhdsa | SLH-DSA-SHAKE-128f key generation and deterministic signature | secret seed and PRF seed, message |
| x448 | agreement | private scalar, peer input, shared secret |
| ed448 | signature | seed, message |
| ecdh | P-256 agreement | both private scalars, shared secret |
| ecdsa | P-256 SHA-256 signature | private scalar, message |
| rsa | PKCS#1 SHA-256 signature with an existing test fixture | private exponent, message |
| aes | AES-256 CTR | key, plaintext |
| aeskw | wrap and unwrap | wrapping key, wrapped key material |
| bcrypt | cost-4 hashing | password, public salt |
| scrypt | N=16, r=1, p=1 derivation | password, public salt, derived key |
| blake3 | keyed hashing and derivation: one-shot, string/byte streaming, XOF snapshot and unfinished drop, ten empty/block/tree boundary sizes | key, message, chaining state, cached output |
| password | Argon2id hashing, 7168 KiB, 5 passes, one lane | password, public salt |
| hpke | X25519/HKDF-SHA256/AES-128-GCM seal and open | input key material, plaintext |
| tls | server handshake and record exchange | certificate's private EC scalar, plaintext |

The small bcrypt and scrypt parameters keep probes cheap; they are test
parameters, not recommendations for storing passwords. The password
wrapper uses its enforced minimum cost. The TLS probe uses an ephemeral
loopback listener and existing certificate fixtures, and scans the same
task that performs the server exchange. Its peer runs in another task.
RSA, ECDSA, ECDH and TLS use OpenSSL: their results include a foreign
library boundary and do not imply that deox controls OpenSSL's wipes.
`DEOX_CPU` changes deox dispatch; it does not disable OpenSSL CPU features.

The BLAKE3 repair ([#1839](https://github.com/poolpOrg/deox/issues/1839))
holds all 100 rows clean on both backends and build modes. Its initial
one-shot probe left both key pieces and all four message pieces on
macOS arm64 with Apple clang 21. The owned keyed/derivation hasher and
XOF snapshot now wipe their stored state; generic helper instances
carry a secret mode marker so their frames join the existing scrub.
The plain-hash instances carry an ordinary byte and do not scrub.

`new_keyed` and `new_derive_key` now return `SecretHasher`, whose `xof`
returns `SecretOutput`. Explicit `Hasher` or `Output` annotations on
these paths must change; ordinary inferred calls keep their spelling.
Neither secret type can be copied. A snapshot owns its state and can
outlive its hasher. Input and result strings remain ordinary strings,
not automatically wiped secret storage.

Bcrypt's public salt is logged, but its password pieces are asserted
absent ([#1840](https://github.com/poolpOrg/deox/issues/1840)): salt
residue must not hide a password regression, and does not imply password
disclosure. All package rows now assert their required pieces absent;
Linux CI measures the same expectations independently.

A probe searches nonzero, aligned 16-byte pieces of its known inputs and
selected outputs. It does not recognize every transformed key schedule,
lattice coefficient or foreign bignum representation. It cannot see
registers, heap allocations, bytes overwritten by the scanner, or frames
deeper than 64 KiB. One parameter set and message size do not cover every
algorithm path. These tests complement the existing vector, ownership,
wipe and constant-time tests; they are not a proof of erasure or timing
safety. Timing is checked separately; the ML-DSA reduction repair for
[#1817](https://github.com/poolpOrg/deox/issues/1817) is documented in
[postquantum.md](postquantum.md).

The AES instruction inspection builds its package's tests for freestanding
amd64 and arm64 targets. Its hosted frame probe is excluded there because
it reads environment variables; the instruction inspection still runs.
AES-GCM's forged-open regression uses this same scanner and distributed
control, including on Android, with its plaintext checks retained for
CPUs that provide the 512-bit kernels. Found on 2026-12-30 (#2395):
its LLVM rows did not cover the call they scanned (the test's helper
inlined a 64 KiB array) until #2395's first PR kept that array out of
line, and the keys it searched for were the hardware round keys or the
raw key, which the portable schedule does not contain. A probe that
covered the call and searched for the cipher's own bytes found that,
under the LLVM backend, a seal or a forged open left a copy of the
whole cipher: on amd64 50 or 51 of its sixteen-byte pieces with the
hardware kernels (the AES key schedule, the secret h fields and H's
powers), 49 with `DEOX_CPU=none` (the schedule and the h fields), and
on macOS arm64 pieces of H's powers (CI run 52821526163). The bridge
from LLVM-built code into the cipher's C entry copied it by value,
above the entry's scrub, until #2395's second PR passed it by address;
`TestBridgeCopies` (internal/cgen) holds the bridges of these packages
to no such copy. Each row of `TestAesGcmFrames` now counts the
cipher's own bytes too, and every row of both backends is held and
clean on amd64 and on macOS arm64 (CI run 52831265587). No plaintext
was found. Linux arm64's rows, logged and not held until then, read
all clean with a covering read in main's run of f9793ff61 (CI run
52843558830), and are held there since.


### Reused QUIC task stacks

`TestConnectionTaskFrames` runs the native QUIC handshake and packet
protection core inside a task, joins it, then scans the same pooled stack
from a second task. `DEOX_WORKERS=1` makes reuse deterministic; the native
test requires equal stack anchors. A separate control plants four pieces
and must recover all four after reuse. The shared scanner now lives in
`internal/frames` so both crypto and network packages can use it.

The probe covers a TLS 1.3 QUIC handshake for AES-128-GCM, AES-256-GCM and
ChaCha20-Poly1305, application traffic in both directions, header
protection and key updates, followed by handshake teardown. It searches
for handshake and application traffic secrets, packet and header keys,
and updated secrets and keys. Both backends, fast and release builds,
and native and disabled CPU dispatch must leave zero recognized pieces.
The harness sets `DEOX_CONNECTION_FRAMES=1`; the native probe otherwise
returns without scanning, including in ordinary parallel package tests.

### Real connection lifetimes

`TestConnectionLifetimeFrames` completes the connection-lifetime coverage
in [#1828](https://github.com/poolpOrg/deox/issues/1828). It runs loopback
QUIC, HTTPS over HTTP/1.1 and HTTP/2, and HTTP/3 drivers through
three records or request/response exchanges, plus a plain HTTP exchange. QUIC, HTTPS and HTTP/3 are also stopped
by cancelling their parent context. HTTP/1.1 uses short connections, so
its cancellation case follows completed requests, not a partial body.
HTTP/3 uses its direct client and server APIs, not HTTPS Alt-Svc selection.

The Go harness copies the standard library into a temporary directory and
inserts native test observers at driver entry and secret installation.
Production builds have no observer or key-log API. With one worker and
256 KiB stacks, observers record each task's stack identity and role.
After shutdown, reader tasks hold recovered stacks until every recorded
identity has been recovered; a newly allocated stack cannot count as a
replacement. Each snapshot covers the existing scanner's bounded 64 KiB
window. Missing roles, unrecovered stacks or missing secret references
fail the test. A planted control must recover exactly four pieces.

TLS observers retain ASCII key-log lines and decode the traffic secrets
and derive AES-128-GCM keys only after snapshots. QUIC observers retain
independent copies of handshake and application traffic secrets; packet
and header keys are likewise derived after snapshots. Public Initial keys
are excluded. Plain HTTP is a zero-secret control. Both C and LLVM, in
fast and release builds, must report zero recognized pieces for all nine
lifetime scenarios. Linux and macOS frame jobs require this matrix.
The cryptographic-core matrix above covers additional cipher suites and
key updates; the real-driver matrix does not cover every resumption,
renegotiation, partial-body or protocol-selection path.

These probes also exposed three shutdown problems. Closing a QUIC listener
now wakes pending and subsequent accepts with `LocalClosed`. An HTTP/2
client's idle guard wakes when its connection ends. Closure-capture
destruction preserves task-group membership while cancellation remains
disabled, so dropping the last captured group handle cannot join its own
task. Native regressions cover each behavior. These repairs allow the
probe to recover the actual connection stacks instead of accepting a
clean but unrelated stack. The scanner's limits above still apply: clean
rows are bounded observations, not proof of complete erasure.
