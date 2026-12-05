# Parser generators, and the macros question: a design sketch

Status: built. Steps 1 to 5 of "How it would be built" are done, and
their *Done* paragraphs say what was built and how it is tested. It is written to find out how a deoxlang program turns a grammar
into a parser without a second language in the build and without
macros, and to say once, with the cases, what deoxlang offers in
macros' place.

Issue: [#76](https://github.com/poolpOrg/deox/issues/76).

## Why

The website lists the gap for language and tool builders and for
teachers: "not yet a fit if you want macros or a parser generator:
there are neither." The two are asked together because elsewhere they
are usually the same mechanism. A parser generator is a macro
(`pest_derive`, `lalrpop` through `build.rs`), a code generator run
before the compiler (yacc, ANTLR), or a library of combinators whose
grammar is the program's own code (nom, Parsec).

Today a deoxlang program that reads a language writes a recursive
descent parser by hand, as `std/regex` (its pattern syntax),
`std/encoding/json` and the compiler itself (in Go) do. That is the
right answer for a few of them: a hand-written parser gives the best
errors and the best speed. It is the wrong one for the cases a
generator exists for: a teacher's course on grammars, a configuration
format, a query language inside a service, a protocol's text form, a
prototype of a language, where the grammar is the specification and
the parser should not drift from it.

## How other languages do it

- **yacc, bison, ANTLR, lalrpop**: a grammar file, a tool that writes
  source code, actions written in the host language inside the
  grammar. LR tables give linear time and left recursion, at the price
  of a separate lexer and of conflicts ("shift/reduce on `else`")
  that a reader has to learn the algorithm to act on. The generated
  file is checked by the compiler, but an error in an action lands in
  code nobody wrote.
- **PEG tools: pest, LPeg, peggy, Python's own grammar (pegen)**: a
  parsing expression grammar, no lexer, ordered choice so no
  ambiguity and no conflicts. pest is a derive macro over a grammar
  file and hands back an untyped tree of pairs; LPeg compiles a
  pattern at run time to a small parsing machine, like a regex
  engine. Left recursion is refused (LPeg, pest) or supported by seed
  growing (pegen).
- **Combinators: nom, Parsec, chumsky**: the grammar is ordinary
  code, typed by the host language, with no tool at all. The cost is a
  grammar no one can read as a grammar, closures and allocations on
  every rule, and type errors that span a screen.
- **tree-sitter**: GLR, a grammar in JavaScript, a generated C parser.
  It is for editors (incremental, error-tolerant), and deoxlang already
  has one, for itself, in `editors/tree-sitter-deox/`.
- **Zig** has no generator in its standard library and no macros:
  parsers are written by hand, or as `comptime` code that builds a
  parser from a grammar written as Zig data.

## The position on macros

deoxlang has no macros, and this sketch does not add them: SPEC §11.22
lists macros among what the language does not have, and
docs/reflection.md says why. A macro produces code before the code is
checked, so its errors land in text no one wrote; a procedural macro is
a compiler plugin that runs anything at build time (docs/capabilities.md
counts it as a hole); and a grammar that can be extended cannot be
context-free (SPEC §1, goal 5).

What macros are used for in other languages is mostly covered by
three features, each checked where it is written:

- **Compile-time reflection** (docs/reflection.md, #8): code that is
  written once for every field or variant of a type.
- **Compile-time evaluation** (docs/consteval.md, #9): values, tables
  and checks computed by ordinary pure functions while the program is
  built.
- **Typed literals and attributes**: the context decides what a literal
  is (docs/literals.md, #10), and a closed set of attributes says what
  the compiler must know (SYNTAX.md §16).

Case by case:

| What a macro does elsewhere | Example | In deoxlang | State |
| --- | --- | --- | --- |
| derive code for each field | `#[derive(Debug, Serialize, PartialEq)]`, `sqlx::FromRow` | a loop over `fields[T]`, `@tag`, `match type`; `json.encode[T]`, `rows.scan[T]()`; equality and hashing derived by the compiler | done (#8) |
| the same for each variant | `strum`'s `EnumIter`, `Display` | `for v in variants[T]`, `v.name`, `v.index` | done (#8) |
| formatting with any number of arguments | `println!`, `format!` | `f"..."` interpolation (SYNTAX.md §19); a variadic parameter `..T` (§5b) | done |
| a table computed before the program runs | `lazy_static!`, C's X-macros, `build.rs` writing a `.rs` file | a package-level `let` computed by pure functions is static data; `const` makes it an error when it is not | step 1 done, `const` next (#9) |
| a file in the binary | `include_bytes!`, `include_str!` | `@embed("PATH")` | done |
| a literal of a library's type | `dec!(19.99)`, C++'s `19.99_d` | the literal itself, `let p: Decimal = 19.99` | in progress (#10) |
| a little language in a string, checked at build time | `regex!`, `sqlx::query!`, `html!` | a `const` that calls the language's own parser: an error in the text is a build error that names it (below, "Grammars at build time") | done for `std/peg` (#76) |
| a command line | `cmd!` (xshell, duct) | `process.command("...")`, split at compile time | sketched (#20) |
| code for one platform | `#ifdef`, `cfg!` | `@build(...)` and platform file names (SPEC §8.5) | done |
| a generic function over numbers | `MAX(a, b)`, `impl Trait for` each integer type by `macro_rules!` | a generic function with a bound (SPEC §3.1) | done |
| layout | `offsetof`, `container_of`, bitfield macros | `@offset`, `@size`, `@bits` (docs/layout.md) | in progress (#14) |
| early return on an error | `try!` | `?` | done |
| tests and benchmarks | `#[test]`, `#[bench]` | `@test`, `@bench` | done |
| waiting on several things | `select!`, `tokio::join!` | `select` in the language (SPEC §6.4); task scopes that join (docs/scopes.md) | `select` done, scopes in progress (#17) |
| an assertion that prints its operands | `assert_eq!` | `assert(cond, msg)` with an `f"..."` message, and the trace a panic prints | done |

And the cases deoxlang leaves out on purpose:

- **New syntax**: `macro_rules!` that defines a sublanguage, Lisp's
  macros, Scala's or Nim's. A deoxlang file means what SYNTAX.md says,
  to a reader, an agent and the formatter alike.
- **Generated names and declarations**: `paste!`, `concat_idents!`,
  a declaration per item of a list. A declaration that several types
  share is generic; one that each needs is written out, and
  `deox expand` shows what reflection unrolls.
- **Running anything at build time**: procedural macros, `build.rs`.
  What runs at build time is the pure subset of docs/consteval.md, with
  a step budget, the same on every host.

A parser generator is the test of that position: it is the classic
macro, the classic code generator, and the classic tool that runs at
build time. The rest of this sketch shows it built from a library,
reflection and constant evaluation, with no new syntax.

## The idea

A new package, `std/peg`, beside `std/regex`, and built the same way: a
grammar in a string is parsed, compiled to a small instruction set,
and run by a machine. The grammar is a **parsing expression grammar**:

```
# A sum of integers: "1 + 22 - 3".
Sum    <- _ first:Num (op:Op rest:Num)*
Op     <- ('+' / '-') _
Num    <- [0-9]+ _
_      <- [ \t\n]*
```

```dx fragment
import "peg"

let g = peg.compile(grammar)?           // a peg.Error says what is wrong with the grammar, and where
let tree = g.parse("1 + 22 - 3")?       // a peg.ParseError says where the input stops matching
for n in tree.children(tree.root()) {
    print(f"{tree.rule(n)} {tree.label(n)} {tree.text(n, text)}")
}
```

Then two steps take it where a macro would:

- **Typed trees, by reflection.** `peg.decode[T]` makes the user's AST
  types from the tree, as `json.decode[T]` makes them from a document:
  a struct's fields from labelled children, an enum's variant from the
  labelled alternative that matched (below, "Typed trees").
- **Grammars at build time, by constant evaluation.** `const sum =
  peg.must(grammar)` compiles the grammar while the program is built:
  an error in the grammar is a build error, and the compiled machine is
  read-only data. Nothing in `std/peg` changes for it: the same
  `compile` runs in the evaluator (below, "Grammars at build time").

Why a library in `std`, not a tool and not a library outside it:

- Not a tool. A `deox peg` command that writes `.dx` source is what
  docs/consteval.md turns down as `deox generate`: generated text in
  the tree, reviewed by nobody, apart from what it was made from.
- Not outside `std`. deoxlang has no package manager and no ecosystem
  (SPEC §1, non-goals), so outside `std` a library has nowhere to be
  found; a parser is the sibling of `regex` and `json`, which are in.
  `std/peg` needs no builtin and nothing from the runtime: it is
  deoxlang only, and runs freestanding and on wasm.

Why PEG, not LALR:

- No lexer. A grammar is one file, and a teacher's first grammar is
  four lines.
- No conflicts. Ordered choice means a grammar has one parse for each
  input, and every error the grammar compiler gives is about the
  grammar as written, with the edit that fixes it (SPEC §1, goal 5):
  "write `Expr <- Term ('+' Term)*`", not "shift/reduce conflict in
  state 17".
- The tree is the grammar's shape, which is what lets `decode[T]` map
  it onto types with no actions in the grammar.

What PEG costs, and the answers: left recursion is refused, with the
rewrite in the message, and expressions with precedence get a form of
their own (step 4); backtracking can be exponential in the worst case
without memoization, so a parse has a budget (below, "The machine").

## The grammar

The notation is Ford's, as LPeg and pest write it, with labels:

| Form | Meaning |
| --- | --- |
| `Name <- e` | a rule; the first one is where a parse starts |
| `e1 e2` | sequence |
| `e1 / e2` | ordered choice: `e2` is tried only if `e1` fails |
| `e*`, `e+`, `e?` | repetition, greedy, never giving back |
| `&e`, `!e` | look ahead: succeed if `e` would match, or would not; consume nothing |
| `'text'`, `"text"` | a literal, with `\n \t \r \\ \' \" \xHH` |
| `[a-z_]`, `[^"\\]` | a class of bytes, with ranges and `^` |
| `.` | any byte |
| `( e )` | grouping |
| `label:e` | the node `e` makes is a child with that label |
| `# ...` | a comment, to the end of the line |

Matching is over bytes, as in `std/regex`: a UTF-8 sequence in a
literal matches itself, and `.` is one byte. A parse must consume the
whole input, so a grammar does not end its first rule with `!.`, and
`''` is the empty string, written so on purpose: an empty alternative
is refused.

Each rule that matches makes a node, whose children are the nodes of
the rules it called. A rule whose name starts with `_` makes none: its
children, if any, become the caller's. So spacing and punctuation do
not clutter the tree, and the convention is the one `_` already has in
deoxlang, "nothing to name here".

**What the compiler refuses**, each with a position in the grammar and
the fix:

```
peg: Sum at 2:23 calls Nmu, which is not defined; did you mean Num?
peg: Expr at 3:1 is left-recursive: Expr <- Expr '+' Term calls Expr before it consumes anything, so it would never end; write it as Expr <- Term ('+' Term)*
peg: the body of * at 5:14 can match nothing, so it would repeat forever; make it consume input, or write it without the *
peg: Num at 4:1 is defined twice, at 4:1 and 9:1; rename one
peg: the label op at 2:19 is given twice in one sequence; a field takes one child: give them different labels, or put the item under * to collect them
```

## The tree

A parse is a flat list of nodes, each an index, so a tree of any depth
is one allocation and owns nothing that points back. That keeps the
ownership checker out of the way and the tree shareable.

```dx fragment
/// A successful parse. Nodes are numbered from 0; the root is the start rule's node.
pub struct Tree { nodes: List[Node] }

pub fn (t: Tree) root() -> size
pub fn (t: Tree) rule(n: size) -> string           // the rule's name
pub fn (t: Tree) label(n: size) -> string          // the label it was given, or ""
pub fn (t: Tree) span(n: size) -> (size, size)     // byte offsets in the input
pub fn (t: Tree) text(n: size, input: string) -> string
pub fn (t: Tree) children(n: size) -> List[size]
pub fn (t: Tree) child(n: size, label: string) -> Option[size]
pub fn (t: Tree) children_labelled(n: size, label: string) -> List[size]
```

**A failed parse** says where, and what would have continued it, as
the farthest position any alternative reached, which is where people
look for the mistake:

```
peg: 1:3: expected [0-9], found "x"
```

The expected set is the literals and classes tried at that position,
as the grammar writes them, and "the end of the input" when the parse
could have stopped there; what a look-ahead tries is not in it. Rule
names are not in it: a rule tried at the position is reported by the
literals and classes it tried.

## The machine

`compile` turns the grammar into instructions in the style of LPeg's
parsing machine: `Char`, `Set`, `Any`, `Choice`, `Commit`, `Fail`,
`Call`, `Return`, `Open` and `Close` for nodes. A parse runs them over
the input with an explicit stack of backtrack entries and calls, so no
grammar and no input can overflow the task's stack, as in `std/regex`.

- **Depth**: the stack holds at most `max_depth` calls (an argument
  of `parse`, 10 000 by default), and a deeper input is a
  `ParseError.TooDeep` that says so.
- **Work**: a parse runs at most `max_steps` instructions (by default
  1000 times the input's length plus 100 000), so a grammar that
  backtracks badly on some input gives an error, not a hang. A
  service that parses what strangers send keeps the default; a test of
  a grammar can lift it.
- **Memoization** (packrat) makes every PEG parse linear, at a memory
  cost of rules times input length. It is not in step 1; whether the
  rules that need it can be found by the grammar compiler is an open
  question.

Any grammar gives a `Grammar` or an `Error`, and any input a `Tree` or
a `ParseError`, never a panic. That is `std/regex`'s promise, kept.

## Typed trees

Labels are what a decoder needs. Reflection (#8) reads them as it reads
JSON members:

```
Sum  <- _ first:Num (rest:Term)*
Term <- op:('+' / '-') _ num:Num
Num  <- digits:[0-9]+ _
```

```dx fragment
import "peg"

struct Sum {
    first: Num
    rest: List[Term]          // every child labelled rest, in order
}

struct Term {
    op: string                // the text of the child labelled op
    num: Num                  // a field's tag or name is the label: @tag("peg", "num")
}

struct Num { digits: string }

fn Term.decode_peg(t: peg.Tree, n: size, input: string) -> Result[Term, peg.Error] { return peg.from_node(t, n, input) }
fn Num.decode_peg(t: peg.Tree, n: size, input: string) -> Result[Num, peg.Error] { return peg.from_node(t, n, input) }

let sum: Sum = peg.decode[Sum](tree, input)?
```

- A **struct** is decoded from a node: each field from the child with
  the field's label (`f.tag("peg") or f.name`).
- `string` is the child's text, `Option[X]` is `None` when no child has
  the label, `List[X]` is every child with it, in order, and `bool` is
  whether there is one.
- A **nested type** joins in with `peg.Decode`, which asks for
  `fn Self.decode_peg(t: Tree, n: size, input: string) -> Result[Self, Error]`,
  written as one line that calls `peg.from_node` (a struct) or
  `peg.from_choice` (an enum), as `json.Decode` calls `from_value`.
- An **enum** is decoded from a node whose rule is a choice of labelled
  alternatives, `Stmt <- Let:LetStmt / Return:ReturnStmt`: the label of
  the child is the variant's name, and its payload is decoded from that
  child as a struct is.
- A label the grammar does not have, or a node whose rule is not what
  the field's type wants, is a `peg.Error.Mismatch` naming the path
  (`"rest[1].op"`), as `json` names its own.

There are no actions in the grammar: a semantic action is a function
over the typed tree, written in deoxlang, checked where it is written.
Code that wants no AST at all walks the `Tree`.

## Grammars at build time

With `const` (#9, step 2) and strings and lists in the evaluator (#9,
step 5), the grammar is compiled while the program is built:

```dx fragment
@embed("sum.peg") let sum_grammar: string
const sum = peg.must(sum_grammar)       // must panics with compile's message; a panic in a const is a build error
```

```
app/sum.dx:2:13: sum is not a constant: its evaluation traps: it panics: peg: Sum at 2:23 calls Nmu, which is not defined; did you mean Num?; ...
```

- The compiled `Grammar` is static data: in ROM on firmware, and no
  start-up cost anywhere.
- The same const can check the types against the grammar:
  `const _ = peg.check[Sum](sum, "Sum")` walks `fields[Sum]` and the
  grammar together and panics on a field whose label the rule does not
  give, so a mismatch between the grammar file and the AST types is
  a build error. The evaluator already binds type parameters and
  unrolls `fields[T]` loops (#9 step 1).
- Nothing in `std/peg` is written for this. That is the point of #9:
  the parser of a little language is the function that checks its
  text at build time. `regex`, a SQL dialect or a template language
  gets the same, which is the `regex!` and `sqlx::query!` row of the
  table above.

## Cost

- **Language**: nothing. No syntax, no attribute, no command.
- **Library**: one package, deoxlang only, about the size of
  `std/regex` (900 lines), plus the reflective decoder.
- **Speed**: a machine interpreting instructions is slower than a
  hand-written recursive descent parser, by the factor LPeg shows
  against hand-written C (a few times). Step 5 measures it against
  `std/encoding/json`'s parser on the same documents. A program for
  which that matters writes its parser by hand, as `json` does.

## Alternatives not taken

- **LALR or GLR tables.** Linear time and left recursion, but a lexer
  apart, conflicts as errors, and a tree that is the algorithm's shape
  rather than the grammar's. The machine could be given an LR mode
  later from the same grammar notation; nothing so far needs it.
- **A generator that writes deoxlang** (`deox peg gen`). Generated text
  in the tree, a second artefact to keep in step with the grammar, and
  the drift consteval exists to remove.
- **Combinators** (`peg.seq(a, b)`, `peg.many(p)`). Possible today, with
  closures, and typed. But the grammar can no longer be read as one,
  checked for left recursion, or compiled at build time, since a
  closure is not a constant (#9).
- **Grammar as types**: deriving the grammar from the AST types and
  tags, as rust-sitter does. It puts the syntax in strings on fields,
  scattered across declarations, and needs a tag on variants, which
  `@tag` does not take. The grammar file plus `peg.check[T]` gives the
  same guarantee with the grammar in one place.
- **Macros.** Above.

## How it would be built

Each step is one pull request.

1. **`std/peg`: the grammar, the compiler and the machine.** Parse the
   notation above, refuse an undefined rule, a rule defined twice,
   left recursion, a repetition of what can match nothing and a label
   given twice in a sequence, each with its fix; compile to the
   instructions; run them with an explicit stack, `max_depth` and
   `max_steps`; build the flat `Tree` with labels and silent `_` rules;
   report a failed parse at the farthest position with what was
   expected. Files: `std/peg/peg.dx`, `std/peg/peg_test.dx`; SPEC §8.2
   and the README list the package. Test: a grammar per form of the
   table, each matching and failing where it should; every refusal,
   with its message; a grammar for JSON whose trees agree with
   `std/encoding/json` on its test documents; a nesting deeper than
   `max_depth` and a grammar that backtracks exponentially, each an
   error and not a crash; the expected-set message on a few wrong
   inputs.

   *Done.* `std/peg` is deoxlang only, with no builtin. `compile` parses
   the notation, with a grammar nested at most `max_nesting` (64) deep
   through parentheses and stacked repetitions, so that its recursive
   parser, checks and compiler stay on a task's stack. It then refuses,
   in this order, a rule called and not defined (suggesting a name
   within two edits), a label given twice in one sequence (through
   nested sequences and `?`, not through a choice or a repetition), a
   `*` or `+` over what can match nothing (nullability computed to a
   fixed point over the rules), and left recursion, found by a search
   over the rules each one can call before consuming and reported with
   the path, `A calls B, which calls C, which calls A`. A rule defined
   twice, an empty alternative, an unknown escape and an unclosed
   literal, class or parenthesis are refused while parsing. Every
   message names the place as `line:col` and the edit.

   The instructions are LPeg's: `Choice`, `Commit`, `PartialCommit`
   for loops, `BackCommit` and `FailTwice` for `&` and `!`, `Call` and
   `Ret`, and `Open` and `Close`, which append to a log of events that
   a backtrack truncates. The tree is built from the log once the
   parse succeeds, so an alternative that failed leaves no node. A
   `Quiet` instruction inside a look-ahead keeps its failures out of
   the expected set, and the backtrack entry restores it. The program
   starts by calling the first rule inside a node of its own, so the
   root exists even when that rule is silent, and ends with `!.`.
   `Grammar` holds no `Map`, no closure and no pointer into itself:
   lists of instructions, rule names, labels, classes and messages, so
   that step 3 can freeze it. `Tree` is a list of nodes with children
   as indices, with `root`, `len`, `rule`, `label`, `span`, `text`,
   `children`, `child`, `children_labelled` and `dump`, an indented
   text form the tests compare.

   The tests are in `std/peg/peg_test.dx`, run by `TestStdPackages`:
   each form of the table, matching and failing; every refusal, word for
   word; expected sets, positions over lines, and look-ahead kept out;
   a grammar nested a hundred deep, refused, a parse past `max_depth`
   (given, and the default against 200 000 open parentheses), and a
   grammar that backtracks exponentially stopped by the default budget;
   a JSON grammar that accepts and refuses what `std/encoding/json`
   does on eighteen documents and makes a `Value` node for each value
   `json.parse` finds; and one grammar shared by four tasks. On a
   document of 1.1 MB, 20 000 objects, the JSON grammar takes 2.7 s
   where `json.parse` takes 0.6 s, four and a half times: step 5's
   measurement starts from there.
2. **Typed trees.** `peg.decode[T]`, `peg.Decode`, enums from labelled
   choices, `Mismatch` with its path. Files: `std/peg/typed.dx` and
   its test. Test: a small language's AST decoded from its grammar;
   every field kind; each mismatch named; under both backends.

   *Done.* `std/peg/typed.dx` has `decode[T]` (the root), `from_node[T]`
   (a struct from any node) and `from_choice[T]` (an enum), over one
   bound, `string | bool | Decode | Option[string] | List[string] |
   Option[E: Decode] | List[E: Decode]`, and the `Decode` interface. A
   field reads the children labelled with `f.tag("peg") or f.name`; a
   tag of `"-"` gives it none, so only an Option, a List or a bool can
   be left out. An enum's variant is the first child whose label is a
   variant's name. Its named payload fields read that child's labelled
   children, and an unnamed one, `Let(LetStmt)`, the child itself, so
   that a choice of rules decodes into the rules' own types; a variant
   with no payload needs the label alone. `Error` gained
   `Mismatch(path, msg)`, printed `peg: PATH MSG`, with three messages:
   a missing child ("label one in the grammar, c:..., or make the field
   an Option"), a child given more times than an Option or a single
   field takes ("make it a List"), and a node with none of an enum's
   labels, which lists them as the alternatives to write. The path runs
   through list indices and variants, `body[1].Let.name`.

   Two things the sketch did not say. A label on a repetition or an
   option labels that expression, one node even when it matched
   nothing (step 1's tree), so a list is written `(rest:Term)*` and a
   flag `(mutable:'mut')?`; the module comment says so. And the tree
   does not hold the grammar, so a node whose rule is not the one a
   type wants is found only through the labels it lacks: checking the
   types against the grammar itself is `peg.check[T]`, step 3.

   The tests are in `std/peg/typed_test.dx`: a language of `let`,
   `print` and `skip` with sums, negation and groups, whose AST uses
   every field kind and every payload form, decoded and written back;
   absent children as empty Options, Lists and `false`; and each
   mismatch, word for word, at the root, in a list and in a variant.
   They pass under `deox test` and `deox test -backend=llvm`.
3. **Grammars at build time.** `peg.must`, `peg.check[T]`, and the
   gaps the evaluator shows when it runs `compile` (it needs #9 steps
   2 and 5, `const` and the compile-time heap). Test: a grammar
   compiled by a `const` is static data and gives the trees the
   run-time one gives; a grammar error and a type mismatch, each a
   build error with its message, held in `internal/checker/testdata`.

   *Done.* `compile` runs in the evaluator unchanged. What it asked of
   the evaluator was `?` (an `Err` converted as the checker said, lifted
   into a variant or kept; boxing into `Error` is refused), `or`, a
   variant whose payload is `()` written without it (`return Ok`), a
   `match`, `if let` and `while let` through a `ref` to an enum, and
   struct patterns, in a `let` and in a match. `check[T]` asked for
   compile-time reflection: fields and variants loops run once per
   field or variant of the type bound in the frame, binding the
   field's type parameter as cgen does, with `f.name`, `f.index`,
   `f.tag(KEY)`, `f.get(v)`, `v.name`, `v.index` and `match type
   f.type` (`internal/checker/evalreflect.go`; a loop over a variant's
   fields and a literal a loop fills are left for later and say so).
   A `panic` in a `const` now gives its message whatever computes it,
   `e.message()` here, where it gave it only for a literal. And
   `const _ = expr` is evaluated, where it was skipped: it names
   nothing and is never emitted, and its trap reads "this check at
   build time fails: it panics: MSG".

   `peg.must` is `compile` or a panic with its message. A `Grammar`
   keeps, for each rule, the labels its node's children can have and
   how many times, from none to more than one, computed from the rule
   at `compile` (a silent rule's labels are its caller's; one reached
   from itself repeats them). `check[T](g, rule)` panics on a field of
   T whose label the rule never gives ("label one in the grammar"),
   gives more than once when the field takes one ("make the field a
   List"), or may leave out when it takes exactly one ("make the field
   an Option"), and on a rule the grammar does not have;
   `check_choice[T]` on a variant whose name labels no alternative.
   Each returns `true`, so that `const _ = peg.check[T](g, "Rule")` has
   a value. A field that only the grammar can say the shape of, a
   nested type from the rule its label calls, is checked by a `check`
   of its own against that rule; `check` cannot follow it, since
   `Decode` is not a fields bound. As for `decode`, only the fields
   `peg` can see are checked, so the AST's fields are `pub` outside the
   package.

   Compiling the JSON grammar of step 1 takes between 100 000 and
   300 000 steps of the evaluator's budget of a hundred million.

   Tests: `internal/checker/testdata/ok/evalreflect.dx` computes a
   summary through each new form of the evaluator and prints it next
   to the same computation at run time; `evalpeg.dx` declares
   `const sums = peg.must(...)` and `const _ = peg.check[...]` for its
   three types, and parses five inputs with it and with the grammar
   compiled at run time, trees and errors alike. Both run under both
   backends (`TestPrograms`, `TestLLVMBackend`), and `TestStaticData`
   checks that `at_build` and `sums` are static data, not computed at
   start-up. `testdata/err/pegconst.dx` holds a grammar error in a
   `const`, each of `check`'s refusals and `check_choice`'s, word for
   word. In `std/peg`, the JSON grammar compiled by a `const` parses
   as the run-time one, and `typed_test.dx` checks each of its types
   against its rule with a `const _`.
4. **Expressions.** A form for binary operators by precedence, the
   place left recursion is wanted:
   `Expr <- %prec(Atom; '||'; '&&'; '==' '!='; '+' '-'; '*' '/' '%'; right '**')`,
   compiled to precedence climbing, with a node per operator that
   `decode` reads as `left`, `op`, `right`. Test: deoxlang's own
   precedence table (SYNTAX.md §14) as a grammar, against the
   compiler's parse of the same expressions.

   *Done.* `%prec(Operand; ops; ops...)` is a primary expression of
   the notation: the operand, then after each `;` a level of
   operators, loosest first, each an item tried in the order written; a
   level that starts with the word `right` associates right. Each level
   compiles to a routine of its own, numbered after the rules and
   jumped over where the form is written: the operand (the next level's
   routine, or the operand itself for the tightest), then a loop of an
   operator and a right operand, or for a right level one operator and
   a call of the level itself. That is precedence climbing written as
   PEG, with ordered choice and backtracking unchanged. Three
   instructions build the node per operator: `Mark` remembers where a
   level's left operand starts in the log, `Wrap`, once the operator
   after it matches, makes what the log holds since then a node, and
   `Unmark` drops the place. The tree is built from the log as before,
   a `Wrap` moving the parent's newest children under a node of their
   own, so a left operand is numbered after the nodes inside it.

   An operator applied is a node of the rule the form is in, whose
   children are labelled `left`, `op` and `right`, each operand a node
   of that rule too, and a node with no operator holds the operand's own
   nodes: `1 - 2 + 3` gives the tree the left-recursive
   `E <- left:E op:'-' right:E / Operand` would give, which is what
   the form stands in for. Spacing belongs to the operand, so that `op`
   is the operator's text. `compile` refuses an operand or an operator
   that can match nothing (the loop would not end), a literal operator
   that one before it in its level starts (`'<'` before `'<='`, which
   then never matches: "write '<=' first"), and a literal operator
   given twice, in one level or two; a `%prec` with no level, an empty
   level, a form other than `%prec` and an unclosed one are refused
   while parsing. Left recursion through the operand is the error it
   always was, and `check` sees the labels `left`, `op` and `right` as
   ones a node of the rule may have.

   One thing the sketch did not say. `decode` cannot read the
   operator's node on its own: an AST holds its operands behind a
   `ref`, and `decode` makes no `ref`. So `from_binary[E]` gives an
   operator's node as `(E, string, E)`, the operands decoded as `E`,
   or `None` for a node with no operator, and `E.decode_peg` is two
   lines written by hand around it (the module comment of `typed.dx`
   shows them).

   The tests are in `std/peg/prec_test.dx`. SYNTAX.md §14's binary
   levels, from `||` to a right `**`, with unary `-`, `!` and `~` and
   groups in the operand, are a grammar compiled by a `const`, and
   twenty-one expressions are evaluated from its trees and by the test
   itself, as the compiler parsed them, and must agree: shifts and `&`
   at the level of `*`, `|` and `^` at that of `+`, comparisons that
   associate left, and the rest. The range and fallback levels are left
   out, since neither combines with numbers. There is also each
   association, as a tree, and the expected set when an operator has
   no right operand; an AST decoded through `from_binary`, with
   `check_choice` on its operands at build time; and each refusal, word
   for word. They pass under `deox test` and `deox test -backend=llvm`.
5. **The proof, and the measurement.** An example under `examples/`:
   a small language with its grammar, typed AST and evaluator, run by
   `TestPrograms`; and a benchmark of `std/peg`'s JSON grammar against
   `std/encoding/json` on the same documents, recorded here. Whether
   memoization is needed, and for which rules, is decided from it.

   *Done.* `examples/mini.dx` is a language of `let`, assignment,
   `print`, `if`/`else` and `while` over integers, booleans and
   strings, with deoxlang's operators from `||` to `*` through
   `%prec` and unary `-` and `!`. Its grammar is a `const`, compiled
   while the example is built, and a `const _ = peg.check...` holds
   each AST type to its rule. `decode` makes the AST, with
   `from_binary` for the operators, and an evaluator walks it under a
   budget of statements. It runs a program (the primes below 30, a few
   expressions, strings joined) and six broken ones: a syntax error
   reported with its expected set, a name defined twice, a name not
   defined, an operand of the wrong type, a loop that does not end, and
   a division by zero. `TestPrograms` and `TestLLVMBackend` run it, and
   `docs/implementation.md` lists it with the other parsers.

   The benchmark is two `@bench` functions in `std/peg/peg_test.dx`
   (`deox test -bench std/peg`). Each parses one document of 20 000
   objects, 1.6 MB, best of three runs, on an AMD Ryzen AI Max+ 395
   with clang 23:

   | backend | `json.parse` | the JSON grammar | ratio |
   |---|---:|---:|---:|
   | C | 25.8 ms | 116.2 ms | 4.5 |
   | LLVM | 21.3 ms | 73.6 ms | 3.5 |

   That is the factor step 1 found (4.5 on another machine and
   document) and the one the sketch expected of a parsing machine. The
   parse takes 7 instructions of the machine per byte, and the
   instructions per byte stay the same from 800 bytes to 1.6 MB. They
   stay the same for `%prec` expressions too, about 11 a byte in a flat
   sum of products and about 50 per level of nested parentheses through
   six levels, from 2 to 1 000 levels deep. Nothing backtracks over
   more than a token. So memoization is not added: none of these
   grammars has a rule a choice retries at the same position over more
   than a few bytes, and the budget of steps already turns the grammars
   that would (exponential backtracking, step 1's test) into an error.
   `a_parse_takes_steps_in_proportion_to_its_input` holds the steps
   per byte to those bounds, so that a change that makes the machine
   backtrack more fails a test. Spacing was no trouble in the example:
   `_` after each token, and `__` where a keyword needs a space, read
   as plainly as an implicit rule would, so that question stays closed.

## Open questions

- **Memoization.** Full packrat makes time linear and memory rules
  times input. Memoizing only rules that a choice can retry at the same
  position, found by the grammar compiler, may give most of it for
  little. Step 5 measured and added nothing: the grammars here take a
  constant number of steps a byte. A grammar that shows the need
  reopens it.
- **Spacing.** Every token rule ends with `_` in the examples. pest
  inserts an implicit `WHITESPACE` between items of rules it marks;
  that saves typing and costs a rule that acts at a distance. Left
  out: step 5's example did not need it.
- **Error recovery.** A compiler wants more than the first error, and
  an editor wants a tree for broken input. Labelled failures with
  recovery expressions (Medeiros and Mascarenhas) fit PEG; tree-sitter
  is the answer for editors today.
- **Runes.** Matching is over bytes, like `std/regex`. A class of
  Unicode categories (`\p{L}`) would come from `std/unicode`'s tables,
  for both packages at once.
- **The language server.** A `const` grammar is checked when it is
  evaluated; whether `deox lsp` shows a grammar's errors on edit is
  #9's question, not this one.
