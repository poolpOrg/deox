# Benchmark results

Program: `wordcount`, one task per file, count whitespace-separated fields,
print per-file counts and a total. The aljunalang source is
`examples/wordcount.aj`; each other version is its idiomatic transliteration
in `bench/wordcount/<lang>/`.

Corpus: 8 files, 256 MiB of pseudo-random words (`bench/gen`, seed 42).
Machine: Apple M4 Pro, 64 GiB, macOS (Darwin 25.6). Toolchains: Apple clang
21.0.0, rustc 1.92.0, go 1.26.10.

Compile time is a cold build (fresh `GOCACHE` for Go, single `rustc -O`
invocation, `cc -O2`). Run time is the best of 5 wall-clock measurements
around the whole process. Peak RSS is the worst of 5 from `/usr/bin/time -l`.

## 2026-11-17, scheduler pass

Two changes to the runtime: the single shared run queue became a
next-slot and a ring per worker, a global queue, and stealing, with
unlocked idle and spinning counters so a push rarely touches the global
lock; and task stacks come from slabs of 32 with no guard pages, overflow
being caught by a compare in every generated prologue. `bench/tasks/
pingpong.aj` and its Go transliteration measure a channel ping-pong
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
ok/tasks.aj` chain two thousand tasks through unbuffered channels in
30 ms.

## 2026-11-16, first C backend

| language | compile (s) | binary (KiB) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|---:|
| C (clang -O2) | 0.08 | 33 | 33 | 32.3 | 257 |
| Rust (rustc -O) | 0.50 | 484 | 364 | 62.9 | 257 |
| Go (go build) | 1.60 | 2467 | 2361 | 95.9 | 1002 |
| aljunalang (aljuna build) | 0.42 | 53 | 51 | 55.5 | 257 |

The aljunalang row is `examples/wordcount.aj` compiled by the first C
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

Compile time measures `aljuna build` end to end: check, generate, and
`cc -O2`. The aljuna binary itself is built beforehand and not timed.

## 2026-11-16, baseline before any aljunalang backend exists

| language | compile (s) | binary (KiB) | stripped (KiB) | run (ms, best of 5) | peak RSS (MiB) |
|---|---:|---:|---:|---:|---:|
| C (clang -O2) | 0.10 | 33 | 33 | 35.6 | 257 |
| Rust (rustc -O) | 0.17 | 484 | 364 | 68.2 | 257 |
| Go (go build) | 1.65 | 2467 | 2361 | 99.4 | 969 |
| aljunalang | — | — | — | — | — |

Reading the baseline:

- **Peak RSS of 257 MiB for C and Rust is the corpus itself**: every file is
  read whole and all eight are in memory at once. That is the floor for this
  program shape. aljunalang's target is to sit on that floor.
- **Go uses 3.8× that** because the transliteration calls `strings.Fields`,
  which allocates a slice header for every word, and because `string(data)`
  copies the file. The aljunalang source has the same `strings.fields` call,
  so whether it lands at 257 or 969 MiB depends on whether that function
  returns a lazily iterated view or an allocated list. The spec's borrow
  rules make the lazy form the natural one; this row will tell.
- **Rust is 2× slower than C** here because `read_to_string` validates
  UTF-8 over the whole buffer before counting. aljunalang strings are not
  validated (SPEC §5.1), so it should not pay this.
- **Go's compile time** includes building the standard library from a cold
  cache; its warm rebuild of just this file is around a tenth of that. The
  aljunalang column will report the same cold number for fairness.

Targets for the aljunalang row, in order of importance: RSS at the C floor,
run time within 1.5× of C, binary under 500 KiB stripped, compile time under
Rust's.

## How to reproduce

```
cd bench && ./run.sh
```

The corpus is generated on first run into `bench/data/` (ignored by git).
