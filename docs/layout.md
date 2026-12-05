# Declarative binary layout: a design sketch

Status: built. Steps 1 to 6 of "How it would be built" are done;
the *Done* paragraphs say what was built and how it is tested. What it
builds on is: `@c @packed`, `@c @align(n)`, `@section`, `@export`,
`volatile` and `atomic` are docs/freestanding.md's step 4, and SYNTAX
§16 and SPEC §2.7 say what they are. It is written to find out how much hand-written shifting, masking
and byte swapping deoxlang can replace with declarations the checker
reads, and what that costs the type system.

Issue: [#14](https://github.com/poolpOrg/deox/issues/14).

## Why

Four kinds of program spend much of their code on bits and bytes laid
out by someone else. Kernels: page-table entries, descriptor tables,
control registers. Embedded code: device registers at fixed
addresses, some read-only, some write-only, each accessed at its
width. Network code: big-endian headers with fields of 4 and 13 bits.
Storage and databases: page headers, log records, archive headers
(a zip central directory entry is 46 bytes, little-endian; SQLite's
file header 100 bytes, big-endian).

Today each is written by hand. `std/archive/zip` checks that 46 bytes
are there, then calls `binary.u16_le(cd, p + 4)`, `binary.u32_le(cd, p
+ 20)` and so on, fourteen calls with fourteen offsets written as
numbers and fourteen bounds checks (std/encoding/binary: "one
unaligned load or store, with one bounds check"). Nothing checks that
the offsets agree with the format, and the struct the values land in
is declared somewhere else.

C has bit-fields whose order is the ABI's, no byte order, and packing
as an extension. Rust leaves all of it to crates (`zerocopy`,
`svd2rust`). Zig has packed structs of integers of any width, but byte
order is a call at each use. Erlang's bit syntax is a pattern language
of its own. Go's `encoding/binary.Read` goes through reflection, a
field at a time.

deoxlang is placed to do better because a struct's layout is already
the compiler's to decide and check, the checker can evaluate sizes and
offsets at the declaration (docs/consteval.md), and docs/reflection.md
gives a way to derive code per field. What is missing is a way to say
what the layout is.

## The idea

Four attributes on structs, and three kinds on fields. Each states a layout,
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
Field attributes came with reflection's `@tag` (`ast.Field.Attrs`);
`@size` and `@offset` are in (step 1), and so is `@bits` (step 2),
which `deox bind` writes for C's bit-fields (step 3), and `@wire`,
`@be` and `@le` (step 4).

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
    let mut e = Pte.from_bits(0)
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
  `i127`, a fixed-width integer type (`u8` to `u128`, `i8` to `i128`:
  not `int`, `uint`, `size` or `offset`, whose width is the
  machine's), another `@bits` struct, or an enum without payloads whose
  count is a power of two (SPEC §3.2), so that every pattern of its
  bits is a variant.
- **Widths are not types.** `u40` is written only as the type of a
  field in a `@bits` struct, and the field reads as the smallest
  standard type that holds it: `frame` is a `u64`, `avail` a `u8`, an
  `i12` an `i16`, sign-extended. A write is a narrowing conversion
  (SPEC §4.4): a value that does not fit traps, and a constant that
  does not fit is a compile error. Keeping the low bits is written out,
  `x & 0xFF_FFFF_FFFF`.
- `Pte.from_bits(raw)` and `e.bits()` convert both ways; every field
  accepts every pattern, so the first cannot fail. A literal names
  every field but the `_` ones, as any struct literal does.

A `@bits` struct is its integer: trivially copyable, so §2 asks
nothing more of it than of an integer, and with C's representation of
its backing type, so it may cross a foreign call (§9) and be a field of
a `@c` struct. Equality compares the whole integer, `_` bits included.
It cannot be generic: a layout is decided where it is declared.

In the C backend the struct is `struct { uint64_t m_bits; }`, which
every supported ABI passes as it passes the integer; a read is a shift
and a mask, a write a mask, a shift and an or. C's bit-fields are not
used, since their order is the ABI's. The LLVM backend keeps the
struct in memory, as it keeps every struct, and a read or a write
loads the word, an `i64` here, and works on it in a register.

Why no `u40` type: some 250 new integer types would each need the
arithmetic of §4.3, the conversions of §4.4, a place in the `numeric`
bound (§3.1), and in C a mask after every operation, for values read
into an ordinary integer anyway. A width is a property of storage.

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
- `v.push(sb: mut string)`, which appends the byte form, and `v.put(xs:
  mut []u8, at: size)`, which writes it and, out of range, panics and
  writes nothing, as `binary.put_u16_be` does.

The names are `std/encoding/binary`'s. One difference is deliberate: a
read returns an `Option`, since a message too short for its header is
input, not a bug. Each read checks its length once; every load after
it is unchecked, an unaligned load and, where the order is not the
target's, `__builtin_bswap16` or its kin. These functions are generated
C under both backends, as derived equality is. Reading copies out of
the borrowed bytes, so nothing keeps a borrow (SPEC §2.2), and
`put` of what was read gives back the bytes, `_` fields included.

A generic function asks for these with a marker, `T: wire`, as `T:
hashable` asks for a hash.

This changes one sentence of SPEC §4.5, "nothing in the language is
endianness-aware": byte order becomes part of a declaration. It is
still not part of a type, and the target's own order still cannot be
observed by safe code.

## Sizes and offsets, checked

`@size(n)` states the size of a `@c`, `@bits`, `@wire` or `@mmio`
struct, in bytes; `@offset(n)` states a field's offset. Both are checked
and neither moves anything: a layout is the declaration's, and an
assertion that disagrees is an error that gives the real figures. Had
`Ipv4Header` above an `options: [4]u8` at its end:

```
net/ip.dx:14:1: Ipv4Header is 24 bytes on the wire, and @size(20) says 20; its fields are at vihl 0, tos 1, total_len 2, id 4, frag 6, ttl 8, protocol 9, checksum 10, src 12, dst 16, options 20: remove the field that does not belong or correct @size
```

For a `@c` struct the figures are the target's C layout, which
`types.LayoutOf` computes (internal/types/layout.go): the computation
the LLVM backend laid out its IR by, checked by `_Static_assert` in
its C unit, moved to `internal/types` so that the checker reads the
same one (step 1).

## Register blocks

```dx fragment
import "volatile"

@bits(u32) struct Flags {
    _: u4                      // cts, dsr, dcd, busy: not used here
    rx_empty: bool
    tx_full: bool
    _: u26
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
    @rw @offset(0x30) cr: u32
}

fn console() -> volatile.Regs[Pl011] {
    unsafe { return volatile.at[Pl011](0x0900_0000) }
}

fn put(uart: volatile.Regs[Pl011], b: u8) {
    while uart.fr.read().tx_full { }
    uart.dr.write(b as u32)
}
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

`deox bind` made a C struct with a bit-field opaque until step 3. A
struct whose layout
clang changes by an attribute is bound `@c @packed` when clang places
every field at the next byte, and opaque, saying why, when its layout
is neither that nor the natural one: `#pragma pack(2)`, or an
alignment of its own.

With this sketch, bind asks clang for the layout it reads
(`-Xclang -fdump-record-layouts`, for the target), and:

- writes `@size(n)` on every struct it binds and `@offset(n)` on every
  field, so a layout deoxlang would get wrong is a compile error, not
  a silent mismatch (step 1 does this);
- writes each run of bit-fields that clang places in one unit as a
  `@bits` struct of that unit's width, at the unit's offset: `struct
  demo_flags { unsigned a : 1; unsigned b : 3; }` becomes `@bits(u32)
  struct demo_flags_bits0 { a: u1, b: u3, _: u28 }` and `@c @size(4)
  struct demo_flags { bits0: demo_flags_bits0 }`. clang has applied
  the ABI's rules, the Windows ones included, so bind copies an
  answer and needs no rules of its own (step 3 does this);
- writes `@c @align(n)` and `@c @packed @align(n)` too, which the
  probe of each candidate layout cannot yet tell apart from the rest
  without the record layout's numbers.

## Alternatives not taken

- **C's bit-fields.** Their order within a unit and the unit itself
  are the ABI's, which differs between Windows and the others. A
  layout written to match hardware cannot depend on it.
- **Byte order in the type** (`u16be`, zerocopy's `U16<BE>`): every
  numeric type twice, and conversions at every use, for what is a
  property of storage.
- **Casting bytes to a packed struct in place** (C, zerocopy): it
  needs `unsafe` or an alignment and validity proof, gives native
  order only, and keeps a borrow of the buffer. Copying 20 or 46 bytes
  out costs less than the fourteen checks it replaces.
- **A bit-pattern language in `match`** (Erlang): the most expressive
  answer, and a second pattern language. A `@wire` struct covers the
  fixed headers most formats start with; what follows stays code.

## How it would be built

In order, each step shipping on its own:

1. **`@size` and `@offset` on `@c` structs, and bind's layouts.** Field
   attributes in `internal/parser` and `internal/ast`; the C layout
   moved from `internal/cgen/llvm.go` to `internal/types`; the check in
   a new `internal/checker/layout.go`; `internal/bind` reading clang's
   record layout, writing the assertions, and keeping packed structs
   opaque. Test: checker cases for a wrong size and offset; `TestBind`
   with a packed struct, now opaque with its reason, and `@size` on
   every bound struct, the bindings still checking.

   *Done.* `types.LayoutOf` in internal/types/layout.go is the C
   layout of any type the backends lay out, moved out of the LLVM
   backend, whose `layoutOf` now converts its result and asserts it as
   before, so `TestLLVMBackend` holds the computation to the C
   compiler's. `@size` and `@offset` join the closed set, and
   `checkSizeOffset` in internal/checker/layout.go holds them to that
   layout on a `@c` struct, with the real size and every field's
   offset in the refusal, and refuses them on a struct without `@c`.
   `deox bind` asks clang for the layout of every complete record it
   binds (`readLayouts` in internal/bind/layout.go, a probe that
   forces each with `sizeof` under `-fdump-record-layouts`, since the
   `-complete` form dumps a record before a trailing attribute is
   applied) and writes `@size(n)` on the struct and `@offset(n)` on
   each field; packed structs were already bound `@c @packed` or
   opaque, which stands. Tested by err/clayout.dx and ok/clayout.dx in
   internal/checker/testdata, the latter run under both backends by
   `TestPrograms` and `TestLLVMBackend`, and by `TestBind` and
   `TestBindPacked`, whose bindings carry the assertions and still
   check.
2. **`@bits` structs**, with `_` fields, `from_bits` and `bits`, in
   `internal/parser`, `internal/checker/layout.go`, `internal/types`,
   `internal/cgen/gen.go`, `body.go` and `llvm*.go`. Test: `Pte` in
   `cmd/deox/testdata/freestanding/prog.dx`, whose entries `host.c`
   decodes with C shifts and must agree with bit for bit, natively and
   for arm64 under qemu; checker cases for widths that do not add up,
   a `u40` outside a `@bits` struct, an enum of three variants.

   *Done.* `@bits(uN)` joins the closed set. Its struct's underlying
   type is a struct of one field, the word (`types.BitsWord`), so
   everything that lays out, copies, compares, hashes or passes a
   struct does so with the integer unchanged, and the fields a program
   names are `types.BitsLayout` on the type (internal/types/bits.go).
   internal/checker/bits.go places them, refuses a sum that is not the
   integer's with the bits left over or the bits too many, a width
   outside a `@bits` struct with the type to write, an enum that is not
   a power of two, `int` and its kin, and a constant a width does not
   hold; a read selects the word (`Selection.Bits`), so locating it
   through an element, a handle, a raw pointer or a struct is what
   locating any field is, and the backends add only the shift and the
   mask (internal/cgen/bits.go, llvmbits.go, no function kept in C).
   A compound assignment is rewritten as the plain one, as a vector's
   is; `&` of a field, assigning a part of a `@bits` field, a pattern,
   `@tag` and `fields[T]` are refused with the edit to make. `@size`
   states a `@bits` struct's size. Tested by err/bits.dx and
   ok/bits.dx in internal/checker/testdata, the latter, with
   ok/bitstrap.dx, whose writes past a width trap, run under both
   backends by `TestPrograms` and `TestLLVMBackend`; and by
   `TestFreestanding`, which links `pte.dx` with `host.c`, whose
   `host_pte` decodes the entry with C shifts and builds one back,
   natively and for arm64 under qemu. The entry is a program of its
   own and not part of prog.dx because `TestWasm` builds prog.dx for
   WASI, where there is no host to define `host_pte`.
3. **bind's bit-fields.** Units from clang's layout written as `@bits`
   structs. Test: `bind_ext_test.go`'s `demo_flags` is no longer
   opaque; a C harness sets fields in C and reads them in deoxlang, and
   the other way.

   *Done.* clang's record layout gives each bit-field a byte and a
   bit range (`readLayouts` now keeps them, and the alignment), and
   `placeUnits` in internal/bind/bits.go groups each run of them into
   units: the widest integer, no wider than the struct's alignment,
   at a multiple of its own size inside the bytes the run has, up to
   the next field that is not a bit-field; a zero width ends a unit,
   and an unnamed bit-field is a `_` gap. Each unit is written as
   `@bits(uN) struct S_bitsK`, held by S as the field `bitsK` at its
   offset. A probe then asks clang whether a struct of those units, as
   `uintN_t`, and the other fields is C's struct, by size, alignment
   and every offset, and whether it is with its alignment raised,
   which is then written `@align(n)`; either failing, or a bit-field
   of `char` or of an enum, whose signedness is the compiler's, a
   signed one of one bit, one that lies across bytes no unit holds,
   or a packed struct with bit-fields, makes the struct opaque with
   that reason. Bound for `x86_64-pc-windows-msvc`, the same header
   gives units where MSVC places its bit-fields, as clang reports
   them; no test holds that yet. Tested by `TestBind`,
   whose `demo_flags` is the binding above; by `TestBindBits` over
   internal/bind/testdata/bits.h, a run between other fields, signed
   widths, a bool, padding, a zero width, a 40-bit field, a raised
   alignment and each opaque case, the bindings checking; and by
   `TestBitFieldHeader` in internal/cgen, which imports
   testdata/bitfields/flags.h under both backends and links its C:
   deoxlang reads what C set, C reads what deoxlang set, and a struct
   of bit-fields is passed by value each way.
4. **`@wire` structs and their derived functions.** Files:
   `internal/checker/layout.go`; the functions generated as C beside
   the derived equality (`Gen.eqFn`), which the LLVM backend calls as
   it calls that. Test: an
   IPv4 and TCP parser, `internal/cgen/testdata/layout_net.dx`, over a
   captured packet: headers decoded, checksums verified, the packet
   written back byte for byte, under both backends; the generated C of
   `Ipv4Header.get` holds one length check; a `bool`, an `int` and an
   owned field refused.

   *Done.* `@wire`, `@wire(be)` and `@wire(le)` join the closed set,
   with `@be` and `@le` on a field. A `@wire` struct is an ordinary
   struct whose byte form is `types.WireLayout` on the type
   (internal/types/wire.go); internal/checker/wire.go places its
   fields, refuses a field with no byte form (`bool`, `int` and its
   kin, a 128-bit word, anything that owns memory) and a word whose
   order nothing says, each with the field to write, and holds
   `@size` and `@offset` to the byte form with the figures in the
   refusal, in the words above. `T.get`, `T.read`, `v.put` and
   `v.push` are builtins the checker declares on the type, so a call
   of one is a call like any other and its effects are declared
   (`get` and `read` `@noalloc @noblock @nopanic`); internal/cgen/wire.go
   writes their C beside the derived equality, one length check and
   then `dx_load_u16_be` and its kin, and the LLVM backend calls that C
   as it calls every builtin. `T.wire_size` is the literal it stands
   for. Not built: `_` fields, since a literal names every field and
   the backends would have to zero the ones it cannot, so bytes a
   format reserves are a named field, `reserved: [2]u8`; and the
   `T: wire` bound, which waits for a generic caller. Tested by
   `TestWireLayout` over internal/cgen/testdata/layout_net.dx, a
   72-byte IPv4 and TCP packet with options and a payload, decoded,
   both checksums verified, written back byte for byte with `push`
   and `put`, a short buffer giving `None` and a `put` past the end
   panicking, under both backends, with the C of `Ipv4Header.get`
   read for its one check and its unchecked loads; by err/wire.dx and
   ok/wire.dx in internal/checker/testdata, the latter, every kind of
   field in both orders and with a field's own, run under both
   backends by `TestPrograms` and `TestLLVMBackend`.
5. **`std/archive/zip` rewritten over it.** The local header, the
   central directory entry and the end records as `@wire(le)` structs
   with their sizes; `std/archive/tar`'s header as a `@wire @size(512)`
   struct of text fields, its octal parsing unchanged. Test: the
   packages' tests unchanged, under wasmtime too, and their benchmarks
   against the hand-written reads.

   *Done.* std/archive/zip reads and writes its end record, the ZIP64
   locator and end record, each central directory header, each local
   header and the ZIP64 data descriptor as `@wire(le)` structs with
   their `@size`, `EndRecord.read(data, e) or return bad(...)` in
   place of the checks and offsets before each field; the extra
   fields, whose layout depends on their id, stay `binary` calls.
   std/archive/tar reads a header block as `Ustar`, a `@wire @size(512)`
   struct of text fields, and GNU's use of the prefix bytes and its
   sparse continuation blocks as two more views of 512 bytes
   (`GnuTail`, `SparseBlock`); `number` and `text` read a field's
   bytes, their parsing unchanged, and the writer fills a `Ustar` and
   puts it to sum the checksum. The packages' tests are unchanged and
   pass, as do the archive interop tests of internal/cgen (Info-ZIP,
   Python's zipfile, GNU tar and bsdtar archives, both backends).
   zip_test.dx's benchmarks walk a directory of a thousand headers both
   ways: `central_headers` with `CentralHeader.read`,
   `central_headers_by_hand` with the fourteen `binary` reads parse
   made before, each checked; on a busy machine the C backend gives
   54 and 55 µs, the LLVM backend 102 and 151 µs, which calls the
   generated C for the first and checks every read of the second.
   The wasmtime run is CI's: this machine's clang has no wasm32
   builtins.
6. **`@mmio` and `volatile.Regs`.** Needs `volatile` from
   freestanding.md's step 4. Files: `internal/checker/layout.go`,
   `std/volatile`, both backends. Test: checker cases for each mode
   misused and a misaligned register; a backend test that reads the
   generated C and IR for exactly one volatile access per call; the
   PL011 above printing from the arm64 `virt` kernel of
   freestanding.md's step 5.

   *Done.* `@mmio`, `@ro`, `@wo` and `@rw` join the closed set.
   std/volatile has `Regs[T]`, a raw pointer, and `at[T](addr)`, which
   the checker refuses outside `unsafe` and on a `T` that is not
   `@mmio`. internal/checker/mmio.go gives an `@mmio` struct an opaque
   type, so it is never a value, and `types.MmioLayout`
   (internal/types/mmio.go): its registers placed as written, `_`
   fields as gaps, each with a mode, an unsigned integer or a `@bits`
   struct of at most 64 bits or an array of them, at a multiple of its
   width, `@size` and `@offset` held to the map. `regs.f` is
   selectable only as the receiver of `read()` or `write(v)`, which
   the selector learns before it checks the receiver; the two are a
   call kind of their own (`CallMmio`) that internal/cgen/mmio.go
   lowers to one volatile load or store of the register's width, a
   `@bits` register its word and an element of an array of registers
   checked first. Tested by err/mmio.dx and ok/mmio.dx in
   internal/checker/testdata, the latter, a PL011 and an array of
   registers over memory standing for a device, run under both
   backends by `TestPrograms` and `TestLLVMBackend`; by `TestMmioCode`
   in internal/cgen, which reads the C and the IR of four functions
   for exactly one volatile access of the register's width per call;
   and by `TestBoot`, whose arm64 kernel now drives its PL011 as the
   `Pl011` above, `console().cr.write(0x301)` and `uart.fr.read()`
   until `tx_full` clears, then `uart.dr.write(c)`, its output on the
   serial port and its panic reaching it as before.

## Open questions

- **Bit order for network formats.** RFCs draw a header from the most
  significant bit, so `VersionIhl` above lists `ihl` first and the RFC
  lists `version` first. `@bits(u8, msb)` would follow the drawing;
  whether a second order is worth a second rule to remember.
- **Reaching through a unit.** C writes `f.a` where bind's binding
  writes `f.bits0.a`; naming a `@bits` field's fields through the
  struct that holds it would remove the difference.
- **Derivation as library code.** `get` and `put` are derived by the
  compiler, as equality and hashing are (§3.1). With reflection's tags
  and building values, and consteval for offsets, they could be a
  generic function over `fields[T]` in `std/encoding/binary`; the same
  question as reflection's derived defaults.
- **Views.** A borrowed `Ipv4Header.view(xs)` that loads each field
  when read is possible under §2.2's rules for slices; it waits for a
  header large enough that the copy shows.
- **Vendors' register maps.** SVD files describe microcontrollers'
  registers; a `deox bind` for them, writing `@mmio` structs, would be
  the next tool.
