# Masked loads and stores for Simd: a design sketch

Status: built. Steps 1 to 5 of "How it would be built" are done; step
5, the AES-GCM tail, is a kernel of its own after seal512's and
open512's whole turns rather than a change to their last one.

## Why

At 1400 bytes, AES-GCM's seal takes 1.8 times OpenSSL's time on Zen 5
with AES-128. About half of its 1115 cycles go to the 376 bytes left
after two 512-byte turns:
- **Before this**, those bytes went through gcm128, four blocks a turn
  on xmm, each partial block copied byte by byte into a zeroed
  `[16]u8`: about 480 cycles.
- **The parked tail512** (branch poolpOrg/1248-aesgcm-tail) copies the
  edge vectors into a zeroed `[512]u8` and masks from a 192-byte table:
  about 410 cycles.
- **A tail stitched at full width**, as OpenSSL ends its loop with
  `vmovdqu8` under a k register, would take about 150. That brings the
  seal to about 785 cycles, about 1.27 times OpenSSL.

The figures are the gpu lane's.

deox could not express that tail. `Simd[T, N].load(xs, i)` needs
`i + N <= xs.len()`, and nothing loaded part of a vector, as a `Simd`
method or as a `cpu.` intrinsic.

## What there was

- **Loads and stores** (docs/simd.md, step 3): `Simd[T, N].load(xs, i)`
  and `v.store(&ys, i)`, with one bounds check `i + N <= len`, proven
  away in the usual loop shapes (`lanes` in internal/checker/bounds.go).
  C lowers both to `__builtin_memcpy` of the whole vector, LLVM to a
  vector load or store.
- **Masks**: `Mask[T, N]` came from the comparisons and has `& | ^ !`,
  `any`, `all`, `count`, `first`, `bits` and `choose`. No mask could be
  built from a count.
- **`@cpu("avx512")`** enables avx512f, avx512bw and avx512vl for the
  function (internal/cgen/cpu.go), so byte-masked moves of 128, 256 and
  512 bits are there wherever seal512 runs.

## The surface

Three builtins in std/prelude/simd.dx, each taking a count. No form
takes an arbitrary Mask.

```
/// The n elements of xs from i, xs[i..i + n], in lanes 0..n, and zero
/// in lanes n..N.
@noalloc @noblock @builtin pub fn Simd[T, N].load_first(xs: []T, i: int, n: int) -> Simd[T, N]
/// Writes lanes 0..n to ys[i..i + n]; ys[i + n..] is left as it was.
@noalloc @noblock @builtin pub fn (v: Simd[T, N]) store_first(ys: mut []T, i: int, n: int)
/// A mask with lanes 0..n set and the rest clear.
@noalloc @noblock @builtin pub fn Mask[T, N].prefix(n: int) -> Mask[T, N]
```

**Bounds rule.**
- The count is checked first, `0 <= n <= N`, as unsigned so that a
  negative n fails too. A failure traps with "lane count out of range".
- Then `i + n <= xs.len()`, written as load's is so that it cannot
  wrap, with the index's message, "index out of range".
- A constant n outside `0..N` is an error at the call, for all three.
  So are constants i and n that put a lane past a fixed array's end.
- The bounds pass proves `i + n <= len`, and drops that check, in
  three shapes (in C only at a call in a `@cpu("avx512")` function:
  elsewhere the builtin keeps both checks, and with them the body that
  holds the `-cpu=x86-64-v4` move). Each relies on the count's check,
  which stays:
  - a fact that would prove a load of N lanes at i;
  - n written `xs.len() - i`, with i a local known to be at least zero
    (the tail's shape);
  - constants on a fixed array.
- `n == N` is a whole load. `n == 0` reads nothing and gives zero.

**Lanes not loaded are zero.** GHASH pads the last block with zeros. A
zeroing load gives that for free, where "unspecified" would cost every
caller a mask. It is also the only definition the scalar fallback can
reproduce bit for bit.

**The tail as AES-GCM needs it.**
- The whole vectors use `load` and `store`.
- The last vector with data uses `load_first(data, at, n)` and
  `store_first(&out, at, n)`, with n = r mod 64 for a tail of r bytes.
- Opening: the zeroed load is already GHASH's padded input.
- Sealing: GHASH's input is `Mask[u8, 64].prefix(n).choose(c, zero)`,
  one masked move.
- The tag is a whole block and needs no mask.

**Secrets.** `T` may be a secret lane (`Simd[Secret[u8], 64]`), and
the three are among the operations of secret lanes
(`secretLaneOps`). `n` and `i` are public `int`s, as an index is. The
count and the address depend only on public lengths, which every
AEAD's are. No lowering branches on or indexes by lane data.

## What each backend emits

The rule for every form: **never read or write outside `[i, i + n)`**.
That excludes the "the page is mapped anyway" over-read, for three
reasons:
- it is undefined behaviour in C;
- ASan reports it;
- under wasm it traps at the end of linear memory.

| where | load_first / store_first | prefix(n) |
|---|---|---|
| C, a `@cpu("avx512")` function on amd64, a vector of 16, 32 or 64 bytes | `vmovdqu8 {k}{z}` / `vmovdqu8 {k}`, inline at the call | a loop, `i < n` |
| C, a program built with `-cpu=x86-64-v4` | the same, in the builtin's body, under `__AVX512BW__` | the same |
| C, anywhere else (SSE, AVX2, arm64, wasm, tcc, the portable form) | a zeroed vector, then `memcpy` of `n * sizeof(T)` / `memcpy` from the vector | the same |
| LLVM | a zeroed vector, then `llvm.memcpy` of `n * size` / `llvm.memcpy` from the vector | `icmp ult <0, 1, ..> , splat(n)` |

- **Any lane type is moved as bytes.** The masked move is always the
  byte form, `__builtin_ia32_loaddquqi{128,256,512}_mask` and its
  store, with the mask `(1 << n * sizeof(T)) - 1` (all ones at 64
  bytes). gcc and clang share those builtins' names; each takes the
  pointer under its own type, so the C passes a `void *`. A vector of
  another size (8 bytes, or 128) takes the copy.
- **Why inline at the call.** A Simd builtin is compiled once, without
  the `@cpu` function's target, and inlined into it: a test of
  `__AVX512BW__` in its body cannot see the caller's features.
  `simdFirstCall` (internal/cgen/simd.go) writes the checks and the
  move at the call instead, in a function whose `@cpu` mask has
  avx512 (body.go, beside `simdLanesProven`).
- **LLVM takes the copy.** The IR is written before the program's
  `-cpu` is known (cmd/deox adds `target-cpu` after cgen). On a target
  without masked moves LLVM expands `llvm.masked.load` one lane at a
  time (ScalarizeMaskedMemIntrin): 64 branches for `u8`. A
  `@cpu("avx512")` function is in the C unit under both backends
  (llvm.go, `CpuTests`), so the tail that matters gets the masked move
  either way.
- **AVX2's `vpmaskmovd/q`** for 32- and 64-bit lanes is not used: the
  AES-GCM tail is bytes, and the copy is the fallback there too.
- **SVE** (`ld1` with a `whilelo` predicate) would be the natural
  arm64 form, but SVE is not a deox target. NEON takes the copy.

## Sanitizers and constant time

- **ASan.** The copy reads exactly n elements, so a slice ending at
  the end of a heap block is not reported. Clang turns the masked-move
  builtins into `llvm.masked.load` and `llvm.masked.store`, which its
  ASan checks on the enabled lanes only; GCC's reports nothing for them
  either. TestSimdFirstEdge runs every n at a block's end
  under both, and plants a whole-vector `load` at the same spot, which
  each must report, so that the test can see an over-read.
- **MSan** (TestCtMsan). Enabled lanes carry the source's shadow and
  the zero lanes are clean. The fixtures `masked_lanes_are_quiet`
  (the copy) and `masked_moves_are_quiet` (`@cpu("avx512")`, where the
  CPU has it) run a poisoned tail through the three calls and must not
  be reported. A branch planted on a loaded lane is reported, so the
  shadow does pass through the masked move.
- **Constant time.** The masked move's timing depends on n, which is
  public, and not on the data. The copy branches only on n.

## How it would be built

1. **The prelude and the checker.** The three builtins; the count
   error; the bounds shapes; secret lanes.

   *Done.* std/prelude/simd.dx declares them. internal/checker/bounds.go
   reads load_first and store_first in `lanes`, beside load and store
   (`lanesCall`, `lanesArgs`), and `prefixCount` refuses a constant
   count for prefix; a store_first's `&ys` keeps what is known of
   `ys`'s length, as store's does. internal/checker/simd.go adds the
   three to `secretLaneOps`, and caps_roots.go classifies them. Tests:
   err/simd.dx (constant counts, constants past an array), and
   TestSimdFirstProven (the three proven shapes, and an n of its own
   that is not).
2. **C.** The checks, then the masked move or the copy.

   *Done.* `simdBuiltin`'s load_first and store_first (the copy, or
   the move under `__AVX512BW__`), `maskedMoveC`, `simdFirstCall` for a
   `@cpu("avx512")` caller, and prefix's loop. Test: TestSimdFirstEdge
   objdumps the `@cpu` functions under gcc and clang and finds
   `vmovdqu8` under a k register, zeroing for the load.
3. **LLVM.** The copy, and prefix as a compare.

   *Done.* `simdLoadFirst`, `simdStoreFirst` and `firstAt` in
   internal/cgen/llvmsimd.go, and prefix in `maskOp`.
   TestSimdFirstEdge checks the IR copies `n * size` bytes and has no
   masked intrinsic.
4. **Tests across the forms.**

   *Done.*
   - ok/simdfirst.dx runs every n from 0 to N at every offset of a
     131-element slice, for u8 to i64, f32 and f64, at 8, 16, 32 and 64
     bytes, against a scalar loop: the lanes past n read zero, the
     elements past i + n are untouched, `prefix(n).bits()` is n ones;
     and the three on secret lanes. TestSimdLowerings builds it with
     gcc and clang, vectors and portable; TestLLVMBackend runs it.
   - TestSimdTraps: a count above N or below zero for each of the
     three, i past the end, i below zero, and i + n that would wrap,
     in the vector, portable and LLVM forms.
   - TestSimdFirstEdge: every n against a page whose next page is
     `PROT_NONE`, and against a heap block's end, plain and under ASan,
     with gcc and clang, the AVX-512 forms included where the host has
     them.
   - TestCtMsan's fixtures, above.
5. **The AES-GCM tail.** seal512 and open512 take their last vector
   with load_first and store_first, and GHASH's input with prefix.
   Test: paths_test over every length from 0 to 1600 through the
   512-bit tail, against the reference; the bench line at 1400 bytes.

   *Done*, in a shape other than planned. tail512
   (std/crypto/internal/aesgcm_hw/hw_amd64.dx) takes the 1 to 511 bytes
   after the whole turns in one pass:
   - CTR on all eight vectors, written out so that they stay in
     registers;
   - each vector of data loaded with load_first, so that what lies past
     the data is zero, and stored whole into a buffer that is appended
     as far as the data goes;
   - GHASH on each vector with the powers of Powers.s512 shifted by
     32 − nb blocks, nb the tail's.

   Messages under 256 bytes keep gcm128, which costs less there.

   **What did not work.** On seal, GHASH's input is the ciphertext
   masked to the data. `Mask.prefix(n)` and a `splat` of a variable n
   each became a 64-step loop under clang. The mask is instead a
   load_first of n bytes of ones, one masked move.

   **What else it took.**
   - The round keys and the powers are copied into locals once. Indexing
     the fields with a variable copied the whole array at each index,
     and the memcpy took the vectors out of registers.
   - seal512 and open512 now take their keys by ref too. By value, the
     LLVM backend's wrapper copied 2 KB at each call.
   - The copies are wiped before the return.

   **Tests.** paths_test runs every length from 0 to 1600, under the
   six CPU masks. objdump shows the loads as `vmovdqu8` under a k
   register, zeroing.

   **Effect.** AES-128, in cycles a call, before and after #1381, and
   after as a ratio to OpenSSL's:

   | | bytes | OpenSSL | C, before | C, after | LLVM, before | LLVM, after | C ÷ OpenSSL | LLVM ÷ OpenSSL |
   |---|---:|---:|---:|---:|---:|---:|---:|---:|
   | `seal` | 64 | 270 | 316 | 326 | 268 | 270 | 1.21 | 1.00 |
   | `seal` | 300 | 382 | 715 | 594 | 775 | 584 | 1.55 | 1.53 |
   | `seal` | 511 | 391 | 937 | 581 | 999 | 563 | 1.49 | 1.44 |
   | `seal` | 1400 | 624 | 1,103 | 874 | 1,138 | 871 | 1.40 | 1.40 |
   | `seal_to` | 64 | 270 | 242 | 242 | 224 | 224 | 0.90 | 0.83 |
   | `seal_to` | 300 | 382 | 653 | 498 | 728 | 492 | 1.30 | 1.29 |
   | `seal_to` | 511 | 391 | 880 | 525 | 956 | 530 | 1.34 | 1.36 |
   | `seal_to` | 1400 | 624 | 943 | 697 | 1,028 | 722 | 1.12 | 1.16 |
   | `open` | 64 | 230 | 326 | 324 | 248 | 244 | 1.41 | 1.06 |
   | `open` | 300 | 319 | 735 | 638 | 730 | 601 | 2.00 | 1.88 |
   | `open` | 511 | 346 | 990 | 624 | 926 | 611 | 1.80 | 1.77 |
   | `open` | 1400 | 568 | 1,118 | 937 | 1,068 | 919 | 1.65 | 1.62 |
   | `open_to` | 64 | 230 | 264 | 263 | 202 | 198 | 1.14 | 0.86 |
   | `open_to` | 300 | 319 | 692 | 558 | 678 | 521 | 1.75 | 1.63 |
   | `open_to` | 511 | 346 | 939 | 590 | 876 | 554 | 1.71 | 1.60 |
   | `open_to` | 1400 | 568 | 982 | 786 | 948 | 748 | 1.38 | 1.32 |

   **How these were measured.** On 2026-12-09, on the AMD Ryzen AI
   Max+ 395 of bench/RESULTS.md (Zen 5, VAES and VPCLMULQDQ on 512-bit
   registers), against OpenSSL 3.6.5 on the same machine. Each figure is
   user cycles a call: `perf stat`'s `cycles:u` over a run of 300 ms,
   scaled by the program's own nanoseconds a call over the run's
   task-clock.
   - **The load gate:** each run began only once the 1-minute load
     average was under 8. The runs were taken at 1.2 to 7.1.
   - **The minimum of five runs,** the builds taken in turn. Two cells
     have four: AES-128 `seal` at 64 bytes, OpenSSL's and the C build's
     before, whose first runs began above the gate and are left out. Of
     the five runs, the second-lowest is within 0.3% of the lowest for
     half the cells and within 5.2% for all.
   - **deox:** `deox build -O` on the C backend (gcc 16.2) and on the
     LLVM backend (clang 23.1), at #1381's merge (66c18b0f4, "after")
     and at its parent (c99486fee, "before"). `aesgcm.Cipher` with a 12-byte nonce
     and no associated data. `seal` and `open` return a new string;
     `seal_to` and `open_to` append to one the caller keeps and cuts back
     at each call.
   - **OpenSSL:** EVP's init with the nonce, update, final and tag, on a
     context made once, as bench/crypto/c/crypto.c does. It writes into
     the caller's buffer, so its one figure for each direction is set
     against both forms.

   docs/hwcrypto.md's "Where AES-GCM stands after #1381" has the same
   run's AES-256 figures and its 16 KiB and 1 MiB rows.

   **What it gained.** Between whole turns, 1.15 to 1.8 times on both
   backends: `seal_to` at 511 bytes from 880 to 525 cycles on C, at
   1400 from 943 to 697. At 64 bytes, a message the tail does not
   take, the figures move by 3.2% at most.

   **What is still left.**
   - **From 300 to 1400 bytes:** `seal_to` is 1.12 to 1.36 times
     OpenSSL, `open_to` 1.32 to 1.75. `seal` and `open` add 30 to 180
     cycles for the new string and the `Result` (docs/hwcrypto.md,
     step 4).
   - **At 64 bytes:** `seal_to` is under OpenSSL on both backends (0.83
     to 0.90), and `open_to` under it on LLVM (0.86); on C, `open_to`
     is 1.14 and `seal` and `open` 1.21 and 1.41.
   - **Open at 16 KiB and 1 MiB is slower after #1381:** AES-128 `open`
     and `open_to` by 5 to 16%, AES-256's by 1 to 10%. On C, AES-128
     `open` goes from 3,520 to 4,023 cycles at 16 KiB (+14%) and from
     209,045 to 235,484 at 1 MiB (+13%). These lengths are whole turns,
     so it is open512 itself (#1459). Its turn loop has about as many
     instructions and vector loads as before (372 and 74 before, 362 and
     73 after, on C), but 48 of the loads now read its own frame, where
     25 did: the copies of the keys and powers that #1381 made. Built
     without the wipes, the loop has the same instructions, yet the
     slowdown goes: AES-128 `open` at 16 KiB on C takes 3,488 cycles,
     against 4,047 with them and 3,535 before #1381, and at 1 MiB
     204,496 against 235,267 (a second run; the 4,023 and 3,520 above
     are the first's). Most of it goes with the wipe of the block alone
     (3,544 and 203,769), and less with the wipes of the keys and powers
     alone (3,712 and 217,648); the LLVM build follows the same order.
     These were timed on 2026-12-09 under the same gate, the minimum of
     five at a load of 2.3 to 3.6. Why is in the next paragraph (#1459).
     Seal at those lengths moves by 4% or less. The exception was
     AES-128 `seal` at 1 MiB on LLVM, from 192,096 to 215,216, where
     `seal_to` goes from 192,022 to 190,285. It is #1381's merge build's
     alone: over ten runs it took about 192k twice and about 215k eight
     times, while #1381's parent and main took 190k to 195k every time,
     with no page fault and fewer instructions; where the new 1 MiB
     string lands is the likely cause, not checked (#1459).

     **Why, and what was done (#1459).** The wipe of open512's block at
     its return kept the block alive, so each turn's plaintext was
     stored into it and loaded back to be copied into out: a 16 KiB open
     made 1,032 store-to-load forwards a call where it made 528 before
     #1381, and 83 failed forwards where it made 17. open512 now has no
     block: each turn extends out by its 512 bytes and stores the eight
     vectors there, so the plaintext before the tag is checked is in out
     only, which open_to wipes on a forgery. Against main, both built
     from the same tree but for the change, on 2026-12-09 under the same
     gate (the minimum of five at a load of 1.6 to 2.0):

     | AES-128, cycles a call | C, main | C, no block | LLVM, main | LLVM, no block |
     |---|---:|---:|---:|---:|
     | `open` 16 KiB | 3,988 | 3,775 (−5%) | 3,562 | 3,674 (+3%) |
     | `open_to` 16 KiB | 3,794 | 3,604 (−5%) | 3,398 | 3,563 (+5%) |
     | `open` 1 MiB | 235,698 | 202,575 (−14%) | 202,932 | 212,468 (+5%) |
     | `open_to` 64 | 264 | 264 | 197 | 196 |
     | `open_to` 511 | 598 | 571 (−4.5%) | 571 | 553 (−3%) |
     | `open_to` 1400 | 794 | 739 (−7%) | 748 | 709 (−5%) |
     | `seal_to` 1400 | 714 | 777 (+9%) | 751 | 753 |

     `seal_to` does not run the changed code: seal512 is the same bytes
     in both builds, and tail512 and gcm128 the same instructions moved
     by 0x140. Its +9% is placement alone, and bounds what a figure here
     can move without the code changing; it does not make LLVM's +3 to
     +5% at whole turns nothing. Nor did this get back to before #1381
     at 16 KiB (3,528 on C): extending out by push_repeat wrote the 512
     bytes as zeros before the vectors overwrote them, about 9 cycles a
     turn. The next paragraph removes that.

     **Without the zero fill (#1459, std/internal/strbuf).** A kernel of
     the standard library now writes past a string's length in place:
     `strbuf.room(s, n)` gives the address of n bytes of s's own buffer
     past its length, never growing s, and `strbuf.commit(s, r, k)`
     makes k of them s's, refusing more than room gave or a string that
     moved. open512 takes room for all its turns before its loop and
     commits after it, so no byte is written twice. Measured again after
     the machine's upgrade of the same day (glibc 2.44), so not against
     the tables above: #1381's parent, main and open512 with room, all
     built there, the minimum of five at a load of 5.0 to 5.4:

     | AES-128, cycles a call | C, before #1381 | C, main | C, room | LLVM, before #1381 | LLVM, main | LLVM, room |
     |---|---:|---:|---:|---:|---:|---:|
     | `open` 16 KiB | 3,542 | 3,841 | 3,595 | 3,417 | 3,709 | 3,525 |
     | `open_to` 16 KiB | 3,403 | 3,624 | 3,393 | 3,303 | 3,703 | 3,389 |
     | `open` 1 MiB | 205,436 | 203,283 | 189,798 | 193,862 | 212,198 | 194,074 |
     | `open_to` 1400 | 980 | 749 | 781 | 948 | 856 | 736 |

     AES-128 at whole turns is back to at most 3.2% above its time
     before #1381 on both backends, and at 1 MiB on C 7.6% under it;
     1400 bytes keeps #1381's gain. Against main alone, at a load of 5.6
     to 6.0, `open` and `open_to` at 16 KiB and 1 MiB are 4.9 to 8.1%
     faster on both backends, 511 bytes is within 1%, and 1400 bytes is
     +4.3% on C and −14% on LLVM, inside the 9% that placement alone
     moved above.

     AES-256, the same builds under the same gate (a load of 3.5 to
     8.0): opening at whole turns is at most 3.0% above its time before
     #1381 on both backends, and at 1 MiB on C 2.4% under it. So for
     both key sizes the slower opening #1381 brought is gone (#1469,
     #1495).

     | AES-256, cycles a call | C, before #1381 | C, main | C, room | LLVM, before #1381 | LLVM, main | LLVM, room |
     |---|---:|---:|---:|---:|---:|---:|
     | `open` 16 KiB | 3,905 | 4,245 | 3,998 | 3,962 | 4,260 | 4,064 |
     | `open_to` 16 KiB | 3,744 | 3,994 | 3,855 | 3,865 | 4,223 | 3,896 |
     | `open` 1 MiB | 223,066 | 224,637 | 217,700 | 227,945 | 238,639 | 228,232 |

## What was not built

- **Loads and stores driven by an arbitrary Mask.** A non-prefix mask
  needs a bound per lane, which the bounds pass cannot prove, and no
  user asks for one. It can be added on top later.
- **A `cpu.maskz_loadu8`-style intrinsic.** It would be one target, one
  width and `unsafe`-adjacent, and it would add nothing over the
  portable form, which lowers to the same instruction.
- **An over-reading fast path** (an aligned load that stays inside the
  page): ASan, wasm and C's rules all forbid it.
- **The masked move in the IR under `-cpu=x86-64-v4`**, and in a
  `@clones("x86-64-v4")` copy. Both take the copy for now: the first
  needs cgen to know the level, the second a call-site form per clone.
- **SVE or RISC-V predication:** no such target.
- **Gathers and scatters**, and **`simd.chunks`**: open questions in
  docs/simd.md, not needed for the tail.
