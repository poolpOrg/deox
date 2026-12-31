# Commands as literals: a design sketch

Status: built. The six steps of "How it would be built", streams
and pipelines in the library, the literal, script mode, the script
cache, reaping without polling and the lint for shells within, are
done; what is left is under "Open questions". It is written to find out whether deox can
replace a shell script for the work shell scripts are used for,
running other programs and wiring them together, with shell injection
impossible by construction and a failed command an error that `?` can
carry.

Issue: [#20](https://github.com/poolpOrg/deox/issues/20).

## Why

Sysadmins, DevOps and the authors of command-line tools spend much of
their code running other programs. In a shell that is short and
fragile: a variable that holds a space becomes two arguments, one that
starts with `-` becomes an option, one that holds `;` runs a second
command when it reaches `sh -c`, and a failure in the middle of a
pipeline is ignored unless `set -euo pipefail` is remembered and its
exceptions are known.

In deox today it is safe and long: `std/os/process` takes the
arguments as a `List`, and no literal makes one (SPEC §4.2):

```dx fragment
let mut args = [string][]
args.push("-czf")
args.push(out.copy())
for f in files { args.push(f.copy()) }
let o = process.run("tar", args)?
if o.status != 0 { return Err(Tar(o.stderr.copy())) }
```

What other languages do:

- **Julia**'s backticks make a `Cmd` and never run a shell. `$x` is one
  argument, an array several; text next to an array makes a cartesian
  product (`` `rm $dir/$files` ``), which surprises. A non-zero exit
  throws `ProcessFailedException`; pipes and redirections are
  `pipeline(...)` calls.
- **zx** is a tagged template, `` $`tar -czf ${out}` ``, that runs bash
  and quotes each interpolation at run time. Injection is prevented by
  quoting, not by construction, and a shell still runs. A non-zero
  exit throws, with both outputs captured.
- **Python**'s `subprocess.run` takes a list and runs no shell; with a
  string and `shell=True` it is the classic injection. `check=True`
  raises `CalledProcessError`, which has the standard error only if it
  was captured. `shlex.split` splits at run time, on whatever text it
  is given.
- **Rust**'s duct takes the arguments as expressions, `cmd!("tar",
  "-czf", out)`, pipes with `.pipe()`, and treats a non-zero exit as
  an error by default. xshell's `cmd!(sh, "git commit -m {msg}")` is
  closest to this sketch: its macro splits the literal at compile
  time, `{x}` is one argument and `{xs...}` several. It has no pipes
  and no redirections.
- **Perl**'s backticks go through `/bin/sh`; `system` with a list does
  not. The status is left in `$?`, to be checked.

deox is placed to do better. The lexer already reads prefixed
literals, `r"..."` and `f"..."` (SYNTAX.md §2), and the checker sees a
literal's text and the types of its interpolations, so the split into
arguments can happen at compile time, where an error can say how to
fix it (SPEC §1 goal 5). Errors are values that `?` lifts and boxes
(§7.2). And the runtime already starts programs without a shell, with
`posix_spawnp` on POSIX (`deox_os_posix.c`) and, on Windows, a command
line quoted argument by argument, refusing a `.bat` or `.cmd` that
`cmd.exe` would read by its own rules (`deox_os_windows.c`).

## The idea

A **command literal** is `process.command("...")`: `os/process`'s
`command` with one argument, a string literal written in place. It is
a value of type `process.Pipeline`, where the two-argument
`process.command(cmd, args)` is a `process.Command` built at run time,
and it needs `import "os/process"`. Building it runs nothing; a method
runs it.

```dx fragment
process.command("tar -czf {out} -C {dir} {..files}").run()?
let head = process.command("git rev-parse --short HEAD").output()?
let n = process.command("journalctl -u app --since today | grep -c ERROR").output()?
process.command("pg_dump {db} > {path} 2>> {log}").run()?
```

The text of the literal is split into words when the program is
compiled. An interpolation `{x}` is exactly one argument, whatever `x`
holds; `{..xs}` is as many arguments as `xs` has elements, none
included, as `..` spreads into a variadic parameter (SYNTAX.md §5b).
What an interpolation holds is never split again, never expanded, and
never read as an operator. No shell runs. So no value can become an
option it was not written as, a second command, or a redirection: the
structure of the command is the literal's text, fixed at compile time.

The package is named as it is imported, `proc.command("...")` under
`import proc "os/process"`. The argument must be the literal itself:
`process.command(s)`, `process.command(f"ls {x}")` and
`process.command("ls " + x)` are refused, saying why, since only text
known when the program is compiled can be split then. The lexer reads
the string after `X.command(` with the literal's rules when its closing
quote is followed directly by `)`, not knowing what `X` is; the checker
confirms that `X` is `os/process`, and when it is another value, a
method `command` of it, the string is the plain one it was written as.
The first spelling, `cmd"..."`, is refused with this one as the fix.

## Words

On the literal's text, outside braces:

- Spaces and tabs separate words. A word may mix text and
  interpolations: `--out={path}` and `{host}:/srv/backup/` are one
  argument each, the text and the value joined.
- `'...'` is text taken as it is: no interpolation, no operator, no
  escape but `\"`, the quote, which the literal's own quotes leave no
  other way to write. `process.command("awk '{print $1}' {file}")` passes awk its
  program unchanged, as sh would.
- The escapes of a string literal apply outside single quotes (`\"`,
  `\\`, `\t`), and `\'` is an apostrophe.
- `{{` and `}}` are braces, as in an f-string (SYNTAX.md §19).
- A leading `NAME=value` word sets that variable for the stage, as in
  `process.command("LC_ALL=C sort -u {file}")`; NAME is a letter or `_` followed by
  letters, digits and `_`.
- The first other word is the program, found on PATH unless it holds
  a slash (`process.Command`'s rule). It may be interpolated:
  `process.command("{editor} {file}")`.

An interpolation takes what an f-string takes, a number, a string or
a `Formattable`, with a format spec: `process.command("chmod {mode:o} {path}")`.
`{..xs}` takes a list, an array or a slice of those, and stands alone
as a word: `pre{..xs}` is an error, and Julia's product is not
reproduced. An empty `{x}` is an empty argument, not no argument; a
string with a NUL byte cannot be an argument and fails when the
pipeline starts.

## Pipes and redirections

Unquoted, and only in the literal's text:

| operator | meaning |
|---|---|
| `a \| b` | `a`'s standard output is `b`'s standard input |
| `< path` | standard input from the file |
| `> path`, `>> path` | standard output to the file, truncated or appended |
| `2> path`, `2>> path` | the same for standard error |
| `2>&1` | standard error where standard output goes |

The path is the next word, and may be interpolated: `> {log}`. A
redirection need not be spaced from what it follows: `2>/dev/null`.
`/dev/null`, written so, is the null device on every system,
Windows's `NUL` included.

The parser makes a list of stages, each a `process.Command` with its
three streams said. The runtime makes one pipe per `|` and gives each
end to one child, as a shell does, so the data does not pass through
the program. The files are opened by the program before the stages
start.

`2>&1` applies after the stage's other redirections, so `> {log} 2>&1`
sends both streams to the log and `make 2>&1 | tee build.log` sends
both down the pipe. In sh the order matters and `2>&1 > f` means
something else; a literal that writes `2>&1` before a redirection of
standard output is refused rather than given either meaning.

## Running, and what fails

```dx fragment
pub enum Error {
    /// The program is not on PATH, or not a program.
    NotFound(program: string)
    /// It could not be started, or a stream could not be read or written.
    Io(program: string, err: io.Error)
    /// It exited with a status other than 0, or was ended by a signal
    /// (128 plus the signal). stderr is the end of what it wrote there.
    Exit(program: string, status: int, stderr: string)
}
```

The methods of a `Pipeline`:

- `run() -> Result[(), Error]`: standard input and output as the
  program has them, unless redirected. The script's case.
- `output() -> Result[string, Error]`: the last stage's standard
  output, with trailing newlines removed, as `$(...)` removes them.
  `lines()` splits it.
- `status() -> Result[int, Error]`: for the commands whose status is
  the answer, `grep -q`, `git diff --quiet`, `test -f`. A status is not
  an error here; failing to start is.
- `capture() -> Result[Output, io.Error]`: today's `Output`, status
  and both streams exactly, no exit an error.
- `input(text)`, `dir(path)`, `env(name, value)`, `timeout(d)`: each
  takes the pipeline and returns it changed, before it runs.

A stage's standard error, unless redirected, goes to the program's own
as it arrives, and its last 4 KiB are kept for `Exit`. A pipeline
fails when any stage does, as under `pipefail`, and the error names the
first stage in order that failed; a stage ended by SIGPIPE after a
later stage exited has not failed, so `yes | head -1` succeeds.

`Error` has `message()`, so it composes as any error does (§7.2): it
lifts into a variant `Cmd(process.Error)` of the caller's enum, boxes
into `Error` with `?`, and takes `.wrap(...)`:

```
error: archiving logs: tar exited with status 2: tar: /var/log/app/x.log: Cannot open: Permission denied
```

A command literal is a use of `os/process`, so in a dependency it is
the `process` capability of docs/capabilities.md.

## Errors the compiler prints

```
backup.dx:7:9: `*` in a command literal is not expanded, since no shell runs; to pass it as it is, quote it: '*.log'; to match files, interpolate them: {..os.glob("/var/log/*.log")?}
backup.dx:9:22: `&&` joins two commands, and a command literal is one pipeline; write two statements, process.command("make").run()? then process.command("make install").run()?
backup.dx:11:14: `$HOME` is not expanded; write {os.env("HOME") or ""}, or quote it to pass it as it is
backup.dx:12:18: files is a List[string], which is several arguments; write {..files}
backup.dx:13:18: {..files} must be a word of its own; to prefix each element, build the list first
backup.dx:15:9: `2>&1` before `> {log}` means one thing in sh and another nowhere else; write `> {log} 2>&1` for both streams in the file
backup.dx:16:5: process.command("...") is a command literal, a process.Pipeline; add import "os/process"
```

Each of `;`, `&`, `||`, `(`, `)`, `` ` ``, `?`, `[`, and `~` or `#` at
the start of a word, gets the same kind of error: what sh would do with
it, and the deox that does that.

## What "impossible by construction" covers

The program started receives exactly the arguments the literal says.
That ends injection into the command line this program builds. It does
not end it in a program that hands its arguments to a shell of its
own: `sh -c {script}`, `ssh {host} {command}` (ssh joins its
arguments and the remote shell splits them), `su -c`, `docker exec ...
sh -c`. Those are the literal's text too, so a lint can find them: an
interpolation in the argument after `sh -c`, `bash -c` or `ssh HOST`
is a warning that names `process.quote(s)`, which quotes for a POSIX
shell.

## Script mode

The first line of a file may be `#!/usr/bin/env deox`: the lexer reads
it as a comment (`internal/lexer/lexer.go`), and `deox FILE.dx ARG...`
is `deox run FILE.dx ARG...` (`isScript`, cmd/deox/help.go). The file
still needs `fn main`: a statement at package level is `expected
declaration, found identifier`.

The proposal: a file whose first line is `#!`, built on its own, may
have statements at the top level. They are the body of a `main` the
compiler writes, `fn main() -> Result[(), Error]`, in the order they
stand, ending in `return Ok`.

```dx fragment
#!/usr/bin/env deox
// Archives yesterday's logs and copies them to the backup host.
import "os"
import "os/process"
import "time"

let host = os.env("BACKUP_HOST") or "backup.internal"
let logs = os.glob("/var/log/app/*.log")?
if logs.len() == 0 {
    println("nothing to archive")
    return Ok
}
let out = f"/tmp/logs-{time.unix()}.tar.gz"
process.command("tar -czf {out} {..logs}").run().wrap("archiving logs")?
process.command("scp -q {out} {host}:/srv/backup/").run().wrap(f"copying to {host}")?
os.remove(out)?
```

- `?` works on any error, since the result is the boxed `Error`, and
  an error that reaches the top is printed and the script exits 1.
  That is what a `main` returning a `Result` does today (§7.4):
  `error: reading config: not found`, status 1. `os.exit(n)` gives
  another status.
- A top-level `let` or `let mut` is a local of that `main`, so it may hold
  any type and use `?`. Package-level values are initialised before
  `main` and must be shareable (§8), which is not what a script's
  values are. A function of the script does not see them, and the
  error says to pass the value as a parameter.
- Declarations stay declarations, visible everywhere. Statements and
  a `fn main` in one file are an error; a `#!` file with no statement
  is an ordinary program, as today.
- The grammar stays context-free: whether a file is a script is its
  first two bytes.
- A script is a lone package: it imports the standard library only
  (§8.1). A file without `#!` that has a statement at the top level
  is told: put it in `fn main`, or make the file a script with a first
  line `#!/usr/bin/env deox`.

`#!/usr/bin/env deox` runs `deox ./backup`, and `isScript` today wants
the name to end in `.dx`. A file that is not a command, exists, and
starts with `#!` is run as well, so that a script can be installed as
`/usr/local/bin/backup`.

## Durations and sizes

`5 * time.second` already works: `time.Duration` is a named `int`
(`std/time/time.dx`), `time.second` is a package-level `let` of it with
a constant initialiser, which §8 makes a constant wherever it is used,
and `100 * time.millisecond` is how std's own tests write a timeout.
`time.parse_duration("1h30m")` reads one from a flag or a file.

A literal `5s` is not proposed. SPEC §4.2's untyped literals are
numbers that take a number type from their context; `5s` would be a
`time.Duration`, a type of a standard package, which the lexer and the
checker would have to know by name, for a constant that `5 *
time.second` already is; docs/units.md weighs dimensions on numbers,
where such a form would belong. A size is `64 << 20`, a constant now.

## Startup

A script is only as useful as it is quick to start. `deox run` builds
for this machine into the cache, then runs (SPEC §10); a run is a fast
build, C at `-O0`. On a 4-processor container, for a script that runs
one command and prints its output:

| | seconds |
|---|---:|
| first run, empty cache (the runtime and std compiled) | 0.69 |
| first run of a script with other imports | 0.44 |
| the script edited | 0.24 |
| the script unchanged | 0.10 |
| `deox check` of it | 0.07 |
| `python3 -c pass` | 0.016 |
| `sh -c true` | 0.002 |

An unchanged script still pays for the front end, since objects are
cached by their generated C (bench/RESULTS.md: a no-op build is 85% front
end), and for a copy of the cached executable to a file of its own
(`runCommand`, cmd/deox/runcmd.go). A lone script imports only the
standard library, which is embedded in `deox` and versioned with it,
so its executable can be keyed exactly by its own bytes, the compiler's
version, the target, the mode and the C compiler's flags, and run from
the cache where it lies. That makes an unchanged script a hash and an
exec.

The tcc fast path (`internal/target/fast.go`) would cut the cold and
edited rows, but compiles nothing: tcc reports no frames, which a frame
over half the stack's margin needs to be split (#2358), and the runtime
and generated code use `__int128`, which tcc lacks; builds use `cc -O0`
(SPEC §10).

## Alternatives not taken

- **Backticks**, as in Julia. In Go a backtick is a raw string, which
  SYNTAX.md §1 forbids misleading; in a shell it runs at once and
  substitutes the output, which this does not.
- **`process.cmd(f"...")`.** No new syntax, but an f-string is a string:
  its values are joined into the text before the call sees it. The
  checker would have to give one function's f-string argument another
  meaning, and `let s = f"..."; process.cmd(s)` would have to be
  refused or split at run time, which is the injection again. The
  spelling kept, `process.command("...")`, is a call in form only: its
  argument is the literal's own text, not a string value, and anything
  but a literal written there is refused.
- **Splitting at run time**, as `shlex.split` does: the structure is
  then whatever the text holds when it runs.
- **Running a shell with quoted values**, as zx does: every quirk of
  the shell, and safety resting on one quoting function.
- **More of sh**: `;`, `&&`, `$(...)`, globs, here-documents. Each is a
  statement, a call or a method already, and would bring sh's rules.

## How it would be built

Each step stands alone, with its own test:

1. **Streams and pipelines in `std/os/process`, without the literal.**
   `Command` gets `stdin`, `stdout` and `stderr` (inherit, null, a pipe
   to the program, a file); the runtime's start takes three
   descriptors instead of always making three pipes (`dx_rt_spawn` in
   internal/cgen/runtime/deox_os_posix.c, its Windows twin, and the
   glue in internal/cgen/builtins.go). `Pipeline`, `Error` and the
   methods above are deox in process.dx. Its tests write
   `Result[(), Error]`, which `Error` then names, and become
   `prelude.Error`. Test: in process_test.dx and posix_test.dx, `yes |
   head -1` succeeds, a failing middle stage is the error with its
   standard error, `> f 2>&1` and `2>> f` reach the files, `/dev/null`
   on Windows, a NUL in an argument refused.

   *Done.* `Command` has `stdin`, `stdout` and `stderr`, each a
   `process.Stream`: `Pipe` (what `command()` gives, so `start()` and
   `run()` are as before), `Inherit`, `Null`, `File(path)`,
   `Append(path)`, and `Stdout` for standard error, `2>&1`.
   `Command.start` opens the files in deox and hands the runtime
   three codes: `dx_rt_spawn` (deox_os_posix.c and deox_os_windows.c,
   declared in deox_sys.h with the `DX_STREAM_*` codes) makes a pipe
   only where asked, dups a descriptor it is given, opens the null
   device as the system names it (`/dev/null` written so is that
   device on Windows too), and refuses with `EINVAL` a NUL in the
   program, an argument, the directory or the environment. On POSIX it
   also gives the child SIGPIPE back, which the runtime ignores and a
   child would otherwise inherit ignored: without it `yes | head -1`
   ends yes with an error of its own, not the signal. `dx_rt_pipe`
   makes the blocking pipe two stages share. `Pipeline` (`pipeline(stages)`,
   `pipe`, `input`, `dir`, `env`, `timeout`) and `Error` (`NotFound`,
   `Io`, `Exit`, with `message()`) are deox in process.dx, with
   `run`, `output`, `lines`, `status` and `capture`. A stage's stream
   left `Pipe` goes where the pipeline puts it: the next or previous
   stage, the input text, the kept output, or this program's own
   stream. A stage's standard error left `Pipe` is copied to this
   program's as it arrives, and its last 4 KiB are kept for `Exit`,
   whose message is the program, the status and the last line of that
   end. The first stage in order that failed is the error, and a stage
   before the last that SIGPIPE ended has not failed. A program that
   does not start is `NotFound`, unless what is missing is the
   directory, which posix_spawn reports the same way and `Io` names.
   The tests are in posix_test.dx: `yes | head -1`; a failing middle
   stage, its error and that error under `.wrap`; the first failing
   stage's status; `> f 2>&1`, `2>> f`, `< f` and `/dev/null`;
   `input`, `dir`, `env` and `lines`; `status` and `capture`; a
   missing program, a missing directory and a NUL in an argument,
   through a pipeline and through `Command.start`; and a timeout that
   ends both stages. windows_test.dx has `/dev/null` and the NUL for
   cmd.exe; the Windows runtime's half is compiled by the Windows jobs
   of CI and was not run on Windows for this change. The package's
   tests write `Result[(), prelude.Error]`, since `Error` there now
   names `process.Error`.
2. **The literal.** A `CMDSTRING` token (internal/token,
   internal/lexer), a `CmdLit` node with its parts (internal/ast,
   internal/parser), the split and its errors in a new
   internal/checker/cmdlit.go, recorded for the generator, which builds
   the `Pipeline` in both backends as it builds an f-string; the
   formatter and the language server keep it as written. Test:
   `TestCmdLiterals` in the checker, a table of literals and their
   stages, arguments and redirections, and every error above with its
   message; a cmd/deox test that runs `process.command("printf %s {x}")` with `x`
   holding spaces, quotes, `;` and a leading `-`.

   *Done.* The lexer reads `cmd"` as a `CMDSTRING` when nothing of a
   name comes before it, as it reads an f-string, except that a
   single-quoted part is text, braces included. The parser makes a
   `CmdLit` of the text as written and the interpolations, `{x}` and
   `{..xs}`, each with its spec. internal/checker/cmdlit.go splits the
   text into words and operators, then into stages, and gives the
   errors above, the first of a literal only, since what follows a
   mistake in sh's syntax, the `)` of a `$(`, is seldom one of its
   own. It then lowers the literal to a block that builds the
   Pipeline with `process.command`, a field set for each word in the
   order written, so that the interpolations are evaluated left to
   right, and `process.pipeline`; the block is checked as any code is,
   `Info.Erased` maps the literal to it, and both backends compile the
   block, so neither has code of its own for the literal. Its names
   hold a `·`, which no program can spell. A word is a string literal,
   or an f-string of its text and interpolations; `{..xs}` is a for
   loop that pushes each element formatted. Two of the errors are
   given where the block is checked, with the literal's text: a list
   written `{x}`, in the f-string's check, and `{..n}` of a value that
   is not a list, an array or a slice, in the for loop's. The literal
   takes the name os/process is imported under, an alias included,
   and a package-level `let` may be one. The formatter keeps the text
   as written and formats the interpolations, the language server
   counts a literal as a use of the process import, and the
   tree-sitter grammar, vim and VS Code read it. Found on the way: a
   stage whose file of a redirection could not be opened was
   `NotFound` of the program, as posix_spawn's ENOENT is; it is now
   `Io`, "cannot open PATH". `TestCmdLiterals` (internal/checker) is a
   table of literals and their stages, every error with its message
   and position, and the literal without the import;
   `TestCmdLiteralChecks` accepts an alias, values of each kind, and
   `cmd` as a name; `TestCmdLiteralArguments` (cmd/deox) runs
   testdata/cmdlit.dx under both backends with arguments that hold
   spaces, quotes, `;`, `&&`, `$HOME`, `*`, backquotes, an empty one
   and a leading `-`, each reaching printf as it is, and a pipe, a
   redirection to a file and two failing stages; posix_test.dx has
   the missing file.

   *Renamed.* The literal was first spelled `cmd"..."`; it is now
   `process.command("...")`, the one-argument form of the package's
   own function, so that what builds a command reads as the package
   that runs it. The lexer reads the string after `X.command(` with
   the literal's rules, on trial: it is a `CMDSTRING` only when it
   reads without an error and `)` follows its closing quote, and
   otherwise an ordinary string, as in `process.command("ls", args)`.
   The parser makes `X.command(CMDSTRING)` a `CmdLit` whose `Recv` is
   `X`. The checker confirms that `X` is `os/process`; for another
   value it reads the text back as a plain string and checks the
   ordinary call, which `Call` then holds for the backends. A
   one-argument `process.command` whose argument is not a literal is
   refused with the reason, and a literal whose text does not read as
   one gets that error; `cmd"..."` is refused with the new spelling.
   `TestCommandLiteralSpelling` (internal/checker) has each case, and
   testdata/cmdlit.dx a method `command` called with a string that
   the literal's rules would read otherwise.
3. **Script mode.** The parser accepts statements in a file whose
   first line is `#!`; the checker gives them the implicit `main`; the
   driver runs any file that starts with `#!` (cmd/deox/help.go).
   Test: `TestScript` in cmd/deox: a script with `?` at the top level
   exits 1 with the error; a top-level `let` used from a function is
   refused with its fix; a script without the `.dx` suffix runs from
   PATH.
   *Done.* The parser reads a statement at the top level of a file
   whose first two bytes are `#!` into the file's `Stmts`, beside its
   `Decls`; a `let` there is a statement, and a word that opens a
   declaration, `fn`, `import`, `const` and the rest, still opens one.
   In any other file a statement at the top level is the error that
   says to put it in `fn main` or make the file a script, with the edit
   that adds the `#!` line. internal/checker/script.go writes the
   script's main, `fn main() -> Result[(), prelude.Error]`, of the
   statements in order and a `return Ok` unless the last one never
   falls through, and adds it to the file's declarations, so the
   backends compile it as any main; `prelude.Error` is the boxed one
   however the script names its own types. A name a top-level `let`
   binds, used from a function, is the error that says to pass it as a
   parameter; a closure within the top level sees it. A `fn main`
   beside the statements, a script checked with other files of its
   directory, and a script imported are errors. The formatter prints
   the statements where they stand among the declarations, and the
   tree-sitter grammar reads them. `deox FILE` runs a file of any name
   that starts with `#!` and is not named as a command is. Tests:
   `TestScript` (cmd/deox) runs a script without the suffix through
   its `#!` line, its arguments passed on, under both backends, where
   a `?` that fails at the top level prints `error: not found` and
   exits 1 and a `return Ok` there ends it with 0, and a function that
   uses a top-level `let` is refused with the message; testdata/err
   has scriptlet.dx, scriptmain.dx and toplevelstmt.dx;
   `TestScriptAlone` (internal/checker) refuses a script among other
   files; the corpus of the grammar has a script. A script's panic
   trace shows only the frames of `.dx` files, so one without the
   suffix has none yet (internal/cgen/runtime/deox.c).
4. **The script cache.** In cmd/deox/runcmd.go, the key above and an
   exec from the cache. Test: a second run of an unchanged script does
   not run the front end, an edit or another `DEOX_CFLAGS` does; the
   figures of the table, before and after, in bench/RESULTS.md.

   *Done* as step 2 of docs/startup.md, whose *Done* paragraph says
   what the key holds.
5. **Reaping without polling.** `dx_rt_wait` polls `waitpid` with a
   backoff up to 10 ms, which a script of many short commands pays at
   each one. A pidfd on Linux and `EVFILT_PROC` on the BSDs and macOS,
   in the poller, wake the waiting task instead. Test: a thousand runs
   of `true`, timed before and after.
   *Done.* `dx_rt_wait` (deox_os_posix.c) tries `waitpid` without
   waiting first; for a child still running it takes a descriptor
   that turns readable when the child exits, a pidfd from
   `pidfd_open` on Linux and, on macOS and the BSDs, a kqueue of its
   own with `EVFILT_PROC` and `NOTE_EXIT` registered, whose
   descriptor is readable once it holds the event. `dx_wait_fd` parks
   the task on it as on any descriptor, and the `waitpid` that
   follows reaps the child. Where there is no such descriptor, a
   kernel before 5.3, a seccomp filter that refuses the call, or a
   child gone before the kqueue could watch it, and under simulation,
   the wait polls as before. Windows waits as it did. Tests:
   `children_waited_for_at_once_each_get_their_status` (posix_test.dx)
   waits for sixteen children at once, each in a task of its own, that
   end in another order than they started, one by `SIGKILL`, and each
   wait gets its child's status. `bench/reap/reap.dx` runs `true` a
   thousand times; bench/RESULTS.md has the figures before and after.
6. **The lint for shells within.** The warning of the section above,
   and `process.quote`. Test: the warning for `sh -c {x}` and `ssh {h}
   {x}`, none for `sh -c 'echo hi'`.
   *Done.* This is the compiler's first warning, and with it the
   class: `Info.Warnings`, printed by `deox check`, `build` and `run`
   as `FILE:LINE:COL: warning: ...` without failing them, and a
   diagnostic of severity Warning in the language server (SPEC §10).
   internal/checker/cmdlint.go looks through each stage for a shell,
   `sh`, `bash`, `dash`, `zsh`, `ksh`, `mksh` or `ash` by the last
   element of its path, and takes the word after `-c` or a cluster
   holding `c` as the script; for `ssh` it skips the options, with the
   value of those that take one, then the host, and takes every word
   after it. An interpolation in such a word is the warning, which
   names `process.quote` with the interpolation as written, unless
   it is a call of `process.quote` or an f-string whose
   interpolations all are. `process.quote` is deox in process.dx:
   the value in single quotes, each `'` in it written `'\''`. Tests:
   `TestCmdShellLint` (internal/checker) has the warning and its
   position for `sh -c {x}`, `bash -ec`, `sudo -u app sh -c`, `ssh {h}
   {x}` and a spread after `ssh -p 2222 -o ...`, and none for `sh -c
   'echo hi'`, the arguments after a script, a quoted value alone or
   in an f-string, the host, `echo sh {x}` and `grep -c {x}`;
   `TestCmdShellWarning` (cmd/deox) runs `deox check` and `deox run`
   on one, which print it and succeed; `TestDiagnostics`
   (internal/lsp) has it as a warning at the interpolation;
   `quote_is_read_back_by_a_shell_as_it_is` (posix_test.dx) passes
   fifteen values, quotes, `$`, backquotes, newlines and an empty one
   among them, through `sh -c "printf %s ..."` and gets each back.

## Open questions

- **A long command.** A literal is one line, as a string is.
- **A script's status** when a command failed: 1, or the command's own.
- **Standard error as a terminal.** A stage's standard error is a
  pipe, so that its end can be kept, and programs that colour their
  output when it is a terminal stop doing so. When the program's own
  standard error is a terminal, passing it through and keeping nothing
  may be the better default.
- **Dependencies for a script**, through a manifest in a comment under
  the `#!` line, as Python's inline script metadata has.
- **Streaming.** A `start()` that gives the streams as they run.
