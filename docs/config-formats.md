# YAML and TOML: a design sketch

Status: built. All four steps of "How it would be
built" are done, and the *Done* paragraphs of steps 2 to 4 say what
was built and how it is tested. It says what `std/encoding/toml` and `std/encoding/yaml` read
and write, which part of YAML that is and why, where an error points,
and how `@tag("toml", ...)` and `@tag("yaml", ...)` name a struct's
fields, before either is written.

Issue: [#458](https://github.com/poolpOrg/deox/issues/458).

## Why

The site's sysadmin section says it plainly: "Or you need YAML or
TOML: there is no package for them yet." The files a sysadmin or a
DevOps engineer lives in are YAML (Kubernetes manifests, Ansible
playbooks, GitHub Actions, docker-compose, Prometheus rules) and TOML
(Cargo.toml, pyproject.toml, Hugo, Netlify, the configuration of a
tool that wants one). A script that reads a manifest, checks a policy
or bumps a version needs to read them, and often to write them back.

`std/encoding/json` already shows the shape. It has a Value for text
of any shape, typed decoding into a struct through `@tag("json", ...)`
by code the compiler unrolls (docs/reflection.md), a parser that never
panics on any input, and an encoder whose output is stable. The two
new packages take that shape, with what each format adds.

## How other languages do it

- **Go**: `gopkg.in/yaml.v3` and `github.com/BurntSushi/toml` (or
  `pelletier/go-toml`), both by struct tags (`yaml:"name"`,
  `toml:"name"`) and reflection when the program runs. yaml.v3 also
  keeps a Node tree with comments, for tools that edit a file in place.
- **Rust**: `serde` with `serde_yaml` and `toml`. The field names come
  from `#[serde(rename = "...")]`, the code from a derive macro.
  `toml_edit` keeps the layout and comments of a document it edits.
- **Python**: `tomllib` reads TOML (3.11, in the standard library) and
  does not write it. PyYAML reads YAML 1.1 into dicts and lists, and
  its `load` with the default loader ran arbitrary constructors until
  `safe_load` became the advice.
- **The specifications**: TOML 1.0 is short, and is meant to be
  implemented whole. YAML 1.2 is long. What trips people up lives in
  the parts a configuration file does not need: tags that build
  objects, YAML 1.1's `yes` and `no` and `on` as booleans (the
  "Norway problem", where the country code `NO` is read as false),
  `0755` as octal, complex keys, and anchors that grow a document
  exponentially.

The lesson taken: typed decoding by tags, as everyone does it, with
the code written by the compiler and not by reflection when the
program runs. All of TOML. The part of YAML that configuration files
use, read by the 1.2 core schema only, so that what a scalar means
does not depend on a library's choice.

## The idea

```
import "encoding/toml"
import "encoding/yaml"

struct Server {
    host: string
    port: int
    @tag("toml", "max-conns")
    @tag("yaml", "maxConns")
    max_conns: Option[int]
}

struct Config {
    title: string
    servers: List[Server]
}

let cfg = toml.decode[Config](os.read_file("app.toml")?)?
let out = yaml.encode(cfg)

let doc = yaml.parse(text)?               // a yaml.Value, any shape
let image = doc.get("spec")?.get("image")?.as_string()
```

Each package has the same five pieces as `encoding/json`:

- `parse(text) -> Result[Value, Error]`: any document, as a Value.
- `Value.encode() -> string`: a Value as text that parses back to it.
- `decode[T](text) -> Result[T, Error]` and `from_value[T](v)`: a
  struct, field by field.
- `encode(v) -> string` and `encode_to(v, out)`: a struct as text.
- `Encode` and `Decode` interfaces, for a nested type that reads and
  writes itself in one line each, as `encode_json` and `decode_json`
  do.

## TOML

All of TOML 1.0.0. Comments, bare and quoted and dotted keys, the
four string forms, integers in decimal, hex, octal and binary with
underscores, floats with `inf` and `nan`, booleans, the four date and
time types, arrays, inline tables, `[table]` and `[[array of
tables]]`. The rules the spec states are errors, and toml-test's
invalid cases test them: a key defined twice, a table defined twice,
a dotted key that extends an inline table, an integer outside i64, a
date that does not exist, a control character in a string, text that
is not UTF-8.

```
/// One TOML value.
pub enum Value {
    String(string)
    Integer(i64)
    Float(f64)
    Bool(bool)
    Datetime(Datetime)
    Array(List[Value])
    Table(Table)
}
```

**Tables keep the document's order.** A `Table` is its keys in the
order the document gives them, with a Map from key to position for
lookups. json sorts an object's keys when it encodes, because a JSON
object has no order and stable output matters more. A configuration
file has an order its author chose, and a tool that reads one, changes
a version and writes it back should not reorder it. Comments are still
lost on the way through (see Open questions).

**Dates and times.** TOML has four kinds, and std/time has two types:
`time.Date`, an instant shown at an offset, and `time.Day`, a date with
no time. So:

```
pub struct Datetime {
    pub kind: Kind              // Offset, Local, LocalDate, LocalTime
    pub date: time.Date         // offset is 0 unless kind is Offset
}
```

A typed field of type `time.Date` takes an offset date-time, and one
of type `time.Day` takes a local date. Any of the four goes into a
field of type `toml.Datetime`. Fractional seconds beyond nanoseconds
are truncated, as the spec allows. A Datetime encodes as the kind it
is, so `1979-05-27` stays a date and does not become midnight UTC.

**Numbers.** An integer is an i64. One outside it is an error, which
the spec requires. A typed field of type int or i64 takes an Integer,
and one of type f64 takes a Float or an Integer (an Integer that an
f64 holds exactly). A Float does not go into an int field.

**Encoding** writes a struct as a TOML document. Scalars and arrays of
scalars come first, as `key = value` lines, because keys after a
header belong to that header's table. Then each nested struct as a
`[table]`, and each List of structs as `[[array of tables]]`, at any
depth with dotted headers. An Option that is None is left out: TOML
has no null. Strings are written basic, with escapes, unless a literal
string needs none; keys are bare when they can be. The output parses
back to the same Value, which a test checks for every valid toml-test
case.

## YAML

YAML 1.2, the part configuration files are written in, read by the
core schema:

- **Block collections:** mappings (`key: value`) and sequences
  (`- item`), nested by indentation, including a sequence written at
  the indentation of the key that holds it.
- **Flow collections:** `[a, b]` and `{a: 1, b: 2}`, nested.
- **Scalars:** plain, single-quoted and double-quoted with their
  escapes, multi-line plain and quoted scalars folded as the spec
  folds them, and block scalars: literal `|` and folded `>`, with the
  chomping indicators `-` and `+` and an explicit indentation
  indicator.
- **Comments,** anywhere the spec allows them.
- **Documents:** `---` and `...`. `parse` takes a text with one
  document and refuses more, and `parse_all` returns each of a
  stream's documents, as `kubectl apply -f` reads a file of many.
- **Anchors and aliases,** as plain aliases only: `&name` on a node and
  `*name` for a copy of it. The `<<` merge key is a YAML 1.1 type and
  is not supported, so `<<` is an ordinary key.

What a plain scalar means is the core schema's, and only the core
schema's: `null`, `Null`, `NULL`, `~` and nothing are null; `true` and
`false` in those three spellings are booleans; integers are decimal,
`0o` octal and `0x` hex; floats include `.inf`, `-.inf` and `.nan`.
`0755` is the decimal integer 755, not an octal. Everything else is a
string: `yes`, `no`, `on`, `off`, `NO`, `1_000`, `2026-11-29` (there
is no timestamp type) and `12:30` (there is no sexagesimal). That
reading is YAML 1.2's own, and it is what makes a country code safe
to write bare. A version number is not: `1.10` is the float 1.1 by
any schema, and is quoted to stay a string.

Left out, each refused with an error that names it and its line:

- **Tags.** `!!str`, `!!int`, `!!float`, `!!bool`, `!!null`, `!!seq`
  and `!!map`, the core schema's own, are taken and do what they say
  (`!!str 0755` is a string). Any other tag, `!Ref`, `!!binary`,
  `!!set`, a `%TAG` handle, is an error. A program that needs
  CloudFormation's `!Ref` reads it as a tag it does not know, which is
  the honest answer.
- **Complex keys.** A key is a scalar. `? ` explicit keys, and a
  sequence or a mapping used as a key, are errors.
- **Directives** other than `%YAML 1.2` (and `%YAML 1.1`, read the same
  way, with its 1.1-only meanings not applied).
- **Duplicate keys.** YAML 1.2 says a mapping's keys are unique. A key
  given twice is an error, not "the last one stands" as json's is,
  because in a hand-written configuration file a repeated key is a
  mistake to report.

```
/// One YAML value, by the core schema.
pub enum Value {
    Null
    Bool(bool)
    Int(i64)
    Float(f64)
    String(string)
    Seq(List[Value])
    Map(Mapping)
}
```

A `Mapping` keeps the document's order, as a TOML `Table` does. Its
keys are strings: a scalar key is kept as its text after its quoting
is undone, so `1:` and `"1":` are the same key. A key in a
configuration file names something, and a program looks it up by
name.

**Aliases cost.** Each alias is a copy, because a Value is a tree and
not a graph. A document of aliases of aliases grows exponentially (the
"billion laughs"), so the copies count against a limit: the Value a
document produces may hold at most as many nodes as the text has
bytes, plus a constant. Past that, parsing fails with an error that
says so. An alias to an anchor not yet defined, or to one that
encloses it, is an error.

**Encoding** writes block style: mappings as `key: value` in the
Mapping's order (in declaration order for a struct), sequences as
`- item`, with two spaces of indentation. A string is written plain
only when both the 1.2 core schema and a 1.1 reader would read it
back as the same string, and double-quoted otherwise. The output may
go to a 1.1 reader such as PyYAML, so the strings yes, on and NO are
quoted although 1.2 reads them as strings. So are the strings true,
0x10 and 1.10, the empty string, and one with a leading space or a
`: ` inside.
A string with newlines is a literal block scalar `|`. An Option that
is None is left out, as in TOML. The output parses back to the same
Value.

## Errors and where they point

Both packages report a position as a line and a column, counted from
1. The column counts characters (code points), not bytes, because the
reader is a person looking at the file in an editor. The byte offset
is there too, for a tool:

```
pub enum Error {
    /// What is wrong, and where it was noticed.
    Syntax(line: size, column: size, at: size, msg: string)
    /// Nesting deeper than limit, at the collection that opens there.
    TooDeep(line: size, column: size, at: size, limit: size)
    /// The text parses and is not of the type decode wants: the path of
    /// the member, "servers[1].port", and what is wrong with it.
    Mismatch(path: string, msg: string)
}
```

`message()` gives one line: `toml: line 9, column 1: the key name is
defined twice, first on line 3`, or `yaml: line 4, column 11:
servers[1].port wants an integer, not the string "80a"`. A decode error carries the member's
path and, when the Value came from text, the line it came from: each
node remembers the position where it starts. That is one size per
node, the cost of an error that leads to the line.

Both parsers keep the promises json's does. Whatever the input, the
result is a Value or an Error and never a panic. Nesting is refused
past a depth limit, because a Value is dropped and copied by
recursion. Time is linear in the text, with aliases bounded as above.
Each has a fuzz target from the first commit.

## Field names: `@tag("toml", ...)` and `@tag("yaml", ...)`

As with json:

- A field is the key its format's tag names, or the field's own name
  when it has none.
- A tag of `"-"` leaves the field out of both directions.
- Each format reads only its own tag. A struct read from TOML and
  written as YAML carries both, and `@tag("json", ...)` changes
  neither. Falling back from one format's tag to another's would make
  a field's name depend on which tags happen to be present.
- The types a field may have are json's list: int, i64, f64, bool,
  string, the format's Value, an Option or a List of one of them, or a
  type that encodes and decodes itself. TOML adds `toml.Datetime`,
  `time.Date` and `time.Day`.
- An Option field is None when its key is absent (and, in YAML, when
  it is null). Every other field's key must be there.
- Keys the struct has no field for are ignored, as json ignores them.
  A `strict` variant that refuses them is an open question.

The nested-type interfaces mirror json's one line each:

```
fn (s: Server) encode_toml(out: mut toml.Writer) { toml.encode_to(s, &out) }
fn Server.decode_toml(v: toml.Value) -> Result[Server, toml.Error] { return toml.from_value(v) }
```

TOML's encoder takes a `Writer` and not a string to push to, because a nested
table's text goes after its parent's scalars, under a header that
names its path, and the Writer knows that path.

## Testing

- **TOML: toml-test** (github.com/toml-lang/toml-test, MIT). Its
  `valid/` cases are a `.toml` and a `.json` of the expected value,
  each scalar tagged with its type. Its `invalid/` cases must be
  refused. The cases are vendored under
  `std/encoding/toml/testdata/toml-test` at a pinned commit, with the
  licence, so the tests run with no network. A test walks them,
  compares each valid case's Value with its JSON through
  `encoding/json`, checks that each invalid case is an Error, and
  re-encodes each valid case and parses it again. TOML 1.0 is
  supported whole, so every case is expected to pass. The test runs
  the cases on toml-test's own list for 1.0.0, which leaves out those
  of 1.1's additions.
- **YAML: yaml-test-suite** (github.com/yaml/yaml-test-suite, MIT).
  Each case has `in.yaml`, the expected events, `in.json` where the
  value has a JSON form, and an `error` mark. The vendored copy is
  pinned in the same way. A case is in the subset unless its tags or
  its text use what is left out (tags beyond the core schema, complex
  keys, `%TAG`, merge keys). The list of cases left out is a file in
  testdata, and each case on it names the rule that excludes it, so
  the subset's edge can be read and checked. A case in the subset must
  parse to its `in.json`, and an error case must be refused. A case
  left out must be refused, not misread: a parser that reads a tag it
  does not know as a plain string would be wrong silently.
- **Typed decoding:** a struct per format for a Cargo.toml, a
  pyproject.toml, a Kubernetes Deployment and a GitHub Actions
  workflow, decoded and encoded back.
- **Fuzzing:** `parse` never panics, and what `encode` writes parses
  back to the same Value.

## Alternatives not taken

- **Binding a C library** (libyaml, tomlc99 or toml++). That means a
  dependency to install on the machines scripts run on, an untyped C
  API to wrap, and C parsing text from anywhere. json is in deoxlang
  for the same reasons.
- **One Value for both formats.** They differ where it matters: TOML
  has dates and no null, YAML has null and no dates, and the two
  number types differ. A shared Value would carry the union and
  invite reading a YAML date as TOML would. Two Values of the same
  shape keep the code that uses them alike.
- **A std/peg grammar.** TOML could be one, and docs/parsers.md
  measured a PEG at 3.5 to 4.5 times json's hand-written parser.
  YAML's indentation is not context-free, so PEG suits it poorly.
  Hand-written parsers, as json's is, give the best errors, which
  matter most for a file a person edits.
- **All of YAML 1.2.** Tags that build types, complex keys and
  `%TAG` handles are a large part of the spec, are rarely in
  configuration files, and are where YAML's surprises come from. They
  can be added later without changing what the subset reads, since
  each is an error today.

## How it would be built

1. **The sketch:** this document.

   *Done.* This page, in #472. Where what was built differs from it,
   the *Done* paragraph of that step says so.

2. **`std/encoding/toml`:** parse, Value and its methods, encode,
   typed decode and encode, Datetime, the Writer, the vendored
   toml-test cases, a fuzz target.

   *Done.* `std/encoding/toml` has `parse`, `Value` with `get`, `at`,
   `len` and the `as_` methods, `Table` (`table()`, `insert`, `get`,
   `keys`, `line`), `Datetime` of the four kinds, `encode` for a Value
   or a Table, and `encode[T]`, `encode_to[T]`, `decode[T]` and
   `from_value[T]` with the `Encode` and `Decode` interfaces and the
   `Writer`. Where it differs from the sketch above:

   - A Value does not carry a position for every node. A Table keeps
     the line each of its keys is defined on (`Table.line`), and a
     decode error gives the line of the key it names. So `Mismatch` is
     `(path, line, msg)`, with the line 0 for a Value built by hand.
   - `Value.encode` keeps the order of every key, not only within
     the plain keys. A table's keys are written in order, and only
     the tables and arrays of tables that end it get headers. A table
     followed by a plain key is written inline, because a header would
     move it after that key. A parsed document always has that shape,
     so its tables keep their headers.
   - A field that the tag leaves out, other than an Option or a List,
     cannot be decoded, as with json.

   It is tested by the 679 cases toml-test 2.2.0 lists for TOML 1.0.0
   (205 valid, 474 invalid), vendored under
   `std/encoding/toml/testdata/toml-test` with its licence
   (`suite_test.dx`). Each valid case must parse to the value its
   `.json` gives, and parse back to it from what `encode` writes. Each
   invalid case must be refused. All 679 pass. `toml_test.dx` holds the
   specification's examples, each invalid rule with its message, error
   positions, the depth limit and the encoder's layout.
   `typed_test.dx` reads a Cargo.toml into structs, writes it back
   byte for byte, and checks each decode error's path and line. Two
   fuzz targets check that `parse` never panics and that what `encode`
   writes reads back to the same Value.
3. **`std/encoding/yaml`:** the subset above, parse and parse_all,
   Mapping, aliases with their limit, encode, typed decode and encode,
   the vendored yaml-test-suite cases with the list left out, a fuzz
   target.

   *Done.* `std/encoding/yaml` has `parse` and `parse_all`, `Value`
   with `get`, `at`, `len`, `is_null` and the `as_` methods, `Mapping`
   (`mapping()`, `insert`, `get`, `keys`, `line`), `encode` and
   `encode_all`, and `encode[T]`, `to_value[T]`, `decode[T]` and
   `from_value[T]` with the `Encode` and `Decode` interfaces. The
   scanner follows libyaml's and PyYAML's: tokens, with a simple key
   inserted when its colon is found. A recursive-descent parser builds
   the Value from the tokens, copying aliases within the budget. Where
   it differs from the sketch above:

   - `Mismatch` is `(path, line, msg)`, as in TOML. A Mapping keeps the
     line of each key, not a position per node.
   - An empty key (`: value`, or a null one such as `!!null : value`) is
     refused, as a key names something. The key `""`, quoted or
     `!!str`, is a key.
   - `%YAML` takes any 1.x version, read as 1.2, as the suite's case
     for 1.3 wants.
   - `Encode` is `fn to_yaml() -> Value`, not a function that writes
     text. A struct is encoded by building its Value and writing that,
     because YAML has no headers to place the way TOML's Writer does.
   - A `Value` field is Null when its key is absent, as an Option is
     None.
   - The alias budget is `len(text) + 1024` nodes for the whole stream.

   It is tested by the 402 cases of yaml-test-suite's data-2022-01-17
   release (`suite_test.dx`), vendored under
   `std/encoding/yaml/testdata/yaml-test-suite` with its MIT licence.
   Each case keeps its name (`===`), `in.yaml`, `in.json` and `error`
   mark. `testdata/excluded.txt` lists the 64 cases left out, each
   with its rule: a tag beyond the core schema, a directive other than
   `%YAML`, an explicit key, a key that is not a scalar, an empty key.
   The list was generated from each case's events and text. Of the 244
   cases in the subset, 243 have an `in.json`. Each must parse to the
   documents of its `in.json`, and parse back to them from what
   `encode_all` writes, and the one without must parse. All 94 error
   cases and all 64 cases left out must be refused. All 402 pass.
   `yaml_test.dx` holds a Kubernetes Deployment, the core schema's
   readings (`yes`, `on`, `NO` and `0755` among them), block and
   quoted scalars, anchors, the billion laughs refused, documents, each
   left-out feature with its message, error positions, the depth limit
   and the encoder's quoting. `typed_test.dx` reads a GitHub Actions
   workflow, its `on:` key included, into structs, writes one back, and
   checks each decode error's path and line. Two fuzz targets check
   that `parse_all` never panics and that what `encode` writes reads
   back to the same Value. The second found a string that starts with
   `...`, which the encoder wrote plain and a reader took for a
   document marker. That string is now quoted, and the input is kept
   in the fuzz corpus.
4. **On the site:** the sysadmin and DevOps sections of
   htdocs/personas.html say what is there, with a snippet, and the
   "not yet a fit" line loses its YAML and TOML.

   *Done.* The sysadmin and DevOps section of htdocs/personas.html has
   a claim for YAML and TOML. It shows two snippets from
   htdocs/snippets/sysadmin.dx, which htdocs/check.py holds to the
   page and type-checks: a TOML file read into a struct, and the kinds
   of a manifest's documents. Its "not yet a fit" line no longer names
   YAML or TOML. htdocs/for-you.html names both packages in its SRE and
   sysadmin lists. Writing the snippet showed that a struct in another
   package needs pub fields for decode to build it, as with json. Both
   packages' docs now say so.

## Open questions

- **Comments and layout.** Neither Value keeps comments, so a tool
  that edits a file and writes it back loses them. yaml.v3's Node and
  `toml_edit` keep them, in a tree of the text and not of the value.
  That is a third package's worth of work, wanted by the "bump a
  version" script. Is it step 5, or a separate issue?
- **Unknown keys.** json ignores them. For a configuration file, a
  misspelled key that is silently ignored is a known way for an
  option to never take effect. Should decode refuse them by default,
  with an option to ignore, or the other way round as json does?
- **YAML 1.1 files.** Many files in the wild were written for 1.1
  readers. A GitHub Actions workflow's `on: push` has the key `on` by
  1.2, which is what GitHub means, and the key true by PyYAML, a 1.1
  reader. Is a `parse_1_1` that applies 1.1's booleans and octals
  worth its cost, or do the 1.2 reading and a note in the docs
  suffice?
- **None in YAML.** Leaving a None field out keeps output short and
  matches TOML. Writing `key: null` keeps the key visible to a reader.
  Left out for now.
