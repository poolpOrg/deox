# The CI runner's tools against a desk's

Read on 30 December 2026 from main's run 52811492240 (GitHub's
ubuntu-24.04 image 20261129.29): its apt lines and the driver job's
"What is installed" step. The desk column is this machine's
`--version`. Read it again when a job's red names a tool, or when the
image changes (the run's "Runner Image" group says which).

| tool | CI runner (ubuntu-24.04) | desk (Arch) | what it cost on 30 December |
|---|---|---|---|
| gcc | 13.3.0 (cross gcc-13 alike) | 16.2.1 | #2396: gcc 13.3 against 16 |
| clang | 18.1.3 as `clang`; 20.1.2 as `clang-20` (wasm, the LLVM backend) | 23.1.5 | |
| ld.lld | 18 (`lld`), 20.1.2 (`lld-20`) | 23.1.5 | #2388: none in a quick unit share until its needs step installs the owning job's tools |
| binutils (objdump) | 2.42, with the aarch64, arm, i686 and riscv64 cross ones | 2.47 | #2396: no objdump for cross objects where they were not installed |
| qemu (user and system) | 8.2.2 | 11.1.4 | #2394: qemu 8.2 against 11 |
| wasmtime | 51.0.0 | 51.0.1 | |
| wasm-opt (binaryen) | 130 | 134 | |
| node | 26.13.1 | 26.15.0 | |
| go | 1.26.10 | 1.27.5 | |
| gdb | 15.1 | 18.1 | |
| lldb, valgrind, musl-gcc | lldb 18, valgrind 3.22, musl 1.2.4 | none | |
| SDL3 headers | only in the jobs that install them (sdl) | installed | #2370: no SDL3 header |
| macOS (apple.yml) | Apple clang 17 on macos-15, `gcc` being Apple's clang | none | |

What a lane takes from it (PROTOCOL.md):

- **A test that needs a host tool** runs once with the tool hidden
  (PATH without it, or a DEOX_CLANG stand-in), so that the skip or the
  failure a runner without it gives is seen on the desk first.
- **A change that depends on the compiler's choices** (inlining, frame
  layout, a diagnostic's words, an optimisation's output) asks the
  leader for a draft verdict before its reviews: ci.yml's quick
  dispatch, which runs a ready run's jobs on these runners.
- To reproduce gcc 13 or qemu 8 on the desk, use an `ubuntu:24.04`
  container of the lane's own, never the deox-runner containers (rule 26).
