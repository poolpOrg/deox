# A reference for agents: a design sketch

Status: a sketch, being built step by step. Steps 1 to 3 are done,
step 4 but for its first baseline, and step 6 is begun; the paid runs
are postponed;
their *Done* paragraphs say what was built and how it is tested. It is
written to find out whether deox can keep one of the promises of
SPEC §1, goal 5, "a single reference document that fits in a context
window", in a form that cannot drift from the language and whose
usefulness is measured rather than assumed. Issue #68.

Issue: [#68](https://github.com/poolpOrg/deox/issues/68).

## Why

An agent that writes deox has never seen it. Today it is pointed at
SPEC.md (some 280 KB, seventy thousand tokens), SYNTAX.md (63 KB, sixteen
thousand), the tutorial and the library's sources, and it reads what it
guesses it needs. Most of what it reads is not what it needs: SPEC
explains why a rule exists and how it is built, SYNTAX decides how it is
spelled among alternatives, and the tutorial teaches in order. None is
the page a programmer keeps open beside the editor.

Two things go wrong. The agent spends its context, and its user's money,
reading prose that does not change what it writes. And it fills the
gaps from the languages it knows: it writes Go's `:=`, Rust's `<T>`,
`&mut x` at a declaration, `fmt.Println`, `Vec`, `unwrap()` on a `Map`
lookup, `impl` blocks. Each is a checker error and a turn spent on it.
The checker's errors are written as instructions (goal 5), which bounds
the cost of a guess, but a guess that is never made costs nothing.

Other projects keep such a page: Zig's language reference is one
file, and many libraries now ship an `llms.txt` for models. Such a
page is usually written once, while the language moves, and nobody
measures whether a model given the page writes better code than a
model given nothing.

The agent-efficiency eval (docs/eval/agent-cdc.md, being written by a
sibling session) ports a real Go library to deox, Go and Rust and
counts tokens, turns and errors. It answers "how much does writing
deox cost an agent today", on one large task. This sketch is the
other half: a small, fixed context, and many small tasks, run often
enough to catch a regression.

## The idea

One file, `docs/reference.md`, under a fixed budget of about fifteen
thousand tokens, that covers:

1. **Syntax**, as a list of forms with one example each: declarations,
   `let` and `let mut`, functions, parameter modes, structs, enums and
   methods, interfaces and generics, control flow, `match` and
   patterns, closures, attributes, interpolation, operators and their
   precedence. Every keyword and every attribute appears.
2. **The type system** in the terms an agent needs to write code that
   checks: the number types and what converts implicitly (nothing
   between numbers), `int` for lengths and indices, `string`, which
   grows when it is `mut`, `Option` and `Result`, ownership in three sentences (a
   value has one owner, a parameter borrows unless it says `mut` or
   `move`, `&x` at the call site lends mutably), `ref T` handles, and
   what the checker refuses that Rust or Go would accept.
3. **Errors**: `Result`, `?`, the `Error` interface and context, why a dropped
   result is an error, `panic`, `onexit` and `with`.
4. **Concurrency**: task scopes and task groups, channels, `select`.
5. **The library agents reach for**: the prelude's collections and
   iterators, `strings`, `os`, `io`, `path`, `flag`, `time`,
   `encoding/json`, `net/http`, `task`, and the test framework.
6. **Mistakes from other languages**: a table of what an agent writes
   from Go, Rust, Python or C, and what it is in deox, with the
   checker's error for each.
7. **The toolchain**: `deox check`, `build`, `test`, `fmt`, `doc`, the
   module file, and which command to run when.

It is a reference, not a tutorial: no motivation, no history, no
alternatives, no implementation. Where a rule needs its reason to be
applied correctly, the reason is one sentence and a pointer to the
section of SPEC or SYNTAX that gives it in full.

### Generated where it can be, checked where it cannot

The file is written by hand where it is prose and generated where the
tree already holds the answer. Nothing in it is trusted to stay right
by itself:

- **Code samples compile.** Every `dx` block is tied to a file under
  `docs/reference/code/` with the markers internal/tutorial already
  reads (`file=`, `part=`, `fails=` with the error the checker prints,
  `output=`). `go test ./internal/tutorial` checks them, and `-update`
  rewrites the shown errors and outputs, as it does for the tutorial.
  So the mistakes table shows the real error, and a reworded error
  changes the page.
- **The library section is generated.** It holds, per package, a
  marker, `<!-- std strings -->`, and under it the signatures and the
  first sentence of each doc comment, written by `deox doc -brief
  strings split join ...`. The names a block shows are its package's
  line in docs/reference/library.txt,

  ```
  strings: split join trim_space starts_with index parse_int
  ```

  kept beside the page so that the page, which agents read raw, does
  not pay for every name twice. The test
  regenerates every such block and fails on a difference; `-update`
  writes it. A declaration that is renamed or removed fails the test
  by name. Which names are shown is a choice made by hand, because
  showing all of them would cost the budget several times over
  (`deox doc` prints 45 KB of signatures for these packages alone).
- **The closed sets are complete.** Every keyword of
  internal/token and every attribute of the checker's `attrKinds`
  appears in
  the page, in a code span; a new keyword or attribute fails the test
  until the page names it. The same holds for the operators of SYNTAX
  §14's table.
- **Pointers resolve.** A pointer of the form `SPEC §2.9` or
  `SYNTAX §14` names a heading that exists.
- **The budget holds.** The test fails when the page passes its byte
  budget. Bytes stand in for tokens because the module has no
  dependencies and no tokenizer; the ratio is measured with the
  API's token counter (see "Measuring"), and the budget is set at
  fifteen thousand tokens at that ratio.

What cannot be checked mechanically is whether the prose states a rule
correctly. That is what the eval is for.

### The eval

A fixed set of small tasks, each solved by a model given only the
reference as context, graded by a program:

- **A task** is a directory under `internal/refeval/tasks/`: a
  `task.md` that says what to write in a few sentences (a function, a
  small package, a command), a grader (a `_test.dx` file the agent
  does not see, or cases of input and expected output), and a
  `solution/` written by hand that passes the grader. The Go test of
  internal/refeval builds every solution against its grader in an
  ordinary `go test`, with no model, so a task cannot be impossible
  and a grader cannot drift from the language.
- **Thirty tasks or so**, each a few minutes for a model, chosen to
  cover the page's sections and the mistakes the CDC eval records: a
  word count over a file, a JSON round trip, a generic stack, an enum
  and a match, an error type with context, a parser that borrows from
  its input, a worker pool on channels, a task scope with a deadline,
  an HTTP handler, a CLI with flags, a table-driven test. None is a
  port of something an agent may have memorised in another language
  line by line.
- **Two modes.** *One shot*: the model writes the files from the
  reference and the task, and they are graded; this measures the page
  alone. *With the compiler*: the model may run `deox check`, `deox
  test` and `deox fmt` on its files, up to a fixed number of turns;
  this measures the page and the errors together, which is how agents
  are used. The model never sees SPEC, SYNTAX, the tutorial or `std/`.
- **What is recorded** per task and mode: pass or fail, input and
  output tokens, turns, and the checker errors met, by code. Per run:
  the pass rate, the tokens, the model, the commit, and the page's
  token count.
- **A drop fails the run.** The results of a run are compared with a
  baseline committed beside the tasks. Models are not deterministic,
  so each task runs three times and a task passes at two of three; the
  run fails when fewer tasks pass than the baseline less a margin of
  two, or when the tokens grow by more than a fifth. A run that does
  better is reported, and the baseline is raised by a commit, not by
  the run.
- **The runner** is a Go program, `go run ./internal/refeval`, that
  talks to the Messages API over net/http, so the module keeps no
  dependencies. It needs an API key in the environment and skips,
  saying so, without one. It writes a JSON report and a short table.

The eval measures the page, so it is also how the page is written: a
section that no task needs is a candidate to cut, a task that fails
in every run names a section to write.

### Measuring

The page's token count is measured with the API's token-counting
endpoint by the runner at each run, and written to the report. The byte
budget of the test is the cheap, offline proxy for it.

## What the checker says

Nothing new: this changes no rule of the language. The mistakes table
shows the checker's existing errors, and where a common mistake has an
error that is not an instruction with its fix (goal 5), the page's test
does not hide it: the mistakes table shows it as it is, and an issue is
filed for the error. The eval's record of errors met, by code, is the
list of errors worth improving first.

## Alternatives not taken

- **SYNTAX.md as the reference.** It is close to the size and is
  already "how it is spelled", but it decides among alternatives, keeps
  its open questions, and says nothing of the library or of the type
  rules an agent breaks most. Cutting it down would lose what it is
  for.
- **Generating the whole page from SPEC and SYNTAX.** Neither is
  written to be excerpted: a rule's statement and its reasons are in
  one paragraph. Markers around excerpts would constrain how those
  documents are written, for a gain the checks above already give.
- **`llms.txt` that points at the full documents.** It is an index; the
  agent still reads seventy thousand tokens to find a rule.
- **The eval on every push.** CI's minutes are billed and the model's
  tokens more so (CONTRIBUTING, "Continuous integration"); a weekly run
  and one on request catch a regression within a week, which is enough
  for a document.

## How it would be built

Each step stands alone, with its own test:

1. **The page, by hand, and its offline checks.** docs/reference.md
   with sections 1 to 4, 6 and 7 above, every sample a file under
   docs/reference/code/, and the library section written by hand for
   now. In internal/tutorial: `TestReferenceBudget` (the byte budget),
   `TestReferenceClosedSets` (every keyword and attribute named) and
   `TestReferencePointers` (every `SPEC §` and `SYNTAX §` resolves).
   Test: those three, and the existing block checks over the new
   samples, including `fails=` blocks for the mistakes table.

   *Done.* docs/reference.md is some 31 KB, sections 1 to 9: a
   program that shows the syntax, types and ownership, collections,
   errors, concurrency, the library by hand, modules and tests, unsafe
   code and C, and seventeen mistakes from other languages, each a
   program under docs/reference/code/mistakes/ shown with what the
   compiler prints. The tests are in internal/tutorial/reference_test.go;
   the keywords come from `token.Words` and the attributes from
   `checker.Attributes`, both new, less `@builtin`, `@shareable` and
   `@copyable`, which only the library writes. The budget is 52,000
   bytes, fifteen thousand tokens at 3.5 bytes a token, a ratio not yet
   measured: step 4 measures it. TestBlocks no longer asks the formatter
   about a program a page shows failing, since some of the mistakes do
   not parse. Nine of the seventeen errors are not instructions yet:
   `x := 1`, `List<int>()`, an `impl` block, `|x| x * 2`, `c ? a : b`,
   a C `for`, `fmt.Println`, `.unwrap()` and an `int` index each get a
   parse or type error that does not say what to write.
2. **`deox doc -brief` and the generated library section.** A flag that
   prints, for the names given, the signature and the first sentence of
   the doc comment, one declaration a line; the markers above, and the
   test that regenerates them. Test: internal/doc's tests of the brief
   form (a function, a method, a type with its methods, a name that
   does not exist); internal/tutorial fails on a stale block and on a
   removed name.

   *Done.* `deox doc -brief PATH NAME...` prints each name on one line:
   the signature without its `pub` and attributes, then the first
   sentence of its doc comment as a `//` comment, a type followed by its
   methods indented. A name the package does not declare is an error
   that names every such name, and nothing is printed. The first
   sentence ends at the first period that ends a word and is followed
   by a space, so the `.` and `..` of a sentence about directories do
   not end it; with none, it is the first paragraph. The library section
   of docs/reference.md is now twelve markers, `<!-- std PKG: NAME... -->`
   then (the lists moved to docs/reference/library.txt later, which
   won back 1,440 bytes of the page), each over the block `deox doc
   -brief` writes: 153 declarations of the
   prelude, strings, os, io, path, flag, time, encoding/json, net/http,
   task, sync and math, chosen from the hand-written table they replace,
   by method (`List.push`) rather than by type, as a type brings all its
   methods. The page grew from 31 KB to 47 KB of its 52,000-byte budget:
   a signature with its sentence is some three times what the table
   gave a name, and step 6 is where the names no task uses are cut.
   Field names are not shown (`Response.body` is a field, so the brief
   form has no line for it), and json's `encode` and `decode` show their
   whole `fields[...]` bound, 760 bytes. Tests: `TestBrief` and
   `TestFirstSentence` in internal/doc, and the `-brief` cases of
   `TestCommand`; `TestReferenceLibrary` in internal/tutorial
   regenerates every block and fails on a stale one or a removed name,
   `-update` writing them, and `TestReferenceLibraryFails` shows it
   catching both on a page made for it.
3. **The tasks, the graders and the solutions.** internal/refeval with
   its first thirty tasks and `TestSolutions`, which grades every
   solution with no model. Test: `TestSolutions`, and a task whose
   solution is broken on purpose to show the grader fails it.

   *Done.* internal/refeval holds thirty tasks, each a `task.md` that
   gives the signatures to write and the file to write them in, a
   `solution/` and a `grader/` of `_test.dx` files: a generic stack, an
   enum of shapes, a JSON record, a configuration file whose errors are
   an enum, a tokenizer and a calculator, a worker pool on channels, a
   task scope, a race against a deadline, a counter under a mutex, an
   HTTP handler, a command with flags, an LRU cache, a tree of `ref
   mut` nodes, an iterator of one's own, operators on a vector type,
   units as distinct types, and others over strings, collections,
   `path`, `os` and the heap and deque. A grader is always a set of
   tests, so a command is graded through a `run` function its `main`
   calls; cases of input and output were not needed. A solution is
   graded by putting its files and the grader's in one package and
   running `deox test`'s runner over it: it passes when it checks and
   every test passes. The package is a command, for step 4 to grow;
   run bare, it grades the hand-written solutions. Tests:
   `TestSolutions` grades every solution with no model, `TestTasks`
   checks each task's shape (the prompt names every file of the
   solution, which holds no test), and `TestGraderFails` grades a
   solution that is wrong, one that does not check, and files that
   are not a package's, under testdata/, and wants each to fail. The
   tasks are formatted, `go test ./internal/format` holding them to
   it. Writing the solutions met what the page does not say yet, for
   step 6: a `Result` has no `is_err`; `x or 0 == 3` is `x or (0 ==
   3)`, as the table of operators has it, a trap worth a mistake; a generic type's function is `fn Stack[T].new()`, called
   `Stack[int].new()`; a `Duration` from a variable is
   `time.milliseconds(n)`; `v * k` with a scalar calls `scale`, not
   `mul`; an array literal is not a `List`; `m[k] = v` stores its key,
   so a borrowed one needs `.copy()`; and an `OrderedMap` is not walked
   with `for`, though the page offers it as the map to walk in order.
4. **The runner.** `go run ./internal/refeval` in both modes, the JSON
   report, the comparison with the baseline, and the first baseline
   from a run by hand. Test: the runner against a fake API server in
   `go test` (a canned conversation that writes a solution, one that
   writes nonsense, a tool call to `deox check`), so the loop and the
   grading are tested without a key.

   *Built, but for the first baseline.* `go run ./internal/refeval
   -model M` runs every task in both modes, three tries each and four
   at once, writes `refeval-report.json`, prints a line per task, the
   totals and the ten errors met most, and compares the run with
   internal/refeval/baseline.json when there is one, exiting 1 on a
   drop. Without `$ANTHROPIC_API_KEY` it says so and exits 0;
   `$ANTHROPIC_BASE_URL` names another server, and `-solutions` grades
   the hand-written solutions as a bare run did before. The model is
   given the page as its system prompt, under a paragraph that says it
   is all there is, and the task's `task.md` as the first message. Its
   tools are `write_file` in both modes, and `check`, `test` and `fmt`
   with the compiler, run in the process (checker.CheckDir,
   testrun.Run, format.Source) over the package being written; a
   `_test.dx` file it writes runs under `test` and is left out of its
   answer. A try ends when the model answers without a tool call, or
   after 20 calls. The checker's errors have no codes, so the errors
   met are counted by message, numbers written N. The page's tokens
   are counted by the API's `count_tokens` at each run. The client
   retries a 429 or a 5xx five times, waiting what `retry-after` says.
   Tests, in internal/refeval/runner_test.go against an httptest server:
   a conversation that writes the solution and passes, its tokens
   summed; one that writes nonsense and a file outside the package; one
   that calls `check`, reads the error, writes again and passes, with
   `fmt` and `test` on a test of its own; a try cut at its turns, and a
   tool of the other mode refused; the retries; the comparison's
   margins; and the whole command over a task, its report, and a
   baseline it drops below. There is no baseline yet: it is a run by
   hand with a key, of a model the open question below leaves to the
   author, and the runner has never talked to the real API.
5. **The run in CI.** A job in a weekly workflow, as platforms.yml is,
   and on request, with the key as a secret; it uploads the report and
   fails on a drop. scripts/test.sh names the job.
6. **What the evals find.** The findings of the CDC eval and of the
   first runs, folded into the page: the mistakes table from the errors
   met, sections cut that no task needs. This step repeats as long as
   the page is kept.

   *Begun, with no run yet.* The findings of step 3 are on the page:
   six mistakes more, each a program and its error (`or` binding
   loosest, `is_err` on a `Result`, a generic type's function, an array
   literal as a `List`, a borrowed map key, a `Duration` from a
   number), and a sentence on walking an `OrderedMap` with `each`. The
   page is some 50 KB of its 52. The rest waits for the CDC eval to
   land and for the first runs, which the open question below
   postpones: the author chose not to run them for now.

## Open questions

- **Which model, whose key, how often.** The eval costs tokens on every
  run: thirty tasks, two modes, three tries, at some thousands of
  tokens each, is a few million tokens a week. Which model or models to
  hold the page to, under whose account, and whether weekly is the
  right rate are the author's to decide. This blocks step 5, and the
  first baseline of step 4.
- **Does the page replace SYNTAX.md as "the single reference
  document"** of SPEC §1 and SYNTAX §1? If so, those sentences should
  name it, and README should point agents at it first. The sketch
  assumes yes, and leaves the sentences to the step that lands the
  page.
- **The page's name and place.** `docs/reference.md` sits with the
  other pages and is checked by the same test. A file at the root,
  beside SPEC and SYNTAX, would be found first by an agent listing the
  repository, but the root's Markdown is read by the long suites
  (CONTRIBUTING) and is not on the prose-only list. `AGENTS.md` is the
  name tools look for, but by convention it tells an agent how to work
  *on* a repository, not how to write the language.
- **Tasks an agent cannot have seen.** The tasks live in the
  repository; once it is public they may enter a training corpus. A
  held-out set kept outside the repository, as the CDC eval does with
  its cases, would keep the measure honest, at the cost of a second
  place to keep.
- **Where the eval's code lives.** The CDC eval keeps its harness in
  scripts/eval/ as shell scripts around the `claude` command. This
  sketch's runner is a Go package so that its loop is tested offline;
  whether the two should share a home and a report format is better
  decided once the CDC eval has landed.
