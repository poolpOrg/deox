# IP address classification in std/net: a design sketch

Status: approved by the user with its four recommendations. Built:
step 2, `Ip`, `parse_ip`, the classification and `read_host` (#1265),
and x509 calling `parse_ip` (#1273); and U4, `url.parse` reading a
numeric host as `read_host` does; step 3, `resolve` and `dial_ip`.
Step 4 is not built yet.

It answers a gap that soundness hunt 14 found beside its U4: std gave a
program no way to ask whether an address is an internal one. Every
program that must refuse internal addresses wrote its own string test,
and those tests are easy to get around.

## Why

`url.parse` keeps a numeric host as it is written. `net.dial` resolves
the host through the C library, which reads `127.1`, `0x7f.1`,
`2130706433`, `0177.0.0.1` and `0x7f000001` as 127.0.0.1. Suppose a
server fetches URLs on a user's behalf and refuses internal addresses
by comparing `u.host` with `"127.0.0.1"` or `"localhost"`, or with a
prefix such as `"10."`. All of these spellings pass the test and still
reach the loopback.

A sound filter needs two things std lacks:

1. A strict parser and a classification of addresses, so that the
   question is asked of an address, not of a string.
2. A way to dial exactly the addresses that were checked. Otherwise a
   name can resolve to a public address for the check and to an
   internal one for the dial (DNS rebinding).

U4 itself, making `url.parse` and `net.dial` agree on what a numeric
host names, is a separate and smaller change: `url.parse` writes a
numeric host as the address `read_host` reads in it ("127.1" is
"127.0.0.1", an IPv6 address RFC 5952's form in brackets) and refuses
one that ends in a number and is no address, so `u.host` is what is
dialed.

## What std has to build on

- `x509.ip_bytes` (std/crypto/x509) already parses strictly. It takes
  only four dotted decimal numbers, with no leading zero, and RFC 4291
  hex groups with one `::` at most. It has no IPv4 tail
  (`::ffff:1.2.3.4`) and no zone. It is the seed of `parse_ip` below
  and would move to std/net, with x509 calling it there.
- `net.split_host_port` and `net.join_host_port` handle the
  `host:port` text.
- `net.dial` and `net.dial_ctx` take `host:port` and resolve the name
  themselves. std has no call that resolves without dialing, and none
  that dials an address it was given.
- std/net/http's client follows redirects, and https, http3 and wss
  each dial on their own. None of them takes a hook that sees the
  address before it connects.

## The design

### 1. An address type and a strict parser

```
/// An IPv4 or IPv6 address: 4 or 16 bytes.
pub struct Ip { ... }

/// The address s spells, or None. IPv4 is four decimal numbers from 0
/// to 255 joined by dots, with no leading zero ("010.0.0.1" is refused,
/// not read as octal), and nothing else: not "127.1", "0x7f.0.0.1" or
/// "2130706433", which C's inet_aton accepts. IPv6 is RFC 4291's text
/// form, with at most one "::" and an optional IPv4 tail. A zone
/// ("%eth0") is refused: an address with a zone names a link-local
/// address on one interface.
pub fn parse_ip(s: string) -> Ip?

pub fn (ip: Ip) is_v4() -> bool
pub fn (ip: Ip) bytes() -> string          // 4 or 16 bytes
pub fn (ip: Ip) format() -> string         // dotted decimal; RFC 5952 for v6
```

### 2. Classification

Each function asks a question about the address. IPv4 carried inside
IPv6 is unwrapped first (see 3).

| function | IPv4 | IPv6 |
|---|---|---|
| `is_unspecified` | 0.0.0.0 | `::` |
| `is_loopback` | 127.0.0.0/8 | `::1` |
| `is_private` | 10/8, 172.16/12, 192.168/16 (RFC 1918) | fc00::/7 (unique local) |
| `is_link_local` | 169.254/16 | fe80::/10 |
| `is_multicast` | 224/4 | ff00::/8 |
| `is_shared` | 100.64/10 (carrier-grade NAT) | – |
| `is_documentation` | 192.0.2/24, 198.51.100/24, 203.0.113/24 | 2001:db8::/32 |
| `is_reserved` | 0/8, 240/4, 255.255.255.255, 192.0.0/24, 198.18/15 | 100::/64 (discard), IANA's other special-purpose blocks |

An SSRF filter wants this one:

```
/// Whether the address is an ordinary address of the public internet:
/// none of the above, after IPv4 carried in IPv6 is unwrapped. This is
/// what a server fetching a URL on a user's behalf should be allowed
/// to reach.
pub fn (ip: Ip) is_public() -> bool
```

The tables follow IANA's IPv4 and IPv6 special-purpose address
registries. These change rarely, and a change is a std release note.

### 3. IPv4 inside IPv6

A filter that classifies only the IPv6 form can be bypassed by an IPv4
address written as IPv6. So each function first unwraps:

- `::ffff:a.b.c.d`, IPv4-mapped (what a dual-stack socket reports);
- `::a.b.c.d`, the deprecated IPv4-compatible form;
- `64:ff9b::/96`, NAT64, with the IPv4 address in the low 32 bits;
- `2002::/16`, 6to4, with the IPv4 address in bits 16 to 48.

```
/// The IPv4 address this IPv6 one carries (mapped, compatible, NAT64
/// or 6to4), or None.
pub fn (ip: Ip) embedded_v4() -> Ip?
```

So `::ffff:127.0.0.1` is a loopback address, and `64:ff9b::a00:1` is a
private one.

### 4. Check what is dialed, not what is named

DNS can undo a check made on a name. The name resolves to a public
address when it is checked and to 127.0.0.1 when it is dialed, and a
redirect can move the client to a new name. So the filter has to see
the addresses the dial uses, and the dial has to use only those:

```
/// The addresses host resolves to, in the order net.dial tries them.
pub fn resolve(host: string) -> List[Ip]!

/// A dial to one checked address, with no resolution in between.
pub fn dial_ip(ip: Ip, port: int) -> Conn!

/// A dialer that asks allow about each address before it connects,
/// for http's client and its redirects.
pub struct Dialer { pub allow: fn(Ip) -> bool ... }
```

http's client, and https, http3 and wss, would each take a `Dialer`.
Then every connection passes the check, including each redirect's.
Go's `net.Dialer.Control` plays the same part.

## Cases a test should hold

| input | `parse_ip` | classification |
|---|---|---|
| `127.0.0.1` | 127.0.0.1 | loopback |
| `127.1`, `0x7f.1`, `2130706433`, `0177.0.0.1`, `0x7f000001` | None | not an address (and, after U4, not dialed as one) |
| `010.0.0.1` | None (leading zero) | – |
| `10.1.2.3` | ok | private |
| `172.31.255.255` / `172.32.0.0` | ok / ok | private / public |
| `169.254.169.254` | ok | link-local (cloud metadata) |
| `100.64.0.1` | ok | shared |
| `0.0.0.0` | ok | unspecified |
| `::1`, `0:0:0:0:0:0:0:1` | ok | loopback |
| `::ffff:127.0.0.1`, `::ffff:7f00:1` | ok | loopback (mapped) |
| `64:ff9b::7f00:1` | ok | loopback (NAT64) |
| `2002:7f00:1::` | ok | loopback (6to4) |
| `fe80::1%eth0` | None (zone) | – |
| `fd00::1` | ok | private |
| `2001:db8::1` | ok | documentation |
| `8.8.8.8`, `2606:4700::1111` | ok | public |

## How it would be built

Each step is one pull request.

1. **This page.**

   *Done.* This page.
2. **`Ip`, `parse_ip` and the classification**, in std/net, with the
   case table as a test. `x509.ip_bytes` moves here and gains the IPv4
   tail, and x509 calls it from std/net.

   *Done.* std/net/ip.dx (#1265): `Ip`, `parse_ip`, `embedded_v4`, the
   classes and `is_public`, which fails closed for IPv6 outside
   2000::/3, and `read_host`, what a host names when dialed;
   ip_test.dx holds the case table as written. x509.ip_bytes is
   net.parse_ip's (#1273). U4 with it: `url.parse` writes a numeric
   host as the address it names and refuses one that ends in a number
   and is no address, a zone included (url_test.dx).
3. **`resolve` and `dial_ip`**, with a test that dials a loopback
   listener by address and checks that `resolve("localhost")` holds a
   loopback address.

   *Done.* `net.resolve(host)` gives the addresses `dial` would try, in
   its order, from the runtime's own resolution (`dx_rt_lookup`, the
   same `dx_resolve_all` dial uses): a name through the system's
   resolver off the worker thread, an address as itself. `dial_ip` and
   `dial_ip_until` dial one address with no lookup. Tests in
   net_test.dx: localhost resolves to loopback addresses only, an
   address and its short form to themselves, and a round trip by
   address over 127.0.0.1 and ::1; ip_test.dx holds 0.0.0.0/8, which
   "0" and "0x" name, out of is_public.
4. **The `Dialer` hook** in http's client and its redirects, then in
   https, http3 and wss. Tests: a redirect to a loopback URL is refused
   when `allow` refuses loopback, and a name that resolves to loopback
   is refused just as its numeric form is.

## Choices for the user

1. **Build it at all, or stop at U4?** Recommended: **build steps 2
   and 3 with U4**, and step 4 after them. U4 alone makes `u.host` name
   what is dialed, but every program still writes its own range test,
   and it gets IPv4-in-IPv6 wrong. Steps 2 and 3 are small and have no
   callers to change.
2. **What `parse_ip` does with a zone**: refuse it, or keep it as a
   field? Recommended: **refuse it**. A zone matters only for
   link-local addresses, which a filter refuses anyway, and a program
   that needs one can split it off itself.
3. **Where `Dialer` lives**: in std/net, taken by each client, or a
   field of `http.Client` alone? Recommended: **std/net**, so that
   https, http3 and wss can take the same hook. The http clients are
   where SSRF happens, but wss dials user-supplied URLs too.
4. **`is_public` for IPv4-in-IPv6 forms that are only formats** (6to4,
   NAT64): unwrap them, or count them as public IPv6? Recommended:
   **unwrap**. A host behind NAT64 really reaches the IPv4 address
   they carry, and a filter that misses this is exactly the hole this
   page closes.
