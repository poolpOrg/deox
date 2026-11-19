# 1. Install and hello

## What you need

The compiler is one program, `aljuna`. It translates your source to C
and calls the system's C compiler, so the machine that builds needs one:
`cc` on the `PATH`, gcc or clang. Nothing else is required. The standard
library is inside the `aljuna` binary.

Linux on amd64 and arm64 and macOS on arm64 are the platforms the
project is tested on.

## Install

From a release, with the script at the root of the repository. (At
the time of writing no release has been tagged yet; until one is, build
from source as shown below.)

```sh
curl -fsSLO https://raw.githubusercontent.com/poolpOrg/aljunalang/main/install.sh
sh install.sh
```

It downloads the archive for your machine, checks its SHA-256 against
the release's checksum file, and installs `aljuna` into `~/.local/bin`
(`sh install.sh --prefix /usr/local` for `/usr/local/bin`). It refuses
to install anything it could not verify.

From source, with Go 1.26 or later:

```sh
git clone https://github.com/poolpOrg/aljunalang
cd aljunalang
go build -o aljuna ./cmd/aljuna
```

Put the resulting `aljuna` somewhere on your `PATH`.

## Hello

A program is a file with a `main` function. Save this as `hello.aj`:

```aj file=code/01_hello.aj
fn main() {
    print("hello, world")
}
```

Build it and run it:

```sh
aljuna build -o hello hello.aj
./hello
```

```text output=code/01_hello.aj
hello, world
```

`aljuna build` writes a native executable. The first build takes a few
seconds, because the runtime and the standard packages you import are
compiled once and cached under `~/.cache/aljuna`; after that a small
program builds in well under a second.

`aljuna check hello.aj` type-checks without building. It is fast, and
it is what you will run most. It prints `ok` or the errors.

## A second program

```aj file=code/01_greet.aj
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
aljuna build -o greet greet.aj
./greet
./greet Ada
```

```text output=code/01_greet.aj
hello, world
```

```text output=code/01_greet.aj args=Ada
hello, Ada
```

`f"..."` is an interpolated string: `{name}` is replaced by the value.

## The formatter and the documentation

`aljuna fmt hello.aj` rewrites a file in the one canonical style. There
are no options. `aljuna fmt -l DIR` lists the files it would change.

`aljuna doc strings` prints the documentation of the standard `strings`
package, and `aljuna doc strings.split` that of one function.

Your editor can run the compiler as you type: see
[editors/](../../editors/README.md).

Next: [values, types and control flow](02-values-and-control-flow.md).
