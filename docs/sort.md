# A sort that partitions where there are no runs: a design sketch

Status: a note, stopped at its first part. The partition was measured
in a C harness and did not pass the gate set for it (it runs more
instructions than the merge on random input), so nothing of it is
built. The page says what the list's sort does today, what is left
against Rust's, how a stable partition would be added beside the
merge, what was measured, and when it would be worth reopening.

Issue: [#1038](https://github.com/poolpOrg/deox/issues/1038).

## Why

`List.sort(less)` promises three things, in the prelude's comment and
nowhere else: the list is sorted in place, `less(b, a)` holds for no
`a` before `b`, and equal elements keep their order. It promises
nothing of allocation or of the number of comparisons.

With #1085 it is a merge sort over the runs the list already has
(`DX_SORT_BODY`, internal/cgen/runtime/deox_core.h): a stretch in
order is taken whole, a strictly descending one is reversed, a short
one is filled up to sixteen by insertion, and runs are merged two by
two from both ends at once. Against Rust's `sort_by` on a million
64-bit integers, the sort alone (bench/RESULTS.md, 2026-12-07;
instructions are exact, cycles were read on a loaded machine):

| input | deox | Rust |
|---|---:|---:|
| random | 293 M instructions, 125 to 150 M cycles | 228 M, 75 to 90 M |
| in order, or in reverse | 7 to 12 M | 8 to 10 M |
| rising runs of 1,000 | 157 M | 181 M |
| sixteen keys, at random | 291 M, 120 to 145 M cycles | 54 M, 21 M |

Where the input has runs, deox is level or ahead. Where it has none,
Rust does not merge: it partitions. That is the first row's gap and
all of the last row's, a list of few distinct keys sorted in a sixth
of the instructions.

## What a merge cannot do, and a partition can

- **Few distinct keys.** A merge sort of n elements does about
  n log2(n/16) comparisons whatever the keys are. A partition around a
  pivot puts everything equal to the pivot in its final place at once,
  so k distinct keys cost about n log2 k.
- **No chain to wait on.** A merge step needs the two heads loaded
  before it can choose, and the choice before it can load the next:
  each step waits on the one before, about 8 cycles an element in one
  chain, half that in the two chains of #1085. A partition reads the
  list in order, compares each element with one pivot it already
  holds, and writes it to one of two places; the next element's load
  does not depend on the answer. What depends on it is a count, which
  costs an addition.

## The design

The sort stays what it is for input with runs. A stretch without them
is handed to a stable partition.

**Finding the stretch.** The cut into runs is already made from left
to right. A run found shorter than a threshold (sixteen today, where
insertion fills it) is evidence of no order; so is the next. Rather
than fill each up to sixteen, the cut extends an *unsorted stretch*
over consecutive short runs, up to a length bound, and gives it to the
partition as one piece, which comes back as one run. Long runs on
either side stay runs and are merged with it as now. Random input is
one stretch; a list in order is one run and never sees the partition.

**The partition.** For a piece `a[lo .. hi)` and the scratch buffer
of the same length that the merge already has:

1. Pick a pivot: the median of three for a short piece, of nine (three
   medians of three) for a long one. Copy it out: the element itself
   will move.
2. Walk the piece from the left. An element less than the pivot is
   written to the next place at the front of the piece; one that is
   not is written to the scratch, from its end downwards. Both writes
   are made and one index advances, so there is no branch on the
   answer. Elements less than the pivot keep their order because they
   are met and written in order.
3. Copy the scratch part back behind the front part, reversed, which
   puts those elements in the order they were met.
4. If the front part is empty, every element is at least the pivot:
   partition once more by "the pivot is not less than the element",
   which peels off everything equal to the pivot, in order, as done.
   This is the step that makes few distinct keys cheap.
5. Sort the two parts the same way; a part of sixteen or fewer by the
   insertion the sort already has.

**Stability.** Each side of a partition keeps the order its elements
were in, and nothing is exchanged across a distance, so equal elements
never pass each other: on the first test equal elements all go right,
on the second all go left.

**A comparison that is no order.** Each element of a piece is written
exactly once per partition, to one side or the other, whatever the
comparison answers: there is no state like the merge's two chains
that needs a check. The result is the elements in some arrangement,
each once.

**The worst case.** Pivots chosen badly on every level make a
partition sort quadratic, and a comparison that lies can arrange it.
The depth is counted: a piece that reaches twice the logarithm of the
stretch's length without finishing is cut into runs of sixteen and
merged, by the code that exists. So the sort is O(n log n) for every
input and every comparison, as today.

**Memory.** None beyond what the merge has: the scratch buffer of n
elements and the runs' ends. The recursion goes into the smaller part
first and loops on the larger, so its depth is at most log2 n frames.

## What it costs

- **Code size.** `DX_SORT_BODY` is instantiated for each sort whose
  comparison is a closure literal, so that the comparison is inlined.
  The partition is perhaps eighty lines of the template more. A
  program with thirty sort sites carries thirty copies. If that
  shows, the partition can be instantiated once per element type and
  comparison signature with the comparison called through a pointer,
  as `DX_DEFINE_SORT` does for a comparison that is not a literal; the
  cost of that call is what part 1 measures.
- **Large elements.** A partition moves each element once a level, as
  a merge does; nothing changes for a struct of several words.
- **A second algorithm to keep right**, under every list of every
  program. It is tested as #1085 was: every short length, comparisons
  that are no order, elements that own memory, both backends, the
  sanitizers, a fuzz function.

## Alternatives not taken

- **An unstable sort** (pattern-defeating quicksort, as Rust's
  `sort_unstable`): faster again and no scratch, and it breaks the one
  thing the prelude promises beyond order. It could be a separate
  `sort_unstable` one day; it is not this.
- **Rust's merge policy for runs** (powersort, which merges runs of
  unequal length in an order that keeps them balanced): it matters
  when run lengths are very uneven; the measured row with runs is
  already ahead of Rust. Left until a case shows it.
- **Sorting networks for small pieces.** Rust uses them under twenty
  elements. Runs of 8, 24 and 32 by insertion were measured against
  16 and made no difference in cycles, so the small sort is not where
  the time is.

## How it would be built

1. **The partition in the C harness of #1085**, on its five inputs
   and against Rust: instructions and cycles for the sort alone, with
   the comparison inlined and through a pointer. It goes on only if
   random input comes under 250 M instructions and the few-keys row
   under 100 M.

   Test: the harness's own check that every variant's output is in
   order with one checksum.

   *Measured, gate not met* (2026-12-07). The partition of "The
   design" was written in C beside #1085's merge and run on a million
   64-bit integers, its output checked in order and under the address
   and undefined-behaviour sanitizers. The sort alone, the run without
   it subtracted; instructions are exact, cycles were read on a loaded
   machine and moved by a fifth between batches:

   | input | the merge of #1085 | the partition | Rust |
   |---|---:|---:|---:|
   | random | 292 M instructions, 150 to 195 M cycles | 334 to 381 M, 127 to 160 M | 228 M, 76 to 99 M |
   | sixteen keys, at random | 290 M, 150 to 206 M | 103 M, 38 to 45 M | 52 M, 17 to 23 M |
   | half in runs of 50,000, half random | 263 M, 158 to 169 M | 201 to 225 M, 86 to 100 M | 183 M, 75 to 86 M |

   In order, in reverse and in rising runs of 1,000 nothing changes:
   the partition is never reached. On random input it runs more
   instructions than the merge, for fewer cycles, and the gate was 250
   M; on sixteen keys it runs a third of the merge's, 3 M over the
   gate of 100 M. What separates it from Rust on random input, 100 to
   150 M instructions, is the quality of Rust's small sorts and
   pivots, not the idea.

   So the work stops here. A second algorithm at every sort site, for
   the case of few distinct keys alone, is not worth its code size on
   these figures. It would be worth reopening for a real program that
   sorts records by a key of few values (a status, a category) and
   spends its time there, measured on that program and on a quiet
   machine.

2. **The partition in `DX_SORT_BODY`**, called for a stretch without
   runs, with the depth bound and its fall back to the merge.

   Tests: the prelude's sort tests, which already cover every length
   to 64, comparisons that are no order and stability across runs,
   under both backends and the sanitizers; new ones for few distinct
   keys (stability among thousands of equal keys), for a comparison
   built to choose bad pivots (the bound holds: a count of
   comparisons under a multiple of n log n), and the fuzz function of
   #1085.

3. **The stretch found by the cut**, in place of filling each short
   run: where the two sorts meet.

   Tests: lists that alternate long runs and stretches without order,
   each checked sorted and stable.

4. **bench/RESULTS.md**, with the suite's rerun on a quiet machine,
   and `htdocs/performance.html` if `dispatch`'s line changes.

## Open questions

1. **How short is "no run"?** Sixteen is the insertion's threshold,
   not a measured boundary between merging and partitioning; Rust
   scales its own with the square root of the length. Part 1 shows no
   boundary: handing the pieces of a partition back to the merge at
   16, 64, 256, 2,048 and 16,384 elements, the instructions on random
   input fall steadily (381, 368, 356, 344, 334 M) and the cycles do
   not move. It is a tuning for a quiet machine, if the work goes on.
2. **Inline or through a pointer?** Inline. With the comparison
   called through a pointer the merge runs 473 M instructions on
   random input where it runs 292 M inlined, and the partition 581 M
   where it runs 381 M (158 M against 103 M on sixteen keys): a call a
   comparison costs 50 to 60% more. The price is the template's size
   at each sort site whose comparison is a closure literal.
