# The front end in deox: a design sketch

Status: built. Every step of "How it would be built" is done (#474):
the lexer, the parser and the formatter in deox match the Go ones over
the whole repository, and the `frontend` CI job holds them to it.

Issue: [#474](https://github.com/poolpOrg/deox/issues/474).

The sketch is for a lexer, a parser and a formatter written in deox.
They are checked against the Go front end over every `.dx` file in the
repository, as conformance tests of each other. This is not
self-hosting. SPEC §1 makes self-hosting a non-goal until the language
is stable, and nothing here replaces the Go front end or feeds the
checker. The checker and the code generators stay out of it: porting
them means redesigning types and scopes around IDs, since a handle can
be neither hashed nor compared by identity (SPEC §11.6). That waits for
the language to settle.

## Why

- **Two implementations find each other's bugs.** The Go parser and
  formatter are tested by examples, golden files and the tree staying
  formatted (`TestTreeIsFormatted`). A second front end, written from
  SYNTAX.md and the error tests rather than from the Go code, disagrees
  wherever one of them is wrong or SYNTAX.md is unclear. Every
  disagreement is either a bug or a sentence SYNTAX.md is missing.
- **deox on a large program.** std's packages run to a few thousand
  lines each. A front end is ten thousand lines of one program, with
  deep recursion, a large sum type and many small allocations. That is
  the first measure of deox's time and memory on code of that size, and
  the first place its limits show at scale: recursive types, defaults,
  big matches.
- **It costs the Go side nothing.** The Go front end stays the one
  every command uses. The deox one is a tool that only CI runs.

## What there is

- `internal/lexer` (724 lines) makes tokens, and collects comments on
  the side (`lexer.Comment`: a position, the text, whether it is a
  block comment).
- `internal/parser` (2,472 lines) is recursive descent. It reports an
  `ErrorList`, each error a position, a message and at times a `Fix`
  that rewrites the source, and it recovers to report more than one.
- `internal/ast` (1,146 lines) is 102 node structs under five
  interfaces: `Decl`, `Type`, `Stmt`, `Expr` and `UnitExpr`.
  `ast.Fprint` dumps a tree as an indented S-expression, driven by
  reflection: each node is its Go type name and its non-zero fields by
  their Go names, positions left out. `deox parse FILE` prints it.
- `internal/format` (1,623 lines) prints a file from its tree and its
  comments. Its tests are 12 golden pairs (`testdata/golden`, an
  `.input` and its `.dx`), and the rule that the tree is formatted.
- The repository holds about 1,200 `.dx` files.

## The design

### Where it lives

`tools/frontend`, a deox module of its own (`deox.mod`), not a std
package. Nothing in std or in a program imports it, so std's API, its
capability audit and its docs stay as they are. It is one package,
`frontend`, and a command, `tools/frontend/cmd/dxfront`, with three
subcommands:

```
dxfront dump FILE      the tree, as `deox parse FILE` prints it
dxfront errors FILE    the errors, one a line, as the Go parser reports them
dxfront fmt FILE       the file formatted, as `deox fmt -` prints it
```

The comparison is a Go test, in `tools/frontend/compare_test.go`, in
the repository's Go module. It builds `dxfront` with the driver,
then runs both sides on each file and diffs their outputs. A Go test,
rather than a script, gives the per-file subtests, the `-run` filters
and the skips that the rest of the suite has.

### The tree

The AST is enums with payloads, one per interface of `internal/ast`,
and a struct per node, so that the two trees have the same shape and
names:

```
pub enum Expr {
    Ident(IdentExpr)
    Binary(BinaryExpr)
    Call(CallExpr)
    ...
}

pub struct BinaryExpr {
    pub op: Token
    pub x: ref Expr
    pub y: ref Expr
}
```

A child is a `ref Expr`, a shared immutable box, since an enum can't
hold itself by value (SPEC §11.7). A list of children is a `List`. The
parser builds the tree bottom up, and nothing changes a node once it is
made, so `ref` is enough and no `shared` handle is needed. A position is a
byte offset and a line and column, kept on each node for the errors,
and left out of the dump as the Go printer leaves it out.

### The parser

Hand-written recursive descent, function for function as the Go
parser goes, with its precedence table and its recovery points. Each
error message is the Go parser's text, written again, not shared: a
message that SYNTAX.md would word differently is a finding. The Fix
edits are compared with the messages.

### Comparing the trees

The dump is the comparison: `dxfront dump` prints what `ast.Fprint`
prints, byte for byte. The Go printer names things after Go's types
and fields, so the deox printer carries a table from each variant and
field to the Go name it prints. To keep that table from going stale
unnoticed, a Go test lists every node type and field `ast.Fprint` can
print, by reflection, and checks the table names each of them. A node
added in Go then fails that test until the deox side has it.

The printer leaves out zero-valued fields as the Go one does: an empty
string, false, 0, nil and an empty list.

### Comparing errors

The parser's error tests are inline strings in `parser_test.go` today
(`TestMessages`, `TestErrorsAndRecovery` and their kin). Step 2 moves
the inputs into `internal/parser/testdata/errors/*.dx`, each with its
expected errors in a file beside it. The Go tests then read those
files, and the deox parser is compared on the same ones. Over the rest
of the repository, a file that the Go parser refuses must be refused by
the deox one with the same errors.

### The formatter

It's a port of `internal/format` over the deox tree and the comments.
That covers its alignment runs and the tiers `alignSpan` sets, its
layout of long lines, and comments kept where they were. Its check is
`deox fmt`'s output, byte for byte, on the golden inputs and on every
file of the repository (the repository is formatted, so for those the
output is the file itself).

## What it is likely to hit

- **Recursive types** (SPEC §11.7): written with `ref` from the start,
  so none should appear. A place that needs one anyway gets an issue.
- **Defaults** (SPEC §11.2): the AST's structs are built whole, never
  by `T()`, so the zeroed-`Option` hole should not be met. If it is, an
  issue rather than a workaround. (The hole is closed since #1136: a
  default `Option` is `None` at any depth.)
- **A large enum and large matches**: the token kinds and the
  expression variants. Their compile time and code size are a finding
  in themselves.
- **Depth.** Recursive descent on deeply nested expressions goes as
  deep as the Go parser does, and the tree's printers as deep again.
  Task stack size is a finding if it is too small.

Each one that blocks a step becomes its own issue, as the guidance of
#474 asks, and the step waits for it rather than working around it.

## Alternatives not taken

- **A parser generator** (#76's PEG). It would test the generator more
  than the front end, and its errors would not be the Go parser's.
- **Comparing JSON or a new dump format.** `ast.Fprint` already exists,
  is what `deox parse` prints, and follows the Go nodes by reflection.
  A second format would need a second printer on the Go side to keep
  in step.
- **std's `deox/parser` package.** Putting it in std would make it API,
  with capability audit, docs and stability, for a tool only CI runs.

## How it would be built

1. **The sketch.** This file. Test: the prose job.

   *Done* in #479.
2. **Lexer and parser.** `tools/frontend` with the tokens, the tree,
   the parser and `dxfront dump` and `dxfront errors`. The parser's
   error tests move to `internal/parser/testdata/errors` (Go reads them
   from there), and the Go test that checks the printer's name table
   goes in. Test: `compare_test.go`'s dump and error comparisons,
   passing over every `.dx` file and every error case.

   *Done,* in three parts, and one change of plan.
   - **The lexer** (`lexer.dx`, `token.dx`) is ported from
     `internal/lexer`: newline insertion, comments kept on the side,
     f-strings and command literals, escapes, every message. `goquote.dx`
     is Go's `%q`, which the dump and the lexer's messages use.
     `dxfront tokens` prints what `deox tokens` prints, and the two are
     byte-identical over the repository and over cases of each lexical
     error.
   - **The tree is generated, not written by hand.** In place of the
     table of Go names that a Go test kept from going stale,
     `tools/frontend/astgen`, a Go program, reads `internal/ast/ast.go`
     and writes `ast.dx`. It has a struct per node with the Go node's
     fields, an enum per interface with a variant per node, children
     behind `ref` and a nil one as `None`, an `empty()` per node, each
     node's `pos()` from its Go `Pos()`, and the dump printer: Go names,
     and no zero field. `astgen_test.go` fails until `ast.dx` is written
     again, so a node or a field added in Go cannot be missed. The
     printer had nothing to keep in step by hand.
   - **The parser** (`parser.dx`) follows `internal/parser` function for
     function, with its messages and fixes. Where the Go parser panics
     with a bailout to abandon a statement or a declaration, each
     function returns a `Result`, and `?` carries the bailout to the same
     recovery points. Go's `exprLevel` restorations are kept as they are,
     the deferred one included. Nodes the Go parser changes in place,
     `valueBlock`'s last statement and the arms of an `if` in value
     position, are rebuilt before they go behind a `ref`.
   - **The comparison** is `tools/frontend/compare_test.go`, in the
     repository's Go module. It builds the driver and `dxfront`, then
     compares `dxfront dump` with `ast.Sprint` and the Go parser's
     errors over every `.dx` file, 1,239 of them. It also compares
     `dxfront errors`, the errors with their fixes' edits, on each file
     that has some (32), as `TestMessages`' cases, now in
     `internal/parser/testdata/errors`, are. All of them are
     byte-identical. A Go package, it runs in the `fast` job already,
     ahead of step 4's job of its own. `TestTreeIsFormatted` now covers
     `tools/`.
   - **What deox met.** Nothing from §11.2 or §11.7: the tree is built
     whole, with `ref` from the start. A value behind a `ref` is not a
     `T` where a function takes one, so what walks the tree is methods,
     which reach through a `ref`. The front end is about 8,100 lines of
     deox, 4,700 of them generated.
3. **Formatter.** `dxfront fmt`. Test: byte-identical to `deox fmt` on
   the 12 golden inputs and over the repository.

   *Done.* `format.dx` follows `internal/format` function for function.
   Three things the Go printer does with Go itself are done another way.
   - **Captures and closures.** Where the Go printer swaps its buffer to
     capture what a body prints, the deox one keeps its output as a list
     of pieces, marks the list's length, and takes what came after the
     mark. The closures that render a list's elements, a field, a
     variant or a match arm become an enum, `Render`, saying what the
     element is, and a method that renders it when its turn comes.
   - **Node identity.** The list literals a too-long line forces onto a
     line each are kept by node in Go. A handle cannot be a map key
     (SPEC §11.6), so they are kept by the offset they start at.
   - **Reflection.** `lines()`, the source lines a node spans, walks the
     Go node by reflection. `astgen` now writes it: a `walk_lines` per
     node and enum, and the `Span` it fills.

   The comparison is `TestFormatMatchesTheGoFormatter` in
   `compare_test.go`: `dxfront fmt` against `format.Source` over every
   `.dx` file and the 12 golden inputs, 1,253 of them. All are
   byte-identical, and a file the Go formatter refuses, `dxfront`
   refuses. Changing `align_span` from 24 to 23 fails 10 of them. The
   front end is now about 11,100 lines of deox, 6,100 of them generated;
   the formatter is 1,400 of them.
4. **In CI.** A job of its own in `scripts/test.sh`, `frontend`, run by
   ci.yml on Linux. It runs both comparisons, and records `dxfront`'s
   time and peak memory on the whole tree beside the Go parser's, as
   the job's output: the first numbers for deox on a program this size.
   Test: the job passes on a pull request.

   *Done.* `scripts/test.sh ci-job frontend` runs `go test
   ./tools/frontend/...`, which `fast` no longer does. Then
   `tools/frontend/measure`, a Go program, gives `dxfront all` every
   `.dx` file of the tree to parse, and then to parse and format. It
   does the same with the Go parser and formatter in a process of its
   own, and prints the wall time and peak resident memory of each, the
   fastest of three runs. The job puts the table in the run's summary.
   The two halves must report the same files and lines. On a desk, over
   1,240 files:

   ```
                   seconds     peak MiB
   Go     parse      0.131         21.4
   deox   parse      0.237          9.1
   Go     fmt        0.581         27.4
   deox   fmt        0.421         21.4
   ```

   The deox parser takes about twice the Go one's time in less than half
   its memory. The deox formatter is the faster of the two: the Go one
   walks the tree by reflection for `lines()`, where `astgen` writes
   the walk out.

   ci.yml runs the job on every push to main, where a change to the
   compiler that breaks `dxfront` shows. Elsewhere it runs when
   `scripts/ci-changes.sh --frontend` finds a change under `tools/`, the
   Go lexer, parser, tree or formatter, SYNTAX.md, or the job's own
   scripts and workflow, or cannot tell. For a pull request that range
   runs from the base to the merge commit.

## Open questions

- **How strict the dump is about positions.** Positions are left out
  of the dump, so a parser that puts a node at the wrong place passes.
  The errors' positions are compared, which covers the parser's
  `Pos()` where an error is reported. A dump with positions, as an
  option of `ast.Fprint`, would cover the rest, at the cost of a second
  mode of the Go printer.
- **Where `tools/` sits in CI's change filter.** Settled in step 4:
  `scripts/ci-changes.sh --frontend` has the list, and main runs the
  job on every push.
