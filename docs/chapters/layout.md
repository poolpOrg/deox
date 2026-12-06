# Binary layout: bit-field, wire and register structs

A chapter of the reference (docs/reference.md): structs whose layout is
the declaration's, for hardware words, network formats and device
registers, their rules, and the errors they raise. Why they are built
this way, and how, is in their design sketch, docs/layout.md.

## What they are for

Three kinds of struct say exactly where their bits are, so a program
reads and writes a format without masks and shifts written by hand:

- **`@bits(uN)`**: fields packed into one integer, from the least
  significant bit up. A page-table entry, a flags word, a packed
  colour.
- **`@wire(be)` or `@wire(le)`**: fields laid out in bytes, in order,
  with no padding and a byte order. A network header, a file format's
  record.
- **`@mmio`**: a block of device registers at an address, read and
  written one volatile access at a time. A UART, a timer.

An ordinary struct needs none of this: use these only where the layout
is fixed by something outside the program.

## The rules

### `@bits`

- The backing type is `u8`, `u16`, `u32`, `u64` or `u128`, and the
  fields' widths add up to it exactly. A gap is a field named `_`,
  zero in a literal and kept as it was by assignment.
- A field is `bool` (one bit), a width `u1` to `u127` or `i2` to
  `i127`, a fixed-width integer, another `@bits` struct, or an enum
  without payloads whose count is a power of two.
- **A width is not a type.** `u40` is written only as a field's type,
  and the field reads as the smallest standard type that holds it, a
  `u64`. Writing a value that does not fit traps, and a constant that
  does not fit is an error.
- `T.from_bits(raw)` and `v.bits()` convert both ways. The struct is
  its integer: it is copied, compared and passed to C as the integer is.

### `@wire`

- Fields are laid out in declaration order with no padding. The
  struct's byte order applies to every field wider than a byte; `@le`
  or `@be` before a field overrides it.
- A field is a fixed-width integer, `f32` or `f64`, a `@bits` struct, a
  `@wire` struct, or an array of these: not `int`, `bool`, or anything
  that owns memory.
- The compiler gives the struct `T.wire_size`, `T.get(bytes, at)` and
  `T.read(s, at)`, which return `None` when too few bytes follow `at`,
  and `v.put(bytes, at)` and `v.push(s)`, which write its byte form.
  In memory it is an ordinary struct.

### `@mmio`

- An `@mmio` struct is never a value. `volatile.at[T](addr)`, inside
  `unsafe`, makes a `volatile.Regs[T]` from the address of the device:
  that is the program's one claim, and every access after it is safe.
- Each field says its mode, `@ro`, `@wo` or `@rw`. `regs.f.read()` is
  one volatile load and `regs.f.write(v)` one volatile store, never
  merged or reordered with another.

### Sizes and offsets

`@size(n)` on any of these structs, or on a `@c` one, states its size
in bytes, and `@offset(n)` a field's offset. Neither moves anything:
they are checked, and an error gives the real figures.

## An example

A page-table entry as a `@bits` struct, and an IPv4 header parsed from
bytes as a `@wire` struct, once from a whole packet and once from one
that is too short:

```dx file=code/layout_packet.dx
@bits(u64) struct Pte {
    present: bool
    writable: bool
    _: u10
    frame: u40
    _: u11
    no_execute: bool
}

@bits(u8) struct VersionIhl {
    ihl: u4
    version: u4
}

@wire(be) @size(20) struct Ipv4Header {
    vihl: VersionIhl
    tos: u8
    total_len: u16
    id: u16
    frag: u16
    ttl: u8
    protocol: u8
    checksum: u16
    src: [4]u8
    dst: [4]u8
}

fn main() {
    let mut e = Pte.from_bits(0)
    e.present = true
    e.frame = 0x1234_5000 >> 12
    print(f"pte 0x{e.bits():x}, frame 0x{e.frame:x}")

    let packet: [20]u8 = [0x45, 0, 0, 20, 0, 1, 0, 0, 64, 6, 0, 0, 10, 0, 0, 1, 10, 0, 0, 2]
    match Ipv4Header.get(packet[..], 0) {
        Some(h) => print(f"v{h.vihl.version}, {h.vihl.ihl * 4} bytes of header, ttl {h.ttl}, to {h.dst[0]}.{h.dst[1]}.{h.dst[2]}.{h.dst[3]}")
        None    => print("too short")
    }
    match Ipv4Header.get(packet[..10], 0) {
        Some(_) => print("parsed")
        None    => print("10 bytes are too short")
    }
}
```

```text output=code/layout_packet.dx
pte 0x12345001, frame 0x12345
v4, 20 bytes of header, ttl 64, to 10.0.0.2
10 bytes are too short
```

## Errors

A constant that does not fit a field's width:

```dx fails=code/layout_width.dx
@bits(u8) struct Mode {
    on: bool
    level: u3
    _: u4
}

fn main() {
    let mut m = Mode.from_bits(0)
    m.level = 9
    print(f"{m.bits()}")
}
```

```text error
code/layout_width.dx:9:15: the constant 9 does not fit in field level of Mode, which is 3 bits and holds 0 to 7; keep the low bits with x & 7, or widen the field; see docs/chapters/layout.md
1 error(s)
```

A stated size the fields do not add up to:

```dx fails=code/layout_size.dx
@wire(be) @size(4) struct Header {
    kind: u8
    flags: u8
    length: u16
    id: u16
}

fn main() {
    print(f"{Header.wire_size}")
}
```

```text error
code/layout_size.dx:1:11: Header is 6 bytes on the wire, and @size(4) says 4; its fields are at kind 0, flags 1, length 2, id 4: remove the field that does not belong or correct @size; see docs/chapters/layout.md
1 error(s)
```

A write to a read-only register:

```dx fails=code/layout_mode.dx
import "volatile"

@mmio @size(8) struct Timer {
    @ro count: u32
    @rw reload: u32
}

fn reset(t: volatile.Regs[Timer]) {
    t.count.write(0)
}

fn timer() -> volatile.Regs[Timer] {
    unsafe { return volatile.at[Timer](0x4000_0000) }
}

fn main() {
    reset(timer())
}
```

```text error
code/layout_mode.dx:9:12: t.count is read-only (@ro at 4:5), so it has read() and no write(); a register that is written is declared @wo or @rw; see docs/chapters/layout.md
1 error(s)
```
