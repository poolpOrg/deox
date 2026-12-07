# MessagePack: a design sketch

Status: built. All four steps of "How it would be
built" are done, and the *Done* paragraphs of steps 2 to 4 say what
was built and how it is tested. It says what `std/encoding/msgpack` reads and writes, how its
Value is shaped, how a struct's fields map to a map's keys as Go's
libraries map them, and what bounds decoding untrusted bytes, before
any of it is written.

Issue: [#482](https://github.com/poolpOrg/deox/issues/482).

## Why

MessagePack is JSON's data model in binary: the same nil, booleans,
numbers, strings, arrays and maps, plus raw bytes and typed
extensions, each tagged by its first byte. It is the on-disk format of
kloset, Plakar's storage engine. kloset's repository state, its B-tree
nodes, its VFS entries, its objects and chunks and its snapshot
headers are all msgpack, written by Go's `vmihailenco/msgpack/v5`. For
deox to read a kloset repository, or to write objects that kloset
reads, it needs a codec that reads every encoding the specification
allows and writes what that library writes.

`encoding/json`, `encoding/protobuf` and `encoding/toml` already show
the shape. Each has a Value for data of any shape and typed decoding
into a struct through `fields[T]` and a tag, by code the compiler
unrolls (docs/reflection.md). This package takes that shape.

## How kloset writes it

Read from kloset's sources (go.mod pins `vmihailenco/msgpack/v5`
v5.4.1). Types are encoded with `msgpack.Marshal` and its defaults.
Every field is named by a lowercase tag, `msgpack:"parent_path"`. Many
carry `omitempty`, and some carry `-` (a resolved object, a MAC
computed after the fact). The field types:

- `uint32` and `uint64` (versions, lengths, flags, offsets), `float64`
  (entropy), `string`, `bool`.
- `[]byte` (a public key, a security descriptor).
- `objects.MAC` and `uuid.UUID`: fixed-size byte arrays, 32 and 16 bytes.
- `time.Time` (timestamps) and `time.Duration` (an `int64`).
- Nested structs, slices of structs and of strings, and pointers that
  may be nil (`*Summary`, a B-tree node's `*P` next pointer).
- Generic B-tree nodes, `Node[K, P, V]`, with `keys`, `pointers` and
  `values` lists.

Some formats around the msgpack are kloset's own little-endian binary
layouts (the state's delta entries), and are not this package's
concern.

## How Go's libraries map a struct

- **vmihailenco/msgpack** (v5): a struct is a map from field names to
  values, in declaration order. The key is the tag's name or the
  field's own name, `msgpack:"name"`. `omitempty` leaves a zero value
  out, and `-` leaves the field out. `as_array`, on a struct, writes
  its fields as an array in order with no names. `inline` flattens an
  embedded struct. On decoding, an unknown key is skipped, and a key
  that is absent leaves the field at its zero value. `time.Time` is the
  timestamp extension, type -1. `[]byte` and byte arrays are `bin`.
  A nil slice, map or pointer is `nil`.
- **tinylib/msgp** generates code from `msg:"name"` tags, with
  `omitempty`. **ugorji/go/codec** reads `codec:"name"`. Both make the
  same choices on names and absent keys.

The choices that matter for reading kloset:

- **An absent key is a zero value.** Go writers leave out every
  `omitempty` field that is zero. A reader that wants every key, as
  `json.decode` does, cannot read a kloset entry whose entropy is 0.
  So `msgpack.decode` gives an absent key its field's zero value: 0,
  0.0, false, "", an empty List, None. This is the one rule that
  differs from json, and it is Go's.
- **A str is not checked for UTF-8.** The specification says a str
  holds UTF-8. A Go string holds any bytes, and a file name on Linux
  need not be UTF-8, so kloset writes non-UTF-8 strs. The decoder keeps
  a str's bytes as they are, in a `string`, and `bin` goes into
  `bytes`.

## The Value

```
pub enum Value {
    Nil
    Bool(bool)
    /// Every integer that fits an i64, whatever width it was written at.
    Int(i64)
    /// An integer above i64's range: 2^63 to 2^64 - 1.
    Uint(u64)
    Float32(f32)
    Float64(f64)
    /// The bytes of a str, not checked for UTF-8.
    Str(string)
    Bin(bytes)
    Array(List[Value])
    /// The pairs in the order written. Keys may be of any type, and the
    /// first of a repeated key is what get returns.
    Map(List[(Value, Value)])
    /// An extension: its type, -128 to 127, and its data.
    Ext(kind: i8, data: bytes)
    /// The timestamp extension, type -1, in any of its three sizes.
    Timestamp(seconds: i64, nanos: u32)
}
```

Integers are one Value whatever width the bytes used. A positive
fixint, a uint8 and an int64 holding 7 are all `Int(7)`, because a
writer's choice of width is not part of the data. Floats keep their
width, because a float32 widened to f64 and written back would be a
float64. Unknown extensions are kept as `Ext`, so a Value read and
written back loses nothing. A timestamp whose nanoseconds are 10^9 or
more is an error, as the specification says.

`get(key: string)` finds a map's value by a str key, `at(i)` an
array's element, and `as_int`, `as_float`, `as_str`, `as_bin` and
`as_bool` read a scalar.

## Encoding

Each value is written in the smallest form the specification has for
it: an integer in a fixint or the narrowest width that holds it, a str
in fixstr, str8, str16 or str32 by its length. A map's pairs are
written in their order. This is what the specification recommends,
and what the Value encoder does.

The typed encoder writes what kloset's library writes. For each field
type, step 3 checks which bytes vmihailenco/msgpack v5 writes with its
defaults, and the typed encoder writes the same. That covers the
integer widths (whether a `uint32` 7 is a fixint or a uint32, the open
question below), floats, byte arrays and timestamps. The aim is that
an object deox serializes has the bytes, and so the MAC, that kloset's
would have.

## Field names: `@tag("msgpack", ...)`

- A field is the key its tag names, `@tag("msgpack", "parent_path")`,
  or the field's own name.
- `@tag("msgpack", "name,omitempty")` leaves a zero value out on
  encoding, and `@tag("msgpack", "-")` leaves the field out in both
  directions.
- A field's type may be any of i8 to i64, u8 to u64, int, f32, f64,
  float, bool, string, bytes, Value, `time.Date` (the timestamp extension),
  an Option or a List of one of those, or a type that encodes and
  decodes itself.
- A fixed-size byte array, such as kloset's MAC and UUID, is `bytes`
  in deox, or a type over it that decodes itself and checks its
  length.
- A nested struct says so in a line each, as in json:

  ```
  fn (s: Summary) encode_msgpack(out: mut msgpack.Writer) { msgpack.encode_to(s, &out) }
  fn Summary.decode_msgpack(v: msgpack.Value) -> Result[Summary, msgpack.Error] { return msgpack.from_value(v) }
  ```

- **`as_array`.** In deox only fields and enum variants carry tags, so
  a struct cannot say this by itself. A struct written as an array
  calls `msgpack.encode_array_to` and `msgpack.from_array` in those two
  lines in place of `encode_to` and `from_value`. Its fields are then
  its elements, in declaration order.
- A `Map[string, V]` field is a map with str keys, for kloset's
  metadata maps. `inline` is not supported. kloset does not use it,
  and in deox a nested struct's fields stay under its key.

## Limits on untrusted bytes

Whatever the bytes, `decode` returns a Value or an Error and never
panics, in time linear in their length:

- **Depth.** Arrays and maps nested deeper than `max_depth`, 128, are
  refused, because a Value is dropped, copied and encoded by recursion.
  The decoder itself keeps its open containers in a list, as json's
  parser does.
- **Sizes against what is left.** A str, bin or ext header that claims
  more bytes than remain is refused before anything is allocated. So
  is an array or map header that claims more elements than there are
  bytes left, as each element takes at least one byte. A 5-byte array32
  header claiming four billion elements therefore costs nothing.
- **Trailing bytes.** `decode` wants exactly one value. `decode_prefix`
  returns the value and the rest, for a stream of them, as a B-tree
  file or a packfile holds.
- **Errors** give the byte offset and what was expected:
  `msgpack: at byte 17: a str32 of 4294967295 bytes, and 9 are left`.
  A typed decode's Mismatch also names the path: `entry.file_info.size`.

## Testing

- **The specification's examples.** Each format family, its first
  byte and its boundaries (127 and 128, 255 and 256, 2^31 and 2^32,
  31 and 32 bytes for a str), and the three timestamp sizes, are
  decoded from their bytes and encoded back to them.
- **A reference implementation.** Bytes written by
  vmihailenco/msgpack v5 for kloset-shaped structs (an entry, a header,
  an object with its chunks, a B-tree node) are committed as test data.
  They are decoded and checked field by field, and encoded back to the
  same bytes. The small Go program that wrote them is committed beside
  them, so they can be written again.
- **Fuzzing.** `decode` never panics, and a decoded Value encodes and
  decodes back to itself.

## Alternatives not taken

- **Binding a C library** (msgpack-c). That means a dependency for
  every user, C reading untrusted bytes, and an API that does not know
  deox's types.
- **Keeping each integer's width in the Value**, so that a Value read
  and written back is the same bytes. That makes every consumer match
  five integer variants to read one number. The bytes a writer chose
  matter only to a tool that re-signs data unchanged, which can keep
  the bytes themselves.
- **Requiring every key, as json does.** It cannot read Go's
  `omitempty` output, which is most of kloset's.

## How it would be built

1. **The sketch:** this document.

   *Done.* This page, in #491. Where what was built differs from it,
   as the Map's two lists do, or settles one of its open questions,
   as the integer widths are, the *Done* paragraph of that step says
   so.

2. **The dynamic codec:** `std/encoding/msgpack` with the Value,
   `decode`, `decode_prefix` and `encode`, the limits above, and the
   specification's examples.

   *Done.* `std/encoding/msgpack` has the Value, its `get`, `at`,
   `len`, `is_nil` and `as_` methods (`as_uint` besides those above),
   `decode`, `decode_prefix(data, from)` and `encode`. Where it
   differs from the sketch above:

   - A Map is `Map(keys, vals)`, two lists of one length, not a list
     of pairs, so that `get` can lend the value it finds.
   - `decode_prefix` returns the offset past the value, not the rest
     of the bytes, so a stream is read with no copy.
   - The Error has `Malformed(at, msg)`, `TooDeep(at, limit)` and, for
     step 3, `Mismatch(path, msg)`.

   `msgpack_test.dx` decodes and re-encodes every format family at its
   boundaries: integers at each width's edges (127/128, 255/256,
   65535/65536, 2^32, 2^63, and -32/-33 to -2^63), strs, bins and
   arrays at 31/32, 15/16, 255/256 and 65535/65536 bytes, fixext and
   ext, and the timestamp in its three sizes. It checks that a value
   written wider than needed reads the same and is written back at the
   smallest width. It checks the refusals: each truncation, 0xc1, a
   timestamp with 10^9 nanoseconds or more, trailing bytes, and
   headers that claim four billion elements or bytes, refused before
   any allocation. It also checks the depth limit, a stream read with
   `decode_prefix`, and a Value of every kind that encodes and decodes
   back to the same bytes. A fuzz target checks that `decode` never
   panics. The round-trip target is step 4's.
3. **The typed codec:** `encode[T]`, `encode_to[T]`, `decode[T]` and
   `from_value[T]` over `fields[T]` and `@tag("msgpack", ...)`, with
   omitempty, absent keys as zero values, `time.Date` as the
   timestamp, the array form, and the reference bytes from
   vmihailenco/msgpack v5.

   *Done.* `encode_struct[T]`, `encode_to[T]`, `encode_array_to[T]`,
   `decode_struct[T]`, `from_value[T]` and `from_array[T]`, with the
   `Encode` and `Decode` interfaces and a `Writer`. A field's type is
   i8 to i64, int, u8 to u64, f32, f64, float, bool, string, bytes,
   Value or `time.Date`, an Option of int, i64, u32, u64, f64, float,
   bool, string, bytes or `time.Date`, a List of int, i64, u32, u64,
   f64, float, string or bytes, or a type that encodes and decodes itself, alone, in an
   Option or in a List. Where it differs from the sketch above:

   - The names are `encode_struct` and `decode_struct`, because
     `encode` and `decode` are the Value's.
   - A nested type that is absent decodes from Nil, which `from_value`
     and `from_array` take as a struct of zero values, as Go leaves an
     absent struct.
   - A str or a bin goes into a string or a bytes field alike, as Go's
     library allows.

   The integer widths are settled. vmihailenco/msgpack v5's defaults
   write a sized Go integer at its type's width, so a `uint32` holding
   7 is `ce 00 00 00 07` and an `int8` -7 is `d0 f9`. Go's plain `int` or
   `uint` is written in the smallest form. So the typed encoder writes
   i8 to i64 and u8 to u64 at their width, and int in the smallest
   form. A deox struct whose fields have its Go twin's types is written
   to the same bytes, and the reference test checks exactly that.

   `testdata/reference` holds `main.go`, a Go program that writes the
   reference bytes, with a go.mod and go.sum that pin
   github.com/vmihailenco/msgpack/v5 v5.4.1 and
   github.com/vmihailenco/tagparser/v2 v2.0.0. It also holds the eight
   files the program wrote, marked binary in a .gitattributes. They are shaped as kloset's types: a VFS
   entry with its omitempty fields left out and with all of them, a
   snapshot header, an object with its chunks, a B-tree node with a
   nil and a non-nil pointer, a struct of every integer type, and two
   timestamps. `typed_test.dx` decodes each into a deox twin of the Go
   struct, checks its fields, and encodes it back to the same bytes.
   Changing how one integer is written in a file makes that test fail.
   The test also checks integers that do not fit their field, a str for
   an int, an array for a map, and a struct written as an array, nested
   alone and in a List.
4. **Fuzzing:** the two fuzz targets above, with a corpus of the
   reference bytes.

   *Done.* `fuzz_test.dx` has `decode_never_panics` and
   `encode_reads_back`. The second checks that a decoded Value encodes
   and decodes back to itself, and that encoding it again gives the
   same bytes. Both start from a corpus of the eight reference files
   and a map with a bin and a timestamp, under testdata/fuzz, marked
   binary in its own .gitattributes. A run of each,
   1.3 and 2.7 million inputs, found nothing.

## Open questions

- **Integer widths.** Settled in step 3: the type's width, as its
  *Done* paragraph says. A `compact` option, writing the smallest form
  as `UseCompactInts` does, is left for when a format wants it.
- **Map keys of other types.** kloset's maps have str keys. Should
  `Map[K, V]` fields take integer keys too, as protobuf's do?
- **Strict str.** A `decode` option that refuses a str that is not
  UTF-8, for formats that promise it. Not needed for kloset.
