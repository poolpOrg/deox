# Dataframes: a design sketch

Status: built. Steps 1 to 10 of "How it would be built" are done; their *Done* paragraphs say what was built and how it
is tested. It is written to find out whether deox can offer columnar
tables, in the spirit of Polars rather than pandas, whose columns are
typed, whose Decimal arithmetic is as exact as `math/decimal`'s, whose
kernels run at the speed of loops written by hand, and whose edges are
the program's own structs, without macros and without a second
language for expressions.

Issue: [#75](https://github.com/poolpOrg/deox/issues/75).

## Why

The website's fintech persona (htdocs/personas.html) is "not yet a fit"
for someone who needs dataframes. What that person does all day is a
handful of operations over tables of a few thousand to a few hundred
million rows: read a CSV export or a Parquet file, keep the rows that
match, add a column computed from others, group by an account and sum,
join with another table, write the result. Today each is a loop over a
`List` of structs, written again for every report, with a `Map` for the
group-by and another for the join, and a CSV reader written by hand
since std has none.

The ways other languages offer this:

- **pandas** (Python): a frame of columns over NumPy arrays, with a row
  index that every operation aligns on. Dynamic types, a `NaN` that is
  also the null of a float column, an `object` column for anything
  else, copies that are hard to predict. Fast where NumPy is, slow in
  any row-wise `apply`.
- **Polars** (Rust, with a Python face): columns in Apache Arrow's
  layout (a buffer of values, a validity bitmap, strings as bytes and
  offsets), no row index, an expression language (`col("a") * 2 >
  col("b")`) evaluated column at a time by typed kernels, an eager API
  and a lazy one whose plan is optimised before it runs. Columns are
  shared by reference count, so a projection copies nothing. Types are
  checked when the expression meets the schema, at run time, with
  errors that name the column.
- **R's data.frame and data.table, Julia's DataFrames.jl**: the same
  columnar model; Julia's columns are typed vectors, and a kernel over
  one is compiled for its type.
- **Go**: nothing in the standard library but `encoding/csv`;
  gota and others are outside it, and none is used much.
- **Rust**: Polars and DataFusion are crates. The standard library has
  neither CSV nor Parquet.
- **SQL**: the model all of these approximate, with a planner.

Polars is the right model for deox. It has no index to align on,
its columns are typed buffers the program can borrow as slices, its
expressions are values that an ordinary library can build, its nulls
are a bitmap and not a float, and its sharing by count is what §2.3
already gives every value.

## Where it lives

In std, as four packages:

- `encoding/csv`: RFC 4180 records, read and written, and records as
  structs through reflection, as `encoding/json` and `database/sql`
  have. Useful without any frame: Go has it in its library for that
  reason.
- `compress/snappy`: Parquet's most common codec; std has `flate`,
  `zstd` and `lz4` already.
- `encoding/parquet`: the file format, flat schemas, read and written.
- `frame`: the columnar table, its expressions and its operations.

The case for a module outside std is real. SPEC §1 lists "a standard
library beyond what the compiler and the runtime need" as a non-goal,
and a frame is far from what the compiler needs. But that line was
written before std grew `database/sqlite`, `compress/xz`, `net/http2`
and `math/decimal`, and the reason it grew holds here: there is no
ecosystem, by the same §1, no registry (§8.3: a dependency is always
written with its URL), and a module that nobody can find is not an
answer to "not yet a fit". PostgreSQL's driver is a module,
deox-postgres, and rightly: it is a binding to one server, which
belongs with that server. A frame is bound to nothing outside the
program. Three things tie the frame to std besides:
its column types are std's (`math/decimal`'s `Decimal`, `time`'s
`Date`), its kernels are written against the prelude's `Simd` and the
bounds proof (docs/simd.md), which std is where those are exercised,
and its edges are reflection (docs/reflection.md), whose other users,
typed JSON and `sql` rows, are std's. A frame in std is held to std's
tests: under both backends, under the simulated scheduler where it
matters, and against a reference (Python's csv module and pyarrow,
skipped under `-short` like the OpenSSL comparisons).

`frame` is a short name for the package, as `regex` is: `frame.Frame`,
`frame.col("price")`. "Dataframe" is what people search for, so the
overview says it in its first line.

## The idea

A `Frame` is an ordered list of named columns of one length. A
`Column` is a type tag and a buffer: values, and a validity bitmap
when some are null. A `Frame` is a value that is not changed in place;
every operation returns a new one, and columns that an operation does
not touch are shared by count, not copied (§2.3).

```
import "encoding/csv"
import "frame"
import "math/decimal"

struct Trade {
    pub account: string
    pub symbol: string
    pub qty: i64
    pub price: decimal.Decimal
}

let trades = frame.read_csv(os.open("trades.csv")?, frame.schema[Trade]())?
let big = trades
    .with_column("notional", frame.col("qty") * frame.col("price"))?
    .filter(frame.col("notional").gt(frame.lit_dec("10000.00")?))?
let by_account = big
    .group_by(["account"])
    .agg([frame.col("notional").sum().alias("total"), frame.col("symbol").n_unique()])?
    .sort(["total"], descending: true)?
println(f"{by_account.head(10)}")
```

## Column types

| Type tag | Buffer | From and to a field of type |
| --- | --- | --- |
| `I64` | `List[i64]` | `int`, `i64`, and `i32`, `i16`, `i8`, widened |
| `F64` | `List[float]` | `float`, `f64`, and `f32`, widened |
| `Bool` | a bitmap | `bool` |
| `Str` | one byte buffer and `List[u32]` offsets | `string` |
| `Dec(scale)` | `List[i128]` coefficients, one scale for the column | `decimal.Decimal` |
| `Time` | `List[i64]`, nanoseconds since 1970 in UTC | `time.Date` |

Each also from an `Option` of the type, `None` a null.

- **No narrow integers in a column, for now.** A Parquet `INT32` is
  read into an `I64`. Eight bytes a value where four would do is the
  cost; a type tag for each width multiplies every kernel by four, and
  can come later without changing the API (an open question below).
- **A decimal column has one scale**, as SQL's `DECIMAL(38, s)` and
  Arrow's `decimal128(p, s)` have, so its values are a slice of
  integers that the kernels add and compare as integers. A column built
  from `Decimal`s of different scales takes the largest, which is
  exact: `1.5` becomes `1.50`, as `Decimal.add` does to the smaller
  scale. The printed form of a value in such a column is at the
  column's scale.
- **Strings are bytes and offsets**, Arrow's layout, so a column of a
  million strings is two allocations and not a million, a filter
  copies bytes in runs, and CSV and Parquet fill it without making a
  `string` per value. `u32` offsets limit a column to 4 GiB of text; a
  frame larger than that is split by rows (an open question).

## Typed edges

A program's own structs are the way in and out, through `fields[T]`
(docs/reflection.md), in the bounds `sql`'s `scan` uses:

```
let f = frame.from_rows[Trade](trades)?        // a []Trade, column by field
let back = f.rows[Trade]()?                    // List[Trade], checked first
let s = frame.schema[Trade]()                  // names and type tags
let c = f.column("qty")?                       // shares the buffer
let qty: []i64 = c.i64s()                      // the buffer, borrowed from c
```

- `from_rows` and `rows` are unrolled for each struct, as typed JSON is,
  and map a field to the column its `@tag("frame", "name")` or its own
  name names.
- `rows[T]` checks the whole schema before it builds the first row, and
  its error lists every mismatch, not the first: `column "price" is
  F64 where Trade.price is a Decimal; cast it with
  frame.col("price").cast_dec(2, decimal.Rounding.HalfEven)`.
- `i64s`, `f64s`, `coefficients` and `nanos` on a `Column` are the
  way to a kernel the library does not have: a borrowed slice of the
  column's buffer (§2.9, returned borrows), for `I64`, `F64`, `Dec`
  (as `[]i128`) and `Time`, with `is_null` beside it. A loop over it
  is a loop over a slice, with the bounds proof and `Simd` loads of
  docs/simd.md. One generic `values[T]` cannot be written: a bound
  cannot list concrete types outside `fields[...]`, and a `Result`
  cannot hold a slice, so the column is taken first, by name, and
  its buffer borrowed from it.

A frame typed by its row, `Frame[Trade]`, is not offered: see
"Alternatives not taken".

## Expressions

An `Expr` is a value: a tree of column references, literals and
operations, built by the program and evaluated by the frame. The
arithmetic operators are its operator methods (SPEC §11.9), since they
have the shape `fn (a: Expr) add(b: Expr) -> Expr`:

```
frame.col("qty") * frame.col("price") - frame.col("fee")
```

The comparisons cannot be operators: `<` is `compare`, which returns
an `int` for one ordering of two values, not an `Expr`. They are
methods, as a `Simd`'s are (docs/simd.md): `e.eq(x)`, `ne`, `lt`, `le`,
`gt`, `ge`, and `and`, `either`, `not` on the masks they give (`or`
is a keyword). `==` on two
`Expr`s keeps its meaning, whether the trees are the same. Literals
are `frame.lit_i64(10)`, `frame.lit_f64(1.5)`, `frame.lit_str("EUR")`,
`frame.lit_bool(true)` and `frame.lit_dec("10000.00")?`: one `lit`
for every type would need a bound that lists concrete types, which a
plain type parameter cannot have.

Others: `is_null`, `fill_null(x)`, `cast_i64`, `cast_f64`,
`cast_dec(scale, rounding)`, `cast_str`, `abs`, `round_dec(scale,
rounding)`, `when(mask).then(a).otherwise(b)`, `alias(name)`, and the
aggregates below, which are expressions too.

An expression is evaluated eagerly, one column at a time: `filter`,
`with_column` and `select` take one, check it against the frame's
schema before computing anything (every name exists, every operand
type fits), and then run a kernel per node over whole buffers. The
interpretation is per column, so its cost is per call and not per row.

Typing is Polars's, with what deox already says about numbers:

- An operation takes operands of one type, as everywhere (§3.1). `I64
  + F64` is an error that says to `cast_f64` one side; there are no
  implicit conversions in a frame either. `I64` and `Dec` are the one
  exception: an integer is a decimal of scale 0, exactly, so `qty *
  price` above is a `Dec`, as `Decimal.mul` would make it.
- **Integer overflow is an error**, `Overflow`, naming the column and
  the first row. It is not a wrap and not a panic: a frame's numbers
  come from outside the program, so the result of a kernel is a
  `Result`, as `Decimal.add` is.
- **Decimals round only when told to.** `+ - *` are exact, scales as
  on paper; a result past 38 digits is `Overflow`. `/` is refused on
  `Dec` with the edit that fixes it: `e.div_dec(other, scale,
  rounding)`. `mean` of a `Dec` column is `mean_dec(scale, rounding)`.
- **Floats** are IEEE as §4.3 makes them, with no contraction. A float
  sum's order is part of its result, so it is fixed: lanes of four,
  summed as `Simd[f64, 4]`, then the four reduced as a tree, then the
  tail in order. Every target and both backends give the same bits;
  a test holds them to it.
- **Nulls** propagate through arithmetic and comparisons: a null in
  either operand is a null. `filter` keeps a row whose mask is true,
  not one whose mask is null, as SQL's `WHERE`.

## Operations

- `select(exprs)`, `with_column(name, expr)`, `without(names)`,
  `rename(from, to)`: projections. A column that is only referenced is
  shared. `drop` is the destructor's name, hence `without`, and
  `select` is a keyword: `pick(names)` takes columns by name, and
  `project(exprs)` takes expressions.
- `filter(mask)`: the rows where the mask is true. Each column is
  copied once, in runs.
- `head(n)`, `slice(start, n)`: views that share the buffers.
- `sort(keys, descending:, nulls_last:)`: stable, by one or more
  columns. Floats sort in IEEE 754's total order, `NaN` after `+inf`;
  nulls last unless told otherwise.
- `group_by(keys).agg(exprs)`: a hash group-by on the key columns. The
  aggregates are `count`, `sum`, `min`, `max`, `mean` (and `mean_dec`),
  `variance(ddof)` and `std_dev(ddof)` (ddof 1 by default, as in
  Polars), `median`, `quantile(q)` (NumPy's linear method), `first`,
  `last` and `n_unique`. The four statistics are std/stats's,
  over the values as f64. Nulls are skipped, as SQL's are; the
  sum of nothing is null. **The groups come out in the order of their
  first row**, whatever the hash: a `Map` is walked in a different
  order on each run (§8.2), and a report that changes order between two
  runs on the same file is a bug.
- `join(other, on:, how:)`: a hash join on key columns of the same
  types; `how` is `Inner`, `Left`, `Semi` or `Anti`. The table built is
  `other`'s; the rows come out in this frame's order, and for each in
  `other`'s. A name in both that is not a key gets `_right`, as in
  Polars. A key of `I64` against one of `F64` is an error with the
  cast that fixes it.
- `concat(frames)`: rows of frames of the same schema.
- `format()`: the table as text, which `println(f"{f}")` reaches: a
  header, the first and last rows, and the shape, aligned as Polars
  prints.

Every operation returns a `Result[Frame, frame.Error]`. An error is a
kind and a message that, like a checker error (SPEC §1, goal 5), says
the edit that fixes it: `no column "amout"; the columns are account,
amount, symbol`.

## Kernels

A kernel is a function from typed buffers to a typed buffer, written
in deox over slices: `add_i64(a: []i64, b: []i64, out: mut
List[i64]) -> Result[(), Error]`. The ones that carry the work, the
arithmetic and comparisons on `I64`, `F64` and `Dec`, the sums and
the filter's gather, are written with `Simd` loads (docs/simd.md,
step 3) over a loop the bounds pass proves, with the tail in scalar
code. Integer overflow is checked lane by lane as `Simd`'s trapping
forms do, but reported as an error: the kernel tests a whole vector
for overflow with one branch, and only then finds the row.

A null bitmap is combined with `&` a word at a time, and a column
whose bitmap is all ones carries none, so the common case of no nulls
costs nothing.

The hash group-by and join hash the key columns into one `u64` per
row, with std's keyed hash (§8.2), and then compare the keys for
equality only within a bucket.

## CSV

`encoding/csv` reads and writes records, as Go's package does: RFC
4180, a configurable delimiter, comments, `"` doubled inside a quoted
field, and line ends of `\n` or `\r\n`. An error names its line and
column. Its typed face is `decode[T]` and `encode[T]`, a header row
mapped to fields by `@tag("csv", "name")` or the field's name.

`frame.read_csv(r, schema)` reads into columns directly, without
records, and `frame.read_csv_infer(r, rows: 1000)` guesses the schema
from the first rows: an integer is `I64`, a number with a point and no
exponent is a `Dec` of the largest scale seen, one with an exponent,
`inf` or `nan` is `F64`, `true` and `false` are `Bool`, an empty field
is a null, and anything else is a `Str`. A decimal point is a `Dec`
and not an `F64` on purpose: `19.99` in a money file is not a float,
and the reader that guesses wrongly here is the one this persona
leaves. `write_csv` writes a frame.

## Parquet

`encoding/parquet` reads and writes the files that Spark, pyarrow,
DuckDB and Polars write:

- **Schemas:** flat only, every column of repetition `REQUIRED` or
  `OPTIONAL`. A `REPEATED` field or a group is refused, naming the
  column, until a frame has a list type.
- **Types:** `BOOLEAN`, `INT32`, `INT64`, `FLOAT`, `DOUBLE`,
  `BYTE_ARRAY` and `FIXED_LEN_BYTE_ARRAY`; the logical types `STRING`,
  `DECIMAL` (on `INT32`, `INT64` and fixed bytes), `DATE` and
  `TIMESTAMP`. `INT96` timestamps, old Spark's, are read.
- **Encodings:** `PLAIN`, `RLE_DICTIONARY` and `PLAIN_DICTIONARY`, RLE
  and bit-packing for levels, data pages v1 and v2.
- **Codecs:** none, `SNAPPY`, `GZIP`, `ZSTD` and `LZ4_RAW`.
- **Reading** is from an `io.ReaderAt`: the footer first, then only
  the column chunks asked for, `parquet.read(r, columns: ["a", "b"])`.
- **The footer** is Thrift's compact protocol, decoded by a reader
  private to the package and bounded, as `regex` is, so no file can
  make it recurse or allocate past its size.
- **Writing:** `PLAIN`, a dictionary for strings, `SNAPPY` or `ZSTD`,
  a row group per million rows.

## Errors

Checker errors are few, since a frame's schema is known at run time.
Those that are the checker's, each with a test:

- A field type `from_rows`, `rows` or `schema` cannot hold: the bound's
  message, as `sql.scan`'s, naming the field and the types it may be.
- A slice from `i64s` and the rest kept past the column it was
  borrowed from (SPEC §2.9).
The rest are `frame.Error` values, since the type of a column is not
known to the checker: `/` on a `Dec` is one, found when the expression
meets the schema and before any row is computed. Their messages are
listed in each step's tests.

## Cost

- **Memory**: a column of `n` values is `8n` bytes (16 for `Dec`), and
  `n/8` more for nulls when there are any. A string column is its
  bytes and `4n`.
- **Time**: a kernel over `I64` or `F64` runs within a factor of 1.5 of
  the loop written by hand over a slice; a benchmark in `bench/` holds
  it there. A group-by and a join are a hash per row.
- **Code**: each kernel is instantiated once per column type, not per
  program struct; `from_rows` and `rows` are unrolled per struct.

## Alternatives not taken

- **A frame typed by its row, `Frame[T]`**, where `T` is a struct and
  each column a field. It reads well for the input, and stops at the
  first `group_by`: the output of an aggregation is a struct the
  program has not declared, and reflection reads types, it does not
  make them (docs/reflection.md). The program would have to declare a
  struct for every intermediate result. The typed edges give the
  checking where the program already has a struct.
- **A row index, as pandas has.** Alignment on an index is the source of
  most of pandas's surprises and copies. Polars dropped it.
- **Row-wise closures**, `f.filter(|r| r.qty > 0)`. A closure over a
  row makes a row a value per row, which is the cost the columnar
  layout exists to avoid, and a closure cannot be checked against a
  schema before it runs. A column's `i64s()` and a loop is the escape
  hatch.
- **A lazy API with a planner**, now. Polars's lazy frames push
  filters below joins and read only the columns used. Eager evaluation
  is where Polars started and is simpler to make exact; an `Expr` tree
  is already a plan, so a lazy layer can come later on the same values
  (an open question).
- **SQL in a string.** A second language, checked by nobody until it
  runs. `database/sqlite` is there for that.

## How it would be built

Each step stands alone, with its own test:

1. **`encoding/csv`.** `Reader` over an `io.Reader` and `Writer` over
   an `io.Writer`, records as `List[string]`, the options above, errors
   with line and column; `decode[T]` and `encode[T]` through
   `fields[T]` and `@tag("csv", ...)`, for the field types of
   `sql.scan`. Touches `std/encoding/csv` only, and SPEC §8.2. Test:
   the cases of RFC 4180 and of Go's reader test table (bare quotes,
   quotes in unquoted fields, `\r\n`, trailing comma, empty lines,
   comments, a wrong field count), each error's line and column, a
   round trip of every record a fuzz test makes, and the typed decoder
   against a struct of every field type.

   *Done.* `std/encoding/csv` is written in deox. `Reader[R]` has
   its options as pub fields (`delimiter`, `comment`, `fields`,
   `trim_leading_space`, `lazy_quotes`), reads a chunk of 64 KiB at a
   time, pushes each run of plain bytes at once, and skips a byte
   order mark. It differs from Go's reader in one way: the bytes of a
   quoted field are kept as they are, a `\r\n` inside one included, as
   Python's reader keeps them, so that every record the writer writes
   reads back as itself. Errors are an enum, `BareQuote`, `Quote`,
   `Unterminated` (at the quote that opens the field), `FieldCount`,
   `Options`, `Missing`, `Field` and `Io`, each with a message that
   says the fix. `Writer[W]` quotes a field that holds the delimiter,
   a quote or a line end, that begins with a space or a tab, or that
   is `\.`, and writes a record of one empty field as `""`, since an
   empty line is skipped. `parse` and `format` work on text. The typed
   face is `decode`, `decode_all` and `header` on a reader, and
   `write_header` and `encode` on a writer, through `fields[T]` with
   the field types of `sql.scan` and `Option`s of `Decimal` and `Date`
   besides; the free `decode[T]` and `encode[T]` work on text. Tested
   by csv_test.dx, where every case of Go's reader and writer tables
   runs on the whole text and on a reader that hands out one byte a
   call, so that every chunk boundary falls inside it; by
   typed_test.dx, a struct of every field type decoded, encoded and
   decoded again, and each typed error; and by two fuzz targets,
   `parse_never_panics` and `format_round_trips`. Under both backends.
2. **`frame`: columns and frames.** The column types, `Frame`,
   `from_rows`, `rows`, `schema`, `values`, `select` of names, `head`,
   `slice`, `rename`, `drop`, `concat` and `format`. Test: a round trip
   of a struct of every field type with and without nulls; `rows`
   refusing a schema with every mismatch listed; `values` borrowed
   while the frame is alive and refused past it, in the checker's
   tests; `format` against Polars's layout.

   *Done.* `std/frame` is written in deox. A `Column` is a name, a
   `Type`, and a view, start and length, of a `ref` to its buffers: one
   list of values by the type (`i64` for `I64` and `Time`, `float`, a
   bitmap for `Bool`, one string and `u32` offsets for `Str`, `i128`
   coefficients for `Dec`), and a validity bitmap that is empty when
   no value is null. `pick` (the `select` of names), `without` (the
   `drop`), `rename`, `head` and `slice` share the buffers by count;
   `concat` copies them into new ones, and asks for the same names
   and types, a `Dec`'s scale included, in the same order. `from_rows`
   and `rows` take the field types of the table above, the narrow
   integers checked on the way back (`Overflow`), and a field tagged
   `"-"`, which must be an `Option`, left out. `rows` lists every
   field that does not fit, each with the declaration that does:
   `column "price" is decimal[38,3] where field price is float; declare
   the field decimal.Decimal`; the struct's name is not in the message,
   since reflection has no `T.name` yet. `schema[T]` gives a `Decimal`
   field `Dec` of scale 0, the scale being its values'. The values are
   lent by `i64s`, `f64s`, `coefficients` and `nanos` on a column, a
   null's slot holding zero, and `bool_at` and `str_at` read one value.
   Lending a slice of a shared buffer needed one change to the checker:
   a returned borrow may be reached through `ref` handles the source
   parameter holds, not through a `shared` handle (SPEC §2.9). `format` is
   Polars's: the shape, the box with names, `---` and types over the
   rows, the five first and five last of more than ten rows with a
   `…` row between, `null`, a float always with a point (`1.0e300`),
   a decimal at the column's scale, and an instant as
   `2026-11-28 12:34:56 UTC`; it does not cut wide frames or long
   strings as Polars does. Tested by frame_test.dx, a struct of every
   field type and one of every `Option` through `from_rows` and
   `rows`, each error's message, views and `concat` with nulls, and
   `format` against the layout, under both backends; and by the
   checker's testdata/err/refborrow.dx and framevalues.dx, a column's
   slice used while the column lives and refused past it.
3. **Expressions, `filter` and `with_column`,** with the scalar
   kernels. Test: each operation on each type against a loop over
   `rows`, nulls in either operand, overflow and decimal scales, every
   error message.

   *Done.* An `Expr` is a `ref` to a private tree, so that building
   one shares its operands. `col`, `lit_i64`, `lit_f64`, `lit_str`,
   `lit_bool` and `lit_dec` make the leaves; `+ - * /` and unary `-`
   are its operator methods, and the rest are methods: `eq`, `ne`,
   `lt`, `le`, `gt`, `ge`, `and`, `either` (`or` is a keyword),
   `not`, `abs`, `is_null`, `fill_null`, `cast_i64`, `cast_f64`,
   `cast_dec`, `cast_str`, `round_dec`, `div_dec`, `alias`, and
   `when(m).then(a).otherwise(b)`. `format` prints an expression as
   it is written, which is how every error quotes it, `equals` compares
   the trees, and `output_name` is the first column named, the alias,
   or `literal`. `with_column`, `filter` and `project` (the `select`
   of expressions) check every expression against the schema before
   computing a row, `project` its names too, and then evaluate it a
   node at a time over whole columns, a literal broadcast to the
   frame's height. A wrong type is `Mistyped`, whose message names the
   types, quotes the expression and gives the edit (`cast the left
   side: col("a").cast_f64()`, or the `div_dec` call to write for `/`
   on decimals); a division by zero is `Divide` and an integer or a
   decimal past its range `Overflow`, each with the column and the
   row. `I64 / I64` cuts towards zero, as `/` does. A `Dec` product's
   scale is the sum of the two, refused past 38 when it is checked.
   The masks propagate nulls as the arithmetic does, `and` and `either`
   included, and a null mask is false in `filter` and in `when`. A
   cast of text to a number is refused: text is parsed when it is
   read, by step 7. `filter` gathers the rows kept, column by column,
   and shares the frame when it keeps them all. The kernels are scalar
   loops over the buffers, a `Decimal` per row for `Dec`; step 4 makes
   them `Simd`. Tested by expr_test.dx: each arithmetic operation,
   comparison and cast on each type against the same loop over the
   rows (floats bit for bit), decimal scales, nulls in either operand,
   `filter`, `with_column` and `project`, every overflow and division
   by zero, and every error message; under both backends.
4. **The kernels over `Simd`.** Test: the same results as step 3's,
   bit for bit for float sums, under both backends and the portable
   form; a benchmark against the loop by hand.

   *Done.* std/frame/kernels.dx. `+ - *` on `I64`, `+ - * /` on
   `F64`, and the comparisons on `I64`, `F64` and `Time` load four
   lanes at a time as `Simd[i64, 4]` and `Simd[f64, 4]`, with the tail
   one value at a time; a comparison's mask goes into the result's
   bitmap four bits at a time through `bits()`. Integer lanes use
   `checked_add` and its kin, and a chunk that overflows is done again
   a value at a time, so that a null's slot, whose zero can overflow
   (`0 - i64.min`), is skipped and the first row that does is the one
   reported. Validity is the two bitmaps `&`ed a word at a time, a
   view's words shifted into place, and a column with no nulls carries
   none; the slots of the nulls are zeroed after. `Dec` has no lanes,
   `i128` being wider than any, so its kernel is a loop over the
   coefficients scaled to the result's scale, with no `Decimal` per
   row. `I64 / I64` stays scalar, as no target divides integer lanes.
   `filter` gathers each column a type at a time. `sum_f64` adds in
   the order the Expressions section fixes, from `-0.0` so that a sum
   of negative zeros keeps its sign, and `sum_i64` falls back to 128
   bits when the lanes overflow and the sum does not; step 5's
   aggregates call them. Tested by kernels_test.dx: every kernel over
   203 rows with nulls, and over views that start off a word and off
   a lane, against the loop over the rows (floats bit for bit); a
   null that would overflow; a sum whose sequential and fixed orders
   differ, against the fixed order written by hand; under both
   backends. `deox test` builds std with the vector form, so the
   portable form is the one docs/simd.md's `TestSimdLowerings` holds
   to the same bits. The benchmarks there, `add_i64_frame` against
   `add_i64_by_hand` and `sum_f64_kernel` against `sum_f64_by_hand`,
   put the kernels at or below the loop by hand.
5. **`sort`, `group_by` and the aggregates.** Test: against a `Map`
   and a sort over `rows`; the order of groups the same under every
   `DEOX_HASH_SEED`; `mean_dec` rounding.

   *Done.* std/frame/group.dx. The aggregates are expressions,
   `count`, `sum`, `min`, `max`, `mean`, `mean_dec`, `first`, `last`
   and `n_unique` on any `Expr`, and `agg` takes each one alone or
   aliased, of any expression over the frame; outside `agg`, and
   inside another aggregate, one is `Mistyped` with where to write it.
   A group is found without comparing keys: each key column's values
   are numbered by a `Map` of the column's type, which hashes with
   std's keyed hash (an `F64` by its bits, `-0.0` as `0.0` and one
   NaN), a null numbered 0, and the numbers of the keys of a row by a
   `Map` of pairs, one key after another. The groups are then numbered
   by their first row, which is the order they come out in, the key
   columns first and the aggregates after. With no keys, the frame is
   one group. `count` counts the values that are not null, `sum` and
   `mean` skip the nulls and are null for none, an `I64` or `Dec` sum
   that does not fit is `Overflow` at the group's row, and the float
   sums are step 4's `sum_f64`. `mean` of a `Dec` is refused with the
   `mean_dec` call to write, which sums exactly and rounds once. `min`
   and `max` skip the nulls, and a NaN unless there is nothing else,
   and refuse a `Bool`; `first` and `last` are the group's first and
   last rows, null or not; `n_unique` counts a null and a NaN as one
   value each. `sort(keys, descending: false, nulls_last: true)` is
   the prelude's stable sort of the row numbers, then a gather; a
   float NaN comes after every number, `-0.0` and `0.0` tie, `false`
   before `true`, text bytewise, and the nulls go where `nulls_last`
   says whichever the direction. Tested by group_test.dx: every
   aggregate over 120 trades against the same sums in a `Map` and the
   group order against the first rows, two keys with null and NaN
   keys, `mean_dec` half even and half up on a tie, sums of nothing
   and an overflow, every error message, and `sort` on several keys,
   both directions and both null placements against the prelude's
   sort of the rows; under both backends, and the same under
   `DEOX_HASH_SEED` 1, 2 and 77.
6. **`join`.** Test: each `how` against nested loops over `rows`,
   duplicate keys on both sides, null keys (which match nothing, as in
   SQL), the `_right` suffix.

   *Done.* std/frame/join.dx. `join(other, on, how: How.Inner)` asks
   for key columns of one type on both sides, a `Dec` of one scale,
   and refuses another with the `with_column` cast that fixes it. The
   keys of both frames are numbered together, as `group_by` numbers
   them (`ids_of` now takes several columns of one type), a key that
   is null in any column numbered 0 and matching nothing; the table
   is `other`'s rows by number, in order, and this frame's rows are
   walked in order, so the rows come in this frame's order and, for
   each, in `other`'s. `Inner` and `Left` keep this frame's columns
   and then `other`'s that are not keys, a name that is taken getting
   `_right` (and `Duplicate` when that is taken too), with nulls for an
   unmatched row of `Left`; `Semi` and `Anti` keep this frame's rows
   that match and those that do not, once each. Tested by
   join_test.dx: each `how` against nested loops over the rows of two
   frames with keys repeated on both sides and null keys on both, a
   join on two keys, and every error; under both backends.
7. **CSV and frames:** `read_csv`, `read_csv_infer`, `write_csv`.
   Test: inference on each kind of column, a decimal column never read
   as `F64`, a file of a million rows read without a `string` per
   value (counted by the allocator's statistics).

   *Done.* std/frame/csv.dx, and `csv.Record` with
   `Reader.read_record`, which reads a record into one string and the
   offsets of its fields, `field(i)` borrowing each, where `read`
   makes a string per field; `read` and `read_record` share the code
   that finds a record and counts its fields. `read_csv(src, schema,
   delimiter: ',')` takes the header and then a record at a time into
   it, each field parsed or pushed into its column's buffers, so a
   `Str` column is filled without a string per value; the columns are
   the schema's, by name and in its order, others left out. An empty
   field is a null. A `Dec` of scale 0, as `schema[T]` gives, takes the
   largest scale of its values, the values read before a longer one
   gaining zeros; one of another scale refuses a value with more
   digits, with the `round_dec` to write. `read_csv_infer(src, rows:
   1000)` guesses from the first rows as the CSV section says, a
   column of empty fields `Str` and a bool mixed with anything `Str`,
   and refuses a later row that does not fit with the rows it saw and
   the edit. `to_csv` and `write_csv(dst)` write a header and a record
   a row, a float in the shortest of 15, 16 and 17 digits that reads
   back as itself, an instant as `csv.encode` writes a Date, a null as
   an empty field; `write_csv` a thousand rows at a time. A field that
   does not fit is `Unreadable`, with its line and column. Tested by
   frame's csv_test.dx: a struct with commas, quotes, line ends,
   nulls, floats to the last bit and instants through `to_csv`,
   `write_csv` and `read_csv` and back, inference on each kind, money
   read as a `Dec` and never an `F64`, the rows inference did not see,
   every error, a delimiter, and 100 000 rows; and by csv_test.dx,
   whose every case also runs through `read_record`, whole and a byte
   at a time. std has no count of the allocations a program makes, so
   "without a string per value" is held by `read_record`'s
   construction, not by a test that counts them.
8. **`compress/snappy`.** Test: the format's own test vectors, a
   round trip under fuzzing, and against Python's `snappy` where
   present.

   *Done.* std/compress/snappy: `encode`, `decode`, `decode_max`,
   `decoded_len` and `max_encoded_len`, over the block format, which
   is what Parquet stores; the framing format of .sz files is left out,
   since nothing reads it yet. The decoder reads the stated length
   first and refuses one past its cap, 1 GiB by default, before it
   allocates, and every element after it: literals of every length
   form, copies with 1-, 2- and 4-byte offsets, overlapping ones as
   repeats, and an error that names its byte for a copy at offset zero
   or before the start, more or less data than stated, and an input
   that ends inside an element. The encoder is the reference's method:
   blocks of 64 KiB, a table of 16 384 hashes of four bytes, the steps
   growing while nothing matches, matches cut into copies of at most
   64 bytes. Tested by snappy_test.dx: blocks written by hand from the
   format's description, each element and length form, a 1-byte
   offset with its high bits in the tag, every error, round trips of
   runs, noise, words across blocks and short repeats within
   `max_encoded_len`, and two fuzz targets, `decode_never_panics` and
   `encode_round_trips`, under both backends. Python's `snappy` is not
   on the machines the tests run on, so there is no comparison with
   it; step 9's files written by pyarrow are the check against another
   encoder.
9. **`encoding/parquet`, reading,** and `frame.read_parquet`. Test:
   files written by pyarrow for every type, encoding and codec above,
   kept in testdata with the script that made them; a nested schema
   refused by name; a fuzzed footer that ends in an error, never a
   panic.

   *Done.* std/encoding/parquet reads a file from an `io.ReaderAt`
   and its size: `open` reads the footer, checks every row group and
   column chunk against the file, and lists the columns with their
   `Kind`, a nested one marked and refused by name when it is read;
   `read_column` reads that column's chunks only, every row group of
   it, as a `Chunk`: a slot for each row, the validity, and `Values`
   of bools, `i64`s (INT96, dates and timestamps as stored, decimals
   on integers as coefficients), `f64`s, bytes and their offsets, or
   `i128` coefficients of decimals on bytes. The footer and the page
   headers are read by a Thrift compact reader of its own that builds
   a tree, nests at most 32 deep and allows no list longer than the
   bytes left. A logical type that its physical type cannot hold is
   refused, as is a chunk whose value count is not its row group's
   rows; pages decompress to exactly the size they state, at most
   1 GiB, under no codec, SNAPPY (step 8), GZIP, ZSTD, LZ4_RAW and the
   old LZ4 in Hadoop's frames or bare. Values are PLAIN, from a
   dictionary, or booleans in RLE as data pages v2 write them; the
   DELTA encodings and BYTE_STREAM_SPLIT are refused by name.
   `frame.read_parquet(src, size)` and `read_parquet_columns(src,
   size, columns)` map the kinds to the column types: integers to
   `I64`, floats to `F64`, strings and bytes to `Str`, a decimal of up
   to 38 digits to `Dec` at its scale, dates, timestamps and INT96 to
   `Time`, a timestamp not adjusted to UTC read as if it were.
   scripts/parquet_files.py writes the test files with pyarrow: one
   table of every type, nulls in each optional column, under each of
   the five codecs and both page versions with a dictionary, and
   plain under both versions, several pages and two row groups each,
   with values.txt, what each holds; INT96 instants; a nested column;
   and for frame, a small table of each type. Tested by
   parquet_test.dx: every value of every column of the twelve files
   against values.txt, floats to the bit; each column's kind; INT96;
   the nested column refused and its neighbour read; broken files,
   every byte of a footer changed in turn, bytes of the pages changed,
   files cut short, all errors and never a panic; and two fuzz targets,
   `footer_never_panics` and `file_never_panics`; and by frame's
   parquet_test.dx, the small table read back into a struct, two
   columns by name, and the errors; under both backends.
10. **Parquet writing** and `frame.write_parquet`. Test: a round trip,
    and pyarrow reading what was written, skipped under `-short`.

    *Done.* std/encoding/parquet's writer.dx: `column(name, kind,
    optional)` and `chunk(column, values, valid)` make what `encode`
    and `write` take, the same `Chunk` that `read_column` returns, so
    a file read can be written again. Each column of each row group,
    a million rows to a group by default, is one data page v1: the
    definition levels bit-packed, then the values PLAIN, but for
    BYTE_ARRAY, whose distinct values go into a dictionary page in
    order of first use and whose rows are bit-packed indices. The
    codec is `Plain`, `Snappy` (step 8) or `Zstd` at level 3. The
    footer is written by a Thrift compact writer of its own, with the
    logical and converted types of STRING, DECIMAL, DATE, TIMESTAMP and
    unsigned INTEGER; a decimal on bytes takes its column's width, 16
    for a new column. INT96 is refused, and so are columns of other
    lengths, nulls in a required column, values of another
    representation than the kind's and a value its physical type does
    not hold. `frame.to_parquet(codec: Snappy)` and `write_parquet(dst,
    codec)` write every column OPTIONAL: `I64` as INT64, `F64` as
    DOUBLE, `Bool` as BOOLEAN, `Str` as a STRING, `Dec` as
    DECIMAL(38, scale) in 16 bytes, `Time` as a TIMESTAMP of
    nanoseconds in UTC. Tested by writer_test.dx: every column of the
    twelve files pyarrow wrote, written again under each codec, with
    row groups of 7 rows and of a million, and read back value for
    value; every kind with nulls, a timestamp not in UTC, an empty file,
    and every error; by frame's parquet_test.dx, a frame of every type
    through `to_parquet` and `read_parquet` under each codec, and
    pyarrow's file written again; and by internal/cgen's
    `TestParquetPyarrow`, which has pyarrow read 2 500 rows of every
    frame type, with nulls, under each codec, as the program wrote them,
    skipped under `-short`; CI's interop job installs pyarrow for it
    (scripts/ci-requirements.txt).

## Open questions

- **Narrow column types.** `I32`, `F32`, `U8` and the rest halve memory
  and double SIMD width, and multiply the kernels. Whether they earn
  that before someone asks is unclear; nothing in the API above stops
  them later.
- **Categorical strings.** A dictionary-encoded `Str`, as Parquet
  stores it and Polars's `Categorical`, makes a group-by on a symbol a
  group-by on integers. It could be how a `Str` column is held when
  read from a dictionary page, invisibly.
- **Lazy frames.** Whether the planner is worth its size once the eager
  API is used, and whether `read_parquet` should take a filter to skip
  row groups by their statistics before that.
- **Larger than 4 GiB of text in a column**: `u64` offsets, Arrow's
  `LargeUtf8`, or chunked columns, as Polars holds a column as a list of
  Arrow arrays. Chunks also make `concat` free, at the cost of every
  kernel looping over them.
- **Parallel kernels.** A group-by over a hundred million rows wants
  cores. Task scopes (docs/scopes.md) with borrowed slices are what it
  needs, and they are not in yet.
- **Expression literals** for exact decimals depend on
  docs/literals.md; until then `lit_dec` parses a string, and its
  error is the program's to handle.
