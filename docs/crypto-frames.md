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

`TestCryptoFrames` runs each probe under C and LLVM, fast and release,
with native CPU features and with `DEOX_CPU=none`. Existing packages
also retain their intermediate amd64 kernel masks. A clean row becomes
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
safety. In particular, they do not resolve ML-DSA timing issue
[#1817](https://github.com/poolpOrg/deox/issues/1817), or the connection-task
traffic-key lifetime probes in
[#1828](https://github.com/poolpOrg/deox/issues/1828).

The AES instruction inspection builds its package's tests for freestanding
amd64 and arm64 targets. Its hosted frame probe is excluded there because
it reads environment variables; the instruction inspection still runs.
AES-GCM's forged-open regression uses this same scanner and distributed
control, including on Android, with its plaintext checks retained for
CPUs that provide the 512-bit kernels.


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

This is the first bounded part of
[#1828](https://github.com/poolpOrg/deox/issues/1828). It exercises the
connection's cryptographic core in a controlled task, not the UDP driver
or its background tasks. Real connection shutdown, HTTP/2, HTTP/3 and
HTTPS task lifetimes still need dedicated probes. The scanner's limits
above apply here too; a clean row does not establish complete erasure.
