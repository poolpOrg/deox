# A tutorial

Fourteen short chapters, meant to be read in order. The first five are
the ground: what a file holds, every type, the operators and
conversions, and control flow. The rest build on them, through
ownership, collections, generics, handles and tasks, to a small
complete tool. They assume you already program in some language; Go,
Rust, Python or C will each feel familiar in places. Every program
shown is a file under [`code/`](code/) that the test suite compiles,
and every output and every compiler error shown is what the toolchain
printed.

1. [Install and hello](01-install-and-hello.md)
2. [The basics: files, names, let and let mut, functions](02-the-basics.md)
3. [Types](03-types.md)
4. [Operators and conversions](04-operators-and-conversions.md)
5. [Control flow](05-control-flow.md)
6. [Structs, enums, match and errors](06-structs-enums-errors.md)
7. [Ownership, told by the compiler](07-ownership.md)
8. [Collections, strings and slices](08-collections.md)
9. [Generics and interfaces](09-generics-and-interfaces.md)
10. [Handles: ref, ref mut and weak](10-handles.md)
11. [Tasks, channels, select and context](11-tasks.md)
12. [Modules, packages and the tools](12-modules-and-tools.md)
13. [Calling C](13-calling-c.md)
14. [A complete tool](14-a-complete-tool.md)

If you would rather start from a language you know, there is a page of
equivalents for [Go](../from-go.md), [Rust](../from-rust.md),
[Python](../from-python.md) and [C](../from-c.md).

For a program that runs in a browser, read
[Web pages](../chapters/web.md): `deox web`, the document with
`std/dom`, JavaScript with `extern "js"`, and components with `std/ui`.

The reference documents are [SYNTAX.md](../../SYNTAX.md), which is short
enough to read whole, and [SPEC.md](../../SPEC.md). `deox doc PACKAGE`
prints the documentation of a standard package.
