# Benchmark results

Program: `wordcount`, one task per file, count whitespace-separated fields,
print per-file counts and a total. The deox source is
`examples/wordcount.dx`; each other version is its idiomatic transliteration
in `bench/wordcount/<lang>/`.

Corpus: 8 files, 256 MiB of pseudo-random words (`bench/gen`, seed 42).
Machine: Apple M4 Pro, 64 GiB, macOS (Darwin 25.6). Toolchains: Apple clang
21.0.0, rustc 1.92.0, go 1.26.10.

Compile time is a cold build (fresh `GOCACHE` for Go, single `rustc -O`
invocation, `cc -O2`). Run time is the best of 5 wall-clock measurements
around the whole process. Peak RSS is the worst of 5 from `/usr/bin/time -l`.

## 2026-12-30, a page's budget: large frames measured and split (#2358)

#2358 (#2396) measures every frame of a WebAssembly build's C and IR,
as of every other target's, and splits a function whose frame is over
half the stack's margin (4 KiB of the 8 KiB a page has) into a wrapper
that checks the whole frame before it exists and a body: a task's
stack is linear memory beside the heap, and a frame larger than the
margin was checked only where the compiler happened to place the
local the check reads. The wrappers, their checks and the bodies'
calls are the growth. TestWebPageBudget's figures in CI, gzipped,
against #2270's: #2396's ready run 52826740119 (the wasm exceptions
job, web-2), a merge of 04f6da8fd with main:

| page | #2270 | #2396 |
|---|---:|---:|
| uibench page | 109,878 | 110,459 (+581) |
| uibench page, with JSPI | 70,864 | 71,378 (+514) |
| examples/todo's module | 133,624 | 134,777 (+1,153) |
| examples/todo's module, with JSPI | 77,755 | 78,695 (+940) |

The budgets are those figures and one percent, rounded up to the
hundred: 111,600, 72,100, 136,200 and 79,500. The uinested module's
code (TestUIChildTypeBudget) is 360,267 bytes in the same run, its
budget 363,900 (docs/web-page-size.md).

## 2026-12-30, a page's budget: a collection's walks on a deep chain (#2264)

#2264 (#2270) sends each of the cycle collector's five walks through a
list the collecting thread drains, where the stack is low or, on
WebAssembly, past DX_DROP_DEPTH levels, so that a chain as long as a
program likes no longer exhausts the stack: natively a small task
stack, under wasmtime the engine's (a segmentation fault, and "call
stack exhausted", on main). A page that has cycle candidates links the
collection, and with it the list, its drainer and the depth count.
TestWebPageBudget's figures in CI, gzipped: main's after #2262, as the
leader read them, against #2270's ready run 52668044167 (the wasm
exceptions job, web-2), a merge of c83c1b712 with main:

| page | main, after #2262 | #2270 |
|---|---:|---:|
| uibench page | 109,385 | 109,878 (+493) |
| uibench page, with JSPI | 70,522 | 70,864 (+342) |
| examples/todo's module | 133,164 | 133,624 (+460) |
| examples/todo's module, with JSPI | 77,411 | 77,755 (+344) |

Locally the growth was +339 to +515. What was tried to cut it: the
walk's step out of line on WebAssembly, as dx_drop_out is, was worse in
total (+48, +44, -10, -22 bytes against inline); the walks taking
(box, ctx) themselves, with no wrapper a step, saved 3 to 17 bytes a
page and is taken. Sharing the drops' own list is not safe: a
collection may run inside a drop's drain, and its steps would wait
behind it. The budgets are #2270's figures times 1.01, rounded up to
the hundred, the leader's grant for a fix of a crash: 111,000, 71,600,
135,000 and 78,600.

## 2026-12-28, a page's budget: a panicked collection's drain (#2121)

#2121 (#2123) drains a cycle collection's members after one member's
drop panics, through a pad of the collection's own (SPEC §11.14). A
page that has cycle candidates links the collection, and with it the
pad and its phases. TestWebPageBudget's figures in CI, gzipped: main's
run 51054561345 at 4542d7dc0 (43e1b11ac's are the same, byte for byte)
against #2123's ready run 52276077015, a merge of 31e727884 with
4542d7dc0. Before the runtime PRs of 2026-12-22, fac92b508's run
50983904910:

| page | fac92b508 | main, 4542d7dc0 | #2123 |
|---|---:|---:|---:|
| uibench page | 107,891 | 108,029 | 108,749 (+720) |
| uibench page, with JSPI | 69,519 | 69,691 | 70,059 (+368) |
| examples/todo's module | 131,520 | 131,779 | 132,436 (+657) |
| examples/todo's module, with JSPI | 76,290 | 76,553 | 76,926 (+373) |

The JSPI page's growth is the collection's pad: its function,
dx_collect_pad, is 857 bytes of code, the members' phases inlined into
it, and dx_keep_child, dx_unwind and dx_count_child grow by 112 bytes
between them; nothing else changes (code sizes per function, the
uibench page built with `deox web -names` at both heads). The phases
made one out-of-line copy, shared by the collection and its pad, cut
nothing gzipped (-12, -2, +24 and -7 bytes here): gzip folds the
copy. The uibench budgets are #2123's figures times 1.01, rounded up
to the hundred: 109,900 and 70,800. todo's stay at 133,300 and 77,500,
under which #2123 is.

## 2026-12-21, cycles closed by a moved last handle collected (#1992)

#1992's fix offers a box to the collector when a variable's last use
moves its handle into a place or an own parameter (`a.next = Some(a)`,
`t.kids.push(t)`), a move that closes a cycle with no count dropping.
Main 19c7e6265 against #1992's head, both backends, on the AMD machine
(gcc 16.2.1). User-mode instructions (`perf stat`), 2 runs each, the
same to a few thousand. Two rules were measured: offering at every
last-use move of a cycle-capable value, and offering only at a move
into a place or an own parameter, which is what #1992 does. Moves into
a local, a return or a literal store nothing a box reaches; the value
is offered when it is stored in turn.

| program | backend | main | every last-use move | into a place or own parameter (#1992) |
|---|---|---|---|---|
| binarytrees 18 | C | 8,416.53M | unchanged | 8,416.53M, +0.00% |
| binarytrees 18 | LLVM | 9,035.02M | unchanged | 9,035.02M, +0.00% |
| lisp 25 | C | 2,079.54M | 2,221.74M, +6.84% | 2,100.76M, +1.02% |
| lisp 25 | LLVM | 2,064.61M | 2,199.78M, +6.55% | 2,085.84M, +1.03% |

binarytrees has no cycle-capable type, so its code is the same. With
#1978's entry below, the day's collector work on lisp 25 is, from the
merge-base before it (b0d951889): 2,039.45M → 2,100.76M, +3.01%, on
the C backend and 1,993.24M → 2,085.84M, +4.65%, on LLVM. No timing
window was run for this one.

## 2026-12-21, cycles through a `ref` collected: bench/lisp (#1978)

#1978's fix makes a cycle through an immutable `ref T`, closed by a
`shared` handle its `T` holds, a candidate for the collector. In the
tree one type changes its answer, bench/lisp/deox's `ref Binding`:
`Env` → `vars: ref Binding` → `value: ref Value` → `Lambda(env: shared
Env)` → `Env`, a cycle each function defined in an environment its
closure keeps made and the collector never freed, since the program
was written. binarytrees has no such type. Merge-base b0d951889
against #1980's head 9f94a12cd, both backends, on the AMD machine
(gcc 16.2.1).

User-mode instructions and peak RSS (`perf stat`, getrusage), 3 runs
each, the same to a few thousand instructions:

| program | backend | instructions, base → head | peak RSS (MB, with perf) |
|---|---|---|---|
| binarytrees 18 | C | 8,416.54M → 8,416.54M, +0.00% | 34.6–35.2 → 34.9–35.2 |
| binarytrees 18 | LLVM | 9,035.02M → 9,035.02M, +0.00% | 34.6–34.9 → 34.5–35.0 |
| lisp 25 | C | 2,039.45M → 2,079.54M, +1.97% | 81.3–82.1 → 81.8–82.2 |
| lisp 25 | LLVM | 1,993.24M → 2,064.61M, +3.58% | 81.8–82.1 → 81.3–82.0 |

Wall time and user cycles, in timing window 31 (load under 1.0 and no
CI job on the machine, checked before and watched throughout): the
eight binaries prebuilt, each run its own process, five runs a cell,
the forty in one shuffled order. The rule, written before the run: a
cell is slower or faster when the 95% Welch interval of the mean of
head minus the mean of base excludes zero.

| program | backend | measure | base mean (sd) | head mean (sd) | head − base, 95% | verdict |
|---|---|---|---:|---:|---:|---|
| binarytrees | C | cycles | 1823.1M (33.7) | 1838.5M (44.1) | +15.5 [−43.3, +74.2] | no difference shown |
| binarytrees | C | wall | 387.0 ms (5.4) | 404.2 ms (27.9) | +17.2 [−18.1, +52.5] | no difference shown |
| binarytrees | LLVM | cycles | 1723.8M (25.0) | 1725.2M (41.2) | +1.5 [−51.3, +54.3] | no difference shown |
| binarytrees | LLVM | wall | 366.2 ms (4.3) | 370.6 ms (8.7) | +4.4 [−6.8, +15.6] | no difference shown |
| lisp | C | cycles | 594.4M (21.8) | 557.0M (15.0) | −37.4 [−65.4, −9.4] | head faster |
| lisp | C | wall | 145.4 ms (3.5) | 138.2 ms (2.9) | −7.2 [−12.0, −2.4] | head faster |
| lisp | LLVM | cycles | 557.8M (22.9) | 565.1M (22.6) | +7.3 [−26.7, +41.3] | no difference shown |
| lisp | LLVM | wall | 141.0 ms (9.0) | 139.6 ms (5.1) | −1.4 [−12.8, +10.0] | no difference shown |

No cell is slower. lisp's 2 to 3.6% more instructions are the
candidate buffer and the collector's visits of the `ref Binding`
boxes; lisp on the C backend measured faster all the same, which this
run does not explain. Peak RSS does not move: lisp 25 defines few
functions, so what leaked was a handful of boxes, not a share of the
heap.

Measured with the leak, and so stale for lisp's memory and collector
work, not rewritten here: the 2026-11-28 entry, "a Lisp over arenas"
(peak RSS 78 MiB on counted boxes; 15 collections over 2,097,103
candidates). Its time rows, and lisp's rows of the whole-suite tables
since, were measured with the leak too, which cost no time.

## 2026-12-21, a page's budget: the host's WASI functions (#1932)

`deox web` writes the page's host with only the WASI functions its
modules import, 9 of the host's 38 for uibench and examples/todo
(docs/web-page-size.md, item 5). TestWebPageBudget's figures in CI,
gzipped, main's run 50731540044 at aad8198b3 against #1932's dispatched
run 50734444808 at a195b67de (aad8198b3 and #1932's merge-base,
342703c73, differ in README.md and two htdocs pages only):

| page | main, aad8198b3 | #1932 |
|---|---:|---:|
| uibench page | 109,258 | 107,630 (-1,628) |
| examples/todo's module | 131,354 | 131,354 |
| uibench page, with JSPI | 70,923 | 69,295 (-1,628) |
| examples/todo's module, with JSPI | 76,152 | 76,152 |

The modules do not change; the host is 1,628 bytes smaller gzipped in
both pages. The uibench budgets are the new figures times 1.01,
rounded up to the hundred: 108,800 and 70,000. todo's stay at 133,300
and 77,500, since they count the module alone.

## 2026-12-20, a page's budget: the two-module site of #1810

Since #1810, `deox web` writes two modules, `app.wasm` and
`app.jspi.wasm`, and a host that picks one (`runPicked`), and
TestWebPageBudget measures what a browser downloads: the site with the
one module it loads. #1810 merged with #1560's budgets, and main's full
run 49765295416 (4816e79e2) failed on two of them. CI's figures,
gzipped:

| page | #1560 | main, 4816e79e2 |
|---|---:|---:|
| uibench page | 108,391 | 109,712 (+1,321) |
| examples/todo's module | 130,873 | 131,947 (+1,074) |
| uibench page, with JSPI | 70,543 | 71,352 (+809) |
| examples/todo's module, with JSPI | 75,955 | 76,696 (+741) |

The host is the part #1810 adds to a browser without JSPI: stripped,
it is 30,490 bytes, 7,948 gzipped, against the Asyncify-only host's
27,815 and 7,321, so 627 bytes of the uibench page's growth. A browser
with JSPI downloads that same host where it had the JSPI host before
#1810, 29,377 bytes stripped and 7,647 gzipped (at cf86f1619's first
parent): +1,113 and +301, `runPicked` and `hasJSPI` with what later PRs
changed in the host. The rest,
and the modules' own growth, came with the PRs merged between #1560 and
4816e79e2; this entry does not separate them. The budgets are CI's
figures times 1.01, rounded up to the hundred: 110,900, 133,300, 72,100
and 77,500.

## 2026-12-14, the whole suite after the bench causes (#1654 to #1658)

The suite again, after the five fixes the asm lane's instruction counts
found for the LLVM backend's lag in binarytrees, hashmap and matmul,
and for nbody against Rust (#1662, #1669, #1670, #1671 with #1673,
#1672). Each fix was measured in instructions when it landed; this
entry gives the run times.

Machine: the one of 2026-12-07, AMD Ryzen AI MAX+ 395, Arch Linux
(kernel 7.2.8). Toolchains: gcc 16.2.1 as `cc -O2`, rustc 1.100.1
`-O`, go 1.27.5 (1.27.1 on 2026-12-07), clang 23.1.5 for the LLVM
backend, deox at e7d578b50, release builds for baseline x86-64. Zig
and V are not installed on the machine this time, and fetching them
is a download not made: their columns keep the figures of 2026-12-07,
marked †, pending a run that has them.

Method. Three steps in a window the leader held quiet, 07:39:38 to
07:42:23 local time, every other lane's builds and pushes stopped. The
1-minute load was 0.89 at the start and 1.11 at the end; it read 1.22
after the first step, from the suite's own `tasks`, and nothing else
on the machine took more than 6% of a core.

- `python3 bench/suite.py --reuse --runs 5` over the binaries a pass
  under load had built from e7d578b50 and whose outputs it had checked
  (all agree): the run times, each the best of 5 wall-clock runs of
  the whole process, and the peak RSS, the worst of 5, from `wait4`.
- `python3 bench/suite.py --runs 1`: the compile times, one cold build
  each, and the stripped sizes. Its run times are not used.
- dot in cycles, as the 2026-12-14 entry below measured it, as a
  control: none of the five fixes is in its loop.

### Summary (run time, ms)

| benchmark | C | Rust | Go | Zig | V | deox C backend | deox LLVM backend | deox arenas | deox Simd, C backend | deox Simd, LLVM backend | C backend / C | LLVM backend / C | LLVM / C backend |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| wordcount | 60.4 | 63.0 | 174.7 | 47.9 † | 2526.3 † | 16.5 | 17.5 | — | — | — | 0.27× | 0.29× | 1.06× |
| binarytrees | 729.3 | 1109.3 | 687.8 | 909.4 † | 784.0 † | 378.2 | 375.3 | 161.3 | — | — | 0.52× | 0.51× | 0.99× |
| nbody | 199.2 | 141.3 | 274.2 | 126.5 † | 1106.3 † | 199.4 | 145.7 | — | 237.5 | 197.9 | 1.00× | 0.73× | 0.73× |
| mandelbrot | 163.7 | 160.4 | 160.9 | 159.0 † | 163.1 † | 163.9 | 162.7 | — | 323.2 | 100.3 | 1.00× | 0.99× | 0.99× |
| sieve | 110.4 | 124.9 | 140.1 | 121.4 † | 238.4 † | 128.8 | 132.4 | — | — | — | 1.17× | 1.20× | 1.03× |
| hashmap | 176.2 | 315.9 | 310.3 | 162.6 † | 288.5 † | 206.0 | 241.7 | — | — | — | 1.17× | 1.37× | 1.17× |
| strings | 242.5 | 88.5 | 231.8 | 524.4 † | 1119.9 † | 114.0 | 125.0 | — | — | — | 0.47× | 0.52× | 1.10× |
| dispatch | 148.0 | 68.4 | 164.4 | 83.2 † | 169.6 † | 71.2 | 83.7 | — | — | — | 0.48× | 0.57× | 1.18× |
| tasks | 1807.1 | 1409.5 | 92.9 | 552.6 † | 17164.3 † | 539.9 | 579.7 | — | — | — | 0.30× | 0.32× | 1.07× |
| matmul | 12.8 | — | — | — | — | 50.0 | 27.1 | — | — | — | 3.91× | 2.12× | 0.54× |
| lisp | — | — | — | — | — | 148.4 | 139.9 | 55.2 | — | — | — | — | 0.94× |
| dot | 3063.7 | 477.7 | — | 65.9 † | — | 612.4 | 662.4 | — | 1246.4 | 751.3 | 0.20× | 0.22× | 1.08× |
| lists | — | — | — | — | — | 217.3 | 200.5 | — | — | — | — | — | 0.92× |

† Zig 0.17.1 and V 0.5.3, 2026-12-07, not run this time; the Zig
figures are of builds for the host's processor (the dot entry below,
#1593) and not comparable with the others'.

### What the five fixes did

- **binarytrees**: the LLVM backend 375.3 ms, was 456.6; the C backend
  378.2, was 388.0. The LLVM backend went from 1.18 times the C
  backend's time to 0.99. Two causes, both in every function:
  - **The stack check's probe was a slot of the frame (#1654,
    #1662).** `ptrtoint` on it captured the whole frame, so every slot
    the panic handler might read stayed in memory, four dead stores per
    call of `make` among them, and the frame, an `[N x i8]` array, got
    a stack protector's canary. The check reads `llvm.stacksave` now,
    as the C backend's reads `__builtin_frame_address(0)`.
  - **The runtime's globals were declared with default visibility
    (#1655, #1669),** so in a PIE each prologue read `dx_stack_mask`
    through the GOT, an instruction more than gcc's rip-relative
    read. They are declared hidden.
  - In instructions: 10.50G to 9.31G, against the C backend's 8.69G.
- **nbody**: the LLVM backend 145.7 ms, was 153.7; Rust 141.3. The
  same probe (#1654): `advance` saved its pointer to the bodies in the
  captured frame, so once inlined into `main` the 35 doubles were
  loaded and stored at every step. In instructions 2.577G to 2.242G,
  below Rust's 2.275G on the same LLVM; in time 3% behind Rust, where
  it was 9%.
- **hashmap**: the LLVM backend 241.7 ms, was 271.3; the C backend
  206.0, was 220.6. **Calls into the C unit went through bridges LLVM
  would not inline (#1656, #1672).** `Map.insert` and `get` are kept
  in C and called through `dxb_` bridges, linked in as bitcode but
  external, so with none of the bonus a function called once gets. A
  bridge called once in the module is now called `alwaysinline`, as
  gcc inlines the same static instance on the C backend. In
  instructions 0.843G to 0.779G, level with the C backend's 0.782G;
  in time the LLVM backend is still 1.17 times the C backend's in this
  table, which is the best of 5 and not the code: interleaved in a
  later quiet window, the two take the same time (below, "measured
  again").
- **matmul**: the step 2 loop 29 ms on the C backend, was 41; 8 ms
  under LLVM, was 59. **Not the IR (#1657, #1671, #1673).** The loop
  is std/tensor's generic `matmul_any`, C under both backends,
  compiled by gcc for the C backend and by clang for the LLVM one: the
  41 and 59 ms were gcc's and clang's code for the same C, 11 and 14
  instructions an element. The loop now goes over row slices, its
  bounds deox's own proof: 7 instructions an element in gcc's, and
  clang vectorizes it. In instructions 4.31G to 3.65G (C backend) and
  4.10G to 2.45G (LLVM). The program still makes the product twice
  and C's once, so its 50.0 and 27.1 ms are not C's 12.8.
- **The stack protector's level (#1658, #1670)** moves none of these
  figures: the suite compiles its C with gcc, which takes
  `-fstack-protector` as asked. A clang whose default is the strong
  protector, this one, raised it for the IR and for a unit of
  `CC=clang`; the level is now named to clang's compiler. binarytrees
  built with `CC=clang` went from 10.74G to 10.06G instructions.

### The LLVM backend against the C one

Faster in `matmul` (0.54 times), `nbody` (0.73), `lists` (0.92) and
`lisp` (0.94); level in `binarytrees` (0.99), `mandelbrot` (0.99) and
`sieve` (1.03); slower in `hashmap` (1.17), `dispatch` (1.18),
`strings` (1.10), `dot` (1.08), `tasks` (1.07) and `wordcount`
(1.06). On 2026-12-07 it was slower in `binarytrees` (1.18), `hashmap`
(1.23) and `matmul` (1.27).

### Against 2026-12-07, by more than 15%

- From the five fixes: binarytrees and matmul under LLVM, and matmul
  on the C backend, as above.
- From changes made between the two runs: `strings` and `dispatch`,
  which that entry measured again later that night, after #1066 and
  #1067, at 123.4 and 116.3 ms on the C backend; and `dot`, now summed
  eight accumulators wide with its checks proven (#1592, #1614,
  #1625, the entries below).
- From changes between the two runs not studied here: `lists`, `lisp`
  under LLVM and `wordcount` on the C backend, all faster.
- **Not explained here**: deox's `tasks`, 539.9 and 579.7 ms where it
  read 417 and 464, both halves slower in what it prints (200,000
  round trips 43 and 46 ms where they took 30, the storm of 100,000
  tasks 323 and 691 ms where it took 206 to 528), filed as #1677 and
  found below to be the spread a best of 5 has on `tasks`, not a change
  in deox's code; and Go's
  `wordcount`, 174.7 ms where it read 99.2, under go 1.27.5 where that
  run had 1.27.1.

**`tasks`, measured again (#1677).** In a second quiet window the same
day (08:59 to 09:00, load 0.81 to 2.36, every other lane's builds
stopped), `bench/tasks` ran five times under each of six builds: the
runtime of the 2026-12-07 figures (1d9723805, #1049), the commits
either side of #1394, main at e7d578b50, main with #1394's per-task
drop list shrunk, and #1686.

- **Two modes, under every build, the 2026-12-07 runtime included.**
  In the fast one the storm of 100,000 tasks takes 203 to 334 ms and
  3.1 to 5.0G cycles; in the slow one 599 to 739 ms and 9.5 to 10.9G,
  twice the cycles. The 2026-12-07 runtime was slow in three runs of
  five. The suite's best of 5 takes the fast mode, as it did on
  2026-12-07, so the two figures compare fast modes.
- **The 200,000 round trips take 41 to 46 ms,** under every build,
  the 2026-12-07 runtime included (41 to 44 ms), but for three runs of
  #1394's that took 39, 32 and 33. The 30 ms of that entry, taken two
  hours after its window at a load of 4.9, is not reproduced by its
  own code today, so that half is not a change in deox's code.
- **#1394's larger task** (552 bytes where it was 256) is 7,000 more
  page faults in the storm (107,500 to 114,500, the commits either
  side of it); #1686, still open, brings the task to 296 bytes and the
  faults back to 108,300. In cycles it does not show above the spread
  of the two modes.
- **The slow mode** is idle workers searching: each yields up to 50
  times, scanning every other worker's queue between yields, before
  it parks. Counted from the process's rusage, outside the window at
  a load of about 25, where the slow mode appears as well, its runs
  have 307,000 to 1,050,000 involuntary context switches where the
  fast runs have 21,000 to 138,000, and one to two seconds of system
  time where they have half of one. It grows with the workers: no slow
  run in ten on 2 workers (182 to 252 ms), five in ten on 32. Filed as
  #1689. Every run of the window and of these counts is in a comment
  on #1689 (issuecomment-7692143654).

**`tasks` and `hashmap`, measured a third time.** A third quiet window
(10:50 to 10:56, load 0.86 to 1.32, every other lane's builds stopped)
ran the open points interleaved, round by round:

- **`tasks`, eb78bc69e (#1394) against main, 20 rounds each:** the
  storm's fast mode takes 203 to 339 ms (median 322) and 238 to 346
  (median 323), the same; each has slow runs too (5 and 4 of 20). The
  fast mode alone spans 140 ms, so a best of 5 moves by about 100 ms
  from one run of the suite to the next, which is about `tasks`'
  difference from 2026-12-07: it is that spread, not a change in
  deox's code (#1677, closed). In this quiet machine the slow runs have
  as few involuntary context switches as the fast ones, 4,000 to
  24,000: the counts above separate the two modes only under load.
- **`hashmap`, the C backend against LLVM, 10 rounds each:** elapsed
  248.6 and 247.4 ms (medians), user 236 and 233 ms, system 19 and 17,
  page faults and cycles equal. Both have runs near 205 ms and most
  near 250; the suite's best of 5 found the low case for the C backend
  (206.0) and not for LLVM (241.7). The LLVM backend's 1.17 is that,
  not the code (#1678, closed).
- **The slow mode, against the scheduler's settings (#1689):** on 32
  workers, 20 rounds each, the slow mode is rare in a quiet machine
  (2 runs of 20 as the runtime is, 13 of 20 at a load of 25 to 36),
  and none of three changes tried removes it. Searching 10 rounds
  instead of 50 before a worker parks saves about a third of the CPU
  (1.6 s of user and system time against 2.4) and costs about 30% on
  the round trips (57 to 59 ms against 44) and 6 to 10% on the storm;
  allowing at most half the workers to search changes neither. The
  choice between idle CPU and hand-off latency is put to the user
  before any change; #1689 stays open for it.

### dot in cycles

| | 2026-12-14, after #1625 | this run |
|---|---:|---:|
| C backend | 2.48 | 2.49 |
| LLVM backend | 2.71 | 2.71 |

Cycles per element, the mean of the three products, the median of five
whole runs of 30,000 repetitions: the window reads as the one of that
entry.

### Details

#### wordcount

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.06 | 14 | 60.4 | 257 |
| Rust (rustc -O) | 0.17 | 370 | 63.0 | 257 |
| Go (go build) | 1.99 | 1577 | 174.7 | 1033 |
| deox (C backend) | 0.12 | 159 | 16.5 | 258 |
| deox (LLVM backend) | 0.13 | 147 | 17.5 | 258 |

outputs agree: `total: 35799047`

#### binarytrees

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.09 | 18 | 729.3 | 34 |
| Rust (rustc -O) | 0.08 | 333 | 1109.3 | 33 |
| Go (go build) | 0.09 | 1496 | 687.8 | 41 |
| deox (C backend) | 0.10 | 110 | 378.2 | 34 |
| deox (LLVM backend) | 0.10 | 110 | 375.3 | 34 |
| deox, arenas (C backend) | 0.10 | 110 | 161.3 | 20 |

outputs agree: `long lived tree of depth 18	 check: 524287`

#### nbody

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.06 | 14 | 199.2 | 17 |
| Rust (rustc -O) | 0.10 | 360 | 141.3 | 17 |
| Go (go build) | 0.07 | 1496 | 274.2 | 17 |
| deox (C backend) | 0.11 | 118 | 199.4 | 17 |
| deox (LLVM backend) | 0.11 | 118 | 145.7 | 17 |
| deox, Simd (C backend) | 0.10 | 122 | 237.5 | 17 |
| deox, Simd (LLVM backend) | 0.12 | 122 | 197.9 | 17 |

outputs agree: `-0.169083134`

#### mandelbrot

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.03 | 14 | 163.7 | 17 |
| Rust (rustc -O) | 0.07 | 332 | 160.4 | 17 |
| Go (go build) | 0.07 | 1492 | 160.9 | 17 |
| deox (C backend) | 0.09 | 106 | 163.9 | 17 |
| deox (LLVM backend) | 0.10 | 106 | 162.7 | 17 |
| deox, Simd (C backend) | 0.09 | 110 | 323.2 | 17 |
| deox, Simd (LLVM backend) | 0.10 | 106 | 100.3 | 17 |

outputs agree: `2000x2000 iterations: 97631088`

#### sieve

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.04 | 14 | 110.4 | 49 |
| Rust (rustc -O) | 0.09 | 332 | 124.9 | 49 |
| Go (go build) | 0.08 | 1492 | 140.1 | 122 |
| deox (C backend) | 0.12 | 110 | 128.8 | 50 |
| deox (LLVM backend) | 0.10 | 106 | 132.4 | 50 |

outputs agree: `primes up to 50000000: 3001134`

#### hashmap

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.07 | 14 | 176.2 | 145 |
| Rust (rustc -O) | 0.16 | 351 | 315.9 | 104 |
| Go (go build) | 0.08 | 1496 | 310.3 | 130 |
| deox (C backend) | 0.11 | 114 | 206.0 | 110 |
| deox (LLVM backend) | 0.12 | 110 | 241.7 | 110 |

outputs agree: `strings: 250000 hits 31249875000`

#### strings

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.05 | 14 | 242.5 | 140 |
| Rust (rustc -O) | 0.15 | 348 | 88.5 | 78 |
| Go (go build) | 0.09 | 1514 | 231.8 | 82 |
| deox (C backend) | 0.12 | 123 | 114.0 | 91 |
| deox (LLVM backend) | 0.09 | 123 | 125.0 | 92 |

outputs agree: `14888890 2000001 12888890 14888890 14888890 100`

#### dispatch

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.05 | 14 | 148.0 | 55 |
| Rust (rustc -O) | 0.19 | 364 | 68.4 | 64 |
| Go (go build) | 0.12 | 1512 | 164.4 | 74 |
| deox (C backend) | 0.11 | 122 | 71.2 | 64 |
| deox (LLVM backend) | 0.12 | 118 | 83.7 | 64 |

outputs agree: `34962334951.7 181 2147482401 431054001`

#### tasks

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.05 | 14 | 1807.1 | 808 |
| Rust (rustc -O) | 0.21 | 406 | 1409.5 | 17 |
| Go (go build) | 0.08 | 1496 | 92.9 | 264 |
| deox (C backend) | 0.15 | 118 | 539.9 | 447 |
| deox (LLVM backend) | 0.14 | 114 | 579.7 | 447 |

C (cc -O2):

```
pingpong 200000 round trips: 717 ms
spawn storm 100000 tasks: 1257 ms (sum 100000)
```

Rust (rustc -O):

```
pingpong 200000 round trips: 554 ms
spawn storm 100000 tasks: 972 ms (sum 100000)
```

Go (go build):

```
pingpong 200000 round trips: 41 ms
spawn storm 100000 tasks: 79 ms (sum 100000)
```

deox (C backend):

```
pingpong 200000 round trips: 43 ms
spawn storm 100000 tasks: 323 ms (sum 100000)
```

deox (LLVM backend):

```
pingpong 200000 round trips: 46 ms
spawn storm 100000 tasks: 691 ms (sum 100000)
```

#### matmul

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.06 | 14 | 12.8 | 17 |
| deox (C backend) | 0.20 | 172 | 50.0 | 17 |
| deox (LLVM backend) | 0.18 | 155 | 27.1 | 17 |

C (cc -O2):

```
matmul 512x512 f32: 13 ms
checksum 2266.95
```

deox (C backend):

```
matmul 512x512 f32: kernel 17 ms, step 2 loop 29 ms
checksum 2266.93 2266.95
```

deox (LLVM backend):

```
matmul 512x512 f32: kernel 16 ms, step 2 loop 8 ms
checksum 2266.93 2266.95
```

#### lisp

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| deox (C backend) | 0.10 | 157 | 148.4 | 78 |
| deox (LLVM backend) | 0.14 | 148 | 139.9 | 78 |
| deox, arenas (C backend) | 0.09 | 149 | 55.2 | 176 |

outputs agree: `5205208750`

#### dot

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.05 | 14 | 3063.7 | 17 |
| Rust (rustc -O) | 0.14 | 335 | 477.7 | 17 |
| deox (C backend) | 0.12 | 119 | 612.4 | 17 |
| deox (LLVM backend) | 0.13 | 114 | 662.4 | 17 |
| deox, Simd (C backend) | 0.11 | 114 | 1246.4 | 17 |
| deox, Simd (LLVM backend) | 0.11 | 114 | 751.3 | 17 |

outputs agree: `dot 4096 x 100000: f16 -30646056 bf16 -30646056 f32 -30646056`

#### lists

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| deox (C backend) | 0.11 | 119 | 217.3 | 265 |
| deox (LLVM backend) | 0.12 | 114 | 200.5 | 265 |

outputs agree: `grid: 49995000000`


## 2026-12-14, dot in cycles: before #1614, after it, after #1625

The two entries below gave instruction counts. These are cycles, from a quiet machine on 2026-12-14: the load under 2, no other build or test, the three builds of each backend run back to back. Each figure is cycles per element, the mean of the three products (f16, bf16 and f32), the median of five whole runs of 30,000 repetitions.

| | before #1614 | after #1614 | after #1625 |
|---|---:|---:|---:|
| C backend | 4.19 | 2.48 | 2.48 |
| LLVM backend | 3.94 | 3.34 | 2.71 |

- **C:** the eight-accumulator loop with its checks proven away (#1614) takes 41% fewer cycles.
- **LLVM:** #1614 took 15% off, and keeping `acc` out of the frame (#1625) another 19%: 31% in all. Both backends' `dot_f32` and `dot_bf16` now run packed.
- **The noise floor:** in the same window, two builds of the AES-GCM kernels whose code differs by at most one instruction differed by up to 8% in some cells, from code layout alone. Read a difference of a few per cent here with that in mind. These are 41 and 31.

## 2026-12-14, dot under the LLVM backend: the accumulators out of the frame (#1612)

The entry below left the LLVM backend scalar on bench/dot's eight-accumulator loop: `acc` lived in the function's one frame, which the panic for unequal lengths makes escape. The LLVM backend now gives an alloca of its own to an aggregate the panic handler never reads: trivial, holding no secret, in a function with no `defer` or `onexit`. A vector already had one. `acc` then stays in registers, and `dot_f32` and `dot_bf16` run packed `mulps` and `addps` under LLVM as under C. A secret stays in the frame, where the wipes and the scrub expect it.

Measured the same way as the table below (exact instructions per element, the mean of the three products, one worker, 4,000 less 2,000 repetitions, `-O`, baseline x86-64):

| | before | after |
|---|---:|---:|
| C backend | 15.84 | 15.84 |
| LLVM backend | 18.08 | 15.5 |

Stack, `clang -O2 -fstack-usage` on the IR:
- nbody's `energy` goes from 120 bytes to 56, and its `main` from 1,784 to 1,544.
- binarytrees' `main` goes from 312 to 360.
- dot's `main`, into which the three products are inlined, goes from 712 to 936: the vectorized loops' own spill space.

## 2026-12-13, dot with eight accumulators: the checks out of the loop (#1592)

The deox program's three dot products are now summed eight accumulators wide, as the C, Rust and Zig programs sum them, `acc[j] += a[i * 8 + j] * b[i * 8 + j]`, with a tail for a length that is not a multiple of eight and a test that the lengths are equal. Every deox `dot` figure above this entry's date, in every table, is of the single-accumulator program it replaces. The printed totals do not change: every product and every partial sum is exact, whatever the order.

The checker now proves that loop's indices (SPEC §2.6, a product index and two lengths tested equal), so its body has no bounds check and no checked multiply or add on either backend.

- **The C backend vectorizes it:** `dot_f32` and `dot_bf16` run packed `mulps` and `addps`.
- **The LLVM backend does not yet.** The function's locals share one frame with the panic for unequal lengths. Passing the address of the panic's message makes the whole frame escape, `acc` with it, so `acc` stays in memory, out of the vectorizer's reach. With that panic replaced by a return, the same loop runs packed. #1612 keeps such arrays out of the frame.
- **`dot_f16` stays scalar on both,** at baseline, where each conversion is the runtime's portable code (the entry below, cause 2).

Exact instructions per element, the mean of the three products, one runtime worker, the difference between 4,000 and 2,000 repetitions, `-O`, baseline x86-64:

| | single accumulator | eight accumulators |
|---|---:|---:|
| C backend | 23.3 | 15.8 |
| LLVM backend | 18.6 | 18.1 |

Cycles: the entry "dot in cycles" above.

## 2026-12-13, a native binary's size: what a hello world carries

#1038's follow-up asks why a stripped deox binary is 102 to 156 KiB where C's is 14 to 18. The program is `println("hello")`, built `-O` on linux/amd64, with `-ffunction-sections -fdata-sections -Wl,-Map` added through `DEOX_CFLAGS` so that the link map names every function. Built, the file is 118,264 bytes, 13,328 of them the symbol table and its strings; stripped, as the suite measures, it is 104,936:

| section, stripped | bytes |
|---|---:|
| `.text` | 64,787 |
| `.eh_frame` and its header | 6,972 |
| `.data` | 4,264 |
| `.rodata` | 3,424 |
| dynamic linking (`.dynsym`, `.dynstr`, `.plt`, `.got`, relocations, versions) | 12,158 |
| the ELF and section headers, and alignment between the segments | about 13,300 |

C's hello (`cc -O2`, stripped) is 14,472 bytes, with 629 of dynamic linking: it calls `puts` alone, where the runtime calls the C library's threads, memory, files and clock. Most of the difference is the runtime's 71 KB of code and data, nearly all of it one object, the runtime compiled with the program. By subsystem, from the link map:

| what | bytes | share | when it runs |
|---|---:|---:|---|
| the profiler: CPU, heap and memory (`dx_prof_*`, `dx_memprof_*`) | 16,011 | 22% | when `DEOX_CPUPROFILE` or `DEOX_MEMPROFILE` is set, in any binary (docs/implementation.md: "profiling needs no other tool", SPEC §10) |
| the scheduler: workers, stealing, the timer, the poller, task stacks | 15,221 | 21% | always: `main` is a task |
| backtraces: DWARF lines, demangling (`dx_bt_*`, `dx_dw_*`) | 13,020 | 18% | on a panic, and for the profiler's symbols |
| the CPU probe's table and cgroup limits | 8,375 | 12% | at start-up: the features `@cpu` dispatches on, and the worker count a container allows |
| the task dump and the monitor (`dx_dump_*`, `dx_mon_scan`) | 6,414 | 9% | `DEOX_TASKDUMP`, and the monitor that finds a stuck worker |
| the cycle collector and deferred drops | 3,366 | 5% | always |
| start, exit, print, panic | 1,311 | 2% | always |
| coverage's flush | 752 | 1% | under `-cover` |
| the rest, by name not in a group above: the scheduler's `dx_steal*` (1.1 KB, which belong with it), scopes' cancels, the memory interval, random bytes, the profile's protobuf | 6,853 | 10% | |

**The cause.** A deox binary carries a runtime that C's doesn't: a scheduler, a cycle collector, and panics that print where they happened. It also carries, in every binary, tools that are switched on at run time and not at build time: the profiler and the task dump. Those two are 22 KB, about a fifth of the file. The design asks for them (docs/implementation.md, citing SPEC §10): any shipped binary can be profiled by setting an environment variable.

**What was considered, and declined by the user on 2026-12-13.**
- **A build flag that leaves out the profiler and the task dump:** about 22 KB off each binary, a fifth of hello's, at the cost of profiling a binary that was not built for it.
- **Address-only backtraces,** printing addresses where the runtime now reads DWARF and demangles: about 10 KB, at the cost of a panic's trace naming no lines.

Neither is made. The size is what the runtime ships: a scheduler, a collector, panics that say where they happened, and tools any shipped binary can switch on.

## 2026-12-13, dot: where the time goes, by instruction counts

#1038's follow-up asks why `dot` is the suite's largest loss: Zig takes 65.9 ms and Rust 481.6, against deox's 1038.8 (C backend) and 964.5 (LLVM). Timing runs are held while CI is busy, so this entry counts user-mode instructions (`perf stat -e instructions:u`). Each figure is the difference between 4,000 and 2,000 repetitions, divided by the elements: the loop alone, without start-up. Each program keeps one of the three dot products, built `-O`.

**Instructions per element**

| program | C backend | LLVM backend | C backend, `-cpu=x86-64-v3` | LLVM, `-cpu=x86-64-v3` |
|---|---:|---:|---:|---:|
| `dot_f16`, as the suite has it | 47.0 | 41.9 | 13.0 | 6.8 |
| `dot_bf16` | 13 | 10 | 13 | 8 |
| `dot_f32` | 8.0 | 3.8 | 8.0 | 3.4 |
| `dot_f16`, eight accumulators | 48.1 | 47.5 | 11.8 | 11.3 |
| `dot_f32`, eight accumulators | 8.5 | 8.3 | 8.5 | 8.3 |

C's own program (`cc -O2`) runs about 291,000 instructions a repetition, deox's 287,000. C's 3,084 ms is its `_Float16` casts: at baseline x86-64 each one is a call into libgcc.

**Three causes, in order of size:**

1. **Zig is built for this machine's processor, everyone else for baseline x86-64.**
   - The suite runs `zig build-exe -O ReleaseFast` with no `-mcpu`, and Zig's default target is the host's CPU.
   - Zig therefore has F16C for the conversion and AVX2 or AVX-512 for the products, and vectorizes its eight accumulators.
   - The other programs are built for baseline x86-64: SSE2, with no instruction to convert `f16`.
   - The 16 times is mostly that difference, not deox.
2. **At baseline, `f16` to `f32` is the runtime's integer code, about 20 instructions a conversion and two per element.**
   - `dx_f16_to_f32` (deox_core.h) tests for an infinity or NaN, then a normal number, then zero, then a subnormal, which it normalises in a loop.
   - With F16C (`-cpu=x86-64-v3`) the same loop is 7 to 13 instructions per element.
   - `bf16` is a shift and costs 10 to 13.
3. **No deox loop here vectorizes.**
   - **With one accumulator:** the f32 sum is in source order and IEEE, which no compiler may reorder, so it is one add after another. That is the language's rule, and C's with one accumulator is the same.
   - **With eight accumulators, as C, Rust and Zig write it:** it doesn't vectorize either, 8.3 to 8.5 instructions per element on both backends. Each `a[i * 8 + j]` carries its bounds check, and `i * 8` its overflow check (`dx_mul_int`). Those branches keep both compilers' vectorizers away.
   - Rust's `chunks_exact(8)` has neither check, and its loop vectorizes.

**What follows.**
- **For 1:** the suite builds Zig with `-mcpu=baseline` from now on, and Go with `GOAMD64=v1` written out. C's `cc -O2` (`-march=x86-64` on this machine) and `rustc -O` (SSE2 alone on x86_64) were baseline already. V's `-prod` was not checked: V isn't installed here.
- **Every Zig figure measured before this entry, in every benchmark, was built for the host's processor,** on the Apple M4 and M5 as on x86-64. They are not comparable with the others' until the suite is run again on a quiet machine. The figures are left as they were measured.
- **For 2:** reordering the portable conversion to test for a normal number first was measured and gains nothing (47.0 instructions an element before and after on the C backend, 41.9 and 41.0 under LLVM): both compilers lay the branches out that way already, and the cost is the bit work itself. The change is not made; what stays is a test that holds the portable conversion to the processor's, bit for bit, over every f16 (#1597).
- **For 3:** a bounds check made once before such a loop is #1592. Until then, a dot product that should run at vector speed is written over `Simd`.

## 2026-12-13, a page without its name section: −3.3 KB

A page `deox web` builds no longer carries its name section, the
functions' names for an engine's traces: `-names` or `-g` keeps it
(docs/web-page-size.md, "The names"). The section is cut from the
finished module, so the code is the code that had the names. CI's
figures, TestWebPageBudget, gzipped:

| page | #1538 | this |
|---|---:|---:|
| uibench page | 111,737 | 108,391 (−3,346) |
| examples/todo's module | 134,738 | 130,873 (−3,865) |
| uibench page, -jspi | 73,925 | 70,543 (−3,382) |
| examples/todo's module, -jspi | 79,910 | 75,955 (−3,955) |

The budgets come down with it, CI's figures times 1.01 rounded up to
the hundred: 109,500, 132,200, 71,300 and 76,800. The uinested
module's code and the child types' are unchanged: names are not code.

## 2026-12-13, a page without the C library's stdio or qsort: −5 KB

Two `fprintf(stderr, ...)` of a constant in deox_wasi.c's `main` and
`dx_wasi_init`, which a compiler makes `fwrite`, linked wasi-libc's
streams into every page, with their buffers, their locks and their
exit; a panic's `fflush(stdout)` kept them too; and a select's
channels were sorted with `qsort`. The runtime now writes the two
messages through `dx_host_write`, as all its output goes, flushes
stdout through a weak `fflush` and `stdout`, which only a program's own
C that writes to stdout brings in, and sorts a select's channels by
insertion (`dx_sort_chans`, deox_tasks.c): a select has the channels
its arms write, the largest in the tree five, and TestWasmSelectWide
runs one of 64 and a repeated one. Measured on main at b74494f2d as
TestWebPageBudget counts, gzipped by Go at its best compression:

| page | main | this |
|---|---:|---:|
| uibench page | 114,512 | 108,994 (−5,518) |
| examples/todo's module | 137,042 | 131,972 (−5,070) |
| uibench page, -jspi | 73,960 | 71,500 (−2,460) |
| examples/todo's module, -jspi | 80,571 | 78,107 (−2,464) |

`TestWasmPageNoPrintf` now also fails when a page links `fwrite`,
`fflush`, `fputs`, `__stdio_write`, `__stdout_write`, `__towrite`,
`__stdio_exit`, `__fwritex`, `qsort` or `__qsort_r`.

The budgets come down with it, from CI's figures on #1538 times 1.01,
rounded up to the hundred: the uibench page 111,737 (112,900, from
118,200), todo's module 134,738 (136,100, from 141,200), with -jspi
73,925 (74,700, from 76,700) and 79,910 (80,800, from 83,200), and the
uinested module's code 355,032 bytes (358,600, from 370,200). The child
types' code is unchanged.

## 2026-12-09, functions alike folded: −1.1 to −1.4 KB a page

deox web's last wasm-opt pass, but under -g, now also folds the
functions whose code is the same (`--duplicate-function-elimination`,
internal/wasmbuild's `finish`): a generic function's instances whose
types do not change its code, and the list helpers of types laid out
alike. Measured on main at 83109f4fb as TestWebPageBudget counts,
gzipped by Go at its best compression:

| page | main | folded |
|---|---:|---:|
| uibench page | 115,457 | 114,320 (−1,137) |
| examples/todo's module | 138,573 | 137,157 (−1,416) |
| uibench page, -jspi | 74,217 | 73,767 (−450) |
| examples/todo's module, -jspi | 81,524 | 80,608 (−916) |

The uinested module's code goes from 369,016 bytes to 357,327, and a
child type's from 30,029 to 28,828 (CounterMsg) and 44,664 to 41,382
(TeamMsg). The pass takes about 50 ms of todo's 4.4-second build.

- **Optimising again after the fold** (`-O2` a second time) gave
  more, −1,614 and −2,836, but it inlined the program's main into the
  runtime's task, and a trace lost the program's names
  (TestWasmTraceNames). It is not done.
- **The names** are kept, as before: without them, by mistake, a first
  measurement read −4.7 and −5.7 KB, most of it the name section.
- **A folded function** keeps one name, which a trace shows for the
  others (TestWasmTraceFolded). A build with -g folds nothing. A
  wasm-opt without the pass builds unfolded (TestWasmOptWithoutFold).

The budgets are this change's CI figures plus about one percent,
rounded up to the hundred: the uibench page 116,983 in CI (118,200),
todo's module 139,712 (141,200), and with -jspi 75,870 (76,700) and
82,372 (83,200). The uinested module's code is 366,495 in CI (370,200),
CounterMsg's 29,685 (30,000) and TeamMsg's 42,463 (42,900).

## 2026-12-09, a page built without -jspi has no -jspi run loop: −362 bytes

Since #1430, deox_host.js carried the run loop of a page built with
`deox web -jspi`, and every page downloaded it (#1463). The host keeps
one source, whose -jspi parts are marked; `deox web` writes them only
for a page built with -jspi, and in their place, for any other, a
refusal of a -jspi module (cgen.WebHostFor). deox-play serves the host
without them: the playground does not offer -jspi. Measured on main at
18c2728fd as TestWebPageBudget counts, gzipped by Go at its best
compression:

| page | main | this |
|---|---:|---:|
| uibench page | 115,988 | 115,626 (−362) |
| examples/todo's module | 138,725 | 138,725 |
| uibench page, -jspi | 74,251 | 74,251 |

The uibench budget goes from 119,800 to 119,400: CI's 118,161 on this
PR (118,519 before it) plus about one percent, rounded up to the
hundred.
The -jspi page's host is the source as it was, without its marking
lines.

## 2026-12-09, the list of drops trimmed: −167 bytes, and the budgets set from CI

The follow-up #1394 promised. Measured on main at 3a1de024e as
TestWebPageBudget counts, gzipped by Go at its best compression:

| page | main | trimmed |
|---|---:|---:|
| uibench page | 115,147 | 114,980 (−167) |
| examples/todo's module | 139,175 | 139,021 (−154) |

- `dx_drop_run` is folded into `dx_drop_low`. A panic's cleanup
  (`dx_drop_unwound`) runs what waits through it with no drop of its
  own (`fn` NULL). On WebAssembly that is one function fewer for
  Asyncify to instrument: −589 bytes of `dx_drop_run`, +419 in
  `dx_drop_low`, before gzip.
- The adapters an interface box's or a closure environment's drop is
  deferred through are the runtime's, once, not a static copy per unit.
  On a hosted or freestanding build, `DX_DROP_HDR` and `DX_DROP_PTR`
  call the drop itself where the stack has room, and reach the adapter
  only where it is low (`dx_drop_hdr_deep`). On WebAssembly they still
  go through `dx_drop_out` with the adapter. A function of their own
  there was tried and cost 371 bytes each, instrumented: more than it
  saved.
- The per-type List helpers for types whose drops can nest
  (`ui.Node`, which holds Nodes, and `ui.Attr`, which holds a closure)
  are not inlined, by design. The drop passes the helper's address to
  `dx_drop_out`, which calls it through it, so the helper must exist
  as a function. A direct call beside the counted one would add an
  inlined copy beside the one the list calls: the inline form of the
  test, tried in #1394, made the page 5% larger. A List of a type
  whose drops cannot nest calls its helper directly, and C inlines it.

On main itself the page had grown meanwhile, to 118,704 bytes in CI
on a merge with main at f402dab3b, and main's own run went over. What
grew it after the budget's 118,600 was set with #1394, measured merge
by merge on main as TestWebPageBudget counts (locally, which reads
about 2.7 KB below CI; the deltas carry over): #1414 +589 (std/ui's
prevent and stop_propagation, in ui_wasi.js), #1430 +504 (the -jspi
run loop in deox_host.js, which every page downloaded, #1463), #1415
+134, #1431 with #1450 +121, #1439 0 and #1449 −3. (This entry first
named #1415, #1439, #1449 and #1450 alone; the figures above correct
it.) This trim takes about 185
of that back (118,519 in CI on this PR), and the budgets are now CI's
figures plus about one percent, rounded up to the hundred, as a budget
is set: the uibench page 119,800 (118,519 in CI), and its -jspi build
77,200 (76,350 in CI, which had 0.7% of room). examples/todo's module
(140,929 in CI, budget 144,700) and its -jspi build (83,319, budget
85,200) keep theirs, with more than one percent.

## 2026-12-09, a page's glue inlined under the LLVM backend: −10 KB

Under the LLVM backend, a function a generic instance calls (C) and
whose body is in IR was reached through a C thunk into IR. For a page's
glue, a function that only calls `extern "js"` functions (std/ui's
`hear_events`, `after_patch`), that is three functions where the C
backend inlines one: the thunk, instrumented by Asyncify, the IR body,
and the bridge back to the import's C wrapper. Such a function now has
a C body under its C name, which C callers inline, beside its IR body
for IR callers (cgen's `jsGlue`, #1424). The C backend is unchanged,
and so is a page whose glue only IR calls (examples/web, byte for
byte). `deox web -backend=llvm`, the module:

| page | before (main after #1394) | after |
|---|---:|---:|
| uibench | 318,962 / 103,022 gzipped | 308,289 / 101,076 (−10,673 / −1,946) |
| examples/todo | 421,450 / 133,561 | 410,872 / 131,548 (−10,578 / −2,013) |
| examples/web | 257,480 / 94,285 | identical |

The budgets in `TestWebPageBudget` are the C backend's pages, which
this does not change.

## 2026-12-09, a deep drop on a page defers instead of exhausting the engine's stack: +1 KB at most

#1394 (#1377) made every drop of a heap object that can nest without
a bound look at how deep it is, and stop recursing past that. On
WebAssembly the stack a deep drop exhausts is the engine's own, which
the program cannot see: before it, a chain of `wrap`s a million long
trapped wasmtime with "call stack exhausted", and a page would have
done the same in the browser. Now drops nested past 256 go through a
list per task (`dx_drop_out`, deox_core.c), which costs a page:

| | main | #1394 |
|---|---|---|
| uibench page, here, `app.wasm` with `gzip -9` | 133,414 | 134,366 (+952) |
| uibench page, CI, gzipped | | 122,422 |

The +952 is the list's code and the helpers it calls through, by
function size before gzip:
- `dx_drop_low` 820, `dx_drop_run` 589, `dx_drop_out` 474, and the two
  adapters for an interface's and a closure's drop, 177 each. Asyncify
  instruments each, as each calls a drop through a pointer and a drop
  may park.
- One helper per type for the drop of a List whose elements can nest,
  about 2,500 for ui's types together (`ui.Attr`, `ui.Node`,
  `ui.Cmd` and lists of closures). Main inlined that code where it was
  dropped.

The test is only on drops that can nest without a bound (`dropMayNest`,
gen.go), which kept examples/todo's module under its budget (142,241
in CI).

#1423, below, landed first and brought the budget down to 117,600.
Measured again on its merge with main (3637bea00), as TestWebPageBudget
counts, gzipped by Go at its best compression: main's uibench page is
113,923 bytes here and this change's 114,508, +585. CI's toolchain
packed it larger before (the +952 above, and 122 bytes over the old
budget), so the budget is main's 117,600 plus the larger of the two,
rounded up to the hundred: 118,600. A follow-up folds the list's two
functions into one and calls the adapters only on the deep path, and
lowers the budget by what that recovers.
## 2026-12-09, a page's JavaScript without its comments: −4.7 KB

`deox web` wrote the host, and the standard library's JavaScript a
page imports, as the repository has them, comments and all: of
ui_wasi.js's 4,523 bytes gzipped, 2,007 were comments. They are now
taken out, and nothing else: no name is changed and no line of code
loses a space, so a stack trace reads as the source does
(internal/jsstrip). `deox web -g` writes them as they are, and the
playground serves the same files `deox web` writes, under a version
that changes with them. Gzipped by Go at its best compression, as
`TestWebPageBudget` counts them:

| file | with comments | without |
|---|---:|---:|
| deox_host.js | 9,556 | 7,033 |
| ui/ui_wasi.js | 4,523 | 2,516 |
| js/js_wasi.js | 763 | 684 |
| dom/dom_wasi.js | 341 | 235 |
| web/web_wasi.js | 1,020 | 765 |
| web/websocket_wasi.js | 1,372 | 1,080 |
| deox_test.js | 1,113 | 751 |

The uibench page, which loads the host, js, dom and ui, is 4,715 bytes
smaller: 118,835 here before, 114,120 after. The budget comes down by
that much, to 117,600: the files are the same on every toolchain, so
CI's page loses what this one does. examples/todo's budget counts its
module alone, which does not change.

## 2026-12-08, std/ui refuses script URLs, inline handlers and script text: +6.3 KB

#1249 makes std/ui write no URL a browser would run, no inline handler
and no script text: a URL attribute's `javascript:`, `vbscript:` or
`data:` other than an image's goes nowhere (`ui.raw_url` writes one as
given), `ui.attr` refuses `on...` and `srcdoc`, and `el` refuses a
script's text. The checks sit in `written()`, which `ui.html`, a page's
first render and its patches all go through.

That costs the page code. Counted as `TestWebPageBudget` counts it:

| | main before #1249 | with #1249 |
|---|---:|---:|
| uibench page, here (clang 23.1.5) | 111,533 | 114,624 |
| examples/todo's module, here | 133,845 | 136,998 |
| uibench page, CI (clang 20.1.2, wasi-sdk 26) | | 117,278 |
| examples/todo's module, CI | | 139,920 |

The first version was 4.2 KB gzipped, inlined into `written`, the view
and `el`. One case-folding matcher for every list of names, and a
`safe_url` that reads the URL once, brought it to 3.2 KB; keeping the
helpers out of line (`@noinline`) made it larger. Most of what is left
is Asyncify's instrumentation of string-building code: `safe_url` is
about 30 lines of deox and 3.3 KB of WebAssembly. So the cost shrinks
if pages lose Asyncify (JSPI). Writing the check in JavaScript for
pages was declined: a security rule written twice would drift, and one
function both renderers go through is what the finding asked for.

The values lane's review of #1249 found four more ways a page would
load or follow what its data said, and #1249 closes them in `el`,
which sees an element's tag and all its attributes:
- a script's `src` (or `href` in SVG), a `base`'s `href`, and the
  `href` of a link whose `rel` is `modulepreload` or `stylesheet`
  name the code a page loads, and only `ui.raw_url` gives them;
- an SVG `animate` or `set` whose `attributeName` names a URL
  attribute, and `http-equiv="refresh"`, are refused whatever made
  them.

Those cost the page another 3.1 KB here (114,632 before them, 117,800
after; examples/todo's module 137,015 and 139,581). Fixed messages in
place of formatted ones, and one function out of line for every
attribute's checks, brought them down from 3.8 KB. The two together
are 6.3 KB on main's 111,533.

The budgets are raised to the uibench page's 122,300 bytes and
examples/todo's module's 144,700. CI built the page at 117,278 before
the review's fixes, 1.023 times this machine's figure; the budgets are
this machine's figures after them times that ratio, plus about one
percent, and half a percent more for the ratio's own error.

## 2026-12-07, a page's budget: events queued by the page

std/ui's listeners were the program's: each event entered WebAssembly
to be read, and was sent on the loop's channel. #1209 kept what did not
fit in that channel beside it, and the uibench page grew 3,386 bytes
gzipped for it, unmeasured until afterwards. Shrinking that list in
deox made it larger still (124,569), so the listeners moved into
ui_wasi.js instead. Each event is a record queued by the page, which
the loop takes when it runs; docs/components.md, step 10, says how.

Each page was built with `deox web`, and its files gzipped one by one
by Go at its best compression, as `TestUIBench` and
`TestWebPageBudget` count them. The table's figures are this
machine's (clang 23.1.5, Arch's wasi-libc 0+659+2e6fb9d8, binaryen
130). CI builds them with clang 20.1.2, wasi-sdk 26's sysroot and the
same binaryen, and its pages are about two percent larger: the uibench
page 113,269 bytes gzipped and examples/todo's module 136,098 as the
budget counts it, against 111,149 and 133,474 here. Binaryen is the
same on both, so the difference is clang's or wasi-libc's; which of
the two was not separated.

| | main at bf29bc420 (#1209) | events queued by the page |
|---|---:|---:|
| uibench page | 382,592 bytes, 123,514 gzipped | 339,913, 111,149 |
| uibench `app.wasm`, `gzip -9` | 108,321 | 94,677 |
| examples/todo `app.wasm`, as the budget counts it | | 133,474 |
| examples/todo `app.wasm`, `gzip -9` | 144,535 | 131,872 |

The page is 13.6 times Preact's 8,180 bytes gzipped here, 13.8 times
in CI, and smaller than before #1209 (120,128 here). `TestWebPageBudget`
holds the uibench page to 114,400 bytes and examples/todo's module to
137,500, each what it weighed in CI plus about one percent. The budget
is CI's, since CI is where the test is held; a run on another
toolchain can read about two percent lower or higher. A change that
grows either past its budget fails the test, and says so in this file
and raises the number in the same change.

## 2026-12-07, std/ui against Preact, main as built

The quiet runs before were taken on #1193's first version, which
rendered at once whatever came before. The loop that merged waits for
the frame when it has already rendered in this one, and was measured
only at a load up to 26.6. These are quiet runs of main as built.

`TestUIBench` on main at bf29bc420 (with #1193 and #1209), in a
headless Chromium 153 on Linux 7.2 (AMD Ryzen AI Max+ 395, 32
threads). There were three runs, under the test lock, one before each
run of #1220's, seven repetitions each. Each started at a one-minute
load under 15: 14.7, 9.8 and 6.5. The ranges are over the three runs,
and the medians are std/ui's and Preact's own, in ms.

| Operation | std/ui, ms | Preact, ms | ratio |
|---|---:|---:|---:|
| create 1,000 rows | 45.2 to 49.2 | 44.9 to 46.8 | 1 to 1.1 |
| replace 1,000 rows | 44.3 to 56.8 | 46.2 to 50.3 | 1 to 1.1 |
| update every 10th row | 19.2 to 26.1 | 21.5 to 31.1 | 0.8 to 1.1 |
| select a row | 34.2 to 34.4 | 27.8 to 34.5 | 1 to 1.2 |
| swap two rows | 27.4 to 28.8 | 24.7 to 26.5 | 1 to 1.1 |
| remove a row | 22.5 to 30.1 | 27 to 28.6 | 0.8 to 1.1 |
| create 10,000 rows | 462 to 477.2 | 454.5 to 482.1 | 1 |
| append 1,000 rows | 53.4 to 57.3 | 52.7 to 68.5 | 0.8 to 1.1 |
| clear 1,000 rows | 22.3 to 22.7 | 22 to 22.8 | 1 |

On every operation std/ui takes 0.8 to 1.2 times Preact's time; the
loop as built keeps what the first version measured. Selecting a row
was 1.2 in one run, where Preact's median was 27.8 ms against its
usual 34.5, and 1.0 in the other two. The page is 123,514 bytes
gzipped here (with #1209's list); #1220 takes it to 111,149 here and
113,269 in CI (the entry above).

## 2026-12-07, rendering in the turn

`TestUIBench` on main at c1a8f1dc and with std/ui's loop rendering as
soon as it has taken the messages waiting, rather than at the next
animation frame (docs/components.md, step 10). The runs were three of
each, in turn (main, then the change), seven repetitions each, at a
one-minute load of 11.0, 8.3, 7.1, 6.1, 4.8 and 4.0. Times are
std/ui's own medians in ms; the ranges are over the three runs.

| Operation | main, ms | the change, ms | Preact, ms | main, ratio | the change, ratio |
|---|---:|---:|---:|---:|---:|
| create 1,000 rows | 61.3 to 63.1 | 42.1 to 47.3 | 42.5 to 46.9 | 1.4 to 1.5 | 0.9 to 1.1 |
| replace 1,000 rows | 62.2 to 65.4 | 46.2 to 48 | 43.5 to 56.2 | 1.3 to 1.5 | 0.9 to 1 |
| update every 10th row | 36.3 to 38.3 | 18.6 to 21.3 | 21.7 to 32.5 | 1.1 to 1.2 | 0.6 to 0.9 |
| select a row | 51.1 to 51.8 | 34.3 to 34.4 | 34.4 to 34.9 | 1.5 to 1.5 | 1 to 1 |
| swap two rows | 44.6 to 46.6 | 27.6 to 28.3 | 23.6 to 26.5 | 1.7 to 2 | 1.1 to 1.2 |
| remove a row | 47.6 to 49.5 | 28.8 to 31.2 | 25.9 to 29.1 | 1.7 to 1.9 | 1.1 to 1.1 |
| create 10,000 rows | 468.2 to 501.8 | 469.2 to 480.5 | 450.5 to 483 | 1 to 1.1 | 1 to 1.1 |
| append 1,000 rows | 67.2 to 72.4 | 51.7 to 56 | 50.2 to 69 | 1.3 to 1.3 | 0.7 to 1.1 |
| clear 1,000 rows | 39.2 to 40.4 | 21.9 to 23.1 | 21.6 to 23.7 | 1.8 to 1.9 | 0.9 to 1 |

Every operation but creating 10,000 rows is about one frame shorter;
there the frame is lost in half a second of work. Before the change,
std/ui rendered in an animation-frame callback asked for after the
benchmark's own, so the benchmark found the result one frame later
than Preact's, which renders in a microtask after the click. The
uibench page is 119,486 bytes gzipped (119,815 before), and
examples/todo's module 140,899 (141,031).

Those runs rendered at once, whatever came before. That makes a
render for each message of a flood from separate tasks. A thousand
messages posted to the window took 999 renders, while main lost most
of them: its listener drops what does not fit in the loop's queue of
256 while the loop waits for the frame, and the page counted 257 or
513. The loop as built renders at once only when a frame has begun
since its last render. Otherwise it takes messages until the next
frame rings its bell, then renders once.

Flood (`TestUIFloodBrowser`, 1,000 messages, three runs each):

| | counted | renders | frames | ms |
|---|---:|---:|---:|---:|
| main | 257, 257, 513 | 1 to 2 | 300 to 301 | 5,000 (the page gave up) |
| rendering at once | 1,000 | 999 | 1 | 50 to 57 |
| the loop as built | 1,000 | 1 | 1 | 33 to 69 |

`TestUIBench` for the loop as built: three runs of main and of it in
turn, seven repetitions. The load rose from 12.7 to 26.6 during them.
The ratios to Preact:

| Operation | main | the loop as built |
|---|---:|---:|
| create 1,000 rows | 1.1 to 2.3 | 1.0 to 1.3 |
| replace 1,000 rows | 1.1 to 2.0 | 0.8 to 1.3 |
| update every 10th row | 1.1 to 1.3 | 0.9 to 2.1 |
| select a row | 1.5 | 1.0 |
| swap two rows | 1.7 to 2.0 | 0.8 to 1.3 |
| remove a row | 1.1 to 1.6 | 1.1 to 1.2 |
| create 10,000 rows | 0.9 to 1.0 | 1.0 to 1.1 |
| append 1,000 rows | 1.1 to 1.2 | 0.9 to 1.1 |
| clear 1,000 rows | 1.5 to 1.9 | 1.0 to 1.4 |

The 2.1 for updating every tenth row is from the run at the highest
load, 26.6. The page as built is 120,128 bytes gzipped, and
examples/todo's module 141,107.

## 2026-12-07, a page after one instance per binding

docs/web-page-size.md has what changed: a generic function had an
instance for each generic caller, and `strtoull` is parsed by hand on
a page. The pages were built with `deox web` on main at cd157ff7 and
with the change. Each file was gzipped one by one, as `TestUIBench`
counts them; a module alone is `gzip -9`.

| | main | one instance per binding | and no strtoull |
|---|---:|---:|---:|
| uibench page, gzipped | 132,768 | 121,551 | 119,815 |
| uibench `app.wasm`, gzipped | 117,916 | 106,896 | 105,263 |
| examples/todo `app.wasm`, gzipped | 155,783 | 142,429 | 141,031 |

The uibench page is 14.6 times Preact's 8,180 bytes gzipped.
`TestUIBench` ran six times on each, one run of main and one of the
change in turn. Three runs were at a one-minute load of 9.5 to 14 with
three repetitions each, and three at 2.5 to 6.6 with seven. std/ui's
own times overlap between the two on every operation:

| operation | main, ms | the change, ms |
|---|---:|---:|
| create 1,000 rows | 58.5 to 76.1 | 63.7 to 100 |
| replace 1,000 rows | 60.9 to 74.2 | 65.0 to 72.1 |
| create 10,000 rows | 457 to 564 | 468 to 661 |
| append 1,000 rows | 65.8 to 78.5 | 63.0 to 78.7 |
| swap two rows | 44.9 to 50.0 | 44.7 to 49.6 |
| clear 1,000 rows | 39.5 to 42.5 | 40.3 to 42.5 |

The change's highest figures (100 and 661) are from its first run,
the first of all, at a load of 14. Without that run, the medians to
create 1,000 rows are 65.3 ms for main and 69.3 for the change. The
4 ms is inside both ranges, and at the lower load the two medians
are 59.4 and 64.0. To check whether it was the call to the one `el`
(about seven a row, where each element function had its own copy
inlined), `el` was marked `@inline` and run against the change: three
runs each, in turn, at a load of 6 to 12.9, seven repetitions. It
takes 62.2 to 66.8 ms to create 1,000 rows, median 63.6, against 59.8
to 64.7, median 62.6, without it. It also makes the uibench module
4.5 KB larger gzipped (109,720) and todo's 6.6 KB (147,651). The
4 ms was the runs, not the call, and `el` is left as it is.

A native build is unchanged. clang at `-O2` inlined each copy of `el`
into its one caller, so the duplicates never reached the machine
code. examples/todo, examples/http.dx, examples/lisp.dx and
examples/chat.dx are byte for byte the same binaries. The generated
C for examples/todo is 438,026 bytes, against 475,510 before, with 61
generic instances in place of 77; examples/http.dx's is the same.
The four built with a cold cache in 20.0 s against 20.6 s (the sum
of three runs' medians, at a load of 29 to 37), which is within the
runs' spread.

## 2026-12-07, std/ui against Preact after the patch list

`TestUIBench` (cmd/deox/ui_bench_test.go) on main at b1af7377, after
#1135 (a frame's changes applied in one call, docs/components.md step
9): three runs, each the median of three of every operation, in a
headless Chromium 153 on Linux 7.2 (AMD Ryzen AI Max+ 395, 32
threads), one after the other under the test lock, at a one-minute
load of 14.7, 13.2 and 12.5. The ranges are over the three runs.

| Operation | std/ui, ms | Preact, ms | ratio |
|---|---:|---:|---:|
| create 1,000 rows | 68.6 to 76.4 | 54.4 to 58.8 | 1.3 |
| replace 1,000 rows | 69.5 to 75.2 | 62.9 to 75.5 | 1.0 to 1.1 |
| update every 10th row | 36.9 to 40.2 | 22.5 to 28.9 | 1.4 to 1.7 |
| select a row | 51.4 to 52.2 | 33.2 to 35.2 | 1.5 to 1.6 |
| swap two rows | 47.1 to 48.1 | 25.1 to 29.1 | 1.6 to 1.9 |
| remove a row | 47.3 to 49.2 | 27.9 to 33.5 | 1.4 to 1.8 |
| create 10,000 rows | 547.2 to 563.7 | 509.6 to 608.7 | 0.9 to 1.1 |
| append 1,000 rows | 75.2 to 112.4 | 61.3 to 72.2 | 1.1 to 1.8 |
| clear 1,000 rows | 41.1 to 47.0 | 24.3 to 24.9 | 1.7 to 1.9 |

Making rows takes 1.0 to 1.3 times Preact's time, 10,000 rows at par
(append's 1.8 is one run's 112 ms; the other two are 1.1 and 1.2).
It took 2.4 to 3.2 times before #1135. The operations that touch a row
or two take 1.4 to 1.9 times. #1135 did not change them: they sit near
a frame's floor, and std/ui renders at the next animation frame where
Preact renders in the same turn.

The std/ui page is 437,190 bytes, 143,479 gzipped. That is up from
131,878 gzipped in the entry below, and the cause is not yet measured
(#1102, the page size). The Preact page is 19,720 bytes, 8,180 gzipped.
The cause was one `snprintf`; the next entry has the page without it.

## 2026-12-07, a page's size: the printf #1141 linked, and without it

The entry above found the std/ui benchmark page 11.6 KB larger
gzipped than when #1122 measured it. The cause is #1141. It wrote one
message of the wasm scheduler, for a panic whose cleanup waits, with
`snprintf`, and every page links the scheduler. So wasi-libc's
`printf_core`, `vfprintf`, `pop_arg`, `__fwritex`, `wcrtomb`, `frexp`
and what they call came into every page: 20.6 KB of code and 2.4 KB of
data. #1159 writes the message by hand, and `TestWasmPageNoPrintf`
fails when a page's module links the C library's formatted I/O.

Each page was built with `deox web` at the commit named, and its
files were gzipped one by one, as `TestUIBench` counts them (Go's gzip
at its best compression). `app.wasm` alone is `gzip -9`'s size, as in
the entry below.

| main at | uibench page, bytes | gzipped | its `app.wasm` gzipped | examples/todo `app.wasm` gzipped |
|---|---:|---:|---:|---:|
| 8c3f5938 (#1122) | 419,949 | 134,165 | 121,190 | 158,916 |
| 1a4610e5 (#1135 merged, before #1141) | | | 117,699 | 155,575 |
| eeeeaede (#1141), to c54b5942 | 437,190 | 143,479 | 128,088 | 166,437 |
| ad1382c6 (#1159 merged) | 413,816 | 132,768 | 117,916 | 155,783 |

The uibench page is 16.2 times Preact's 8,180 bytes gzipped, and the
smallest it has been. Three more things the table shows:
- #1135's applier made the module 4.3 KB smaller gzipped, and its
  script, `ui_wasi.js`, is 2,376 bytes.
- No merge between #1141 and c54b5942 changed the module. std/web's
  WebSocket and client are not linked into a page that does not
  import them.
- The entry below gave 131,878 for #1122's page: `gzip -9` over the
  module, the host's script and the page, without std's scripts under
  `js/`. Counted as `TestUIBench` counts, the same page is 134,165.

No time is quoted here. The builds ran at a one-minute load of about
40, which changes no size.

## 2026-12-07, a std/ui page: what its module carries

docs/components.md measured a std/ui page at twenty times Preact's
download, and put it down to the runtime and the standard library a
module carries whatever it uses of them. Measured, that is not where
the bytes are. `deox web examples/todo` at 861db4d7, on Arch Linux:
clang 23.1.5, wasi-libc from Arch's package (0+659+2e6fb9d8), binaryen
130. Each section, function and data segment is read from the module by
`bench/wasmsize.py`, which reads the name section for the functions'
names. A whole file gzipped is `gzip -9`'s size; a section gzipped
alone is Python's gzip at level 9, which writes a header a few bytes
longer. The intermediate
modules (the link, the link after Asyncify, the merged module before
the last `wasm-opt`) are the build's own, kept for the measurement.

`app.wasm` was 703,947 bytes, 205,428 gzipped; the host's script
(9,854 gzipped) and the page (833) are the rest of the download.

| section | bytes | gzipped alone |
|---|---:|---:|
| code | 497,366 | 149,520 |
| DWARF (`.debug_*`, six sections) | 178,499 | 45,371 |
| names | 13,506 | 4,898 |
| data | 11,076 | 3,707 |
| everything else (types, imports, exports, table, ...) | 3,500 | |

**The DWARF is the C library's.** The program and the runtime are
compiled without `-g`; all 92 compile units the debug information
describes are wasi-libc's, whose Arch package is built with it. The
link kept it, and the last `wasm-opt -g` kept it too. A wasi-libc
built without debug information gives a smaller module than the one
measured here, as it would have given on another system.

**The code by origin**, each function being its own:

| origin | functions | code bytes |
|---|---:|---:|
| std/ui, its generic functions instantiated for the program's messages | 34 | 157,392 |
| the program, its closures included | 41 | 157,207 |
| cleanup handlers a frame registers for a panic's unwinding (`dxfu_`) | 117 | 66,762 |
| drops, clones and formatting of each type (`dxh_`) | 40 | 33,281 |
| the C library (malloc, qsort, stdio, ...) | 87 | 30,822 |
| the runtime (scheduler, channels, boxes, strings, the host) | 65 | 24,798 |
| std/dom | 17 | 19,758 |
| std/js | 9 | 5,032 |
| other std packages | 1 | 2,308 |

The program's `App.view`, 53 lines of deox, is 509 lines of C and
67,349 bytes, with std/ui's builders inlined into it; std/ui's start,
the loop that renders and dispatches, is 57,673.

**Asyncify instruments most of it.** The link was 300,631 bytes of
code; Asyncify, which lets a task park in a page, and the last
`-O2` made it 497,360, 65% more, spread over every origin above:
binaryen instruments each function that can reach the park, and it
counts every indirect call as one that can, and the program's
closures, method tables and drops are all called indirectly.

**Nothing is carried that is never reached.** wasm-ld already drops the
functions nothing refers to; from the module's 15 exports, its start
and its table, all 411 functions are reached. 151 of them, 90,338
bytes, are reached only through the table of function values: method
tables, drops and clones, closures, and the cleanup handlers, which a
frame registers by address. They are kept because their address is
taken, not because the link keeps what it should not.

### Done here

In a build that is not `-g`, a module with no scheduler is linked
without debug information, and a page's, which binaryen rewrites,
keeps it until binaryen's last pass, `--strip-dwarf` after its
`-O2`. The names stay, for traces; a build with `-g` keeps both.

Stripping at the link for a page too would make the todo module 3,474
bytes smaller gzipped (155,442), since binaryen inlines further in a
module with no DWARF, but it inlined the program's `main` into the
runtime's main task: a panic's trace under wasmtime lost the
program's frames (`dxe_main_f_main`, `dx_panic`) and kept the
runtime's. TestWasmTraceNames holds that the trace of a page and of a
module with no scheduler, built without `-g`, names them.

| page | before | after |
|---|---:|---:|
| examples/todo, `app.wasm` | 703,947 bytes, 205,428 gzipped | 517,251, 158,916 |
| the std/ui benchmark page (cmd/deox/testdata/uibench), module, script and page | 602,869, 177,765 | 417,360, 131,878 |

The web tests pass with it (TestWeb, TestWebTests, TestTodoExample,
and the browser tests in Chromium; Firefox, Safari and WebKitGTK were
not on the machine), and the WASI tests of cmd/deox.

### What else could go, largest first

Against the 158,916 gzipped bytes the todo module is after this change:

1. **Asyncify's instrumentation: about 66,500 bytes gzipped.** The
   same module without Asyncify is 92,400 gzipped (326,418 raw); it
   cannot run, since a task parks through Asyncify, but that is the
   ceiling. Two ways at it, neither a flag: tell binaryen which
   functions never park (drops, clones, the cleanup handlers,
   formatting, and whatever the compiler knows reaches no park) with
   `asyncify-removelist` written by the compiler, so that an indirect
   call through them is not counted as one that can park; or build
   a second module for browsers with JavaScript Promise Integration,
   which needs no instrumentation, and keep Asyncify's for the others.
2. **The cleanup handlers: 65,232 bytes of code**, each frame's drops
   for a panic's unwinding, about half of it Asyncify's. Where a
   panic ends the program, as it does on a page unless a task's scope
   catches it, the handlers of frames no scope can catch above would
   not be needed; that is a question of the language's rules for
   panics, not a flag.
3. **C compiled for size: 10,745 bytes gzipped.** `-Oz` in place of
   `-O2` for the program and the runtime makes the module 148,171
   gzipped. What it costs in speed is not measured: the page
   benchmark would say.
4. **The names: 4,898 bytes gzipped.** Kept, for traces.

A gzipped module of 92 KB would still be eleven times Preact's whole
page: the program's and std/ui's own code is the rest, the view above
first.

## 2026-12-07, what a box costs, against Rust's Box and Rc

#1038's dispatch profile found the shapes made and freed a third
dearer than Rust's `Box::new`, and binarytrees twice C's peak memory.
Measured in instructions in user mode (`perf stat -e instructions:u`),
since the machine's load went from 6 to 58 during the runs: each
figure per box is the count for 2,000,000 boxes less the count for
1,000,000, over 1,000,000, so the process's start and end cancel out.
Same AMD Ryzen AI Max+ 395, rustc 1.100.1 `-O`, gcc 16.2 `-O2`.

### Where it went: interface boxes skipped the box cache

The cache of boxes of each thread (2026-11-28, below) served `ref T`
and the cells of recursive values. The box of an interface value,
`let s: Shape = Circle{ r: k }`, was still `malloc` and `free` from the
C library, in both backends: about 350 of the 485 instructions each
shape cost, in glibc. It now comes from the same cache
(`dx_box_raw`, internal/cgen/runtime/deox.c), without being counted
among the live boxes, which are the handles' (`runtime.live_boxes`),
and its method table's drop gives it back with `dx_box_free`. Under
the address sanitizer and the memory profiler it is still the C
library's, as every box is.

Each shape of bench/dispatch, made behind an interface, kept in a
list, called once and dropped (the benchmark's first part alone):

| build | instructions per shape | peak RSS, 2,000,000 shapes |
|---|---:|---:|
| deox, C backend, before | 485 | 114 MiB |
| deox, C backend, after | 132 | 93 MiB |
| deox, LLVM backend, before | 485 | |
| deox, LLVM backend, after | 133 | |
| Rust, `Box<dyn Shape>` | 420 | 93 MiB |
| Rust, `Rc<dyn Shape>` | 452 | |
| Rust, `Arc<dyn Shape>` | 452 | |
| the same loop with no box, deox / Rust | 36 / 34 | |

Of the 132, by `perf record`: the loop and the list's push 57, the
box's memory and header 26 (`dx_box_raw`: the size class, a pop from
the free list, the header's four stores), its free 12 (`dx_box_free`:
a push back), the list's drop walking the elements 12, the method
table's drop, an indirect call, 12, and the call of `area` 6. Rust's
`Box` pays about 350 in glibc's `malloc` and `free` for the same
24-byte value; `Rc` adds its two counts and `drop_slow`, `Arc` the
same with atomics, which cost no more instructions here, uncontended.

The whole of bench/dispatch, best of 7 under a load of 10:

| build | instructions | run (ms) |
|---|---:|---:|
| deox, C backend, before | 1,063 M | 157.2 |
| deox, C backend, after | 712 M | 123.4 |
| deox, LLVM backend, before | 1,107 M | 173.3 |
| deox, LLVM backend, after | 756 M | 138.6 |
| Rust | 810 M | 111.3 |

deox now runs fewer instructions than Rust on dispatch. These figures
were taken before the new sort (the sort's section below) was on main:
what was left of Rust's lead in time was the sort, not the boxes.

### A counted box against Rc and Box

1,000,000 `ref P{ x: i }` of one `int`, kept in a list, read and
dropped, against Rust's `Rc<P>` and `Box<P>`:

| build | instructions per box | peak RSS, 2,000,000 |
|---|---:|---:|
| deox `ref P` | 106 | 79 MiB |
| Rust `Rc<P>` | 387 | 78 MiB |
| Rust `Box<P>` | 365 | 78 MiB |

Where a box's cost goes, piece by piece:

- **The size class with the header.** A box is its value and a 16-byte
  header, rounded to 16: an `int` takes 32 bytes, as glibc's smallest
  chunk does for Rust's `Rc` (two counts and the value, 24) and for a
  `Box` of 8 bytes. So the peaks are equal here. The header is dearer
  than `Rc`'s only for a value of more than 16 bytes, where `Rc` has
  8 bytes left over in its chunk and deox none.
- **The count's initialisation**: four stores (count, flags, the
  exclusivity count, the weak count), against `Rc`'s two. Two stores
  each box, a few percent of the 106.
- **Its updates** are plain increments and decrements, one test of the
  flags each for the atomic case (`DX_SHARED`, set when the box crosses
  to another task) and one for an immortal literal. `Arc`'s atomics
  cost Rust nothing more in instructions on one core; in cycles a
  `lock`ed add is several times a plain one, which deox pays only once
  a box has crossed.
- **The drop's indirect call**: a counted box of a struct is dropped
  by a direct call; an interface value's through its method table, as
  Rust's `dyn` is. 12 instructions a shape above.
- **The cache** is what makes the difference: a pop and a push on a
  list of the thread, against glibc's arena, bins and checks. It saved
  about 300 instructions a box for `ref`, and now does for interface
  values.

Not built, described: a box's count need never be tested for
`DX_SHARED` where the checker knows the box never crosses a task. Since
`shared T` will never cross one (docs/shared.md), its count could be
plain with no test at all, and the flag would stay only for the boxes
of values that do cross. It saves one load and one branch, well
predicted, per count update; the design question is whether the
checker's knowledge reaches every place a count is updated (a generic
instance, a box reached through an interface), which is step 12's
work, not this one's.

### binarytrees: the stretch tree outlived its use

binarytrees peaked at 66 MiB against C's 34, which the earlier section
put on the 16-byte header. It is not: a node, two pointers and a
header, is 32 bytes, the size of glibc's chunk for C's 16-byte node,
and a counted node costs about 400 instructions less than a `malloc`ed
one (8.55 G instructions for the run against C's 21.4 G). The memory
went to the stretch tree: C, Rust, Go and Zig free it before they make
the long-lived tree, and deox's program kept it to the end of `main`,
where its `let` ended. Both deox programs (counted and value) now make
it in a block of its own, which drops it there.

| build | peak RSS (MiB) | instructions |
|---|---:|---:|
| deox, counted, before | 66 | 8.56 G |
| deox, counted, after | 34 | 8.55 G |
| deox, value, before | 98 | |
| deox, value, after | 50 | |
| C | 34 | 21.4 G |
| Rust `Box` | 34 | 27.5 G |
| Rust `Rc` | 50 | 26.7 G |

Run times were not taken from these runs: the load reached 58 during
them. The suite's next run reads them.
## 2026-12-07, the sieve under LLVM: the overflow test is not the cost

The sieve entry below says the LLVM backend's marking loop keeps an
overflow test on `j += i` that clang does not remove, and puts the
backend's 10% on it. Why clang keeps it is found; that it costs the
10% is not so.

**Why it stays.** Both backends check `j + i` the same way (gcc's
`__builtin_add_overflow`, LLVM's `sadd.with.overflow`), and neither
source says anything of `j` or `i` beyond the loop's own `j <= limit`,
which does not rule out an overflow: `limit` may be near the largest
int. What lets gcc drop the test is a fact the C backend writes after
each bounds check (`dx_bounds`, deox_core.h): a length is at most
2^62, since no address space holds more. `i` and `j` both passed a
check against a length, so both are below 2^62 and their sum fits.
The LLVM backend's bounds check gives clang no such fact.

**Given the fact, clang drops it, and nothing is gained.** Two ways
were tried in a scratch build:

- *`!range` metadata on the load of the length*, from 0 to 2^62 at
  each indexing of a list, a slice or a string. clang then removes
  the test: branches fall from 667 M to 498 M, the C backend's count.
  But loop strength reduction now carries three induction variables
  where it carried two, the loop is eight instructions where it was
  seven, and instructions rise from 1,661 M to 1,927 M. Cycles do not
  fall: 1,028 to 1,038 M against 984 to 1,038 M before, four rounds of
  three runs each, and on the variant filled in one call 898 to 929 M
  against 849 to 907 M.
- *`llvm.assume` after the check*, the C backend's own form: clang
  does not carry it to the add, and the code is the same as before.

The test was a branch never taken, which the processor predicts and
runs beside the store the loop waits on; removing it saves nothing
there. What separates the backends on this loop is not found here:
the C backend ran 829 to 975 M cycles in the same rounds, the LLVM
backend 860 to 1,038 M, which on this loaded machine is within the
spread of either.

So no change is made. The `!range` on a length is correct and cheap,
and may help a loop elsewhere whose overflow test is not hidden; it
would be judged there, on a quiet machine, and with the instruction
count of its loop, not on this one.

How these were measured: `deox emit -backend=llvm` for the IR,
`objdump -d` and `perf annotate` for the loop, `perf stat -e
instructions:u,cycles:u,branches:u` on `bench/sieve` and on its
variant that fills the list with `List.filled`, in interleaved rounds.

## 2026-12-07, the sort: runs taken as they are, and a merge from both ends

After the branch-free merge of the dispatch entry below, the sort of
`bench/dispatch` still took about twice Rust's time, and Rust's is
another algorithm. This entry says what the prelude promises of `sort`,
what Rust's stable sort does that deox's did not, what was tried, with
counts, and what is built.

**What is promised** (the prelude's comment on `List.sort`, which is
all SPEC has of it): the list is sorted in place, so that `less(b, a)`
holds for no `a` before `b`, and the sort is stable. Nothing is said
of allocation (`sort` is not `@noalloc`) nor of how many comparisons.

**What it was**: runs of sixteen made by insertion, then merged
bottom-up between the list and a scratch buffer of its size, whatever
the input.

**What Rust's `sort_by` does** (driftsort, since 1.81) that it did
not: it takes runs that are already in order, or in reverse, as they
are; it merges runs of unequal lengths in an order that keeps them
balanced; and where the input has no runs it does not merge at all but
partitions (a stable quicksort, whose inner loop reads the list in
order and waits on nothing but a counter), with fixed networks for
small pieces, and it sorts few distinct keys in less than n log n.

Measured on a C program that has deox's sort as it is generated, with
variants, and Rust's on the same inputs: a million 64-bit integers,
the sort alone (the program without the sort subtracted), instructions
exact and cycles from three runs on the loaded machine of the entries
around this one (gcc 16.2.1 `-O2`, rustc 1.100.1 `-O`).

| input | deox, as it was | runs taken as they are, merged from both ends | Rust |
|---|---:|---:|---:|
| the benchmark's, random | 337 M instructions, about 210 M cycles | 293 M, 125 to 150 M | 228 M, 75 to 90 M |
| in order already | 202 M, 104 M | 7 M, under 5 M | 8 M, 2 M |
| in reverse | 265 M, 106 M | 12 M, about 5 M | 10 M, 2 M |
| rising runs of 1,000 | 272 M, 148 M | 157 M, 55 to 65 M | 181 M, 89 M |
| sixteen keys, at random | 329 M, 217 M | 291 M, 120 to 145 M | 54 M, 21 M |

**Where the time was.** On random input deox ran 1.5 times Rust's
instructions in 2.3 to 2.8 times its cycles. The branch-free merge
has no branch to miss and one chain to wait on: the next comparison
needs the two elements loaded, which needs the two indices, which need
the last comparison. An element merged costs that chain once, about 8
cycles, in each of sixteen passes over a million.

**What is built** (`DX_SORT_BODY`, the one template both backends
compile):

- *Runs taken as they are.* The list is cut where its order breaks: a
  stretch in order is one run, a strictly descending one is reversed
  where it lies, and a run shorter than sixteen is filled up by
  insertion as before. A list in order costs its n - 1 comparisons and
  no buffer. The runs' ends are kept in an array of at most n/16 + 1
  indices; a list of sixteen elements or fewer is sorted by insertion
  alone and allocates nothing, as it always was.
- *A merge from both ends.* Two chains at once: the front takes the
  smaller head, the back takes the larger tail, for as many steps as
  the shorter run is long, and the middle is finished from the front.
  Each chain waits only on itself, so the processor runs them side by
  side. Equal elements keep their order: the front takes the left of
  two equals, the back the right.
- *A comparison that is no order* could make the two chains take the
  same element, and an element copied twice is, for a string, freed
  twice. The chains take one element each a step, so the counts of
  what is left then go below zero; the merge is done again from the
  front alone, which copies each element once whatever it is told.
  The result is the list's elements in some arrangement, each once,
  as before. The template's comment argues it for every comparison,
  and it is attacked by tests: every length from 0 to 64 under six
  kinds of comparison that are no order, a fuzz function fed the
  answers, and the template itself in a C program, 9 million sorts of
  up to 300 elements and 100,000 of up to 20,000, by eight kinds of
  comparison, and 420,000 more under the address and
  undefined-behaviour sanitizers, with no element lost or twice.

`bench/dispatch` whole, five runs: under the C backend 1,064 M
instructions and about 560 M cycles before, 1,028 M and about 510 M
after; under the LLVM backend 1,107 M and about 610 M before, 1,104 M
and about 595 M after (clang gains less from the two chains than gcc).
Less than the table promises for the sort alone, and the machine's
load is in both.

**Tried and not kept.** Runs of 8, 24 or 32 in place of 16: the same
cycles within noise (270 to 274 M for the whole program), more
instructions above 16. The same merges in an order that keeps a block
in the cache until it is sorted: no gain (282 M against 271 M); a
million integers is 8 MiB and the passes read it in order.

**What would be worth building next, and is not small**: for input
with no runs, a stable partition in place of merging, as Rust has;
it is what the last row shows (few distinct keys in a sixth of the
time) and most of what is left of the first. It is another sort
beside this one, with its own worst case to bound, and a proposal
before it is code. The scratch buffer is still the list's size, where
Rust's is half; with runs of unequal length, merging the shorter of
two into the buffer would halve it, at a branch a merge.

How these were measured: `perf stat -e instructions:u,cycles:u` on
each variant and input, the generation of the input measured alone
and subtracted; the output of every variant checked sorted, with one
checksum.

## 2026-12-07, strings: split and join against Rust

What "strings: where the time goes" left written: `split` at about
twice Rust's time and `join` at half as much again, both read from a
clock under load. Counted instead, on the same AMD Ryzen AI Max+ 395
under a load average of 23 to 29: instructions in user mode, which do
not move from one run to the next, of `bench/strings` cut short after
each stage, the stage being the difference. No time is given.

| stage, instructions in user mode | deox, C backend | deox, LLVM backend | Rust |
|---|---:|---:|---:|
| the text built | 505 M | 511 M | 643 M |
| `strings.split`, 2,000,001 pieces | 184 M | 178 M | 230 M |
| `strings.join`, before | 182 M | 198 M | 80 M |
| `strings.join`, after | 82 M | 77 M | 80 M |

**split** was not behind: it runs fewer instructions than Rust's
`split(',').collect()`. What a clock saw is the kernel's side. A piece
is a `string`, three words where Rust's `&str` is two, so the list of
2,000,001 is 48 MB where Rust's is 32 MB, and the kernel hands over
and zeroes half as many pages again: system time for the stage read 4
to 18 ms for deox and 6 to 10 for Rust, and the count of page faults
moved from run to run by a factor of three, with what the kernel
backed by huge pages. That is the price of a string that keeps its
buffer alive, not a step to take in `split`.

**join** ran more than twice Rust's instructions. It pushed each part
and each separator onto a builder that grew by doubling, so the text
was copied again at each step, and the one-byte separator, a literal
too short for the builder's short copy, went through a call each
time. It now adds the lengths up first, makes the buffer once, and
stores a separator of one byte. 82 M instructions where it ran 182 M,
level with Rust's 80 M.

The whole of `bench/strings` goes from 2,693 M to 2,589 M instructions
on the C backend and from 2,997 M to 2,876 M under LLVM; Rust's runs
2,398 M. What is left between them is after the join, the upper-casing
and the 100 searches together: 1,815 M instructions for deox against
1,444 M for Rust, by subtraction and not split further here. The
build of the text is deox's by a fifth.

## 2026-12-07, strings and dispatch measured again

After the faster search (#1066) and the merge without a branch (#1067),
which the sections on `strings` and on `dispatch` further down
describe, with main's compiler at f1cad33c:
`python3 bench/suite.py --only strings,dispatch --runs 5` over
binaries a first run had just built and checked, every language built
again, on the AMD Ryzen AI MAX+ 395 with the toolchains of the whole
run of this date. No window this time: the 1-minute load average was
4.46 when the five runs began and 4.78 when they ended, 04:43 local
time, so a figure here can be a few percent above what a quiet machine
would read. The other languages read within 4% of the window's, but
for Go's `dispatch` (166.5 against 156.9) and V's (181.1 against
169.6).

| benchmark | C | Rust | Go | Zig | V | deox C backend | deox LLVM backend | C backend / C | LLVM backend / C | LLVM / C backend |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| strings | 242.7 | 84.3 | 229.5 | 535.8 | 1133.7 | 123.4 | 133.9 | 0.51× | 0.55× | 1.09× |
| dispatch | 142.4 | 69.2 | 166.5 | 86.1 | 181.1 | 116.3 | 125.1 | 0.82× | 0.88× | 1.08× |
| strings, in the window | 237.2 | 83.9 | 224.7 | 524.4 | 1119.9 | 235.8 | 246.2 | 0.99× | 1.04× | 1.04× |
| dispatch, in the window | 145.0 | 68.2 | 156.9 | 83.2 | 169.6 | 141.2 | 134.2 | 0.97× | 0.93× | 0.95× |

- **strings**: deox takes half the time it took, 123.4 ms (C backend)
  and 133.9 ms (LLVM), and half of C's and Go's. Rust is still ahead,
  84.3 ms: two thirds of deox's time, where it was a third. What was
  thought left here, `split` and `join`, was counted since ("strings:
  split and join against Rust", above): `split` does less work than
  Rust's, and `join` was fixed.
- **dispatch**: 116.3 ms and 125.1 ms, where it took 141.2 and 134.2;
  ahead of C (142.4) and Go. Rust takes 69.2 ms, 0.6 of deox's time,
  and Zig 86.1, 0.74. What is left is the sort, which is another
  algorithm in Rust and twice as fast, the boxes made and freed, and
  under LLVM the interface call. The LLVM backend's figure moved
  though #1067 changed nothing for it: 134.2 in the window, 125.1
  here; the two runs are not on the same footing to say why.

### strings, measured again

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.10 | 14 | 242.7 | 137 |
| Rust (rustc -O) | 0.35 | 348 | 84.3 | 77 |
| Go (go build) | 2.30 | 1514 | 229.5 | 90 |
| Zig (ReleaseFast) | 14.50 | 583 | 535.8 | 75 |
| V (-prod) | 0.24 | 939 | 1133.7 | 167 |
| deox (C backend) | 0.29 | 119 | 123.4 | 92 |
| deox (LLVM backend) | 0.36 | 115 | 133.9 | 92 |

outputs agree: `14888890 2000001 12888890 14888890 14888890 100`

### dispatch, measured again

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.05 | 14 | 142.4 | 54 |
| Rust (rustc -O) | 0.17 | 364 | 69.2 | 63 |
| Go (go build) | 0.11 | 1512 | 166.5 | 84 |
| Zig (ReleaseFast) | 14.95 | 617 | 86.1 | 34 |
| V (-prod) | 0.20 | 939 | 181.1 | 59 |
| deox (C backend) | 0.29 | 106 | 116.3 | 74 |
| deox (LLVM backend) | 0.31 | 106 | 125.1 | 74 |

outputs agree: `34962334951.7 181 2147482401 431054001`

## 2026-12-07, tasks: where a storm's end goes

#1038's last line of numbers: after #1049, a group's 100,000 tasks take
about 250 ms to end once `main` has their values, and the process uses
more processor time than the program of detached tasks it replaced.
This entry says where that goes, and what one change to the runtime
takes of it.

The program is the storm of `bench/tasks` alone, on a group, printing
its own clock at three points: all started, all values received, all
ended (after `tasks.wait()`). Same machine as the entries above, loaded
as they say (load average 30 to 40), so the phases are given as ratios
and the rest as counts: each line is the median of five runs, and the
batches moved by tens of percent between them.

**The end phase is the scheduler's, not the tasks'.** With one worker
(`DEOX_WORKERS=1`) there is no end phase at all: each task ends when
`main` takes its value, and the whole run costs a third to a tenth
of the processor time.

| workers | end phase | user + kernel time | voluntary context switches | page faults |
|---|---:|---:|---:|---:|
| 1 | 0 ms | 0.1 + 0.2 to 0.3 s | 200 to 300 | 108,551 |
| 4 | about as long as the start phase | 0.4 to 0.6 + 0.7 to 0.9 s | 53,000 to 88,000 | 106,700 |
| 32 (the default here) | about as long as the start phase | 0.3 to 0.9 + 0.4 to 1.4 s | 12,000 to 219,000 | 107,200 |

A task is one page fault whatever the workers (its stack's first
page); what multiplies is the kernel's share and the switches. `main`
runs on, receiving, while the tasks it wakes wait in its worker's
queue for another worker to take them; each is taken, run for a few
instructions and ended by a worker that then looks for the next. In
user mode `perf` has that as locks: `pthread_mutex_lock` 16% (a
channel's lock from `dx_select_in` and `dx_chan_send` for two thirds
of it, then the scheduler's from `dx_stack_free` and
`dx_local_push`), an address in libc called from the same places,
taken for the lock's slow path, 11%, libc's allocator 14%,
`dx_global_take` 4.5%. But user mode is a quarter to a half of the
time: the rest is in the kernel, which `perf` could not sample here
(`perf_event_paranoid` is 2).

**One part of the kernel's share is the stacks, and it could move.** A
task's stack went back to a pool when the task ended, and once the
pool held more than 256 the stack's pages were given back to the
system there and then: one `madvise` a task, 100,000 in a storm, each
of which interrupts every processor running the program so that it
forgets the pages. A runtime that never gives the pages back
(a scratch build) ends its tasks in 0.55 to 0.7 of the time and
spends a third less in the kernel, or more. And giving them back at
once bought nothing that keeping them would lose: the peak is the
same (418 MiB resident with 100,000 tasks alive, either way), and
Linux counts pages released with `MADV_FREE` as resident until it
wants them.

So the runtime now gives a stack's pages back when a worker has
nothing to do, not when a task ends (`dx_stacks_trim`): one worker at
a time, 64 stacks between two looks for work, until the pool is back
to 256 warm ones. The storm's tasks end with no `madvise` among them,
and the pages go once the workers are idle.

| workers | end phase, after / before | kernel time, after / before |
|---|---:|---:|
| 1 | no end phase; the receive phase is 0.4 of what it was | 0.65 |
| 4 | 0.45 to 0.6 | 0.6 to 0.7 |
| 32 | 0.3 to 0.4 | 0.7 to 0.95 |

With one worker the tasks end while `main` receives, so it is the
receive phase that had the `madvise` calls and loses them.

**What is left** is the first cause: a task woken by a receive is run
by a worker other than the one that woke it, at the price of a wake-up
and a lock or two each, where one worker alone runs the 100,000 in a
fraction of the processor time. Whether a worker should take more than
one woken task at a time, or the waker run them itself when they are
this short, is a change to the scheduler that the ping-pong half of
this same benchmark measures in the other direction, and needs a
quiet machine and the kernel's side of the profile. It is not done
here.

How these were measured: the program's own three times and `wait4`'s
resource use (user and kernel time, context switches, page faults,
peak RSS) for the median run of five, at `DEOX_WORKERS` 1, 4 and
unset; `perf record -g -e cycles:u` on a `-profile` build for the
user-mode share.

## 2026-12-07, dispatch under the LLVM backend: the call is not slower, the sum is

The entry below left one thing unlooked at: the 10 million calls
through an interface of `bench/dispatch` take 30 ms under the C
backend and 52 to 56 under the LLVM backend. The call is the same
under both. What costs is where clang keeps the float the loop adds
the results to.

Same machine and the same load as the entries around this one, so
instruction counts are what is exact here, and times are only what one
run beside another read, five runs each (gcc 16.2.1, clang 23.1.5).

**One call, compared.** The loop is `for s in shapes { total +=
s.area() }`. Both backends load the box and the table from the
interface value and call the table's slot: three loads and an indirect
call. The slot holds a small function written in C that unpacks the
struct and runs the method. Under the C backend the method is in the
same unit and gcc inlines it there (`dxv_Shape_Tri_area` is two
multiplications and a return); under the LLVM backend the method is in
the IR unit, and the small function loads the two fields and jumps to
it. That is the whole difference in the call: about 18.7 instructions a
call against 20.4, counted on a program that is only this loop, 100 times
over a million shapes, and no difference in cycles there: 14.3 a call
under both.

**The 22 ms are two stores and two loads.** In the benchmark itself
clang compiles the same IR to this, for each call:

```
movsd  %xmm0,0x20(%rsp)     ; total, saved for the call
mov    -0x8(%r12),%rdi
mov    (%r12),%rax
call   *0x8(%rax)
movsd  0x20(%rsp),%xmm1     ; total, back
addsd  %xmm0,%xmm1
movsd  %xmm1,0x20(%rsp)     ; the sum, stored
movsd  0x20(%rsp),%xmm0     ; and read again, into the other register
```

No floating-point register survives a call on this ABI, so `total`
must be in memory across it: one store and one load a call is the
least, and it is what gcc emits for the C backend (`addsd
0x8(%rsp),%xmm0; movsd %xmm0,0x8(%rsp)`) and what clang itself emits
for the loop-only program above. Here the sum comes out in `xmm1`, the
loop wants it in `xmm0`, and the register allocator moves it through
the stack slot: a second store and a second load, each waiting on the
one before it, about ten cycles a call. The IR has none of this: in it
`total` is a plain `alloca double` that nothing takes the address of,
loaded once and stored once a round, which `mem2reg` turns into a
value.

What shows that this is the cause and not the call:

| the call phase, 10 million calls, ms as read | C backend | LLVM backend |
|---|---:|---:|
| the benchmark as it is | 29 to 37 | 47 to 66 |
| the two loops moved into a function of their own | 31 to 38 | 52 to 58 |
| the number of passes read from the arguments, so the outer loop is not unrolled | 30 to 35 | 49 to 60 |
| the results added as integers, `count += s.area() as int` | 28 to 30 | 24 to 28 |

With an integer sum, which lives in a register a call preserves, the
LLVM backend's calls are the faster of the two, with the conversion
and its range test in the loop. Moving the loops to a small function
or stopping the unrolling changes nothing: the eight instructions
above are in each of those builds.

So there is no fix in the IR deox emits: it is the same value in the
same order as the C the other backend writes, and which register the
sum lands in is the code generator's choice. Two things were looked at
and left:

- The table's small function could be given the method's body under
  the LLVM backend too (the method emitted where the C unit can inline
  it, or the unpacking written in IR). It would take the two
  instructions a call back, which no counter of cycles shows.
- A program that sums floats across calls in a hot loop gets the good
  code or the other from clang depending on things it does not
  control. Nothing in deox's source says which.

How these were measured: `perf stat -e instructions:u,cycles:u` on
the benchmark and on a copy that is only the call loop; the benchmark
with `time.now()` around the call phase, as the entry below timed it,
and three variants of that copy; `objdump -d` of each build's loop;
`deox emit -backend=llvm` for the IR.

## 2026-12-07, dispatch: where the time goes, and a merge without a branch

#1038 asks why Rust takes half of deox's time in `dispatch` (68.2 ms
against 141.2 and 134.2 in the quiet run below). Profiled with `perf`
on the same AMD Ryzen AI Max+ 395, under a load average of 20 to 40,
so counts in user mode are what is given, five runs each, and times
only as what one run beside another read.

The program makes 1,000,000 shapes behind an interface, calls `area`
on each ten times, then sorts 1,000,000 integers with a closure. Each
part timed, in ms:

| part | deox, C backend | deox, LLVM backend | Rust |
|---|---:|---:|---:|
| the shapes made | 40 to 45 | 43 to 47 | 27 to 31 |
| 10,000,000 calls through the interface | 30 to 31 | 52 to 56 | 35 to 39 |
| the sort | 78 to 86 | 53 to 55 | 25 to 27 |
| the rest of the process: its start, and the boxes freed at the end | about 35 | about 35 | about 25 |

The calls are not the cost: the C backend's are faster than Rust's.
The sort is. It is a merge sort, runs of sixteen by insertion and then
merged, with the closure inlined. Its merge step chose which side to
copy with a branch, which no predictor can learn on random data: the C
backend's program missed 9.0 million branches where Rust's missed 0.9
million. The step now reads the comparison as a number: it picks the
element's address, copies it and advances one index by it and the
other by its complement. clang had already compiled the LLVM backend's
merge that way.

| build | instructions | cycles | branches missed |
|---|---:|---:|---:|
| deox, C backend, before | 959 M | 629 to 670 M | 9.0 M |
| deox, C backend, after | 1,062 M | 547 to 562 M | 1.1 M |
| deox, LLVM backend | 1,106 M | 576 to 601 M | 1.1 M |
| Rust | 808 M | 354 to 389 M | 0.9 M |

The sort went from about 80 ms to about 58 on the C backend under
that load. The figures of the quiet run are not taken again here.

What is left against Rust: its sort is still twice as fast, 26 ms: it
is not a merge sort from runs of sixteen but one that partitions
(`sort_by` is stable, driftsort) with sorting networks for small
runs; a different algorithm is a step of its own. Making the shapes
takes a third more than Rust's `Box::new`, and freeing them at the end
as much. And the LLVM backend's interface call takes 52 to 56 ms where
the C backend's takes 30, which nobody has looked at yet.

## 2026-12-07, strings: where the time goes, and a faster search

#1038 asks why Rust takes a third of deox's time in `strings` (83.9 ms
against 235.8 in the quiet run below). Profiled with `perf` on the AMD
Ryzen AI Max+ 395 of the entries around this one, under a load average
of 20 to 25: so instructions and cycles in user mode are what is given,
five runs each (the instruction counts do not move, the cycles by a few
percent), and times only as what one run beside another read.

The program builds a text of 2,000,000 numbers and commas, splits it,
joins it, upper-cases it, and searches it 100 times. Each part timed,
in ms, three runs under that load:

| part | deox, C backend | Rust |
|---|---:|---:|
| build, `buf.push(f"{i},")` | 23 to 28 | 35 to 44 |
| `strings.split` | 36 to 39 | 18 to 25 |
| `strings.join` | 12 to 13 | 7 to 11 |
| `strings.to_upper` | 3 to 4 | 3 to 5 |
| 100 `strings.contains` | 247 to 251 | 55 to 71 |

The time was in the search: 100 needles such as `;1999999;`, each near
the end of 15.9 MB. `strings.index` tests sixteen positions at once
for two bytes of the needle, chosen as its two rarest by a fixed table
of how common each byte is in text, and compares the needle in full
where both match. Three things cost:

- The table ranks `;` as rare, so the two bytes were the needle's two
  semicolons, eight apart. In a text of fields every seven-digit field
  has them there: more than one position in sixteen was compared in
  full. The second byte is now the rarest one that is not the first
  again, when the needle has another.
- Each full compare was a call to `memcmp`. A candidate's first two,
  four or eight bytes are now compared in place, and `memcmp` is
  called for the rest only when they match.
- gcc kept half of the loop's values on the stack, between the call
  and the table Horspool's loop needs for the haystack's end. The
  vector loop is now a function of its own for each width of that
  first compare, not inlined, and stops while every position of a
  block still has the needle's length after it, so no position is
  tested for that.

The whole program, before and after, five runs each:

| build | instructions | cycles | wall, under load |
|---|---:|---:|---:|
| deox, C backend, before | 6,616 M | 1,185 to 1,383 M | 311 to 348 ms |
| deox, C backend, after | 2,691 M | 560 to 572 M | 141 to 156 ms |
| deox, LLVM backend, before | 7,145 M | 1,245 to 1,286 M | 292 to 566 ms |
| deox, LLVM backend, after | 2,997 M | 632 to 673 M (one run 1,029 M) | 237 to 298 ms |
| Rust | 2,398 M | 449 to 554 M | 139 to 181 ms |
| C | 4,620 M | 1,224 to 1,310 M | 317 to 502 ms |
| Go | 2,807 to 2,827 M | 1,317 to 1,390 M | 301 to 375 ms |

The 100 searches went from about 250 ms to 80 to 88 ms on the C
backend under that load (123 to 160 under LLVM), where Rust's took 55
to 71. The figures of the quiet run are not taken again here: the
table of 2026-12-07 below keeps what it measured, before this change.

What is left against Rust, in the table of parts: `split` takes about
twice Rust's time and `join` half as much again. `split` with a
one-byte separator calls `memchr` once a field, eight bytes apart
here, where Rust's scan is inlined; that is the next step, not taken
here. deox builds the text faster than Rust does.

(Counted since, in "strings: split and join against Rust" above: that
reading of `split` was wrong. It runs fewer instructions than Rust's,
and the clock's difference is the memory of its list. `join` was
behind, and is fixed there.)

## 2026-12-07, sieve and hashmap: where the time goes

#1038 asks why deox is behind C in `sieve` (10 to 20%) and in `hashmap`
(about 25%). Both were profiled with `perf` (`cycles:u`,
`cache-misses:u`, `perf annotate`, and a call graph for the misses),
under the C backend and the LLVM backend, on the AMD Ryzen AI Max+ 395
of the entries above. The machine was loaded (load average 30 to 40),
so no time is given here: what follows are counts of instructions,
cycles and cache misses in user mode, five runs each, and ratios of
them. A cycle count moved by 10 to 20% from one batch of runs to the
next; an instruction count did not move.

### sieve: the list is filled a flag at a time

The guess was bounds or overflow checks in the inner loop. They are
there and they are not the cost.

| build | instructions | cycles / C |
|---|---:|---:|
| C | 742 M | 1.00 |
| deox, C backend | 1,689 M | 1.21 |
| deox, LLVM backend | 1,661 M | 1.35 |
| deox, C backend, `List[bool].filled(limit + 1, false)` | 1,308 M | 1.03 |
| deox, LLVM backend, the same | 1,261 M | 1.11 |
| deox, C backend, `List[bool].with_capacity(limit + 1)` and the pushes | 1,639 M | 1.20 |

- **The marking loop** (`composite[j] = true; j += i`) is four
  instructions a store in C. The C backend's is six: the bounds test is
  a compare and a branch never taken, and gcc proves that `j += i`
  cannot overflow. The loop waits on its store, which lands a stride
  away each time, and the two instructions cost it nothing that the
  counters show: with the fill out of the way the whole program is
  within 3% of C.
- **The fill** is the difference. C asks `calloc` for 50 million zero
  bytes and the kernel hands it zero pages. The deox program, as
  written, pushes `false` 50 million times: eleven instructions a
  push under the C backend, because the list's length and capacity are
  read from and written to the frame on each (the slow path passes the
  list's address to `dx_list_grow`, so gcc keeps it in memory). That
  loop is 10% of the profile. Reserving the capacity first changes
  nothing: the cost is the pushes, not the growing.
- **The LLVM backend** keeps about 10% more than the C backend after
  the fill: its marking loop is seven instructions with three branches,
  the bounds test and an overflow test on `j += i` that clang does not
  remove. (Later the same day: the test is not that cost;
  removed, it saves no cycle. See the entry on the sieve under LLVM
  above.)

What this is: the C and Zig programs allocate their flags zeroed, the
Rust program pushes them as deox's does, and on the quiet machine of
this date's rerun Rust's time is within 4% of deox's. The benchmark is "a large growable array
with checked indexing", and the push loop is that; a deox program that
wants a list of n equal values writes `List[T].filled(n, v)` and pays
what C pays. One thing could still be done and is not measured as a
change: the overflow test on an induction variable bounded by the
loop's own condition, which the C backend's compiler removes and the
LLVM backend's does not.

A `push` whose slow path does not take the list's address was tried,
in plain C that has the shape of the generated code (a local list, 50
million pushes through an inlined helper, gcc 16 and clang at `-O2`),
and it is not what keeps the length in memory. Instructions a push:

| the slow path | the list later passed by address | gcc | clang |
|---|---|---:|---:|
| `grow(&list)`, as today | yes | 11 | 9 |
| the list copied in, grown by value, stored back | yes | 11 | 8 |
| the same | no, nowhere in the function | 7 | 8 |

Under gcc any later `&list` in the function does it: the variable is
addressable for the whole function, so the call in the loop may change
it, and the length is stored and the capacity read again on each push.
The generated code passes a list's address to its drop, to the copy
before a write to a shared list, and to other helpers, so changing
`push` alone gains nothing; the seven instructions need every such
helper to take the list by value or be inlined, which is how the C
backend holds a list and not a detail of `push`. What it would be
worth in time is not known: a push took 2.7 cycles as today, and the
two builds of the seven-instruction shape took 1.5 and 2.6 on the
loaded machine.

### hashmap: integer keys are level with C; string keys are not

The guesses were the hash function, the table's layout or the entry's
representation. For integer keys none of them costs anything:

| build, integer keys only (2 M inserts, 2 M hits, 2 M misses) | instructions | cycles / C |
|---|---:|---:|
| C | 249 M | 1.00 |
| C with deox's keyed hash (two folded multiplications) | 273 M | 1.03 |
| C with deox's layout (the `used` bytes apart from the entries) | 238 M | 0.67 |
| C with both | 263 M | 0.82 |
| deox, C backend | 360 M | 0.99 |
| deox, LLVM backend | 430 M | 0.99 |

deox's `Map[int, int]` takes C's cycles. Its keyed hash costs C 3%,
and its layout is the faster one: a table of 16-byte entries and a
byte each is two thirds of the memory of C's 24-byte entries, and the
loop waits on memory.

The gap of the whole benchmark is its second half, 250,000 string keys
built with `f"key-{i}"`, inserted, then looked up. Alone, with 2 million
keys so that it shows:

| build, string keys only (2 M) | instructions | cycles / C | cache misses |
|---|---:|---:|---:|
| C | 3,454 M | 1.00 | 13.6 M |
| C, freeing its keys and its table before it returns | 3,795 M | 1.12 | 15.0 M |
| C, each key in a block of 97 bytes | 3,390 M | 1.10 | 16.2 M |
| C, both | 3,731 M | 1.27 | 20.7 M |
| deox, C backend | 3,399 M | 1.83 | 42.8 M |
| deox, C backend, leaving through `os.exit(0)` | 3,007 M | 1.49 | 27.0 M |
| deox, the same, a string's first block 23 bytes and not 64 | 3,004 M | 1.32 | 24.5 M |
| deox, LLVM backend | 3,584 M | 1.75 | 44.6 M |

deox runs C's number of instructions and takes 1.8 times its cycles:
the time is in memory, three times C's cache misses. The call graph of
the misses says where:

- **36% are in `free`, called from the map's drop at the end of
  `main`.** deox frees what it owns when `main` returns: two million
  keys, one `free` each, in the table's order, which is not the order
  they were allocated in. The C program returns without freeing
  anything. Leaving through `os.exit(0)` takes 19% of the cycles away.
- **20% are in `malloc`, called from the f-string's buffer.** A string
  built by an f-string keeps the first block its buffer took: room for
  64 bytes behind a 32-byte header, a 112-byte piece of the heap for a
  key of ten bytes, where `strdup` takes 32. More memory is touched for
  the first time and the keys lie further apart for every later
  comparison. With a first block of 23 bytes (a 64-byte piece), tried
  in a scratch build, between 2 and 20% of the cycles go, over three
  pairs of runs: the spread is the machine's load.
- **What is left**, about 1.3 times C: `dx_hash_str` is 22% of the
  cycles (SipHash-1-3 under a key drawn per process, where the C
  program's FNV-1a is a multiplication a byte and no key), and the
  integer's digits 12% (`dx_sb_push_int`; C's `snprintf` is in its
  profile too).

Each of the three buys something. The drop at the end of `main` is the
same drop as anywhere else: a program's last frees are useless to it,
but they are what makes a leak checker's report empty, and a value with
a `drop` of its own runs it. The keyed hash is what keeps a table whose
keys a stranger chooses (a JSON object's names, a request's headers)
from being driven to n squared; the C program's FNV-1a can be. The
64-byte first block is what lets a string built a few bytes at a time
grow without a `realloc` per append, and `into_string` keeps it because
a shrinking `realloc` was measured at a fifth of the time of hashing
64 bytes into a digest's string (the comment above
`dx_sb_into_string`).

Two changes are possible and are not made here, because their gain
has to be measured on a quiet machine before it is claimed:

- an f-string whose parts bound its length (literal bytes, 20 for an
  integer) could reserve that much and not 64;
- at the end of `main`, a drop that only returns memory could be
  skipped, as `os.exit` skips it, in builds that are not checked for
  leaks. That changes what a program does at its end and is a decision
  about the language's guarantees, not a tuning.

How these were measured: `perf stat -r 5 -e cycles:u,instructions:u,cache-misses:u`
on the benchmark's own sources and on variants of them (the C program
with `-D` switches for the hash and the layout, each half alone, the
deox program with `List.filled` or `os.exit`), `perf annotate` for the
loops and `perf record -e cache-misses:u --call-graph dwarf` for the
misses.

## 2026-12-07, the whole suite again, on a quiet machine

All thirteen programs of `bench/`, built ten ways: C, Rust, Go, Zig, V,
deox under each backend, and deox's versions over arenas and over
`Simd` where a program has one. Every other job on the machine was
stopped for the fourteen minutes the two passes took.

Machine: AMD Ryzen AI MAX+ 395 (16 cores, 32 threads), 125 GiB, Arch
Linux (kernel 7.2.8). Toolchains: gcc 16.2.1 as `cc -O2`, rustc 1.100.1
`-O`, go 1.27.1, Zig 0.17.1 `-O ReleaseFast`
(https://ziglang.org/download/0.17.1/zig-x86_64-linux-0.17.1.tar.xz,
its minisign signature checked), V 0.5.3 `-prod`, its C at `-O3` with
its default garbage collector
(https://github.com/vlang/v/releases/download/0.5.3/v_linux.zip, the
release's SHA-256 checked), clang 23.1.5 for deox's LLVM backend, deox
at 19461626, release builds for baseline x86-64.

Method. Two passes, both inside the quiet window, 01:05 to 01:13 local
time:

- `python3 bench/suite.py --reuse --runs 5` over binaries a pass under
  load had built and whose outputs it had checked: the run times, each
  the best of 5 wall-clock runs of the whole process, and the peak
  RSS, the worst of 5, read from `wait4`. A run over 120 s would be
  stopped; none was.
- `python3 bench/suite.py --runs 1`, which builds everything again:
  the compile times, one cold build each (an empty cache for Go and
  for Zig, whose standard library is compiled each time, most of its
  11 s), and the stripped sizes. Its run times are not used.

The load average was 2.45 over a minute when the first pass began,
falling from the jobs just stopped. It read 404 at the end of that
pass and 20 at the end of the second, and both are the suite's own:
V's `tasks` starts 100,000 OS threads, and the kernel counts them.
`wordcount` is the first program timed, a minute after the machine
went quiet: deox's 20.0 ms there read 18.3 in the second pass and Rust's
61.4 read 53.7, so those two are within a fifth of what they would
read later.

`bench/dot/zig/dot.zig` no longer built: Zig 0.17 has no `**` on
arrays, and its three accumulators are now `@splat(0)`. No other
source changed.

### Summary (run time, ms)

| benchmark | C | Rust | Go | Zig | V | deox C backend | deox LLVM backend | deox arenas | deox Simd, C backend | deox Simd, LLVM backend | C backend / C | LLVM backend / C | LLVM / C backend |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| wordcount | 60.5 | 61.4 | 99.2 | 47.9 | 2526.3 | 20.0 | 18.4 | — | — | — | 0.33× | 0.30× | 0.92× |
| binarytrees | 699.7 | 1109.2 | 602.9 | 909.4 | 784.0 | 388.0 | 456.6 | 160.2 | — | — | 0.55× | 0.65× | 1.18× |
| nbody | 197.6 | 140.4 | 272.7 | 126.5 | 1106.3 | 197.6 | 153.7 | — | 236.5 | 195.5 | 1.00× | 0.78× | 0.78× |
| mandelbrot | 163.5 | 159.4 | 159.8 | 159.0 | 163.1 | 163.5 | 172.5 | — | 320.4 | 101.4 | 1.00× | 1.05× | 1.06× |
| sieve | 114.0 | 125.2 | 137.6 | 121.4 | 238.4 | 130.2 | 134.8 | — | — | — | 1.14× | 1.18× | 1.04× |
| hashmap | 174.8 | 316.5 | 343.5 | 162.6 | 288.5 | 220.6 | 271.3 | — | — | — | 1.26× | 1.55× | 1.23× |
| strings | 237.2 | 83.9 | 224.7 | 524.4 | 1119.9 | 235.8 | 246.2 | — | — | — | 0.99× | 1.04× | 1.04× |
| dispatch | 145.0 | 68.2 | 156.9 | 83.2 | 169.6 | 141.2 | 134.2 | — | — | — | 0.97× | 0.93× | 0.95× |
| tasks | 1722.5 | 1367.6 | 136.8 | 552.6 | 17164.3 | 417 | 464 | — | — | — | 0.24× | 0.27× | 1.11× |
| matmul | 12.2 | — | — | — | — | 62.6 | 79.2 | — | — | — | 5.11× | 6.47× | 1.27× |
| lisp | — | — | — | — | — | 169.8 | 169.4 | 54.4 | — | — | — | — | 1.00× |
| dot | 3084.4 | 481.6 | — | 65.9 | — | 1038.8 | 964.5 | — | 1251.3 | 710.8 | 0.34× | 0.31× | 0.93× |
| lists | — | — | — | — | — | 299.7 | 241.7 | — | — | — | — | — | 0.81× |

deox's two `tasks` figures are not the window's: they were taken two
hours later, with the runtime of #1049, and the window's were 2299.3
and 702.8 ms. See `tasks` below.

`strings` and `dispatch` were measured again later that night, after
#1066 and #1067: 123.4 and 133.9 ms, and 116.3 and 125.1 ms. This
table keeps the window's; "strings and dispatch measured again",
above, has the others.

### Reading it

Where deox wins:

- **wordcount**: 20.0 ms (C backend) and 18.4 ms (LLVM), the fastest
  of the ten; Zig takes 47.9 and C 60.5.
- **binarytrees**: 388.0 ms on counted boxes, the fastest without an
  arena (Go 602.9, C 699.7), and 160.2 ms over arenas in 20 MiB. On
  boxes it peaks at 66 MiB, twice C's 34.
- **mandelbrot over `Simd`, LLVM backend**: 101.4 ms, against 159 to
  164 for every scalar program.
- **dot**, against C and only C: 1038.8 ms against 3084.4.

Where it is level: **nbody** on the C backend (197.6 ms, C's time to
the tenth), **mandelbrot** (163.5 against C's 163.5; 172.5 under
LLVM), **strings** against C and Go (235.8 against 237.2 and 224.7),
**dispatch** against C and Go (141.2 against 145.0 and 156.9).

Where deox loses:

- **tasks**: this run found a fault, since fixed. In the window deox
  took 2299.3 ms on the C backend and 702.8 ms under LLVM, where the
  run of 2026-11-28 read 310 and 281, though the program printed the
  same timings as then. The time went after `main`'s last line: five
  runs by hand took 0.7 to 4.7 s and 0.7 to 5.5 s. Two things had
  changed. The program: since 2026-12-02 its tasks are a
  `task.group()`'s, not detached ones, and a group waits for every
  task to end before the process does; the detached ones were left
  behind by the exit, so the earlier figure measured less. And that
  wait met a quadratic step in the runtime: a parked task of a group
  is also a waiter on the group's stop channel, and left that queue
  by walking it (#1040). With that fixed (#1049) the same program
  takes 417 ms (C backend) and 464 ms (LLVM), the best of 5 at a load
  average of 4.9, 03:24 the same night: 30 ms for 200,000 round
  trips, the fastest ping-pong of the six (Go's is 52), 206 to 528 ms
  for the storm of 100,000, and the rest waiting for the tasks to
  end. Go is the fastest here, 136.8 ms, and deox second.
  The six programs do not end alike: C joins its 100,000 threads, and
  Zig and V wait for their tasks, inside the time they print; Rust and
  Go do not wait for the storm's threads or goroutines, and their
  process ends when the main one has its values; deox's group waits
  after the time it prints. So deox has two figures, the 236 ms it
  prints in its best run and the 417 ms of the whole process.
- **dot**: Zig takes 65.9 ms and Rust 481.6; deox takes 1038.8 (C
  backend), 964.5 (LLVM), and over `Simd` 1251.3 and 710.8. Sixteen
  times Zig's time, and twice Rust's.
- **strings**: Rust takes 83.9 ms, a third of deox's 235.8.
- **dispatch**: Rust takes 68.2 ms and Zig 83.2, about half of deox's
  141.2 and 134.2.
- **hashmap**: Zig 162.6 ms and C 174.8; deox 220.6 (1.26 times C) and
  271.3 under LLVM (1.55 times). It read 196.5 and 238.3 on
  2026-11-28; the compiler of 2026-11-29 builds a program that runs
  level with today's, so the difference is between the runs.
- **sieve**: C 114.0 ms, Zig 121.4, Rust 125.2; deox 130.2 and 134.8,
  14 and 18% behind C.
- **nbody**: Zig 126.5 ms and Rust 140.4; deox's LLVM backend 153.7
  and its C backend 197.6. The version over `Simd` is slower than the
  scalar one under both backends (236.5 and 195.5).
- **mandelbrot over `Simd`, C backend**: 320.4 ms, twice the scalar
  program's 163.5. A release build is for baseline x86-64, where four
  `f64` lanes are two SSE2 registers, and gcc lowers the masks poorly
  there. Built with `-cpu=x86-64-v3` the same source runs faster than
  the LLVM backend's (about 100 ms against 155, side by side under
  load after the window). The compiler of 2026-11-29 gives today's
  time: the figure is new because the program had only been timed on
  an Apple M5.
- **matmul**: 62.6 ms (C backend) and 79.2 ms (LLVM) against C's
  12.2. The programs do not do the same work: deox's makes the
  product twice, through std/tensor's vector kernel (16 ms; 17 under
  LLVM) and through the plain loop a tensor of a named `f32` takes (41
  ms; 59), where C's makes it once, in 11 ms, with an i-k-j loop that
  `-O2` vectorizes. Kernel against loop, deox takes 1.5 times C's time
  at 512 by 512. The loop is C under both backends: a tensor of a
  named `f32` takes std/tensor's generic `matmul_any`, which the LLVM
  backend leaves to its C unit, compiled by clang, where the C
  backend's is compiled by gcc. So its 41 and 59 ms are gcc's and
  clang's code for the same C: 11 instructions an element for gcc's
  loop, 14 for clang's, which kept the overflow check of `p * n` and
  both bounds checks in it (a C-backend build with `CC=clang` gives
  the same loop). Since #1657 the loop goes over row slices, with no
  check in it: in instructions, gcc's build goes from 4.31G to 3.78G,
  and clang vectorizes it, 4.10G to 2.45G under LLVM; the times are
  in the entry of 2026-12-14, the whole suite after the bench causes.
- **Size**: a stripped deox binary is 102 to 156 KiB where C's is 14
  to 18. Rust's are 332 to 406 KiB, Zig's 560 to 617, V's 939 to 1253
  and Go's 1.5 MiB.
- **The LLVM backend against the C one**: slower in `binarytrees`
  (1.18 times), `hashmap` (1.23) and `matmul` (1.27; clang against gcc
  on the same C, as said under matmul), faster in
  `nbody` (0.78), `lists` (0.81), `wordcount` (0.92) and `dot` (0.93),
  within 6% elsewhere but for `tasks` (1.11).

Against the last full run (2026-11-28), by more than 15%: `tasks`, as
said. `strings` and `dispatch` under LLVM went from 326.6 to 246.2 ms
and from 195.1 (noise then; 123 in a later run) to 134.2. `lisp` went
from 218.4 to 169.8 ms and over arenas from 90.4 to 54.4. Go's `tasks`
read 96.3 then and 136.8 now, as it had read 134.1 the run before.

V 0.5.3 is not V 0.5.2: `strings`, which ran past 120 s, takes 1.1 s;
`nbody` went from 205.6 to 1106.3 ms, `hashmap` from 227.3 to 288.5,
`binarytrees` from 1093.1 to 784.0; `tasks` took 17.2 s, where it took
8.8 to 10.0; and its binaries are 939 KiB and more where they were 139
to 168. The V sources are the same.

`tasks` compares different models and `matmul` different work, as
said; neither has an output for the suite to compare, and both print
their own timings, shown below. `lisp` and `lists` have deox versions
only.

### Details

#### wordcount

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.05 | 14 | 60.5 | 257 |
| Rust (rustc -O) | 0.14 | 370 | 61.4 | 257 |
| Go (go build) | 1.54 | 1577 | 99.2 | 1001 |
| Zig (ReleaseFast) | 11.58 | 576 | 47.9 | 269 |
| V (-prod) | 0.18 | 1253 | 2526.3 | 2838 |
| deox (C backend) | 0.11 | 130 | 20.0 | 257 |
| deox (LLVM backend) | 0.36 | 122 | 18.4 | 258 |

outputs agree: `total: 35799047`

#### binarytrees

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.10 | 18 | 699.7 | 34 |
| Rust (rustc -O) | 0.08 | 333 | 1109.2 | 33 |
| Go (go build) | 0.09 | 1496 | 602.9 | 44 |
| Zig (ReleaseFast) | 11.59 | 563 | 909.4 | 17 |
| V (-prod) | 0.20 | 943 | 784.0 | 102 |
| deox (C backend) | 0.09 | 102 | 388.0 | 66 |
| deox (LLVM backend) | 0.10 | 102 | 456.6 | 66 |
| deox, arenas (C backend) | 0.08 | 106 | 160.2 | 20 |

outputs agree: `long lived tree of depth 18	 check: 524287`

#### nbody

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.06 | 14 | 197.6 | 17 |
| Rust (rustc -O) | 0.10 | 360 | 140.4 | 17 |
| Go (go build) | 0.08 | 1496 | 272.7 | 17 |
| Zig (ReleaseFast) | 11.50 | 580 | 126.5 | 17 |
| V (-prod) | 0.18 | 993 | 1106.3 | 17 |
| deox (C backend) | 0.10 | 110 | 197.6 | 17 |
| deox (LLVM backend) | 0.13 | 106 | 153.7 | 17 |
| deox, Simd (C backend) | 0.10 | 110 | 236.5 | 17 |
| deox, Simd (LLVM backend) | 0.11 | 110 | 195.5 | 17 |

outputs agree: `-0.169083134`

#### mandelbrot

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.03 | 14 | 163.5 | 17 |
| Rust (rustc -O) | 0.07 | 332 | 159.4 | 17 |
| Go (go build) | 0.09 | 1492 | 159.8 | 17 |
| Zig (ReleaseFast) | 11.47 | 560 | 159.0 | 17 |
| V (-prod) | 0.13 | 939 | 163.1 | 17 |
| deox (C backend) | 0.09 | 102 | 163.5 | 17 |
| deox (LLVM backend) | 0.08 | 102 | 172.5 | 17 |
| deox, Simd (C backend) | 0.08 | 102 | 320.4 | 17 |
| deox, Simd (LLVM backend) | 0.09 | 102 | 101.4 | 17 |

outputs agree: `2000x2000 iterations: 97631088`

#### sieve

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.03 | 14 | 114.0 | 49 |
| Rust (rustc -O) | 0.08 | 332 | 125.2 | 49 |
| Go (go build) | 0.08 | 1492 | 137.6 | 149 |
| Zig (ReleaseFast) | 11.80 | 573 | 121.4 | 48 |
| V (-prod) | 0.14 | 939 | 238.4 | 51 |
| deox (C backend) | 0.09 | 102 | 130.2 | 50 |
| deox (LLVM backend) | 0.10 | 102 | 134.8 | 50 |

outputs agree: `primes up to 50000000: 3001134`

#### hashmap

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.08 | 14 | 174.8 | 145 |
| Rust (rustc -O) | 0.13 | 351 | 316.5 | 104 |
| Go (go build) | 0.08 | 1496 | 343.5 | 114 |
| Zig (ReleaseFast) | 12.06 | 585 | 162.6 | 102 |
| V (-prod) | 0.15 | 939 | 288.5 | 135 |
| deox (C backend) | 0.09 | 106 | 220.6 | 116 |
| deox (LLVM backend) | 0.10 | 106 | 271.3 | 116 |

outputs agree: `strings: 250000 hits 31249875000`

#### strings

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.05 | 14 | 237.2 | 139 |
| Rust (rustc -O) | 0.17 | 348 | 83.9 | 77 |
| Go (go build) | 0.08 | 1514 | 224.7 | 94 |
| Zig (ReleaseFast) | 11.73 | 583 | 524.4 | 75 |
| V (-prod) | 0.16 | 939 | 1119.9 | 153 |
| deox (C backend) | 0.09 | 119 | 235.8 | 92 |
| deox (LLVM backend) | 0.10 | 115 | 246.2 | 92 |

outputs agree: `14888890 2000001 12888890 14888890 14888890 100`

#### dispatch

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.04 | 14 | 145.0 | 55 |
| Rust (rustc -O) | 0.16 | 364 | 68.2 | 64 |
| Go (go build) | 0.10 | 1512 | 156.9 | 76 |
| Zig (ReleaseFast) | 12.56 | 617 | 83.2 | 33 |
| V (-prod) | 0.16 | 939 | 169.6 | 59 |
| deox (C backend) | 0.10 | 106 | 141.2 | 73 |
| deox (LLVM backend) | 0.10 | 106 | 134.2 | 74 |

outputs agree: `34962334951.7 181 2147482401 431054001`

#### tasks

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.04 | 14 | 1722.5 | 808 |
| Rust (rustc -O) | 0.20 | 406 | 1367.6 | 17 |
| Go (go build) | 0.10 | 1496 | 136.8 | 276 |
| Zig (ReleaseFast) | 11.86 | 576 | 552.6 | 19 |
| V (-prod) | 0.15 | 1055 | 17164.3 | 2030 |
| deox (C backend), after #1049 | 0.13 | 110 | 417 | 418 |
| deox (LLVM backend), after #1049 | 0.13 | 110 | 464 | 418 |
| deox (C backend), in the window | 0.13 | 110 | 2299.3 | 418 |
| deox (LLVM backend), in the window | 0.13 | 110 | 702.8 | 418 |

C (cc -O2):

```
pingpong 200000 round trips: 700 ms
spawn storm 100000 tasks: 1480 ms (sum 100000)
```

Rust (rustc -O):

```
pingpong 200000 round trips: 760 ms
spawn storm 100000 tasks: 997 ms (sum 100000)
```

Go (go build):

```
pingpong 200000 round trips: 52 ms
spawn storm 100000 tasks: 88 ms (sum 100000)
```

Zig (ReleaseFast):

```
pingpong 200000 round trips: 535 ms
spawn storm 100000 tasks: 71 ms (sum 100000)
```

V (-prod):

```
pingpong 200000 round trips: 167 ms
spawn storm 100000 tasks: 17883 ms (sum 100000)
```

deox (C backend), after #1049, the run of 417 ms:

```
pingpong 200000 round trips: 30 ms
spawn storm 100000 tasks: 206 ms (sum 100000)
```

deox (LLVM backend), after #1049, the run of 464 ms:

```
pingpong 200000 round trips: 35 ms
spawn storm 100000 tasks: 218 ms (sum 100000)
```

deox in the window printed 42 and 285 ms (C backend) and 43 and 330 ms
(LLVM), and then took seconds to end.

#### matmul

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.06 | 14 | 12.2 | 17 |
| deox (C backend) | 0.15 | 156 | 62.6 | 17 |
| deox (LLVM backend) | 0.15 | 142 | 79.2 | 17 |

C (cc -O2):

```
matmul 512x512 f32: 11 ms
checksum 2266.95
```

deox (C backend):

```
matmul 512x512 f32: kernel 16 ms, step 2 loop 41 ms
checksum 2266.93 2266.95
```

deox (LLVM backend):

```
matmul 512x512 f32: kernel 17 ms, step 2 loop 59 ms
checksum 2266.93 2266.95
```

#### lisp

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| deox (C backend) | 0.09 | 145 | 169.8 | 78 |
| deox (LLVM backend) | 0.46 | 132 | 169.4 | 78 |
| deox, arenas (C backend) | 0.09 | 137 | 54.4 | 176 |

outputs agree: `5205208750`

#### dot

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.05 | 14 | 3084.4 | 17 |
| Rust (rustc -O) | 0.15 | 335 | 481.6 | 17 |
| Zig (ReleaseFast) | 11.26 | 564 | 65.9 | 17 |
| deox (C backend) | 0.09 | 106 | 1038.8 | 17 |
| deox (LLVM backend) | 0.11 | 106 | 964.5 | 17 |
| deox, Simd (C backend) | 0.08 | 110 | 1251.3 | 17 |
| deox, Simd (LLVM backend) | 0.10 | 110 | 710.8 | 17 |

outputs agree: `dot 4096 x 100000: f16 -30646056 bf16 -30646056 f32 -30646056`

#### lists

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| deox (C backend) | 0.08 | 111 | 299.7 | 268 |
| deox (LLVM backend) | 0.10 | 106 | 241.7 | 268 |

outputs agree: `grid: 49995000000`

## 2026-12-06, the DCT and DST: std/fft against SciPy

#741 step 5 (docs/fft.md, step 8). `bench/fft/run.py` gains the cosine
and sine transforms of steps 5 to 7, beside the FFT's cases of
2026-11-30, which it reran. NumPy has no DCT, so these cases are checked
against SciPy's `scipy.fft` (pocketfft's C++, within 1e-9 of the
largest output) and timed in a table of their own, against SciPy on one
worker and on all 32. A one-dimensional case uses a `DctPlan` or
`DstPlan` made before the clock starts; `dct2n` is
`fft.dct_axes(x, [0, 1], Kind.II)`, which makes its plans in the call
and splits its lines across tasks. The inputs are those of the FFT's
cases.

`python3 bench/fft/run.py --runs 5 --ms 300 --python VENV/bin/python`,
AMD Ryzen AI Max+ 395 (16 cores, 32 threads), Arch Linux, kernel 7.2.8,
gcc 16.2.1. NumPy 2.3.5 and SciPy 1.16.3 on Python 3.12.14. The load
average was 26 to 36 (other sessions building and testing), so a time
can be off by tens of percent; the FFT's rows are within that of
2026-11-30's.

| case | size | deox | deox, LLVM | SciPy | SciPy, all cores | deox / SciPy |
|---|---:|---:|---:|---:|---:|---:|
| dct2 | 4096 | 31.2 µs | 47.1 µs | 13.0 µs | 13.9 µs | 2.40× |
| dct2 | 1048576 | 12.33 ms | 16.43 ms | 4.99 ms | 5.09 ms | 2.47× |
| dct4 | 4096 | 16.5 µs | 15.6 µs | 14.5 µs | 14.9 µs | 1.14× |
| dct4 | 4095 | 151.9 µs | 138.7 µs | 18.5 µs | 19.8 µs | 8.21× |
| dst2 | 4096 | 31.1 µs | 48.1 µs | 14.3 µs | 15.0 µs | 2.18× |
| dct2n | 512x512 | 2.95 ms | 2.89 ms | 2.13 ms | 262.7 µs | 1.39× |

What the table shows:

- **The DCT-IV of an even length is level with SciPy** (1.14×): a
  complex transform of n/2 between two turns, with no separating pass.
- **The DCT-II and DST-II take 2.2 to 2.5 times SciPy's time.** Each
  is the real transform of #558, the slowest of the FFT's cases at 1.6
  and 2.3 times NumPy, plus Makhoul's reordering and turn, in scalar
  code. The DST adds two exact passes and costs the same. The FFT's open
  question on dedicated real radices would speed these up too.
- **The DCT-IV of an odd length is 8 times slower.** It transforms 2n
  complex values, and 8190 is 2·3²·5·7·13, whose 7 and 13 go through
  the generic butterfly. pocketfft's permuted real transform of n is
  the open question docs/fft.md lists for it.
- **Along the axes of a 512×512 tensor, the DCT-II takes 1.4 times
  SciPy's single worker**, its lines one at a time across tasks; SciPy
  on all 32 workers is 11 times faster.
- **The LLVM backend is a third slower on the DCT-II and DST-II** in
  one dimension, and level elsewhere.

## 2026-12-05, values copied implicitly

#608 step 9c, on top of 9b. A value taken where ownership is
taken is copied there, unless that is its variable's last use. The
suite's programs were written for moves, so copies appear only where
errors stood before: within 0.1% of 9b everywhere, and the 5% gate
against main before 9a holds.

| program | C | LLVM |
|---|---:|---:|
| sieve | +0.0% | +0.0% |
| hashmap | +0.6% | +2.6% |
| dispatch | +0.0% | +0.3% |
| lists | -64.5% | -65.0% |
| the others | within ±0.4% | within ±0.1% |

## 2026-12-05, recursive values: binarytrees as a value

#608 step 9f. A value type may hold itself (SPEC §11.7): each recursive
field is a pointer to a counted cell, allocated from the box cache,
copied on write and released from a list rather than by recursion.
bench/binarytrees/value is binarytrees written so, `struct Node { l:
Node?, r: Node? }`, beside bench/binarytrees/deox, the same tree out of
`ref Node` handles. Same output; millions of user-mode instructions at
depth 18:

| program | C | LLVM |
|---|---:|---:|
| binarytrees, `ref Node` | 8,563M | 10,067M |
| binarytrees, recursive value | 13,238M | 15,596M |

About 1.55x under both backends. A value pays for an `Option` built and
then put in its cell at each node, a function pointer through which a
cell is freed, and a copy of each `Node` read out of a cell, where a
`ref` hands out its pointer. The suite's programs hold no recursive
value, and the C each emits is the same byte for byte before and after.

## 2026-12-05, lists and maps: the count tested once before a loop

#608 step 9b, on top of 9a below.
- A loop that changes a list or a map, and does nothing else in it that
  could share the buffer, tests the count once, before the loop.
  "Nothing else" means: every use of the list's variable in the loop is
  an element access or a builtin method of List or Map.
- In the loop, element stores skip the test, and builtin methods call
  their twins that leave it out.

The same programs and the same measure as 9a: millions of user-mode
instructions, against main before 9a.

| program | C before | C after | | LLVM before | LLVM after | |
|---|---:|---:|---:|---:|---:|---:|
| binarytrees | 1,880M | 1,880M | +0.0% | 2,210M | 2,210M | +0.0% |
| nbody | 556M | 554M | -0.4% | 519M | 519M | +0.0% |
| mandelbrot | 453M | 452M | -0.3% | 399M | 399M | +0.1% |
| sieve | 650M | 650M | +0.0% | 658M | 658M | -0.0% |
| hashmap | 377M | 380M | +0.6% | 418M | 429M | +2.7% |
| strings | 4,993M | 4,996M | +0.1% | 5,026M | 5,026M | +0.0% |
| dispatch | 960M | 961M | +0.0% | 1,103M | 1,107M | +0.3% |
| lisp | 606M | 606M | +0.0% | 623M | 623M | -0.0% |
| dot | 28,661M | 27,849M | -2.8% | 22,816M | 22,818M | +0.0% |
| lists | 8,524M | 3,025M | -64.5% | 8,519M | 2,978M | -65.0% |

sieve is back where it was. hashmap's LLVM build still pays the test
on each insert: the LLVM backend calls the builtin through its
bridge, which keeps the test.

## 2026-12-05, lists and maps: counted buffers, copied on the first change

#608 step 9a. A List's buffer and a Map's table are counted, so a
`.copy()` raises a count where it used to copy every element. A
change through a list or map whose buffer is shared copies it first,
so every change now tests the count. The suite's deox programs,
under both backends, in millions of user-mode instructions (`perf
stat -e instructions:u`). The machine's load average was 60 to 90
from other work, which made wall times vary by 2x, so instruction
counts are what was compared. Every output is the same.

| program | C before | C after | | LLVM before | LLVM after | |
|---|---:|---:|---:|---:|---:|---:|
| binarytrees | 1,880M | 1,880M | -0.0% | 2,210M | 2,210M | -0.0% |
| nbody | 556M | 553M | -0.5% | 519M | 518M | -0.2% |
| mandelbrot | 453M | 451M | -0.5% | 399M | 399M | -0.1% |
| sieve | 650M | 1,226M | +88.4% | 658M | 1,204M | +83.0% |
| hashmap | 377M | 390M | +3.5% | 418M | 429M | +2.5% |
| strings | 4,993M | 4,996M | +0.1% | 5,026M | 5,026M | +0.0% |
| dispatch | 960M | 979M | +1.9% | 1,103M | 1,125M | +2.0% |
| lisp | 606M | 606M | +0.0% | 623M | 623M | -0.0% |
| dot | 28,661M | 27,850M | -2.8% | 22,816M | 22,819M | +0.0% |
| lists | 8,524M | 4,510M | -47.1% | 8,519M | 3,884M | -54.4% |

- `lists` (new, bench/lists) gains from copies that no longer copy
  their elements.
- `sieve` loses the most: its inner loop is one store into a list of
  bools, and each store now loads and tests the count. Neither
  compiler can lift that test out of the loop, because a store of a
  byte may alias the header. Step 9b tests once, before such a loop,
  for a list that takes no copy in it.
- `hashmap` and `dispatch` pay the test on each insert and on each
  store.

## 2026-12-05, crypto: ChaCha20-Poly1305's MAC in 64 KiB pieces, Poly1305 on sixteen lanes

#535, ChaCha20-Poly1305, on top of the shuffle change below. Sealing fed
Poly1305 a group of sixteen blocks at a time, 1 KiB, and each call of
its vector kernel takes the powers of r into lanes and sums the lanes at
the end, a fifth of sealing's time: it now feeds the MAC from what it
appended to its output, every 64 KiB, while that is in the cache.
Poly1305's AVX-512 kernel has a second form from 128 blocks on, poly16:
two sets of eight lanes, whose chains of products and carries hide each
other's latency, each multiplied by r^16; r^9 to r^16 are made in each
call from r^8, rather than kept in the Mac every message makes and
wipes, which cost a tenth at 1 KiB under the LLVM backend. A real stitch,
ChaCha20's rounds and Poly1305's products in one loop, does not fit the
registers on AVX-512, where ChaCha20 on sixteen blocks holds sixteen of
them and Poly1305 on two sets of lanes twenty more.

`bench/crypto/run.py --runs 5 --ms 300`, main (468b0326) and this, one
run each, AMD Ryzen AI Max+ 395, Linux 7.2, load average below 4; both
agreed on all 45 outputs. ChaCha20-Poly1305's rows, MB/s:

| size | OpenSSL | C before | C after | LLVM before | LLVM after |
|---|---:|---:|---:|---:|---:|
| 64 B | 211 | 171 | 171 | 186 | 184 |
| 1 KiB | 2,687 | 1,744 | 1,881 | 1,916 | 1,914 |
| 16 KiB | 5,749 | 3,831 | 5,179 | 4,056 | 4,626 |
| 1 MiB | 6,178 | 4,126 | 5,800 | 4,337 | 5,100 |

OpenSSL is 1.06 times ahead at 1 MiB under gcc, where it was 1.5. The
other rows of the two runs are within 3%, but for two of main's that
were high against every other run (BLAKE2s at 64 bytes, Ed25519's
verification). On 1 MiB alone, ChaCha20 takes 127 µs and Poly1305 in
the cache about 53 of sealing's 180.

## 2026-12-05, cgen: a Simd's shuffle through __builtin_shufflevector

The C backend wrote a shuffle as a vector built lane by lane, and left
the C compiler to see the permute in it; gcc did not, for some of the
patterns of ChaCha20's 16x16 transpose on AVX-512, which it built
through general registers and the stack (`vpinsrd`, `vpextrd`), a fifth
of the kernel's time. A shuffle to as many lanes as its operands is now
`__builtin_shufflevector` where the compiler has it, gcc 12's and every
clang's (`DX_SHUF` in deox_core.h): the transpose is 42 `vpermt2d`. A
shuffle to another number of lanes stays lane by lane, as do half-float
lanes and masks: gcc built a 512-bit vector from a 128-bit one through
the stack under the builtin, a 16-byte store into a 64-byte one that the
load after waited on, and AES-GCM's 512-bit seal, which widens its state
that way once a group, went from 18.2 to 12.3 GB/s until it was left out.

`bench/crypto/run.py --runs 5 --ms 300`, main (468b0326) and this,
AMD Ryzen AI Max+ 395, Linux 7.2, load average 3.8 to 1.2; both agreed on
all 45 outputs. ChaCha20-Poly1305's rows, MB/s:

| size | OpenSSL | C before | C after | LLVM before | LLVM after |
|---|---:|---:|---:|---:|---:|
| 1 KiB | 2,687 | 1,744 | 1,818 | 1,916 | 1,919 |
| 16 KiB | 5,749 | 3,831 | 4,115 | 4,056 | 4,041 |
| 1 MiB | 6,178 | 4,126 | 4,567 | 4,337 | 4,331 |

The LLVM backend writes shufflevector already. Every other row of the
two runs is within 4%; on 1 MiB alone, ChaCha20 went from 153 to 128
µs and Poly1305's vector kernel 147 to 137. With #663's AES-GCM kernels,
whose state stays in a 512-bit register, the change costs their seal
2.5% under gcc on 1 MiB (52.2 to 53.7 µs) and nothing under LLVM.

## 2026-12-05, crypto: AES-GCM's 512-bit kernels on 32 blocks a turn

#535, AES-GCM's schedule. The stitched kernels on 512-bit registers,
`seal512` and `open512`, now run eight vectors of four blocks a turn
where they ran four, with Karatsuba's three carry-less products a block
where the schoolbook takes four, and the GHASH state in a 512-bit
register; std/crypto/internal/aesgcm_hw's comment says why each. On the
kernels alone (hw_amd64_test.dx's benchmarks, best of five, one core,
1 MiB, the output buffer reused), sealing went from 61.7 to 50.8 µs and
opening from 61.8 to 52.9, CTR alone being 41 and GHASH alone 51.

Through `aesgcm.Cipher.seal` on 1 MiB, best of three runs of 3,000 seals
on one core, each seal allocating its output as the API does:

| build | main (µs) | this (µs) |
|---|---:|---:|
| C backend | 56.2 | 52.2 |
| LLVM backend | 64.5 | 48.0 |

`bench/crypto/run.py --runs 5 --ms 300`, before (main at a8cb81d6) and
after, one run each, AMD Ryzen AI Max+ 395, Linux 7.2, load average 2.7
to 1.2; both agreed on all 45 outputs. Its AES-GCM rows, GB/s:

| operation | OpenSSL | C before | C after | LLVM before | LLVM after |
|---|---:|---:|---:|---:|---:|
| AES-128-GCM seal 16 KiB | 26.9 | 16.8 | 17.4 | 15.7 | 17.5 |
| AES-128-GCM seal 1 MiB | 30.2 | 18.1 | 18.5 | 17.4 | 20.1 |
| AES-256-GCM seal 16 KiB | 23.6 | 14.6 | 15.9 | 14.3 | 16.0 |
| AES-256-GCM seal 1 MiB | 26.7 | 16.0 | 16.7 | 15.6 | 18.2 |

The C backend's gain is smaller in run.py's rows than through the API
alone, 2 to 9% against 7%, within what one run of each varies by; the
LLVM backend's is 13 to 16%. The other rows of the two runs are within
3% of each other.

What was measured on the way, for the next step. On this core VAESENC on
zmm issues two a cycle with a latency of five, and VPCLMULQDQ on zmm one
every two cycles with a latency of six; the two overlap. CTR alone on
eight vectors a turn runs at 28.7 GB/s, a little under OpenSSL's whole
GCM, and the stitched kernel takes about 125 cycles a turn of 32 blocks
where the instructions it issues need about 50: neither the products'
count (Karatsuba alone gained 8%), nor the chain from one turn's state to
the next (cut, the time did not move), nor memory (64 KiB runs at the
same rate) is what is left. Sixteen vectors a turn made the AES part 13%
faster and the whole slower, the ciphertext going through the stack.
What is left looks like the overlap of one turn's last rounds and
stores with the next one's first rounds, which OpenSSL's code arranges
by hand: a schedule to write, not a count to cut.

## 2026-12-04, crypto: X25519 in radix 2^64 on MULX and ADX

#584 step 2: X25519's ladder in radix 2^64 where the CPU has ADX and
BMI2, its field operations in inline assembly with ADX's two carry
chains, against the ladder in radix 2^51 of the section below, which
runs under `DEOX_CPU=-adx`. Both were timed on the same build,
`bench/crypto/run.py --runs 5 --ms 300`, AMD Ryzen AI Max+ 395, Linux
7.2, gcc 16.2, OpenSSL 3.6.5; the load average was 13.4 at the start,
6.4 between the runs and 3.6 at the end, from other work on the
machine. Every run agreed on all 45 outputs.

| operation | OpenSSL (µs) | C, radix 2^51 | C, radix 2^64 | LLVM, radix 2^51 | LLVM, radix 2^64 | C / OpenSSL |
|---|---:|---:|---:|---:|---:|---:|
| X25519 shared secret | 19.8 | 22.8 | 19.3 | 25.7 | 19.8 | 1.0× |

Ed25519 is unchanged (its points use the radix 2^51 field): signing at
17.8, 14.5 and 13.8 µs and verification at 50.2, 48.5 and 47.3
(OpenSSL, C, LLVM).

What it took, in the order it was measured:

- **The product alone in assembly** (MULX with ADCX and ADOX), the
  operands copied into locals for the block to take their addresses,
  and the sums in `u64.add_carry` chains: 28.6 µs under gcc, slower
  than radix 2^51. The copies were secret locals, wiped at the end of
  each call, and the inversion squared through them.
- **The operands where the ladder keeps them**, through raw pointers,
  the ladder's intermediates declared once outside its loop, the
  inversion in place, and a squaring of its own, ten MULX where a
  product has sixteen: LLVM 20.3 µs, gcc still 24.
- **The sum, the difference, the product by 121665 and the swap in
  assembly too.** gcc made the limbs' copies sixteen-byte vector loads
  from the blocks' eight-byte stores, which do not forward, and broke
  some carry chains into SETB and a subtraction: perf gave 2.65
  instructions a cycle against OpenSSL's 3.4, on fewer instructions.
  The reduction folded on the two chains, as OpenSSL's does, changed
  nothing measurable.
- **The step's products interleaved**, each square beside a product it
  does not wait for and the two late squarings together, as OpenSSL
  orders them: 96,800 cycles an operation against OpenSSL's 99,200,
  and the table above.

## 2026-12-04, crypto: ML-KEM's NTT on AVX2 under the LLVM backend

A follow-up to #535 step 6. Under the LLVM backend a `@cpu` function
is compiled by the C compiler, for its features, and the `@inline`
functions it called were compiled into the IR: ML-KEM's `ntt_avx2`
called `ntt_groups`, `inverse_ntt_groups` and `mul_acc_groups` across
the two units, compiled without AVX2, and decapsulation took 22.8 µs
where gcc's took 17.0. What a `@cpu` function reaches through `@inline`
calls now stays in the C unit (`inlinedByCpu`, internal/cgen/placement.go),
where it inlines into the kernel as under the C backend; a caller in IR
calls the C copy. Before (mldsa-ntt at e0284caa) and after were each a
run of `bench/crypto/run.py --runs 5 --ms 300`, one after the other,
AMD Ryzen AI Max+ 395, Linux 7.2; both agreed on all 45 outputs, and
the load average went from 15.4 to 6.0 over the first and to 2.5 over
the second:

| operation | OpenSSL (µs) | LLVM before | LLVM after | C before | C after |
|---|---:|---:|---:|---:|---:|
| ML-KEM-768 key generation | 27.7 | 21.3 | 16.9 | 19.8 | 19.3 |
| ML-KEM-768 encapsulation | 17.7 | 14.3 | 8.8 | 10.7 | 10.5 |
| ML-KEM-768 decapsulation | 27.3 | 22.8 | 15.0 | 17.0 | 16.6 |

The other rows of both runs are within 5% of each other, under both
backends.

## 2026-12-04, crypto: ML-DSA and ML-KEM: the NTTs on lanes

#535 step 6, its second part (docs/hwcrypto.md, step 15). Before
(mldsa-keccak4 at 687d2f10) and after were each a run of
`bench/crypto/run.py --runs 5 --ms 300`, one after the other, AMD Ryzen
AI Max+ 395, Linux 7.2; both agreed on all 45 outputs. The load average
was 5.4 at the start, 7.0 between the runs and 29.9 at the end, from
other work on the machine, so the second run's figures are if anything
high:

| operation | OpenSSL (µs) | C before | C after | LLVM before | LLVM after | C after / OpenSSL |
|---|---:|---:|---:|---:|---:|---:|
| ML-DSA-65 key generation | 115.0 | 117.4 | 84.7 | 109.8 | 84.7 | 0.7× |
| ML-DSA-65 sign | 565.9 | 660.9 | 450.7 | 663.1 | 452.9 | 0.8× |
| ML-DSA-65 verify | 106.4 | 86.6 | 60.1 | 80.2 | 61.9 | 0.6× |
| ML-KEM-768 key generation | 28.0 | 27.7 | 20.0 | 23.8 | 22.1 | 0.7× |
| ML-KEM-768 encapsulation | 17.9 | 20.4 | 10.8 | 18.2 | 14.5 | 0.6× |
| ML-KEM-768 decapsulation | 27.7 | 31.4 | 17.5 | 28.4 | 22.9 | 0.6× |

OpenSSL's column is the second run's; the first's was within 4% of it.
Every operation of both is now faster than OpenSSL's under gcc.

What each change is, and why:

- **The NTTs on lanes.** ML-KEM's NTT, inverse NTT and products on
  eight lanes of 32 bits, with Montgomery's reduction on 16 bits;
  ML-DSA's on four lanes of 64 bits, each product of two 32-bit halves
  one VPMULUDQ on AVX2 (cpu.mul32_256, now `@ct`) and one UMULL on
  arm64. Alone, on this core under gcc: ML-KEM's NTT 1,500 to 510 ns,
  its inverse 1,290 to 400, a product 456 to 168; ML-DSA's NTT 1,880 to
  560, its inverse 2,050 to 450.
- **No mark in each inlined helper.** The first version took 1,050 ns
  for ML-KEM's NTT, and the LLVM backend's was slower than the scalar
  code: every inlined helper that held a secret lowered the stack
  scrub's mark, a load and a store of one thread-local, a hundred times
  an NTT in one chain through memory. The helpers are `@nopanic` now,
  whose small stacks need no mark, which needed `Simd`'s wrapping,
  bitwise and splat builtins declared `@nopanic` and a lane shift the
  bounds pass proves counted as one that cannot trap. A tuple of
  secrets is a local that is wiped, in memory: the butterflies return
  no tuples.
- **`@inline` on a `@cpu` function.** gcc does not inline a helper of
  another target, and ML-DSA's AVX2 helpers, which must be `@cpu` for
  VPMULUDQ, were calls: 1,230 ns for the NTT. A `@cpu` function may now
  be `@inline`, called only from functions with its features; 560.
- **The products with the inverse NTT.** ML-DSA's `product` multiplies
  and runs the inverse NTT on the same vectors, and its
  `mul_acc_public`, 9% of signing after the NTTs, is on lanes too.

What is left: signing is SampleInBall (22%) and the four Keccaks (20%)
now. ML-KEM under the LLVM backend gains less than under gcc (22.9
against 17.5 µs to decapsulate), which a later look at its code for the
shuffles may find.

## 2026-11-30, crypto: ML-DSA and ML-KEM: four Keccaks and a cheaper SampleInBall

#535 step 6 (docs/hwcrypto.md, step 14). Before (curve25519-inline at
4a173c1b) and after were timed in the same run, best of 5 at 300 ms
each, AMD Ryzen AI Max+ 395, Linux 7.2, gcc 16.2, OpenSSL 3.6.5; the
load average was 11.9 at the start and 7.4 at the end, from other work
on the machine:

| operation | OpenSSL (µs) | C before | C after | LLVM before | LLVM after | C after / OpenSSL |
|---|---:|---:|---:|---:|---:|---:|
| ML-DSA-65 key generation | 114.4 | 165.3 | 117.3 | 129.1 | 109.0 | 1.0× |
| ML-DSA-65 sign | 556.5 | 1,488.1 | 654.0 | 1,140.3 | 673.4 | 1.2× |
| ML-DSA-65 verify | 106.1 | 128.5 | 85.6 | 97.5 | 80.2 | 0.8× |
| ML-KEM-768 key generation | 27.9 | 41.3 | 29.5 | 32.3 | 23.8 | 1.1× |
| ML-KEM-768 encapsulation | 17.9 | 25.2 | 20.6 | 22.8 | 18.1 | 1.2× |
| ML-KEM-768 decapsulation | 27.9 | 37.4 | 31.1 | 32.9 | 28.3 | 1.1× |

`bench/crypto/run.py --runs 5 --ms 300` then agreed on all 45 outputs
and gave the same figures within the noise of that load (ML-DSA-65
signing 554.6, 696.4 and 636.1 µs for OpenSSL, C and LLVM).

What each change is, and why:

- **SampleInBall by the places of the signs.** Signing's SampleInBall
  is constant time in c̃, which is secret until the signature is kept:
  for each of the 264 bytes of its two blocks it read c_j by masks over
  the 256 coefficients and wrote all 256 under masks, half of signing's
  time (27% in it and 22% in an uninlined `subtle.choose_secret` under
  gcc). It now keeps where the t-th sign stands: a byte that is taken
  moves the sign at j, if any, to i and puts the new one at j, 64 places
  under masks, and c is written from the places once. It is 11% of
  signing now. `challenges_agree` holds it to verification's
  SampleInBall over 600 challenges.
- **sha3's rounds a loop.** A loop of 24 literal turns is unrolled in
  full (DX_UNROLL_FULL), and gcc made of `keccak_portable` 6,716
  instructions with 1,939 stack accesses, where clang kept the loop in
  373. With a bound that is not a literal it is a loop under gcc too, of
  421: ML-DSA key generation 172 to 145 µs, signing 1,014 to 842.
- **Four Keccaks at once.** ML-KEM's matrix and noise and ML-DSA's
  matrix rows, bounded secrets and ExpandMask's vectors are SHAKE
  streams of one seed and an index; crypto/internal/keccak4 runs four,
  a lane each of `Simd[Secret[u64], 4]`, on AVX2. Four permutations
  take 320 ns, where four one-block SHAKE calls take 1.4 µs; ML-DSA
  signing remakes its rows of Â in each attempt, some 150 permutations,
  and went 842 to 695 µs, key generation 145 to 119.
- **CBD by words.** ML-KEM's centred binomial sampling summed its bits
  one at a time, 15% of encapsulation; it sums a word's bits in pairs
  or threes by masks, as the reference implementation does.

What is left: ML-DSA signing's inverse NTT (27% of it) and ML-KEM's
NTTs and products, on AVX2 and NEON, the rest of this step.

## 2026-11-30, crypto: Curve25519's field operations inlined

#535 step 5: X25519 and Ed25519 with curve25519's field operations
inlined into the ladder and the point operations. Before (sha512-avx2
at 8fd57bea) and after were timed in the same run, best of 5 at 300 ms
each, AMD Ryzen AI Max+ 395, Linux 7.2, gcc 16.2, OpenSSL 3.6.5; the
load average was 6.1 at the start and 5.7 at the end, from other work
on the machine:

| operation | OpenSSL (µs) | C before | C after | LLVM before | LLVM after | C after / OpenSSL |
|---|---:|---:|---:|---:|---:|---:|
| X25519 shared secret | 19.9 | 50.7 | 23.1 | 35.4 | 26.2 | 1.2× |
| Ed25519 sign | 17.9 | 20.1 | 14.5 | 14.6 | 13.8 | 0.8× |
| Ed25519 verify | 50.6 | 62.9 | 46.7 | 53.4 | 48.0 | 0.9× |

`bench/crypto/run.py --runs 5 --ms 300` then agreed on all 45 outputs
and gave X25519 at 19.8, 23.1 and 26.1 µs, Ed25519 signing at 17.8,
14.3 and 13.8 and verification at 50.1, 46.6 and 47.7 (OpenSSL, C,
LLVM), under a load average of 5.4 to 9.7; its other rows are within
noise of the sections below.

What each change is, and why:

- **`@inline` on the field operations.** gcc kept `fe_mul`, `fe_sq` and
  `fe_reduce` out of line, and each call checked the stack and gave its
  five limbs back through memory, as two 8-byte stores that a 16-byte
  load then read: a load that does not forward from them. `fe_reduce`
  alone, a dozen instructions, was 18% of the profile. gcc 50 to 35 µs.
- **The ladder's step without locals.** A local field element is wiped
  where its scope ends (docs/secrets.md), so it lives in memory, and
  the step's nine named intermediates were stored and reloaded through
  the same non-forwarding copies. They are now the parameters of four
  `@inline` functions, which are not wiped and stay in registers. gcc
  35 to 26 µs.
- **The loop `@nopanic`.** The point operations are `@realtime`, so the
  field operations they reach are `@nopanic` bodies, and the LLVM
  backend calls such a body out of line from a function that may panic,
  behind a check of its stack. `montgomery_ladder` is `@nopanic` too,
  with its index and shift masked and its subtraction wrapping, and
  calls the bodies directly; `subtle.barrier` and `subtle.mask_of`,
  empty assembly statements, are declared `@realtime` for it. LLVM 39
  to 25 µs, gcc 26 to 22.
- **`@inline` without optimisation.** The C backend wrote `@inline` as
  `always_inline`, which gcc honours at -O0 too, and there each inlined
  call's locals take their own slots: `fe_pow_250` took 64 KiB of
  stack, the ladder 48 KiB and `add` 24 KiB, past its computed
  `@nopanic` bound of 20 KiB, and the quic, http3 and https tests, built
  -fast, overflowed their tasks' stacks. `@inline` is now
  `always_inline` where the C compiler optimises and the hint alone at
  -O0 (`DX_INLINE`, SYNTAX.md); those frames are 1.2 KiB, 0.7 and 0.9.

Tried: an x86-64-v3 build, for `mulx`, changed nothing (22.2 and
23.0 µs). What is left, 1.2× for X25519: OpenSSL's x25519-x86_64 works
in radix 2^64 with MULX and ADX's two carry chains, which deox cannot
write without add-with-carry builtins.

## 2026-11-30, crypto: SHA-512 on AVX2 and BMI2

#535 step 4 (docs/hwcrypto.md, step 13): SHA-512 on amd64 CPUs without
SHA512 instructions, as OpenSSL's sha512-x86_64 does it, with a new
feature, `bmi2`. Before (aesgcm-regs at 3f136c86) and after were timed
in the same run, best of 5 at 300 ms each, AMD Ryzen AI Max+ 395, Linux
7.2, gcc 16.2, OpenSSL 3.6.5; the load average was 2.0 at the start
and 1.6 at the end:

| size | OpenSSL (MB/s) | C before | C after | LLVM before | LLVM after | OpenSSL / C after |
|---:|---:|---:|---:|---:|---:|---:|
| 64 B | 398.5 | 189.5 | 293.7 | 172.2 | 302.8 | 1.4× |
| 1 KiB | 1,183.0 | 505.2 | 978.3 | 738.1 | 959.3 | 1.2× |
| 16 KiB | 1,429.5 | 631.1 | 1,202.2 | 978.4 | 1,165.8 | 1.2× |
| 1 MiB | 1,444.7 | 632.6 | 1,213.0 | 997.8 | 1,180.5 | 1.2× |

`bench/crypto/run.py --runs 5 --ms 300` then agreed on every output and
gave the same figures within 2%; its other rows are within noise of the
section below.

What the kernel is, and why each part:

- **The schedule in vectors, the rounds in general registers.**
  `compress_avx2` computes the message schedule two words at a time in
  `Simd[u64, 2]`, adds each pair's round constants and stores them to a
  stack array, and the rounds read W + K from there. Only the eight
  working variables and a few temporaries are live in the rounds, where
  the portable `compress` also holds the sixteen words of the schedule
  and gcc spills 355 times; the kernel's rounds have no spill. With
  `@cpu("bmi2")` the C compilers rotate with `rorx`, which takes no
  copy and leaves the flags alone.
- **Interleaved.** A first version made the whole schedule and then ran
  the rounds: it was slower than the portable code, 540 MB/s at 16 KiB,
  since the schedule is one serial chain and nothing overlapped it. Each
  turn of sixteen rounds now makes the next turn's sixteen words, a pair
  between each two rounds, and with sixteen rounds written out the ring
  of eight pairs is eight locals. A test for the last turn, which has no
  next one, was answered by gcc moving the schedule out of the rounds
  again; the last turn now makes eight pairs that no round reads, from
  constants padded with zeros. 750 to 1,180 MB/s.
- **The constants by reference.** Passed as an argument, the 768 bytes
  of round constants were copied for each block under the LLVM backend
  (clang's `rep movsq`, two thirds of `blocks_avx2`); the kernel reads
  the global. LLVM 820 to 1,090.
- **Per message.** `sum` appends the digest in one push and `words`
  reads a buffered block with `binary.get_u64_be`, 7% at 64 B.

Tried and dropped: OpenSSL's Maj, `((a ^ b) & (b ^ c)) ^ b` with `b ^ c`
carried from the round before, one operation fewer, made gcc 14%
slower and LLVM 5% faster.

Under `DEOX_CPU=-bmi2` or `-avx2` the portable code runs, at 0.91 GB/s
at 16 KiB in this run's build against the before build's 0.63, with
the same machine code for `compress` (355 stack accesses in both); a
second run gave 0.77. That spread is not explained.

What is left, 1.2×: OpenSSL interleaves two blocks' schedules in one
ymm register and keeps its own register allocation; at 64 B the work
per message (padding byte by byte, the copy of the Hasher) is SHA-256's
too.

## 2026-11-30, the FFT: std/fft against NumPy's and SciPy's pocketfft

#558 step 3 (docs/fft.md). `bench/fft/run.py` builds
`bench/fft/deox/fft.dx` with `-O` under both backends. It runs
`bench/fft/py/fft.py` under NumPy's `numpy.fft` and under SciPy's
`scipy.fft`, with one worker and with all 32. Both are pocketfft's C++.
It checks first that every program's bins agree with NumPy's within
1e-9 of the largest. Each time is the best of five processes, each
timing one transform of its case for 300 ms.

- A one-dimensional case in deox uses a `Plan` made before the clock
  starts, since NumPy and SciPy keep their plans in a cache. The time
  includes copying the input into the buffer transformed in place.
- The n-dimensional functions make their plans in each call. They
  split a transform of 2^18 element-passes or more across up to 16
  tasks. NumPy uses one thread.
- The inputs are residues in [-0.5, 0.5).

`python3 bench/fft/run.py --runs 5 --ms 300 --python VENV/bin/python`,
AMD Ryzen AI Max+ 395 (16 cores, 32 threads), Arch Linux, kernel 7.2.4,
gcc 16.2.1. NumPy 2.3.5 and SciPy 1.16.3 on Python 3.12.14. The load
average was 14 to 19 (other sessions building), so a time can be off
by tens of percent.

| case | size | deox | deox, LLVM | NumPy | SciPy | SciPy, all cores | deox / NumPy |
|---|---:|---:|---:|---:|---:|---:|---:|
| complex | 1024 | 8.4 µs | 10.4 µs | 6.6 µs | 5.0 µs | 6.3 µs | 1.27× |
| complex | 4096 | 48.4 µs | 57.1 µs | 21.7 µs | 16.4 µs | 18.2 µs | 2.23× |
| complex | 65536 | 963.8 µs | 1.09 ms | 597.7 µs | 451.4 µs | 452.7 µs | 1.61× |
| complex | 1048576 | 18.65 ms | 20.36 ms | 11.54 ms | 9.50 ms | 8.93 ms | 1.62× |
| complex | 1000 | 8.6 µs | 11.3 µs | 6.7 µs | 4.9 µs | 6.1 µs | 1.28× |
| complex | 6000 | 53.2 µs | 64.3 µs | 34.0 µs | 26.4 µs | 27.7 µs | 1.57× |
| complex | 1009 | 40.8 µs | 67.0 µs | 31.2 µs | 20.9 µs | 22.2 µs | 1.31× |
| complex | 65537 | 2.94 ms | 3.47 ms | 2.66 ms | 1.90 ms | 1.90 ms | 1.11× |
| real | 4096 | 22.5 µs | 21.1 µs | 13.2 µs | 11.0 µs | 12.2 µs | 1.70× |
| real | 1048576 | 10.35 ms | 9.38 ms | 4.81 ms | 4.53 ms | 4.44 ms | 2.15× |
| complex2 | 512x512 | 3.93 ms | 3.08 ms | 2.29 ms | 2.28 ms | 291.0 µs | 1.71× |
| real2 | 1024x1024 | 5.21 ms | 4.90 ms | 2.64 ms | 2.38 ms | 348.2 µs | 1.97× |
| complex3 | 64x64x64 | 3.50 ms | 3.56 ms | 9.19 ms | 4.07 ms | 590.4 µs | 0.38× |

The vector passes against the scalar ones, from `deox test -bench
std/fft`, in ns per transform:

| case | `Simd` | scalar | speedup |
|---|---:|---:|---:|
| one line of 4096 | 32,364 | 49,949 | 1.54× |
| one line of 6000 | 48,640 | 89,494 | 1.84× |
| 16 lines of 512, a group | 62,038 | 108,499 | 1.75× |

What the tables show:

- **In one dimension, std/fft takes 1.1 to 2.2 times NumPy's time,**
  and 1.5 to 3 times SciPy's. Bluestein's lengths (1009 and 65537) are
  the closest to NumPy. The real transforms are the furthest, at 1.7
  and 2.2 times: a real transform of even n is a complex one of n/2
  plus a pass of scalar code, where pocketfft has real butterflies of
  its own. The sketch's open question on dedicated real radices
  stays open.
- **The first passes of a single line are scalar.** A Stockham pass
  is vectorized across its s sequences, and s is 1, then 4, for the
  first passes of one line. The 4096 case gains 1.5× from `Simd`. A
  group of 16 lines, where every pass is vectorized, gains 1.75×.
- **In several dimensions, the split across tasks puts deox at 0.4 to
  2 times NumPy's single thread.** It is 6 to 15 times slower than
  SciPy on all 32 cores. Gathering lines into groups and scattering
  them back is serial, and takes about a quarter of the 512×512
  transform (perf). Before the groups took each line's base once
  rather than a division per element, that case took 14.5 ms under
  the C backend.
- **The LLVM backend is slower on the complex lines** (1.1 to 1.6×,
  worst for Bluestein's 1009). It is level or faster on the real
  transforms and in several dimensions.

## 2026-11-30, crypto: AES-GCM in registers

#535 step 3 (docs/hwcrypto.md, step 12): AES-GCM's stitched kernels
reduce GHASH in vector registers and keep their blocks in locals; `open`
is one pass; a four-block kernel on AES-NI and PCLMULQDQ does the rest
of a message, its lengths block and its tag; `seal` and `open` make
one allocation, of the result's size. Two runtime fixes ride along:
a strbuf reserved for its whole result is given exactly that, and
`into_string` keeps up to 63 bytes of slack rather than calling
realloc. SHA-256's SHA-NI kernel also loads its words in place.

AMD Ryzen AI Max+ 395, Linux 7.2, gcc 16.2, OpenSSL 3.6.5. Before
(chacha-simd at b13e887a, with main) and after were timed in the
same run, best of 5 at 300 ms each; the load average was 4.5 at the
start and 5.9 at the end:

| algorithm | size | OpenSSL (MB/s) | C before | C after | LLVM before | LLVM after | OpenSSL / C after |
|---|---:|---:|---:|---:|---:|---:|---:|
| AES-128-GCM seal | 64 B | 869.4 | 154.4 | 571.6 | 125.0 | 415.7 | 1.5× |
| AES-128-GCM seal | 1 KiB | 8,288.8 | 1,691.7 | 5,967.6 | 1,792.6 | 4,714.4 | 1.4× |
| AES-128-GCM seal | 16 KiB | 26,459.0 | 8,805.2 | 16,738.5 | 9,625.1 | 14,912.0 | 1.6× |
| AES-128-GCM seal | 1 MiB | 30,166.8 | 5,536.4 | 18,437.1 | 9,298.8 | 16,697.4 | 1.6× |
| AES-256-GCM seal | 64 B | 842.0 | 149.8 | 535.7 | 122.7 | 407.5 | 1.6× |
| AES-256-GCM seal | 1 KiB | 7,764.4 | 1,616.2 | 5,825.0 | 1,765.6 | 4,583.6 | 1.3× |
| AES-256-GCM seal | 16 KiB | 23,633.9 | 8,262.2 | 14,864.7 | 9,555.8 | 13,480.0 | 1.6× |
| AES-256-GCM seal | 1 MiB | 26,575.3 | 5,280.4 | 16,344.5 | 5,681.6 | 14,730.8 | 1.6× |
| AES-128-GCM-SIV seal | 64 B | 130.5 | 58.3 | 79.9 | 78.0 | 122.2 | 1.6× |
| AES-128-GCM-SIV seal | 1 KiB | 535.5 | 819.0 | 1,071.6 | 1,066.2 | 1,451.7 | 0.5× |
| AES-128-GCM-SIV seal | 16 KiB | 669.0 | 6,676.4 | 8,017.6 | 7,819.7 | 9,315.7 | 0.1× |
| AES-128-GCM-SIV seal | 1 MiB | 679.5 | 10,607.1 | 13,171.9 | 5,075.0 | 13,959.2 | 0.1× |
| AES-256-GCM-SIV seal | 64 B | 115.3 | 49.9 | 66.6 | 64.7 | 103.2 | 1.7× |
| AES-256-GCM-SIV seal | 1 KiB | 478.9 | 713.8 | 911.8 | 897.5 | 1,280.9 | 0.5× |
| AES-256-GCM-SIV seal | 16 KiB | 594.8 | 6,060.4 | 7,093.1 | 6,902.9 | 8,493.3 | 0.1× |
| AES-256-GCM-SIV seal | 1 MiB | 602.0 | 10,251.0 | 12,198.2 | 4,894.4 | 13,066.9 | 0.0× |
| SHA-256 | 64 B | 576.2 | 319.1 | 405.1 | 294.3 | 395.7 | 1.4× |
| SHA-256 | 1 KiB | 2,080.1 | 1,581.2 | 1,808.0 | 1,109.9 | 1,780.3 | 1.2× |
| SHA-256 | 16 KiB | 2,478.2 | 2,116.2 | 2,297.4 | 1,365.8 | 2,308.2 | 1.1× |
| SHA-256 | 1 MiB | 2,503.2 | 2,160.3 | 2,322.4 | 1,371.1 | 2,317.7 | 1.1× |

`bench/crypto/run.py --runs 5 --ms 300` then gave the same figures
within a few per cent (load 6 to 10), every output agreeing with
OpenSSL's, and ChaCha20-Poly1305 at 1 MiB 4.1 GB/s under gcc and 4.3
under LLVM, from step 2's 2.9 and 3.1, and 172 MB/s at 64 B, from 136:
the runtime's two fixes. Its other rows are within noise of the
sections below.

Why each gain, from `perf record -e cycles:u` and `perf stat`:

- **The 1 MiB fall, under both backends, and GCM-SIV's under LLVM.**
  A strbuf's reserve rounded up to a power of two, so the result of a
  1 MiB seal, 1 MiB and 16 bytes, took a 2 MiB block. glibc serves a
  block above its mmap threshold with a fresh mapping, and the
  threshold, which rises to the size of the last mapped block freed,
  stayed below 2 MiB: every seal mapped its result anew and faulted in
  each of its 256 pages, 1.3 million faults a second. With
  `GLIBC_TUNABLES` pinning both thresholds the same binary ran at 12
  GB/s. The reserve now gives what is asked when that is more than
  double, and the faults are gone (about 1,000 a second, the input's).
  GCM-SIV held two 1 MiB blocks, its ciphertext and `+ t`, and the
  order the two backends free them decided whether glibc mapped afresh:
  it faulted under LLVM only. It now writes ciphertext and tag into
  one result. The LLVM before figure for AES-128-GCM at 1 MiB, 9.3
  GB/s, is that effect too: it fell to 5.4 to 5.8 in other runs of
  the same binary.
- **The stitched kernel, 16 KiB.** Half of `seal512`'s time was one
  stall: the 512-bit GHASH products were stored to the stack and read
  back eight bytes at a time for the scalar reduction, a load that a
  64-byte store does not forward. The lanes now fold by shuffles and
  reduce on `Simd[u64, 2]`, written in each kernel, since a `@cpu`
  function cannot be `@inline` and gcc does not inline a helper of
  another target: 8.8 to 10.1 GB/s. Keeping the blocks and ciphertext
  in locals, the rounds that carry a product written out, and one
  byte shuffle per word swap: 11.9. The rest is the next item.
- **Per message, 64 B to 1 KiB.** A 64-byte seal made seven
  allocations, among them the counter block and the tag as strings,
  `zero_block + plaintext`, aes.ctr's result and `ciphertext + tag`,
  and realloc, malloc and `convert` were half its profile. `gcm128`
  now encrypts the tag's mask with the first turn, folds the lengths
  and appends the tag to the one result. `aes` now compiles with SSSE3
  and SSE4.1: without them gcc wrote `gcm128`'s byte shuffles a byte at
  a time, 1,306 instructions where 546 do. 150 to 570 MB/s.
- **SHA-256 under LLVM, 1.37 to 2.32 GB/s.** `load4`, sixteen byte
  loads, is not `@cpu`, so the LLVM backend compiled it into the other
  unit, behind a wrapper of its own: two fifths of the profile, four
  calls a block. `blocks_ni` now loads each four words with one load
  and a byte shuffle. At 64 B under both backends, skipping
  `into_string`'s shrinking realloc of the digest's 64-byte block is
  319 to 405.

What is left, 1.3 to 1.6×:
- The stitched kernel still appends through a 1 KiB stack buffer;
  dropping the appends altogether (wrong output, an upper bound) was
  within the noise of a loaded machine, a few per cent at most.
  Writing into the result in place would need a new, unsafe strbuf API.
- OpenSSL's kernel unrolls all the rounds and keeps the counter in a
  byte-swapped form that needs no shuffle a group; ours loops over the
  rounds past the first four and swaps the counter blocks each group.
- Under LLVM the kernels are 10 to 20% behind gcc's, not looked into.
- `aesgcm.new` is 1.9 µs, 1.1 of it `aes.new`'s bitsliced schedule,
  which a cipher on the instructions does not use: a one-shot
  `aesgcm.seal(key, ...)` pays it each message.

## 2026-11-30, crypto: ChaCha20-Poly1305 on SIMD

#535 step 2 (docs/hwcrypto.md, step 11). The changes, by part:

- **ChaCha20.** It now runs sixteen blocks at once in 512-bit
  registers (`avx512`) and eight in 256-bit ones (the new `avx2`
  feature), in std/crypto/internal/chacha.
- **Poly1305.** The scalar code moved from 44-bit limbs to 64-bit words
  with 128-bit products. Kernels now take four blocks at once on AVX2
  and eight on AVX-512, in 26-bit limbs, through the new
  `cpu.mul32_256` and `cpu.mul32_512` (VPMULUDQ).
- **Seal.** It is one pass over the message, a group of up to sixteen
  blocks at a time through a 1 KiB buffer: the keystream is never a
  string of its own, the ciphertext is not read twice, and it is not
  copied to append the tag.

The tests:
- Seal and open still agree with OpenSSL's bytes and with RFC 8439's
  and Wycheproof's vectors.
- Every kernel is held to the scalar code by paths tests and fuzz
  targets, under `DEOX_CPU=-avx512`, `-avx512,-avx2` and `none` too.

Measured on the same machine before and after, each the best of five
runs of 300 ms: the binaries built from #538's head and this branch's,
run in turn. AMD Ryzen AI Max+ 395, Linux 7.2, gcc 16.2, OpenSSL 3.6.5,
load average 1.3 at the start and the end.

| ChaCha20-Poly1305 seal | OpenSSL (MB/s) | C before | C after | LLVM before | LLVM after | OpenSSL / C after |
|---|---:|---:|---:|---:|---:|---:|
| 64 B | 210.7 | 85.9 | 135.9 | 89.0 | 149.0 | 1.6× |
| 1 KiB | 2,685.3 | 466.7 | 1,580.7 | 589.8 | 1,724.3 | 1.7× |
| 16 KiB | 5,734.9 | 653.6 | 3,818.6 | 885.4 | 4,014.5 | 1.5× |
| 1 MiB | 6,170.0 | 667.9 | 2,913.5 | 821.3 | 3,079.8 | 2.1× |

From 9.3× behind at 1 MiB and 8.8× at 16 KiB, it is now 1.5 to
2.1×. Under `DEOX_CPU=-avx512`, the AVX2 kernels seal 16 KiB at
1.9 GB/s (1 KiB at 1.1). Under `-avx512,-avx2`, `blocks4` and the
scalar Poly1305 alone, it is 1.0 GB/s (0.7 at 1 KiB). The scalar
Poly1305 on 64-bit words and the one-pass seal are what make that 1.5
times the old code.

What is left, from `perf` and `openssl speed`:
- **Poly1305.** OpenSSL's ChaCha20 alone is 8.7 GB/s at 16 KiB, and
  with Poly1305 6.2, which puts its Poly1305 near 22 GB/s, on AVX-512
  IFMA (VPMADD52LUQ). Ours is about 9 GB/s on VPMULUDQ, and it is
  the larger share of the gap. IFMA would be one more feature and two
  intrinsics.
- **ChaCha20.** `blocks16` is a clean loop of register operations at
  about 6.7 GB/s. On this core a 512-bit operation is issued as two
  halves, so it is no faster than eight blocks twice.
- **1 MiB.** The fall from 16 KiB is the result string: a strbuf's
  reserve rounds to a power of two, so 1 MiB and 16 bytes takes 2 MiB,
  first touched page by page (some 980,000 page faults a run), and
  `into_string` gives the excess back. OpenSSL writes into the
  caller's buffer. That is the runtime's, and it is AES-GCM's 1 MiB
  question too (step 3).
- **64 B and 1 KiB.** The work per message remains: Poly1305's key from
  a scalar block, its string, and the tag's.

`deox test -ct` passes the new long `@ct_test`s (|t| at most 2).
Poly1305's `a_long_sum_takes_the_same_time` first gave |t| = 5.0
through the vector kernel, every run, against 0.2 under
`DEOX_CPU=-avx2`; read here as power and frequency, it was not.
TestCtValgrind in CI found branches on the limbs: they leave `Secret`
at a `declassify`, and a checked `+=`, `5 * r` and an integer
`reduce_sum` each test for overflow with a branch. Those are wrapping
now, and the test gives 0.1.

## 2026-11-30, crypto: everything OpenSSL also has

#535 step 1: `bench/crypto/run.py` now also seals ChaCha20-Poly1305,
hashes SHA-512, BLAKE2b-512 and BLAKE2s-256 over the same four sizes,
and times X25519, Ed25519 signing and verification, ML-KEM-768 and
ML-DSA-65 one operation at a time. Before it times anything, it checks
every build's output against OpenSSL's:
- the digests and sealed messages;
- the X25519 shared secret and the Ed25519 signature;
- both verifications' answers;
- the ML-KEM-768 and ML-DSA-65 public keys made from fixed seeds;
- ML-KEM-768's decapsulation of fixed bytes, which gives the implicit
  rejection secret after the same work as any other ciphertext;
- ML-DSA-65's deterministic signature.

Only encapsulation draws its own randomness, so for it the check
compares lengths only; std/crypto/mlkem's vectors hold its bytes. The
timed key generations and ML-DSA signing use fresh randomness, as
OpenSSL's do, so a signature's figure averages over its rejected
attempts.

`bench/crypto/run.py --runs 5 --ms 300` ran on the AMD Ryzen AI Max+
395 (32 threads), Linux 7.2, gcc 16.2, OpenSSL 3.6.5. The load average
was 1.9 at the start and 1.5 at the end; the earlier rows sit within a
few percent of the sections below.

| algorithm | size | OpenSSL (MB/s) | C backend (MB/s) | LLVM backend (MB/s) | OpenSSL / C |
|---|---:|---:|---:|---:|---:|
| SHA-256 | 64 B | 569.0 | 325.2 | 306.4 | 1.7× |
| SHA-256 | 1 KiB | 2,072.5 | 1,598.6 | 1,140.8 | 1.3× |
| SHA-256 | 16 KiB | 2,473.9 | 2,128.1 | 1,373.0 | 1.2× |
| SHA-256 | 1 MiB | 2,506.6 | 2,169.7 | 1,391.1 | 1.2× |
| AES-128-GCM seal | 64 B | 888.1 | 147.5 | 117.3 | 6.0× |
| AES-128-GCM seal | 1 KiB | 8,258.5 | 1,630.7 | 1,800.0 | 5.1× |
| AES-128-GCM seal | 16 KiB | 26,459.9 | 8,350.8 | 9,698.5 | 3.2× |
| AES-128-GCM seal | 1 MiB | 30,180.5 | 5,264.6 | 5,708.4 | 5.7× |
| AES-256-GCM seal | 64 B | 854.9 | 144.0 | 114.0 | 5.9× |
| AES-256-GCM seal | 1 KiB | 7,727.6 | 1,576.5 | 1,742.5 | 4.9× |
| AES-256-GCM seal | 16 KiB | 23,437.6 | 7,854.8 | 9,428.8 | 3.0× |
| AES-256-GCM seal | 1 MiB | 26,155.5 | 5,100.9 | 5,657.1 | 5.1× |
| AES-128-GCM-SIV seal | 64 B | 129.9 | 58.5 | 69.5 | 2.2× |
| AES-128-GCM-SIV seal | 1 KiB | 537.3 | 814.3 | 972.1 | 0.7× |
| AES-128-GCM-SIV seal | 16 KiB | 670.3 | 6,722.7 | 7,428.6 | 0.1× |
| AES-128-GCM-SIV seal | 1 MiB | 681.1 | 11,118.1 | 5,054.0 | 0.1× |
| AES-256-GCM-SIV seal | 64 B | 115.8 | 49.7 | 63.0 | 2.3× |
| AES-256-GCM-SIV seal | 1 KiB | 476.9 | 699.6 | 869.2 | 0.7× |
| AES-256-GCM-SIV seal | 16 KiB | 592.4 | 5,990.9 | 6,846.0 | 0.1× |
| AES-256-GCM-SIV seal | 1 MiB | 601.1 | 10,424.7 | 4,941.7 | 0.1× |
| ChaCha20-Poly1305 seal | 64 B | 209.5 | 82.3 | 88.1 | 2.5× |
| ChaCha20-Poly1305 seal | 1 KiB | 2,675.5 | 458.4 | 580.3 | 5.8× |
| ChaCha20-Poly1305 seal | 16 KiB | 5,726.9 | 652.0 | 888.6 | 8.8× |
| ChaCha20-Poly1305 seal | 1 MiB | 6,163.6 | 664.6 | 822.4 | 9.3× |
| SHA-512 | 64 B | 392.7 | 190.7 | 169.7 | 2.1× |
| SHA-512 | 1 KiB | 1,177.1 | 466.6 | 749.0 | 2.5× |
| SHA-512 | 16 KiB | 1,424.0 | 552.2 | 981.8 | 2.6× |
| SHA-512 | 1 MiB | 1,442.0 | 592.7 | 990.9 | 2.4× |
| BLAKE2b-512 | 64 B | 380.7 | 310.2 | 261.3 | 1.2× |
| BLAKE2b-512 | 1 KiB | 1,476.7 | 1,254.3 | 1,346.2 | 1.2× |
| BLAKE2b-512 | 16 KiB | 1,709.8 | 1,508.0 | 1,712.3 | 1.1× |
| BLAKE2b-512 | 1 MiB | 1,729.5 | 1,527.3 | 1,739.2 | 1.1× |
| BLAKE2s-256 | 64 B | 450.8 | 307.7 | 307.3 | 1.5× |
| BLAKE2s-256 | 1 KiB | 929.1 | 862.4 | 887.1 | 1.1× |
| BLAKE2s-256 | 16 KiB | 1,018.9 | 974.3 | 1,008.4 | 1.0× |
| BLAKE2s-256 | 1 MiB | 1,033.5 | 980.9 | 1,013.9 | 1.1× |

| operation | OpenSSL (µs) | C backend (µs) | LLVM backend (µs) | C / OpenSSL |
|---|---:|---:|---:|---:|
| X25519 shared secret | 19.5 | 49.7 | 33.8 | 2.5× |
| Ed25519 sign | 17.6 | 18.2 | 14.5 | 1.0× |
| Ed25519 verify | 49.6 | 61.7 | 53.8 | 1.2× |
| ML-KEM-768 key generation | 27.8 | 39.9 | 31.9 | 1.4× |
| ML-KEM-768 encapsulation | 17.8 | 21.8 | 21.2 | 1.2× |
| ML-KEM-768 decapsulation | 27.4 | 33.1 | 32.0 | 1.2× |
| ML-DSA-65 key generation | 113.7 | 166.0 | 118.8 | 1.5× |
| ML-DSA-65 sign | 530.2 | 1,242.2 | 998.0 | 2.3× |
| ML-DSA-65 verify | 105.3 | 127.0 | 90.6 | 1.2× |

Why each row is behind, from `perf record -e cycles:u` on `crypto
bench 1500 NAME`, which the harness now takes to time one case.
OpenSSL's libcrypto is stripped of its local symbols, so its side is
told from the code it is known to pick on this CPU, not from its
profile. Rows within 1.2× are left out. Largest gap first:

- **ChaCha20-Poly1305, 9.3× at 1 MiB, 5.8× at 1 KiB.** In the C
  backend's profile:
  - Poly1305's `update`, on three scalar limbs of 44 bits, is 34%.
  - ChaCha20's `blocks4`, four blocks across `Simd[u32, 4]`, is 22 to
    25%.
  - libc's copies and `realloc` are 15 to 20%. The keystream is
    XORed into a new string, the tag is computed over it in a second
    pass, and `ciphertext + t` copies the whole message once more.

  OpenSSL runs ChaCha20 over 512-bit registers, and Poly1305 on
  AVX-512 IFMA or AVX2 over several blocks at once. Step 3's work is
  all of that, plus the copies.
- **AES-GCM, 3.0 to 6.0×.** As in the sections below:
  - `seal512` is 36% of the C backend's profile.
  - libc's copies and `realloc` are some 30%, the stack buffer and
    the result string.
  - The fixed work per message dominates at 64 B.

  This is step 2.
- **SHA-512, 2.4 to 2.6× under gcc, 1.4 to 1.5× under LLVM.**
  `compress` is 81% under both backends: scalar, fully unrolled,
  with the schedule in general registers.
  - gcc's version spills more (357 stack accesses against LLVM's 293)
    and runs at 4.2 instructions a cycle against LLVM's 5.8. That is
    the gap between the two backends.
  - This CPU has no SHA512 instructions; those are Intel's, #456
    step 3. OpenSSL's lead is its AVX2 message schedule and BMI2's
    `rorx`.

  No step of #535 covers this yet.
- **X25519, 2.5× under gcc, 1.7× under LLVM.**
  - Under gcc, `fe_mul_np`, `fe_sq` and `fe_reduce_np` are separate
    calls from the ladder, 92% of the time between them. LLVM inlines
    them into `x25519`.
  - The limbs are already radix 2^51 with 128-bit products. What
    OpenSSL has on top is its MULX/ADX code on radix 2^64.

  Step 4's 64-bit limbs close the rest. Getting gcc to inline the
  field operations, or merging `fe_reduce` into `fe_mul`, should come
  first and is cheap.
- **ML-DSA-65 signing, 2.3× (1.9× under LLVM).**
  - The masked SampleInBall is 38 to 42%: the constant-time challenge
    of the 2026-11-29 section, reading every place twice for each
    attempt.
  - Keccak, portable and one state at a time, is 17 to 24%.
  - The inverse NTT is 15%; the forward NTT, 3.5%.

  Step 5 lists the NTT first, but the sampler and a Keccak over four
  states at once (AVX2) are worth more here.
- **ML-DSA-65 key generation, 1.5×, and ML-KEM-768 key generation,
  1.4×.** Keccak is 36% of each: expanding the matrix, then sampling.
  The NTT is 17 to 21%, and the rejection samplers 10 to 18%. A
  four-way Keccak is the larger share of step 5 for these too.
- **SHA-256, 1.2× from 1 KiB up and 1.7× at 64 B under gcc; 1.8×
  under LLVM.** These are the SHA-NI kernel's figures from #72. At
  64 B the cost per message (padding, `sum`) dominates; the LLVM
  figure is step 2's open question.
- **BLAKE2s-256 at 64 B, 1.5×.** The setup per message is a fifth of
  the profile (`start_s`, `update`'s copy, `sum_into`). From 1 KiB up
  BLAKE2b and BLAKE2s are within 1.2×, and LLVM's BLAKE2b is level
  with OpenSSL.
- **AES-GCM-SIV at 64 B, 2.2×.** This is the cost per message
  explained in the GCM-SIV section below. From 1 KiB up, OpenSSL is
  the one behind.

Within 1.2× and left out: Ed25519 signing (1.0×) and verification,
ML-KEM-768 encapsulation and decapsulation, and ML-DSA-65
verification.

## 2026-11-30, numerics: std/linalg and std/ode against NumPy, SciPy and C

#461 step 4 (docs/numerics.md). `bench/numerics/run.py` builds
`bench/numerics/deox/numerics.dx` twice, as it is and with `-with
blas`, and `bench/numerics/c/numerics.c`, whose ODE solvers are std/ode's
transliterated line for line. It runs `bench/numerics/py/numerics.py`
under NumPy and SciPy, and checks first that every program computes the
same results: within 1e-9 for the linear algebra and 1e-6 for SciPy's
solves, and to the same bits, steps and evaluations for the C
transliteration. Each time is the best of five processes, each timing
its case for 300 ms. A linear algebra case's inputs are built before
the clock starts. The operation copies what it overwrites, and std/linalg
also copies what it passes to BLAS. The matrices are residues spread
over [-0.5, 0.5), diagonally dominant for `solve` and symmetric for
`eigh`.

`python3 bench/numerics/run.py --runs 5 --ms 300 --python VENV/bin/python`,
AMD Ryzen AI Max+ 395 (16 cores, 32 threads), Arch Linux, kernel 7.2.4,
gcc 16.2.1, the C backend at `-O`, the C program at `-O2`, load average
2 to 4 (other sessions building). **Which BLAS each column used:**

- `deox -with blas` and `C, CBLAS and LAPACK` link `-lopenblas`, which
  on this machine is a linker script naming Arch's reference netlib
  BLAS, CBLAS and LAPACK 3.12.1: unoptimised Fortran, one thread.
  OpenBLAS itself is what CI's `blas` job links, and is not timed here.
- NumPy 2.3.5 and SciPy 1.16.3, on Python 3.14.7, call the OpenBLAS
  0.3.30 bundled in NumPy's wheel (`scipy-openblas`), with its threads
  on all 32.
- `deox` and `C` use no BLAS: std/linalg's deox code, and C's own
  loops.

| case | size | deox | deox -with blas | NumPy / SciPy | C | C, CBLAS and LAPACK | deox / C |
|---|---:|---:|---:|---:|---:|---:|---:|
| gemm | 64 | 0.359 ms | 0.058 ms | 0.005 ms | 0.074 ms | 0.054 ms | 4.84× |
| gemm | 256 | 2.465 ms | 4.048 ms | 0.073 ms | 3.757 ms | 3.777 ms | 0.66× |
| gemm | 1024 | 123.292 ms | 231.703 ms | 2.322 ms | 225.888 ms | 227.390 ms | 0.55× |
| gemv | 1024 | 0.412 ms | 0.603 ms | 0.009 ms | 0.390 ms | 0.392 ms | 1.05× |
| gemv | 4096 | 7.917 ms | 15.733 ms | 0.803 ms | 7.404 ms | 7.403 ms | 1.07× |
| solve | 256 | 2.443 ms | 1.421 ms | 0.290 ms | 1.570 ms | 1.643 ms | 1.56× |
| solve | 1024 | 152.468 ms | 79.285 ms | 13.912 ms | 101.733 ms | 86.683 ms | 1.50× |
| eigh | 128 | 6.949 ms | 1.769 ms | 0.818 ms | — | 1.751 ms | — |
| eigh | 512 | 699.589 ms | 106.360 ms | 15.291 ms | — | 104.843 ms | — |

| problem | method | deox | C | SciPy | steps (deox, SciPy) | evaluations (deox, SciPy) | SciPy / deox |
|---|---|---:|---:|---:|---:|---:|---:|
| Arenstorf, rtol 1e-6 | Dormand–Prince | 0.070 ms | 0.039 ms | 5.664 ms | 179, 179 | 1,310, 1,310 | 81× |
| Arenstorf, rtol 1e-10 | Dormand–Prince | 0.359 ms | 0.192 ms | 28.730 ms | 1,095, 1,095 | 6,602, 6,602 | 80× |
| Lorenz to 20, rtol 1e-8 | Dormand–Prince | 0.336 ms | 0.165 ms | 40.263 ms | 1,878, 1,878 | 11,528, 11,528 | 120× |
| Robertson to 1e11 | Radau | 0.156 ms | 0.114 ms | 29.571 ms | 371, 371 | 2,875, 2,875 | 189× |
| Van der Pol, μ = 1000 | Radau | 0.413 ms | 0.283 ms | 99.251 ms | 1,287, 1,282 | 10,769, 10,746 | 240× |
| Arenstorf, 200,000 steps | RK4 | 15.786 ms | 24.288 ms | — | 200,000, — | 800,000, — | — |

What the tables show:

- **The ODE solvers run SciPy's algorithms 80 to 240 times faster than
  SciPy.** They take the same steps and evaluations of f, except Van
  der Pol, which takes 5 more steps out of 1,282. So the difference is
  SciPy's call into Python for each evaluation, and its NumPy arrays of
  2 to 4 numbers. Against the same code in C, deox takes 1.4 to 2 times
  as long with Dormand–Prince and Radau, and two thirds of the time
  with RK4. The sketch planned a SciPy column with a right-hand side
  compiled by numba. numba is not installed here, and nothing was
  downloaded for it.
- **std/linalg's gemm is std/tensor's vector kernels.** It is 1.8
  times as fast as C's triple loop at 1024, and 5 times as slow at 64,
  where a product's set-up outweighs its work. NumPy's gemm, on
  OpenBLAS's kernels and 32 threads, is 50 times as fast again at 1024.
  `deox -with blas` matches the netlib columns: the reference BLAS is
  no faster than a loop.
- **`-with blas` copies its inputs.** gemv on netlib takes twice C's
  time on the same CBLAS at 4096, because std/linalg copies the 128 MiB
  matrix before the call (docs/numerics.md, step 3), as long a pass
  over memory as gemv's own. gemm's n³ work hides its copy.
- **LU in deox takes 1.5 times as long as the same loop in C.**
  Neither uses vector instructions. LAPACK's eigh is 6.6 times as fast
  as the deox QL at 512. One likely cause, not measured: `tql2`
  updates the eigenvectors a column at a time in a row-major matrix,
  a stride of n between each element and the next.

## 2026-11-30, crypto: AES-GCM-SIV on the CPU's instructions

#483 step 3 (docs/hwcrypto.md, open questions): POLYVAL sixteen blocks
to a reduction on 512-bit carry-less multiplication and eight on
256-bit, GCM-SIV's CTR on 512-, 256- and 128-bit AES registers, and the
message keys and the tag's block encrypted on the instructions without
a second `aes.new`. `bench/crypto/run.py --runs 5 --ms 300`, which now
seals AES-GCM-SIV too and checks it against OpenSSL's bytes, AMD Ryzen
AI Max+ 395, Linux, gcc 16.2, OpenSSL 3.6.5, load average about 2:

| algorithm | size | OpenSSL (MB/s) | C backend (MB/s) | LLVM backend (MB/s) | OpenSSL / C |
|---|---:|---:|---:|---:|---:|
| AES-128-GCM-SIV seal | 64 B | 129.6 | 58.4 | 70.7 | 2.2× |
| AES-128-GCM-SIV seal | 1 KiB | 534.6 | 822.9 | 967.7 | 0.6× |
| AES-128-GCM-SIV seal | 16 KiB | 670.2 | 6,672.6 | 7,507.1 | 0.1× |
| AES-128-GCM-SIV seal | 1 MiB | 678.1 | 11,048.1 | 5,031.6 | 0.1× |
| AES-256-GCM-SIV seal | 64 B | 116.2 | 49.8 | 64.3 | 2.3× |
| AES-256-GCM-SIV seal | 1 KiB | 477.6 | 710.8 | 868.7 | 0.7× |
| AES-256-GCM-SIV seal | 16 KiB | 594.7 | 5,917.4 | 6,918.6 | 0.1× |
| AES-256-GCM-SIV seal | 1 MiB | 602.0 | 10,429.1 | 4,903.3 | 0.1× |

Step 2's AES-GCM-SIV, on the portable POLYVAL and AES a block at a
time, sealed 16 KiB at 37 MB/s. OpenSSL 3.6's GCM-SIV is a block at a
time too, which is why it is passed from 1 KiB up; its lead at 64 B is
the work per message, which here was 24 MB/s before the keys and the
tag went through aesgcm_hw and the sixteen wide powers of H were made
only for fields long enough to use them. Under `DEOX_CPU=-avx512`
(256-bit registers) AES-128 seals 16 KiB at 3.9 GB/s and 1 MiB at 8.2,
and under `-vaes,-vclmul` (128-bit) at 1.9 and 2.5. The LLVM backend's
fall at 1 MiB, to half of gcc's, is the one its AES-GCM shows in the
section below, and is not yet explained.

## 2026-11-30, crypto: AES-GCM stitched

#456 step 2 (docs/hwcrypto.md, step 9): CTR and GHASH in one loop on
512-bit registers for sealing, and `seal` writing its ciphertext into
its result where it copied the message twice. `bench/crypto/run.py
--runs 5 --ms 300`, AMD Ryzen AI Max+ 395, Linux, gcc 16.2, load
average about 6:

| algorithm | size | OpenSSL (MB/s) | C backend (MB/s) | LLVM backend (MB/s) | OpenSSL / C |
|---|---:|---:|---:|---:|---:|
| AES-128-GCM seal | 64 B | 852.5 | 147.1 | 117.8 | 5.8× |
| AES-128-GCM seal | 1 KiB | 8,189.0 | 1,609.6 | 1,734.7 | 5.1× |
| AES-128-GCM seal | 16 KiB | 26,521.5 | 7,999.6 | 9,528.0 | 3.3× |
| AES-128-GCM seal | 1 MiB | 30,023.6 | 5,120.3 | 5,701.9 | 5.9× |
| AES-256-GCM seal | 64 B | 835.2 | 142.6 | 117.5 | 5.9× |
| AES-256-GCM seal | 1 KiB | 7,610.8 | 1,583.6 | 1,706.2 | 4.8× |
| AES-256-GCM seal | 16 KiB | 23,361.5 | 7,474.1 | 9,355.9 | 3.1× |
| AES-256-GCM seal | 1 MiB | 26,283.8 | 4,948.6 | 5,649.0 | 5.3× |

Against the section below, step 1's: 16 KiB from 7.6 to 8.0 GB/s under
gcc and from 7.5 to 9.5 under the LLVM backend, and 1 MiB from 4.0 to
5.1 and from 2.1 to 5.7, the copies of the message gone. A first
stitched kernel lost at 16 KiB under gcc, which called the reduction
and the append once a group, each with a `vzeroupper`; both are written
in the loop now, the appends four groups at a time. What is left of
OpenSSL's lead is its kernel, which keeps the whole state in registers
and loads and stores with no buffer between: a factor of three where
the data stays in the caches, more at 1 MiB, where this one writes the
ciphertext through a stack buffer and then the result.

## 2026-11-29, crypto: AES-GCM on 512-bit registers

#456 step 1 (docs/hwcrypto.md, step 8): AES-CTR on VAES and GHASH on
VPCLMULQDQ, sixteen blocks a turn on four zmm registers, or eight ymm
where the CPU has no AVX-512. `bench/crypto/run.py --runs 5 --ms 300`,
AMD Ryzen AI Max+ 395, Linux, gcc 16.2, load average 5 rising to 23 by
the end, then the same with `DEOX_CPU=-avx512`, the 256-bit kernels:

| algorithm | size | OpenSSL (MB/s) | C backend (MB/s) | LLVM backend (MB/s) | OpenSSL / C | 256-bit C backend (MB/s) | 256-bit LLVM backend (MB/s) |
|---|---:|---:|---:|---:|---:|---:|---:|
| AES-128-GCM seal | 64 B | 843.6 | 136.3 | 104.2 | 6.2× | 138.5 | 112.6 |
| AES-128-GCM seal | 1 KiB | 7,937.5 | 1,772.9 | 1,632.1 | 4.5× | 1,706.5 | 1,648.0 |
| AES-128-GCM seal | 16 KiB | 24,901.2 | 7,605.6 | 7,497.6 | 3.3× | 5,788.7 | 7,122.1 |
| AES-128-GCM seal | 1 MiB | 28,738.8 | 3,980.3 | 2,145.9 | 7.2× | 3,606.7 | 2,176.0 |
| AES-256-GCM seal | 64 B | 801.5 | 129.3 | 110.2 | 6.2× | 138.0 | 111.9 |
| AES-256-GCM seal | 1 KiB | 7,369.5 | 1,750.0 | 1,625.0 | 4.2× | 1,657.5 | 1,580.4 |
| AES-256-GCM seal | 16 KiB | 22,703.2 | 7,346.4 | 7,329.8 | 3.1× | 5,356.9 | 6,423.9 |
| AES-256-GCM seal | 1 MiB | 25,023.5 | 4,001.0 | 2,130.2 | 6.3× | 3,405.1 | 2,118.0 |

On the 128-bit kernels of the section below the same seal was 1.7 GB/s
at 16 KiB, 15.7 times behind OpenSSL; it is now 3.3. AES-128 CTR alone
over 1 MiB runs at 24 to 28 GB/s on the 512-bit kernel under gcc, clang
and the LLVM backend. What is left is step 2's: OpenSSL interleaves
the two passes, and `seal` copies the message more than once, which
bounds it at 1 MiB, where the copies leave the caches. Two things the
kernels had to learn, both in their comments: a helper gcc does not
inline costs a `vzeroupper` and a call per use, so the counter blocks
and the loads are written in the kernels; and a helper that is not
`@cpu` goes to the LLVM unit under the LLVM backend, away from the
kernel, which is why its first figures were a third of these.

## 2026-11-29, crypto: AES-GCM on the CPU's instructions

docs/hwcrypto.md steps 5 and 6: std/crypto/aes encrypts on AES-NI and
std/crypto/aesgcm hashes on PCLMULQDQ, four blocks to a reduction. Also
the first quiet amd64 figures for step 4's SHA-NI. `bench/crypto/run.py
--runs 5 --ms 300`, AMD Ryzen AI Max+ 395, Linux, gcc 16.2, load
average about 1, then the same with `DEOX_CPU=none`, the portable path:

| algorithm | size | OpenSSL (MB/s) | C backend (MB/s) | LLVM backend (MB/s) | OpenSSL / C | portable C backend (MB/s) | portable LLVM backend (MB/s) |
|---|---:|---:|---:|---:|---:|---:|---:|
| SHA-256 | 64 B | 569.3 | 323.2 | 307.5 | 1.8× | 158.7 | 164.5 |
| SHA-256 | 1 KiB | 2,082.2 | 1,605.1 | 1,138.5 | 1.3× | 532.7 | 511.4 |
| SHA-256 | 16 KiB | 2,482.9 | 2,143.1 | 1,372.5 | 1.2× | 626.3 | 594.7 |
| SHA-256 | 1 MiB | 2,514.0 | 2,178.7 | 1,391.0 | 1.2× | 633.4 | 596.8 |
| AES-128-GCM seal | 64 B | 880.4 | 152.8 | 128.5 | 5.8× | 69.1 | 65.7 |
| AES-128-GCM seal | 1 KiB | 8,288.6 | 1,041.2 | 788.1 | 8.0× | 161.5 | 174.5 |
| AES-128-GCM seal | 16 KiB | 26,657.0 | 1,702.4 | 1,151.4 | 15.7× | 178.0 | 193.4 |
| AES-128-GCM seal | 1 MiB | 30,307.9 | 1,453.6 | 853.6 | 20.9× | 174.9 | 182.8 |
| AES-256-GCM seal | 64 B | 842.3 | 150.7 | 127.0 | 5.6× | 59.7 | 57.5 |
| AES-256-GCM seal | 1 KiB | 7,731.1 | 953.4 | 737.1 | 8.1× | 135.1 | 142.6 |
| AES-256-GCM seal | 16 KiB | 23,482.0 | 1,494.4 | 1,054.0 | 15.7× | 147.5 | 155.3 |
| AES-256-GCM seal | 1 MiB | 26,404.2 | 1,299.2 | 799.0 | 20.3× | 145.5 | 149.6 |

SHA-NI is within a fifth of OpenSSL from 1 KiB up, three and a half
times the portable code. AES-GCM is eight to ten times the portable code
from 16 KiB up, and OpenSSL is twenty times ahead at 1 MiB: on this
core it runs its VAES and VPCLMULQDQ path, 512 bits at a time and
stitched, which is the sketch's first open question and not the
128-bit path the goal was set against. Under AES alone (`DEOX_CPU=-clmul`)
a 1 MiB seal is 390 MB/s and under GHASH alone (`-aes`) 240 MB/s; the
two together are bounded by the CTR pass, 2.6 GB/s by itself, and by
the copies `seal` makes of the message, which the drop from 16 KiB to
1 MiB shows. GHASH's words are read with `binary.u64_be`, one load and
a byte swap each; with the byte-at-a-time `word` the 16 KiB seal was
1,170 MB/s.

## 2026-11-29, a matrix product on a GPU, through workgroups

docs/gpu.md, step 7. `bench/matmul/gpu` is an n by n f32 product as a
kernel of groups of 256, each a 16 by 16 block of the product, through
two tiles of shared memory and two barriers a round. It is timed
against std/tensor's `Simd` kernel on the processor (bench/matmul/deox).
The device's times are the best of three dispatches, without the
uploads. The machine has an AMD Ryzen AI Max (Strix Halo) and its
Radeon 8060S, under RADV (Mesa), on Linux.

`deox run bench/matmul/gpu N`:

| n | Simd, processor (ms) | Radeon 8060S (ms) | farthest element |
|---:|---:|---:|---:|
| 512 | 37 | 1 | 3.8e-05 |
| 1024 | 252 | 12 | 7.6e-05 |
| 2048 | 1751 | 94 | 1.6e-04 |

The device sums each element in another order than the processor
does, hence the last column. At 256 the device's product is the same as
`gpu.cpu()`'s, bit for bit. `gpu.cpu()` takes 2 seconds there, since it
runs a kernel with barriers as a task an invocation: it is the
reference, not a fallback.

## 2026-11-29, aes, curve25519, x25519 and ed25519 over secrets

docs/secrets.md, step 7. The machine was too loaded (load average 40
to 150) for times, so this counts instructions retired, which load
does not change (`/usr/bin/time -l` on the M4 Pro). The program makes
2000 X25519 shared secrets and 2000 Ed25519 signatures and encrypts
3.2 MiB with AES-256-CTR. The rows are main before the step, the step,
and the step with the wipe of a local written as an inlined memset
rather than a call of `dx_rt_wipe` (its own change).

| backend | before | over secrets | and the inlined wipe |
|---|---:|---:|---:|
| C | 1,743,034,704 | 2,118,557,151 (+21.5%) | 1,866,797,553 (+7.1%) |
| LLVM | 1,913,716,937 | 2,241,557,637 (+17.1%) | 2,019,365,131 (+5.5%) |

Most of what the step adds is the wipe of the field elements that
every function of curve25519 holds in locals, some three thousand per
ladder. What is left with the inlined wipe is those stores, the value
barriers, and comparisons made by arithmetic.

## 2026-11-29, mandelbrot and nbody over Simd

`bench/mandelbrot/simd` and `bench/nbody/simd` are the two programs
over portable vectors (docs/simd.md, step 8), built by each backend
(`simd` and `simd-llvm` in bench/suite.py). mandelbrot counts four
pixels of a row at once, a lane each, as the sketch's `escape4`; nbody
holds a body's position and velocity in a `Simd[f64, 4]`, x, y, z and
a zero. Each lane does the scalar program's operations in its order,
so both print what every language prints, which the suite checks.
There is no Rust or Zig here: neither is on this machine.

`python3 bench/suite.py --only mandelbrot,nbody --runs 7`, on an Apple
M5 (10 cores, NEON) while the machine ran other builds, its load
between 20 and 60:

| mandelbrot 2000 | run (ms, best of 7) |
|---|---:|
| C (cc -O2) | 1116.0 |
| Go | 810.0 |
| deox (C backend) | 878.9 |
| deox (LLVM backend) | 1374.5 |
| deox, Simd (C backend) | 246.4 |
| deox, Simd (LLVM backend) | 276.7 |

Four lanes of `f64` in two NEON registers, and the loop left when no
lane is live: 3.6 times the scalar program's speed with the C backend
and 5 times with the LLVM one, and 4.5 times C's.

nbody gains nothing. The best of ten runs of each, for 5,000,000 steps
(the suite's own runs were too noisy to read): the scalar program 0.19
s with the C backend and 0.21 s with the LLVM one, the one over `Simd`
0.22 s and 0.26 s. Three coordinates in four lanes waste one, a
`Simd[f64, 4]` is two registers on NEON, and the squared distance is
a sum across the lanes, a shuffle where the scalar program adds
registers it already has. The pairs' magnitudes two at a time in
`Simd[f64, 2]`, with the velocities changed one pair at a time, did no
better: 0.39 s against 0.44 s with the C backend and 0.51 s against
0.41 s with the LLVM one, at a busier hour. An nbody that wins over
vectors lays the bodies out by coordinate and approximates the
reciprocal square root, which a strict IEEE `sqrt` does not allow.

## 2026-11-29, a child is reaped through the poller

`dx_rt_wait` used to poll `waitpid` with a backoff that tops out at
10 ms; it now parks the task on a descriptor that turns readable when
the child exits, a pidfd on Linux and a kqueue watching `EVFILT_PROC`
elsewhere (docs/commands.md, step 5). Measured on the M4 Pro with
`bench/reap/reap.dx`, a script that runs `true` 1000 times one after
the other, built with `-O` by the driver before and after, the two run
alternately three times under a load average of 160 to 220 from other
builds, which is why each run costs milliseconds: a shell loop of
`/usr/bin/true` took 6.99 s then. `/usr/bin/time -l` gives the rest.

| 1000 runs of `true` | before | after |
|---|---:|---:|
| best wall time | 6.76 s | 5.63 s |
| user + system, best | 3.34 s | 2.99 s |
| involuntary context switches, fewest | 138,483 | 86,903 |

Waiting for one `sleep 1`, the program before switched 6155 times and
the one after 557.

## 2026-11-29, poly1305 over secrets

`std/crypto/poly1305` now holds its limbs, key halves and block as
`Secret[T]` and picks its last reduction through `subtle.choose_secret`
(docs/secrets.md, step 6). Measured on the M4 Pro with
`deox test -bench`, the package before and after run alternately four
times, best run, under a load average of 150 to 230 from other
builds, which is why the figures are many times those of a quiet
machine: they show that nothing was lost, not what it costs.

| bench | before | after |
|---|---:|---:|
| poly1305 sum_64k | 2,490,461 ns | 1,750,846 ns |
| poly1305 sum_64 | 5,171 ns | 3,993 ns |
| chacha20poly1305 seal_64k | 5,563,600 ns | 5,121,380 ns |

## 2026-11-28, hardened builds by default

A program is now built with stack canaries and, on ELF systems, as a
PIE with full RELRO and a stack that is not executable
(docs/hardening.md, step 1). Measured on Linux arm64 in Docker
(`golang:1.26-bookworm`, gcc 12) on the M4 Pro, under load from other
builds: each program built with `-hardening=off` and without, the two
run alternately ten times, user time of the best run.

| program | `-hardening=off` | hardened |
|---|---:|---:|
| binarytrees 18 | 0.932 s | 0.937 s |
| nbody 5000000 | 0.259 s | 0.259 s |
| sieve 50000000 | 0.320 s | 0.323 s |
| hashmap 2000000 | 0.339 s | 0.327 s |
| strings 2000000 | 0.613 s | 0.612 s |
| dispatch 1000000 | 0.143 s | 0.141 s |
| lisp 25 | 0.283 s | 0.288 s |
| mandelbrot 2000 | 0.310 s | 0.310 s |

The stripped executables are some 800 bytes smaller hardened (138 KiB
for binarytrees), and hello starts in 1.5 ms either way. Before the
program's own units were given the stack protector for arrays instead
of the strong one, binarytrees took 13% longer hardened, and strings
and lisp 4 to 5%.

## 2026-11-28, deox run finds a script by its own key

docs/startup.md (#77, step 2): `deox run FILE` keys a lone file that
imports only the standard library by its bytes, the compiler and the
build's settings, and on a hit execs the cached executable without
parsing anything. The script of the sketch, which runs `true`, on the
M4 Pro above while some thirty other builds shared it (load average
34), median of 15 runs of each:

| | ms |
|---|---:|
| `deox run`, unchanged script, before | 158 |
| `deox run`, unchanged script, after | 15 |
| `deox version` | 9 |
| `python3 -c pass` | 56 |
| `sh -c true` | 11 |

Before, an unchanged run was the front end, some 50 ms idle; after, it
is `deox` starting, a hash of the file and a stat, and the program.
An edited script, a directory or a module builds as before.

## 2026-11-29, crypto: SHA-256 on the CPU's instructions

docs/hwcrypto.md step 4: std/crypto/sha256 compresses its blocks with
ARMv8's SHA2 instructions here, and with SHA-NI on amd64, keeping the
state in two registers across the blocks. `bench/crypto/run.py --runs 5
--ms 300`, Apple M5, macOS (Darwin 25.6), Apple clang 21.0, with the
machine shared by dozens of builds (load average 55 to 65), then the
same with `DEOX_CPU=-sha2`, the portable path, as the load rose to 90:

| SHA-256 | OpenSSL (MB/s) | C backend (MB/s) | LLVM backend (MB/s) | OpenSSL / C | portable C backend (MB/s) | portable LLVM backend (MB/s) |
|---:|---:|---:|---:|---:|---:|---:|
| 64 B | 116.9 | 140.2 | 139.7 | 0.8× | 40.8 | 36.0 |
| 1 KiB | 733.5 | 547.6 | 434.0 | 1.3× | 137.9 | 102.6 |
| 16 KiB | 943.5 | 505.9 | 794.3 | 1.9× | 146.1 | 100.0 |
| 1 MiB | 1,006.1 | 452.7 | 864.9 | 2.2× | 154.2 | 40.0 |

Under that load OpenSSL ran at a third of the step 2 run's figures, so
the absolute numbers say little; the ratios held across runs. The
instructions are three to four times the portable code under the C
backend at every size, and up to twenty times under the LLVM backend,
whose portable path suffers more from the load. OpenSSL stays within
about twice of them from 1 KiB up, and is behind at 64 bytes, where the
padding block is compressed by the instructions too. amd64 was checked
under qemu, whose figures mean nothing; its numbers are for a quiet
amd64 machine to take. The AES-GCM rows are unchanged code, and belong
to steps 5 and 6.

## 2026-11-28, crypto: the portable code against OpenSSL

The baseline of docs/hwcrypto.md (#72, step 2): SHA-256, AES-128-GCM
and AES-256-GCM seal over std/crypto's portable code, against OpenSSL
3.6.4 over EVP, which uses the ARMv8 cryptographic extensions on this
machine. `bench/crypto/run.py` builds `bench/crypto/c/crypto.c` and
`bench/crypto/deox/crypto.dx` with both backends, checks that the
three compute the same digests and sealed messages, and then times
each case for 500 ms. Apple M5, macOS (Darwin 25.6), Apple clang 21.0,
with some thirty builds and test runs sharing the machine (load
average 13):

| algorithm | size | OpenSSL (MB/s) | deox C backend (MB/s) | deox LLVM backend (MB/s) | OpenSSL / C backend |
|---|---:|---:|---:|---:|---:|
| SHA-256 | 64 B | 472.0 | 67.2 | 32.2 | 7.0× |
| SHA-256 | 1 KiB | 2,415.3 | 199.4 | 120.7 | 12.1× |
| SHA-256 | 16 KiB | 2,258.6 | 140.0 | 82.9 | 16.1× |
| SHA-256 | 1 MiB | 664.3 | 137.8 | 74.8 | 4.8× |
| AES-128-GCM seal | 64 B | 468.5 | 38.8 | 21.9 | 12.1× |
| AES-128-GCM seal | 1 KiB | 2,467.6 | 95.7 | 16.6 | 25.8× |
| AES-128-GCM seal | 16 KiB | 2,625.3 | 143.4 | 28.4 | 18.3× |
| AES-128-GCM seal | 1 MiB | 4,130.6 | 193.8 | 49.0 | 21.3× |
| AES-256-GCM seal | 64 B | 477.9 | 60.6 | 17.5 | 7.9× |
| AES-256-GCM seal | 1 KiB | 3,211.4 | 138.8 | 78.6 | 23.1× |
| AES-256-GCM seal | 16 KiB | 4,861.3 | 60.8 | 68.4 | 79.9× |
| AES-256-GCM seal | 1 MiB | 5,234.0 | 57.6 | 31.1 | 90.9× |

The figures are not steady: `openssl speed` gives 8.7 GB/s for
AES-128-GCM at 16 KiB when the machine is quieter, and two later runs
as the load rose to 60 (best of 10 runs of 100 and 200 ms) halved
every column. What held in every run is the ratio: OpenSSL is five to
twenty times the portable SHA-256 from 1 KiB up, and twenty to ninety
times the portable AES-GCM. Neither backend is ahead of the other
outside the noise. A quiet run, and amd64's, belong to step 4, which
is the first step to move a number.

## 2026-11-29, ML-DSA-65 signing with a masked SampleInBall

docs/postquantum.md's step 5 made SampleInBall constant time, so that
one signing attempt is (`an_attempt_takes_the_same_time`, a
`@ct_test`). Main's std/crypto/mldsa and the new one, each `deox test
-bench`, interleaved three times on the M4 Pro above at load averages
of 36 to 110:

| ML-DSA-65, µs per operation, median of three | before | after |
|---|---:|---:|
| key generation | 667 | 596 |
| signing | 1735 | 3629 |
| verification | 315 | 418 |

Signing costs about twice what it did: each attempt now reads 264 bytes
of SHAKE256 over all 256 places twice, where it read some 70 over the
places below i. Verification was measured with the masked sampler too;
it has since taken back the one with branches, since its c̃ is public,
and later runs at a load of 140 were too noisy to say more than that it
is where it was.

## 2026-11-29, ML-DSA-65 against OpenSSL

std/crypto/mldsa (docs/postquantum.md, step 3) is portable deox
over `Secret[u32]` with no SIMD. Each figure is one run of `deox test
-bench std/crypto/mldsa` and of `openssl speed -seconds 2 ML-DSA-65`
(OpenSSL 4.1, with its NEON code), one after the other on the M4 Pro
above at a load average of 80 to 115, so read the ratios and not the
figures. Go's ML-DSA is in its FIPS module, `crypto/internal/fips140/mldsa`,
which nothing outside the standard library can import, and has no
benchmark of the three operations to run.

| ML-DSA-65, µs per operation | deox | OpenSSL |
|---|---:|---:|
| key generation | 263 | 184 |
| signing | 2301 | 1054 |
| verification | 234 | 199 |

Signing is hedged and tries some five candidates on average; each
attempt finds the challenge's coefficients by reading every place
under a mask, and expands the matrix again from ρ rather than keeping
its 30 KiB, which OpenSSL does not do. Those are the costs of the
constant-time challenge and of the stack, and where to look first if
signing is to be faster.

## 2026-11-28, ML-KEM-768 against OpenSSL and Go

std/crypto/mlkem (docs/postquantum.md, step 2) is portable deox
over `Secret[u16]` with no SIMD. Each figure is one run of `deox test
-bench std/crypto/mlkem`, of `openssl speed -seconds 2 -kem-algorithms
ML-KEM-768` (OpenSSL 4.1, with its NEON code) and of `go test -bench
'KeyGen|Encaps|Decaps' -benchtime 2000x crypto/mlkem` (Go 1.26.10,
portable), one after the other on the M4 Pro above while some thirty
other builds and test runs shared it (load average 90 to 140), so
read the ratios and not the figures:

| ML-KEM-768, µs per operation | deox | OpenSSL | Go |
|---|---:|---:|---:|
| key generation | 237 | 76 | 187 |
| encapsulation | 135 | 49 | 591 |
| decapsulation | 283 | 77 | 653 |

Go's encapsulation benchmark also reads the key each round, and so
expands its matrix; its decapsulation does not, and came out slower
than its key generation, which it is not on a quiet machine: the load
shows most there. The sketch's aim, within a factor of two of Go's
portable code, holds in this run; a quiet machine is needed to say by
how much.

## 2026-11-28, deox run executes the cached executable in place

docs/startup.md (#77) timed the stages of `deox run` for a script that
runs `true` and did not change: on the M4 Pro above, 160 ms, of which
some 105 were macOS assessing the executable `deox run` had just copied
out of the cache, a file it had never run. A second exec of one file
costs 1 ms. `deox run` now executes the cached file itself, and a
build that misses links beside the cache and renames into it.

Measured while some twenty other builds and test runs shared the
machine (load average 210), each pair one after the other:

| unchanged script | before | after |
|---|---:|---:|
| five runs | 14.2 to 23.7 s | 0.24 to 1.36 s |

Under that load the assessment, done by one system daemon for every
new executable, is most of the time. On an idle machine it would be
160 ms before and some 55 after, the front end, as the sketch's
breakdown of stages gives it. On Linux the copy cost 0.1 ms and the
first exec 1 ms (in a container), so nothing changes there.

## 2026-11-28, a Lisp over arenas

`examples/lisp.dx` now lives in an arena (docs/arenas.md, step 4): its
code as it is read, the values it computes and its environments, with
lists as pairs of an `@arena enum` and bindings set through `mut`
fields. `bench/lisp/arena` is that interpreter, and `bench/lisp/deox`
the same one over counted boxes, `ref Value` pairs and `ref mut Env`,
so that the two differ in where their values live and nothing else.
The workload is `(fib 25)` and the sum of the squares of a list of
2500 built by `range` and `map`. There is no C or other language here,
and no LLVM column: the LLVM backend miscompiles `bench/lisp/deox`,
whose `(fib 25)` comes out as `error: not a number: ()` (bench/suite.py
leaves it out, saying why).

`python3 bench/suite.py --only lisp`, on Linux (x86-64, 32 threads,
gcc 16.2) while the machine was busy with other work:

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| deox (C backend) | 0.08 | 129 | 218.4 | 78 |
| deox, arenas (C backend) | 0.07 | 121 | 90.4 | 176 |

Allocations, counted by the heap profile with every one sampled
(`DEOX_MEMPROFILE_RATE=1`), and the cycle collector's work, counted by
gdb on a `-g` build of each (a breakpoint on `dx_collect_cycles` that
adds up the candidates it is given):

| | allocations | cycle collections |
|---|---:|---:|
| counted boxes | 3,544,344, all but 53 of them boxes | 15, over 2,097,103 candidates |
| arenas | 63: 25 chunks, the rest strings and lists | none |

Over arenas the interpreter runs in 0.41 of the time and the collector
has nothing to do: the lambda that its own environment holds, the
cycle the boxes leave to it, is two pointers in one arena. It peaks at
twice the memory, though. Nothing an arena makes is given back before
the arena is, and an evaluator makes temporaries, the numbers of each
step and the lists of arguments of each call, that die long before the
program does; the boxes free them as they go. An arena fits what dies
together, which a syntax tree does and an evaluator's work does not.
For comparison, the old `examples/lisp.dx`, whose lists were `List`s
copied whole at every step, took 424 ms and 10 MiB on its six programs
with `(fib 25)` for `(fib 20)`, one run each, against 73 ms and 176 MiB
for the version over arenas, with 3,277,859 deep copies of a `Value`
among its 4.9 million allocations.

## 2026-11-28, the LLVM backend level with the C backend

Three things the LLVM backend did that the C backend does not, found by
timing each phase of strings, sieve and zstd under both:

- **`buf.push(f"...")` built a string to push it.** The C backend
  formats an f-string that is the argument of a strbuf's push straight
  into the buffer; the LLVM backend made a temporary
  buffer, a counted string, pushed it and freed it. It now formats in
  place too (`llGen.fstringInto`): strings' building phase goes from
  102 ms to 16, and the 5% the entry below put on clang's `split` was
  this, not that.
- **A small aggregate was copied as one vector.** A string or a slice
  whose three words had just been stored one by one, as `data[at..at +
  32]` is each round of XXH64, was copied with `llvm.memcpy`, which
  clang lowers to a 16-byte load across two of those stores: a
  store-forwarding stall, a third of XXH64's time. Values of up to 32
  bytes are now copied word by word.
- **A range loop's counter was in the frame** the panic handler walks,
  which escapes, so it lived in memory; it is a plain alloca now, and a
  register. sieve's filling loop goes from 29 ms to 15.

Best of 5 (ms), the LLVM backend of e437f62 and of this commit, beside
the C backend:

| benchmark | LLVM before | LLVM after | C backend |
|---|---:|---:|---:|
| strings | 338 | 251 | 248 |
| dispatch | 166 | 123 | 135 |
| nbody | 154 | 155 | 199 |
| binarytrees | 443 | 434 | 395 |
| hashmap | 253 | 221 | 211 |
| sieve | 153 | 132 | 130 |
| mandelbrot | 164 | 164 | 165 |

zstd decompression of 64 MiB at level 3 under the LLVM backend: 1033
MB/s on text (823 before, the C backend 1009) and 672 on executables
(584 before, the C backend 639).

## 2026-11-28, the LLVM backend links its C unit in, and a bulk count of fields

**One module for the LLVM backend.** Its program was two units: the IR,
and a C unit with the standard library's generic instances, the
builtins and the bridges the IR calls through. Every call across was a
call: `Map.get` and `Map.contains` of the hashmap benchmark, `strbuf`'s
push and `copy_within` and `binary.u32_le` in zstd. The C unit is now
compiled by the IR's clang to bitcode and linked into the IR's module
before it is optimised (`-mlink-bitcode-file`), and clang inlines across.
That took one more step: clang inlines one function into another only
when their attributes agree, and `-fno-builtin-sin` and the rest
(target.MathFlags) put `"no-builtin-sin"` on every C function and on
none of the IR's; the IR's functions now carry the same
(`cgen.FunctionAttrs`). The C entry of an IR function is `noinline`, so
that main's is not folded into `dx_main_task` and a panic's trace still
names it. Should clang refuse the C (a flag of another compiler in
`$DEOX_CFLAGS`), the unit is an object of its own, as before.

**Alias classes in the IR.** The IR had no type-based alias information,
so a store into a list's element could, for LLVM, be a store into the
list's own pointer and length, which were loaded again after every
store; C's rules tell gcc they cannot. A list's, a slice's and a
string's header loads where one is indexed or pushed onto, and the
loads and stores of a scalar element through that index, now carry two
TBAA classes that cannot alias; everything else stays untagged.
sieve's inner loop keeps the list in registers, as the C backend's does.

**`strings.Fields.count()`**, the bulk count that "Weak points that remain" (item 2) on
wordcount called for: a field starts at a byte that is not white space
after one that is, and the loop over the text has no branch that
depends on it, so the C compiler vectorises it. The benchmark's
deox program now counts with it, as Rust's counts
`split_whitespace()`.

`python3 bench/suite.py --only wordcount,sieve,hashmap,strings,dispatch`,
same machine and method (V's wordcount and strings stalled again, as in
the seven-compiler run):

| benchmark | C | Rust | Go | Zig | V | deox C backend | deox LLVM backend |
|---|---:|---:|---:|---:|---:|---:|---:|
| wordcount | 60.7 | 51.8 | 90.7 | 45.7 | (2439.4) | 16.1 | 16.8 |
| sieve | 115.4 | 134.0 | 143.7 | 123.2 | 281.1 | 127.8 | 143.8 |
| hashmap | 183.1 | 326.9 | 341.7 | 165.8 | 238.8 | 211.8 | 226.1 |
| strings | 231.2 | 83.1 | 225.6 | 524.8 | (>120 s) | 244.1 | 347.1 |
| dispatch | 152.3 | 66.0 | 168.5 | 84.9 | 167.3 | 133.7 | 129.8 |

The LLVM backend before and after, built from the same sources by the
compiler of e437f62 and by this one, best of 5 (ms):

| benchmark | before | after |
|---|---:|---:|
| dispatch | 165 | 130 |
| hashmap | 246 | 220 |
| sieve | 151 | 144 |
| binarytrees | 443 | 436 |
| nbody | 154 | 154 |
| strings | 328 | 344 |

zstd decompression of 64 MiB at level 3 under the LLVM backend goes
from 523 to 576 MB/s on executables and from 759 to 835 on text (the C
backend: 607 and 1002). strings is 5% slower, three runs out of three:
its `split` is C of the unit, compiled by clang where gcc compiled it
before, and its bridge goes from 4.4% to 6.3% of the profile (the
cause was elsewhere: see the entry above).
wordcount is 2.4 times faster with `count()` (39 ms to 16 here),
under a third of C's time, whose loop with an in-word flag the compiler
does not vectorise.

Two items of the earlier notes were measured again and are closed:
BLAKE3 under clang is level with gcc (2026-11-27, above), and the
C backend's sieve, which was 20 ms behind C, is within 10% after the
bounds pass removed its checks. A literal copy of up to sixteen bytes
inline in `strbuf.push`, tried for zstd's executor, was within noise
and is not kept: what the executor costs is still its instructions and
the copy of each match.

## 2026-11-28, binarytrees over arenas

`bench/binarytrees/arena` is the benchmark's deox program written
over arenas (docs/arenas.md): `@arena struct Node` with
`Option[borrow Node]` links, each tree made in an arena that is reset
after it is checked, and the long-lived tree in an arena of its own.
The suite has a column for it, "deox arenas", where a benchmark has
such a version. Three changes to the arena made it pay:

- a reset kept only the first chunk and freed the others, so every
  large tree had its memory from the system again, page by page; it
  now keeps them all for the rounds after it;
- the bump is inline where `make` is called, and the zeroing goes
  since the value is written whole right after;
- `Option[borrow T]` is a pointer that is null for `None`, as
  `Option[ref T]` is, where it was a tag beside the pointer: a node is
  16 bytes, as in C.

`python3 bench/suite.py --only binarytrees`, same machine and method:

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.13 | 18 | 701.2 | 34 |
| Rust (rustc -O) | 0.08 | 333 | 1102.4 | 33 |
| Go (go build) | 1.58 | 1496 | 712.1 | 47 |
| Zig (ReleaseFast) | 11.89 | 563 | 904.8 | 16 |
| V (-prod) | 2.04 | 139 | 1094.1 | 183 |
| deox (C backend) | 0.17 | 87 | 395.0 | 66 |
| deox (LLVM backend) | 0.14 | 87 | 442.1 | 66 |
| deox, arenas (C backend) | 0.04 | 87 | 172.8 | 20 |

Over arenas the program runs in a quarter of C's time and in 20 MiB, a
little over Zig's 16, where its counted boxes take 66: no header, no
count and no free per node, and a tree released by one reset. Before
the three changes the same program ran in 674 ms and 36 MiB.

## 2026-11-28, a cache of boxes for each thread

A box of up to 128 bytes, `ref T`, now comes from a cache of the thread
it is made on (`dx_box_new`, internal/cgen/runtime/deox.c): a free list
for each size in steps of 16 bytes, filled from chunks of 64 KiB, and a
freed box goes on the list of the thread that frees it. The C library
took a lock on every malloc and free once the scheduler's workers had
started, and kept too few freed blocks of a size for a tree's worth to
come back; that was 67% of `binarytrees`, with an atomic count of live
boxes on every allocation and free besides. The count is now each
thread's own. Under the address sanitizer, and while the memory profiler
records, a box is still the C library's.

Same machine, toolchains and method as the section below, one run of
`python3 bench/suite.py --runs 5`.

### Summary (run time, ms)

| benchmark | C | Rust | Go | Zig | V | deox C backend | deox LLVM backend | C backend / C | LLVM backend / C | LLVM / C backend |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| wordcount | 60.5 | 49.4 | 95.5 | 46.8 | 2452.7 | 36.9 | 49.3 | 0.61× | 0.82× | 1.33× |
| binarytrees | 684.3 | 1083.8 | 652.4 | 900.1 | 1093.1 | 382.6 | 436.7 | 0.56× | 0.64× | 1.14× |
| nbody | 197.2 | 140.8 | 271.5 | 128.1 | 205.6 | 196.0 | 151.9 | 0.99× | 0.77× | 0.77× |
| mandelbrot | 164.5 | 162.3 | 159.0 | 159.5 | 162.4 | 163.1 | 161.5 | 0.99× | 0.98× | 0.99× |
| sieve | 111.1 | 132.9 | 139.8 | 120.4 | 278.1 | 128.4 | 148.5 | 1.16× | 1.34× | 1.16× |
| hashmap | 177.6 | 313.0 | 316.4 | 162.8 | 227.3 | 196.5 | 238.3 | 1.11× | 1.34× | 1.21× |
| strings | 230.2 | 82.7 | 226.0 | 523.0 | >120 s | 251.0 | 326.6 | 1.09× | 1.42× | 1.30× |
| dispatch | 149.4 | 66.0 | 155.8 | 83.4 | 165.2 | 134.5 | 195.1 | 0.90× | 1.31× | 1.45× |
| tasks | 1667.4 | 1340.7 | 96.3 | 517.6 | >120 s (see below) | 309.9 | 280.5 | 0.19× | 0.17× | 0.90× |

- **binarytrees** went from 2319.7 ms to 382.6 ms (C backend) and from
  2348.6 ms to 436.7 ms (LLVM backend): from 3.3× C to 0.56×, the
  fastest of the seven. C, Rust and Zig each call malloc for every
  node. Peak RSS went from 98 MiB to 66 MiB, still twice C's: each node
  carries a 16-byte counted header beside its two pointers. No arena is
  used; `docs/arenas.md` is still the answer to that last factor.
- The other benchmarks are within noise of the section below.
  `dispatch` on the LLVM backend read 195.1 ms in this run, against
  164.5 ms before; best of 10, the build of this commit and of the one
  before it both run in 166 ms, so it is noise, and `dispatch` makes no
  `ref` box.
- **V's `tasks`** was stopped at 120 s in this run; run again three
  times on its own it takes 8.8 to 10.0 s, as in the section below. One
  run of 100,000 OS threads stalled.

### binarytrees

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.09 | 18 | 684.3 | 34 |
| Rust (rustc -O) | 0.07 | 333 | 1083.8 | 33 |
| Go (go build) | 0.08 | 1496 | 652.4 | 43 |
| Zig (ReleaseFast) | 11.37 | 563 | 900.1 | 16 |
| V (-prod) | 1.99 | 139 | 1093.1 | 191 |
| deox (C backend) | 0.05 | 87 | 382.6 | 66 |
| deox (LLVM backend) | 0.04 | 87 | 436.7 | 66 |

## 2026-11-28, seven compilers: C, Rust, Go, Zig, V and both deox backends

Every benchmark in `bench/` now has a Zig and a V version beside the C,
Rust, Go and deox ones, each the idiomatic program in its language
that reads the same input and prints the same output; the suite checks
the outputs agree before it reports a time. `python3 bench/suite.py
--runs 5 --micro`, with `$ZIG` and `$V` naming the compilers.

Machine: AMD Ryzen AI MAX+ 395 (16 cores, 32 threads), 125 GiB, Arch
Linux (kernel 7.2), load average under 1. Toolchains: gcc 16.2.1 as
`cc -O2`, rustc 1.100.1 `-O`, go 1.27.1, zig 0.17.1 `-O ReleaseFast`,
V 0.5.2 `-prod` (its C at `-O3`, with its default garbage collector),
deox at this commit, release builds. Run time is the best of 5
wall-clock runs of the whole process; peak RSS is the worst of 5, read
from `wait4`; a run over 120 s is stopped. Compile time is one cold
build: an empty cache for Go and for Zig, whose standard library is
compiled each time, which is most of its 11 s.

### Summary (run time, ms)

| benchmark | C | Rust | Go | Zig | V | deox C backend | deox LLVM backend | C backend / C | LLVM backend / C | LLVM / C backend |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| wordcount | 59.5 | 64.1 | 94.1 | 47.0 | 2402.5 | 38.9 | 49.6 | 0.65× | 0.83× | 1.28× |
| binarytrees | 701.4 | 1095.0 | 696.4 | 902.5 | 1060.5 | 2319.7 | 2348.6 | 3.31× | 3.35× | 1.01× |
| nbody | 196.0 | 139.7 | 270.5 | 126.2 | 204.9 | 195.7 | 151.9 | 1.00× | 0.77× | 0.78× |
| mandelbrot | 162.4 | 159.9 | 161.6 | 159.7 | 162.8 | 162.9 | 162.0 | 1.00× | 1.00× | 0.99× |
| sieve | 111.5 | 133.2 | 142.4 | 120.1 | 275.7 | 128.7 | 148.7 | 1.15× | 1.33× | 1.15× |
| hashmap | 174.1 | 307.2 | 309.0 | 162.0 | 224.0 | 196.7 | 245.0 | 1.13× | 1.41× | 1.25× |
| strings | 231.7 | 83.0 | 224.9 | 523.9 | >120 s | 248.5 | 331.7 | 1.07× | 1.43× | 1.34× |
| dispatch | 146.8 | 64.9 | 158.1 | 82.0 | 166.4 | 127.8 | 164.5 | 0.87× | 1.12× | 1.29× |
| tasks | 1728.3 | 1428.4 | 134.1 | 545.8 | 8560.0 | 305.8 | 236.8 | 0.18× | 0.14× | 0.77× |

### Reading it

- **deox** runs at C's speed in `nbody` and `mandelbrot`, within
  15% of it in `sieve` and `hashmap`, and ahead of it in `wordcount` and
  `dispatch` (where Rust and Zig are ahead of both). `binarytrees` is its one
  outlier, 3.3× C: every node is a counted box, allocated, counted and
  freed one at a time, where C frees a tree in one walk and Go collects
  it; `docs/arenas.md` is the answer to that shape. In `tasks` its
  scheduler is the second fastest, after Go's, for ping-pong it is the
  fastest (26 ms for 200,000 round trips).
- **Zig** is the fastest or close in the numeric benchmarks and in
  `wordcount`. Its `dispatch` is a tagged union switched on, which is
  how Zig writes polymorphism (it has no interfaces), stored inline;
  the others dispatch through a pointer per object. Its `strings` is
  the slowest of those that finish: `std.ascii.allocUpperString` and
  `std.mem.join` are plain loops.
- **V** finishes every benchmark but one. `strings` runs past the
  limit: `[]string.join` over 2,000,001 parts, linear in its source,
  is quadratic in a `-prod` build with the garbage collector (49 s for
  200,000 parts, 3 s for 50,000; 0 ms with `-gc none`, and 0 ms in a
  build without `-prod`). `wordcount` takes 2.4 s and 2.6 GiB because
  `string.fields()` copies every word into a string of its own for the
  collector to free. A V `spawn` is an OS thread, so the storm of
  100,000 takes 8.9 s; its channels are fast (86 ms of ping-pong). V's
  `int` is 32 bits: the V versions use `i64` where a sum or a square
  would overflow it, as the others use 64-bit integers.
- **tasks** compares different models and is not a race on equal
  terms: C makes an OS thread per task and hands off through a mutex
  and a condition variable; Rust uses `std::thread` and `mpsc`; Go its
  goroutines; Zig `std.Io`'s concurrent tasks and queues; V OS threads
  and its channels; deox its own scheduler. Its output is the
  program's own timing.

### Details

#### wordcount

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.06 | 14 | 59.5 | 257 |
| Rust (rustc -O) | 0.16 | 370 | 64.1 | 257 |
| Go (go build) | 1.56 | 1577 | 94.1 | 1001 |
| Zig (ReleaseFast) | 11.74 | 576 | 47.0 | 271 |
| V (-prod) | 2.56 | 168 | 2402.5 | 2610 |
| deox (C backend) | 0.05 | 95 | 38.9 | 257 |
| deox (LLVM backend) | 0.21 | 95 | 49.6 | 258 |

outputs agree: `total: 35799047`

#### binarytrees

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.10 | 18 | 701.4 | 34 |
| Rust (rustc -O) | 0.07 | 333 | 1095.0 | 33 |
| Go (go build) | 0.09 | 1496 | 696.4 | 42 |
| Zig (ReleaseFast) | 11.24 | 563 | 902.5 | 16 |
| V (-prod) | 1.98 | 139 | 1060.5 | 183 |
| deox (C backend) | 0.16 | 87 | 2319.7 | 98 |
| deox (LLVM backend) | 0.15 | 87 | 2348.6 | 98 |

outputs agree: `long lived tree of depth 18	 check: 524287`

#### nbody

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.06 | 14 | 196.0 | 16 |
| Rust (rustc -O) | 0.10 | 360 | 139.7 | 16 |
| Go (go build) | 0.08 | 1496 | 270.5 | 16 |
| Zig (ReleaseFast) | 11.20 | 580 | 126.2 | 16 |
| V (-prod) | 2.93 | 226 | 204.9 | 16 |
| deox (C backend) | 0.17 | 91 | 195.7 | 16 |
| deox (LLVM backend) | 0.15 | 91 | 151.9 | 16 |

outputs agree: `-0.169083134`

#### mandelbrot

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.03 | 14 | 162.4 | 16 |
| Rust (rustc -O) | 0.07 | 332 | 159.9 | 16 |
| Go (go build) | 0.08 | 1492 | 161.6 | 16 |
| Zig (ReleaseFast) | 11.24 | 560 | 159.7 | 16 |
| V (-prod) | 1.86 | 131 | 162.8 | 16 |
| deox (C backend) | 0.14 | 83 | 162.9 | 16 |
| deox (LLVM backend) | 0.14 | 83 | 162.0 | 16 |

outputs agree: `2000x2000 iterations: 97631088`

#### sieve

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.03 | 14 | 111.5 | 49 |
| Rust (rustc -O) | 0.07 | 332 | 133.2 | 49 |
| Go (go build) | 0.08 | 1492 | 142.4 | 126 |
| Zig (ReleaseFast) | 11.42 | 573 | 120.1 | 48 |
| V (-prod) | 1.87 | 131 | 275.7 | 50 |
| deox (C backend) | 0.05 | 87 | 128.7 | 50 |
| deox (LLVM backend) | 0.04 | 83 | 148.7 | 50 |

outputs agree: `primes up to 50000000: 3001134`

#### hashmap

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.08 | 14 | 174.1 | 145 |
| Rust (rustc -O) | 0.14 | 351 | 307.2 | 104 |
| Go (go build) | 0.08 | 1496 | 309.0 | 114 |
| Zig (ReleaseFast) | 11.71 | 585 | 162.0 | 102 |
| V (-prod) | 2.20 | 151 | 224.0 | 115 |
| deox (C backend) | 0.22 | 91 | 196.7 | 106 |
| deox (LLVM backend) | 0.20 | 91 | 245.0 | 106 |

outputs agree: `strings: 250000 hits 31249875000`

#### strings

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.06 | 14 | 231.7 | 139 |
| Rust (rustc -O) | 0.13 | 348 | 83.0 | 77 |
| Go (go build) | 0.08 | 1514 | 224.9 | 90 |
| Zig (ReleaseFast) | 11.60 | 583 | 523.9 | 75 |
| V (-prod) | 2.18 | 152 | over 120 s | — |
| deox (C backend) | 0.21 | 99 | 248.5 | 91 |
| deox (LLVM backend) | 0.19 | 95 | 331.7 | 90 |

outputs agree: `14888890 2000001 12888890 14888890 14888890 100`

#### dispatch

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.04 | 14 | 146.8 | 55 |
| Rust (rustc -O) | 0.15 | 364 | 64.9 | 63 |
| Go (go build) | 0.12 | 1512 | 158.1 | 83 |
| Zig (ReleaseFast) | 12.40 | 617 | 82.0 | 33 |
| V (-prod) | 2.95 | 226 | 166.4 | 68 |
| deox (C backend) | 0.21 | 91 | 127.8 | 73 |
| deox (LLVM backend) | 0.20 | 87 | 164.5 | 74 |

outputs agree: `34962334951.7 181 2147482401 431054001`

#### tasks

| language | compile (s) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|
| C (cc -O2) | 0.04 | 14 | 1728.3 | 808 |
| Rust (rustc -O) | 0.19 | 406 | 1428.4 | 16 |
| Go (go build) | 0.09 | 1496 | 134.1 | 276 |
| Zig (ReleaseFast) | 11.35 | 576 | 545.8 | 19 |
| V (-prod) | 2.32 | 152 | 8560.0 | 1284 |
| deox (C backend) | 0.23 | 87 | 305.8 | 413 |
| deox (LLVM backend) | 0.17 | 87 | 236.8 | 412 |

C (cc -O2):

```
pingpong 200000 round trips: 717 ms
spawn storm 100000 tasks: 1231 ms (sum 100000)
```

Rust (rustc -O):

```
pingpong 200000 round trips: 795 ms
spawn storm 100000 tasks: 965 ms (sum 100000)
```

Go (go build):

```
pingpong 200000 round trips: 51 ms
spawn storm 100000 tasks: 88 ms (sum 100000)
```

Zig (ReleaseFast):

```
pingpong 200000 round trips: 891 ms
spawn storm 100000 tasks: 107 ms (sum 100000)
```

V (-prod):

```
pingpong 200000 round trips: 86 ms
spawn storm 100000 tasks: 8943 ms (sum 100000)
```

deox (C backend):

```
pingpong 200000 round trips: 26 ms
spawn storm 100000 tasks: 269 ms (sum 100000)
```

deox (LLVM backend):

```
pingpong 200000 round trips: 28 ms
spawn storm 100000 tasks: 243 ms (sum 100000)
```

#### Library micro-benchmarks (C backend)

| function | ns/op | iterations |
|---|---:|---:|
| sha256_1k | 1,859 | 320,000 |
| md5_64k | 67,244 | 8,000 |
| sha1_64k | 50,487 | 16,000 |
| sha256_64k | 102,606 | 6,400 |
| sha512_64k | 72,611 | 8,000 |
| sha3_256_64k | 346,017 | 1,600 |
| hmac_sha256_64_bytes | 777 | 800,000 |
| pbkdf2_sha256_1000_iterations | 263,232 | 3,200 |
| blake3_1k | 905 | 640,000 |
| blake3_64k | 52,448 | 16,000 |
| blake2b_64k | 42,492 | 16,000 |
| blake2s_64k | 67,696 | 8,000 |
| argon2id_1_mib_3_passes | 1,365,928 | 640 |
| argon2id_1_mib_3_passes_4_lanes | 561,842 | 1,600 |
| scrypt_n_1024_r_8 | 1,049,233 | 640 |
| bcrypt_cost_8 | 9,413,103 | 80 |
| password_verify_refused | 390 | 1,600,000 |
| hex_encode_1k | 1,034 | 640,000 |
| split_join_100 | 2,022 | 320,000 |
| to_upper_1k | 68 | 8,000,000 |
| map_insert_get_1k | 20,010 | 32,000 |
| list_sort_1k | 5,724 | 160,000 |
| regex_find_all_1k | 73,800 | 12,800 |
| regex_find_all_sparse_64k | 18,513 | 32,000 |
| json_parse_1k | 39,046 | 16,000 |
| chacha20poly1305_seal_64k | 87,048 | 8,000 |
| aes256gcm_seal_64k | 458,523 | 1,600 |
| aes256_ctr_64k | 318,246 | 1,600 |
| x25519_shared | 55,415 | 16,000 |
| ed25519_sign_64_bytes | 18,036 | 32,000 |
| ed25519_verify_64_bytes | 62,123 | 16,000 |
| zstd_decompress_1m | 1,391,551 | 512 |
| zstd_compress_1m_level_1 | 10,600,345 | 64 |
| zstd_compress_1m_level_3 | 8,937,946 | 64 |
| lz4_decompress_1m | 1,009,645 | 640 |
| lz4_compress_1m | 5,127,132 | 160 |
| xz_decompress_1m | 8,222,503 | 64 |
| bzip2_decompress_1m | 10,976,152 | 64 |
| xxh64_1m | 39,465 | 16,000 |
| tar_write_read_1m | 1,085,782 | 640 |
| zip_write_read_1m | 18,095,911 | 32 |

## 2026-11-27, compile time: fast builds and parallel units

`cc -O2` was nearly all of a build. A build is now fast (`-fast`, the
default of `run` and `test`: the C at `-O0`) or release (`-O`, the
default of `build`: `-O2`), and the units of a build, the runtime with
them, are compiled side by side, `-j` at a time (SPEC §10).

Machine: AMD Ryzen AI MAX+ 395 (16 cores, 32 threads), 125 GiB, Arch
Linux (kernel 7.2), gcc 16.2.1 as `cc`, load average 1 to 2 from other
work. `deox build` end to end, best of 5, in seconds. Cold is an
empty cache, the runtime included; edit is the main package changed
(one string literal) with everything else cached, the loop of editing
and running; no-op is the same sources again.

| | program | before (`-O2`, one at a time) | fast `-O1`, one at a time | fast `-O0`, one at a time | fast `-O0`, side by side | `-O2`, side by side |
|---|---|---:|---:|---:|---:|---:|
| cold | wordcount | 3.31 | 1.92 | 0.89 | 0.38 | 1.74 |
| | lisp | 3.25 | 1.82 | 0.78 | 0.37 | 1.74 |
| | kv | 5.14 | 2.91 | 1.34 | 0.40 | 1.77 |
| | mk | 6.34 | 3.63 | 1.67 | 0.42 | 1.79 |
| edit | wordcount | 0.24 | 0.18 | 0.12 | 0.12 | 0.23 |
| | lisp | 0.78 | 0.41 | 0.19 | 0.19 | 0.77 |
| | kv | 0.84 | 0.43 | 0.21 | 0.21 | 0.84 |
| | mk | 1.16 | 0.62 | 0.28 | 0.28 | 1.16 |
| no-op | all four | 0.04–0.06 | 0.04–0.07 | 0.04–0.06 | 0.04–0.06 | 0.04–0.07 |

A cold build is now 8 to 15 times faster in fast mode. At `-O2` side by
side it is 1.7 to 1.8 s whatever the program, which is the runtime
compiled at `-O2` alone (1.7 s): the units finish while it runs. A
cold build is rare, though, since the runtime is compiled once per
compiler and flags. An edit build recompiles one unit and links, so
running units side by side gains nothing there; `-O0` makes it 2 to 4
times faster than before. `-O0` compiles in half the time `-O1` takes.

tcc was not measured: it could not be installed on this machine, and
it would not have built anything. `deox.h` and the generated range checks
use `__int128`, which tcc lacks, so a fast build that finds tcc falls
back to `cc -O0` with a line saying why.

What `-O0` costs is the program's speed, which matters to `deox
test`, which runs what it builds. With each std package's tests built
and run one package at a time, `-O0` against the `-O1` that test used
before is faster for 59 of the 82 packages (median 0.71×, http 6.4 s
against 9.1), and slower for those that compute: bigint 20.9 s against
6.0, sha512 3.9 against 1.1, argon2 3.9 against 1.5. The whole tree
with 32 packages at a time, where compiling is spread over the
processors and the slowest package is the length of the run, takes
24 s against 13. `-O` builds those at `-O2`.

Where the time of a build goes, from a `cc` that logs its runs: the
compiler and the linker against the rest, which is the front end
(parse, check, generate) and the driver's hashing and file writing.
Edit builds:

| | wordcount | lisp | kv | mk |
|---|---:|---:|---:|---:|
| before | 46 of 238 ms (19%) | 47 of 781 (6%) | 56 of 837 (7%) | 64 of 1161 (6%) |
| fast `-O0`, side by side | 42 of 125 (34%) | 40 of 187 (21%) | 55 of 212 (26%) | 48 of 278 (17%) |
| no-op, fast | 35 of 41 (85%) | 39 of 44 | 54 of 60 | 50 of 56 (89%) |

`deox check` alone is 24 ms of wordcount and 35 of mk, and `deox
emit` 31 and 48, so checking is three quarters of the front end and
generating the rest. A hello world checks in 4 ms, prelude included:
nearly all the checking is of the imported packages, which are the
same from one build to the next. One more cost turned up: every build
for Linux on glibc runs the preprocessor once (5 ms) to learn that the
C library is glibc, and fast builds ran it twice until 3ab7098.

### What a front-end cache would take

The front end is a fifth to a third of a fast edit build and nearly
all of a no-op one, so caching it is worth weighing. The object cache
is keyed on the generated C, so today every build parses, checks and
generates every package. SPEC §8.7 keys a package by its sources, the
target and the hashes of its imports, and that key would do for two
caches of different cost.

- **The generated C of a package, by that key.** A package's unit is
  already the same text in every program that imports it: of
  wordcount's six units, the five that are not main are the same bytes
  in mk's build. The key would also need the generator's options:
  debug, cover and its mode, profile, backend, test, and the
  compiler's version. With it, generating an unchanged package is
  skipped, a quarter of the front end at most (13 of mk's 48 ms). But
  the generator reads the checked tree, so this cache saves nothing
  unless checking is skipped too.
- **The checked package itself.** This is the larger part, and the
  hard one. A package that imports another needs, from it, its
  exported names and their types, the methods of its types, the
  ownership modes of its parameters, its constants and its interface
  sets. Because generic instantiations are compiled where they are
  used (§8.7), it also needs the bodies of its generic functions and
  types, which the importing unit instantiates from the tree. So the
  cache needs a serialised form of `types.Package` with those bodies,
  what Go calls export data: a reader and writer for every type and
  declaration the checker has, versioned with the compiler, and the
  checker would have to check against imported types it did not
  build. That is a new format and a second way into the checker, a
  larger piece of work than steps 1 and 2 together. It saves at most
  the checking of the imports, about 30 ms of mk's 48.

Together they would bring an edit build of mk from 278 ms to about
235, 15% faster, and a no-op build from 56 to about 15. Doing neither
for now is right: the edit loop is bound by the one unit cc compiles,
86 ms for wordcount's main and 200 for mk's. Two cheaper things come
first. One is remembering the glibc probe per compiler (5 ms of every
build). The other is a resident checker, which `deox lsp` already
is, to hand `run` its checked packages without a format on disk.

## 2026-11-27, the LLVM backend's leaves are internal, and its short loops unrolled

The C backend has made the main package's leaves static since
0440380, so that clang inlines n-body's advance into its one caller;
the IR kept external linkage for every function, and advance stayed
out of line there. Every IR function has a C thunk, for the generated
C that calls it, and the thunk names it. A leaf whose thunk no C calls
now loses the thunk and is `internal` to the IR unit. On this machine
(32-core x86-64 Linux, AMD clang 22, gcc 16.2), `perf stat` cycles of
nbody 5000000:

| | cycles |
|---|---:|
| LLVM backend, before | 943 M |
| LLVM backend, now | 746 M |
| C backend, clang | 814 M |
| C backend, gcc | 975 M |
| C, `gcc -O2` | 991 M |

The loops the C backend marks DX_UNROLL_FULL now carry
`llvm.loop.unroll.full` in the IR, up to 16 trips: Keccak's 24 rounds
unrolled in full were 1.31 times slower than the loop clang unrolls by
its own measure. Against the same compiler without the metadata, two
runs of `bench/micro` each: ed25519 sign 0.86, BLAKE3 0.93 to 0.96,
scrypt 0.94; the rest within the 5% the two baseline runs differ by,
but for hex_encode_1k at 1.10, which has no such loop.

The 2026-11-24 note that nbody's C backend build ran 1.9 times slower
since 0623581 no longer holds here: with gcc it is 10% slower than the
compiler before that commit (975 M against 882 M), and the cause is
gcc's, not the pointer temporaries the commit writes: inlined into
main, gcc no longer vectorizes advance, and marked noinline by hand
the same C runs in 894 M. With clang the build beats the C program.

Two things tried on zstd's sequence executor were measured and left
out. Decoding eight sequences ahead of executing them, with a prefetch
of each match's source when it is decoded, was 10% slower on
executables and 20% on text: L1 misses were the same with and without
the prefetch, the executor runs at 3.9 instructions a cycle, and what
it costs is instructions, not loads. Wrapping additions in place of
the checked ones on the bit fields gained 1%.

BLAKE3 with clang as the C compiler, 336 µs against gcc's 135 in the
2026-11-19 entry, which was not looked into, is level with gcc here:
53.9 µs for 64 KiB against 52.2.

## 2026-11-27, operands that run no code are not pinned

Since d0418ee the C backend computed an operand into a temporary
whenever the operand after it was anything but a variable or a field,
so `zr * zr - zi * zi + cr` was three statements. The order of two
operands can be told only when one of them runs code, which may
change what the other reads or happen before the other's panic, or
when both may trap, as the first panic is the one reported. Two that
run no code (built-in arithmetic, comparisons, an element of an
array, a slice or a string) of which one at most may trap are now
left as C computes them. A new program, `ordertraps.dx`, ends in
`xs[j] + 10 / zero` and is held by the order test to one panic under
gcc and clang at -O0 and -O2; with the trap half of the rule taken
out they report two.

What it changes is the C, not the time, as the 2026-11-24 entry
foresaw: mandelbrot's inner loop is the two lines it is in the
source, its temporaries 2 where they were 7, nbody's 24 where they
were 57. C backend, best of five, alternated, ms:

| | before | after |
|---|---:|---:|
| binarytrees | 2320.6 | 2323.8 |
| nbody | 197.1 | 197.1 |
| mandelbrot | 166.4 | 164.1 |
| sieve | 130.1 | 130.9 |
| hashmap | 225.8 | 220.4 |
| strings | 245.0 | 240.9 |
| dispatch | 128.9 | 127.3 |

hashmap is from a second pass of nine; the first had it 2.7% the
other way, and its own baseline moved by a tenth between the two.

## 2026-11-27, zstd decodes the four Huffman streams together

A literals section of four streams was decoded one stream after the
other, each a chain of a table load, a shift and the next load that
waits on it. The four are now decoded together, two symbols of each
in turn while all have the bytes for it, so that the four chains
overlap; streams two to four are gathered beside the output and
appended, and each stream's end goes through the one-stream code as
before. 64 MiB, compressed by `zstd` 1.5.7 with `--check`, decoded in
memory, the checksum verified; MB/s, best of 5, on the 32-core x86-64
Linux machine of the entries above, against `zstd -b` there:

| | C backend before | after | LLVM backend before | after | `zstd -b` |
|---|---:|---:|---:|---:|---:|
| Go's source, level 1 | 900 | 1012 | 679 | 759 | |
| Go's source, level 3 | 994 | 1036 | 731 | 760 | 2533 |
| `/usr/bin`'s executables, level 1 | 514 | 663 | 430 | 564 | |
| `/usr/bin`'s executables, level 3 | 552 | 650 | 449 | 532 | 1606 |

On executables the Huffman decoder went from 37% of the time to 27%.
What is left is the sequence decoder, `run`: 55% on executables and
75% on text, of which the largest single part is the 16-byte copy of
a match, reading back what was written, and the rest the loop's own
state, more than the registers hold. Decoding the sequences of a
block ahead of executing them, as the reference's long-offset decoder
does, would let the copies' loads be issued early; that is a larger
change than this one. `List.filled` in place of the pushes that build
an FSE table was tried and is slower, 628 MB/s on executables against
653.

## 2026-11-27, the regex machine skips to where a match can start

The Pike VM began a thread at every position of the text, matches or
none: 33 ns a byte to find nothing. A Regex now knows at compile time
where a match can start, the bytes every match begins with (`error: `
in `error: \d+`, found with `strings.index`, whose first-byte search
is `memchr`) or failing that which bytes one can begin with (a table
of 256), and while no thread is in flight both `find_all` and
`is_match` skip to the next such place. A pattern that can match the
empty string, or reaches `^`, `$` or `.` before its first byte, tries
every position as before. A test runs eighteen patterns on fourteen
texts from every offset with the filter and without, and finds the
same matches and groups.

64 KiB of prose with a match every 8 KiB, 32-core x86-64 Linux, gcc
16 and clang 22, ns per search, best of 5:

| | backend | find_all before | after | is_match before | after |
|---|---|---:|---:|---:|---:|
| `error: \d+`, a prefix | C | 2 198 017 | 7 857 | 158 663 | 758 |
| | LLVM | 2 058 807 | 7 249 | 117 928 | 679 |
| `\d+-\d+`, a first byte | C | 2 453 366 | 19 149 | 195 182 | 2 075 |
| | LLVM | 1 997 416 | 18 151 | 109 513 | 1 968 |
| `[a-z]+[0-9]+` on `bench/micro`'s words, dense | C | 113 041 | 106 979 | | |
| | LLVM | 89 606 | 85 262 | | |

The dense row is where every word starts a match and only the spaces
are skipped; what it costs is the machine, `add` and `step`, which
the filter does not touch. `bench/micro` has the sparse case as
`regex_find_all_sparse_64k`.

## 2026-11-26, the LLVM backend open-codes List.get and List.pop

The LLVM backend reached `List.get` and `List.pop` through their C
bridges: a call, and the whole `Option` copied out through a pointer,
for every element a loop reads. A profile of the regex workload under
it had 53% in the bridge of `List[Inst].get` and 6% in that of `pop`.
Both are open-coded now, as `push` and `len` were: a bounds check or
a test for empty, the element copied into the `Some` (a borrow for
`get`, moved out for `pop`), and the `Option` in a slot the optimiser
takes apart. Measured against 0440380 on a 32-core x86-64 Linux
machine, near idle, AMD's clang 22 for the IR and gcc 16 for the C,
`deox test -bench -backend=llvm bench/micro`, ns/op, best of two
runs of the whole set:

| | before | after | |
|---|---:|---:|---:|
| `regex_find_all_1k` | 219 569 | 87 730 | 0.40x |
| `map_insert_get_1k` | 45 397 | 29 478 | 0.65x |
| `bcrypt_cost_8` | 13 425 236 | 9 932 091 | 0.74x |
| `json_parse_1k` | 33 284 | 31 160 | 0.94x |

The other 36 are within 1% either way, but for argon2id with four
lanes, whose own runs before the change spread from 580 to 813 µs,
and the decompressors, which read 2 to 4% slower in one run of the
set and level with the old build when the two are alternated, best
of four. Seven programs of the suite, all but wordcount and tasks,
are unchanged under the LLVM backend, best of three, alternated
where a first pass differed. On the regex workload the LLVM backend now runs in 88 µs
where the C backend, under gcc, takes 113: it was twice that.

Writing a test for the two found that an owned `Option[ref T]` result
of a call, the shape `pop` of a list of handles returns, failed to
compile under the LLVM backend: the slot it was kept in for its drop
was a plain alloca, which the panic handler, a function of its own
over the frame, cannot name. It is a slot of the frame now, as an
owned handle in a variable is.

## 2026-11-19, bulk bytes: one buffer, word loads, positioned reads

The decoders, ciphers and archives were written against a library that
moved one byte at a time: a strbuf could not copy from itself, a word
was four or eight checked byte loads, `into_string` copied the builder,
and a file could not be read at an offset. Measured against the commit
before the change (`f3bd940`), C backend, same 4-core x86-64 Linux VM,
gcc 13, `-O2`.

Three other jobs were running on the machine (load average 8 on four
cores), so every figure is the best of five to seven runs in one
process, the two builds were run one after the other, and a second
pass moved single figures by up to 20%. Read the ratios, not the last
digit.

Decompression of 64 MiB, in memory, a fresh output each run (so every
run pays for 64 MiB of new pages, about 29 ms here), content checksum
verified. `text` is Go's source tree, `bin` executables.

| | before, MB/s | after, MB/s | | reference, in memory | reference, command |
|---|---:|---:|---:|---:|---:|
| lz4 -1 frame, text | 223 | 634 | 2.8x | `lz4 -b`: 2597 | `lz4 -dc`: 480 to 820 |
| lz4 -1 frame, bin | 213 | 605 | 2.8x | 2537 | 890 |
| lz4 -1, no content checksum, text | 232 | 708 | 3.1x | | |
| zstd -1, text | 178 | 349 | 2.0x | `zstd -b`: 1250 | |
| zstd -3, text | 178 | 366 | 2.1x | 1114 | `zstd -dc`: 730 to 880 |
| zstd -19, text | 192 | 383 | 2.0x | | |
| zstd -1, bin | 148 | 240 | 1.6x | 865 | |
| zstd -3, bin | 136 | 246 | 1.8x | 750 | 660 |
| inflate, level 6, 8 MiB of text | 235 | 381 | 1.6x | | `gzip -dc`: 174 |
| xz -6, text (unchanged) | 64 | 66 | | | `xz -dc`: 99 to 116 |

zstd is now at three times the reference's in-memory figure (2.8 to
3.6), where it was six; lz4 is at four times `lz4 -b`, where it was
twelve. `lz4 -b` decodes into a buffer it keeps and verifies no
checksum: of the 100 ms a run of ours takes on text, about 29 are page
faults on the new output and 17 the XXH32 pass, which leaves the
decoder itself at about 1200 MB/s, half the reference. Against the
commands, which allocate and verify as we do, lz4 is within a factor
of 1.5 and zstd of 2.7. What remains in zstd, on binaries, is the
sequence decoder (54% of the time) and one Huffman stream at a time
where the reference interleaves four (27%). xz and bzip2 were measured and left alone: the
range decoder and the inverse transform are their cost, not the copies.

The rest:

| | before | after | |
|---|---:|---:|---:|
| XXH64, 64 MiB | 2180 MB/s | 5230 MB/s | 2.4x |
| XXH32, 64 MiB | 2150 MB/s | 4180 MB/s | 1.9x |
| ChaCha20, 16 MiB | 142 MB/s | 439 MB/s | 3.1x |
| ChaCha20-Poly1305 seal, 16 MiB | 102 MB/s | 251 MB/s | 2.5x |
| AES-256-CTR, 16 MiB | 63 MB/s | 93 MB/s | 1.5x |
| AES-256-GCM seal, 16 MiB | 45 MB/s | 62 MB/s | 1.4x |
| SHAKE256 output, 16 MiB | 168 MB/s | 249 MB/s | 1.5x |
| BLAKE3 output, 16 MiB | 255 MB/s | 491 MB/s | 1.9x |
| lz4 compression, text | 99 MB/s | 258 MB/s | 2.6x |
| lz4 compression, bin | 83 MB/s | 144 MB/s | 1.7x |
| zstd compression level 3, text | 52 MB/s | 73 MB/s | 1.4x |
| deflate level 6, 8 MiB of text | 18.1 MB/s | 19.9 MB/s | |
| a zip of 1000 members of 1 KiB | 120 ms | 57 ms | 2.1x |
| a Deflater made and used for 16 bytes | 68 µs | 14 µs | 4.8x |
| `zip.open` of a 128 MiB archive and one small member, peak memory | 133.5 MiB | 2.6 MiB | |

Compressed output is byte for byte what it was at every level tried
(lz4, zstd 3, deflate 1, 6 and 9, whole and in pieces).

The XXH figures before are with the constants copied into locals by
hand, as the source then had them. With the package-level constants
written where they are used, the commit before read 2100 MB/s for both
sums and the constants change alone 2270, a difference inside the
noise: the gain the earlier report described, 900 to 1400 MB/s, was
not reproduced on this machine, where gcc kept the two loads out of
the loop either way. The word loads are what moved the sums.

Where the time went in a strbuf: a store through its `char *` may
alias the builder itself, so the C compiler reloaded pointer, length
and capacity after every byte. `copy_within` and `push` reload them
once per match or run, and copy sixteen bytes at a time: a push of 32
bytes or fewer and a match at a distance of 8 or more are fixed-size
copies done inline, inside the capacity of the builder and, for the
source of a push, inside the buffer its string shares.

## 2026-11-19, what a call costs: leaves, large borrows, helpers

Four changes to generated code, measured together against the commit
before them (`bd7a940`): a leaf function goes without a stack check; a
borrowed parameter of more than 32 bytes is passed by address; an index
the source proves in range is not checked; and a function that is one
expression weighs nothing of its own when a loop is considered for
unrolling. `@inline` and `@cold` now reach the C compiler as well.

Same 4-core x86-64 Linux VM as below, gcc 13 and clang 18, `-O2`.
Instructions are counted under `valgrind --tool=cachegrind` with one
worker, per operation as the difference between two run lengths, which
cancels the setup. Time is the best of fourteen such differences and is
there to show direction only: other work was running on the machine,
and a benchmark whose instruction count did not move by one in a
thousand still read 10 to 15% either way between runs (SHA-256 in the
C backend read 290 to 302 µs before and 278 to 285 µs after in three
alternating rounds, against the 236 and 261 of the table). A count for
`json`, `Map` and `hashmap` moves by a few percent from run to run on
its own, since the tables are keyed per process.

| operation | C backend, instructions | | LLVM backend, instructions | | C backend, µs | LLVM backend, µs |
|---|---:|---:|---:|---:|---:|---:|
| SHA-256, 64 KiB | 3,901,582 → 3,927,168 | +1% | 3,719,712 → 3,817,447 | +3% | 235.6 → 261.1 | 222.1 → 254.8 |
| SHA-512, 64 KiB | 2,770,655 → 2,786,162 | +1% | 2,500,283 → 2,587,378 | +3% | 176.1 → 177.9 | 158.6 → 137.2 |
| SHA3-256, 64 KiB | 3,844,808 → 3,844,308 | -0% | 3,439,453 → 3,347,310 | -3% | 239.2 → 253.8 | 206.9 → 207.7 |
| BLAKE3, 64 KiB | 1,995,580 → 1,892,366 | -5% | 2,829,298 → 2,710,793 | -4% | 310.1 → 147.6 | 171.1 → 150.0 |
| BLAKE2b, 64 KiB | 1,300,363 → 1,374,036 | +6% | 985,883 → 1,053,590 | +7% | 144.6 → 106.8 | 88.0 → 77.8 |
| MD5, 64 KiB | 1,064,689 → 1,060,554 | -0% | 852,008 → 852,080 | +0% | 145.9 → 128.6 | 140.9 → 126.9 |
| ChaCha20-Poly1305 seal, 64 KiB | 4,555,048 → 4,278,376 | -6% | 5,040,212 → 4,889,295 | -3% | 474.6 → 540.3 | 411.7 → 436.9 |
| AES-256-GCM seal, 64 KiB | 18,609,537 → 13,535,862 | -27% | 15,284,762 → 13,249,226 | -13% | 1508.8 → 711.3 | 990.4 → 1113.0 |
| AES-256-CTR, 64 KiB | 13,025,676 → 9,672,881 | -26% | 11,037,690 → 9,653,960 | -13% | 973.1 → 624.8 | 745.1 → 536.7 |
| X25519 shared secret | 1,045,061 → 594,718 | -43% | 832,825 → 627,539 | -25% | 83.3 → 49.6 | 80.4 → 49.8 |
| Ed25519 sign | 420,169 → 278,087 | -34% | 411,921 → 351,186 | -15% | 32.5 → 22.4 | 34.7 → 26.1 |
| Ed25519 verify | 1,423,324 → 856,256 | -40% | 1,170,886 → 937,846 | -20% | 112.6 → 77.7 | 82.0 → 66.0 |
| Argon2id, 1 MiB, 3 passes | 37,436,401 → 37,392,935 | -0% | 35,930,246 → 36,758,722 | +2% | 2275.2 → 2225.9 | 2187.8 → 2396.0 |
| json parse, 1 KiB | 432,815 → 408,438 | -6% | 440,017 → 423,474 | -4% | 65.0 → 63.4 | 57.9 → 58.9 |
| Map insert and get, 1000 keys | 601,936 → 576,024 | -4% | 650,604 → 652,954 | +0% | 96.8 → 93.2 | 144.1 → 138.7 |
| List sort, 1000 | 181,831 → 181,831 | +0% | 322,605 → 322,605 | +0% | 13.0 → 14.9 | 38.8 → 37.5 |
| regex find_all, 1 KiB | 3,232,783 → 3,148,009 | -3% | 3,612,265 → 3,612,305 | +0% | 267.8 → 266.4 | 574.5 → 520.5 |
| hex encode, 1 KiB | 37,047 → 37,042 | -0% | 58,543 → 54,452 | -7% |  |  |

The public-key code gained most, 25 to 43%: field arithmetic is made
of small functions on five-word values, each of which paid a compare
and a branch on entry and was copied in and out. AES gained from the
key schedule, 968 bytes, no longer being copied at each block. BLAKE3
at `-O2` with gcc was 1.9 times slower than at `-O1` (334 µs against
201 on the generated C of the commit before); taking the stack check
out of its six leaf functions alone, by hand in that C, gave 135 µs at
`-O2` and 149 at `-O1`. Inlined into the rounds, each copy of `mix`
carried its own check, whose cold path is a call written in assembly,
and gcc kept the sixteen state words in memory around it. With clang
as the C compiler BLAKE3 is still at 336 µs, which was not looked
into. BLAKE2b executes 6% more instructions in less time: the array of
sixteen message words built for each call was placed straight in the
outgoing arguments and is now built once and pointed at.

| program | C backend, instructions | | LLVM backend, instructions | |
|---|---:|---:|---:|---:|
| `binarytrees` 13 | 422,927,826 → 422,927,854 | +0% | 420,283,249 → 420,284,506 | +0% |
| `nbody` 200000 | 90,843,290 → 90,842,809 | -0% | 102,205,770 → 102,204,217 | -0% |
| `mandelbrot` 300 | 39,485,724 → 39,485,073 | -0% | 36,162,151 → 36,162,193 | +0% |
| `sieve` 3000000 | 101,640,800 → 101,642,085 | +0% | 121,076,113 → 121,076,150 | +0% |
| `hashmap` 200000 | 100,476,962 → 100,748,331 | +0% | 115,008,767 → 115,024,500 | +0% |
| `strings` 200000 | 755,887,349 → 755,575,399 | -0% | 840,980,107 → 840,980,145 | +0% |
| `dispatch` 100000 | 98,457,473 → 85,792,458 | -13% | 136,929,012 → 129,928,637 | -5% |
| `lisp` | 387,649,794 → 389,262,401 | +0% | 392,737,860 → 392,618,410 | -0% |
| `lru` | 415,239 → 413,630 | -0% | 418,044 → 416,405 | -0% |


The programs do not move, but for `dispatch`, whose methods are
leaves. Bounds checks: the C of the micro benchmark program held 1371
and holds 354. gcc had removed every one of those already at `-O2`,
so the count of instructions in the C backend did not change with
that; in the LLVM backend it moved by -4% to +7% as the loop passes
chose differently.

Whether the plain form now costs what the hand-tuned one does was
measured on the SHA-256 that `std/crypto/sha256` was before its rounds were
written out (`c290dbb^`), with its `add` and `rotr` helpers, against
the same file with every call of them expanded by hand, 64 KiB per
operation:

| | with helpers | written out | ratio |
|---|---:|---:|---:|
| C backend, before | 20,541,205 instr., 1495 µs | 4,717,255 instr., 308 µs | 4.35 |
| C backend, after | 4,473,299 instr., 285 µs | 4,479,448 instr., 288 µs | 1.00 |
| LLVM backend, before | 8,449,590 instr., 500 µs | 5,159,211 instr., 354 µs | 1.64 |
| LLVM backend, after | 5,060,942 instr., 367 µs | 5,061,227 instr., 381 µs | 1.00 |

Leaf checks alone brought the C backend to 1.41: the helpers were
inlined, but the loop of 64 rounds was no longer unrolled, each call
of a one-line function having counted as three statements against the
unrolling budget. With that weighed as the expression it is, the two
forms compile to the same code.

Cold builds, a fresh cache each time, best of three, and the size of the
binary: `examples/lisp.dx` 3.84 s before and 3.92 s after in the C
backend (238 and 234 KiB), 2.81 and 2.74 s in the LLVM backend;
`examples/kv.dx` 6.53 and 6.33 s (354 and 342 KiB); the micro benchmark
program, most of the library, 21.6 and 20.1 s (1105 and 1017 KiB).
`go test ./internal/testrun`, every package's tests, 85.7 s before and
88.7 s after, with two packages' worth of tests added.

## 2026-11-24, nbody and mandelbrot: linkage and fused multiply-add

The two slowdowns of the table below, bisected to 0623581 and d0418ee,
were neither of them the operand temporaries those commits emit. The
generated C of nbody as of 3cc8d75, compiled by hand as one unit, runs
in 150 ms; the driver's build of the same C in 230. Separate
compilation (4a5655b) gives every plain function external linkage, and
clang inlines a function the size of `advance` into its one caller
only when it is static: inlined into main's loop, the five bodies stay
in registers between steps. 0623581 merely tipped the inline cost over
the edge. The main package is imported by nothing, so its leaves, the
plain functions that call nothing with a body of its own and touch no
channel, are static now, under the same names (SPEC §8.1): a leaf can
never be the frame a task is parked in, and is where inlining pays.
Every other function, and every function of a `-profile` build, keeps
external linkage, so that a release trace, a task dump and an exact
profile name them; static for all of them, gcc folded whole programs
into main. A release build's CPU or heap profile puts an inlined
leaf's time under its caller, as the LLVM backend's always has.

| | ms, best of 3 |
|---|---:|
| nbody, C backend, 3cc8d75 | 237.0 |
| nbody, C backend, now | 158.9 |
| C | 163.4 |

mandelbrot stays at 136 ms against C's 112, by design: since b93afcd
every build passes `-ffp-contract=off`, so `a*b + c` is two roundings
on every target and in both backends (SPEC §4.3), where the C program
fuses them. Under that flag the temporaries d0418ee emits cost nothing
(0.53 s against 0.54 at 4000); they cost 20% only while contraction
was allowed, since clang fuses within one statement and the split
spread the product and the sum over two. The other rows of the suite
are unchanged by the linkage: no other program has a hot function of
its own called from one place.

## 2026-11-24, the suite against the other languages, and regex

`python3 bench/suite.py --runs 3` on this Mac (M4 Pro, Apple clang 21,
rustc 1.92, go 1.26.10), at dd33846. Run time in ms, best of 3; the
2026-11-18 column is that day's table, best of 5 on the same machine.

| benchmark | C | Rust | Go | C backend, 11-18 | C backend | LLVM backend | C backend / C |
|---|---:|---:|---:|---:|---:|---:|---:|
| wordcount | 33.2 | 63.1 | 104.1 | 47.3 | 44.5 | 54.5 | 1.34× |
| binarytrees | 965.3 | 1114.5 | 803.5 | 1116.1 | 1114.3 | 1166.1 | 1.15× |
| nbody | 163.2 | 116.5 | 168.5 | 124.8 | 237.0 | 162.7 | 1.45× |
| mandelbrot | 110.6 | 175.3 | 127.9 | 114.1 | 135.7 | 129.1 | 1.23× |
| sieve | 157.6 | 170.9 | 165.1 | 181.4 | 163.7 | 189.5 | 1.04× |
| hashmap | 184.5 | 218.7 | 252.5 | 147.2 | 160.4 | 173.3 | 0.87× |
| strings | 797.9 | 232.0 | 452.1 | 272.5 | 276.8 | 374.5 | 0.35× |
| dispatch | 98.5 | 46.8 | 164.0 | 86.8 | 74.9 | 94.2 | 0.76× |

tasks: 19 ms of ping-pong (Go 32, Rust 777, C 992) and 344 ms of storm
(Go 68, Rust 650, C 28 100), as before within the storm's noise.
hashmap pays the keyed hash its 9%, as measured on 2026-11-19.

Two programs are slower than on 2026-11-18, both from the C backend
and neither from this week's work: nbody 125 to 237 ms, 1.9 times, and
mandelbrot 114 to 136. Bisected with the driver built at each commit
and the program timed, nbody turns at 0623581 (a change beside a
borrow: `x[i] op= r` is now a pointer temporary written through, where
it was the place itself) and mandelbrot at d0418ee (left-to-right
evaluation: an operand is computed into an `__auto_type` temporary
when a later operand could change what it reads, and `a && b` becomes
a flag set in two statements). Both are correctness fixes; what they
cost is the C compiler's view of a loop of pure arithmetic, which the
LLVM backend, unaffected, now runs faster on both. The temporaries
are not needed where no later operand changes anything, which is the
whole of both inner loops; that is the next piece of work.

The regex micro-benchmark against other engines, same workload (200
matches of `[a-z]+[0-9]+` in 1.4 KB, `find_all`), ns per pass, best
of 3, sources in the session's scratch and not kept:

| engine | ns/op |
|---|---:|
| Rust `regex` 1 | 1 900 |
| C, PCRE2 10 (no JIT) | 5 900 |
| Go `regexp` | 19 000 |
| deox `regex`, C backend | 56 000 |
| C, libc POSIX `regexec` | 85 000 |
| deox `regex`, LLVM backend | 108 000 |
| deox `regex` before today | 187 000 |

Rust and PCRE2 find the literal class with vector instructions and
run a DFA or a backtracker on the rest; Go runs a one-pass NFA. Ours
is a Pike VM in the language itself, interpreting one instruction per
thread per byte, 3 times Go. The LLVM backend takes twice the C
backend's time on it: `List.get` and `push` are reached through the C
bridges, a call each where the C backend inlines them, 28% of its
profile.

## 2026-11-24, the regex machine allocates nothing per step

`bench/micro`'s `regex_find_all_1k`, 200 matches of `[a-z]+[0-9]+` in
1.4 KB, took 190 µs since it was written. The Pike VM gave every
thread a capture list of its own, copied when the thread was made:
three threads a byte, so three allocations and three frees a byte,
57% of the profile in malloc and free. The captures of the threads of
a step now lie end to end in one list the thread names its place in,
and the sets a Save makes on the way in another; both are cleared and
refilled in the storage they have. Then `find_all`, which built the
two thread lists anew for each of its 200 searches, keeps one pair
over all of them, with the step count going on so that `seen` is never
reset. On this Mac (M4 Pro), the benchmark's own loop standalone:

| | ns/op |
|---|---:|
| as of 6598f1d | 187 000 |
| one list of captures | 90 000 |
| and the thread lists kept over find_all | 57 000 |

`bench/micro` itself: `regex_find_all_1k` 196 µs to 53 µs. What
remains is the machine: `add` following the empty transitions and the
threads waiting on each byte, a quarter each. The behaviour is the
same, and a new test checks that `find_all` finds what repeated
`find_from` finds, groups and empty matches included.

## 2026-11-23, short keys

The keyed hash (next section) cost `bench/micro`'s `map_insert_get_1k`
more than the rounds account for: 16.2 µs on 2026-11-18, 31.3 µs on
2026-11-20, for 1 000 inserts and 1 000 lookups of keys five and six
bytes long. A profile put 26% of the time in the string hash and 18%
in memmove. The last block of a SipHash message is under eight bytes,
and a memcpy of a length known only at run time is a call into libc
(`___memcpy_chk` on macOS), one per key hashed, which also had the hash
save five registers around it. The tail is now read by a switch over
its bytes, and the hash is a leaf. Then `dx_str_eq`, which the probe
calls on each candidate: a memcmp call per compare, 34% of what was
left. Up to 16 bytes are now compared in place, a word at a time.

On this Mac (M4 Pro), a standalone copy of the benchmark, same
program, three runs each:

| | ns/op |
|---|---:|
| as of 60e40a0 | 27 500 |
| tail read without memcpy | 21 100 |
| and strings compared in place | 19 700 |

`bench/micro` itself: `map_insert_get_1k` 31.3 µs to 19.6 µs,
`json_parse_1k` 26.2 µs to 24.1 µs. What remains over 2026-11-18 is
the rounds of SipHash-1-3, a third of the profile, which short keys
pay for the key. The 500 000 `key-N` loop below, formatting its keys
each time, goes from 475 to 460 ms. TestHashFlood passes as before:
the message hashed is the same, read differently.

## 2026-11-19, a keyed hash for Map and Set

The tables hashed with FNV-1a and no key, byte by byte, integers
included, and probe linearly: keys chosen to share their low hash bits
made n inserts cost n squared, 20 000 names in a JSON object taking
3.2 s to parse. The hash is keyed now, per process (SPEC §8.2). Three
ways to do it were measured on `bench/hashmap` (2 000 000 integer
keys inserted, found and missed, then 250 000 short strings), same
4-core x86-64 Linux VM as below: wall time in ms, best of 7, and
instructions under cachegrind with one worker for 200 000 keys.

| hash | C backend, ms | LLVM backend, ms | instructions, C | LLVM |
|---|---:|---:|---:|---:|
| FNV-1a, no key (before) | 454.1 | 493.9 | 145 102 080 | 155 162 895 |
| SipHash-1-3 for every key | 617.4 | 597.3 | 181 071 136 | 197 547 508 |
| multiply-add-shift for one word, SipHash-1-3 for the rest (kept) | 296.8 | 349.2 | 94 759 692 | 104 238 096 |

SipHash-1-3 for an integer is five rounds, about ninety instructions
where FNV's eight multiplications were twenty-four: 25% more
instructions and 36% more time over the whole benchmark. An integer,
and any other key that is one word, was hashed instead by the high half
of a·x + b in 128 bits: two multiplications, 35% fewer instructions
than the unkeyed hash had. That one did not last: it keeps a
progression of keys a progression of hashes, and under about one
secret in a hundred such keys fell in runs of slots and cost 20 to 70
times as much. The word hash is now two folded multiplications (the
128-bit product's halves XORed, twice), still two multiplications;
600 random secrets showed no progression above 3 times the cost of
random keys. The benchmark itself pays for it, 311 ms to 431 ms on the
C backend: its keys are consecutive integers, which the first hash
laid in consecutive slots, and a hash that scatters them misses the
cache as any real hash does. One folded round was no faster (418 ms)
and still had outliers of 10 to 27 times.

Strings pay for the key. Three loops outside the suite, 500 000 keys
inserted and each found four times, best of 3:

| keys | before, ms | after, ms |
|---|---:|---:|
| `key-N`, ten bytes | 669 | 759 |
| a 52-byte path and a number | 158 | 124 |
| `(int, int)` | 166 | 149 |

A long string gains, eight bytes a round against one byte a
multiplication. A short one loses 13%, and not to the rounds: the
loop's instruction count rises 5%, and the rest is that FNV sent
`key-1`, `key-2`, ... to slots a regular stride apart, which a
prefetcher follows, and a keyed hash sends them anywhere in a table
larger than the cache, as it would any keys that are not consecutive.

The flood itself, `json.parse` of 20 000 keys chosen to collide under
the old hash against 20 000 that were not: 3053 ms and 13 ms before,
10 ms and 11 ms after.

## 2026-11-19, the profiler

The runtime gained a sampling CPU profiler, a heap profiler and a task
dump (SPEC §10). What they cost when off is one load and one branch
around every allocation and release (the heap profiler's switch), a
store per task for the dump to find it by, and nothing for the CPU
profiler: no timer, no handler. Same shared 4-core x86-64 Linux VM as
the section below, busy with other work while this ran, so times are
the minimum CPU time (user plus system) of 9 interleaved runs and good
to about 3 %; the instruction counts are valgrind's and exact.

| program (C backend) | before | off | CPU profile on | heap profile on | `-profile` build | `-profile`, CPU profile on |
|---|---:|---:|---:|---:|---:|---:|
| binarytrees 18, ms | 3711 | 3774 | 3680 | 4031 | 3722 | 3694 |
| strings 2000000, ms | 624 | 627 | 620 | 613 | 662 | 670 |
| tasks, ms | 424 | 438 | 424 | 457 | 448 | 441 |
| binarytrees 14, instructions | 991.9 M | 1011.3 M | | | 1033.9 M | |
| strings 200000, instructions | 753.6 M | 755.9 M | | | 770.1 M | |

Off, the allocation check is 2.0 % more instructions in binarytrees,
which does little but allocate and free, and 0.3 % in strings; neither
shows in the times. Sampling at 100 Hz is not measurable. The heap
profile at its default rate costs binarytrees 8 %: every allocation
counts its bytes down in a call, and every release looks its address up
in a filter. Frame pointers (`deox build -profile`) are 2 % more
instructions on both, and between nothing and 6 % of the time.
## 2026-11-19, frame pointers in release builds

A release build's panic printed no frames on x86-64 with musl, nor on a
BSD: the trace used glibc's `backtrace()`. Two ways out were measured
on the 4-core x86-64 Linux VM of the next section (gcc 13.3, clang 18):
frame pointers in every release build, walked as a debug build's are,
or an unwinder over the unwind tables. Wall time in ms, best of 7
(binarytrees 16, dispatch 1000000, nbody 5000000), and instructions
under cachegrind with one worker (binarytrees 14, dispatch 300000,
nbody 200000):

| program | ms | with frame pointers | instructions | with frame pointers | |
|---|---:|---:|---:|---:|---:|
| binarytrees, C backend | 805.9 | 819.5 | 991 948 553 | 1 014 504 983 | +2.3% |
| dispatch, C backend | 229.8 | 227.1 | 299 822 011 | 305 777 794 | +2.0% |
| nbody, C backend | 281 | 281 | 90 780 976 | 91 181 832 | +0.4% |
| binarytrees, LLVM backend | 790.5 | 789.1 | 979 172 458 | 998 504 846 | +2.0% |
| dispatch, LLVM backend | 276.2 | 276.9 | 422 700 265 | 449 204 546 | +6.3% |
| nbody, LLVM backend | 293.6 | 287.9 | 102 145 388 | 102 744 653 | +0.6% |

The times are inside the noise of that machine; the instructions are
not, and they are the push, the move and the pop of every call.
Omitting the frame pointer of leaf functions only
(`-momit-leaf-frame-pointer`, `"frame-pointer"="non-leaf"`) changes
none of the counts by more than a few thousand. The unwinder costs
nothing until a panic, but only glibc is sure to have one a C program
links: `_Unwind_Backtrace` through Debian's `musl-gcc` fails to link
(its `libgcc_eh.a` is glibc's and wants `_dl_find_object`), and OpenBSD
keeps its unwinder in the C++ runtime. So a release build with glibc
keeps the tables and its speed, through libgcc's `_Unwind_Backtrace`
called directly and bounded by the task's stack, and a release build
for x86-64 with musl or for a BSD is compiled with frame pointers and
pays the column above. arm64 and macOS always had them.

## 2026-11-19, stack sizes

The main task now has an 8 MiB stack and `runtime.with_stack` hands out
larger ones (SPEC §6.1); stacks still do not grow. The prologue check is
the same mask and compare, and what it calls when it fires may now
return, because inside a larger stack it also fires at every 256 KiB
stride. Measured on a different machine from the rest of this file, a
shared 4-core x86-64 Linux VM (gcc 13.3 for the C backend, clang 18 for
the IR), so the numbers compare with each other and with nothing above.
Wall time in ms, best of 11, and instructions executed under cachegrind
with one worker (dispatch 300000, binarytrees 14), which do not depend
on what else the machine is doing:

| program | before (ms) | after (ms) | instructions before | after |
|---|---:|---:|---:|---:|
| binarytrees, C backend | 3811.5 | 3850.3 | 991 945 402 | 991 951 482 |
| binarytrees, LLVM backend | 3851.1 | 3860.6 | 979 164 913 | 979 171 575 |
| dispatch, C backend | 222.2 | 226.9 | 297 855 121 | 299 826 688 |
| dispatch, LLVM backend | 283.1 | 282.6 | 422 694 436 | 422 699 404 |
| tasks, C backend | 353.4 | 349.9 | | |
| tasks, LLVM backend | 372.0 | 367.2 | | |

The times are within the noise of that machine. The instruction counts
are equal but for dispatch under gcc, 0.7% more: its sort has the
comparison closure inlined into its loops with the closure's own check,
and with a path that comes back from the check gcc allocates the
registers of the insertion loop a little differently. The code of a
function that is not inlined is the same instruction for instruction
up to the branch.

Three other ways to give a task a larger stack were measured or ruled
out first:

- **A per-task limit in a thread-local**, compared with the stack
  pointer. This is the check that fired on healthy stacks (2026-11-17):
  a caller may hold the thread-local's address across a park. It was
  built anyway to see what it would buy: dispatch 303 761 715
  instructions, 2.0% more than the mask; binarytrees the same.
- **The call that may return made as an ordinary call.** Every function
  then keeps its arguments in callee-saved registers across a call it
  never makes, which it pushes and pops on the path it does take:
  dispatch 314 546 339 instructions, 5.6% more; binarytrees 0.2% more.
  Hence the assembly entry that keeps the registers, and telling the
  compiler so. Without also telling it that the call writes no memory,
  a check inlined into a loop was reloaded and retested every turn:
  dispatch 312 036 025 under gcc, 4.8% more, and 7.2% more with clang
  as the C compiler.
- **One period for every stack**, the largest size, with each stack at
  the bottom of a slot that big. The check stays exact and can only
  panic, but a 256 KiB task then holds 8 MiB of address space and a
  page-table page of its own, which is a second page per task where
  finding 5 of 2026-11-17 already counts one.

What a larger stack pays: the call at a stride boundary, for each
function entered while the stack pointer is in the lowest quarter of a
stride. Two hundred recursions 600 000 deep on a 32 MiB stack take
1955 ms over 256 KiB strides and 1914 ms with the default raised to
32 MiB, where there is no boundary to find (C backend; 1904 and 1948
under the LLVM backend): nothing that shows next to the cache misses of
a recursion that deep.

## 2026-11-18, the two backends

`bench/suite.py` now builds every deox program with both
backends. Run time in ms, best of 5, same machine and toolchains; the
C backend is `deox build`, the LLVM backend `deox build
-backend=llvm` (clang 21 on the IR).

| benchmark | C | Rust | Go | C backend | LLVM backend, first run | LLVM backend, now | now / C backend |
|---|---:|---:|---:|---:|---:|---:|---:|
| wordcount | 34.4 | 65.7 | 102.7 | 45.7 | 58.3 | 56.7 | 1.24× |
| binarytrees | 996.7 | 1174.8 | 865.3 | 1134.8 | 1784.6 | 1184.7 | 1.04× |
| nbody | 169.6 | 122.7 | 177.7 | 213.4 | 186.4 | 164.6 | 0.77× |
| mandelbrot | 115.7 | 185.0 | 137.7 | 117.1 | 152.2 | 131.5 | 1.12× |
| sieve | 172.8 | 186.0 | 185.3 | 174.7 | 349.2 | 195.4 | 1.12× |
| hashmap | 209.4 | 244.4 | 293.3 | 146.2 | 270.1 | 168.4 | 1.15× |
| strings | 817.4 | 245.7 | 473.6 | 296.0 | 372.1 | 355.7 | 1.20× |
| dispatch | 103.4 | 49.5 | 176.5 | 80.1 | 187.5 | 97.7 | 1.22× |
| tasks | 31049.6 | 2033.8 | 112.0 | 237.1 | 229.4 | 233.0 | 0.98× |

The first run of the LLVM backend was up to twice as slow as the C
backend, for three reasons, each found by sampling: every alloca was a
slot of one frame that escapes through the panic pad, which kept loop
counters and float temporaries out of registers (sieve halved once
only what the panic handler reads lives in the frame); a pad was
pushed and popped, through a thread-local read, in every function
with a parameter, so `Circle.area` paid for a cleanup it did not have
(dispatch halved once a pad is pushed only when a panic would have
something to run); and the float arithmetic carried no contract flag,
so LLVM could not fuse the multiply-adds that clang fuses for C
(mandelbrot and nbody). Interface calls whose signature travels in
word-sized scalars are now made in IR through the table, and a sort
with a closure literal gets a sort of its own whose comparison calls
the closure's IR body directly, as the C backend's sort calls the
closure's C code.

What remains is the boundary: everything in the C unit (the
collections, the strings, the runtime) is reached by a call the IR
cannot inline, where the C backend sees it all in one translation
unit. Linking the two units with `-flto` did not change the numbers
on hashmap, so the rest is codegen detail rather than call overhead;
the C backend also unrolls small literal loops, which the IR does not
ask for yet. Peak memory is the same under both backends.

## 2026-11-18, the suite after the fixes

The same nine programs, rerun once every weak point but the last had
been worked on. Run time in ms, best of 5, same machine and toolchains.

| benchmark | C | Rust | Go | deox before | deox now | now / C |
|---|---:|---:|---:|---:|---:|---:|
| wordcount | 33.4 | 67.9 | 108.1 | 59.6 | 47.3 | 1.42× |
| binarytrees | 968.4 | 1152.1 | 843.2 | 1186.9 | 1116.1 | 1.15× |
| nbody | 164.5 | 117.4 | 170.2 | 170.0 | 124.8 | 0.76× |
| mandelbrot | 114.7 | 180.0 | 131.3 | 112.9 | 114.1 | 0.99× |
| sieve | 173.0 | 184.8 | 187.3 | 181.2 | 181.4 | 1.05× |
| hashmap | 206.2 | 243.6 | 292.4 | 188.1 | 147.2 | 0.71× |
| strings | 813.5 | 241.2 | 464.8 | 868.0 | 272.5 | 0.34× |
| dispatch | 102.2 | 47.4 | 168.6 | 152.8 | 86.8 | 0.85× |
| tasks | 30351.6 | 1800.6 | 125.4 | 257.1 | 289.5 | — |

Peak RSS moved where the layout did: binarytrees 98 → 66 MiB (C 17,
Rust 18, Go 40), hashmap 205 → 149 (C 197, Rust 144, Go 134). The
tasks row is 18 ms of ping-pong (Go 34, Rust 800, C 999) and 254 ms
of storm (Go 74, Rust 788, C 29 124); the storm varies by ±40 ms
between runs since it is bound by page faults for a hundred thousand
stacks, the one weak point not worked on. Warm compile time is 0.11 to
0.15 s against clang's 0.05 to 0.07 on the C program.

Against C, every program but the two allocation-bound ones is now
within 10%, and four are faster than C's idiomatic version because
the runtime's map, sort and search are better than a hand-rolled table,
`qsort` and `strstr`, and the fixed-count loops of nbody are unrolled.
Rust still wins dispatch (its sort inlines the comparison) and nbody
by 6%; Go still wins binarytrees (bulk freeing) and the spawn storm.

Rust's nbody lead was verified against its assembly: its hot loop has
no branches at all, the five-body pair loops are unrolled in full and
the square roots and divisions run two to a vector lane, which LLVM
does for a `&mut [Body; 5]` with its known length. Our generated C
kept the three-deep loop nest and went through memory for every body,
and `restrict` on the parameter changed nothing; a full-unroll pragma
on the loops alone took it from 0.15 s to 0.12, Rust's 0.11. The
backend now emits that hint for a loop over a literal range or a
fixed-length array of at most 64 elements, as long as what unrolling
makes of the loop stays small: the hint is an order, and through a nest
of four such loops around a call it made 360 copies of the callee.

## 2026-11-17, the suite: nine programs, four languages

`bench/suite.py` builds and runs every program in `bench/<name>/<lang>/`,
best of 5, and checks that the four implementations print the same
checksum. Apple M4 Pro, macOS, 14 workers; Apple clang 21, rustc 1.92,
go 1.26. Compile times are warm except Go's first, which builds the
standard library.

| benchmark | what it stresses | C | Rust | Go | deox | deox / C |
|---|---|---:|---:|---:|---:|---:|
| wordcount | I/O, field scanning, tasks | 32.0 | 64.2 | 100.2 | 59.6 | 1.86× |
| binarytrees | allocation and release | 971 | 1154 | 824 | 1187 | 1.22× |
| nbody | f64 on an array of structs | 164 | 120 | 174 | 170 | 1.04× |
| mandelbrot | pure arithmetic | 118 | 180 | 132 | 113 | 0.96× |
| sieve | a 50M-element list, checked indexing | 170 | 179 | 182 | 181 | 1.06× |
| hashmap | int and string keys | 212 | 233 | 290 | 188 | 0.89× |
| strings | build, split, join, upper, search | 798 | 239 | 460 | 628 | 0.79× |
| dispatch | interface calls, sort with a closure | 100 | 47 | 167 | 83 | 0.84× |
| tasks | ping-pong, 100k-task storm | 30147 | 1478 | 102 | 257 | — |

Run time in ms. Peak RSS, where it differs: binarytrees 17 / 18 / 40 /
98 MiB; hashmap 199 / 144 / 133 / 205; tasks 1565 / 10 / 266 / 1584;
sieve 49 / 49 / 126 / 51. Stripped binaries: C 32 KiB, Rust 345–397,
Go 2.3 MiB, deox 69. Warm compile: C 0.06 s, Rust 0.11–0.19, Go
0.11–0.33, deox 0.08–0.10.

The C rows are what a C programmer gets from the platform: `qsort`,
`strstr`, a hand-rolled open-addressing map, pthreads with a condition
variable per hand-off. The tasks row shows a thread per task costing
30 s in C and 1.5 s in Rust; deox's 257 ms is 14 ms of ping-pong
and 160 ms of storm, against Go's 35 and 63.

### What the suite found and what was fixed

Three bugs, each found by a program that printed the wrong thing or
failed to build:

- **Indexing through a mut array copied the array.** `bodies[i].vx -=
  …` with `bodies: mut [5]Body` wrote into a 280-byte temporary copy
  made for every element access; n-body printed the same energy before
  and after. Places (variables, fields of places, elements of places)
  are now indexed in place. This was also the biggest hidden cost in
  any program that indexes an array it was given.
- **The stack check fired on healthy stacks at -O1.** The prologue
  compared the stack pointer with a thread-local limit; a task that
  parks and resumes on another thread continues in a caller that may
  hold the old thread's address of that variable. Stacks are now a
  power of two in size and aligned to it, and the check masks the stack
  pointer: no thread-local, one `and`, one compare.
- **A match arm of a concrete type was not boxed** when the match was
  the value of a `let s: Shape = …`; the checker accepted it and the C
  compiler did not.

Four costs, each measured before and after:

| cost | before | after | how |
|---|---:|---:|---|
| `List.sort` of 1M ints with a closure | 117 ms | 45 ms | typed merge sort per element type instead of `memcpy` of a runtime size |
| `strings.contains`, 100 searches in 15 MB | 678 ms | 407 ms | Horspool instead of a byte loop (macOS `memmem` was slower than both, 1131 ms) |
| every `deox build` | 0.23–0.42 s | 0.08–0.10 s | the runtime is compiled once per toolchain into `~/.cache/deox` |
| freeing an unshared box | 3 atomics | none | the fast path checks the flags and the weak count with plain loads |
| wordcount (after this report) | 59.6 ms | 44.5 ms | field ends found a word at a time; no copy or drop of a discarded element |
| 2M `buf.push(f"{i},")` (after this report) | 144 ms | 27 ms | formatted straight into the receiver; decimal conversion by hand |
| 100 searches in 15 MB (after this report) | 403 ms | 225 ms | sixteen positions tested at once for the first and last needle byte |
| strings benchmark (after this report) | 868 ms | 274 ms | the three rows above together; Rust is at 240, C with `strstr` at 817 |
| `to_upper` of 15 MB (after this report) | 46 ms | 1 ms | sixteen bytes per step, no `toupper` call |
| hashmap peak RSS (after this report) | 205 MiB | 149 MiB | occupancy flags in a byte array; growth at three quarters full |
| nbody (after this report) | 163 ms | 125 ms | loops over small literal ranges unrolled in full, as Rust's are; Rust is at 118 |

And one gap: there was no square root. `std/math` now wraps libm.

### Weak points that remain, in order of cost

1. **Allocation-heavy code pays twice: a bigger node and a slower
   free.** binarytrees was 1.22× C and used 98 MiB where C uses 17. A
   `Node` with two `Option[ref Node]` fields was 48 bytes plus malloc's
   16 (the box header is 16, each `Option[ref]` was a tag plus a
   pointer, 16), against C's 16 plus 16. `Option` over a handle is now
   the nullable handle itself (done after this report: 1095 ms, 1.14×
   C, 66 MiB), which also shrinks every optional handle in every
   struct. What remains is the 16-byte box header against C's bare
   node, and the free path: a recursive drop helper and a global
   atomic allocation counter for the cycle collector's threshold,
   20 ms for 2M nodes against C's 13. Go wins this benchmark outright
   (824 ms) by bump-allocating and freeing in bulk; that is the price
   of deterministic release and it is worth paying.
2. **A field iterator pays a branch misprediction per field.**
   wordcount was 1.86× C. Two things were suspected and measured: the
   `Option[string]` built and dropped per field, with its count pair
   on the shared buffer, and the scanner itself. Eliding the copy and
   the drop when the loop binds `_` (a `_skip` form of the builtin
   iterator) bought 4 ms of 27. The rest is the shape of the loop: C's
   single pass with an in-word flag compiles to branchless code and
   runs at 4.8 GB/s, while an iterator must stop at every field and
   mispredicts the exit of its inner loop once per field, 0.85 GB/s
   in plain C with the same two-loop shape. Finding the end of a field
   eight bytes at a time cut the iterations per field and brought the
   scan to 1.35× C (44.5 ms, done after this report). What remains is
   inherent to stopping per field; a bulk `count()` would be
   branchless, and nothing else will be.
3. **String formatting into a buffer allocated twice.** `buf.push(f"{i},")`
   built a temporary strbuf, turned it into a counted string, pushed it,
   and freed it: 144 ms for 2M pieces, where Rust's `write!` into the
   buffer is about 40. Done after this report: an f-string that is the
   argument of `push` is formatted straight into the receiver's buffer
   (83 ms), and integers are converted to decimal by hand instead of
   through `snprintf`, which parses a format and consults the locale
   per call (27 ms).
4. **Substring search was scalar.** Horspool ran at 4 GB/s here; Rust's
   two-way search with SIMD prefilters is at 15. Done after this
   report: the search tests sixteen positions at once for the needle's
   first and last byte (NEON on arm64, SSE2 on x86-64) and compares
   only where both match, 403 ms to 225 for the hundred searches; ASCII
   case mapping does sixteen bytes per step, 46 ms to 1. The remaining
   gap to Rust is its rarer-byte choice for the prefilter, which matters
   for needles whose first and last bytes are common.
5. **A task costs a page.** The storm's 100k tasks peak at 1.6 GB of
   resident memory because each fixed 256 KiB stack touches at least one
   16 KiB page on Apple Silicon (4 KiB on Linux); Go's goroutines start
   at 8 KiB and share pages, 266 MiB. Nothing short of growable stacks
   changes this; a smaller default stack would not, since the page is
   the unit. The storm itself is 160 ms against Go's 63: a map and a
   free-list lookup per spawn where Go has a bump allocator. Decided
   after this report: stacks stay fixed, for the reasons SPEC §6.1 now
   gives (no copying under a C backend, no safe margin in a sub-page
   segment); the pages of surplus free stacks are returned to the OS
   after a burst.
6. **The hash map spent memory for its speed.** It was the fastest of
   the four, but at 205 MiB against Go's 133: entries carried a `used`
   flag padded to 8 bytes and the table doubled at half load, so 2M
   int pairs sat in a 4M-slot table of 24-byte entries. Done after this
   report: the flags are a byte array beside the entries, which are
   now the key and the value alone, and the table grows at three
   quarters full; 149 MiB and 156 ms, still the fastest of the four.
7. **Checked indexing and overflow checks cost about 5%** on sieve and
   nbody; mandelbrot, with neither, is at parity. That is the price the
   spec chose and it is low; nothing to do.

Interface dispatch, generic instantiation, closures passed to sort,
hash maps, float arithmetic and the scheduler are at or better than
C's idiomatic equivalents, and the compile time with the runtime cached
is within 2× of clang on the C program.

## 2026-11-17, scheduler pass

Two changes to the runtime: the single shared run queue became a
next-slot and a ring per worker, a global queue, and stealing, with
unlocked idle and spinning counters so a push rarely touches the global
lock; and task stacks come from slabs of 32 with no guard pages, overflow
being caught by a compare in every generated prologue. `bench/tasks/
pingpong.dx` and its Go transliteration measure a channel ping-pong
between two tasks and a storm of a hundred thousand one-shot tasks, all
workers (14 on this machine), best of 3:

| program | before (ms) | after (ms) | Go (ms) |
|---|---:|---:|---:|
| ping-pong, 200 000 round trips | 1606 | 14 | 33 |
| spawn storm, 100 000 tasks, first run | 974 | 209 | 72 |
| spawn storm, same process, second run | — | 111 | — |

The ping-pong was a hundred times slower than on one worker because every
hand-off went through the global lock and a condition variable; the
next-slot keeps it on one thread. The storm's first run pays for mapping
a hundred thousand stacks, the second reuses them. On `wordcount` the
prologue checks are free: 58.0 ms, 258 MiB, 69 KiB stripped, 0.34 s
compile. Moving foreign calls onto the thread's system stack, done next,
changed none of these numbers: no program here calls C.

## 2026-11-16, full runtime

With the scheduler, readiness poller, cycle collector, and unwinding
panics all in: 59.6 ms, 258 MiB, 68 KiB stripped, 0.34 s compile. The
frame each owning function now registers for its panic handler costs
about 5 ms on this program; still under Rust's 61.9 ms.

## 2026-11-16, scheduler

Same program, with tasks now multiplexed by the runtime's scheduler
instead of one OS thread each: 54.0 ms, 258 MiB, 51 KiB stripped. The
switch costs nothing on this program and lets `internal/checker/testdata/
ok/tasks.dx` chain two thousand tasks through unbuffered channels in
30 ms.

## 2026-11-16, first C backend

| language | compile (s) | binary (KiB) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|---:|
| C (clang -O2) | 0.08 | 33 | 33 | 32.3 | 257 |
| Rust (rustc -O) | 0.50 | 484 | 364 | 62.9 | 257 |
| Go (go build) | 1.60 | 2467 | 2361 | 95.9 | 1002 |
| deox (deox build) | 0.42 | 53 | 51 | 55.5 | 257 |

The deox row is `examples/wordcount.dx` compiled by the first C
backend (`internal/cgen`) with the version 0 runtime: reference counting
with a per-object shared flag, tasks as OS threads, channels as mutex and
condition variable. Against the targets set in the baseline:

- **RSS at the C floor: met.** 257 MiB is the corpus. The lazily iterated
  `strings.fields` and substrings that share the buffer are what keep it
  there; Go's transliteration sits at 3.9× because `strings.Fields`
  allocates a header per word.
- **Run time within 1.5× of C: close, at 1.7×, and under Rust.** The hot
  loop does, per word: scan, construct an `Option[string]` by value, one
  non-atomic count increment on the shared buffer and one decrement. The
  remaining gap to C is the `Option` return and the count pair, both of
  which a later optimisation pass can elide for a `for _ in` loop whose
  element is never bound.
- **Binary under 500 KiB stripped: met, at 51 KiB.** The runtime is small
  because there is no collector and no scheduler yet; the scheduler will
  add some.
- **Compile under Rust's: met, at 0.42 s**, of which the Go-written checker
  and generator are about a tenth and clang on the generated C is the rest.

Compile time measures `deox build` end to end: check, generate, and
`cc -O2`. The deox binary itself is built beforehand and not timed.

## 2026-11-16, baseline before any deox backend exists

| language | compile (s) | binary (KiB) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|---:|
| C (clang -O2) | 0.10 | 33 | 33 | 35.6 | 257 |
| Rust (rustc -O) | 0.17 | 484 | 364 | 68.2 | 257 |
| Go (go build) | 1.65 | 2467 | 2361 | 99.4 | 969 |
| deox | — | — | — | — | — |

Reading the baseline:

- **Peak RSS of 257 MiB for C and Rust is the corpus itself**: every file is
  read whole and all eight are in memory at once. That is the floor for this
  program shape. deox's target is to sit on that floor.
- **Go uses 3.8× that** because the transliteration calls `strings.Fields`,
  which allocates a slice header for every word, and because `string(data)`
  copies the file. The deox source has the same `strings.fields` call,
  so whether it lands at 257 or 969 MiB depends on whether that function
  returns a lazily iterated view or an allocated list. The spec's borrow
  rules make the lazy form the natural one; this row will tell.
- **Rust is 2× slower than C** here because `read_to_string` validates
  UTF-8 over the whole buffer before counting. deox strings are not
  validated (SPEC §5.1), so it should not pay this.
- **Go's compile time** includes building the standard library from a cold
  cache; its warm rebuild of just this file is around a tenth of that. The
  deox column will report the same cold number for fairness.

Targets for the deox row, in order of importance: RSS at the C floor,
run time within 1.5× of C, binary under 500 KiB stripped, compile time under
Rust's.

## How to reproduce

```
python3 bench/suite.py            # all nine, best of 5, report in bench/out/report.md
python3 bench/suite.py --only nbody,strings --runs 3
python3 bench/suite.py --only micro   # the library micro-benchmarks, ns/op
cd bench && ./run.sh              # the word-count table alone
python3 bench/crypto/run.py       # SHA-256 and AES-GCM against OpenSSL, MB/s
```

The corpus is generated on first run into `bench/data/` (ignored by git).
