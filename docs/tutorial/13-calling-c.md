# 13. Calling C

A C function is declared with its signature and called like any other,
inside an `unsafe` block. There is no binding generator and no build
script: the declaration is the binding.

```dx file=code/13_ffi.dx
import "ffi"
link "m"

extern "c" fn hypot(x: float, y: float) -> float
extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t
extern "c" fn toupper(c: ffi.c_int) -> ffi.c_int
extern "c" fn getenv(name: *ffi.c_char) -> *ffi.c_char
extern "c" fn qsort(base: *ffi.c_void, n: int, width: int, cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)

// A struct with C's layout, for a C function that returns one by value.
@c struct Div {
    quot: ffi.c_int
    rem: ffi.c_int
}

extern "c" fn div(a: ffi.c_int, b: ffi.c_int) -> Div

// C calls this back: its parameters and result have C's representation.
fn descending(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    unsafe {
        let x = *ffi.as_ptr[ffi.c_int](a)
        let y = *ffi.as_ptr[ffi.c_int](b)
        if x < y { return 1 }
        if x > y { return -1 }
        return 0
    }
}

// The safe face of an unsafe call: callers of env never see a pointer.
fn env(name: string) -> Option[string] {
    let cname = ffi.to_cstring(name)
    unsafe {
        let p = getenv(cname.ptr())
        if p == nil { return None }
        return Some(ffi.from_cstring(p))
    }
}

fn main() {
    unsafe {
        println(f"hypot(3, 4) = {hypot(3.0, 4.0)}")

        let text = ffi.to_cstring("hello")  // owned, NUL-terminated
        println(f"strlen = {strlen(text.ptr())}")
        println(f"toupper('a') = {toupper(97)}")

        let d = div(17, 5)
        println(f"17 / 5 = {d.quot} remainder {d.rem}")

        let mut xs: [5]ffi.c_int = [3, 1, 4, 1, 5]  // a literal adapts to the named type
        qsort(ffi.as_void[ffi.c_int](&xs[0]), 5, 4, descending)
        println(f"sorted by C: {xs[0]} {xs[1]} {xs[2]} {xs[3]} {xs[4]}")
    }
    println(f"NO_SUCH_VARIABLE is set: {if let Some(_) = env("NO_SUCH_VARIABLE") { "yes" } else { "no" }}")
}
```

```text output=code/13_ffi.dx
hypot(3, 4) = 5
strlen = 5
toupper('a') = 65
17 / 5 = 3 remainder 2
sorted by C: 5 4 3 1 1
NO_SUCH_VARIABLE is set: no
```

## Declarations

`extern "c" fn hypot(x: float, y: float) -> float` says that a C function of
that name and shape exists. The compiler believes you; it does not read
C headers, so a wrong signature is yours to find.

C's own types are in the `ffi` package under C's names: `ffi.c_int`,
`ffi.c_long`, `ffi.c_size_t`, `ffi.c_char`, `ffi.c_void`. Each is a
distinct type, so an `int` does not silently become a `c_int`:
`x as ffi.c_int` converts, and a literal adapts by itself, as `div(17, 5)`
shows.

`*T` is a read-only raw pointer and `*mut T` a mutable one. They exist
only for foreign code. Inside `unsafe`, `&x` takes a pointer to `x`,
`*p` reads through one, and `nil` is the null pointer.

`@c struct` gives a struct C's layout, so it can be passed to and
returned from C by value.

## Writing the declarations from a header

For a library with more than a few functions, `deox bind` writes the
declarations for you. clang reads the header, and what it declares
comes out as deox:

```sh
deox bind -l z -o zlib.dx /usr/include/zlib.h
```

```text
extern "c" fn compress(dest: *mut ffi.c_uchar, destLen: *mut ffi.c_ulong, source: *ffi.c_uchar, sourceLen: ffi.c_ulong) -> ffi.c_int
```

C's typedefs become the types under them, as they are in C. Enums
become `ffi.c_int` constants, and macros whose value is a number or a
string become constants too. A union becomes its bytes, and each
run of bit-fields a `@bits` struct, one integer whose fields are bit
ranges. A struct whose layout deox cannot write, such as one with
a bit-field that no such integer can hold, becomes an opaque
`@c struct { }` that you use through pointers. A comment says why, and
another names each function that is left out, such as one returning
`long double`. The file is a start: read it, then wrap the parts you
use in safe functions, as the next sections do.

## Linking

`link "m"` adds `-lm` to the link. It sits in the source next to the
declarations that need it, and the compiler collects the `link` lines
of every package in the build. Functions of the C library itself, like
`strlen` and `qsort`, need none.

## Strings

A `string` here is not NUL-terminated. `ffi.to_cstring(s)` copies it
into an owned C string; `.ptr()` is the `*c_char` that C receives, valid
while the `cstring` is alive. `ffi.from_cstring(p)` copies a C string
back, inside `unsafe`, as reading through any pointer is. For bytes that are not text, `ffi.string_data(s)` is a pointer to
the bytes themselves, to pass with `s.len()`.

Neither pointer may outlive what it points into, and the checker
refuses the ways it would where nothing else shows it: kept past the
statement that made a temporary owner, as in
`let p = ffi.to_cstring(s).ptr()`; returned while its owner is a local
of the function or closure; and assigned to a variable that outlives
the block its owner is declared in. A string C is to keep, as what an `@export`
returns, is `ffi.c_strdup(s)`: a copy in the C library's memory, which
C frees with `free()`.

## Callbacks

A top-level function whose parameters and result all have C's
representation converts to a C function pointer by its name:
`descending` is passed to `qsort` as it stands. The pointer's type is
written `extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int`.

## unsafe

Calling C is outside what the compiler can check, so it must be marked.
Without the block:

```dx fails=code/13_unsafe.dx
extern "c" fn getpid() -> i32

fn main() => println(f"{getpid()}")
```

```text error
code/13_unsafe.dx:3:31: calling the C function getpid needs an unsafe block (SPEC §9)
1 error(s)
```

Keep `unsafe` small and wrap it. `env` in the program above is the
usual shape: a safe function with ordinary types in its signature, and
the pointers kept inside. Callers of `env` cannot misuse `getenv`.

A foreign call runs on the thread's own stack, not on the task's small
one, so C code that expects a deep stack gets it. A callback from C
cannot wait on a channel, a timer or a socket: doing so panics.

The standard `tls` package is written this way, over the system's
OpenSSL; it is the larger example to read.

Next: [a complete tool](14-a-complete-tool.md).
