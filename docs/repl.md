# A REPL: a design sketch

Status: a sketch, not a decision; steps 1 to 6 of "How it would be
built" are done, and step 7 is built and waits on a run on Windows.
Their *Done* paragraphs say what was built and how it is tested. It is
written to find out whether a compiled language with ownership can
offer `deox repl`: evaluate declarations, statements and expressions
one input at a time, keep what they define, and show each value with
its type, with the semantics of a compiled program and not those of a
second implementation of the language.

Issue: [#82](https://github.com/poolpOrg/deox/issues/82).

## Why

The website's page for mathematicians (htdocs/personas.html) says
deox is not yet a fit for anyone who needs a REPL. Exploring a
formula, checking a library's answer on a few inputs, or learning the
language a line at a time all want a loop that answers in well under
a second, keeps what was defined, and says what type each thing is.

Today the nearest thing is a file and `deox run`: about 0.24 s for a
script that was edited (docs/commands.md, "Startup"), but each run
starts from nothing, so a value that took a minute to compute or a
file that took a minute to load is computed or loaded again, and the
type of an expression is something to look up rather than to ask.

## How other languages do it

- **Interpreters** (Python, Ruby, JavaScript, Lua): the language runs
  one statement at a time already, and the REPL is a loop around it.
- **A second implementation** (Go's yaegi, the Rust interpreters):
  an interpreter of the language written beside the compiler. It is
  quick to answer, and differs from the compiler wherever it is
  incomplete: yaegi runs no cgo and no `unsafe`, and behaves as Go
  does only where its authors have made it.
- **Replay** (Go's gore): each input is appended to a program that is
  rebuilt and run from the start, and the output of the earlier
  inputs is hidden. Every side effect runs again, every input costs
  as much as all the earlier ones, and reading a file or the network
  in one input repeats it in every later one.
- **Incremental compilation into a live process**: Rust's evcxr
  compiles each input into a shared library and loads it into a child
  process that holds the variables; a panic ends the child and the
  variables with it. Cling and clang-repl do it for C++ with a JIT,
  Kotlin's REPL with a class per input, Swift's REPL inside LLDB,
  which catches a crash and keeps the session.
- **A bytecode for the session, native code for libraries**: GHCi and
  the OCaml toplevel. Each input's bindings hide the earlier ones of
  the same name, `let x = x + 1` included.
- **A JIT with redefinition** (Julia): a function redefined is
  recompiled, and its callers reach the new one; a type redefined is
  refused while anything uses the old one ("invalid redefinition of
  constant").
- **Notebooks**: Jupyter talks to a kernel over ZeroMQ. evcxr and
  Julia ship a kernel beside their REPL; it is the REPL's loop with
  another front.

## The choice: compile each input, keep one process

The issue asks whether the REPL interprets the checked AST, as the
compile-time evaluator of docs/consteval.md does
(`internal/checker/eval.go`), or compiles each input through the build
cache. It compiles, for four reasons:

- **One semantics.** The evaluator runs the pure part of the language
  by design: no builtin with an effect, no foreign call, no task, no
  `unsafe`, and none of the inexact functions of `math`. A REPL needs
  all of them: `print`, files, `std/net`, tasks, and the C library's
  `sin`. Growing the evaluator to cover them is a second
  implementation of the runtime, ARC and drops and the scheduler
  included, which would differ from the compiled program wherever it
  falls behind. A compiled input is what `deox run` would run.
- **SPEC §4.3.** `math.sin` is the target's C library, and one call
  has one result on a target whether it is computed at run time or
  not. An interpreter in Go, a module with no dependencies and no cgo,
  cannot call that library; a compiled input does.
- **Speed.** The evaluator runs some ten million steps a second; the
  numerical work a mathematician tries in a REPL is the work compiled
  code is for. A C unit at `-O0` is about a third of a second, and a
  small input is less (CONTRIBUTING.md, "Tests").
- **What is built already.** Checking, code generation, the cache and
  the runtime are the compiler's; the new parts are the session (what
  an input means), the split of the session's body into one unit per
  input, and a host process that loads them.

The evaluator is reused where it is the better answer (below, "The
fast path"): an input it can compute is answered without a C compiler.

## What an input means

A session is a script typed one input at a time. docs/commands.md
proposes that a file starting with `#!` may have statements at the top
level, the body of a `main` the compiler writes; a session is that
body, grown by an input at a time, and checked as a whole after each.
`:save FILE` writes it out as a program that `deox check` accepts.

```text
deox> import "math"
deox> fn area(r: float) -> float { return math.pi * r * r }
fn area(r: float) -> float
deox> let a = area(2.0)
a: float = 12.5664
deox> a / 4.0
float = 3.14159
deox> let mut xs = [int][]
xs: List[int] = []
deox> for i in 0..5 { xs.push(i * i) }
deox> xs
List[int] = [0, 1, 4, 9, 16]
```

- **Kinds of input.** An input is one or more lines that parse as a
  whole: declarations (`import`, `fn`, `type`, `struct`, `enum`,
  `interface`), or statements, which `;` separates on one line. A
  `let` is always a statement, a value of the session. An input whose
  parse stops at its end, an unclosed brace or a trailing operator,
  continues on the next line under a `...` prompt; an empty line ends
  it whatever its state.
- **Declarations** join the session's package, as if written in a
  file of it, and are visible to every later input. What is shown is
  the signature, as `deox doc` prints it.
- **Statements** are the body of `main`. Each input is a block nested
  in the one before, so that a `let` of an input hides a name of an
  earlier input, as an inner block does (SPEC §11.4), and two
  declarations of one name in one input are refused, as in one block.
  `let x = x + 1` in a later input is allowed. A hidden value lives
  until the session ends, as a hidden local lives until its block
  ends. A stored closure that changes its copy of a variable is refused
  as in `main` (SPEC §2.9) when an input reads the variable after it:
  in the closure's input, or in a later one, which is then the input
  refused, at its read. The session passing the variable on to the
  next input is not such a read.
- **`main`** is `fn main() -> Result[(), Error]`, as a script's, so
  `?` works on any error. An input that ends through an error prints
  `error:` and the message, as a `main` would (SPEC §11.15), and is
  dropped from the session: its block exits through an error, so its
  own values are dropped and its `onerror`s run (§7.7). What it moved
  out of an earlier input's values stays moved, and a value it took
  whole is gone: it was its own, ended with its block, and a later
  input that names it is told so.
- **A session value is a local**, as in a script: any type, `?`
  allowed, and not visible to a function, which is told to take it as
  a parameter. A session declares no package-level value; once
  docs/consteval.md's `const` is in, a `const` is the declaration for
  a value that functions read.
- **An expression** whose value is not `()` or `never` is shown, not
  refused as an unused value (§11.22), and then dropped. It is shown
  through a borrow, so typing a name to see it does not move it.
- **Shown values.** Every shown value is its type and, when the type
  has a text, the text: through `format()` or `message()` as
  `assert_eq`'s messages are (`pushErrorText`,
  `internal/cgen/gen.go`), numbers as `f"{x}"` writes them, and
  lists, arrays, tuples, structs and enums item by item, field by
  field and variant by variant, to a depth and a length past which
  `...` stands for the rest. A type with none of these is shown as
  `<T>`. A secret is never formatted (SPEC §4.6): a `Secret[T]`, a
  vector of secret lanes and a field marked `@secret` are shown as
  `…`, wherever they are held, in a list, a tuple, an `Option`, a
  struct or a call's result, under `-json` and in a replay too, so
  `let k: Secret[u8] = seed()` shows `k: Secret[u8] = …`. Its value
  is seen only through `declassify`.
- **Commands** start with `:`, which no input of the language starts
  with: `:type EXPR` (its type, nothing evaluated), `:list` (the
  session as source), `:save FILE`, `:reset` (a new session), `:help`
  and `:quit`. End of input is `:quit`.
- **Errors** are the checker's, with the position in the input: the
  input's number and its line and column, `[3]:1:9: ...`, and the fix,
  as every error is (SPEC §1, goal 5). An input with an error leaves
  the session as it was.
- **Redefinition.** A declaration whose name the session already
  declares replaces the earlier one when the whole session still
  checks with it: a function fixed while exploring is the common case.
  When it does not, the error names the inputs that use the old one
  and says to choose another name or to `:reset`. A type that a
  session value has, or that a declaration a session value depends on
  uses, cannot be redefined while the value lives, since its bytes are
  laid out for the old one: the error names the values, as Julia's
  does.

## The session process

`deox repl` is a driver and a host. The driver reads inputs, keeps the
session's source, checks it and compiles each input; the host is a
process that holds the values and runs the inputs, so that a value
computed once stays computed.

- **The host** is an executable built once per compiler, target and
  flags, into the cache: the runtime, the prelude and a loop that
  waits on a pipe for the next unit to load and run. Its `main` task
  runs the inputs, so tasks, scopes and channels work as in a program.
  It exports its symbols to what it loads (`-rdynamic` on Linux and
  the BSDs, `-undefined dynamic_lookup` for what it loads on macOS).
- **One shared object per input**, compiled by the C backend in fast
  mode with `-fPIC` and loaded with `RTLD_GLOBAL`, so that each later
  input sees the earlier ones' symbols. Its cache key is the key of any
  unit with these flags added, so a session shares nothing with a
  build it should not.
- **Imports.** The first input that imports a package loads that
  package's own shared object, built from the cached objects of the
  same flags, then runs its initialiser and its imports' in the order
  SPEC §11.17 gives. A package is loaded once a session.
- **Splitting `main`.** The checker sees one `main`; the generator
  emits it an input at a time. The locals of the session, with their
  drop flags, live in storage of the input that declares them, a C
  global of its shared object, which later inputs name as `extern`.
  Input n is a function `dx_repl_n` that runs the input's statements
  and returns, its locals left alive; `dx_repl_drop_n` drops them.
  At `:quit` and at the end of input, the host calls the drops from
  the last input to the first, which is the order in which nested
  blocks end (§11.14).
- **Functions of the session** are called through a slot, a pointer
  per function in the shared object that declares it, so that a
  redefinition loads the new body and sets the slot, and every caller,
  earlier inputs' functions included, reaches the new one. Fast mode
  is `-O0`, where the slot costs nothing that matters.
- **What is shown** is formatted by the input's own code into a string
  written to the pipe, apart from the program's standard output, so a
  `print` and a shown value never mix.
- **The terminal** belongs to the input while it runs: the host has
  the driver's standard input, output and error, and the driver reads
  nothing until the input is done.

An input then costs the check of the session (some 0.07 s for a
script, docs/commands.md), the generation of one unit and a C compile
at `-O0` of that unit alone; step 2 measures it.

## Panics and interrupts

A panic aborts the process (SPEC §7.6), and the session's values with
it. The driver then prints the panic and its trace as a program would,
starts a new host, loads the session's declarations again, and says
which values are gone:

```text
deox> xs[10]
panic: index out of range
  at main.main ([7]:1)
the session restarted: a and xs are gone, and :replay runs again the inputs that made them; its declarations are kept
deox>
```

The session keeps its declarations and drops the inputs that held
values, so a later input that names one is told it no longer exists
and which input defined it. Nothing is run again by itself: an input
may have written a file or sent a request, and repeating it is the
user's choice. `:replay` runs the dropped inputs again, in order, for
a session where that is safe.

An interrupt while an input runs (`^C`) goes to the host, and ends
it: the session restarts as after a panic, and `:replay` brings the
values back. At the prompt it clears the input being typed, as a shell
does.

## The fast path

The compile-time evaluator answers some inputs without a C compiler:
`2 + 3 * 4`, `crc32_table()[7]`, `u64.max / 3`, any expression or `let`
that is pure in docs/consteval.md's sense and reads only constants and
session values it computed itself. Such an input is shown in the time
of a check.

- A session `let` that the evaluator computes is also given to the
  host, so the host's value and the evaluator's are one value. Only an
  immutable `let` keeps its evaluator value: a `let mut` may be changed
  by a later compiled input, which the evaluator does not see.
- The evaluator gets a smaller budget than a declaration's, 10^6 steps
  (a tenth of a second), and an input that runs out is compiled
  instead, so the fast path never makes an input slower by more than
  that.
- The text shown must be the compiled path's text. Every type the
  evaluator holds is formatted by one Go function, and a test runs
  each fast-path case through both paths and compares them, as
  `evalsame.dx` does for consteval.
- What the evaluator holds grows with docs/consteval.md: floats at its
  step 3, strings and lists at its step 5. Until then a float input is
  compiled.

## Notebooks

A Jupyter kernel is the same loop with another front. The driver gets
a machine mode, `deox repl -json`: one JSON object per line on
standard input (an input, a command, an interrupt), one per line back
(the shown value, the program's output in order, an error with its
position, the end of the input). The kernel is a wrapper kernel in
Python, under `editors/jupyter/`, beside the other editor support: it
speaks ZeroMQ through `ipykernel` and runs `deox repl -json`, so the
compiler stays a Go module with no dependency.

## Errors

New errors, each with the fix:

```text
[4]:1:1: fn main cannot be declared in a session: the session is main's body; enter its statements as inputs, or :save the session and add main to the file
[6]:1:13: ys is gone: it was a value of input 2, lost when the session restarted; compute it again, or :replay
[8]:1:1: Point cannot be redefined while p holds one (input 5): its fields would change under the value; choose another name, or :reset
[9]: area cannot be redefined so, since an earlier input no longer checks with it: [3]:1:14: cannot use untyped float constant as int in argument r of area; keep what the earlier inputs use, choose another name, or :reset
[2]:1:34: rate is a value of the session (input 1), which a function cannot see; take it as a parameter
```

The last is script mode's (docs/commands.md); the REPL and the script
share it.

## Alternatives not taken

- **An interpreter over the checked AST.** For the four reasons above.
  The evaluator stays the fast path for what it computes exactly.
- **Replay.** Every input repeats every side effect before it, and
  costs as much as the whole session.
- **An LLVM JIT.** The LLVM backend emits text that clang compiles; a
  JIT is a dependency the module does not have, and the C backend's
  shared objects are what the cache already builds.
- **A fork before each input**, so that a panic falls back to the
  state before the input. The runtime's scheduler runs threads, and
  only the thread that forks survives in the child; open files and
  sockets would be shared by the two. Not taken, but kept as an open
  question for single-threaded sessions.
- **Session values as package-level values.** A package-level `let`
  must be shareable and cannot use `?`; a session's values are a
  script's, of any type.

## How it would be built

In order, each step shipping on its own:

1. **The session, checked.** `internal/repl` (new): the session, the
   kinds of input, the assembly of its package and its `main` with
   one nested block per input, the map from the assembled file's
   lines back to inputs, continuation lines, and redefinition by
   re-checking; `cmd/deox/replcmd.go`: `deox repl` reading inputs from
   standard input, with `:type`, `:list`, `:save`, `:reset`, `:help`
   and `:quit`. Each accepted input is shown as its signature or its
   type, with no value: this step checks and does not run, and says so
   when it starts. Test: a table in `internal/repl` of sessions and
   what each input prints or the error it gets, at its input's
   position: hiding across inputs and refusal within one, an
   expression shown by borrow and not moved, an input with an error
   leaving the session unchanged, a redefinition accepted and one
   refused, a continued input, `fn main` refused and a session value
   used in a function refused; `:save` writing a file that `deox
   check` accepts and `deox fmt` leaves alone; a `cmd/deox` test
   running `deox repl` on a script given on standard input.

   *Done.* `internal/repl` holds the session: the declarations, a
   piece each, keyed by name (`Type.method` for a method, the path for
   an import), and the inputs of statements. After each input it
   assembles one file, the declarations, then `fn main() ->
   Result[(), Error]` with the statements in input order, opening a
   block only for an input whose `let` names a name the current block
   already has, and checks it with `checker.Check` as a file of the
   current directory. An input is read both as a file of declarations
   and as the body of a function: the reading that parses wins, a
   `let` going to the statements; when neither does, the first word
   says which errors to report, and an error at the end of the text
   asks for another line (`...` under a terminal) unless the line was
   empty. An input that is one expression is checked as the argument
   of a generic function that borrows it, so naming a value moves
   nothing and its type is the argument's; one with no value, a call
   of `print`, is checked again as a plain statement. Every error is
   given at its input's line and column, `[n]:L:C`, the places a
   message names (`at 12:5`, `line 22`) rewritten the same way, and an
   error on a line the session wrote is the newest input's. Inputs are
   numbered as they are finished, accepted or not. A declaration
   replaces the earlier one of its key when the session still checks;
   when an earlier input no longer does, the error quotes it. An
   `undefined:` error inside a declaration that names a session value
   says to take it as a parameter, the message docs/commands.md's
   script mode will share. `:save` and `:list` write the assembled file
   with each shown expression as a comment, through `internal/format`.
   `cmd/deox/replcmd.go` is `deox repl`: a banner on standard error
   saying that inputs are checked and not run, prompts only when
   standard input is a terminal, `:type`, `:list`, `:save`, `:reset`,
   `:help` and `:quit`. A check reloads the prelude and the imports
   each time, about a third of a second an input on a busy machine;
   whether the checker keeps them between inputs is for step 2's
   measurements.

   Tests: `TestSessions` in `internal/repl`, sixteen sessions with what
   each input prints and the errors at their positions: values,
   tuples, structs and enums with their types, hiding across inputs
   and refusal within one, an expression shown twice and then moved,
   an input with an error leaving the session unchanged, a continued
   input and one an empty line ends, a redefinition accepted and one
   refused, `fn main`, a session value read by a function, an input
   that mixes declarations and statements, `:type` and unknown
   commands; `TestSave`, a session saved, checked, formatted and
   listed; `TestReset`; `TestRepl` in `cmd/deox`, `deox repl` on
   standard input and with an argument it refuses.
2. **The host, and running inputs.** The host executable, shared
   objects per input and per imported package, `main` split into
   `dx_repl_n` and `dx_repl_drop_n`, the pipe, shown values formatted
   by the input's code. Linux and macOS. Files: `internal/repl`,
   `internal/cgen` (the split, the session's storage, `-fPIC`),
   `internal/cgen/runtime` (the host's loop), `cmd/deox`. Test: a
   session that keeps a value across inputs; a list built over three
   inputs; destructors that print, run in reverse order at `:quit`; an
   input that fails through `?` and leaves the session as it was, its
   own values dropped; `import "math"` in the middle of a session; a
   task scope in an input; the shown text of each kind of value; a
   session under the leak checker of `TestPrograms`; the time an input
   takes, measured.

   *Done.* The host is `internal/cgen/runtime/deox_repl.c`, compiled
   with the runtime into one executable per compiler and flags, kept
   in the cache's `repl` directory with each input's shared object
   under the hash of its text; it reads `run PATH` and `quit` on
   descriptor 3 and answers on 4. It differs from the sketch above in
   how `main` is split. Each input of statements is a function of its
   own, `__repl_input`, whose parameters are the values of earlier
   inputs it sees, each written without a mode, so that what the input
   does with it says (a `let mut` as `mut`), and which ends with
   `if __repl_next(values...) {}`: `cgen.REPL` names the two, and the
   generator writes `__repl_next`'s body, which hands the values'
   addresses to the host's `dx_repl_wait`, which loads the next input
   and calls its `dx_repl_enter` with them. So each input runs inside
   the frame of the one before, and the session's end is every input
   returning, the last first. `__repl_next` takes the values its input
   declared, by `own`, and holds them, each with a live flag, for the
   session: at its end, or a panic's unwinding, it drops those still
   live, the last declared first. The values of earlier inputs it
   passes on at the addresses its input was given, so that an input
   that takes one, by `own`, is found to have taken it there:
   `dx_repl_enter` clears that value's flag (`dx_repl_take`) and the
   value is then that input's to end, once, as a parameter's (#2046;
   before, the input that declared a value dropped it at the end
   whatever later inputs had done with it). Nothing is a C global, and
   the generator's frames, drops and unwinding are those of any
   function. An input's unit is the whole program, every function
   static, `dlopen`ed with `RTLD_LOCAL`, so an input's functions are
   its own copy of the session's declarations at the time, an import
   is in the first unit that needs it and every later one. An imported
   package's values are the session's, not each unit's: the host keeps
   one storage for each (`dx_repl_global`, keyed by the package, the
   value's name and its type), every unit points at it before its
   initialisers run, and a package's initialiser runs once a session,
   in the first unit that loads the package (`dx_repl_package`). So
   `log.set_level` in one input is seen by the next, as are a package's
   cells and counters; ffi.Handle's table and the numbers std gives
   handles and gradient tapes were already the runtime's (#2074,
   #2075). What a package's value holds lives until the host exits and
   no destructor runs for it, as a program's package values live until
   the process does. `:reset` starts a new host, with every package
   fresh; a panic in an initialiser ends the host as any panic does,
   and the next input that imports the package runs it again in the
   new one. This stands in for the sketch's shared object per imported
   package: a compiled program is as it was. A redefined
   function is therefore reached by every later input, and by the
   functions of later inputs that call it; what step 4 still has to
   do is a closure or a method table an earlier input's value holds.
   Two things the sketch allows are refused here, by the checker of
   the input's own program, with its error after `this input cannot be
   run yet:`: an input that moves an earlier input's value (it is a
   parameter), and an expression that builds a value holding a borrow
   of one, `(1, s)` for a string `s`. A value an input moves itself,
   or one still borrowed when the input ends, is found the same way and
   not passed on, or passed borrowed. A value of an input that hides a
   parameter's name is read, before the input's own `let`, through a
   borrow of the parameter under another name. A value that leaves the
   session without leaving the host's frame, hidden by an input the
   evaluator answered or taken by an input that failed, keeps its place
   among the parameters, under a name no input writes, until an input
   runs and its frame leaves it out: the next input reads the frame by
   position (#2253). A shown value is
   formatted by `pushShown` (`internal/cgen/repl.go`) in the input's
   code and written to descriptor 4; the driver prints it after the
   type, `T = text`, or `name: T = text` for each name a `let`
   declares. Numbers are what an f-string writes, six significant
   digits for a float, which is why the example above changed. A type
   is not redefined while a value of the session has it, the error
   naming the values. `deox repl` runs its inputs when the target is
   this machine, the system is not Windows and a C compiler is on
   PATH, and says in its banner why not otherwise. A host that ends,
   by a panic or a signal, ends the session's values and keeps its
   declarations, which is the half of step 3 that came for free.

   Tests: `TestRunning` in `internal/repl`, ten sessions run and their
   output compared, the program's lines in their place among the shown
   values: a value kept across inputs, a list built over three inputs,
   destructors that print run last first at `:quit` (a hidden value
   among them), an input that fails through `?` dropping its own value
   and leaving the session as it was, `import "math"` after a value, a
   task scope, a value moved in its own input, a `let mut` changed
   through a `mut` parameter, and a type refused while a value has it
   and accepted after `:reset`; `TestShown`, the text of every kind of
   value, the limits on items and depth included; `TestRunningLeaks`,
   `runtime.live_boxes()` at the end of a session that showed, hid and
   failed values, which counts only its own; `TestInputTime`, which
   logs each input's time. An input is about 0.2 s of processor time:
   the session's check, the input's own, and the C compiler on a unit
   of some 50 KB; on a machine with a load average of 60 the clock
   said 2 to 3.5 s. `TestRepl` in `cmd/deox` runs `deox repl` with its
   inputs run. Whether the checker keeps the prelude and the imports
   between inputs, which would halve the checks, is still open.
3. **Panics and interrupts.** A host that dies is restarted, its
   declarations loaded again, the gone values named; `:replay`; `^C`
   as the open question below settles it. Test: a panic in the middle
   of a session, the message for a gone value, `:replay` of a session
   that prints.

   *Done.* A host that ends, by a panic
   or a signal, leaves the session with its declarations and none of
   its values: the driver says `the session restarted:`, names the
   values that were live (and, for a signal other than a panic's
   abort, which signal ended it: `the session restarted, its process
   killed by a signal (segmentation fault):`), and keeps the inputs of
   statements it had
   for `:replay`; the next input starts a new host, and since each
   input's unit holds the session's declarations, nothing has to be
   loaded again. The panic and its trace are the runtime's, on the
   session's standard error; the trace names the generated
   `__repl_input` and `__repl_next`, not the input's number. A later
   input that names a value of a lost input gets `NAME is gone: it was
   a value of input N, lost when the session restarted; compute it
   again, or :replay`, unless an input since has declared the name
   again. `:replay` evaluates the lost inputs again, in order, each as
   a new input, and stops at the first that does not stay in the
   session, which stays lost with those after it; an input that
   panicked was never kept, so it is not replayed. An expression of
   type `never`, such as `panic("boom")`, is run as the last statement
   of its input's function, which never hands its values on, rather
   than shown. At a terminal the driver takes `SIGINT`: at the prompt
   it drops the input being typed and asks again; while an input runs
   it is the host's, which has the terminal's process group and ends
   by the signal's default action, so the session restarts as after a
   panic, and the driver drops its own copy. That is the answer the
   author chose on #82 for the open question below: ending the host
   stops any input, a loop that never checks a context included, and
   the restart says what is gone and `:replay` brings it back.
   Cancelling the input's task first, with a second `^C` ending the
   host, may come later.

   Tests: `TestRestart` in `internal/repl`, three sessions with a
   panic in the middle, the panic's trace left out of what is
   compared: the gone values named, a declaration kept and called, a
   gone value's error and the name declared again; `:replay` of a
   session that prints, and a second `:replay` with nothing to run;
   the input that panicked not replayed. `TestInterrupt`, an
   interrupt at the prompt in the middle of an input, which is
   dropped, and the session going on.
4. **Redefinition while running.** Function slots, the new body loaded
   and the slot set; a type with a live value refused. Test: a
   function fixed after an earlier function that calls it was defined,
   the caller reaching the new body; `Point` refused while `p` lives,
   and accepted after `:reset`.

   *Done.* Step 2 left two ways for an old body to be reached: each
   input's unit is its own copy of the program, so a later input calls
   the new definition, but a closure, a function value or an
   interface's method table that an earlier input's value holds points
   at that input's copy. Now every function of the session's package
   starts, in an input's unit, with a prologue that calls the
   function's slot when the slot holds another body (`replSlot`,
   `internal/cgen/repl.go`). The host keeps the slots by key
   (`dx_repl_slot`, `runtime/deox_repl.c`), and each unit, when it is
   loaded and before its initialisers, sets the slot of each of its
   functions to its own. So the newest loaded definition is the one
   every copy reaches. Every unit has every non-generic function of
   the session, used or not, so that the input after a redefinition
   sets the slot whatever it names. A slot's key is the function's C
   name and signature and the session's redefined types with the
   number of times each was redefined (`cgen.REPL.Types`). A
   definition whose parameters are laid out otherwise, the same `P`
   with other fields, has another slot, and a value made before the
   type changed keeps calling its own copy with its own layout. No
   sketch slot per declaring object is needed, since the copies are
   the slots' callers. What is left: a generic function's instance is
   in the units that use it, so an earlier value reaches a redefined
   generic body only when the latest input instantiated it too, and a
   `@nopanic` body, whose bound is checked at its entry, has no
   prologue. A type is not redefined while a value of the session has
   it, as step 2 did.

   Tests: `TestRedefine` in `internal/repl`: a closure that calls a
   function redefined after it was made; a function value of a caller
   whose callee is redefined; an interface value whose method is
   redefined; a closure made before the type of the function's
   parameter was redefined, which keeps the old body while a later
   call reaches the new one. `TestRunning` keeps the type refused
   while a value has it and accepted after `:reset`.
5. **The fast path.** The evaluator on inputs it can compute, its
   values handed to the host, the Go formatter of its values. Test:
   every fast-path case of the table compared with its compiled text;
   an input that runs out of the budget compiled and shown the same; a
   `let mut` never read from the evaluator.

   *Done.* `checker.EvalExpr` runs the evaluator on one expression of
   the session's check, with the values of locals given, and
   `internal/repl/fast.go` calls it on an input of a running session
   before compiling it, with 10^6 steps (`fastSteps`). An expression is
   answered when its type is one the fast path holds: integers of up to
   64 bits, bool, rune, f32 and f64, and tuples, arrays and the
   session's own structs of them, with no `format` or `message`. A
   NaN is compiled, since its text is the C library's. An input of
   `let`s is answered when each is immutable, binds one name and has
   such a type, without runes or numbers with units. Its values are
   kept by the driver as literals, and the next compiled input declares
   them before its own statements and passes them on to the host, so
   the host's value is the evaluator's. A float's literal is the
   shortest text that reads back as the same number, and a negative
   zero or an infinity has none, so it is compiled. The evaluator reads
   the session's values it computed itself, by the variables of the
   current check, and nothing else: a compiled value, a `let mut`, a
   string or a list makes the input compiled, as does any error,
   budget or trap. The text is `shownText`, the Go twin of cgen's
   `pushShown`, with floats as C's `%g` writes them (`cFloat`), and
   `cgen.ShowDepth` and `cgen.ShowItems` shared by both. What the
   evaluator holds grows with docs/consteval.md: strings and lists at
   its step 5. The evaluator does not compare untyped constants yet,
   so `1 < 2` is compiled.

   Tests: `TestFastPath` in `internal/repl` runs nine sessions with the
   fast path and without, compares their output and errors, and counts
   the inputs the evaluator answered: integers and bool, floats in
   both of `%g`'s forms, a rune, tuples, arrays, structs and nesting
   past the depth, an array longer than the items shown, session
   functions and lets read by a compiled `print` and by a later
   expression, a string, a `let mut` and a value computed from one,
   all compiled, an input that runs out of the budget, compiled and
   shown the same, and a trap left to the compiled input. `TestRunning`
   runs each of its sessions both ways, with the same output wanted:
   a struct with a drop of its own is compiled, and `:reset` forgets
   the values the host never received.
6. **`deox repl -json` and the Jupyter kernel.** Test: the protocol in
   `internal/repl`; the kernel driven by `jupyter_client` when it is
   installed, a skip saying so otherwise, and CI installing it.

   *Done.* CI installs `jupyter_client` and `ipykernel` in the
   `driver` job, pinned in `scripts/ci-jupyter.txt` and cached as
   `scripts/ci-requirements.txt`'s modules are, as the author chose on
   #82.
   `deox repl -json` is `RunJSON` (`internal/repl/json.go`): one JSON
   object a line each way. A request is `{"input": TEXT}`, a cell,
   whose lines are read as typed ones are, so a cell may hold a
   declaration and the statements after it; `{"command": TEXT}`; or
   `{"interrupt": true}`, read while an input runs. A reply is the
   banner first, then for each request `{"shown": LINE}` per line the
   session shows, `{"stream": "stdout"|"stderr", "text": ...}` for what
   the program wrote, `{"text": ...}` for a command's output,
   `{"error": ...}` with `input`, `line` and `col` when it has a
   position, and `{"done": true, "input": N}`. The end of the requests
   ends the session: the drops' output, and `{"done": true, "quit":
   true}`. The program's output is captured with no input of its own
   (the driver's is the protocol): the host gets pipes for its
   standard output and error and `DEOX_REPL_MARK` in its environment,
   and before each answer it flushes them and writes a mark on each,
   so the driver takes what came before the marks as the input's
   (`host.output`), or what came before their end when the host ended.
   An input's output is sent when it ends, not as it is written. An
   interrupt sends the host `SIGINT`, which ends it, as `^C` does at a
   terminal. In `-json` mode the driver takes `SIGINT` too, since a
   notebook interrupts its kernel's process group: it interrupts the
   input and lives on. The kernel is `editors/jupyter/deox_kernel`, a
   wrapper kernel of `ipykernel` around `client.py`, a client of the
   protocol in plain Python. Its result is the cell's shown lines as
   `text/plain`, its errors make the cell's status `error`, and a
   `KeyboardInterrupt` becomes an interrupt request. A value whose
   type has `fn mime_bundle() -> Map[string, string]` is shown with
   that map beside its text, `{"shown": LINE, "data": {...}}`, which
   the kernel puts into the cell's `execute_result`: a chart of
   `std/plot` shows as its SVG (docs/plotting.md, step 4).

   Tests: `TestJSON` in `internal/repl`, a cell of three inputs with
   the program's output among them, an error with its position, a
   command, a request that is not one, and the drops' output at the
   end. `TestJupyter` in `cmd/deox` runs `editors/jupyter/test_client.py`
   with the driver it built: the client on a cell, an error, a
   command, an interrupt of a loop followed by `:replay`, and the end
   of the session; and the kernel through `jupyter_client`, a cell's
   streams and result and a cell with an error, skipped, saying so,
   where `jupyter_client` and `ipykernel` are not installed. That skip
   is `TestJupyter`'s own, which CI does not allow.
7. **Windows.** A DLL cannot leave symbols undefined: the host exports
   an import library that each input links against. Test: the step 2
   sessions under the Windows job.

   *Done*, but not yet run on Windows: no Windows machine was at hand,
   and the Windows job runs on the `platforms` workflow, not on pull
   requests, so the sessions wait on a `platforms` run. With MinGW,
   the host is linked with `-Wl,--export-all-symbols` and
   `-Wl,--out-implib`, and each input is a DLL linked with `-shared`
   against that import library, which names the executable as the
   module it imports from. So both are linked under their final names
   in a directory of their own and renamed into place, the library
   first. The host loads the DLL with `LoadLibraryA` and finds
   `dx_repl_enter` with `GetProcAddress`. A Windows process inherits
   no descriptor beyond its standard three, so the two command pipes
   are inherited handles (`AdditionalInheritedHandles`), named in
   `DEOX_REPL_IN` and `DEOX_REPL_OUT`, which the host turns into
   descriptors with `_open_osfhandle` (`internal/repl/pipes_windows.go`,
   `runtime/deox_repl.c`). An interrupt ends the host with
   `TerminateProcess`, since Windows sends no signal to another
   process. At the console, `^C` reaches every process attached to it:
   the runtime's default handler ends the host, and the driver's own
   handler keeps it alive. Nothing else differs from the other systems.
   An interrupt that comes while an input is still checked or compiled,
   which on a busy machine is seconds, used to find no input running
   and be lost, leaving a loop to run forever: it now marks the input,
   which is dropped before it runs (`[n]: interrupted before it ran`),
   and an interrupt between inputs does nothing.

   Tests: the `platforms` workflow's Windows suite now runs
   `./internal/repl`, every session of steps 2 to 6, and its
   `./cmd/deox` entry runs `TestRepl` and `TestJupyter` with their
   inputs run. Until a run of it passes, this step is not ticked on
   #82. `TestInterruptPhases` in `internal/repl` checks the interrupt of
   an input being built.

## Open questions

- **Interrupting an input.** Settled on #82: `^C` while an input
  runs ends the host, and the session's values are lost, as after a
  panic. Cancelling the input's task first (docs/scopes.md), which
  only a task that checks its context notices, with a second `^C`
  ending the host, may come later.
- **Line editing.** History and editing want a terminal in raw mode;
  the module has no dependency, and `rlwrap deox repl` works today.
  Whether the driver grows its own line editor, and completion from
  the language server's (`internal/lsp`), is left until step 2 is in
  use.
- **Keeping results.** IPython keeps each output as `_3`. Here a shown
  value is dropped, and `let` keeps one. Keeping it would hold memory
  and an owner for every value ever looked at.
- **A fork per input** to survive panics, for a session that never
  starts a thread (no task beyond `main` and no foreign library).
- **Digits shown.** A float is shown as an f-string writes it, to six
  significant digits, which is less than a mathematician checking a
  formula wants; the shortest text that reads back as the same number
  is the other choice, for the session or for f-strings as well.
- **Notebook output.** A type that says how to draw itself shows as
  an image through `mime_bundle` (docs/plotting.md, step 4). Whether a
  list of structs shows as a table without one is still open.
