# A course with graded exercises: a design sketch

Status: done. Every step of "How it would be built" is done:
docs/course/ holds the course's README and its twelve chapters with
forty-five exercises, which internal/tutorial checks, `deox web -test`
runs a package's tests in a page, the playground opens an exercise and
runs its tests, `deox test -json` grades a class, and the persona
page's teacher has the course. What it has not had is a class.
The page finds out what a teacher needs in order to hand
out a deox course: chapters to read, exercises whose tests a student
runs with `deox test`, each opening in the playground, all of it kept
working by the same checks that keep the tutorial working.

Issue: [#739](https://github.com/poolpOrg/deox/issues/739).

It builds on docs/tutorial/, which teaches the language, on
internal/tutorial, which compiles and runs every block the tutorial
shows, on `deox test` (SPEC.md, "Tests"), and on the playground
([#468](https://github.com/poolpOrg/deox/issues/468)), whose
tutorial programs already open from the page that shows them.

## Why

The persona page lists teachers with a "Not yet": a textbook or graded
exercises (htdocs/personas.html, `#job-teacher`). A teacher who picks a
language for a course needs more than a tutorial:

- **Exercises with a verdict.** A student should know whether an answer
  is right without waiting for the teacher, and the teacher should be
  able to grade forty answers without reading forty programs first.
- **Nothing to install on the first day.** A lab of student machines
  is the hardest part of a first week. The playground runs a program
  in the browser; it has to run an exercise's tests too.
- **Material that does not rot.** deox still changes (#608 renames
  types and spellings). A course whose exercises stop compiling after
  a release is worse than none. The tutorial solved this by testing
  every block; the course has to be tested the same way, solutions
  included.

deox has things a course can lean on that most languages lack:
compiler errors that say what edit fixes them, one formatter with no
options, `deox fix`, and a test runner that runs each test in a process
of its own, so a student's crash fails one test and not the grade.

## The design

### What a course is

A course is a directory of chapters under `docs/course/`, beside the
tutorial and written like it:

```text
docs/course/
  README.md                  the course's plan, for the teacher
  01-values-and-functions.md
  02-...
  code/
    01_greet/                one exercise: a package of its own
      greet.dx               the starter the student edits
      greet_test.dx          the grader: the tests the student runs
      solution/greet.dx      the teacher's answer, which passes them
```

- **A chapter** is a Markdown page: a short lesson that points to the
  tutorial's chapter for the full story, worked examples tied to files
  as the tutorial's are (`file=`, `part=`, `output=`), then its
  exercises.
- **An exercise** is a package directory under `code/`. The starter
  has the signatures and a `panic("todo")` body where the student
  writes code, so it checks and its tests fail, each saying which
  function is left to write. The grader is an ordinary `_test.dx`
  file. The solution is a directory beside it that holds the same file
  names, written by hand.
- **The page shows an exercise** with a new word on a `dx` fence,
  `exercise=code/01_greet`, which shows the starter. The page
  says what to write in prose; the tests are the precise statement.

### What "graded" means

The grade is the tests that pass, out of the tests there are. `deox
test` already prints one line a test and a total (`ok: 2 passed`).
Each test is one point, and its name says what it checks
(`empty_input_is_zero`), so a student who fails one knows what to fix.
A test that panics fails alone, since each runs in its own process.

Weights, partial credit and style points are left to the teacher, who
owns the grade. The course gives them a total that is the same on
every machine.

The tests a student sees are the tests that grade them. A teacher who
wants tests the class does not see keeps them in a directory of their
own and runs them against each answer. The course does not ship
hidden tests, because they would be in a public repository.

### Grading a class

`deox test DIR/...` runs every package below a directory, so a teacher
who collects answers as `answers/<student>/01_greet/` runs one
command. What is missing is a report a script can read: step 6 adds
`deox test -json`, one object a test (package, test, pass or fail,
time, output when it fails), so a grade sheet is a few lines of any
language.

### In the playground

A student opens an exercise in the playground from its page, edits the
starter, and runs the tests there. Today the playground builds one file
into a program (`deox web` on `main.dx`) and runs it in the page. An
exercise needs three things it lacks:

- **Two files.** The playground holds the starter and its tests in two
  tabs, and sends both. The test file is read-only, so that a student
  cannot pass by editing the grader. Downloading the answer as a file
  stays possible.
- **Tests in the browser.** `deox web -test DIR` builds the package's
  tests into the page. A browser cannot start a process per test, so
  the page runs each test in a fresh instance of the module, which is
  isolated in the same way: a panic ends that instance, not the run.
  It prints what `deox test` prints.
- **An endpoint.** cmd/deox-play takes the two files at `/api/test`
  and returns the module, with the same limits on time, memory and
  output per request as `/api/compile`, and the same cache.

### Keeping it working

internal/tutorial already fails when a block drifts from its file or
when a file no page shows exists. For the course it also checks, under
both backends:

- the solution passes every test of its grader;
- the starter checks, and every one of its tests fails, so a test that
  passes on the starter is caught as one that checks nothing;
- every exercise is shown by a page, and every `exercise=` names an
  exercise.

A #608 step that changes a spelling then fails the course's test in
the PR that makes the change, and `deox fix` updates the starters and
solutions as it updates std.

### The chapters

A first course in programming, in deox, for students who have
written a little code before or none. It follows the tutorial's order
and ends with a project that suits the language: a calculator that
parses, checks and evaluates expressions. That project uses enums with
payloads, an exhaustive `match`, and errors that carry their position.

1. Values, functions and printing.
2. Conditions and loops.
3. Strings and text.
4. Lists and maps.
5. Structs and methods.
6. Enums and `match`.
7. Errors: `T!`, `?` and `or`.
8. Ownership: moves, borrows and `mut`.
9. Interfaces and generics.
10. Tests: writing your own.
11. Tasks and channels.
12. The project: an expression calculator, over three exercises.

Each chapter has three to five exercises, about 45 exercises in all.
Each chapter has a teacher's note in `docs/course/README.md`:
- what it is for and how long it takes;
- the compiler errors students meet there, quoted with their fix;
- one question for discussion.

### Out of scope

- **A learning platform.** No accounts, no submissions and no grade
  storage. The course gives a total per student; a school's own system
  keeps it.
- **Automatic style grading.** `deox fmt -l` already says whether an
  answer is formatted. Anything beyond that is the teacher's judgement.
- **Translations.** The course is written in English, as the rest of
  docs/ is.

## How it would be built

Each step stands alone, with its own test.

1. **The sketch:** this document.

   Test: none; it is prose. `go run ./internal/lists` adds it to the
   table of sketches in docs/README.md.

   *Done.* This page.

2. **The layout and its check.** docs/course/ with its README and
   chapter 1 with two exercises, and the `exercise=` fence word in
   internal/tutorial. Test: internal/tutorial's tests, extended to
   check what "Keeping it working" says under both backends. A broken
   starter, a test that passes on the starter, a solution that fails
   and an exercise no page shows each fail it, each on a copy under
   testdata.

   *Done.* [docs/course/](course/README.md) holds the README, with the
   teacher's note for chapter 1, and chapter 1, whose exercises are
   `01_greet` and `01_clock`. An exercise has one starter file; a
   chapter of several files can widen that when the project needs it.
   The pages show each exercise's tests with `file=` beside its
   starter. TestExercises runs every exercise under the C and LLVM
   backends; TestExerciseChecks runs the same check on a course under
   internal/tutorial/testdata/course, where a starter that does not
   check, a test that passes on the starter, a solution that fails, a
   solution under another file name and an exercise no page shows are
   each reported, and the correct exercise is not.

3. **Tests in a page.** `deox web -test DIR` builds a package's tests
   into a page that runs each in a fresh module instance and prints
   `deox test`'s report. Test: cmd/deox builds the tutorial's
   textkit/slug and a package with a failing and a panicking test, runs
   each page's module under node with the host it writes, and compares
   what it prints with `deox test`'s report, times aside.

   *Done.* `deox web -test DIR` checks the package with its tests and
   builds them into `tests.wasm`, the module `deox test -target
   wasi/wasm32` builds, which lists its tests with `--list` and runs
   one with `--run NAME`. It writes `deox_test.js` beside
   `deox_host.js` and a page. `runTests(wasm, options)` compiles the
   module once and runs each test in an instance of its own, so a
   panic ends that instance and fails one test; the host's `run` now
   takes a compiled module as well as its bytes. The report is
   `deox test`'s, without a panic's backtrace, which a module in a page
   has no means to print. A test that never ends holds the page, which
   has no process to kill; running each instance in a worker would
   lift that, and is left until a course exercise needs it.
   TestWebTests, in cmd/deox, builds the tutorial's textkit/slug and
   testdata/webtests (a passing test, a failing one, and one that
   prints and then panics) under both backends, runs each under node,
   and compares the report with `deox test`'s, times and backtraces
   aside.

4. **Exercises in the playground.** `/api/test` in cmd/deox-play, the
   two tabs and the "Run the tests" button in htdocs/playground.js, and
   the exercises in `examples/index.json` under a kind of their own,
   with a button under each `exercise=` block. Test: deox-play's tests
   post a starter and its tests and get a module, and the cache and the
   limits apply. `scripts/test.sh check-htdocs` passes, and the button
   opens chapter 1's exercises in a browser.

   *Done.* `POST /api/test` in cmd/deox-play takes a package's files as
   JSON, `{"files": {"greet.dx": "...", "greet_test.dx": "..."}}`, and
   answers with the module `deox web -test` builds, or with the
   compiler's errors, which name a file by its name alone. A file has a plain lower-case name that ends in
   `.dx`, a package has at most 8 files and one of them is a
   `_test.dx`, and the body is held to the source limit; the slots, the
   timeout and the cache are `/api/compile`'s, the cache keyed by every
   name and file. The service serves `deox_test.js` and the host it
   imports at `/api/js/VERSION/deox_test.js` and
   `/api/js/VERSION/deox_host.js`, VERSION from the answer's
   `X-Deox-Version` (docs/playground-pages.md, step 3). build.py
   lists each exercise a page shows in `examples/index.json` with the
   kind `exercise`, its starter as `file` and its tests as `tests`, and
   puts "Do this exercise in the playground" under its `exercise=`
   block. The playground opens the starter in the editor and each test
   file in a read-only tab; "Run the tests" posts the starter as edited
   with the tests as they were loaded, runs each test in a fresh
   instance and prints `deox test`'s report. A shared link holds the
   tests with the answer. deox-play's tests post an exercise to a fake
   compiler: a module comes back, a second post is a cache hit, a
   changed file or name is not, a refused build is a 422, a slow one a
   504, and a body that is not an exercise is a 400. The tests were run
   in a browser by hand: chapter 1's starters fail every test and its
   solutions pass them. nginx limits `/api/test` as it limits
   `/api/compile` and `/api/fmt` (deploy/README.md).

5. **The chapters,** in three PRs of four chapters each, every
   exercise with its starter, grader and solution, and the teacher's
   notes. Test: internal/tutorial, as in step 2.

   *Done,* in three parts. *Chapters 2 to 4,* the first: conditions and
   loops, strings and text, lists and maps. Each has a worked example
   whose output the page shows, four exercises, and a teacher's note
   with a compiler error the students meet, shown with the program
   that gets it. With chapter 1 that is fourteen exercises.

   *Chapters 5 to 8 are done,* the second: structs and methods, enums
   and match, errors, and ownership, in the same shape, sixteen
   exercises more. They print with `println`. Chapter 7 teaches
   `Result` with an error enum of the program's own, `?` and `or`,
   and `T?` for an answer that may be absent; the boxed `T!` is left
   to the tutorial. Chapter 8 is who may change what: a borrow, a
   `mut` parameter with its `&`, and a copy; resources and moves are
   left to the tutorial.

   *Chapters 9 to 12 are done,* the third, and the step with them:
   interfaces and generics, tests, tasks and channels, and the
   project, fifteen exercises more and forty-five in all. Chapter 10's
   exercises have the student write a checker, a function that is
   handed an implementation and says whether it works, which the
   grader runs against one that is right and several that are wrong.
   The project is three exercises, the tokens, the tree and the value,
   each starter holding the answers of the ones before it. Its tree
   has one case for the four operations, `Binary(op, left, right,
   at)`: with a case for each, the compiler's code generator did not
   end when this was written.

6. **Grading a class.** `deox test -json` and a page of
   docs/course/README.md that grades a directory of answers. Test:
   internal/testrun holds the JSON of a passing, a failing and a
   panicking test to a golden file, and cmd/deox runs the README's
   command on two answers, one right and one wrong.

   *Done.* `deox test -json DIR` writes one object a line in place of
   the report (SPEC.md, "Tests"): one a test, `Action`, `Package`,
   `Test`, `Elapsed` in seconds and, when it failed, `Output`; then one
   for the package, with no `Test`, which holds the compiler's errors
   when the package does not build. The names are `go test -json`'s.
   `deox test -json DIR/...` writes each package's objects after the
   last one's. The objects are read from the report's own lines by a
   writer, internal/testrun's `JSONWriter`, so that every way the
   tests are run (a process a test, a fuzz function's corpus, the
   simulator, wasmtime, a device) reports the same; the cost is that
   the two formats change together. docs/course/README.md has
   "Grading a class": how to lay a class's answers out, the line a
   student that `deox test answers/...` already writes, and the JSON.
   TestJSON holds the objects of a passing, a failing and a panicking
   test to testdata/json.golden, times and backtraces aside, and
   TestJSONLines reads the report's other shapes. TestGradeAClass, in
   cmd/deox, runs the page's command on three answers to the first
   exercise, the solution, one wrong for two tests of three, and one
   that does not compile, and checks each student's count and that
   nothing but objects is written.

7. **The site.** The persona page's teacher "Not yet" loses graded
   exercises, and a claim links the course. Test: htdocs/check.py and
   `scripts/test.sh check-htdocs`.

   *Done.* htdocs/personas.html's teacher has a line for the course and
   a claim, "A course with graded exercises", with its figures (12
   chapters, 45 exercises) and its sources. The "Not yet" no longer
   names graded exercises; it says what is still true, that there is
   no textbook and that no class has been through the course.

## Open questions

The user was away when this page was written, and asked that each
design question take the recommendation and be listed here for review
(#739, step 1). Each says what this page chose.

- **A course in deox, or a course in programming?** Chosen: a first
  course in programming that uses deox. A course *on* deox for people
  who already program is what the tutorial and the guides from C, Go,
  Rust and Python are.
- **Visible or hidden tests.** Chosen: the grader is visible, and is
  the precise statement of the exercise. Hidden tests would sit in a
  public repository; a teacher keeps their own.
- **One point a test.** Chosen: unweighted, with weights left to the
  teacher. The other choice is a `@test(points: N)` attribute, a
  change to the language for one use.
- **Tests in the browser.** Chosen: a fresh module instance per test,
  which keeps `deox test`'s isolation. Running them all in one
  instance is simpler, but one panic would end the run.
- **Where the exercises live.** Chosen: docs/course/code/, checked by
  internal/tutorial. A repository of its own would let teachers fork
  it, but would not break in the PR that breaks it.
- **The project.** Chosen: an expression calculator. A text adventure
  or a small database would also fit; the calculator uses the most of
  what sets deox apart (enums, `match`, errors with positions).
- **`deox test -json`.** Chosen: one JSON object per test on standard
  output, in the shape of `go test -json`. A grade sheet format of the
  course's own is the other choice, and would serve fewer tools.
