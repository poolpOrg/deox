# A tutorial

Eleven short chapters, meant to be read in order in an afternoon. They
assume you already program in Go, Rust or Python, and they end with a
small complete tool. Every program shown is a file under
[`code/`](code/) that the test suite compiles, and every output and
every compiler error shown is what the toolchain printed.

1. [Install and hello](01-install-and-hello.md)
2. [Values, types and control flow](02-values-and-control-flow.md)
3. [Structs, enums, match and errors](03-structs-enums-errors.md)
4. [Ownership, told by the compiler](04-ownership.md)
5. [Collections, strings and slices](05-collections.md)
6. [Generics and interfaces](06-generics-and-interfaces.md)
7. [Handles: ref, ref mut and weak](07-handles.md)
8. [Tasks, channels, select and context](08-tasks.md)
9. [Modules, packages and the tools](09-modules-and-tools.md)
10. [Calling C](10-calling-c.md)
11. [A complete tool](11-a-complete-tool.md)

If you would rather start from a language you know, there is a page of
equivalents for [Go](../from-go.md), [Rust](../from-rust.md),
[Python](../from-python.md) and [C](../from-c.md).

The reference documents are [SYNTAX.md](../../SYNTAX.md), which is short
enough to read whole, and [SPEC.md](../../SPEC.md). `aljuna doc PACKAGE`
prints the documentation of a standard package.
