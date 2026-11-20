# 9. Modules, packages and the tools

## Packages

A package is a directory. Every `.aj` file in it belongs to it, and
there is no package line: the package's name is the directory's name.
`pub` exports a declaration; everything else is private to the package.

Here is a package `slug`, in a directory `textkit/slug`:

```aj file=code/09_modules/textkit/slug/slug.aj
// Slugs: text made safe for a URL path.
//
//   slug.make("Hello, World!")   // "hello-world"

/// The longest slug make returns, in bytes.
pub let max_len: size = 64

/// A lower-case slug of s: runs of anything but ASCII letters and digits
/// become one hyphen, and none is left at either end.
pub fn make(s: string) -> string {
    var out = strbuf()
    var gap = false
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
    return out.into_string()
}

fn lower(c: u8) -> u8 {
    if c >= 'A' && c <= 'Z' { return c + 32 }
    return c
}

fn is_word(c: u8) -> bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
```

The `//` comment that opens the file is the package's overview, and a
`///` comment documents the declaration below it. `aljuna doc` prints
both:

```sh
aljuna doc slug          # in textkit/: the package
aljuna doc slug make     # one declaration in full
aljuna doc -html -o site slug
```

## Modules

A module is a directory tree with an `aljuna.mod` at its root. The file
gives the module its import prefix:

```text file=code/09_modules/textkit/aljuna.mod
module example.com/textkit
```

A package is imported by the module's prefix followed by its directory:
`import "example.com/textkit/slug"`. A path whose first element has no
dot, like `strings` or `os`, is the standard library and needs no
manifest.

A second module, `app`, uses the first. Its manifest names the
dependency and where to find it, here a directory next to it:

```text file=code/09_modules/app/aljuna.mod
module example.com/app
require example.com/textkit ../textkit
```

```aj file=code/09_modules/app/cmd/slugify/main.aj
import "example.com/textkit/slug"
import "os"

fn main() {
    let args = os.args()
    if args.len() < 2 {
        eprint("usage: slugify TEXT...")
        os.exit(2)
    }
    for i in 1..args.len() {
        print(slug.make(args[i]))
    }
}
```

```sh
cd app
aljuna build -o slugify cmd/slugify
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

```text git=aljuna.mod
module example.com/app
require example.com/textkit https://git.example.com/textkit.git v0.1.0
```

The compiler never touches the network. Building now stops with:

```text
cmd/slugify:0:0: example.com/app requires example.com/textkit from git, but there is no aljuna.lock: run aljuna get
```

`aljuna get .` fetches each git dependency into the module cache and
writes two files next to the manifest. `aljuna.lock` pins every module
of the build to a commit:

```text git=aljuna.lock
// Written by aljuna get: every git dependency of the build, direct or not, pinned to a commit.
example.com/textkit https://git.example.com/textkit.git v0.1.0 90276db58a0a82ad3997e273bda34764a1b1883e
```

and `aljuna.sum` records the hash of what was fetched, the tree and its
manifest, as `go.sum` does:

```text git=aljuna.sum
example.com/textkit 90276db58a0a82ad3997e273bda34764a1b1883e h1:ecd5ae48aac14ca90f83eb2b9d508e0eb5cc392d153009d4842b0d2e5d2cc95e
example.com/textkit 90276db58a0a82ad3997e273bda34764a1b1883e/aljuna.mod h1:ed5a08cc33413c46bbef708ef235918fd70a6b58d9f583de6af22d50989a879c
```

Commit both. From then on the build uses exactly those commits, and
`aljuna get` stops if a repository serves something else for one of
them.

`aljuna mod tidy` removes the requires that nothing imports and brings
both files up to date. `aljuna mod verify` hashes the cache again and
compares it with `aljuna.sum`:

```text
example.com/textkit at 90276db58a0a: ok
```

## Tests

A test is a function marked `@test` in a file whose name ends in
`_test.aj`. It fails by panicking, which is what `assert` does, or by
returning an `Err`. Test files are part of the package, so they see its
private names.

```aj file=code/09_modules/textkit/slug/slug_test.aj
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
aljuna test slug
```

```text test=code/09_modules/textkit/slug
ok   plain_words (7ms)
ok   is_bounded (7ms)
ok: 2 passed
```

Each test runs in a process of its own, so one that crashes does not
take the others with it.

## Benchmarks and coverage

A `@bench` function takes an iteration count and runs its body that
many times. `aljuna test -bench slug` runs the tests, then each
benchmark, and reports the time per iteration:

```text
bench make_short                              114 ns/op  (6400000 iterations)
```

`aljuna test -cover slug` adds the share of the package's statements
the tests ran to the last line, `ok: 2 passed, coverage: 100.0% of
statements`. To see which ones, keep the profile:

```sh
aljuna test -cover -coverprofile=cover.out slug
aljuna cover -func=cover.out
aljuna cover -html=cover.out -o cover.html
```

```text
slug/slug.aj:10:	make		100.0%
slug/slug.aj:27:	lower		100.0%
slug/slug.aj:32:	is_word		100.0%
total:			(statements)	100.0%
```

Run `aljuna cover` from the module's root: the profile names files by
their path from there.

## Profiling

Any program writes a CPU profile when `ALJUNA_CPUPROFILE` names a file,
and `aljuna prof` reads it. Build with `-profile` to get whole call
stacks. Take a program that is slow on purpose:

```aj file=code/09_profile.aj
fn is_prime(n: int) -> bool {
    if n < 2 { return false }
    var d = 2
    while d * d <= n {
        if n % d == 0 { return false }
        d += 1
    }
    return true
}

fn count_primes(limit: int) -> int {
    var count = 0
    for n in 0..limit {
        if is_prime(n) { count += 1 }
    }
    return count
}

fn main() {
    print(f"{count_primes(3000000)} primes below 3000000")
}
```

```sh
aljuna build -profile -o primes primes.aj
ALJUNA_CPUPROFILE=cpu.prof ./primes
aljuna prof cpu.prof
```

```text
216816 primes below 3000000
Type: cpu (nanoseconds)
Duration: 1.39s, sampled 1.13s (81.37%)
Total: 1.13s in 6 stacks
      flat    flat%     sum%        cum     cum%  function
     1.13s  100.00%  100.00%      1.13s  100.00%  main.is_prime
       0ns    0.00%  100.00%      1.13s  100.00%  aj_task_entry
       0ns    0.00%  100.00%      1.13s  100.00%  main.count_primes
       0ns    0.00%  100.00%      1.13s  100.00%  main.main
```

The times are from one run on one machine; yours will differ.
`aljuna prof -tree` prints the call tree and `-html OUT` writes a flame
graph. `ALJUNA_MEMPROFILE=FILE` does the same for allocations. The file
is in pprof's format, so `go tool pprof` reads it too.

## Debugging

`aljuna build -g` makes a build that gdb and lldb follow in the `.aj`
source: breakpoints by file and line or by function, stepping by
statement, and values, backtraces and tasks shown as the source reads.
The build carries a script that teaches gdb all of this; gdb loads it
once you have told it to trust the directory, with a line in
`~/.config/gdb/gdbinit`:

```
add-auto-load-safe-path /home/me/src
```

```sh
aljuna build -g -o primes primes.aj
gdb ./primes
```

```
(gdb) break primes.aj:14
(gdb) run
Thread 4 "primes" hit Breakpoint 1, aje_main_f_count_primes (p_limit=3000000) at primes.aj:14
14	        if is_prime(n) { count += 1 }
(gdb) bt
#0  main.count_primes (limit=3000000) at primes.aj:14
#1  0x000055555557041c in main.main () at primes.aj:20
(gdb) aljuna-locals
limit = 3000000
count = 0
n = 0
(gdb) break main.is_prime
(gdb) continue
(gdb) bt
#0  main.is_prime (n=0) at primes.aj:2
#1  0x0000555555570330 in main.count_primes (limit=3000000) at primes.aj:14
#2  0x000055555557041c in main.main () at primes.aj:20
(gdb) info tasks
  Id   State                          Where
* 1    running on worker 1 (thread 4) main.is_prime at primes.aj:2
```

`aljuna-locals` lists a frame's variables under their own names; a
string, a list, an enum or a struct prints as you would write it.
`info tasks` lists every task and what it waits on, and `task N` shows
the stack of one that is parked. Under gdb's own commands, `print` and
`info locals`, a variable goes by the name of the generated C: a local
is its name and a number, `count_1`, a parameter `limit` is `p_limit`,
and the function is `aje_main_f_count_primes`, which is also what gdb
calls it on the line it prints when the program stops.
[Debugging](../debugging.md) has the rest: lldb, core files after a
panic, and what `step` does.

A panic prints the stack of the task that panicked. In a `-g` build the
frames carry files and lines.

## The rest of the driver

`aljuna run PATH ARG...` builds a program into the cache and runs it
with the arguments, which is the quick way to try a file. `aljuna
version` says which compiler this is and which C compiler it will use.
`aljuna fmt -` formats standard input to standard output, for an editor
that formats a buffer.

`aljuna test DIR/...` tests every package below `DIR`, a line each, and
with `-cover` reports the coverage of them all. A command's flags come
before its path, in any order: `aljuna test -p 2 -cover -backend=llvm
std/...`.

`aljuna build -target linux/arm64` cross-compiles when a C compiler for
the target is installed. `aljuna build -backend=llvm` emits LLVM IR for
your functions and needs clang 15 or later; tests and coverage work
under either backend, and the two give the same profile. `aljuna mod
vendor` copies a module's dependencies under `vendor/`, from which it
is then built without the network. `aljuna lsp` is the language
server your editor talks to.

Next: [calling C](10-calling-c.md).
