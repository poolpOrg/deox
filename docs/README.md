# Documentation

Start here:

- [The tutorial](tutorial/README.md): fourteen chapters, from installing
  the compiler to a small complete tool.
- Coming from another language, a page of equivalents and the three
  things that will surprise you: [Go](from-go.md), [Rust](from-rust.md),
  [Python](from-python.md), [C](from-c.md).

Reference:

- [SYNTAX.md](../SYNTAX.md): how the language is spelled, in one
  document short enough to read whole.
- [SPEC.md](../SPEC.md): the semantics. Memory model (§2), types (§3),
  numbers (§4), strings (§5), concurrency (§6), errors (§7), packages
  and modules (§8), calling C (§9), the toolchain (§10).
- The standard library documents itself: `deox doc strings`,
  `deox doc strings.split`, or `deox doc -html -o site std` for a
  static site of all of it.
- [`examples/`](../examples): about thirty programs, each with a
  self-test, that the test suite builds and runs.

Tools and project:

- Systems: [macOS](macos.md), [Windows](windows.md),
  [FreeBSD](freebsd.md): what to install, what differs, what is
  tested where.
- [Debugging](debugging.md): gdb and lldb on a `-g` build, values and
  tasks as the source reads, core files after a panic.
- [Editor support](../editors/README.md): VS Code, Vim and Neovim,
  Emacs, Helix.
- [CONTRIBUTING.md](../CONTRIBUTING.md): building, testing, adding to
  the standard library.
- [README.md](../README.md): what deox is, how to install it, and the
  commands.
- [The implementation](implementation.md): the layout of the
  repository, the status of each part, debugging, profiling,
  cross-compiling, modules and the build cache.

Design sketches, for what is not settled. Each says at its top which
steps of its "How it would be built" are done, and each finished step
has a *Done* paragraph: what was built and which tests hold it.

<!-- generated: sketches, by go run ./internal/lists; do not edit -->
| Sketch | Issue | Status | Steps done |
|---|---|---|---|
| [A reference for agents](agent-reference.md) | [#68](https://github.com/poolpOrg/deox/issues/68) | a sketch, being built step by step. | 3 of 6 |
| [Arenas](arenas.md) | [#7](https://github.com/poolpOrg/deox/issues/7) | built, whose four steps are in (below, "How it would be built"), with `@arena enum` and a rule for functions that the building called for. | 4 of 4 |
| [Inline assembly](asm.md) | [#64](https://github.com/poolpOrg/deox/issues/64) | done. | 10 of 10 |
| [Cryptographic assurance](assurance.md) | [#73](https://github.com/poolpOrg/deox/issues/73) | built. | 8 of 8 |
| [Audio](audio.md) | [#464](https://github.com/poolpOrg/deox/issues/464) | built, in seven steps: this page, `std/audio` on ALSA and CoreAudio, bounded time under `@realtime` (#539), a CLAP plug-in in examples/clap, output and input on Android through AAudio (#742), and examples/tone.dx, which plays on all three. | 7 of 7 |
| [Arbitrary-precision floats](bigfloat.md) | [#555](https://github.com/poolpOrg/deox/issues/555) | built, in four steps: this page, the arithmetic, the functions and the site. | 4 of 4 |
| [Inferred borrowed results](borrowed-results.md) | [#608](https://github.com/poolpOrg/deox/issues/608) | done, in eight parts: a value result lies where its body says, with nothing written, a written `-> borrow T` the body says is refused (3b), a slice is a result, `-> []T` (4), a resource or a type parameter's result is lent (5), index_mut's result is `-> mut E` (6), the words left are refused where the body says them (7), and the prose says so (8, below). | 5 of 8 |
| [Business days](business-days.md) | [#74](https://github.com/poolpOrg/deox/issues/74) | done. | 5 of 5 |
| [Capabilities per package](capabilities.md) | [#19](https://github.com/poolpOrg/deox/issues/19) | built. | 7 of 7 |
| [Kubernetes and a cloud SDK](cloud.md) | [#740](https://github.com/poolpOrg/deox/issues/740) | a sketch, being decided. | 0 of 6 |
| [Commands as literals](commands.md) | [#20](https://github.com/poolpOrg/deox/issues/20) | built. | 6 of 6 |
| [Components for large front ends](components.md) | [#743](https://github.com/poolpOrg/deox/issues/743) | built. | 10 of 10 |
| [YAML and TOML](config-formats.md) | [#458](https://github.com/poolpOrg/deox/issues/458) | built. | 4 of 4 |
| [Compile-time evaluation](consteval.md) | [#9](https://github.com/poolpOrg/deox/issues/9) | built but for step 7. | 6 of 7, 1 deferred |
| [The core reference and its chapters](core-and-chapters.md) | [#608](https://github.com/poolpOrg/deox/issues/608) | done. | 8 of 8 |
| [A course with graded exercises](course.md) | [#739](https://github.com/poolpOrg/deox/issues/739) | done. | 7 of 7 |
| [Dataframes](dataframes.md) | [#75](https://github.com/poolpOrg/deox/issues/75) | built. | 10 of 10 |
| [Checked effects](effects.md) | [#15](https://github.com/poolpOrg/deox/issues/15) | built. | 9 of 9 |
| [Exact linear algebra](exactlinalg.md) | [#556](https://github.com/poolpOrg/deox/issues/556) | built. | 4 of 4 |
| [f16 and bf16](f16.md) | [#79](https://github.com/poolpOrg/deox/issues/79) | built. | 6 of 6 |
| [Factoring in several variables](factoring.md) | [#1255](https://github.com/poolpOrg/deox/issues/1255) | being built. | 4 of 5 |
| [The FFT](fft.md) | [#741](https://github.com/poolpOrg/deox/issues/741) | built. | 8 of 8 |
| [FIX, market data and pricing](fix.md) | [#738](https://github.com/poolpOrg/deox/issues/738) | a sketch, being decided. | 0 of 6 |
| [Freestanding and WebAssembly builds](freestanding.md) | [#6](https://github.com/poolpOrg/deox/issues/6) | built. | 5 of 5 |
| [The front end in deox](front-end-in-deox.md) | [#474](https://github.com/poolpOrg/deox/issues/474) | built. | 4 of 4 |
| [A game framework through the FFI](games.md) | [#80](https://github.com/poolpOrg/deox/issues/80) | done. | 5 of 5 |
| [GPU compute](gpu.md) | [#78](https://github.com/poolpOrg/deox/issues/78) | built but for step 9. | 8 of 9, 1 deferred |
| [gRPC and protobuf](grpc.md) | [#69](https://github.com/poolpOrg/deox/issues/69) | built. | 7 of 7 |
| [Desktop GUIs](gui.md) | [#85](https://github.com/poolpOrg/deox/issues/85) | built. | 6 of 6 |
| [Hardened builds](hardening.md) | [#146](https://github.com/poolpOrg/deox/issues/146) | built but for steps 4 and 5. | 3 of 5, 2 deferred |
| [One HTTP client on a server and in a page](http-one-client.md) | [#1102](https://github.com/poolpOrg/deox/issues/1102) | built: way A, steps 1 to 3 of "How it would be built" are done. | 3 of 3 |
| [Crypto at hardware speed](hwcrypto.md) | [#72](https://github.com/poolpOrg/deox/issues/72) | built. | 16 of 16 |
| [A page that takes over the server's HTML (hydration)](hydration.md) | [#1102](https://github.com/poolpOrg/deox/issues/1102) | built: steps 1 to 3 are done; step 4 waits for a page that needs it. | 3 of 4 |
| [A JavaScript FFI for the browser](js.md) | [#67](https://github.com/poolpOrg/deox/issues/67) | built. | 6 of 6 |
| [Declarative binary layout](layout.md) | [#14](https://github.com/poolpOrg/deox/issues/14) | built. | 6 of 6 |
| [Literals for user types](literals.md) | [#10](https://github.com/poolpOrg/deox/issues/10) | built. | 6 of 6 |
| [32-bit targets under LLVM, and more microcontrollers](microcontrollers.md) | [#462](https://github.com/poolpOrg/deox/issues/462) | being built. | 3 of 5 |
| [iOS and Android libraries](mobile.md) | [#84](https://github.com/poolpOrg/deox/issues/84) | built. | 6 of 6 |
| [MessagePack](msgpack.md) | [#482](https://github.com/poolpOrg/deox/issues/482) | built. | 4 of 4 |
| [IP address classification in std/net](net-ip-classification.md) |  | built. | 6 of 6 |
| [Numerics](numerics.md) | [#461](https://github.com/poolpOrg/deox/issues/461) | built. | 15 of 15 |
| [Operators with a scalar](operators.md) | [#12](https://github.com/poolpOrg/deox/issues/12) | built. | 7 of 7 |
| [Parser generators, and the macros question](parsers.md) | [#76](https://github.com/poolpOrg/deox/issues/76) | built. | 5 of 5 |
| [A playground that shows a page](playground-pages.md) | [#1102](https://github.com/poolpOrg/deox/issues/1102) | done. | 6 of 6 |
| [Plotting](plotting.md) | [#460](https://github.com/poolpOrg/deox/issues/460) | built. | 4 of 4 |
| [Polynomials and number theory](polynomials.md) | [#554](https://github.com/poolpOrg/deox/issues/554) | built. | 5 of 5 |
| [Post-quantum cryptography](postquantum.md) | [#71](https://github.com/poolpOrg/deox/issues/71) | built. | 6 of 6 |
| [Database access past rows](queries.md) | [#70](https://github.com/poolpOrg/deox/issues/70) | built. | 5 of 5 |
| [QUIC and HTTP/3](quic.md) | [#66](https://github.com/poolpOrg/deox/issues/66) | being built. | 15 of 15 |
| [Rational and complex numbers](rational-complex.md) | [#81](https://github.com/poolpOrg/deox/issues/81) | built. | 6 of 6 |
| [Compile-time reflection](reflection.md) | [#8](https://github.com/poolpOrg/deox/issues/8) | built, whose steps are all in (below, "How it would be built"); what remains of constant evaluation is tracked by docs/consteval.md. | 7 of 7 |
| [A REPL](repl.md) | [#82](https://github.com/poolpOrg/deox/issues/82) | a sketch, not a decision; steps 1 to 6 of "How it would be built" are done, and step 7 is built and waits on a run on Windows. | 7 of 7 |
| [Structured concurrency](scopes.md) | [#17](https://github.com/poolpOrg/deox/issues/17) | built. | 7 of 7 |
| [Secret types](secrets.md) | [#16](https://github.com/poolpOrg/deox/issues/16) | built. | 12 of 12 |
| [Shared objects](shared.md) | [#608](https://github.com/poolpOrg/deox/issues/608) | built but for 9c-3B, the `weak` keyword, which the user holds (2026-12-28, main at 1177e4d98). | 10 of 10 |
| [Masked loads and stores for Simd](simd-masked.md) |  | built. | 5 of 5 |
| [Portable SIMD](simd.md) | [#13](https://github.com/poolpOrg/deox/issues/13) | built. | 9 of 9 |
| [Deterministic simulation testing](simulation.md) | [#18](https://github.com/poolpOrg/deox/issues/18) | built. | 8 of 8 |
| [A sort that partitions where there are no runs](sort.md) | [#1038](https://github.com/poolpOrg/deox/issues/1038) | a note. | 0 of 4 |
| [Special functions, distributions and statistics](special.md) | [#559](https://github.com/poolpOrg/deox/issues/559) | built. | 5 of 5 |
| [Start-up, and builds without a system C compiler](startup.md) | [#77](https://github.com/poolpOrg/deox/issues/77) | built. | 3 of 4, 1 dropped |
| [Streaming HTTP bodies and server-sent events](streaming.md) | [#65](https://github.com/poolpOrg/deox/issues/65) | done. | 7 of 7 |
| [Symbolic maths](symbolic.md) | [#469](https://github.com/poolpOrg/deox/issues/469) | built. | 5 of 5 |
| [riscv64 and 32-bit targets](targets.md) | [#63](https://github.com/poolpOrg/deox/issues/63) | built. | 9 of 9 |
| [Tensors, autodiff and inference](tensors.md) | [#86](https://github.com/poolpOrg/deox/issues/86) | being built. | 24 of 26 |
| [A child component's local state](ui-local-state.md) | [#743](https://github.com/poolpOrg/deox/issues/743) | a sketch, with nothing built. |  |
| [Units of measure](units.md) | [#11](https://github.com/poolpOrg/deox/issues/11) | built. | 6 of 6 |
| [Asyncify where it is needed](web-asyncify.md) |  | a sketch, not built, and not to be built as first written: the proof it counted on does not hold (see "What the compiler already knows"). |  |
| [A page's HTTP client](web-client.md) | [#1102](https://github.com/poolpOrg/deox/issues/1102) | step 1 is built: `std/web` sends any method with headers and a body, gives the status, headers and URL of the response, and ends a request with a timeout, a context or a stop channel, shaped as std/net/http's client is; step 4 is built too: `web.dial` opens a WebSocket in a page, shaped as std/net/websocket's. | 2 of 4 |
| [WebAssembly without JSPI](web-event-loop.md) | [#83](https://github.com/poolpOrg/deox/issues/83) | built (issue #83): steps 1 to 4 are done; since #467 CI loads the page in WebKitGTK and Safari too (docs/js.md). | 4 of 4 |
| [What a handler sees of the event](web-events.md) | [#1102](https://github.com/poolpOrg/deox/issues/1102) | built, steps 1 to 3. | 3 of 3 |
| [A page's size](web-page-size.md) | [#1102](https://github.com/poolpOrg/deox/issues/1102) | a measurement; built from it: `deox web -jspi`, the folding of functions alike, and a page without its name section. |  |
<!-- end generated: sketches -->

Every program, compiler error and output shown in the tutorial and in
the language pages is checked by `go test ./internal/tutorial`.
