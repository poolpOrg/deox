# 1. Install and hello

## What you need

The compiler is one program, `deox`. It translates your source to C
and calls the system's C compiler, so the machine that builds needs one:
`cc` on the `PATH`, gcc or clang. Nothing else is required. The standard
library is inside the `deox` binary.

Linux on amd64 and arm64 and macOS on arm64 are the platforms the
project is tested on.

## Install

From a release, with the script at the root of the repository. (At
the time of writing no release has been tagged yet; until one is, build
from source as shown below.)

```sh
curl -fsSLO https://raw.githubusercontent.com/poolpOrg/deox/main/install.sh
sh install.sh
```

It downloads the archive for your machine, checks its SHA-256 against
the release's checksum file, and installs `deox` into `~/.local/bin`
(`sh install.sh --prefix /usr/local` for `/usr/local/bin`). It refuses
to install anything it could not verify.

From source, with Go 1.26 or later:

```sh
git clone https://github.com/poolpOrg/deox
cd deox
go build -o deox ./cmd/deox
```

Put the resulting `deox` somewhere on your `PATH`.

## Hello

A program is a file with a `main` function. Save this as `hello.dx`:

```dx file=code/01_hello.dx
fn main() => println("hello, world")
```

Build it and run it:

```sh
deox build -o hello hello.dx
./hello
```

```text output=code/01_hello.dx
hello, world
```

`println` writes a line: its text and a newline. There is a `print`
too, which today does the same; it is about to stop adding the newline
(#899), so that `print("a")` then `print("b")` writes `ab`. The rest of
this tutorial was written before `println` and still says `print` for a
line.

`deox build` writes a native executable. The first build takes a few
seconds, because the runtime and the standard packages you import are
compiled once and cached under `~/.cache/deox`; after that a small
program builds in well under a second.

`deox check hello.dx` type-checks without building. It is fast, and
it is what you will run most. It prints `ok` or the errors.

## A second program

```dx file=code/01_greet.dx
import "os"

fn main() {
    let args = os.args()
    let name = args.get(1) or "world"
    print(f"hello, {name}")
}
```

Three things to notice. `import "os"` brings in a standard package, and
its functions are reached through its name. `let` declares a name that
is never reassigned. `args.get(1)` returns an `Option[string]`, because
there may be no second argument, and `or` supplies the value to use
when there is none.

```sh
deox build -o greet greet.dx
./greet
./greet Ada
```

```text output=code/01_greet.dx
hello, world
```

```text output=code/01_greet.dx args=Ada
hello, Ada
```

`f"..."` is an interpolated string: `{name}` is replaced by the value.

A file can also be a script. Give it a first line that runs deox and
make it executable:

```sh
#!/usr/bin/env deox
```

```sh
chmod +x greet.dx
./greet.dx Ada
```

The first run compiles it into the cache; later runs of the same text
start at once. `deox greet.dx Ada` does the same without the `#!` line.

## The formatter and the documentation

`deox fmt hello.dx` rewrites a file in the one canonical style. There
are no options. `deox fmt -l DIR` lists the files it would change.

`deox doc strings` prints the documentation of the standard `strings`
package, and `deox doc strings.split` that of one function.

Your editor can run the compiler as you type: see
[editors/](../../editors/README.md).

Next: [the basics](02-the-basics.md).
