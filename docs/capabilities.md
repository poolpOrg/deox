# Capabilities per package: a design sketch

Status: built. Steps 1 to 7 of "How it would be built" are done, and
their *Done* paragraphs say what was built and how it is tested:
`@builtin` is the standard library's alone, the checker records what
each function uses, `deox audit` reports it, and a manifest's `allow`
lines are enforced. It is
written to find out whether the checker can tell, from the source
alone, what each dependency of a program can do to the world outside
it, and refuse a build where a dependency can do more than its
manifest allows.

Issue: [#19](https://github.com/poolpOrg/deox/issues/19).

## Why

A dependency runs with all the authority of the program that imports
it. A JSON library can read `~/.ssh`, a logging package can open a
socket, a date library can start a process, and nothing in a build
says so. SPEC §8.3 makes a build reproducible and its sources
verifiable: `deox.sum` proves that the code is what was pinned. It
says nothing about what that code does.

Three kinds of reader want that answer:

- **Security auditors**, who review a dependency once and want to know
  when a new version reaches for more than the one they read.
- **DevOps**, who want the build to refuse a dependency that starts
  reading the environment on a host that holds credentials.
- **Agent builders**, who run tool code a model wrote: a fetcher should
  reach the network and nothing else, without anyone reading it.

What other languages do:

- **Deno** grants permissions to the process at run time
  (`--allow-net`): a program that needs the network gives it to every
  dependency.
- **Java's SecurityManager** granted permissions per code source and
  checked them at run time by inspecting the stack. It was deprecated
  in Java 17 and disabled in Java 24: policies were hard to write, so
  few were; `doPrivileged` made each check depend on who was on the
  stack; reflection reached around it; and every check cost time.
- **cargo-vet** records who audited a crate at a version, not what it
  does. **cackle** is closer: it reads from the compiled objects which
  APIs each crate references and checks them against a per-crate
  policy, and must sandbox build scripts and procedural macros.
- **Go's capslock** builds a call graph and reports the capabilities
  each package reaches (files, network, exec, unsafe pointers, cgo,
  reflection). It reports and does not enforce, and `reflect` and
  `unsafe` make its graph approximate.
- **The WebAssembly component model** isolates components in separate
  memories, each with only the handles it imports: the strongest of
  these, and the costliest, since every boundary copies.

deox is placed to do this statically and exactly, for reasons it
already has:

- Nothing runs at build time: no build scripts, no procedural macros,
  and `@embed` reads only below its package (SYNTAX.md §16).
- There is no reflection at run time; docs/reflection.md unrolls into
  ordinary code, which the checker sees.
- Every unsafe region and every foreign declaration is marked in the
  source (SPEC §2.7, §9).
- What touches the operating system is a short list: the `@builtin`
  functions of the standard library and the `extern "c"` functions a
  package declares. The checker resolves every call to one.

## The idea

A **capability** is a kind of authority over the world outside the
program:

- `fs`: naming a file or directory, to open, change or list it.
- `net`: opening a connection or a listener by address.
- `env`: reading the environment, where credentials live.
- `process`: starting a process, sending a signal, installing a
  signal handler.
- `ffi`: declaring a C function, importing a header, linking a library.
- `unsafe`: an `unsafe` block.
- `clock` and `random`: the wall clock and the system's entropy, which
  harm nothing but make output depend on more than input. The
  monotonic clock, `time.now`, is neither: it is a timer.

The checker computes, for every function, the capabilities its code
can exercise, and for every package the union over its functions. The
root manifest says what each dependency may use. A build in which a
dependency uses more is refused.

The rule that makes this cheap: **a capability is acquired by name,
and a handle once held is not one**. `os.open(path)` uses `fs`;
`f.read_all()` on an `os.File` that the caller was handed uses
nothing. `net.dial(addr)` uses `net`; `c.write(data)` on a `Conn` does
not. A library that reads from an `io.Reader`, parses a tar stream or
speaks HTTP over a connection it is given needs no grant at all, which
is most of them. This is the object-capability discipline: authority
moves by passing values, and only the function that makes a handle
from a name is a root.

## The manifest

```
module example.com/app
require example.com/lib ../lib
require example.com/net https://host/net.git v1.2.0
require example.com/zstd https://host/zstd.git v0.3.1

allow example.com/lib fs
allow example.com/net net clock
allow example.com/zstd ffi unsafe
allow example.com/app/tools net
```

`allow PREFIX CAP...` grants the packages under PREFIX the
capabilities listed, and `allow PREFIX none` grants nothing. A package
takes the line with the longest prefix that matches its path, the
rule by which imports already resolve (SPEC §8.1, `resolveImport` in
internal/checker/module.go), so a line may name a module or one of
its packages.

- A manifest with no `allow` line checks nothing, as today. Once it
  has one, every dependency is checked, and one that no line names is
  granted nothing.
- The root module's packages are checked only where a line names
  them. A line such as `example.com/app/tools` is how a program
  confines the code it did not write by hand.
- Only the root manifest's lines count, as only the root resolves
  versions (§8.3).

`deox mod allow DIR` writes a line for each dependency that has none,
with what it uses today. That is how an existing module adopts this:
the lines record the present, and a later version that reaches for
more is refused.

## The roots, in the standard library

The standard library is where every capability starts. Its roots are
listed in one table in the checker (internal/checker/caps_roots.go),
by package and function, and a test fails when a `@builtin` or an
`extern "c"` of the library is missing from it. From the library as it
is:

| capability | roots |
|---|---|
| `fs` | `os`: `open`, `open_with`, `create`, `append`, `read_file`, `write_file`, `remove`, `stat`, `lstat`, `list_dir`, `read_dir`, `mkdir`, `rmdir`, `rename`, `chmod`, `chown`, `lchown`, `symlink`, `read_link`, `hard_link`, `truncate`, `set_modified`, `mkfifo`, `sync_dir`, `cwd`, `chdir`; `database/sqlite`: `open`, `open_with`; `runtime`: `start_cpu_profile`, `write_heap_profile`; `crypto/tls`: the C functions that load the files a `tls.Config` names |
| `net` | `net`: `listen`, `dial`, `dial_until`, `bind_udp`; `web`: `request` |
| `env` | `os`: `env` |
| `process` | `os/process` and `os/pty`: the builtin `rt_spawn`, which `Command.start` and `pty.start` call; `os`: `kill`, `notify`; `os/term`: `window_changes` |
| `clock` | `time`: `unix_nanos`, `local_offset` |
| `random` | `crypto/rand`: `bytes`; `math/random`: `entropy`; `os`: `entropy`; OpenSSL's own draws, in the C functions that make a key, sign (an ECDSA nonce, RSA's blinding) or pad OAEP (`crypto/pkey`), that sign a certificate or a request (`crypto/x509`), and that run a TLS handshake (`crypto/tls`); `crypto/pkey`: `Key.private_encrypted_der`, an encrypted key's salt and IV |

Where OpenSSL would read the clock inside C, the library reads it in
deox and passes it: `x509.Certificate.verify` and a TLS context that
verifies call `time.unix` and give OpenSSL the time, so they are
`clock` by that call. `verify` is `clock` whatever its options say,
since a function's set does not depend on its arguments;
`Certificate.verify_at`, which takes the time from the options and
never reads the clock, uses nothing.

Everything else in the library is computed from these: `os.walk`,
`os.glob`, `os.copy_file` and `time.load_zone` use `fs` because they
call `list_dir` and `open`; `net/http.get` uses `net` because
it dials; the disk halves of `archive`, `tar` and `zip`
(`archive_disk.dx`, `tar_disk.dx`, `zip_disk.dx`) use `fs`, and their
readers and writers over a stream use nothing. The unit is the
function, not the package: `tar.reader` needs no grant and
`Writer.add_tree` needs `fs`, in one package.

Not capabilities: `print`, the standard streams a process is given,
`os.args()`, `os.exit`, `os.pid`, the monotonic `time.now`,
`time.sleep`, starting a task (std/task) and channels.

A table entry stops the walk. `sqlite.open` and `sqlite.open_memory`
both call C's `sqlite3_open_v2`; the table says that the first uses
`fs` and the second nothing. The library's own `unsafe` and `extern
"c"` (in `crypto/pkey`, `crypto/tls`, `crypto/x509`, `database/sqlite`
and `ffi`) are never charged to a caller as `ffi` or `unsafe`.

## What a function uses

A function uses the capabilities of what it **names**, transitively:

- a function it calls, or names as a value;
- the methods of a type it converts to an interface, those the
  interface has;
- the methods a bound requires of a type argument it chooses, at a
  call or an instantiation of a generic: an interface's methods and
  statics, those a marker reaches (`equals`, `compare`, `hash`,
  `format`, the arithmetic operators), and for `fields[...]` or
  `variants[...]` those its alternatives reach of each field's type;
  and at a call, the type argument's drop, since a generic may make a
  value from the type alone, a decoder, and let it go;
- the closures written in its body, which are its code;
- its own `unsafe` blocks, `extern "c"` declarations, header imports
  and `link` lines, for `unsafe` and `ffi`.

A call through an interface, a function value or a bound names
nothing: the code that runs was named by whoever made the value. The
drop of a value is charged where the value is made, as its methods
are where it is boxed: a library that lets go of an interface value,
a closure or a `T` it was given uses nothing for it.

Package-level initialisers and default arguments are code of the
package that declares them: a default is evaluated at each call but
written in the callee's scope (SYNTAX.md §5b), and charged there.

## The capability travels with the code that is defined

The question in every case below is the same: whose code names the
root?

**Generics.** A generic function is compiled where it is used, into
the importing package's unit (§8.1, §8.7). Its capabilities are still
those of the package that wrote it:

```dx fragment
// example.com/cache
pub interface Store {
    fn save(mut, key: string, value: string) -> Result[(), io.Error]
}

pub fn remember[S: Store](s: mut S, key: string, value: string) -> Result[(), io.Error] {
    return s.save(key, value)
}

// example.com/app
struct DiskStore { dir: string }

fn (d: mut DiskStore) save(key: string, value: string) -> Result[(), io.Error] {
    return os.write_file(f"{d.dir}/{key}", value)
}

cache.remember(&store, "k", "v")?
```

`remember` calls `save` through its bound, which names nothing, so
`example.com/cache` uses nothing and can be granted nothing. The call
in the app chooses `DiskStore` for `S`, which names `DiskStore.save`,
which calls `os.write_file`: the app uses `fs`. Had `remember` called
`os.write_file` itself, `cache` would use `fs`, whoever instantiated
it.

**Function values and interfaces.** A retry helper that calls a
closure it was given uses nothing. The closure is written in its
caller, and its body is the caller's code. An `io.Reader` handed to a
parser is the same: the parser calls `read` through the interface,
and the conversion of an `os.File` to `io.Reader` names only methods
of a handle, which use nothing.

**Why this is sound.** A root runs only when it is called. A call is
direct, and then its target is a name in some package's source; or it
goes through a value, and the value was made from a name or a
function literal that is also in some package's source. Following
every name, and charging each to the package where it is written,
reaches every root that any run of the program can reach, with no run
of the program. The caller of a dynamic call is not charged: it can
run only what it was given, and whoever gave it was. A package's set
depends on its own source and its imports' sets, the order the checker
already works in (`Info.Packages`).

The exceptions are `unsafe` and `ffi`: a raw pointer can be made into
anything, and C can do anything. A grant of either says that a person
read that code, and what it is trusted to do: callers of a package
granted `ffi` or `unsafe` are charged the other capabilities on its
line and no more. `allow example.com/zstd ffi unsafe` says zstd calls
C and touches nothing else, so its callers need no grant. That is the
standard library's status, and §9's advice to wrap a foreign resource
in a safe package keeps its meaning: the wrapper is what is reviewed.

## Platform files

A file excluded by its suffix or by `@build` (SPEC §8.5) is not in the
build, and nothing in it runs, so a build checks the files its target
selects. A grant has no target: a dependency that dials only on
OpenBSD builds on Linux and is refused on OpenBSD, where it dials.
`deox audit` checks every hosted target of §8.5, so that a use in a
`_windows.dx` file is seen from Linux; `deox check` of `examples/mk`
takes 35 ms (bench/RESULTS.md), so that is cheap.

## The error

The error names the package that is over its grant, the chain from it
to the root, and the edit to the manifest:

```
lib/remote/remote.dx:22:12: example.com/lib reaches the network, and deox.mod allows it fs only
    remote.fetch calls http.get                (lib/remote/remote.dx:22:12)
    http.get is in example.com/util            (util/http/client.dx:41:9: it calls net.dial)
  if example.com/lib may use the network, change line 6 of deox.mod to
    allow example.com/lib fs net
  else use a version of example.com/lib that does not, or remove the import
```

The chain is the shortest, found as `deox mod why` finds one
(internal/modget/more.go). If `example.com/util` is not allowed `net`
either, it gets an error of its own. The first site in each package is
reported; `deox audit` lists the rest.

## deox audit

`deox audit DIR` prints, for each module of the build, what it uses
and where, every `unsafe` region and every foreign declaration and
call, and the grant it has:

```
$ deox audit .
example.com/app (the root, not checked)
  fs      app/main.dx:14:15        os.read_file
  net     app/serve.dx:9:15        net.listen

example.com/lib v1.4.0 (allowed: fs)
  fs      lib/cache/store.dx:40:12 os.write_file_atomic

example.com/zstd v0.3.1 (allowed: ffi unsafe)
  ffi     zstd/zstd.dx:3:1         link "zstd"
          zstd/zstd.dx:9:1         extern "c" fn ZSTD_compress
  unsafe  zstd/zstd.dx:51:5        in compress, 12 lines
          zstd/zstd.dx:77:5        in decompress, 9 lines (linux, openbsd)
  calls   zstd/zstd.dx:52:19       ZSTD_compress
```

SPEC §2.7 makes `unsafe` something to grep for; grep cannot say which
regions are in the build for a target, in which module and function.
`-json` writes one object per use, for a CI job to compare with the
last release, and the audit exits 1 when a grant is exceeded.

## What this does not do

- It is a check of the source, not a sandbox. A granted `net` is all of
  the network. Grants by host, path or command (`net api.example.com`)
  would need checks at run time, which this sketch avoids; OpenBSD's
  `pledge` and `unveil`, or a container, remain the way to bound the
  process as a whole, and compose with this.
- It trusts the standard library and the compiler, whose roots table
  is reviewed with them.
- What the C libraries of the standard library read by themselves to
  find the system's configuration is not charged, as the trust store
  OpenSSL finds is not: OpenSSL reads `OPENSSL_CONF` and `openssl.cnf`
  when it starts, and `SSL_CERT_FILE` and `SSL_CERT_DIR` where a
  verification uses the system's roots (`x509.system_roots`, a
  `tls.Config` with no roots); the Vulkan loader under `gpu` reads
  `VK_ICD_FILENAMES`, `VK_DRIVER_FILES`, `VK_LAYER_PATH`,
  `VK_INSTANCE_LAYERS` and the drivers' JSON files; OpenBLAS under
  `linalg/blas` reads `OPENBLAS_NUM_THREADS` and `OMP_NUM_THREADS`;
  ALSA under `audio` reads `ALSA_CONFIG_PATH`, `alsa.conf` and
  `$HOME/.asoundrc`; the C library reads `TZ` and `/etc/localtime`
  for `time.local_offset` (which is `clock`, the time zone included)
  and `/etc/hosts`, `/etc/resolv.conf`, `/etc/nsswitch.conf`,
  `RES_OPTIONS` and `HOSTALIASES` for a name `net` resolves.
- SQL that SQLite runs reads the clock (`date('now')`,
  `CURRENT_TIMESTAMP`) and the system's entropy (`random()`,
  `randomblob()`), and may spill a temporary file under `TMPDIR`,
  inside `sqlite3_step`, which is charged none: a query is not `clock`
  or `random`. An `ATTACH` from a database `sqlite.open_memory` made
  opens another in memory, not a file; one from a file database is
  behind the `fs` of `sqlite.open`.
- It says nothing about what a dependency computes. A `none` package
  can still return a wrong answer, panic, or loop.

## Alternatives not taken

- **Permissions at run time**, Deno's or Java's. Deno's are per
  process, so they cannot tell a program from its dependencies. Java's
  were per code source, and failed on their cost, their stack
  inspection and the reflection around them. A check at build time
  costs nothing when the program runs.
- **Effects in signatures** (`fn fetch() uses net`), as in Koka, or
  declared as docs/effects.md declares `@noalloc`. Every signature that
  calls through would carry them, the burden SPEC §1 goal 4 rules out,
  and here it is the root, not the author, who decides what is allowed.
- **Reachability from `main` only**, as capslock reports it. More
  precise, but a grant would then describe today's program, not the
  dependency's code, which is what an auditor reviews.
- **Charging packages by import alone.** Simple, and wrong: `os` holds
  `args` as well as `remove`.

## How it would be built

Each step stands alone, with its own test:

1. **`@builtin` for the standard library alone.** Today any package
   may declare a `@builtin` function, and the generator binds it to
   the runtime by package name and function name (`emitBuiltin`,
   internal/cgen/builtins.go): a package of a module whose directory
   is named `os` and that declares `@builtin pub fn env(name: string)
   -> Option[string]` reads the environment, unseen. `@builtin`
   outside the standard library becomes an error (`checkAttrs` and
   `inStd`, internal/checker), saying to import the standard package
   instead. Test: a module package that declares one is refused, and
   std still builds. Worth shipping even if nothing else follows.

   *Done.* `checkBuiltinAttr` (internal/checker/builtinattr.go) refuses
   `@builtin` on any declaration of a package whose directory is not
   under the standard library's root, and names the std package that
   offers the same function when there is one (`remove @builtin and
   call os.env, imported from "os"`). `TestBuiltinOutsideStd` checks
   both messages, and that the same declaration under std is accepted.
   SPEC §8.2 says so. This was bug #3.
2. **The roots table and what each function names.** A new
   internal/checker/caps.go: the table above; a record, per function,
   of what it names (from `Info.Calls`, `Info.Uses`, `Info.FuncRefs`,
   the instantiations' `Binds`, and the conversions to an interface,
   which the checker does not record today and the generator finds by
   type in `boxInto` and `lendInto`, internal/cgen/body.go); and the
   sets, computed in dependency order into `Info.Caps`. Tests:
   `TestStdRootsClassified`, which fails on a `@builtin` or `extern
   "c"` of std that the table neither lists nor marks as none;
   `TestStdCaps`, a golden list of the public functions of std with
   their sets (`sqlite.open` fs, `sqlite.open_memory` none,
   `time.load_zone` fs, `http.get` net, `tar.reader` none); and
   `TestCapsTravelWithCode`, over the generic, closure, interface and
   default-argument cases above across two packages.

   *Done.* internal/checker/caps.go computes, after each package's
   bodies and effects, a `FuncCaps` for every function: its set, the
   functions it names with the first place it names each, and its own
   sites (`unsafe` blocks, `extern "c"` declarations, and for the
   package, `link` lines, header imports and the initialisers of
   package-level values), into `Info.Caps`. Names are what an
   identifier or a selection resolves to, every call's callee, the
   defaults a call leaves out, the methods a bound asks of a call's or
   a generic type's type arguments, the `next` of a `for` over an
   iterator, an operator's method, the drops of values the function
   owns, and the methods of a value boxed into an interface, which the
   checker now records in `Info.Boxes` where it accepts the
   conversion. Sets are a least fixed point within the package; an
   import's are final by then. The roots table is caps_roots.go: every
   native of std, of every target, under the capability it acquires or
   under none, with `sqlite.open_memory` listed as none to stop the
   walk at it. `clock` and `random` roots (`time.unix_nanos`,
   `time.local_offset`, `crypto/rand.bytes`, `math/random.entropy`,
   `os.entropy`) are classified and none until step 6.
   `TestStdRootsClassified` fails on an unclassified native and on an
   entry std does not declare; `TestStdCaps` compares the public
   functions of std that use something, for linux/amd64, with
   internal/checker/testdata/caps/std.golden (`-update-caps` rewrites
   it), and checks the cases above by name; `TestCapsTravelWithCode`
   checks the generic, generic-type, closure, interface and default
   cases across two packages, each with a twin that uses none.

   What the golden shows that the sketch did not expect:
   `time.load_zone` reads `$ZONEINFO`, and `os.temp_dir` reads
   `$TMPDIR`, so both are `process`, and so is everything that makes a
   temporary file (`os.create_temp`, `os.write_file_atomic`, the
   archive extractors), and `os/term.colors`, which reads `$TERM`: the
   open question on the environment below decides whether they stay
   so. `crypto/tls.build` loads the files a `tls.Config` names
   (`SSL_CTX_load_verify_locations` and the certificate and key files,
   classified `fs`), and every context is made by it, so `tls.client`,
   `tls.dial`, `https.get` and `wss.dial` are `fs net` where
   `http.get` is `net`. (Later, OpenSSL's own clock and randomness
   were found and charged: a TLS handshake verifies at a time read in
   deox and draws random hellos and key shares, so `tls.dial` and
   `https.get` are `fs net clock random`.) Splitting `build` so that a context with no
   files names none would make them `net` again.
   `Command.start` is written over the builtin `rt_spawn`, which is the
   root; a stream of a `Command` or a `Pipeline` may name a file, so
   starting one is `fs process`, the same shape as TLS.
3. **`deox audit`.** cmd/deox/auditcmd.go and its entry in
   cmd/deox/help.go: the report above, every hosted target, `-json`.
   Test: `TestAudit` in cmd/deox over a module in testdata with a
   local dependency that has an unsafe block in a `_linux.dx` file and
   one that dials, compared with a golden report.

   *Done.* cmd/deox/auditcmd.go checks the package in DIR once for each
   target of `target.All` but `none` and merges what each build's
   `Info.Caps` says, per module. A module's lines are the places where
   its code names a function outside the module that uses something,
   under each capability of that function's set, so that a use inside
   a module is shown once, where it leaves it; its own sites, `unsafe`
   blocks with their function and length (`CapSite.End`, new) and C
   declarations, `link` lines and header imports; and, as `calls`, the
   places it names its own `extern "c"` functions. A line not found for
   every target that builds ends with those it is found for, an OS for
   all its architectures (`(linux)`), and the targets the package does
   not build for are named last; an error for the host fails the audit.
   The heading is the module with its directory or its locked version.
   `-json` writes the lines as objects, one a line. `TestAudit` runs it
   over cmd/deox/testdata/audit/app, whose dependency `fast` calls
   `strlen` and has an `unsafe` block in `sum_linux.dx`, and `fetch`
   dials, against `audit.golden` and `audit.json.golden`
   (`-update-audit` rewrites them); the dial makes the program not
   build for wasi/wasm32, which the report says. SPEC §8.3 has it.

   Until steps 4 and 5 there are no grants to show or exceed, so the
   heading has no `allowed:` and the audit exits 0 when it checks; and
   a module that calls into one with `ffi` or `unsafe` is charged them,
   as the root is for `fast.sum` in the golden.
4. **`allow` and the refusal.** `ParseManifest` in
   internal/checker/module.go reads `allow` lines; the checker compares
   each package's set with its line and reports the chain; `deox mod
   allow` in internal/modget writes the lines of today. Tests, in
   internal/checker/module_test.go: a dependency over its grant
   refused with the chain and the line; a narrower line for one
   package; a root package confined by a line; a manifest with no line
   unchanged; `deox mod allow` followed by a build that passes.

   *Done.* `ParseManifest` reads `allow PREFIX CAP...` into
   `Module.Allow`, refusing an unknown capability, `none` beside
   another, a capability twice and a prefix twice; `clock` and `random`
   are unknown until step 6. `Module.GrantOf` is the rule above: the
   longest line whose prefix matches, a dependency no line names granted
   nothing, and a root package checked only under a line at or below
   the root's prefix, so that `allow example.com none` does not confine
   the program itself. After a check, internal/checker/grants.go
   compares each package's set with its grant and reports, for each
   capability over it, an error at the first place, by file and
   position, where the package names a function of another package
   that uses it, or has a site of its own. The chain then follows, by
   the shortest way, from that function to the first function of the
   standard library or a site, each hop with its place, and the fix is
   the line to change, or to add for the dependency's module, granting
   all that the package uses, so that one edit settles every error of
   the package. The package is the unit, not the module: two packages
   of one dependency over its line get an error each, as does a package
   whose callee in another module is over its own line.
   `Config.IgnoreGrants` leaves the lines unchecked, for `deox audit`,
   which now shows each module's grant in its heading (`(allowed: fs)`,
   `(the root, not checked)`), writes the refusals of every target that
   builds to standard error and exits 1 when there is one. `deox mod
   allow` (internal/modget/allow.go) checks every package of the module,
   its tests included, for every hosted target, in parallel, and
   appends a line for each dependency that no line covers with the
   union of what its packages use, `none` when nothing.

   Tests: `TestGrants`, in internal/checker/module_test.go, over a
   module written to a temporary directory: a dependency over its grant
   refused with the chain through another module to `net.dial` and the
   line to change; the module it calls refused with the line to add; a
   narrower line for one package; a root package confined by a line
   while the main package is not; and the same tree with no line and
   with every grant, which check clean. `TestAllowLines` covers the
   manifest's refusals. `TestModAllow` writes the lines, `none` for a
   dependency that only a test file imports, keeps a line already
   there, adds a module's line beside a narrower one, and the build then
   passes. `TestAuditGrants` covers the headings and the exit status.
   SPEC §8.3 has it.
5. **Grants of `ffi` and `unsafe` as trust boundaries.** Their callers
   charged only the other capabilities of the line. Test: a safe
   wrapper over a C library granted `ffi unsafe`, used by a package
   granted none; the same wrapper granted `ffi unsafe fs` charging its
   callers `fs`.

   *Done.* After a package's sets are computed, a function of a package
   whose line grants `ffi` or `unsafe`, and that uses what the line
   grants of them, gets the line as its `FuncCaps.Trust`, and
   `FuncCaps.Charged` is what a caller in another package is charged
   for naming it: its set without the trusted two, with the line's other
   capabilities added. A caller in its own package is charged its set,
   so the package is still checked against its line as before, and what
   a line does not grant of the two, `unsafe` under `allow PREFIX ffi`,
   is refused in the wrapper and charged to its callers. The caller's
   fixed point (caps.go), the refusal's chain (grants.go), which ends at
   the wrapper with the line that trusts it, and `deox audit`, whose
   root no longer shows `ffi` and `unsafe` for a call into a trusted
   wrapper, all use `Charged`. The boundary holds whether the grants are
   checked or not (`IgnoreGrants`), as it decides what the sets are.
   `TestTrustBoundary`, in internal/checker/module_test.go: a wrapper
   over `strlen` granted `ffi unsafe` used by a package granted none,
   with the root not charged either; the same granted `ffi unsafe fs`,
   its caller refused for `fs` with the trusting line in the chain; and
   granted `ffi` alone, the wrapper refused for `unsafe` and its caller
   too. `TestAuditGrants` checks the root's report. SPEC §8.3 has it.
6. **`clock` and `random`.** Their roots, and the decision below on
   whether they are granted unless denied. Test: `log` with timestamps
   charged `clock`; `math/random.seed` charged nothing.

   *Decided* (on #19): `clock` and `random` are strict, like the
   others: a dependency that reads the wall clock or the system's
   entropy is granted them by its line, and `deox mod allow` writes
   them. The environment is a capability of its own, `env`, apart from
   `process`. The monotonic `time.now` stays out of `clock`: it is a
   timer, which says how long and not when.

   *Done.* `CapEnv`, `CapClock` and `CapRandom` join the set, which is
   a `uint16` now, written `fs net env process clock random ffi
   unsafe`; `AllCaps` lists them in that order, for `deox audit`'s
   columns. In caps_roots.go, `os.env` is `env`, `time.unix_nanos` and
   `time.local_offset` are `clock`, and `crypto/rand.bytes`,
   `math/random.entropy` and `os.entropy` are `random`, where they were
   marked for later and none; `time.now`, `sleep_ns` and `sleep_or_ns`
   stay none. The refusal says "the environment", "the wall clock" and
   "the system's entropy", and `allow` reads the three words.

   What the golden (internal/checker/testdata/caps/std.golden) shows:
   `log` is `clock` throughout, as are `context`'s deadlines and the
   HTTP servers, which stamp the `Date` header, so
   `http.listen_and_serve` is `net clock`; the key generators, the
   password hashes, `x509.sign` and `math/bigint.Int.is_prime` are
   `random`; a temporary file is `fs env random`, `TMPDIR` and a random
   name, and `time.load_zone` is `fs env`. A websocket client masks
   every frame it sends with random bytes, so `websocket.dial` is `net
   clock random` and the methods of a `Conn` it made are `random`: the
   one place where using a handle is a capability, because the handle
   draws entropy each time and not once.

   Tests: `TestStdCaps` checks by name `log.format` and `log.info`
   `clock`, `math/random.seed` none and `math/random.new` `random`,
   `crypto/rand.bytes` `random`, `time.now` none and `time.now_utc`
   `clock`, and `os.env` and `time.load_zone` `env`; the golden is
   rewritten; `TestCapsTravelWithCode`'s environment cases are `env`;
   `TestAllowLines` reads the new words. SPEC §8.3 has it.
7. **The sets in `deox doc` and the language server.** Each public
   function's documentation says what it uses, so that an agent
   choosing a function sees it. Test: a golden `deox doc` page of
   `os`.

   *Done.* `doc.Options.StdRoot` has `doc.Build` check the package
   for its target, once, and set `Func.Uses` on each function and
   method that uses something, matched by name and receiver or owner;
   a package that does not check is documented as before, since the
   documentation must not need its imports. `deox doc PATH` follows
   each such function with `// uses fs`, `deox doc PATH NAME` ends its
   doc with `Uses fs (docs/capabilities.md).`, and `-brief` adds `Uses
   fs.` to the first sentence, which puts the sets on the reference
   page the agents read (docs/reference.md, rewritten by
   `TestReferenceLibrary`, which now checks for linux/amd64). The
   language server's hover on a function ends with ``Uses `fs`.``,
   from the check it already has. `deox doc -html`, which documents the
   whole library at once, does not check, as a check per package would
   make the site slow to build; the pages say nothing of the sets.
   Tests: `TestDocUses`, the golden internal/doc/testdata/golden/
   os_uses.txt of `os` for linux/amd64, with `open`, `env`, `temp_dir`
   and `args` by name, the full and brief forms, and `os` built without
   a check saying nothing; `TestHoverUses` in internal/lsp, a function
   of the standard library, one of the program's own, and one that uses
   nothing. SPEC §10 has it.

## Open questions

Decided under step 6: the environment is `env`, a capability apart,
as Deno has it; `clock` and `random` are strict; the monotonic
`time.now` is none.

- **A dependency's own declaration** of what it uses, for the root to
  accept wholesale. That moves the review to the author.
- **Caching.** The sets are computed on every check. They belong with
  the checked package, in the front-end cache that bench/RESULTS.md
  weighs.
