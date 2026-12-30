# 12. Modules, packages and the tools

## Packages

A package is a directory. Every `.dx` file in it belongs to it, and
there is no package line: the package's name is the directory's name.
`pub` exports a declaration; everything else is private to the package.

Here is a package `slug`, in a directory `textkit/slug`:

```dx file=code/12_modules/textkit/slug/slug.dx
// Slugs: text made safe for a URL path.
//
//   slug.make("Hello, World!")   // "hello-world"

/// The longest slug make returns, in bytes.
pub let max_len: int = 64

/// A lower-case slug of s: runs of anything but ASCII letters and digits
/// become one hyphen, and none is left at either end.
pub fn make(s: string) -> string {
    let mut out = ""
    let mut gap = false
    for i in 0..s.len() {
        if out.len() >= max_len { break }
        let c = lower(s[i])
        if is_word(c) {
            if gap && out.len() > 0 { out.push_byte('-') }
            out.push_byte(c)
            gap = false
        } else {
            gap = true
        }
    }
    return out
}

fn lower(c: u8) -> u8 {
    if c >= 'A' && c <= 'Z' { return c + 32 }
    return c
}

fn is_word(c: u8) -> bool => c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
```

The `//` comment that opens the file is the package's overview, and a
`///` comment documents the declaration below it. `deox doc` prints
both:

```sh
deox doc slug          # in textkit/: the package
deox doc slug make     # one declaration in full
deox doc -html -o site slug
```

## Modules

A module is a directory tree with an `deox.mod` at its root. The file
gives the module its import prefix:

```text file=code/12_modules/textkit/deox.mod
module example.com/textkit
```

A package is imported by the module's prefix followed by its directory:
`import "example.com/textkit/slug"`. A path whose first element has no
dot, like `strings` or `os`, is the standard library and needs no
manifest.

A second module, `app`, uses the first. Its manifest names the
dependency and where to find it, here a directory next to it:

```text file=code/12_modules/app/deox.mod
module example.com/app
require example.com/textkit ../textkit
```

```dx file=code/12_modules/app/cmd/slugify/main.dx
import "example.com/textkit/slug"
import "os"

fn main() {
    let args = os.args()
    if args.len() < 2 {
        eprintln("usage: slugify TEXT...")
        os.exit(2)
    }
    for i in 1..args.len() {
        println(slug.make(args[i]))
    }
}
```

```sh
cd app
deox build -o slugify cmd/slugify
./slugify "Hello, World!" "Ten Chapters"
```

```text
hello-world
ten-chapters
```

A module may hold several programs; each is a package with a `main`.
A package under a directory named `internal` can only be imported from
the tree that contains that directory.

## Dependencies from git

A dependency that lives elsewhere is written with the URL it is fetched
from, in full, and a version: a tag, a branch or a commit. There is no
registry and no short form.

```text git=deox.mod
module example.com/app
require example.com/textkit https://git.example.com/textkit.git v0.1.0
```

The compiler never touches the network. Building now stops with:

```text
cmd/slugify:0:0: example.com/app requires example.com/textkit from git, but there is no deox.lock: run deox get
```

`deox get .` fetches each git dependency into the module cache and
writes two files next to the manifest. `deox.lock` pins every module
of the build to a commit:

```text git=deox.lock
// Written by deox get: every git dependency of the build, direct or not, pinned to a commit.
example.com/textkit https://git.example.com/textkit.git v0.1.0 913c06dad72794b6055e601c12f0114e7a8e7a67
```

and `deox.sum` records the hash of what was fetched, the tree and its
manifest, as `go.sum` does:

```text git=deox.sum
example.com/textkit 913c06dad72794b6055e601c12f0114e7a8e7a67 h1:56820ed0879ea112d85747591095822af62917348ca6cca7fff8d18b641533e2
example.com/textkit 913c06dad72794b6055e601c12f0114e7a8e7a67/deox.mod h1:ed5a08cc33413c46bbef708ef235918fd70a6b58d9f583de6af22d50989a879c
```

Commit both. From then on the build uses exactly those commits, and
`deox get` stops if a repository serves something else for one of
them.

`deox mod tidy` removes the requires that nothing imports and brings
both files up to date. `deox mod verify` hashes the cache again and
compares it with `deox.sum`:

```text
example.com/textkit at 90276db58a0a: ok
```

## Tests

A test is a function marked `@test` in a file whose name ends in
`_test.dx`. It fails by panicking, which is what `assert` does, or by
returning an `Err`. Test files are part of the package, so they see its
private names.

```dx file=code/12_modules/textkit/slug/slug_test.dx
import "strings"

@test fn plain_words() {
    assert(make("Hello, World!") == "hello-world", make("Hello, World!"))
    assert(make("  a  b  ") == "a-b", "spaces at the ends")
    assert(make("") == "", "empty")
}

@test fn is_bounded() {
    let long = strings.repeat("ab ", 100)
    assert(make(long).len() <= max_len, "longer than max_len")
}

@bench fn make_short(n: int) {
    for _ in 0..n { discard make("The Quick Brown Fox") }
}
```

```sh
deox test slug
```

```text test=code/12_modules/textkit/slug
ok   plain_words (2ms)
ok   is_bounded (1ms)
ok: 2 passed
```

Each test runs in a process of its own, so one that crashes does not
take the others with it.

A doc comment can carry an example. Write a line that says `Example:`
and nothing else, then the code, indented further:

```dx fragment
/// The slug of s.
///
/// Example:
///
///     assert(slug.make("Hello, World!") == "hello-world", "the slug")
pub fn make(s: string) -> string {
```

The example is written as code that imports the package would be,
with `slug.make`. `deox test` runs it as a test of its own,
`example_make`, so an example that no longer works fails the build of
the tests. `deox doc` shows it as it is written.

## Benchmarks and coverage

A `@bench` function takes an iteration count and runs its body that
many times. `deox test -bench slug` runs the tests, then each
benchmark, and reports the time per iteration:

```text
bench make_short                              114 ns/op  (6400000 iterations)
```

`deox test -cover slug` adds the share of the package's statements
the tests ran to the last line, `ok: 2 passed, coverage: 100.0% of
statements`. To see which ones, keep the profile:

```sh
deox test -cover -coverprofile=cover.out slug
deox cover -func=cover.out
deox cover -html=cover.out -o cover.html
```

```text
slug/slug.dx:10:	make		100.0%
slug/slug.dx:27:	lower		100.0%
slug/slug.dx:32:	is_word		100.0%
total:			(statements)	100.0%
```

Run `deox cover` from the module's root: the profile names files by
their path from there.

## Fuzzing

A `@fuzz` function takes an input and fails by panicking. Put one in a
test file to say that something must hold for every input, such as a
parser that never panics:

```dx fragment
@fuzz fn make_is_bounded(text: string) => assert(make(text).len() <= max_len, "longer than max_len")
```

`deox test` runs it on the empty input and on each file of
`testdata/fuzz/make_is_bounded`, its corpus. `deox test
-fuzz=make_is_bounded -fuzztime=1m slug` makes inputs for a minute,
guided by which code each one reaches. When one makes the function
fail, it is written into the corpus and the run stops; from then on
`deox test` fails on that input until the bug is fixed, so the file
belongs in the repository.

## Profiling

Any program writes a CPU profile when `DEOX_CPUPROFILE` names a file,
and `deox prof` reads it. Build with `-profile` to get whole call
stacks. Take a program that is slow on purpose:

```dx file=code/12_profile.dx
fn is_prime(n: int) -> bool {
    if n < 2 { return false }
    let mut d = 2
    while d * d <= n {
        if n % d == 0 { return false }
        d += 1
    }
    return true
}

fn count_primes(limit: int) -> int {
    let mut count = 0
    for n in 0..limit {
        if is_prime(n) { count += 1 }
    }
    return count
}

fn main() => println(f"{count_primes(3000000)} primes below 3000000")
```

```sh
deox build -profile -o primes primes.dx
DEOX_CPUPROFILE=cpu.prof ./primes
deox prof cpu.prof
```

```text
216816 primes below 3000000
Type: cpu (nanoseconds)
Duration: 1.39s, sampled 1.13s (81.37%)
Total: 1.13s in 6 stacks
      flat    flat%     sum%        cum     cum%  function
     1.13s  100.00%  100.00%      1.13s  100.00%  main.is_prime
       0ns    0.00%  100.00%      1.13s  100.00%  dx_task_entry
       0ns    0.00%  100.00%      1.13s  100.00%  main.count_primes
       0ns    0.00%  100.00%      1.13s  100.00%  main.main
```

The times are from one run on one machine; yours will differ.
`deox prof -tree` prints the call tree and `-html OUT` writes a flame
graph. `DEOX_MEMPROFILE=FILE` does the same for allocations. The file
is in pprof's format, so `go tool pprof` reads it too.

## Debugging

`deox build -g` makes a build that gdb and lldb follow in the `.dx`
source: breakpoints by file and line or by function, stepping by
statement, and values, backtraces and tasks shown as the source reads.
The build carries a script that teaches gdb all of this; gdb loads it
once you have told it to trust the directory, with a line in
`~/.config/gdb/gdbinit`:

```
add-auto-load-safe-path /home/me/src
```

```sh
deox build -g -o primes primes.dx
gdb ./primes
```

```
(gdb) break primes.dx:14
(gdb) run
Thread 4 "primes" hit Breakpoint 1, dxe_main_f_count_primes (p_limit=3000000) at primes.dx:14
14	        if is_prime(n) { count += 1 }
(gdb) bt
#0  main.count_primes (limit=3000000) at primes.dx:14
#1  0x000055555557041c in main.main () at primes.dx:20
(gdb) deox-locals
limit = 3000000
count = 0
n = 0
(gdb) break main.is_prime
(gdb) continue
(gdb) bt
#0  main.is_prime (n=0) at primes.dx:2
#1  0x0000555555570330 in main.count_primes (limit=3000000) at primes.dx:14
#2  0x000055555557041c in main.main () at primes.dx:20
(gdb) info tasks
  Id   State                          Where
* 1    running on worker 1 (thread 4) main.is_prime at primes.dx:2
```

`deox-locals` lists a frame's variables under their own names; a
string, a list, an enum or a struct prints as you would write it.
`info tasks` lists every task and what it waits on, and `task N` shows
the stack of one that is parked. Under gdb's own commands, `print` and
`info locals`, a variable goes by the name of the generated C: a local
is its name and a number, `count_1`, a parameter `limit` is `p_limit`,
and the function is `dxe_main_f_count_primes`, which is also what gdb
calls it on the line it prints when the program stops.
[Debugging](../debugging.md) has the rest: lldb, core files after a
panic, and what `step` does.

A panic prints the stack of the task that panicked. In a `-g` build the
frames carry files and lines.

## The rest of the driver

`deox run PATH ARG...` builds a program into the cache and runs it
with the arguments, which is the quick way to try a file. `deox
version` says which compiler this is and which C compiler it will use.
`deox fmt -` formats standard input to standard output, for an editor
that formats a buffer.

`deox fix PATH` makes the changes the compiler's errors spell out when
there is one change to make: `mut` for `var`, `mut` on a `let` that is
assigned, `&` on an argument to a mut parameter, an import nothing
uses removed, and what another language's spelling becomes in deox:
`let` for `:=`, `None` for `nil`, `xs.len()` for `xs.len`, an f-string
for `println("x = {}", x)`. It checks again after each round and prints a line for
each fix, and names an error it has no fix for, with status 1; `deox
fix -n` lists them and writes nothing. Your editor
offers the same fixes, and the arms a match lacks, as quick fixes.

`deox test DIR/...` tests every package below `DIR`, a line each, and
with `-cover` reports the coverage of them all. A command's flags come
before its path, in any order: `deox test -p 2 -cover -backend=llvm
std/...`.

`deox build -target linux/arm64` cross-compiles when a C compiler for
the target is installed. `deox build -backend=llvm` emits LLVM IR for
your functions and needs clang 15 or later (17 or later inlines across
the C it still links); tests and coverage work
under either backend, and the two give the same profile. `deox mod
vendor` copies a module's dependencies under `vendor/`, from which it
is then built without the network. `deox lsp` is the language
server your editor talks to.

Next: [calling C](13-calling-c.md).
