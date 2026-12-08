# QUIC and HTTP/3: a design sketch

Status: being built. Steps 1 to 15 of "How it would be built" are
done: HTTP/3 bodies that stream, session resumption, 0-RTT, datagrams
and connection migration among them, and their *Done* paragraphs say
what was built and how it is tested
([#737](https://github.com/poolpOrg/deox/issues/737)), and what comes
later is listed after them. It is written to decide how deox
should get QUIC (RFC 9000, 9001, 9002) and HTTP/3 (RFC 9114, with
QPACK, RFC 9204): written in the language or bound from C, how its
streams meet tasks and `io`, and how its loss recovery is tested so
that a failure can be replayed.

Issue: [#66](https://github.com/poolpOrg/deox/issues/66).

## Why

A service that talks to browsers or to mobile clients is asked for
HTTP/3. A network program that wants many ordered streams over one
connection, with no head-of-line blocking between them and with a
connection that survives a change of address, wants QUIC itself: a
replication protocol, a tunnel, a game's state. Today the library has
TCP and UDP sockets (`net`), TLS as a binding to OpenSSL
(`crypto/tls`), and HTTP/1.1 and HTTP/2 (`net/http`, `net/http2`,
`net/https`). A program that needs QUIC has nowhere to go but C.

QUIC is also the protocol where most bugs are timing: a lost ACK, a
probe timeout that fires during a handshake, a congestion window that
collapses under reordering. Those are what deterministic simulation
(docs/simulation.md) was designed to find, and a QUIC stack is a test
of that design as much as a user of it.

## Native or bound

The first decision. Four ways are open:

| | written in deox | ngtcp2 + nghttp3 | quiche | msquic |
|---|---|---|---|---|
| language | deox | C | Rust, with a C API | C |
| I/O | none: a machine fed datagrams and the time | none: the caller passes datagrams and the time | none, the same | its own threads and sockets |
| TLS | the handshake from somewhere (below) | a crypto backend: OpenSSL ≥3.5, quictls, BoringSSL, wolfSSL, GnuTLS | BoringSSL, built with it | Schannel or quictls |
| packaged | nothing to install | in Debian and Homebrew, not in every base system | built with cargo | packaged on few systems |
| under simulation | every decision is the program's | the transport's decisions are the library's: they repeat for a seed, but are outside what the simulator can make small | as ngtcp2 | callbacks from threads of its own, which the simulator refuses |
| capabilities (#19) | `net`, at `bind_udp` | `ffi` for whoever binds it outside std; a second C library a program links | as ngtcp2, and a Rust toolchain to build | as ngtcp2 |
| safety | the checks of SPEC §2.6 on every byte a peer sends | memory-unsafe parsing of every byte a peer sends | Rust's | C's |
| effort | the most: a transport, its recovery, and QPACK | a binding of two libraries' APIs and their callbacks | a smaller binding, a harder build | a binding, and a scheduler fight |

msquic is out: a library that runs its own threads and calls back from
them is what SPEC §6.2's scheduler and the simulator both refuse.
quiche is out for the build: the toolchain is one Go module and a C
compiler (CONTRIBUTING.md), and a Rust build in the middle of it is
more than a protocol is worth. Between ngtcp2 and a native stack:

- **Safety.** QUIC's parsers read, from anyone on the network, lengths
  that index into the same datagram, stream offsets that index into
  reassembly buffers, and ACK ranges that subtract from each other.
  That is where C stacks have had their memory bugs. Written in
  deox, each of those is a bounds check that panics (§2.6), and a
  fuzzer's crash is a trace, not an exploit. This is goal 1 of SPEC §1,
  and the reason `net/http2` and its HPACK are written in the language
  rather than bound from nghttp2.
- **Simulation.** ngtcp2 is sans-I/O, so a test can drive it with
  virtual time and a seeded lossy link, and its runs would repeat. But
  the simulator's shrinking (docs/simulation.md, step 7) works on the
  decisions the runtime makes, and the choices that matter in a QUIC
  bug, which packet to retransmit, when the PTO fires, how the window
  grows, would be inside a C library the simulator only counts as
  foreign code.
- **Speed.** ngtcp2 is fast and tuned. A native stack starts slower,
  and the AEAD is most of the cost per packet: `aesgcm` here is
  constant-time software without the processor's AES instructions.
  That is a question for the crypto packages (see the open questions,
  and #72), not for the transport.
- **Effort.** Native is several thousand lines: the wire format, the
  packet protection, the connection's states, streams and flow control,
  loss recovery and congestion, and QPACK. `net/http2` is about 2,800
  lines with HPACK, and is the template for most of it.

**Decision: QUIC and HTTP/3 are written in deox**, as
`std/net/quic` and `std/net/http3`, each a machine without I/O that the
tasks owning a socket feed, as `net/http2/conn.dx` is. The packet
protection uses the library's own `aes`, `aesgcm`, `chacha20poly1305`
and `hkdf`, which already exist and need no C. Only the TLS 1.3
handshake is left to decide, and it is the first open question.

## The handshake

QUIC does not run TLS over a stream of records. It takes TLS 1.3's
handshake messages and carries them in CRYPTO frames, and takes the
secrets TLS derives at each level to protect its own packets (RFC
9001 §4). So a QUIC stack needs from TLS: handshake messages in and
out by level, the secrets as they are made, and the transport
parameters carried in an extension. `crypto/tls` today is a binding to
OpenSSL's records over a `net.Conn`, which gives none of that. Two
ways give it:

- **OpenSSL's QUIC interface**, `SSL_set_quic_tls_cbs`, added in
  OpenSSL 3.5. `crypto/tls`'s context, certificate loading and
  verification carry over, and the handshake is OpenSSL's. But Ubuntu
  24.04 and Debian 12 ship OpenSSL 3.0, LibreSSL on OpenBSD has no
  such interface, and BoringSSL's is a different one; QUIC would need
  a newer OpenSSL than the rest of the library, on systems that do not
  have it.
- **A TLS 1.3 handshake in deox**, for QUIC only: no records, no
  TLS 1.2, no renegotiation. The key exchange is `x25519` and `ecdh`,
  the schedule is `hkdf` over `sha256` and `sha384`, the signatures are
  `ecdsa`, `rsa` and `ed25519`, and the chain is verified by `x509`
  against the system's roots, all of which exist. It is the larger
  piece of security-critical code of the two, and it is what Go's
  `crypto/tls` does for its QUIC API.

The step that needs it is step 3; steps 1 and 2 are the same either
way.

**Decision: the handshake is written in deox**, for QUIC only, as
the second way has it (#66). QUIC then needs no newer OpenSSL than the
rest of the library, and the handshake is a machine without I/O like
the rest of `std/net/quic`.

## The idea

```
import "net/quic"

let conn = quic.dial("example.com:443", quic.config(["h3"]))?
let s = conn.open_stream()?             // bidirectional, ours
s.write("hello")?
s.close_write()                         // FIN
let reply = io.read_all(&s)?

let l = quic.listen(":4433", quic.server_config("cert.pem", "key.pem", ["myproto"]))?
let conns = task.group()                // the connections end with it
loop {
    let mut c = l.accept()?
    conns.start(fn() { discard serve(&c) })
}

fn serve(c: mut quic.Conn) -> Result[(), quic.Error] {
    with sc = task.scope() {
        loop {
            match c.accept_stream() {
                Ok(s)  => sc.start(fn() { return echo(s) })
                Err(_) => break             // the connection closed
            }
        }
        sc.wait()?
    }
    return Ok(())
}
```

- **A connection** is driven by one task, the connection's loop, that
  owns the machine, reads datagrams, fires timers and writes what the
  machine has to send. Every other task reaches it through a handle,
  `quic.Conn`, which is `@shareable` and sends it requests on a
  channel, as `net/http2`'s client handle does. A listener's socket is
  shared by every connection that arrived on it; its loop reads
  datagrams and hands each to its connection by the destination
  connection ID.
- **A stream** is a `quic.Stream`, an `io.Reader` and an `io.Writer`
  (`std/io`): `read(max)` parks until data is there in order and
  returns "" at the peer's FIN; `write(data)` parks while the peer's
  flow control window is shut. `close_write()` sends FIN,
  `reset(code)` and `stop_sending(code)` are RFC 9000's two ways to
  abandon a direction, and dropping a stream that is not finished
  resets it, so a task that ends early does not leave the peer
  waiting. Unidirectional streams are a `SendStream` or a `RecvStream`.
- **Scopes** (docs/scopes.md) are how a server runs its streams: a
  stream is moved into the child that serves it, and the scope's end is
  the connection's. A cancelled child's stream is dropped, and so
  reset. The connection's stop channel, as `net.Conn.set_stop`, ends
  every wait on it with `Cancelled`.
- **Errors** are `quic.ConnError`: the connection was closed by the
  peer (its code and reason), by this side, by the idle timeout, or
  reset statelessly; a stream was reset or stopped (its code). `as_io()`
  makes it the `io.Error` an `io.Reader` returns, `Cancelled` for a
  stop, `Data` for the rest with the message. (`quic.Error` was
  already the error of the wire format, step 1's, and keeps that name.)

## The machine

`quic.Machine` is the protocol without I/O: `feed(datagram, from,
now)`, `poll_send(now) -> Option[(string, string)]` (a datagram and its
destination), `next_timeout() -> Option[int]` (nanoseconds of a monotonic clock), `on_timeout(now)`,
and the stream operations. Time is passed in, never read, so a test
gives it whatever clock it likes; randomness (connection IDs, the
stateless reset token) comes from a source the config holds,
`crypto/rand` by default and a seeded one in a test. Everything the
protocol decides is in here; the tasks of the previous section are a
few hundred lines around it.

Bounds, each a field of `quic.Limits`, against a peer that means harm,
as `net/http2` has them: streams open at once, both directions; the
reassembly buffer per stream and per connection (data past the window
is a FLOW_CONTROL_ERROR, out-of-order data within it is held up to the
limit); ACK ranges per frame; CRYPTO data buffered before the
handshake can consume it; connection IDs the peer may issue
(`active_connection_id_limit`); the amplification limit of three times
what an unvalidated address sent (§8.1), and Retry for address
validation under load; PATH_CHALLENGE and empty frames per second.

## Loss recovery and congestion

RFC 9002 as written: RTT estimation, ACK-eliciting packets per packet
number space, loss detection by packet and by time threshold, the
probe timeout, and NewReno with its slow start, recovery and
persistent congestion. Pacing spreads a window over the RTT. CUBIC
(RFC 9438) is a later step, behind the same interface, so that a test
can name the controller it runs.

These are tested two ways:

- **Inside the machine**, a test wires two machines over a link in
  deox that drops, duplicates, delays and reorders datagrams by a
  seed, and advances a clock of its own to the next timeout of either.
  Nothing parks and nothing reads the real clock, so this runs today,
  before the simulator has a network, and a failing seed is a test of
  its own. RFC 9002's cases are written as such tests: a single lost
  packet recovered by the time threshold, a tail loss recovered by the
  PTO, persistent congestion collapsing the window.
- **Under the simulator** (docs/simulation.md), once it simulates UDP
  (its step 4): the same transfers over `quic.dial` and `quic.listen`,
  with the network's latency, loss and partitions as faults, under a
  hundred seeds. This tests the tasks as well as the machine.

## HTTP/3

`std/net/http3` is RFC 9114 over `quic`: a control stream with
SETTINGS, a request on each bidirectional stream as HEADERS and DATA
frames, QPACK's encoder and decoder streams, and GOAWAY. Requests,
responses and handlers are `net/http`'s, as `net/http2` takes them, so
a handler serves all three versions. QPACK first runs with a dynamic
table of size 0, which RFC 9204 allows and every peer accepts, and
gains the dynamic table in a step of its own. `net/https` then
advertises HTTP/3 with Alt-Svc and serves it on the same port over
UDP, and its client uses it for an origin that advertised it.

Bodies are strings held whole in `net/http` today; streaming bodies
are #65's, and HTTP/3 follows whatever it settles.

## Interop

The machine-level tests are against the RFCs' own vectors and against
this stack's other end. Against another implementation:

- **aioquic** (Python), as the library's tests already use Python's
  `cryptography` and `pynacl`: a test starts its server and dials it,
  and dials ours with its client, skipping, saying so, where it is not
  installed, and CI's job installs it.
- **curl** built with HTTP/3, where the system has one, for
  `http3` against a server of this library.
- The **QUIC interop runner**'s test cases (handshake, transfer,
  retry, resumption, key update, multiplexing, loss) as the checklist
  of what the interop tests cover; the runner itself needs Docker, and
  is for a manual run, not for CI.

## Capabilities and the checker

`quic.listen` and `quic.dial` call `net.bind_udp`, so they use `net`,
and `random` for the connection IDs and the handshake's keys;
`quic.load_server_config` reads its files, `fs`. The machine uses
`random` and nothing else. Step 6 added one `@builtin`, `net.Udp.set_stop`,
which acquires nothing, and no root of docs/capabilities.md's table. This sketch adds no syntax and no
checker error: it is library code, and its errors are values.

## Alternatives not taken

- **ngtcp2 and nghttp3**, bound. The closest second: smaller, faster to
  get, and well tested. Not taken for the reasons above: the bytes a
  peer sends are parsed by C, the decisions a simulated run would shrink
  are in C, and a program that uses QUIC links two libraries more.
- **OpenSSL's own QUIC stack** (3.2 client, 3.5 server), which would
  extend `crypto/tls`'s binding. It owns its sockets through BIOs and
  its timing through its own event loop, offers only NewReno, has no
  HTTP/3, and needs the OpenSSL that most systems do not ship yet.
- **A QUIC that blocks a thread per connection.** SPEC §6.1's tasks
  park; nothing here needs more.

## How it would be built

Each step stands alone, with its own test:

1. **The wire format.** `std/net/quic` with the variable-length
   integers (§16), the long and short packet headers, Version
   Negotiation and Retry (§17), every frame of §19 encoded and parsed,
   and the transport parameters (§18), each parse refusing what is
   malformed with the error code a peer would be closed with
   (FRAME_ENCODING_ERROR, TRANSPORT_PARAMETER_ERROR, PROTOCOL_VIOLATION).
   No connection yet. Test: RFC 9000's examples of §16 and Appendix
   A.1, a round trip of every frame type and of the transport
   parameters, and each malformed case refused with its code.

   *Done.* `std/net/quic` is the wire format of version 1 and nothing
   that sends it, and builds for every target, `none` and `wasi`
   included, since it uses nothing of the system. `read_varint`, `put_varint` and `varint_len` are the
   integers of §16; a value is read in any of its lengths, and only a
   frame's type must be written in its fewest bytes (§12.4), or the
   payload is refused with PROTOCOL_VIOLATION. `parse_header` reads a
   packet's header as far as can be read before header protection is
   removed: the type, the version, the connection IDs, an Initial's
   token and the Length, and where the packet number starts and the
   packet ends, so that coalesced packets are read one after another
   and the first byte's protected bits are kept as they came. A long
   header of another version is read as RFC 8999's invariants have it,
   with IDs up to 255 bytes, as `Unsupported`, for a server to answer
   with a Version Negotiation. A header that does not parse is an
   Error with PROTOCOL_VIOLATION whose only use is to say why the
   datagram was dropped. `long_header`, `short_header`,
   `retry_packet` and `version_negotiation` write them; a long
   header's Length is in two bytes, as RFC 9001's examples write it,
   so that a sender can fill it in last. `Frame` is an enum of every
   frame of §19 but DATAGRAM (RFC 9221), with `encode`, `kind` and
   `is_ack_eliciting`; `parse_frames` takes a run of PADDING as one
   `Padding(n)`, and refuses with FRAME_ENCODING_ERROR, with the frame
   type in the Error, an unknown type, a frame cut short, an ACK whose
   ranges go below packet 0 or count more ranges than it has bytes,
   STREAM or CRYPTO data that ends past 2^62 - 1, an empty NEW_TOKEN,
   MAX_STREAMS or STREAMS_BLOCKED past 2^60, and a NEW_CONNECTION_ID
   whose ID is not 1 to 20 bytes or that retires past itself. Which
   frames a packet type may carry is the connection's to check, at
   step 4. `Params`, `encode_params` and `decode_params` are §18's
   transport parameters with their defaults; the encoder leaves out a
   parameter at its default, and the decoder passes over the ones it
   does not know and refuses with TRANSPORT_PARAMETER_ERROR one given
   twice, one out of §18.2's range, a value that is not exactly one
   integer, and a server's parameter from a client. An encoder panics
   on a value the wire cannot carry, as a program's own mistake.
   Tested by `std/net/quic/quic_test.dx`: the four integers of §16 and
   the edges of each length; the headers of RFC 9001's Appendix A
   (the client's and the server's Initial, the Retry, the short header
   of A.5) written byte for byte from their fields and read back; A.2's
   payload, a CRYPTO frame then PADDING, read; coalesced packets, an
   unsupported version and a Version Negotiation; every frame type
   through an encoding and a parse, together and alone; the parameters
   with every field set through an encoding and a parse, a client's on
   the wire, and an unknown and a reserved parameter passed over; and
   twelve malformed headers, twenty-two malformed payloads and
   nineteen malformed parameter lists, each refused with its code.
2. **Packet protection.** The initial secrets from the destination
   connection ID (RFC 9001 §5.2), AES-128-GCM, AES-256-GCM and
   ChaCha20-Poly1305 for payloads, AES and ChaCha20 header protection
   (§5.4), packet number encoding and recovery (RFC 9000 §17.1,
   Appendix A.2 and A.3), the Retry integrity tag (§5.8) and key update
   (§6). Test: RFC 9001's Appendix A, every packet of it protected and
   unprotected byte for byte, and RFC 9000's Appendix A.2 and A.3.

   *Done.* `std/net/quic/protect.dx`, over the library's `hkdf`,
   `aesgcm`, `chacha20poly1305`, `aes` and `chacha20`, with no C and
   no `@build`. A `Suite` is one of TLS 1.3's three that QUIC uses,
   `suite_of` takes TLS's code for it, and `expand_label` is RFC
   8446's HKDF-Expand-Label over its hash, SHA-384 for AES-256-GCM.
   `initial_secrets` and `initial_keys` are §5.2's from the client's
   first destination connection ID; `keys` makes a `Keys`, one
   direction at one level, from a secret: "quic key", "quic iv" and
   "quic hp", with the AES and GHASH schedules made once. `protect`
   takes a header as `long_header` or `short_header` writes it, ending
   in its packet number, the full number and the payload, and returns
   the packet sealed and masked; a payload too short to sample panics,
   since padding it is the sender's. `unprotect` takes a datagram and
   a `Header` from `parse_header`, which now keeps where the packet
   starts, and the largest packet number of the space, and returns a
   `Packet`: the first byte unmasked, the full number, the header as
   it was sealed, and the payload. One too short to sample, or that
   does not open, is an Error whose only use is to say why it was
   dropped (§5.5). A packet whose reserved bits are set opens, and
   `reserved()` says so: closing with PROTOCOL_VIOLATION is the
   connection's, at step 4, as is which keys to try for a key phase
   bit. `pn_len` and `decode_pn` are RFC 9000's Appendix A.2 and A.3,
   `retry_tag` and `retry_valid` the integrity tag of §5.8, and
   `Keys.next` the keys of the next phase: a secret from "quic ku",
   its key and IV, and the same header protection key. The AEAD
   limits of §6.6 are counted by the connection, at step 4. Tested
   by `std/net/quic/protect_test.dx`: A.1's secrets and keys; A.2's
   client Initial and A.3's server Initial protected byte for byte
   from their payloads and headers, their samples' masks, and opened
   back; A.4's Retry tag, and a Retry for another Initial or with its
   token changed refused; A.5's ChaCha20-Poly1305 short header, its
   key, IV, hp, ku, nonce and mask, protected and opened; a key update
   under ChaCha20-Poly1305 and under AES-256-GCM, whose packets the
   old keys do not open; a packet under the other direction's keys,
   with its tag, its header or its payload changed, and one too short
   to sample, each dropped; and RFC 9000's examples of packet number
   lengths and recovery, the window's edges, and what `pn_len` chose
   decoded back.
3. **The TLS 1.3 handshake for QUIC**, as the first open question
   settles. Test: a handshake between two ends in one process, by
   level, with the secrets each derives equal; a certificate that does
   not verify, or a name that does not match, refused; RFC 8448's
   simple 1-RTT handshake as a known answer where the way taken allows
   one.

   *Done.* `std/net/quic/handshake.dx`, TLS 1.3 in deox as "The
   handshake" decided, with no records. `client_handshake` and
   `server_handshake` make a `Handshake`, which `feed` is given what
   the peer's CRYPTO frames carried at a level, in order, and `poll`
   gives `Event`s: bytes to `Send` at a level, the `Secrets` of the
   Handshake and 1-RTT levels for `keys` (the one to read with and
   the one to write with), and `Complete`. A message at a level that
   does not wait for one is unexpected_message, one past 64 KB is
   CRYPTO_BUFFER_EXCEEDED, and an Error stays: every later feed
   returns it. A client offers the three suites, x25519 and P-256 with
   a share of each, so that a server never needs a HelloRetryRequest,
   which this handshake neither sends nor takes; the schemes ECDSA on
   P-256, P-384 and P-521, RSA-PSS and Ed25519; its ALPN, required; and
   its transport parameters. It verifies the server's chain with `x509`
   against `ClientConfig.roots`, the system's by default, for its name,
   checks the CertificateVerify and the Finished, and answers a
   CertificateRequest with no certificate. A server takes the first of
   its suites and ALPN protocols that the client offers, x25519 before
   P-256, signs with an RSA, ECDSA or Ed25519 key, and refuses a
   legacy session ID with PROTOCOL_VIOLATION (RFC 9001 §8.4). A
   missing ALPN is no_application_protocol, missing transport
   parameters missing_extension, and the parameters are checked by
   `decode_params`. A NewSessionTicket after the handshake was passed
   over here; resumption and 0-RTT came with steps 12 and 13. Client
   certificates are not asked for: a server Config that requires them
   is refused when the listener starts (#1262, #1268).
   Since `x509`, `ecdh`, `ecdsa` and `rsa` are the system's libcrypto,
   the handshake is built on a system only: under `none` and `wasi`,
   `std/net/quic` is still the wire format and the protection. Tested by
   `std/net/quic/handshake_test.dx`: two ends in one process complete
   with the same secrets of each level, whose keys agree, on a P-256,
   P-384, Ed25519 and RSA certificate, under each suite and over a
   P-256 share, with the ALPN, the server's name, the chain and both
   ends' parameters; CRYPTO data a byte at a time; a name that does not
   match, an unknown root, the system's roots and an expired
   certificate refused with bad_certificate, unknown_ca and
   certificate_expired; no protocol or no suite in common; a Finished
   or a CertificateVerify changed refused with decrypt_error; a flight
   at the wrong level, a malformed ClientHello, a ServerHello to a
   server and RFC 8448's ClientHello, which has no ALPN; a
   CertificateRequest answered; and RFC 8448's simple 1-RTT handshake
   as a known answer, its ClientHello read, its shared secret, its
   handshake, master and application secrets, its RSA-PSS
   CertificateVerify verified over the transcript, and both Finished
   values.
4. **The connection machine.** Handshake over CRYPTO frames, the
   packet number spaces, ACKs, streams and their states (§3), flow
   control (§4), connection IDs, CONNECTION_CLOSE, the idle timeout,
   stateless reset, and the Limits. Recovery is a stub that
   retransmits on a fixed timeout. Test: two machines over an in-memory
   link without loss complete a handshake and move a megabyte each way
   on many streams; each Limit is hit by a peer that exceeds it and
   closes the connection with its code.

   *Done.* `std/net/quic/conn.dx`, the package's own: the machine is
   internal, as the last open question settled, and step 6's `dial`,
   `listen`, `Conn` and `Stream` will be what is public. Time is
   nanoseconds of a monotonic clock, given to `feed`, `poll_send` and
   `on_timeout`, and `next_timeout` says when to call the last;
   randomness for connection IDs and reset tokens comes from a
   function the machine is given. `client_machine` sends the first
   Initial, padded to 1200 bytes; `server_machine` starts on a client's
   first Initial of 1200 bytes or more, to an ID of 8 bytes or more,
   and sends at most three times what it received until a Handshake
   packet proves the client's address (§8.1). The handshake goes in
   CRYPTO frames, reassembled per level; the three packet number
   spaces each have their keys, ACK ranges (32 kept) and what was sent;
   the Initial keys go when a client first sends a Handshake packet and
   a server first receives one, and the Handshake keys when the
   handshake is confirmed, a server's at once with HANDSHAKE_DONE. The
   peer's transport parameters are checked against the connection IDs
   of its packets (§7.3). Streams are opened by `open_stream`, the
   peer's implicitly up to the one named, and worked on with `write`,
   `close_write`, `read`, `reset` and `stop_sending`, which `poll_event`
   follows with Opened, Readable and Stopped; a stream over on both
   sides is forgotten, and a peer's gives it room for another with
   MAX_STREAMS. Flow control gives a stream or the connection another
   window when half of it is read. Each side issues up to four
   connection IDs, retires what retire_prior_to says, and closes with
   CONNECTION_ID_LIMIT_ERROR past active_connection_id_limit. A closing
   end sends CONNECTION_CLOSE for each packet that comes, for three
   retransmission timeouts; a draining one sends nothing; the
   application's code is APPLICATION_ERROR in the handshake's packets.
   The idle timeout is the lower of the two ends'; a datagram that does
   not open and ends in a token of the peer's is a stateless reset. In
   1-RTT, a packet is opened under the keys of its key phase, the next
   phase's being the peer's key update; this side updates after
   `Limits.key_update_after` packets, once the last update was
   acknowledged, and closes with AEAD_LIMIT_REACHED after
   `integrity_limit` packets that did not open; a packet with its
   reserved bits set closes with PROTOCOL_VIOLATION. `Limits` bounds the
   streams of each kind, the windows, the ranges of an ACK, the CRYPTO
   data held ahead, the connection IDs, and PATH_CHALLENGE and empty
   frames a second. Loss recovery was a stub here, which step 5
   replaced: what an ack-eliciting packet carried went again after a
   fixed 300 ms, or a PING if nothing was left. Not yet: Retry and Version Negotiation sent
   (a server's listener's, step 6), migration and path validation, and
   0-RTT. Tested by `std/net/quic/conn_test.dx`, over an in-memory link
   with the test's clock: a handshake that completes and is confirmed
   with its keys discarded and IDs issued; a megabyte each way on
   sixteen streams, the streams forgotten and MAX_STREAMS given; streams
   past the limit Blocked and then opened; windows of 4 KB given again
   on 100 KB a stream; key updates every 40 packets with the data
   whole; a lost flight sent again; streams reset and stopped, and a
   uni stream read to its end; the application's close heard, closing
   and draining ended, and the idle timeout; a stateless reset, and
   garbage without the token dropped; the amplification limit, and a
   first datagram under 1200 bytes; and, sealed under the client's own
   keys, a stream past the limit, data past a stream's and the
   connection's window, connection IDs past the limit, floods of
   PATH_CHALLENGE and of empty frames, an ACK of too many ranges,
   CRYPTO data past the buffer, packets that fail to open up to the
   integrity limit, reserved bits, data on a stream in the wrong state,
   HANDSHAKE_DONE and NEW_TOKEN from a client, an ACK of a packet never
   sent, data past the final size, and a retirement of an ID never
   issued, each closing the connection with its code, which the client
   hears.
5. **Loss recovery and congestion control**, RFC 9002 with NewReno and
   pacing. Test: the seeded lossy link of "Loss recovery and
   congestion" under loss of 0 to 30 %, duplication and reordering,
   for two hundred seeds, every transfer complete and equal; RFC 9002's
   cases as named tests; a failing seed printed so the test can be
   rerun with it.

   *Done.* `std/net/quic/recovery.dx` and the stub of step 4 replaced
   in `conn.dx`. The round trip is RFC 9002 §5's: latest_rtt,
   min_rtt, smoothed_rtt and rttvar, 333 ms before the first sample,
   the peer's ack delay taken off in 1-RTT and bounded by its
   max_ack_delay once the handshake is confirmed. A packet is lost three
   packets after one acknowledged, or 9/8 of a round trip before it,
   the loss time armed for those not yet; the probe timeout is
   smoothed_rtt + max(4 rttvar, 1 ms), with max_ack_delay in 1-RTT and
   doubled at each probe, the 1-RTT space waiting for the handshake to
   be confirmed, and a client that has not proved its address keeps a
   timer of its own so that the handshake does not stall on the
   server's amplification limit. A probe sends two ack-eliciting
   packets past the window, carrying what the oldest unacknowledged one
   did, or a PING. NewReno starts at ten datagrams of 1200 bytes, grows
   by what is acknowledged in slow start and by a datagram a window in
   congestion avoidance, halves once per round of losses, and falls to
   two datagrams on persistent congestion: lost packets spanning three
   probe timeouts after the first sample. Bytes in flight are those of
   ack-eliciting packets, given back when a level's keys are discarded;
   acknowledgements alone are neither counted nor held back. The pacer
   gives the window at 5/4 of its rate over smoothed_rtt, with a burst
   of ten datagrams, and next_timeout wakes the connection when it
   allows what waits. Only an ack-eliciting packet is acknowledged by
   itself (§13.2.1 of RFC 9000). `Stats` counts losses by each
   threshold, probes, persistent congestion and datagrams. Not yet:
   ECN, CUBIC, and the ack frequency extension. Tested by
   `std/net/quic/recovery_test.dx`, over a link that drops by a seeded
   xorshift64*, duplicates 2 %, delays 10 ms and up to 8 ms more so
   that datagrams overtake one another, with a clock of the test's own:
   two hundred seeds at 0 to 30 % lost, each a transfer of three
   streams each way, complete and equal, and a failure that names its
   seed and loss for `lossy(seed, loss, p)`; a clean link with nothing
   lost, slow start growing the window and the round trip measured at
   20 ms; a packet lost by the packet threshold before any timer, and
   one by the time threshold, each stream whole after; a tail loss
   recovered by the probe timeout; a four-second black hole that
   collapses the window as persistent congestion; and the RTT estimate
   and NewReno against RFC 9002's arithmetic.
6. **Over UDP, with tasks.** `quic.dial`, `quic.listen`, `Conn`,
   `Stream` as `io.Reader` and `io.Writer`, the stop channel, Retry
   under load, and the demultiplexing of a listener's socket. Test: an
   echo server and client over loopback on many streams under a task
   scope; a stream dropped before FIN reset at the peer; interop with
   aioquic in both directions, skipped where it is not installed.

   *Done.* `std/net/quic/endpoint.dx`. `dial(addr, cfg)` binds a
   socket, takes the name to verify from addr's host unless `cfg.name`
   says it, and returns once the handshake is done, or why it failed;
   `dial_until` gives up when a stop channel says so. `listen(addr,
   cfg)` binds one socket for every connection, and `accept` hands
   over each connection whose handshake is done. `config(alpn)` is a
   client's configuration, the system's roots trusted, and
   `load_server_config` a server's from a PEM chain and key. One task
   owns each socket and both sends and receives on it: `net.Udp` gained
   `set_stop`, which ends a wait for a datagram as `net.Conn.set_stop`
   ends a read, and is how a task that has datagrams to send wakes the
   socket's. One task owns each connection's machine, which it makes
   itself, since the machine does not cross tasks: it feeds the
   machine what the socket brings, sends what it makes, keeps its
   timers with `time.timer`, and answers the handles, which reach it
   by a channel. `Conn` copies and crosses tasks; `open_stream`,
   `open_uni`, `accept_stream` and `accept_uni` wait as their names
   say, `close(code, reason)` is the application's close and waits for
   the task to end, and `set_stop` ends a wait on that copy with
   Cancelled. `Stream` is an `io.Reader` and an `io.Writer`: `read`
   waits until data is in order and returns "" at the peer's FIN,
   `write` waits while the peer's window is shut, `close_write` sends
   FIN, and `reset` and `stop_sending` are RFC 9000's; dropped before
   both ends are finished, a stream is reset and the peer asked to stop
   sending, with code 0. `SendStream` and `RecvStream` are the two
   halves of a unidirectional stream. Errors are `ConnError`, as "The
   idea" now says. A listener's socket task hands each datagram to its
   connection by its destination ID, from a table the connections keep
   current as they issue and retire IDs; a client's first Initial,
   1200 bytes or more, makes a connection, and once more than 64
   handshakes are in progress a client must first prove its address
   with a Retry, whose token is an HMAC of the client's address, its
   first destination ID, the Retry's ID and the time, good for ten
   seconds. The machine now takes a Retry, a client's (its tag
   checked, its IDs and Initial keys changed, the ClientHello sent
   again with the token, retry_source_connection_id checked), and a
   retried client, a server's. A long header of another version is
   answered with a Version Negotiation. A client takes datagrams from
   whatever address its name resolved to. Since #1295 `dial` looks the
   name up once and races its addresses as RFC 8305 has it: the first
   at once, each next 250 ms after the one before or at once when it
   failed, the first handshake to complete winning and the others
   dropped. The connection then sends every datagram to the address
   that answered, never to the name, which `send_to` would look up
   again for each one. `dial_ip_until` dials an address a program
   resolved and checked, with no lookup, and `dial_ips_until` (#1302)
   races a list of them the same way; both need `cfg.name`, as there
   is no host to take it from. Not yet: a stateless reset
   sent for a connection the listener no longer has, which needs reset
   tokens a listener can make again, and connection migration. Tested
   by `std/net/quic/endpoint_test.dx` over the loopback: an echo server
   whose streams run in the children of a task scope, and twenty
   streams of 20 to 39 KB from as many children of the client's, each
   echoed whole; a stream the server drops reset at the client's read,
   and its writes refused once the STOP_SENDING is in; a client made
   to prove its address with a Retry; a wait ended by the stop channel,
   and the application's close heard with its code and reason; and a
   dial to a server whose root the client does not trust failing with
   CRYPTO_ERROR(unknown_ca). `net`'s tests add a wait for a datagram
   ended by its stop. Interop is `TestQuicInterop` in internal/cgen,
   over testdata/quic.dx: aioquic's client against this library's
   server, and this library's client against aioquic's server, four
   streams each way, with a certificate for localhost made by the test;
   skipped, saying so, where python3 has no aioquic, which CI installs.
7. **Under the simulator**, once docs/simulation.md's step 4 simulates
   UDP. Test: step 6's tests under a hundred seeds, with loss,
   latency and a partition healed, each run equal for its seed.

   *Done.* The simulator lost a datagram only when nobody was bound to
   its port, so `sim.NetFaults` gained `loss`, the rate at which a
   datagram is lost on its way, drawn from the faults' stream of the
   seed and logged with them; the struct's other uses give it 0.
   Nothing else changed for QUIC: under a host other than 127.0.0.1 a
   socket on every interface is bound on that host, so a listener on
   "0.0.0.0:4433" under `sim.host("server", ...)` is "server:4433" and
   a client's datagrams come from its own host, whose name the server
   answers to. `std/net/quic/sim_test.dx`, under `@test(seeds: 100)`:
   a server on host "server" and a client on host "client", a latency
   of 2 to 20 ms, 5 % of datagrams lost, and the two hosts partitioned
   for two seconds from 150 ms; eight streams of 20 to 27 KB each echo
   whole after the heal, for every seed. The certificate is made at the
   virtual time, which libcrypto does not read, so the client verifies
   it at that time (`ClientConfig.verify_at`); its leaf and root are
   Ed25519, whose signatures are deterministic, and every random byte
   of the handshake and the connection IDs is the seed's.
   `TestSimQuic` in cmd/deox builds the same exchange over the public
   API under `-DDX_SIM` and runs it under three seeds, each twice: six
   streams come back whole, a seed's two runs print the same virtual
   times, and the seeds print different ones.
8. **HTTP/3 and QPACK without a dynamic table.** `std/net/http3`,
   `serve` and a client connection, with `net/http`'s handlers. Test:
   requests and responses between this library's two ends; RFC 9204's
   examples that use no dynamic table; interop with aioquic's HTTP/3
   and with curl where it has HTTP/3.

   *Done.* `std/net/http3`. `serve(l, h)` serves a QUIC listener whose
   ALPN is `alpn()` ("h3") with `net/http`'s handlers, as
   `http2.serve` does: each request stream in a task of its own, the
   request whole (its body held to `http.Limits.max_body`, past which
   413), the response written as HEADERS, DATA of 16 KB at most, and
   the trailers' HEADERS, a streaming response's pieces as they come.
   `dial(addr, cfg)` and `connect(conn)` make a `ClientConn` that any
   number of tasks `send` over, each request on a stream of its own,
   interim responses passed over. Each side opens its control stream
   with SETTINGS, its largest field section and no dynamic table, and
   keeps it for the connection; the peer's control stream must start
   with SETTINGS (else H3_MISSING_SETTINGS), carries no DATA, HEADERS
   or second SETTINGS (H3_FRAME_UNEXPECTED), and a server's GOAWAY
   stops new requests; a second control or QPACK stream is
   H3_STREAM_CREATION_ERROR, a push stream H3_STREAM_CREATION_ERROR or
   H3_ID_ERROR, and the end of either H3_CLOSED_CRITICAL_STREAM.
   Reserved and unknown frame types and settings are passed over, and
   HTTP/2's are errors. QPACK has the static table of Appendix A and
   HPACK's Huffman code: a field is an index, a literal with a static
   name, or a literal with its name, Huffman-coded when shorter; a
   section that refers to a dynamic table is QPACK_DECOMPRESSION_FAILED,
   and the peer's encoder and decoder streams may only set a capacity
   of 0 and cancel streams. A request is checked as `net/http2`'s is:
   pseudo-fields first and once, lower-case names, no field of a
   connection, the authority and Host that agree, a Content-Length that
   matches its DATA; one that does not is reset with H3_MESSAGE_ERROR
   and gets no response. `quic.reset_code` tells a reset's code from
   the error of a read. Tested by `std/net/http3/http3_test.dx`: RFC
   9204's B.1, the one example without a dynamic table, decoded; field
   sections, every entry of the static table and every byte through
   Huffman round-tripped; ten sections that need a dynamic table or do
   not parse refused; SETTINGS read, and one given twice and one of
   HTTP/2's refused; GET, POST, HEAD, a 404, trailers, a body of 500 KB
   and ten requests at once from as many tasks between the two ends
   over the loopback; and, from a raw QUIC client, two control
   streams, a control stream without SETTINGS first, DATA on it, an
   insertion on the encoder stream, DATA before a request's HEADERS
   and a reference to a dynamic table, each closing the connection
   with its code, and a field name in capitals reset with
   H3_MESSAGE_ERROR. `TestHTTP3Interop` in internal/cgen, over
   testdata/http3.dx: aioquic's HTTP/3 client against this server, this
   client against aioquic's server, a GET and a POST of 30 KB each way,
   and curl's `--http3-only` where curl has HTTP/3, which Ubuntu's does
   not.
9. **QPACK's dynamic table**, its encoder and decoder streams and the
   blocked streams limit. Test: RFC 9204 Appendix B; a peer that
   exceeds the blocked streams or the table's capacity closed with its
   code.

   *Done.* `std/net/http3/qpack.dx` gained the dynamic table and
   `conn.dx` the streams that fill it. Each side announces
   `Limits.qpack_capacity`, 4 KB, and `qpack_blocked`, 16, in its
   SETTINGS, and opens its encoder and decoder streams, each written by
   a task of its own from a channel. The decoder applies the peer's
   encoder stream (Set Dynamic Table Capacity, Insert With Name
   Reference, static or dynamic, Insert With Literal Name, Duplicate)
   as its instructions become whole, evicting the oldest entries, and
   refuses a capacity past its own, an entry larger than the table and
   an index past it with QPACK_ENCODER_STREAM_ERROR. A section decodes
   its Required Insert Count as §4.5.1.1 has it, its Base, and its
   references before and after the Base; one that needs insertions
   that have not come waits for them, woken when they do, and more
   streams waiting than `qpack_blocked` is QPACK_DECOMPRESSION_FAILED.
   A decoded section with dynamic references is acknowledged, and new
   insertions with an Insert Count Increment. The encoder takes the
   lower of the peer's capacity and its own, sets it, and inserts what
   it sends while the table has room, never evicting; it refers to an
   entry only once the peer acknowledged it, so no section of its ever
   blocks the peer, and the instructions are queued under the lock
   that fills the table, so the peer applies them in that order. An
   Insert Count Increment past what was inserted is
   QPACK_DECODER_STREAM_ERROR. Not yet: Stream Cancellation sent when a
   blocked request is reset, which RFC 9204 says a decoder SHOULD do,
   and eviction by the encoder. Tested by
   `std/net/http3/qpack_test.dx`: RFC 9204's B.2 to B.5 through the
   decoder, every table size, its eviction, the Section
   Acknowledgment, the Insert Count Increment and the Stream
   Cancellation they show byte for byte; a section that waits for its
   insertions, and an instruction cut in two; the Required Insert Count
   round-tripped for counts that wrap; this side's encoder decoded by
   its decoder, its sections referring to the table once acknowledged;
   and a capacity past the maximum, an entry larger than the table, a
   duplicate of nothing, a reference past the Required Insert Count and
   an increment of nothing refused. `http3_test.dx` adds eight requests
   whose fields both sides insert and then refer to, a request that
   waits for its insertion and is answered once it comes, two streams
   blocked where one is allowed closing the connection with
   QPACK_DECOMPRESSION_FAILED, and a capacity of 8 KB past the 4 KB
   allowed with QPACK_ENCODER_STREAM_ERROR.
10. **`net/https` serves HTTP/3**, with Alt-Svc, and its client uses
    an advertised one. Test: one server answering HTTP/1.1, HTTP/2 and
    HTTP/3 with one handler; a client that falls back when UDP is
    blocked.

    *Done.* `std/net/https/h3.dx`. `listen_quic(addr, config)` makes
    the QUIC listener of a TLS Config's certificate and key;
    `Server.serve_all(l, q, h)` serves HTTP/1.1 and HTTP/2 on the TLS
    listener and HTTP/3 on the QUIC one with one handler, each over
    its own server, and every response over TCP says `Alt-Svc:
    h3=":PORT"; ma=86400` unless the handler said otherwise;
    `listen_and_serve_all` binds both on one port. The client keeps
    what an origin's Alt-Svc says (its first h3 alternative, its
    lifetime, `clear`), and sends the next requests there over HTTP/3,
    on a connection it keeps for the origin as it keeps HTTP/2's; a
    QUIC handshake that does not finish within `Client.http3_timeout`,
    one second, sends the request over TCP and keeps the origin there
    for as long as the advertisement holds, which is what a network
    that drops UDP gets; `Client.http3` turns it off. A Config whose
    roots QUIC cannot read, a directory of them, or that carries a
    client certificate, stays on TCP. On the server's side, a Config
    that requires client certificates is a Config error for
    `listen_quic` and `listen_and_serve_all`: the QUIC handshake asks
    for none yet, so HTTP/3 would serve, and TCP's Alt-Svc advertise,
    what mutual TLS refuses; such a server is served over TCP alone. `Client.open` stayed on TCP
    until step 11 streamed HTTP/3's bodies. The client's
    calls now use `random`, which a QUIC connection's IDs and handshake
    need. `net.Udp.send_to` now takes, of the addresses a name
    resolves to, the first of the socket's own family, where it took
    the first: a socket on 0.0.0.0 sent nothing to "localhost", which
    may resolve to ::1 first. Tested by `std/net/https/h3_test.dx`:
    one server on one port answering HTTP/1.1 (with its Alt-Svc),
    HTTP/2 to the default client's first request, HTTP/3 to its next
    and to a POST and trailers, and http3's own client over UDP; a
    client whose Alt-Svc names a UDP socket that answers nothing,
    which waits out 300 ms once, answers over HTTP/2, and does not try
    again; and Alt-Svc values read.

Steps 11 to 15 are #737's: what the network persona needs of QUIC
that step 10 left, 0-RTT, migration and datagrams, and HTTP/3 bodies
that stream, so that `Client.open` need not stay on TCP. Each is tested
against aioquic as steps 6 to 10 are: `TestQuicInterop` gains a case
each way, and aioquic speaks every one of them.

11. **HTTP/3 bodies that stream.** What HTTP/2 has (docs/streaming.md),
    over `std/net/http3`: a streaming response's producer sent as
    DATA frames as it makes them; a streaming request's the same from
    the client; a `StreamHandler` given the request's body as it
    arrives, an `io.Reader` over the DATA frames of its stream; and
    the response's body to a client the same, so that `https.Client`'s
    `open` speaks HTTP/3 to an origin that advertised it, as `send`
    does. A body dropped before its end stops the stream with
    H3_REQUEST_CANCELLED, as HTTP/2 resets it. Test: http2's
    stream_test.dx cases over HTTP/3, a body of 64 MB in pieces that
    neither end holds whole, and a reader that stops halfway; `open`
    through an Alt-Svc origin over HTTP/3 and through a blocked one
    over TCP; aioquic's HTTP/3 client sending a streamed POST and
    reading a streamed response, and the other way; curl where it has
    HTTP/3.

    *Done.* `std/net/http3/body.dx`. `Body` reads one stream's DATA
    frames as the caller reads, a frame a piece at a time, so neither
    end holds a body whole and QUIC's stream window is the
    back-pressure; it is an `io.Reader`, with `next`, `finished`,
    `trailers` and, for a request's, `ended`. `ClientConn.open(req,
    stop)` returns at the response's head with its Body, and `send` is
    `open` read whole under `max_body`. A streaming request
    (`http.streaming_request`) is sent from a task of the connection's,
    each piece once the one before is written; a producer that fails
    resets the request with H3_REQUEST_CANCELLED and fails the call. A
    `StreamHandler` (`serve_streams`, `Server.serve_streams`,
    `serve_stream_conn`) is given the request at its head and its Body;
    a Handler's body is that Body read whole. A streaming response's
    producer is given a stop that closes when the client stops the
    stream, so a producer that waits hears it. A Body dropped before its
    end stops its stream with H3_REQUEST_CANCELLED, and a response's
    also resets what its request had left to send. `https.Client.open`
    speaks HTTP/3 to an origin that advertised it, as `send` does, and
    learns Alt-Svc as `send` does. Under them, `quic.Stream.split()`
    makes a stream two halves, one that sends and one that reads, each
    of which lets go of its own direction alone when dropped;
    `on_drop(code)` says the code it does that with, `read_until(max,
    stop)` gives up a read on a channel, and `SendStream.stopped()` is
    a channel closed once the peer sent STOP_SENDING or the stream is
    over. Tested by `std/net/http3/stream_test.dx`: http2's
    stream_test and request_stream_test over HTTP/3, a body of 64 MiB
    in pieces with the server never more than a few windows ahead of
    its reader, a reader that takes one byte and drops the body, a
    producer that waits stopped by the client, a message answered with
    a message, a slow reader that holds only its stream, and a request
    that ends short; by `TestHTTP3Interop`, where aioquic's client
    sends a streamed POST a line at a time and reads each back before
    sending the next, this client does the same against aioquic's
    server, and curl reads a streamed body.

12. **Session resumption.** The handshake's server sends a
    NewSessionTicket once the handshake is done: the resumption
    secret and the transport parameters 0-RTT needs, sealed with a
    key of the listener's, random unless `ServerConfig.ticket_keys`
    gives several to rotate through, good for a day. A client keeps
    the last ticket of each server name in its `ClientConfig`, offers
    it as a PSK with psk_dhe_ke, so a fresh ECDHE always runs, and
    falls back to a full handshake when the server declines. Test:
    RFC 8448's resumed handshake, its messages and secrets from the
    trace, if the user approves its download; a resumption between this library's two ends, the
    certificate not sent the second time; a ticket from a key that
    rotated out declined and the full handshake done; aioquic's client
    resuming against this library's server and the other way.

    *Done, between this library's two ends.* `std/net/quic/ticket.dx`
    and the PSK path of `handshake.dx`. A server whose handshake is
    done sends one NewSessionTicket at the 1-RTT level: a lifetime of a
    day, a random ticket_age_add, a nonce, and the ticket. A ticket is
    the ID of the key that sealed it (the first 8 bytes of the key's
    SHA-256), a random salt of 16 bytes, and under AES-256-GCM with a
    key and a nonce of its own, made by HKDF from the ticket key and the
    salt, with the ID and the salt as associated data: a version, the suite, the PSK (from the resumption master
    secret and the nonce), the Unix second it was issued, the
    server_name the client asked for and the protocol agreed; the
    server keeps nothing. `ServerConfig.ticket_keys` gives keys of 32
    bytes, the first sealing and every one opening; empty, a listener
    makes one of its own, and a handshake made by `server_handshake`
    alone sends no ticket. `ClientConfig.tickets` keeps the last ticket
    of each name, shared by the copies of a configuration, with the
    server's chain, which a resumption does not send again; a
    ClientHello names psk_dhe_ke alone in psk_key_exchange_modes, a
    ticket offered or not, and a server gives tickets only to a client
    that names it (RFC 8446 §4.2.9), as aioquic's does; a
    configuration offers the ticket of its name, under a suite it
    offers, with pre_shared_key last, its binder made over the ClientHello cut
    before it. A server takes the first ticket that one of its keys
    opens, issued less than a day before and not after now, for the
    name asked for now and the protocol agreed now, under a suite of
    the same hash; then a binder that does not verify is a
    decrypt_error, and anything else not taken is a full handshake. A
    resumption runs a fresh key exchange, its early secret from the PSK,
    and sends no Certificate or CertificateVerify; it gives a ticket of
    its own. A client offers a ticket once: it leaves the store when
    offered, and the server's next takes its place, so that two
    connections never carry the same one (RFC 8446 Appendix C.4); a
    server would take it again, as psk_dhe_ke makes keys of their own. The master secret, a server's resumption
    secret and the PSKs are wiped (`subtle.wipe_string`) once used, as
    far as a string can be, copies the program made along the way not;
    a client keeps its resumption secret while the connection lives,
    for the tickets that may come, and wipes it when it ends. The store
    is shared by every configuration that holds it, keyed by name
    alone: before a ticket is offered, the server's chain it keeps is
    verified again with the offering configuration's roots, name and
    time, as a full handshake would, and no ticket is offered where
    that fails, past the leaf's expiry included. The server reads no
    ticket's obfuscated_ticket_age: that is safe without 0-RTT, and
    step 13 must check it before it takes early data (RFC 8446 §8.3).
    Tested by
    `std/net/quic/resume_test.dx`: a resumption without a certificate,
    the chain kept and the next ticket in place of the first; a ticket
    used again; another listener's key, a second before the day ends,
    as it ends, and before it was issued; a key moved behind a new one
    still taking its tickets, then dropped; a ticket cut short at each
    part and a bit changed in each; another protocol and another name;
    a wrong binder (decrypt_error); psk_ke alone (a full handshake);
    pre_shared_key without its modes (missing_extension) and not last
    (illegal_parameter); a client's ticket of a lifetime of 0 (not
    kept), of seven days, and past (illegal_parameter); a ticket key not
    of 32 bytes; strings that are not tickets; and over the loopback,
    a second dial with the same configuration that resumes, and one to
    another listener that does not. `Conn.resumed()` says whether a
    connection's handshake resumed.

    *Done, against aioquic.* `TestQuicInterop` gains a case each way:
    aioquic's client keeps the ticket this library's server gives and
    resumes with it, which aioquic's `session_resumed` confirms; and
    the program's `quic resume` dials aioquic's server twice with one
    configuration, the second connection resumed by the first's
    ticket, which aioquic's server takes back once. RFC 8448's resumed
    trace is not used: its download is not approved.
13. **0-RTT.** A client with a ticket that allows it, and
    `ClientConfig.early_data` set, sends STREAM frames in 0-RTT
    packets before the handshake ends; a server with
    `ServerConfig.early_data` set accepts them once a ticket, keeping
    the tickets it has taken early data on until they expire, and
    declines the rest, which the client then sends again in 1-RTT.
    Both are off by default (RFC 8446 §8). `std/net/http3` hands a
    handler an early request only for GET, HEAD and OPTIONS; any other
    waits for the handshake to complete (RFC 8470). Test: RFC 8448's
    0-RTT trace, with the same approval; a request answered in one round trip, counted on the
    simulator's clock; the same ticket's early data offered twice and
    refused the second time; a POST sent early held until the
    handshake ends; aioquic both ways, with its 0-RTT on.

    *Done, between this library's two ends.* The threat is a replay:
    0-RTT data is keyed by the ticket's PSK alone, and whoever captured
    a client's first flight (its ClientHello and 0-RTT packets) can
    send it again, to this server or to another that opens its tickets
    (RFC 8446 §8). What is done about it:

    - *What early data carries.* STREAM frames, on streams the
      application opened as early (`Conn.open_stream_early`,
      `open_uni_early`), within the transport parameters of the server
      that gave the ticket, which the ticket and the client's store
      keep (RFC 9000 §7.4.1); no DATAGRAM. A 0-RTT packet that carries
      a frame 0-RTT may not (ACK, CRYPTO, HANDSHAKE_DONE, NEW_TOKEN,
      PATH_RESPONSE, RETIRE_CONNECTION_ID) closes the connection. A
      ticket allows early data only where its NewSessionTicket carried
      early_data of 0xffffffff, as QUIC requires (RFC 9001 §4.6.1),
      which a server sends only with `early_data` set; any other size
      closes the client's connection. Early data is taken only for the
      ticket's name, protocol and suite (RFC 8446 §4.2.10).
    - *Single use.* A ticket carries a random id of 16 bytes. A
      listener keeps a store of the ids it took early data on, until
      each ticket expires, at most 65,536; the id goes in before the
      0-RTT keys exist, so no early byte reaches the application
      before its ticket is recorded, on any path. A ticket already in
      the store is declined. A full store declines too, and drops
      nothing, since a dropped id would let its ticket's early data be
      taken again.
    - *The window* (RFC 8446 §8.3). The client's age of the ticket,
      `obfuscated_ticket_age` less the `ticket_age_add` sealed in it,
      must be within ten seconds of the server's own, its clock less
      the second the ticket was issued; a clock stepped back before
      that second refuses the ticket itself.
    - *One listener.* The store sees one listener's tickets. Early data
      is taken only under the listener's own key (`ticket_keys`
      empty), whose tickets no other server opens; a listener given
      `ticket_keys`, which may be shared, takes none. A server that
      restarts has a new key, so a ticket from before does not open
      and its early data is declined.
    - *Limits.* The ticket keeps the server's transport parameters;
      early data is declined where this server allows less now, and
      early bytes past what it allows close the connection with
      FLOW_CONTROL_ERROR.
    - *Declined.* Early data declined, for any of these reasons, is
      never an alert, since that would let a replayer end the real
      connection: the handshake goes on as a resumption, or a full
      handshake if the ticket did not open; the server says why in
      `early_declined`; the client's 0-RTT packets are not read, and
      what they carried goes again in 1-RTT, once (RFC 9001 §4.6.2).
    - *Order.* A 0-RTT packet that comes before its ClientHello is
      held, sixteen at most, until the ClientHello says whether early
      data is taken; one after the handshake is dropped unread.
    - *The application.* Both ends opt in (`ClientConfig.early_data`,
      `ServerConfig.early_data`, off by default), and a client per
      stream: `open_stream` never sends early. With early data
      offered, `dial` returns once the ClientHello is sent, and a
      server's `accept` hands over a connection once its early data is
      taken; `Conn.handshake_done` and `wait_handshake` tell when the
      handshake ends, and `Stream.early` whether a stream's data went or
      came early.
    - *HTTP/3* (RFC 8470, RFC 9114 §10.9). A client sends a request
      early with `send_early` or `open_early`, and only GET, HEAD and
      OPTIONS: any other method is refused before anything is sent. A
      server hands an early GET, HEAD or OPTIONS to its handler at
      once, with `Early-Data: 1`, and holds any other early request
      until the handshake ends, then hands it over as an ordinary one;
      a client's own Early-Data is not taken. A client's control and
      QPACK streams go early, SETTINGS being safe to replay.

    Tested by `std/net/quic/early_test.dx`, between two machines:
    early data read before the handshake ends, once its ticket is in
    the store; the same ticket's early data taken once, and a declined
    request read exactly once, in 1-RTT; the same ClientHello replayed
    byte for byte to another server of the listener, its early data
    never read while the real connection completes; a full store that
    declines and drops nothing; a ticket used early, then for a plain
    resumption, which is taken, then early again, declined; the age 9 s
    off taken, 11 s off and the client's 20 s off declined, and a clock
    stepped back before the issue refusing the ticket; a restarted
    server's new key, lower limits, and early data off, each declining;
    early bytes past the server's limits closing with
    FLOW_CONTROL_ERROR; a 0-RTT packet held before its ClientHello and
    dropped after the handshake; and a ticket's early_data size other
    than QUIC's closing. `std/net/quic/early_sim_test.dx`, under the
    simulator with 10 ms each way: an early request answered in one
    round trip, 20 ms, where a resumption without early data takes two;
    and a listener of given ticket keys taking none.
    `std/net/http3/early_test.dx`: an early GET answered before the
    handshake ends, with Early-Data: 1, and an early POST, sent from a
    client against the rules, held until it ends; a client refusing to
    send POST, PUT, DELETE or PATCH early. `TestQuicInterop` gains
    three cases: aioquic's client sending early data to the program's
    `serve-early`, taken, then the same ticket's early flight sent again
    and declined with its request answered; aioquic's client offering a
    ticket to a server of another key, its early data rejected and its
    request sent again in 1-RTT; and the program's `resume-early`
    sending a stream in 0-RTT to aioquic's server. RFC 8448's 0-RTT
    trace is not used, its download not approved.
14. **Datagrams** (RFC 9221). The max_datagram_frame_size transport
    parameter, set from `Config.max_datagram`, off unless it is, and
    the DATAGRAM frame. `Conn.send_datagram(s)` sends one, refused
    when it is longer than the peer allows or the peer did not offer
    them, never retransmitted, counted by congestion control;
    `Conn.recv_datagram()` waits for one. Each direction queues at
    most 64, and a full queue drops its oldest. Test: datagrams
    between this library's two ends, the refusals, and under the
    simulator with loss, where some are lost and none is sent twice;
    aioquic both ways.

    *Done.* The max_datagram_frame_size parameter (0x20) and the
    DATAGRAM frame, written with its length (0x31) and read either
    way. A connection's Limits carry the largest DATAGRAM frame it
    takes, 0 for none, and it announces that; a ClientConfig's or a
    ServerConfig's `params.max_datagram_frame_size` sets it, the one
    parameter of a config's a connection reads, where the plan said a
    `Config.max_datagram`. `Conn.send_datagram(data)` queues one and
    returns: `Unsupported` when the peer takes none, `TooLong(max)`
    past what the peer takes or one packet of 1200 bytes holds;
    `Conn.recv_datagram()` waits for one. A DATAGRAM to an end that
    takes none, or past its size, closes with PROTOCOL_VIOLATION.
    Datagrams go in 1-RTT packets after the control frames and before
    the streams, so they are counted by congestion control and paced,
    and a lost one is not sent again. Each way at most 64 wait, the
    oldest dropped past them. Tested by `std/net/quic/datagram_test.dx`:
    the parameter and both frame types; two machines that send each
    way, the longest that goes, the refusals of a peer that takes none
    or a smaller size and the PROTOCOL_VIOLATION of one sent anyway,
    three lost and not sent again, the queues' 64 each way; two ends
    over the loopback; and under the simulator, twenty seeds of a
    network that loses a fifth, where some of a hundred arrive and
    none twice. `TestQuicInterop`'s program and aioquic's client and
    server each echo a datagram the other sends.

15. **Connection migration** (RFC 9000 §9). A server accepts a known
    connection ID from a new address: it validates the path with
    PATH_CHALLENGE, sends at most three times what it received there
    until it is validated, moves to the new path once it is, and
    resets congestion control and the RTT estimate. A NAT that
    rebinds a client's port is handled the same way on either end.
    `Conn.migrate()` moves a client to a new socket, with a new
    connection ID. disable_active_migration is no longer sent. Test: a
    transfer that migrates halfway between this library's two ends,
    over the loopback and under the simulator, where a host's address
    changes; a path that never answers its challenge, the connection
    staying on the old one; aioquic's server with this library's
    client migrating, and aioquic's client rebound to a new socket by
    the test against this library's server. This step also updates
    the persona page's "not yet a fit if" line for the network.

    *Done.* A server whose handshake is done takes a known connection
    ID from a new address: when the packet is the newest, and carries
    more than the frames that probe a path, it sends there, with a
    spare connection ID of the peer's when it has one, at most three
    times what came from there, and a PATH_CHALLENGE; the PATH_RESPONSE
    validates the path. Congestion control and the RTT estimate start
    again unless only the port changed. A path that does not answer
    within three probe timeouts, 100 ms at least, is given up for the
    old one. A NAT that rebinds a client's port is this same move.
    `Conn.migrate()` gives a client a new socket, which its socket task
    takes in place of the old one before it sends what the move
    queued, another of the server's connection IDs, with the old one
    retired, and a PATH_CHALLENGE; it is refused with
    `ConnError.Refused` on a server's connection, before the handshake
    is confirmed, when the server disabled active migration or issued
    no spare connection ID. disable_active_migration is no longer
    sent. Tested by `std/net/quic/migration_test.dx`: a client that
    moves halfway through a transfer between two machines, a NAT
    rebinding, a path whose answers never arrive, given up for the old
    one while the server keeps to three times what it received there,
    and the refusals; a migration over the loopback halfway through a
    stream; and under the simulator, twenty seeds of a client that
    moves halfway through a stream. In `TestQuicInterop`, this
    library's client moves to a new socket and sends a stream through
    aioquic's server, and aioquic's client, rebound to a new socket by
    the test, sends one through this library's server. The persona
    page's line is the site's to change.

Later, each its own step once the above is used: QUIC version 2 (RFC
9369), CUBIC, ECN, and the socket options for segmentation offload and
the don't-fragment bit that path MTU discovery needs, which `net.Udp`
does not set today.

## Open questions

- **Steps 11 to 15, recommended, awaiting the user (#737).** The
  steps are written to these; each changes if the answer differs.
  - *Order*: streamed bodies first, which need no new wire format and
    close `Client.open`'s gap, then resumption, 0-RTT, which needs it,
    datagrams and migration; rather than the issue's order.
  - *Tickets*: sealed with a random key per listener, so they die with
    the process, unless `ServerConfig.ticket_keys` gives keys to
    rotate; good for a day, where RFC 8446 allows seven; psk_dhe_ke
    only, never a resumption without a fresh ECDHE.
  - *0-RTT*: off on both ends unless `early_data` is set; a ticket's
    early data accepted once, the server keeping the tickets it took
    early data on until they expire; HTTP/3 early requests only for
    GET, HEAD and OPTIONS, the rest held until the handshake is done.
    Rather than single-use tickets alone with an Early-Data header for
    the handler to judge, or 0-RTT on by default.
  - *Migration*: always accepted by a server, explicit on a client
    with `Conn.migrate()`, since std has no events for a network that
    changes; a server's preferred_address left for later.
  - *Datagrams*: off unless `Config.max_datagram` is set; queues of 64
    each way that drop their oldest when full, rather than a send that
    waits while congestion control is blocked; HTTP Datagrams (RFC
    9297) and WebTransport left for later.
  - *Test vectors*: RFC 8448's resumed and 0-RTT traces, kept in
    testdata as RFC 9001's are, which is a download the user has not
    approved yet; without it steps 12 and 13 test between this
    library's two ends and against aioquic alone.
- ~~**Where the handshake comes from**~~: settled, a TLS 1.3
  handshake in deox (see "The handshake").
- **The AEAD's speed.** Every packet is sealed and opened, and
  `aesgcm` and `chacha20poly1305` are software without vector
  instructions. Whether QUIC should call libcrypto's EVP for its AEAD
  where it is linked, or wait for the library's crypto to use the
  processor's instructions (#72, and docs/simd.md), decides how fast
  step 6 can be, not whether it works.
- **One loop per connection, or per socket.** A listener with ten
  thousand connections is ten thousand loop tasks, each with a stack.
  One task per socket driving every machine on it is cheaper and
  serialises them. The first is simpler and is what step 6 builds; the
  second is a measurement away.
- ~~**The machine's interface for other users**~~: settled (#66), the
  machine is internal until its interface has settled. `quic.dial`,
  `quic.listen`, `Conn` and `Stream`, from step 6, are what is public,
  and the machine may change through steps 5 to 7.
