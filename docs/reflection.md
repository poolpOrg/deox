# Compile-time reflection: a design sketch

Status: built, whose steps are all in (below, "How
it would be built"); what remains of constant evaluation is tracked by
docs/consteval.md. It is written to
find out how much of what macros are used for in other languages
deox can offer without macros, and without weakening anything in
SPEC §2.

Issue: [#8](https://github.com/poolpOrg/deox/issues/8).

Type arguments are written in brackets in deox, so the bound is
`fields[B]` and the loop `for f in fields[T]`, as `List[T]` and
`count[T]()` are.

## What is missing today

A program that wants to turn a struct into JSON, compare two values
field by field, print one for debugging or map a database row onto
one writes it out by hand, for every type. `std/encoding/json` had a
dynamic `Value` and nothing typed; `std/database/sql` handed back
columns one at a time (step 7 gave both a typed form). The compiler
derives equality and hashing for structs (§3.1), and that is the only
code written for each field that a user does not write themselves.

Other languages fill this gap in one of three ways:

- **Text or token macros** (C, Rust's `macro_rules!`, procedural
  macros): powerful, but the code is generated before it is checked.
  An error lands in text nobody wrote, and a procedural macro is a
  compiler plugin that can run anything.
- **Run-time reflection** (Go's `reflect`): it works on any value, but
  every mistake is a panic at run time, every access is slow, and a
  value is reached through an interface the ownership checker cannot
  follow.
- **Compile-time evaluation** (Zig's `comptime`, C++ templates): typed
  and fast, but generic code is checked only when it is instantiated,
  so the same declaration can be right for one type and wrong for the
  next, and the error appears at the use, in someone else's code.

This sketch takes Zig's direction, then holds it to the rule deox
already applies to generics: **a declaration is checked once, where it
is written.**

## Rules, from safest to most powerful

1. **Reflection is read-only and typed.** `fields[T]` gives a handle to
   each field of `T`: its name, its type and its tags. A loop over the
   handles writes what would otherwise be written by hand for each
   field. No text is produced, and no new syntax can be defined.
2. **It is checked at the declaration.** A bound such as "every field
   of `T` is `Encode`" is either proven inside the function or
   reported there, and at an instantiation only the bound is checked,
   as for any bound (§3.1).
3. **Constant evaluation is pure.** An ordinary subset of the language
   runs at build time, with no I/O, no `unsafe`, no foreign calls and
   a step budget the compiler enforces. Its results are deterministic,
   so they are cached by source hash like everything else the build
   produces.
4. **The expansion is checked again.** What a loop over fields unrolls
   to goes through the ownership checker in full. That one rule keeps
   §2 whole.
5. **The expansion can be read.** `deox expand` prints the unrolled
   code, and an error points at the source line and names the field
   that caused it.
6. **Metacode gets no `unsafe` of its own.** A reflective function may
   use `unsafe` only if it is itself marked `unsafe`, so it shows up in
   a review like any other.

Left out on purpose: text macros, procedural macros (Rust's user-written
compiler plugins), anything that changes the grammar, and running
arbitrary code at build time.

## Reading fields

```
import "strings"

/// What a value of T looks like, for a debugger or a log.
pub fn describe[T: fields[formattable]](v: T) -> string {
    let mut parts = [string][]
    for f in fields[T] {
        parts.push(f"{f.name}: {f.get(v)}")
    }
    return f"{T.name}{{{strings.join(parts, ", ")}}}"
}

struct Point { x: int, y: int, label: string }

describe(Point{ x: 1, y: 2, label: "origin" })   // Point{x: 1, y: 2, label: origin}
```

- `for f in fields[T]` is not a loop at run time. Its body is checked
  once, with `f` a field of `T` whose type is unknown but bounded, and
  then unrolled, once per field, in declaration order. The body is not
  a closure: `?`, `return`, `break` and `continue` act on the
  enclosing function, as they do in a written-out sequence.
- `f.name` is a constant `string`. `T.name`, the type's name as
  written in its declaration, is not in step 1.
- `f.get(v)` is a borrow of that field of `v`, derived from `v` (§2.9),
  of type `f.type`. Inside the body `f.type` is a type parameter; the
  bound on `T` says what it can do.
- `f.index` is the field's position, a constant `int`.
- Inside the body the field's type is named `f.type` in messages. It
  is a type parameter of its own, bounded as `fields[B]` says: `formattable`
  admits the built-in types, which no interface of the program can.

**Visibility.** `fields[T]` lists exactly the fields that code at that
place could name: all of them in `T`'s own package, the `pub` ones
elsewhere. Reflection opens no door that the language keeps shut. In
particular, a type with a destructor cannot be taken apart from
outside its package (§2.8), and reflection does not change that.

## Bounds on fields

`fields[B]` is a bound on a type parameter: `T` is a struct, and the
type of every field of `T` that is visible here satisfies `B`. It is
checked like the bounds that exist today: inside the function, a use of
`f.get(v)` may call what `B` allows and nothing else. At the call, `T`
is checked against it, and a failure names the field:

```
app/main.dx:12:19: Session does not satisfy fields[Format], which T asks of it: its field conn is net.Conn, and it has no method format
```

That is rule 2: the error is at the use only because the use is where
the type is chosen. The body of `describe` was checked when it was
written.

## Built-in types: a match on a type

A serializer has to deal with the field types it cannot give methods
to: an `int` gets no `encode` method from `std/encoding/json`, because methods
are declared in their type's package. A bound can be a union, and a
`match` on a type picks the arm:

```
pub interface Encode {
    fn encode(out: mut string)
}

pub fn encode[T: fields[int | float | bool | string | Encode]](v: T, out: mut string) {
    out.push("{")
    for f in fields[T] {
        if f.index > 0 { out.push(",") }
        out.push(quote(f.tag("json") or f.name))
        out.push(":")
        match type f.type {
            int | float | bool => out.push(f"{f.get(v)}")
            string           => out.push(quote(f.get(v)))
            Encode           => f.get(v).encode(&out)
        }
    }
    out.push("}")
}
```

`match type` is checked for exhaustiveness against the bound: the union
lists five alternatives, the arms cover five, so nothing is missing,
and an arm for a type outside the bound is an error. Each arm is
checked with `f.type` narrowed to its alternative. An arm for an
interface matches any type that satisfies it, and arms are tried in
order, as in any `match`. After unrolling, each field keeps exactly one
arm; the others are not compiled.

`Option[X]`, `List[X]` and `Map[K, X]` need an arm that names the
element: `List[E: Encode] => ...` binds `E` inside the arm, and the
bound names it the same way, `fields[int | List[E: Encode]]` (step
7). A nested struct is handled by a function on the type that the
interface asks for, `Decode => f.type.decode(raw)?` (step 4).

## Tags

The set of attributes is closed (SYNTAX.md §16). Reflection needs
data on fields that only the reading library understands, so this
sketch adds one attribute for that, and no others:

```
struct User {
    @tag("json", "id") @tag("sql", "user_id")
    id: int
    @tag("json", "-")
    password_hash: string
}
```

`f.tag("json")` is an `Option[string]` constant. The compiler does not
interpret tags: they are strings, read by the library they are for. A
tag nothing reads is not an error, as in Go; a lint could list the
keys that no imported package reads.

An enum's variant carries tags too (#442), written the same way before
it, so that a library can name each variant on its wire, as protobuf
names each member of a oneof:

```
enum Body {
    @tag("proto", "4") Text(string)
    @tag("proto", "5") Blob(bytes)
}
```

A variant takes `@tag` and `@deprecated`, and no other attribute, and
`v.tag("proto")` reads its tag in a variants loop, as `f.tag` does a
field's.


A field that holds a key or a password is better marked `@secret`
(SPEC §3.8) than tagged out of one library: a type with an `@secret`
field meets no `fields[...]` bound, so no serializer written over
fields writes it, whatever tags it reads.

## Building values

A decoder must make a `T`. Inside a function that reflects, a struct
literal may be filled by a loop over fields:

```
pub fn decode[T: fields[int | string | Decode]](obj: json.Value) -> Result[T, Error] {
    return Ok(T{
        for f in fields[T] {
            let raw = obj.get(f.tag("json") or f.name) or return Err(missing(f.name))
            f: match type f.type {
                int    => int_of(raw) or return Err(wrong(f.name, "an integer"))
                string => raw.as_string() or return Err(wrong(f.name, "a string"))
                Decode => f.type.decode(raw)?
            }
        }
    })
}
```

`f: value` gives the field `f` its value; every field must get one in
every iteration, which is checked once, in the body. The literal is
allowed where a literal of `T` written by hand would be: every field
visible, and no destructor in the way from outside the package. A
failure part way leaves the fields that were already made, and they
are dropped as on any early exit (§7.7).

## Enums

`variants[T]` is to an enum what `fields[T]` is to a struct. A handle
has `name`, `index`, `is(x)`, the payload's fields through
`fields[v]`, and a constructor, `v{ for p in fields[v] { ... } }`. It
follows the same rules and comes after structs, since encoders want
structs first.

## Constant evaluation

Most of what a reflective function computes from a field, such as
`quote(f.tag("json") or f.name)`, depends only on constants. Rule 3
evaluates it at build time:

- A call whose arguments are all constants, of a function that is
  **pure**, is evaluated by the compiler and replaced by its value.
  Pure means that what it reaches does no I/O, uses no `unsafe`, calls
  nothing foreign, starts no task, and reads no package-level `let mut`.
  This is inferred, not declared: the checker already knows each of
  these.
- Where a constant is only an optimization, a call that is not pure or
  that exceeds the step budget is simply left for run time. Where a
  constant is required (an array length, a tag argument, a pattern), it
  is an error that names the call that is not pure, or the budget.
- The evaluator is an interpreter over the checked program, not
  generated code run on the build machine, so it gives the same answer
  for every target: integers wrap or trap as the target's would,
  `int` is the same on every target.
- Results are part of the unit's hash (SPEC §8.7), so a change to the
  function evaluated rebuilds what used its value.

## The second check, and what it may find

The unrolled code is ordinary code, and rule 4 sends it through the
ownership checker again. The first check models a field of `v` as a
place of its own (`v.<f>`), distinct for each iteration, so code that
moves or borrows one field per iteration passes both checks.

The second check should therefore find nothing the first did not,
except what depends on the concrete type: a field that is a `ref mut`
handle, whose borrows are counted at run time (§2.9), or an arm that
only one field takes. When it does find something, the error carries
three locations: the line in the reflective function, the field that
was being unrolled, and the call that chose `T`. An error at that
stage that does not depend on the concrete type is a bug in the first
check, and the test suite should treat it as one.

## Seeing the expansion

`deox expand PATH NAME[TYPE]` prints a reflective function as it is for
one type, as deox source that `deox check` accepts. Each unrolled
iteration starts with a `// field NAME` line, and each `match type`
shows only the arm it took:

```
$ deox expand app describe[Point]
pub fn describe_Point(v: Point) -> string {
    let mut parts = [string][]
    // field x
    {
        parts.push(f"x: {v.x}")
    }
    // field y
    {
        parts.push(f"y: {v.y}")
    }
    // field label
    {
        parts.push(f"label: {v.label}")
    }
    return f"Point{{{strings.join(parts, ", ")}}}"
}
```

As built, each round is a block of its own, or a loop of one round
when the body breaks or continues.

The mapping from expanded lines back to source lines is the one the
doc examples already use (`internal/checker/examples.go`): every
diagnostic and every line in a debugger points at what the user wrote.

## unsafe

A reflective function follows the rule of every function: an `unsafe`
block in it is visible in its source. Nothing a reflection handle does
needs one: `f.get` is a typed borrow, and `T{ for f in fields[T] ... }`
is a checked literal. A function that wants raw access to a field's
bytes (a memcpy-style serializer for `@c` structs) must be declared
`unsafe fn`, so its callers write `unsafe` too and a review finds it.

## Cost

- **Compile time.** Each instantiation is unrolled and checked again;
  this is the price of rule 4. Expansions are cached by the hash of the
  declaration and of `T`, like units. A struct of 200 fields in a
  serializer is 200 copies of the body, which is also what writing it by
  hand would compile to.
- **Run time.** None beyond the code written out: no type descriptors
  in the binary, no interface calls, nothing to look up.
- **Language.** Four forms: `fields[T]` (and `variants[T]`), the
  `fields[B]` bound with union bounds, `match type`, and the
  field-filling literal. One attribute, `@tag`. One command,
  `deox expand`.

## How it would be built

Each step stands alone, with its own test:

1. **`for f in fields[T]` with `name`, `index` and `get`, the
   `fields[B]` bound, the second check, and `deox expand`.** Test:
   `describe` and a field-wise equality over the std's structs; the
   error for a field outside the bound; a body that moves one field
   per iteration, accepted by both checks; visibility from another
   package.

   *Done.* The checker reads `fields[B]` in a type parameter's bounds,
   a struct is checked against it field by field at each instantiation
   (an error names the field and its type), and a type parameter passed
   on must carry a bound that implies it (step 2 says how). `for f in fields[T]` requires `T` to be
   a type parameter so bounded; `f` is usable only as `f.name`,
   `f.index` and `f.get(v)`, not as a value and not from a closure,
   which is compiled once while `f` names a field a round. `f.get(v)` is
   a borrow of `v`, so moving `v` while it lives, or pushing it into a
   list of owned values, is refused as for any field. The C generator
   unrolls the loop in each instance, binding the field's type
   parameter to each field's type in turn; generic functions never go
   through the LLVM backend, so `-backend=llvm` builds them the same way.
   `formattable` is a new marker, for `describe`. `deox expand PATH
   NAME[TYPE]` prints the instance, a block a field, or a one-round
   loop a field when the body breaks or continues, and checks it beside
   the package; `TestFieldsLoops` (cmd/deox and the checker) holds all
   of it, across two packages.

   Not in step 1: moving a field out (everything a handle gives is a
   borrow, so the second check has nothing to find yet that the first
   does not, and it runs in `deox expand`, not in every build); `T.name`;
   `where T: fields[...]`; and a loop over the fields of a concrete
   struct, which is written by hand.
2. **Union bounds and `match type`.** Test: exhaustiveness against the
   bound; an arm outside the bound refused; an arm per field after
   expansion.

   *Done.* A bound is alternatives joined by `|`, each requirements
   joined by `+`: a type, alone in its alternative, which the field's
   type is, or interfaces and markers it satisfies. A struct meets it
   when each field meets one alternative, and a type parameter passed
   on when each alternative of its own bound implies one of this. In
   the body, `f.type` is the one type the bound allows, if it allows
   one; a type parameter bounded by the alternative's requirements, if
   there is one alternative; else one bounded by the markers every
   alternative gives. An arm of `match type f.type` names types joined
   by `|`, as a pattern's alternatives are (a comma would be read as
   the end of an arm on one line), or is `_`; `f.get(v)` in it has the
   type its types give, worked out the same way, so `int | float | bool`
   formats and compares. An arm for a type outside the bound, one
   after `_`, a guard, and a bound some alternative of which no arm
   takes are errors. The C generator keeps, in each round, the first
   arm whose types the field's type is or satisfies, binding the arm's
   type parameter to it; `deox expand` writes that arm's body in the
   match's place, and its second check is what found that a call is
   placed at its parenthesis. `TestMatchType` (cmd/deox and the
   checker) holds it. An arm that names an element, `List[E: Encode]`,
   is not in step 2.
3. **`@tag`.** Test: tags read as constants; a tag on something that is
   not a field refused.

   *Done.* A struct's field takes attributes, before it on its line or
   on lines of their own (`ast.Field.Attrs`, in the parser, the
   formatter and the tree-sitter grammar), and the only one it takes is
   `@tag(KEY, VALUE)`: two string literals, the key not empty and given
   once per field. `@tag` before anything else, and any other attribute
   before a field, is refused as a misplaced attribute is. The tags are
   kept on `types.Field`, through instantiation, and `f.tag(KEY)`, KEY
   a string literal, is an `Option[string]` that code generation writes
   as the constant it is for the round's field: `Some("id")` or `None`,
   nothing looked up when it runs. `deox expand` writes it the same way,
   and `f.tag(KEY) or FALLBACK` as the tag or as the fallback alone; it
   needed `Option[string].None` to be an `Option[string]`, which it was
   not (a variant without a payload took no type from the arguments
   written before it), and now is. `TestTags`, in the checker and in
   cmd/deox, holds it; `typedvariant.dx` the fix. The layout attributes
   of docs/layout.md can go on fields the same way, by adding them to
   `attrKinds` as "a field".
4. **Building values.** Test: a decoder for structs with nested
   structs; a field given no value refused; a failure part way, under
   the leak checker.

   *Done.* `T{ for f in fields[T] { ...; f: value } }` is a literal
   whose loop gives each field its value (`ast.StructLit.Fill`, and
   `ast.FillStmt` for `f: value`, in the parser, the formatter and the
   tree-sitter grammar). It is checked once. `T` is a type parameter
   bounded by `fields[...]`, the loop walks `fields[T]`, and `f: value`
   is a statement of the body itself, written once. The body neither
   breaks nor continues the loop, so every round that does not leave
   the function gives its field one value. The value is of the field's
   type, and an arm of `match type f.type` gives one of the type it
   narrows the field to. A field the literal's package cannot name would
   be left without a value. So a struct given for such a parameter, or
   for one passed on to it, is refused when it has one, once every body
   is checked (`checkBuilds`), naming the function and the field. Code
   generation declares a local for each field, dropped on an exit as
   any local is, so a failure part way drops what was made. Each round
   stores into its local, and the literal is made of the locals at the
   end. `deox expand` writes it as the literal with a block a field.

   A nested struct needs its decoder, and a type parameter had no way
   to name one. So an interface may now ask for a function on the
   type, `fn Self.decode(raw: json.Value) -> Result[Self, Error]`.
   It is satisfied by `fn T.decode(...)`, called as `T.decode(raw)` or
   `f.type.decode(raw)`, and resolved in each instance. It bounds type
   parameters only: nothing is boxed into it. `f.type` is the field's
   type, as a type. `TestStatics` and `TestBuildsAcrossPackages` in the
   checker, and `TestBuildValues` in cmd/deox (both backends,
   AddressSanitizer's leak checker, `deox expand`), hold it.
5. **Constant evaluation of pure calls,** as an optimization first,
   then where constants are required. Test: the same values on every
   target; the step budget; an impure call named in the error.

   *Done,* as docs/consteval.md, whose steps 1 and 2 carry it. Step 1
   is the optimization: a package-level `let` whose initialiser calls
   functions with a body is evaluated at build time and emitted as
   static data, the same for every target, or left to start-up when it
   cannot be. Step 2 is where a constant is required: a `const` that
   cannot be computed is an error naming what stopped it (an impure
   call such as `os.args`, a trap, or the budget, raised with
   `@steps(n)`), with the chain of calls. `evalsame.dx` and
   `TestStaticData` hold the same values on `linux/amd64`, `none/arm64`
   and `wasi/wasm32`, `TestConstBudget` and `TestEvalLeftToStartup` the
   budget, and `testdata/err/consteval.dx` the impure call named in the
   error. What reflective code would still gain is folding a pure call
   on constants inside a function, such as a round's
   `quote(f.tag("json") or f.name)`, and strings at build time; those
   are that sketch's open question "Local and generic constants" and
   its step 5, and are tracked there.
6. **`variants[T]`.**

   *Done.* `variants[B]` is a `FieldsBound` marked `Enum`: an enum each
   field of each variant's payload of which meets `B`, checked variant
   by variant at each instantiation, an error naming the variant and
   the field. `for v in variants[T]` is unrolled per variant, as a
   fields loop is per field. A variant handle offers `v.name`,
   `v.index` and `v.is(x)`, the tag test. `for p in fields[v]` walks
   the variant's payload, its fields named as declared or `_0`, `_1`.
   Its handles are field handles, so `p.get(x)`, `p.type`, `match
   type p.type` and the rest are those of step 1 to 4. `p.get(x)` reads
   the payload of `x`, a `T`, after a test that `x` is the variant,
   which panics when it is not. A borrow cannot be checked to be of the
   round's variant without a pattern the loop does not have, and
   reading is guarded instead, as indexing is. `v{ for p in fields[v] {
   p: value } }` makes the variant through the literal of step 4: a
   variant without a payload is made by a loop of no rounds. `deox
   expand` writes `v.is(x)` and `p.get(x)` as matches, and the literal
   as the variant's constructor. `TestVariants` in the checker and
   `TestVariantsLoops` in cmd/deox hold it. Later, for #442,
   `v.tag(KEY)` reads the tags of a variant, which carries them as a
   field does: an `Option[string]` the build fixes, and `v.tag(KEY) or
   FALLBACK` folded to one of the two, at run time, at build time and
   in `deox expand` alike (`TestVariantTagReads`, `TestVariantTagLoops`).
7. **Typed `json.encode`/`json.decode` and `sql` row mapping** on top of
   it, measured for compile time against hand-written equivalents.

   *Done.* `std/encoding/json` has `encode[T]`, `encode_to[T]`,
   `decode[T]` and `from_value[T]`, and `std/database/sql` has
   `row.scan[T]()`, `rows.scan[T]()` and `rows.scan_all[T]()`. Each is
   one reflective function over a union bound. A member or a column is
   named by the field's `json` or `sql` tag or by its name, and a json
   tag of `"-"` leaves the field out. A nested type joins in with
   `json.Encode` and `json.Decode`. The second asks for `fn
   Self.decode_json`, step 4's function on the type, so a nested struct
   is one line each way. A mismatch is a new `json.Error.Mismatch` that
   names its path, `"path[1].y is missing"`, and a row that does not fit
   is an error of kind `Column`.

   Lists and Options of structs needed the arms the sketch names under
   "Built-in types": `List[E: Encode]`. It is a pattern, an
   alternative of a bound and an arm of a `match type`, met by a `List`
   whose element meets the bounds, and it names the element `E` in the
   arm (`types.Pattern`, `ast.BoundParam`, in the parser, the formatter,
   `deox doc` and the tree-sitter grammar). Alternatives of one generic
   type, `Option[int] | Option[bool]`, give the field that type with
   its arguments bounded by what they share. Code generation binds a
   pattern's elements by unifying it with the field's type, and `deox
   expand` writes them as the types they are.

   Building it found four bugs, fixed here. An interface with `fn Self`
   functions and no methods was satisfied by any type when an arm was
   picked. A method given its type arguments, `rows.scan[User]()`, made
   code generation panic. `deox doc` could not print a `fields[...]`
   bound. And every exit from a literal a loop fills dropped each made
   field inline, which grew the code with the square of the fields. It
   now keeps one count of the fields made, dropped by one call per exit.

   Compile time, from `bench/reflect/compiletime.py`, is a struct of N
   fields of six kinds, encoded and decoded back. "By hand" is the same
   work written field by field over the `Value` API, with a helper call
   per field. Cold builds compile the standard library too; warm ones
   only the program. The machine had 32 processors at a load average
   of 8 to 12:

   | fields | json, cold | by hand, cold | json, warm | by hand, warm |
   | --- | --- | --- | --- | --- |
   | 10 | 1.92 s | 2.10 s | 0.77 s | 0.30 s |
   | 50 | 1.94 s | 1.86 s | 1.18 s | 0.55 s |
   | 200 | 7.05 s | 2.63 s | 7.30 s | 2.35 s |

   The difference is the C compiler's. A round of `from_value` is some
   45 lines of C, inlined: lookups, the arm and an early exit per
   failure. The hand-written version calls one helper per field. Run
   time is unaffected: no descriptor, nothing looked up. A step 5 that
   folds `f.tag("json") or f.name` and `key == "-"` at build time
   shortens every round. So does outlining a round's work into
   non-generic helpers. `TestTypedJSON`, the json package's
   `typed_test.dx`, sqlite's `rows_scan_into_structs_by_column_name`,
   `TestPatterns` and `TestFieldOrder` hold it.

## Open questions

- **Recursive types.** `describe` on a type that contains itself
  through `Option[ref T]` instantiates itself; the unrolling must stop
  at the type, not at a depth. Ordinary generic recursion should
  already handle it; this needs checking.
- **Field order as API.** Settled with step 7: declaration order is
  the order reflective code sees, so `json.encode` writes keys in it,
  as Go's `encoding/json` does, and reordering the fields of an encoded
  struct changes the output. `deox doc` prints a struct's tags and says
  so for a struct whose fields are tagged, the sign that such code
  walks it.
- **`fields[T]` for tuples and arrays.** Tuples could be structs with
  fields `_0`, `_1`; arrays with a constant length could unroll over
  indices. Neither is needed for the first users.
- **Derived defaults.** Equality and hashing are derived today by the
  compiler. Once `fields[T]` exists, they could be ordinary library
  code; whether moving them is worth the compile time is unclear.
