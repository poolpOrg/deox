# Debugging

`deox build -g` makes a program gdb and lldb follow in its `.dx`
source. The build is the C backend's, unoptimised, with frame pointers;
it also carries what a debugger needs to show the program as its source
reads, not as the C generated for it, and a script for each debugger
that uses it. Everything on this page was run with gdb 15 and lldb 18 on
Linux x86-64; the transcripts are of
[`cmd/deox/testdata/dbgtypes.dx`](../cmd/deox/testdata/dbgtypes.dx),
which the tests of `cmd/deox` debug the same way.

## Setting up

**gdb.** A `-g` build holds gdb's script (in its `.debug_gdb_scripts`
section), and gdb loads it by itself when the program is under a
directory it trusts. Say which once, in `~/.config/gdb/gdbinit`:

```
add-auto-load-safe-path /home/me/src
```

Without it gdb prints the line to add and goes on without the script.
The other way is to load the script for every session, whatever the
program:

```sh
echo "source $(deox gdb-script)" >> ~/.gdbinit
```

`deox gdb-script` writes the script into the cache and prints its
path; `deox gdb-script -print` prints the script. Loading it twice is
harmless.

**lldb** loads nothing by itself:

```sh
echo "command script import $(deox lldb-script)" >> ~/.lldbinit
```

## Values

```
(gdb) break dbgtypes.dx:110
(gdb) run
(gdb) deox-locals
s = "h\u{E9}llo\n\"q\""
empty = ""
sb = "abc"
xs = List[int] (len 3, cap 8) = {10, 20, 30}
names = List[string] (len 2, cap 8) = {"ann", "bob"}
arr = [4]int = {1, 2, 3, 4}
sl = []int (len 2) = {2, 3}
m = Map[string, int] (len 2) = {["one"] = 1, ["two"] = 2}
seen = Set[int] (len 1) = {7}
some = Some(42)
none = None
good = Ok(5)
bad = Err("broken")
circle = Circle{r: 1.5}
rect = Rect{w: 3, h: 4}
label = Label("tag")
nothing = Empty
p = Point{x: 3, y: 4}
pair = (7, "seven")
counted = ref Point{x: 5, y: 6} (count 3)
node = ref Node{value: 9, next: None} (count 1)
c = chan(len 2, cap 4)
f = fn main.double
add = <closure 1>
dur = 1m30.5s
date = 1970-01-02T02:01:01+01:00
speed = 2.5 meter/second
letter = 'x'
```

A string shows its text with the source's escapes; in a terminal that
is not UTF-8 a character outside ASCII is written `\u{...}`, and a long
string is cut with its length after it. A List, a Map, a Set, an array
and a slice show their type and length and then their elements, which a
front end can fold. An enum shows the variant its tag says and that
variant's payload, an `Option` and a `Result` included. A struct shows
its fields under their own names. A handle shows the value it points at
with the count of the box, and the handle that closes a cycle as
`<cycle>`. A channel shows
how full it is, whether it is closed, and how many tasks wait to send or
to receive on it. A function value names the function, a closure is
`<closure N>`. An interface value shows its dynamic type and value:
`Named(Dog{age: 3})`. A `time.Duration` and a `time.Date` are written as
they print. A number with a unit is followed by its unit, as `f64[m/s]`
writes it: a debug build declares it under a typedef of the number,
`dxu_f64_m_per_s`, which `whatis` names.

`deox-locals` lists the arguments and locals of the selected frame
under their source names, without the compiler's temporaries; of two
locals with one name it shows the innermost in scope, one that was moved
out of as `<moved>`, and one declared further down not at all. gdb's own
`info locals` and `print` work on the C names, and print the same
values:

```
(gdb) print p_20
$1 = Point{x: 3, y: 4}
(gdb) print/r p_20
$2 = {m_x = 3, m_y = 4}
(gdb) print f_.xs_4
$3 = List[int] (len 3, cap 8) = {10, 20, 30}
```

A local is its name and a number, in order of declaration (`p_20`); one
that owns something is a field of the frame struct `f_`; a parameter is
`p_` and its name; a field is `m_` and its name. `print/r` shows any
value as C has it. SPEC §10 has the whole scheme.

## Frames, breakpoints, stepping

```
(gdb) break main.parse
(gdb) run
Thread 4 "prog" hit Breakpoint 1, dxe_main_f_parse (p_text="abc", p_limit=200) at dbgtypes.dx:51
(gdb) bt
#0  main.parse (text="abc", limit=200) at dbgtypes.dx:51
#1  0x0000555555599d52 in main.main () at dbgtypes.dx:152
```

A backtrace names functions as the source and a panic trace do,
`package.function`, `package.Type.method`, `<closure N>`, `<spawn N>`
for the entry of a spawned task, and leaves out the runtime's frames
and the glue between two functions; `bt -no-filters` shows everything.
`bt -full` lists each frame's locals as `deox-locals` does. The line
gdb prints when the program stops is gdb's own and has the C names.

`break FILE.dx:LINE` works as in any program. `break main.parse` and
`break main.Dog.name` work too: a debug build gives every function a
second symbol that is its source name. A package below a directory is
named by its path, which gdb wants quoted (`break 'net/http.get'`), and
a generic function has one symbol per instance; `deox-break NAME`
takes any of them, sets the breakpoint on every instance, and completes
names.

`next` and `step` go by source line. `step` goes into the function
called and not into the runtime's helpers on the way (the script tells
gdb to skip them), so it also steps over a method called through an
interface and over a `spawn`: set a breakpoint in the method or the
task.

## Tasks

```
(gdb) break dbgtypes.dx:147
(gdb) run
(gdb) info tasks
  Id   State                                  Where
* 1    running on worker 0 (thread 1)         main.tasks at dbgtypes.dx:147
  2    parked: chan send on 0x5555555ff2e0    main.sender at dbgtypes.dx:113
  3    parked: chan receive on 0x5555555ff380 main.receiver at dbgtypes.dx:117
  4    parked: sleep                          time.sleep at time.dx:44
  5    parked: select on 2 channel operations main.chooser at dbgtypes.dx:126
  6    parked: chan receive on 0x5555555ff380 <spawn 6> at dbgtypes.dx:142
(gdb) task 2
#3  0x0000555555598ac2 in dxe_main_f_sender (p_c=chan(len 0, cap 0, 1 task sending)) at dbgtypes.dx:113
113	    c <- 2  // blocks: nobody receives the second
(gdb) bt
#3  0x0000555555598ac2 in main.sender (c=chan(len 0, cap 0, 1 task sending)) at dbgtypes.dx:113
#4  0x00005555555992bf in <spawn 2> () at dbgtypes.dx:137
(gdb) deox-locals
c = chan(len 0, cap 0, 1 task sending)
(gdb) task off
```

`info tasks` (also `deox-tasks`) lists every task: running and on
which worker and thread, in a foreign call, runnable, or parked and on
what, a channel to send or receive on, a `select`, a sleep, a descriptor
to read or write, a `WaitGroup`, a mutex. The numbers are the script's:
1 is the main task and the others are numbered by the stack they run
on, so a task keeps its number while it lives.

A running task is the thread of its worker, and `task N` selects that
thread. A parked or runnable task has no thread. `task N` then shows its
stack in place of the selected thread's: `bt`, `frame`, `up`, `down`,
`deox-locals` and `print` work in its frames as in any, read from the
registers the task was switched out with. The frame numbers start
above 0 because frame 0 is still the thread's own, which the backtrace
leaves out. `task off` goes back to the thread, and so does letting the
program run. `task` alone says which task is selected. `task apply all
bt` runs a command for every task, `task apply 2 5 bt` for some.

`info tasks` and `task` are gdb's words for Ada's tasks; they are
deox's once a program built by deox is loaded, and `deox-tasks`
and `deox-task` always are.

This reads the runtime's own structures, so it needs the runtime's
debug information: a `-g` build. The view is a view: `step`, `next` and
`finish` act on the thread, not on the task shown. A task in a foreign
call runs C on its thread's own stack, and its backtrace is that
thread's, which ends where the C library's frames have no unwinding
information. The saved registers are read for x86-64 and arm64; arm64
was not run.

## After a panic

A panic aborts, and where the system keeps core files the core has the
whole program: the stack of the task that panicked and of every other.

```sh
ulimit -c unlimited
./prog                # panic: shadow ... Aborted (core dumped)
gdb ./prog core
```

```
(gdb) bt
#7  0x000056553408c06a in main.main () at dbgtypes.dx:158
(gdb) info tasks
(gdb) task 2
(gdb) deox-locals
c = chan(len 0, cap 0, 1 task sending)
```

Everything above works on a core except running. Where the core goes is
the system's choice (`/proc/sys/kernel/core_pattern` on Linux; many
distributions hand it to a collector such as `coredumpctl`).

`deox test` is the exception: it runs its test binaries with the soft
limit on core files at one byte, so a test that panics leaves no core.
Tests panic on purpose by the thousand, and where the pattern is a
pipe to a collector the kernel starts it for each abort, whatever the
collector then keeps; a limit of zero does not stop a piped pattern,
one byte does. To get the core of a test that crashes, leave the limit
alone:

```sh
ulimit -c unlimited
DEOX_TEST_CORES=1 deox test DIR
```

## lldb

The script gives lldb the same values, as summaries, and the elements
of the collections as children:

```
(lldb) breakpoint set -f dbgtypes.dx -l 107
(lldb) run
(lldb) frame variable p_20 f_.circle_15 f_.xs_4
(dxt_Point) p_20 = Point{x: 3, y: 4}
(dxt_Shape) f_.circle_15 = Circle{r: 1.5}
(dxt_List_int) f_.xs_4 = List[int] (len 3, cap 8) {
  [0] = 10
  [1] = 20
  [2] = 30
}
(lldb) deox-locals
(lldb) deox-tasks
(lldb) deox-task 4
Task 4 (parked: sleep):
  #0 time.sleep at time.dx:44
  #1 main.sleeper at dbgtypes.dx:122
  #2 <spawn 4> at dbgtypes.dx:139
```

`deox-locals`, `deox-tasks` and `deox-break NAME` are as in gdb.
lldb has no way to show another stack in place of a thread's, so
`deox-task N` (or `all`) prints a task's stack, functions and lines,
walked by its frame pointers, without the locals; a running task is a
thread, to `thread select`. lldb's backtraces and its `breakpoint set
-n` use the C names, and `breakpoint set -n` can pick an address in the
stack check a function opens with, which the function passes without
stopping: use `deox-break`, or a file and a line.

## What a debug build adds

Besides `#line` directives, a `-g` build writes, per translation unit, a
JSON text into the section `.deox_debug` (`__DATA,__deox_dbg` on
macOS): each C type name with the source type it stands for, a struct's
fields, an enum's variants in tag order with their payloads' fields, the
source name of every function, and the type behind every interface
method table. The scripts read it from the executable. It gives every
function with external linkage a weak symbol that is its source name,
on ELF, and puts a marker in the C block of each local that lives in the
frame struct, so that a debugger knows where the local is in scope. None
of it is in a release build, and nothing reads it at run time.
`internal/cgen/debuginfo.go` writes it and `internal/debugger` holds the
scripts.

## A debug build that is the same everywhere

A `-g` build names its sources by their full paths, which is what lets
a breakpoint and a panic trace find them from any directory, and what
makes the build differ from one checkout to the next. `deox build -g
-trimpath` names them relative to the module's root instead (or to the
directory of a lone file), and the standard library's under
`deox/std`: the executable is then the same bytes wherever it is
built. Start the debugger at the module's root, where the relative
names lead; a panic trace reads `at main.parse (./cmd/app/main.dx:12)`.
A release build needs none of this: it holds no path at all.

Without `-trimpath` the paths are the sources' and the cache's, not
the directory you build from: a `-g` build compiles each package's
generated C, the runtime and gdb's script each in a directory of the
cache named by its own text (`debug/u-…`, `debug/rt-…`,
`debug/dbg-…`), so two builds with one cache write the same objects
from anywhere, and two programs the same object of a package or of
the runtime they share (#2417). `-g` given in `$DEOX_CFLAGS` instead, to a build that is not a
debug one, gives the compiler's line tables for C that is not kept:
the build's own directory is named `deox-build` and the working
directory `.`, so that those objects are the same from build to build
too.

## The LLVM backend

`deox build -g -backend=llvm` is debugged the same way, with the
same scripts. The IR carries its own debug information: the source
names as the names of the functions, a line on every instruction, and
every parameter and local, named as the C backend names them
(`p_text`, `total_2`) and typed by the names of the C unit's types. So
everything above holds: `break main.parse`, `break FILE.dx:LINE`,
`next`, `step`, backtraces with arguments, `deox-locals`, `print
p_20` and `print/r p_20`, `info tasks`, `task N`, and the panic trace
with files and lines.

```
(gdb) break main.parse
(gdb) run
Breakpoint 1, ll_dxe_main_f_parse (p_text="abc", p_limit=200) at dbgtypes.dx:50
(gdb) bt 1
#0  main.parse (text="abc", limit=200) at dbgtypes.dx:50
(gdb) deox-locals
text = "abc"
limit = 200
```

A function goes by its IR symbol where gdb names it itself:
`ll_dxe_main_f_parse` for the C backend's `dxe_main_f_parse`. In lldb,
`breakpoint set -n main.parse` works as it is: the breakpoint lands
after the stack check, on the line of the `fn`, with the arguments in
place.

What differs from the C backend:

- A local that was moved out of, or not yet set, shows what its memory
  holds: there is no `<moved>`. The C backend reads that from its frame
  struct, which the IR does not have.
- A local is in its own alloca or in the function's frame, so there is
  no `f_.xs_4`: it is `xs_4`.
- The frame of a stack overflow is named without its line: the stack
  check is on no line, so that a breakpoint on the function is not put
  in it.
- A closure written as one expression, `fn(x) => x * 2`, and a spawned
  call have no prologue to skip: a breakpoint by line inside them is as
  anywhere, one on their first instruction is before their parameters
  are in place.

Generic instances and the runtime stay C and are debugged as C.
