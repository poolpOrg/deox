# FIX, market data and pricing: a design sketch

Status: a sketch, being decided. It is written to find out what a quant
or a trading-systems developer needs before deoxlang is a fit: a FIX
4.4 session and its messages, one market-data feed, and a small
pricing library on `math/decimal`, where each goes, and how each is
tested without a counterparty's lab. The user was away when it was
written; its design questions were decided by the author and are
listed in "Open questions" for the user's review.

Issue: [#738](https://github.com/poolpOrg/deox/issues/738).

## Why

The persona page's quant or trader finds exact decimals that name their
rounding, overflow that traps in every build, business days and day
counts, and tasks cheap enough for a feed handler. Then the first thing
such a program does, talk to a broker or an exchange, is missing:

- **FIX** (Financial Information eXchange) is how orders and their
  executions travel between firms. A FIX 4.4 session is a TCP
  connection, often under TLS, carrying `tag=value` fields separated by
  the byte 0x01: a Logon, heartbeats, sequence numbers on every message
  in both directions, and a resend of what the peer missed after a
  reconnect. A trading program needs the engine, the messages it
  trades with (NewOrderSingle, ExecutionReport, OrderCancelRequest) and
  the session's guarantees, or it writes them again, badly: the
  sequence number stored after the send instead of before, a gap fill
  that skips an order, a heartbeat timer that does not reset.
- **Market data** arrives in a feed format of the venue's: binary,
  fixed-length messages, sent over UDP multicast with a sequence number
  per packet and a way to ask for what was lost. A feed handler decodes
  them at line rate and builds an order book from them.
- **Pricing**: discount factors, the price, yield and accrued interest
  of a bond, and Black-Scholes for a European option, each a page of
  formulas that a team writes once and then trusts. On decimals where
  the result is money, so that a price is the cents it settles at.

## What there is

- `math/decimal`: a 128-bit coefficient and a scale, division and
  rounding that name their scale and mode, parse and format.
- `time.Day`, `time/business` (calendars, rolls, business-day
  arithmetic) and `time/daycount` (ACT/360, 30/360, ACT/ACT ICMA, a
  `Fraction` that multiplies a `Decimal` exactly), from
  docs/business-days.md.
- `@wire` structs: a binary layout declared once, read and written
  without a copy (docs/layout.md), which is what a fixed-length feed
  message is.
- `net`, `crypto/tls`, tasks, channels and task scopes; the simulator,
  which runs a network program under a virtual clock and a seed
  (docs/simulation.md).
- `std/stats`'s normal distribution and `std/math/special`'s `erfc`,
  `std/optimize`'s root finding.
- Not there: UDP multicast. `net.Udp` binds and sends, but does not
  join a group.

## How others do it

- **QuickFIX** (C++), **QuickFIX/J** and **QuickFIX/Go**: a data
  dictionary in XML per FIX version, from which typed message classes
  are generated; a session that is an object driven by the engine's
  threads, with a message store (memory, file, SQL) and a log; the
  application a set of callbacks (`fromApp`, `toApp`, `onLogon`). The
  dictionary is what tells a repeating group's fields apart, since the
  wire format has no brackets.
- **Feed handlers** are a venue's: Nasdaq's TotalView-ITCH 5.0 over
  MoldUDP64, CME's MDP 3.0 in SBE over multicast, Eurex's EOBI. Each
  publishes its layouts; parsers are written per feed, usually by hand,
  sometimes from a schema (SBE's XML).
- **QuantLib**: dates, calendars, day counts, term structures and
  pricing engines, all in `double`. Money is a `double` there too;
  rounding to the cent is a separate `Rounding` object applied at the
  end.

## Decision: what goes where

- **A module of its own, not std**, as the gRPC stack is
  (docs/grpc.md) and the PostgreSQL driver: `deox-markets`, with the
  packages `fix`, `itch` and `pricing`. FIX and a venue's feed change
  with the industry, not with the toolchain, and a firm pins the
  version it certified against its counterparties. The repository does
  not exist yet; making it is the user's (open questions).
- **What is general goes in std**: UDP multicast in `net`, which any
  feed handler and service discovery needs, is a step of this sketch
  in std. So would be any gap in `math/decimal` the pricing library
  finds; none is known.
- **Holiday calendars stay out**, as docs/business-days.md decided: a
  program loads its venue's.

## The design

### The FIX codec

A message is fields in order, each a tag and the bytes of its value:
`8=FIX.4.4|9=...|35=D|...|10=...|`, where `|` is 0x01.

- **`fix.Message`** holds the header, the body and the trailer as
  lists of `(tag, value)`, in the order they came. `parse` checks what
  every engine checks: BeginString (8), BodyLength (9) and MsgType (35)
  first and in that order, the length counted from after 9's field to
  before 10's, the CheckSum (10) the sum of the bytes modulo 256 as
  three digits, no tag twice outside a group, no empty value. Each
  refusal is a `fix.Error` with the tag and the reason, which the
  session turns into a Reject (35=3) with SessionRejectReason (373).
- **Repeating groups** need a dictionary: a NoXXX count field, then
  that many groups each starting with the group's first tag. The
  dictionary is deoxlang code, a table of the groups and fields of the
  messages the package knows, written from the FIX 4.4 specification:
  the session's messages, NewOrderSingle (D), ExecutionReport (8),
  OrderCancelRequest (F), OrderCancelReplaceRequest (G),
  OrderCancelReject (9), BusinessMessageReject (j), MarketDataRequest
  (V) and its two answers (W, X). A program adds its counterparty's
  custom tags and groups to a copy of it.
- **Typed messages** are structs whose fields carry their tag,
  `@tag(44) price: decimal.Decimal`, decoded from and encoded to a
  `Message` by compile-time reflection, as `encoding/json` does with
  field names. A field's type says its FIX type: `decimal.Decimal` for
  Price, Qty and Amt, `int` for Int and SeqNum, `string` for String,
  FIX's char fields as a one-byte string or an enum with `@tag` values,
  `time.Date` for UTCTimestamp at millisecond precision, `time.Day`
  for LocalMktDate, an Option for a field that may be absent, a `List`
  of a struct for a repeating group. Prices are never floats.

### The FIX session

- **A machine without I/O**, as `std/net/quic`'s connection is: it is
  fed bytes and the time, and says what to send, when to wake it next,
  and what to hand the application. Initiator and acceptor are the
  same machine with a role.
- What it does: Logon (A) with HeartBtInt (108) and ResetSeqNumFlag
  (141) when configured; a Heartbeat (0) after HeartBtInt seconds
  without sending, a TestRequest (1) after that long without
  receiving and a disconnect if it goes unanswered; a ResendRequest (2)
  for a gap, the messages after it queued until the gap is filled; on
  a peer's ResendRequest, the stored application messages sent again
  with PossDupFlag (43) and OrigSendingTime (122), the session's own
  replaced by a SequenceReset-GapFill (4, 123=Y); a sequence number
  lower than expected without PossDupFlag ends the session with a
  Logout (5), as the specification says; Logout answered and the
  connection closed.
- **Sequence numbers are stored before a message is sent**, and a
  received one after it is handed to the application, through a
  `fix.Store` interface: the next numbers in both directions and the
  messages sent, by number. `fix.memory()` is the store of a test;
  `fix.file(path)` appends each message to a file and syncs it before
  the send, and reads it back at start. A session's schedule (the
  hours it is up, its daily reset) is a `time/business` calendar and a
  zone, configured, not built in.
- **Over a connection**, `fix.dial(addr, cfg)` and `fix.listen`, TLS
  when the config has it, one task per session that owns its machine
  and its socket, as `quic` has one per connection. The application
  gets a `Session` that copies and crosses tasks: `send(msg)` waits
  until the message is stored and written, `recv()` the next
  application message, `logout()`; admin messages stay inside.

### Market data: ITCH 5.0 over MoldUDP64

One feed format, Nasdaq's TotalView-ITCH 5.0, chosen because its
specification is public, its messages are fixed-length and big-endian,
which `@wire` structs read without code, and its transport, MoldUDP64,
is the simplest of the multicast ones:

- **`itch`**: one `@wire(be)` struct per message type (System Event,
  Stock Directory, Add Order, Add Order with MPID, Order Executed,
  Order Executed with Price, Order Cancel, Order Delete, Order
  Replace, Trade, Cross Trade, and the rest), and a `decode` that
  dispatches on the type byte and checks the length. Prices are
  `u32`s with four implied decimals, given as `decimal.Decimal` at
  scale 4; timestamps are nanoseconds since midnight in 6 bytes.
- **MoldUDP64**: a session name, a sequence number and a count per
  packet; a gap is asked for again from the request server, over UDP
  unicast, and the messages after it are held until it is filled, as
  a FIX gap is.
- **An order book**: `itch.Book` applies the order messages to the
  orders it holds and keeps the price levels on both sides of each
  stock, with the best bid and offer and the depth.

### Pricing

The API takes and gives `decimal.Decimal` where the result is money or
a rate quoted to a precision, and says the scale and rounding of each
result, as `math/decimal`'s own division does.

- **Discounting**: a discount factor from a rate, a day-count fraction
  (`time/daycount`) and a compounding (simple, periodic or continuous).
  Simple and periodic compounding over whole periods are exact decimal
  arithmetic, rounded once at the scale asked; continuous compounding
  and fractional periods need `exp` and a power, computed in `f64` and
  rounded to the scale asked, which the documentation of each function
  says.
- **Bonds**: the cash flows of a fixed-rate bond from its schedule
  (given as dates, since schedules are a library of their own),
  accrued interest by its day count, the price from a yield, and the
  yield from a price by a root search on decimals to a tolerance the
  caller gives.
- **Black-Scholes**: the price of a European call and put and their
  greeks (delta, gamma, vega, theta, rho), computed in `f64`, since the
  model needs `log`, `sqrt`, `exp` and the normal distribution
  (`std/stats`), with decimals at the boundary; implied volatility by a
  root search.

## Errors

The codec's refusals are values naming the tag and the reason, and the
session turns them into the Reject the specification asks for. A
session's end is a value too: the peer's Logout and its Text, a
heartbeat that went unanswered, a sequence number too low, the
connection lost. A feed's gap that the request server cannot fill is
an error the handler sees, not a book that is quietly wrong. Pricing
functions return a `decimal.Error` for an overflow or a scale they
cannot give, and an error for inputs outside the model (a negative
volatility, a maturity in the past).

## Capabilities

`fix.dial`, `fix.listen` and the feed's sockets use `net`; the file
store uses `fs`; the codec, the session machine, `itch`'s decoder and
book, and `pricing` use nothing. No syntax and no checker change, but
the `@tag` attribute, which compile-time reflection reads as
`encoding/json` reads its own.

## Alternatives not taken

- **Binding QuickFIX.** C++ behind a C shim, threads of its own, and a
  callback API that does not meet tasks; and the session would be the
  one part a deoxlang program could not test under the simulator.
- **Typed messages generated from QuickFIX's XML dictionary.** It would
  cover every message of FIX 4.4, but the dictionary is a download,
  and a generator is a step of its own. The hand-written table covers
  what an order flow and a market-data request use, and grows.
- **FIX's own market-data messages (W, X) as the feed format.** They
  come for free with the session, but no venue sends its full depth
  that way at speed; a binary multicast feed is what a feed handler
  meets.
- **SBE and CME MDP 3.0.** A schema-driven format, which is more
  general, but its schema is a download and its templates change by
  release; ITCH is fixed and public.
- **Black-Scholes in decimals.** It needs `exp`, `log` and the normal
  distribution to dozens of digits, which `math/decimal` does not have
  and a model's inputs do not justify: a volatility is known to two or
  three digits.

## How it would be built

Each step stands alone, with its own test.

1. **UDP multicast in std.** `net.Udp.join_group(group, interface)`
   and `leave_group`, for IPv4 and IPv6, and the multicast TTL and
   loop options. Test: a sender and two receivers on the loopback
   interface, where the system routes multicast there, skipped,
   saying so, where it does not; under the simulator, a group's
   datagram delivered to every host that joined.
2. **The FIX codec.** `fix.Message`, `parse` and `format`, the 4.4
   dictionary of the messages above, and typed messages through
   `@tag`. Test: each message type built, formatted and parsed back to
   itself; the body length and checksum of hand-checked messages; each
   refusal, with its tag and SessionRejectReason; repeating groups
   nested two deep; a fuzz test that parse never panics and that what
   parses formats back to the same bytes.
3. **The FIX session machine.** Without I/O, under a clock it is
   given. Test: a scripted counterparty, message by message: logon,
   heartbeats and a TestRequest on silence, a gap answered with a
   ResendRequest and filled, a resend with PossDupFlag and a GapFill
   for admin messages, a sequence number too low ending the session,
   a reset on logon, the schedule's daily reset; and this machine as
   initiator against itself as acceptor, under a hundred seeds of
   dropped connections, every application message delivered once and
   in order.
4. **FIX over TCP and TLS**, with the file store. Test: an initiator
   and an acceptor over the loopback, orders and execution reports
   both ways from the children of a task scope; the acceptor killed
   and restarted from its file, the session resumed with a resend; the
   same under TLS; interop with QuickFIX if its download is approved
   (open questions).
5. **ITCH 5.0, MoldUDP64 and the book.** Test: each message type
   built from the specification's layout, decoded, and its fields
   checked; a session of packets with a gap, the gap asked for from a
   request server and filled, the messages after it held until then;
   a book's levels after a sequence of adds, executions, cancels and
   replaces, against a book kept by a plain model in the test; under
   the simulator with loss. A sample day's file, if its download is
   approved, replayed and the book's last state checked against the
   file's own trade messages.
6. **Pricing.** Discount factors, bonds and Black-Scholes, with their
   reference values computed with mpmath at 50 digits by a script kept
   in the module's testdata, as std/fft's are. Test: discount factors
   and bond prices exact to the cent where the arithmetic is exact,
   and to the `f64`'s precision where it is not; yields that price
   back to the price they came from; put-call parity; greeks against
   finite differences and against mpmath; implied volatility that
   prices back. This step also updates the persona page's "not yet"
   line for the quant.

## Open questions

The user was away when this was written. Each question below was
decided by the author, as the text above says, and is listed for the
user's review; the steps change if an answer differs.

- **Where it lives.** Decided: a module of its own, `deox-markets`,
  with std gaining only multicast. The alternative is std, as
  `std/net/fix`, `std/finance/itch` and `std/finance/pricing`, which
  would let the steps start without a new repository; making the
  repository is the user's.
- **The feed format.** Decided: TotalView-ITCH 5.0 over MoldUDP64. The
  alternatives were CME MDP 3.0 in SBE, and FIX's own W and X.
- **Typed messages.** Decided: structs with `@tag` through
  compile-time reflection over a hand-written dictionary of the
  messages above. The alternative is a generator from QuickFIX's
  FIX44.xml, which is a download.
- **The store.** Decided: memory and an append-only file, synced
  before each send. A SQL store, as QuickFIX has, can come later over
  `std/database`.
- **Pricing's arithmetic.** Decided: decimals where the arithmetic is
  exact, `f64` inside Black-Scholes and continuous compounding, the
  scale and rounding of every decimal result named by the caller.
- **Downloads, awaiting the user.** The FIX 4.4 specification and the
  ITCH 5.0 specification to write the dictionary and the layouts from
  (the plan relies on what is widely documented, and the steps would
  check against the documents); QuickFIX (Python bindings or
  QuickFIX/J) for interop in step 4; a Nasdaq sample ITCH file for
  step 5. Without them, steps 2 to 5 test against this module's own
  two ends and hand-built messages.
- **FIX versions.** 4.4 only, as the issue asks. FIXT 1.1 with FIX 5.0
  SP2, whose session and application versions are separate, would be a
  dictionary and a BeginString more.
