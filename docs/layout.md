# Declarative binary layout: a design sketch

Status: a sketch, not a decision. Nothing of it is implemented, nor is
what it builds on: `@c @packed`, `@c @align(n)`, `@section`, `@export`
and `volatile` are proposed in docs/freestanding.md ("Language
additions", step 4), and neither the parser nor the checker knows any
of them yet. It is written to find out how much of the hand-written
shifting, masking and byte swapping in kernels, drivers, network code
and file formats deoxlang can replace with declarations that the
checker reads, and what that costs the type system.

## Why

Four kinds of program spend much of their code on bits and bytes laid
out by someone else:

- **Kernels**: page-table entries, descriptor tables, the flags of a
  control register. An x86-64 page-table entry is a 64-bit word with a
  present bit at 0, a 40-bit frame number at 12 and a no-execute bit
  at 63.
- **Embedded**: device registers at fixed addresses, some read-only,
  some write-only, each read or written as one access of its width.
- **Network**: headers in big-endian order, fields of 4 and 13 bits.
- **Storage and databases**: on-disk page headers, log records, the
  headers of archives (`std/archive/zip` reads a central directory
  entry of 46 bytes, little-endian; SQLite's file header is 100 bytes,
  big-endian).

Today each is written by hand. `std/archive/zip` checks that 46 bytes
are there, then calls `binary.u16_le(cd, p + 4)`, `binary.u32_le(cd, p
+ 20)` and so on, fourteen calls with fourteen offsets written as
numbers and fourteen bounds checks (std/encoding/binary: "one
unaligned load or store, with one bounds check"). Nothing checks that
the offsets agree with the format, and the struct the values land in
is declared somewhere else.

Other languages divide the problem in pieces. C has bit-fields, whose
order within a unit is the ABI's, has no byte order, and makes packing
an extension. Rust has none of it in the language: crates generate
bit-fields, byte-order wrappers (`zerocopy`) and register blocks
(`svd2rust`). Zig has packed structs of integers of any width and
volatile pointers, but byte order is a call at each use. Erlang's bit
syntax is the best answer for wire formats, as a pattern language of
its own. Go reads a struct with `encoding/binary.Read`, through
reflection, a field at a time.

deoxlang is placed to do better because a struct's layout is already
the compiler's to decide and check, the checker can evaluate sizes and
offsets at the declaration (docs/consteval.md), and docs/reflection.md
gives a way to derive code per field. What is missing is a way to say
what the layout is.

## The idea

Four attributes on structs, and three on fields. Each states a layout,
and the checker verifies it where it is written:

- `@bits(uN)`: a struct that is one integer, its fields bit ranges.
- `@wire`, `@wire(be)`, `@wire(le)`: a struct with a fixed byte form,
  read from and written to bytes by derived functions.
- `@mmio`: a block of device registers, reached at an address.
- `@size(n)` on any of these and on `@c`, `@offset(n)` on a field:
  assertions, never instructions.
- `@be`, `@le` on a field of a `@wire` struct; `@ro`, `@wo`, `@rw` on a
  field of an `@mmio` one.

The attribute set is closed (SYNTAX.md §16), so each is added there.
Field attributes do not exist yet (`ast.Field` has no `Attrs`);
reflection's `@tag` needs them too, and whichever comes first adds them.

## Bit-field structs

```dx fragment
/// An x86-64 page-table entry, as the Intel SDM numbers it, from bit 0.
@bits(u64) struct Pte {
    present: bool
    writable: bool
    user: bool
    write_through: bool
    no_cache: bool
    accessed: bool
    dirty: bool
    huge: bool
    global: bool
    avail: u3
    frame: u40                 // the physical address, shifted right by 12
    avail_high: u7
    key: u4
    no_execute: bool
}

fn map_page(table: mut [512]Pte, i: size, phys: u64) {
    mut e = Pte.from_bits(0)
    e.present = true
    e.writable = true
    e.frame = phys >> 12      // traps unless it fits 40 bits
    table[i] = e
}
```

- The backing type is `u8`, `u16`, `u32`, `u64` or `u128`. Fields are
  placed from the least significant bit up, in declaration order, and
  their widths add up to the backing type's exactly. A gap is a field
  named `_`, which cannot be read or assigned, is zero in a literal,
  and is kept by `from_bits` and assignment, so a reserved bit that
  hardware set is written back as it was.
- A field is `bool` (one bit), a width `u1` to `u127` or `i2` to
  `i127`, a standard integer type, another `@bits` struct, or an enum
  without payloads whose count is a power of two (SPEC §3.2), so that
  every pattern of its bits is a variant.
- **Widths are not types.** `u40` is written only as the type of a
  field in a `@bits` struct, and the field reads as the smallest
  standard type that holds it: `frame` is a `u64`, `avail` a `u8`, an
  `i12` an `i16`, sign-extended. A write is a narrowing conversion
  (SPEC §4.4): a value that does not fit traps, and a constant that
  does not fit is a compile error. Keeping the low bits is written out,
  `x & 0xFF_FFFF_FFFF`.
- `Pte.from_bits(raw)` and `e.bits()` convert both ways. Since every
  field accepts every pattern, the first cannot fail.
- A literal names every field but the `_` ones, as any struct literal
  does; `T.from_bits(0)` and assignments are the short way.

A `@bits` struct is trivially copyable: it is its integer, so no
ownership rule of §2 applies to it beyond those for an integer. It has
C's representation of its backing type, so it may be passed to and
returned from foreign functions (§9) and be a field of a `@c` struct.
Equality compares the whole integer, `_` bits included. It cannot be
generic: a layout is decided where it is declared.

In the C backend the struct is `typedef struct { uint64_t bits; }`,
which every supported ABI passes as it passes the integer; a read is a
shift and a mask, a write a mask, a shift and an or, all on the
integer. C's own bit-fields are not used, since their order is the
ABI's. The LLVM backend treats the type as the integer it is, an `i64`,
not as an aggregate in memory.

Why no `u40` type: 250 new integer types would each need the trapping,
wrapping and checked arithmetic of §4.3, the conversions of §4.4, a
place in the `numeric` bound (§3.1), and, in C, a mask after every
operation, for values that live in a field and are read into an
ordinary integer anyway. Zig has them and pays for it at every
operation. A width is a property of storage; the value is a number.

## Wire structs

```dx fragment
@bits(u8) struct VersionIhl {
    ihl: u4                    // the low nibble: header length in words
    version: u4
}

@bits(u16) struct Fragment {
    offset: u13
    more: bool
    dont: bool
    _: u1
}

@wire(be) @size(20) struct Ipv4Header {
    vihl: VersionIhl
    tos: u8
    total_len: u16
    id: u16
    frag: Fragment
    ttl: u8
    protocol: u8
    checksum: u16
    @offset(12) src: [4]u8
    @offset(16) dst: [4]u8
}

fn parse(packet: []u8) -> Option[Ipv4Header] {
    let h = Ipv4Header.get(packet, 0)?           // one length check
    if h.vihl.version != 4 || h.vihl.ihl < 5 { return None }
    return Some(h)
}
```

- Fields are laid out in declaration order with no padding, each in
  its own size. The struct's byte order applies to every field wider
  than a byte; `@le` or `@be` before a field overrides it. `@wire` with
  no order is allowed when no field is wider than a byte, as in a tar
  header of text fields.
- A field is a fixed-width integer (`u8` to `u64`, `i8` to `i64`),
  `f32` or `f64` as its IEEE bits, a `@bits` struct as its backing
  integer, another `@wire` struct, or an array of these. Not `int`,
  `uint`, `size` or `offset`: they are 64 bits, but they mean an
  ordinary number and never a format's field (SPEC §4.1). Not `bool`,
  whose byte could be neither 0 nor 1, and nothing that owns memory.
- In memory a `@wire` struct is an ordinary struct, laid out as the
  compiler likes; the layout above is its byte form only. It is
  trivially copyable.

The compiler derives, for a `@wire` struct `T`:

- `T.wire_size`, a `size` constant;
- `T.read(s: string, at: size) -> Option[T]` and `T.get(xs: []u8, at:
  size) -> Option[T]`, `None` when fewer than `T.wire_size` bytes follow
  `at`;
- `v.push(sb: mut strbuf)`, which appends the byte form, and `v.put(xs:
  mut []u8, at: size)`, which writes it and, out of range, panics and
  writes nothing, as `binary.put_u16_be` does.

The names are `std/encoding/binary`'s. One difference is deliberate: a
read returns an `Option`, since a message too short for its header is
input, not a bug. Each read checks its length once; every load after
it is unchecked, an unaligned load and a byte swap where the order is
not the target's (`__builtin_bswap16` and its kin in C, `llvm.bswap` in
the IR). Reading copies out of the borrowed bytes, so nothing keeps a
borrow (SPEC §2.2). `put(decoded)` gives back the bytes read, `_`
fields included.

This changes one sentence of SPEC §4.5, "nothing in the language is
endianness-aware": byte order becomes part of a declaration. It is
still not part of a type, values are still plain numbers, and the
target's own order still cannot be observed by safe code.

A generic function asks for this with a marker, `T: wire`, which gives
it `T.wire_size`, `T.get` and `v.put`, as `T: hashable` gives a hash.

## Sizes and offsets, checked

`@size(n)` states the size of a `@c`, `@bits`, `@wire` or `@mmio`
struct, in bytes; `@offset(n)` states a field's offset. Both are checked
and neither moves anything: a layout is the declaration's, and an
assertion that disagrees is an error that gives the real figures:

```
net/ip.dx:14:1: Ipv4Header is 24 bytes on the wire, and @size(20) says 20; its fields are at vihl 0, tos 1, total_len 2, id 4, frag 6, ttl 8, protocol 9, checksum 10, src 12, dst 16, options 20: remove the field that does not belong or correct @size
```

For a `@c` struct the figures are the target's C layout, which the
checker has no notion of today: `@c` is accepted and otherwise not read
by the checker, and every struct is emitted with its fields in
declaration order (SPEC §9). The LLVM backend computes C layouts
already (`llGen.layoutOf`, asserted against the C compiler with
`_Static_assert`); that computation moves to `internal/types`, where
the checker can use it, so a `@size` that holds under one backend holds
under both. With docs/consteval.md, `T.wire_size` and a `@c` struct's
size are constants that may be an array length.

## Register blocks

```dx fragment
import "volatile"

@bits(u32) struct Flags {
    cts: bool
    dsr: bool
    dcd: bool
    busy: bool
    rx_empty: bool
    tx_full: bool
    rx_full: bool
    tx_empty: bool
    ri: bool
    _: u23
}

/// The PL011 UART of qemu's arm64 virt machine, at 0x0900_0000.
@mmio @size(0x34) struct Pl011 {
    @rw dr: u32
    @rw rsr: u32
    _: [16]u8
    @ro @offset(0x18) fr: Flags
    _: [4]u8
    @rw ilpr: u32
    @rw ibrd: u32
    @rw fbrd: u32
    @rw lcr_h: u32
    @rw cr: u32
}

fn put(uart: volatile.Regs[Pl011], b: u8) {
    while uart.fr.read().tx_full { }
    uart.dr.write(u32(b))
}

let uart = unsafe { volatile.at[Pl011](0x0900_0000) }
```

- An `@mmio` struct is never a value: it cannot be made, copied or
  borrowed, only reached through `volatile.Regs[T]`, which
  `volatile.at[T](addr)` makes from an address inside `unsafe`. That
  call is the one claim the program makes: that a device of this shape
  is mapped there. Every access after it is safe, because a register
  holds bits, and no value of the program is invalidated by what a
  device puts there.
- Each field says its mode, `@ro`, `@wo` or `@rw`; one that says none
  is an error, since a register map is where a guess is costly. A
  field is a `u8` to `u64`, a `@bits` struct, or an array of them; each
  register's offset must be a multiple of its size. `_` fields are
  gaps, as before.
- `regs.f.read()` is one volatile load of the register's width, and
  `regs.f.write(v)` one volatile store. `regs.f` alone is not a value,
  so a read that pops a FIFO is visible where it happens. An array
  register is indexed first, `regs.data[i].read()`, with a bounds
  check. A change of one field of a `@bits` register is written out: a
  `read`, an assignment, a `write`. Nothing reads behind a `@wo`
  register's back.
- The backends emit exactly one access per call, never merged, split
  or reordered against another volatile access: `*(volatile uint32_t
  *)(base + 0x18)` in C, `load volatile i32, ptr %p, align 4` in the
  IR. Ordering against ordinary memory, for DMA, is `atomic.fence` of
  docs/freestanding.md.
- `volatile.Regs[T]` is an address: trivially copyable, and not
  shareable (§6.3), since two tasks doing a read-modify-write of one
  register race in a way no type can see.

The checker enforces the modes, with the fix in the message:

```
uart.dx:31:13: fr is read-only (@ro at uart.dx:20:5), so it has read() and no write(); a register that is written is declared @wo or @rw
```

## Binding C

`deox bind` makes a C struct with a bit-field opaque today
(`internal/bind/bind.go`: "it has bit-fields"), and binds a struct
whose layout clang changes by an attribute as if it had none: `struct
p { char a; int b; } __attribute__((packed))` is written as a plain
`@c struct p` of 8 bytes, for 5 in C.

With this sketch, bind asks clang for the layout it reads
(`-Xclang -fdump-record-layouts`, for the target), and:

- writes `@size(n)` on every struct it binds and `@offset(n)` on every
  field, so a layout deoxlang would get wrong is a compile error, not
  a silent mismatch;
- writes each run of bit-fields that clang places in one unit as a
  `@bits` struct of that unit's width, at the unit's offset: `struct
  demo_flags { unsigned a : 1; unsigned b : 3; }` becomes `@bits(u32)
  struct demo_flags_bits0 { a: u1, b: u3, _: u28 }` and `@c @size(4)
  struct demo_flags { bits0: demo_flags_bits0 }`. clang has applied
  the ABI's rules, the Windows ones included, so bind copies an
  answer and needs no rules of its own;
- writes `@c @packed` once freestanding.md's step 4 is in, and until
  then keeps a packed struct opaque, saying why.

## Alternatives not taken

- **C's bit-fields.** Their order within a unit and the unit itself
  are the ABI's, which differs between Windows and the others. A
  layout written to match hardware cannot depend on it.
- **Integer types of any width** (Zig): above, under bit-field structs.
- **Byte order in the type** (`u16be`, zerocopy's `U16<BE>`): every
  numeric type twice, arithmetic on values whose type says nothing
  about what they are, and conversions at every use. The order belongs
  to the storage.
- **Casting bytes to a packed struct in place** (C, zerocopy): it
  needs `unsafe` or an alignment and validity proof, gives native
  order only, and keeps a borrow of the buffer. Copying 20 or 46 bytes
  out costs less than the fourteen checks it replaces.
- **A bit-pattern language in `match`** (Erlang): the most expressive
  answer for variable formats, and a second pattern language. A
  `@wire` struct covers the fixed headers that most formats start
  with; what follows them stays code.

## How it would be built

In order, each step shipping on its own:

1. **`@size` and `@offset` on `@c` structs, and bind's layouts.** Field
   attributes in `internal/parser` and `internal/ast`; the C layout
   moved from `internal/cgen/llvm.go` to `internal/types`; the check in
   a new `internal/checker/layout.go`; `internal/bind` reading clang's
   record layout, writing the assertions, and keeping packed structs
   opaque. Test: checker cases for a wrong size and a wrong offset,
   with the figures; `TestBind` with a packed struct, now opaque with
   its reason, and every bound struct carrying `@size`; the bindings of
   the headers `bind_ext_test.go` reads still check.
2. **`@bits` structs.** Widths in field types, `_` fields, the rules
   above, `from_bits` and `bits`, both backends. Files:
   `internal/parser`, `internal/checker/layout.go`, `internal/types`,
   `internal/cgen/gen.go`, `internal/cgen/body.go`, `internal/cgen/llvm*.go`.
   Test: `Pte` in `cmd/deox/testdata/freestanding/prog.dx`, which
   builds entries and hands them to `host.c`, where the same entry
   declared with C shifts must agree bit for bit, natively and for
   arm64 under qemu; checker cases for widths that do not add up, a
   `u40` outside a `@bits` struct, an enum of three variants, a value
   that does not fit.
3. **bind's bit-fields.** Units from clang's layout written as `@bits`
   structs. Test: `bind_ext_test.go`'s `demo_flags` is no longer
   opaque; a C harness sets fields in C and reads them in deoxlang, and
   the other way.
4. **`@wire` structs and their derived functions.** Files:
   `internal/checker/layout.go`, a derivation beside the derived
   equality in the C generator and in the LLVM backend's IR. Test: an
   IPv4 and TCP parser, `internal/cgen/testdata/layout_net.dx`, over a
   captured packet: headers decoded, checksums verified, the packet
   written back byte for byte, under both backends; the generated C of
   `Ipv4Header.get` holds one length check; a `bool`, an `int` and an
   owned field refused.
5. **`std/archive/zip` rewritten over it.** The local header, the
   central directory entry and the end records as `@wire(le)` structs
   with their sizes; `std/archive/tar`'s header as a `@wire @size(512)`
   struct of text fields, its octal parsing unchanged. Test: the
   packages' tests unchanged, under wasmtime too, and their benchmarks
   against the hand-written reads.
6. **`@mmio` and `volatile.Regs`.** Needs `volatile` from
   freestanding.md's step 4. Files: `internal/checker/layout.go`,
   `std/volatile`, both backends. Test: checker cases for each mode
   misused and a misaligned register; a backend test that reads the
   generated C and IR for exactly one volatile access per call; the
   PL011 above printing from the arm64 `virt` kernel of
   freestanding.md's step 5.

## Open questions

- **Bit order for network formats.** RFCs draw a header from the most
  significant bit, so `VersionIhl` above lists `ihl` first and the RFC
  lists `version` first. `@bits(u8, msb)` would follow the drawing;
  whether a second order is worth a second rule to remember.
- **Reaching through a unit.** C code writes `f.a` where bind's
  binding writes `f.bits0.a`. Letting the fields of a `@bits` field be
  named through the struct that holds it would remove that, for every
  struct, not only bound ones.
- **Derivation as library code.** `get` and `put` are derived by the
  compiler, as equality and hashing are (§3.1). With reflection's tags
  and building values, and consteval for offsets, they could be a
  generic function over `fields[T]` in `std/encoding/binary`; the same
  question as reflection's derived defaults.
- **Views.** A large header read for one field pays for a copy of all
  of it. A borrowed view, `Ipv4Header.view(xs)`, whose field reads
  load from the bytes, is possible under §2.2's rules for slices, and
  waits for a measurement that needs it.
- **Register maps from vendors.** Microcontroller vendors publish
  register maps as SVD files; a `deox bind` for them, writing `@mmio`
  structs, is the natural next tool.
