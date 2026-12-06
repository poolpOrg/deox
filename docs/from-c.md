# Coming from C

<!-- snippets: tutorial/code/from_c.dx -->

The program still compiles to native code through your C compiler, a
struct is still laid out in place, an array still has a fixed size, and
any C function is one declaration away. What goes is the manual part:
`malloc` and `free`, pointers in ordinary code, header files, and the
build system. Every snippet in the right-hand column is a line of
[`tutorial/code/from_c.dx`](tutorial/code/from_c.dx), which the test
suite compiles.

| In C | Here |
| --- | --- |
| `const long x = 5;` | `let x: int = 5` |
| `long y = 7;` | `let mut y = 7` |
| `uint64_t big = 1ULL << 40;` | `let big: u64 = 1 << 40` |
| `unsigned char c = 'A';` | `let c: u8 = 'A'` |
| `(double)x / 2.0` | `x as float / 2.0` |
| `(uint8_t)(big + 300)` | `u8.truncate(big + 300)` |
| `#define MAX_USERS 64` | `let max_users: int = 64` |
| `typedef uint16_t port_t;` (an alias) | `type Port = u16` (a distinct type) |
| `long add(long a, long b)` | `fn add(a: int, b: int) -> int` |
| `void swap(long *a, long *b)` | `fn swap(a: mut int, b: mut int)` |
| `long sum(int n, ...)` with `va_arg` | `fn sum_all(xs: ..int) -> int`: a checked slice, `xs.len()` elements |
| `swap(&grid[0], &y);` | `swap(&grid[0], &y)` |
| `long sum(const long *xs, size_t n)` | `fn sum(xs: []int) -> int` |
| `long grid[4] = {0};` | `let mut grid: [4]int = [4]int{}` |
| `sum(grid + 1, 2)` | `sum(grid[1..3])` |
| `for (size_t i = 0; i < n; i++)` | `for i in 0..xs.len() {` |
| returning `-1` or an index | `fn find(xs: []int, want: int) -> Option[int]` |
| `struct point { int32_t x, y; };` | `struct Point {` |
| `struct point p = { .x = 1, .y = 2 };` | `let mut p = Point{ x: 1, y: 2 }` |
| `struct point q = p;` | `let q = p.copy()` |
| `enum op { HALT, ADD, JUMP };` | `enum Op {` |
| `(uint8_t)JUMP` | `Op.Jump as u8` |
| `(enum op)code`, unchecked | `Op.from_ordinal(code) or Halt` |
| a tagged union and a `switch` on the tag | `enum Token {` and `match t {` |
| `long (*f)(long)` | `f: fn(int) -> int` |
| `char *` you must `free` | `string`, which a `let mut` one grows: `buf.push(name)` |
| `snprintf(line, n, "%s: %5ld 0x%lx %.2f", ...)` | `f"{name}: {x:5} 0x{big:x} {ratio:.2f}"` |
| `FILE *f = fopen(path, "w"); if (!f) return -1;` | `let f = os.create("/tmp/deox-from-c.txt")?` |
| `goto cleanup;` | `onexit discard os.remove("/tmp/deox-from-c.txt")` |
| `c = (uint8_t)(c + data[i]);` | `c = u8.wrapping_add(c, data[i])` |
| `#include <math.h>` and `-lm` | `link "m"` and `extern "c" fn sqrt(x: float) -> float` |
| `struct timeval` from a header | `@c struct Timeval {` |
| `puts(msg);` | `discard puts(msg.ptr())` |
| `NULL` | `nil`, only inside `unsafe {` |

## Three things that will surprise you

**There are no pointers outside `unsafe`.** A parameter is a read-only
borrow unless it says `mut`, which is the pointer you would pass to
let a function write, or `own`, which hands the value over. An array
passed to a function is a slice that knows its length, and every index
is checked: reading past the end is a panic with a stack trace, never a
neighbouring variable. There is no null: absence is an `Option`, and the
compiler does not let you use one without handling `None`. Raw pointers
(`*T`, `*mut T`) exist for calling C, behind `unsafe`.

**Nobody calls free.** Every value has one owner and is released when
the owner goes out of scope, destructors included, in a known order.
Using a value after it was moved or while something still borrows it
is a compile error, so use-after-free and double free are not states
the program can reach. What the `goto cleanup` idiom does by hand is
`onexit`. Shared ownership, when you need it, is a counted handle
(`ref`, `ref mut`), not a convention in a comment.

**Arithmetic does not do things silently.** There are no implicit
conversions, not even between `int` and `i64`; a narrowing conversion
such as `u8(x)` panics when the value does not fit, and `u8.truncate`
is the cast you were used to. Signed and unsigned overflow both panic;
`wrapping_add` and friends are for when you mean it. And the operator
table is Go's, not C's: `&` binds like `*` and `|` like `+`, both
tighter than `==`, so `x & mask == 0` means what you meant.

A header need not be declared again by hand: `import "math.h"` reads it
when the program is built and makes what it declares a package, `math`,
or the import's alias (SPEC §9); `deox bind` writes the same declarations
to a file, for when they need editing.

Smaller differences: `int` is 64 bits; there are no header files (a
package is a directory, `pub` exports); there is no preprocessor
(platform files are chosen by a name suffix such as `_linux.dx` or a
`@build(...)` line); there are no macros and no varargs except when
declaring a C function; and tasks and channels are in the language.
