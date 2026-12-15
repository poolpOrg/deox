# GPU compute: a design sketch

Status: built but for step 9. Steps 1 to 8 of "How it would be built"
are done, and their *Done* paragraphs say what was built and how it is
tested; step 9, CUDA, is deferred until a program needs it (#78). It is written to find out whether a deox program can use
the GPU, first by driving one through the FFI and then by writing its
kernels in deox, and whether those kernels can keep what SPEC §1
promises: no undefined behaviour, no data race, checks that cannot be
turned off (§2.6), and one result for one computation (§4.3).

Issue: [#78](https://github.com/poolpOrg/deox/issues/78).

## Why

A physics step, a particle system, an image filter, a matrix product
and a model's inference are the same few operations over millions of
numbers, and a GPU does them tens of times faster than the cores
beside it. deox has no way to reach one. The FFI (SPEC §9) can call
any C library, and Vulkan, CUDA's driver API and WebGPU's `webgpu.h`
are C, but nothing has been tried, `deox bind` has never read their
headers, and a kernel would still be written in another language, in a
string or a file built by another tool, with none of deox's checks.
Metal is Objective-C, which the FFI reaches only through `objc_msgSend`,
and the driver links no framework (`link` names a `-l` library,
`cgen.Links`).

`Simd[T, N]` (docs/simd.md) is the CPU's half of the same story: lanes
on one core. The GPU is the same idea at the scale of thousands of
lanes, with memory of its own. The machine learning sketch (#86) names
the GPU as what comes after it; this is that.

## How others do it

- **Futhark** is a language of its own: a pure, functional array
  language whose `map`, `reduce` and `scan` cannot race by
  construction. It compiles to OpenCL, CUDA or HIP C with the host code
  beside it, as a C library a program calls. It keeps bounds checks
  inside kernels: a failed one sets a flag in device memory, the
  kernel stops, and the host reports the error after the launch. What
  a program in another language gets is a function over arrays.
- **Mojo** writes kernels in Mojo itself, compiled through MLIR and
  LLVM for NVIDIA and AMD GPUs; the host side holds a `DeviceContext`
  that allocates device buffers and enqueues a function over a grid.
  The kernel is ordinary code with raw pointers and thread indices, and
  nothing stops two threads writing one element.
- **Julia** compiles a subset of Julia (`GPUCompiler.jl`, through LLVM)
  for each vendor: PTX for CUDA.jl, AMDGPU.jl, Metal.jl's AIR, and
  SPIR-V for oneAPI.jl; `KernelAbstractions.jl` writes one kernel for
  all of them. A kernel may not allocate, and an exception inside one,
  an out-of-bounds index among them, traps and is raised on the host
  when the device is synchronised.
- **wgpu** (Rust's WebGPU, also a C library as wgpu-native) puts one
  API over Vulkan, Metal, Direct3D 12 and OpenGL. Kernels are written
  in WGSL, or given as SPIR-V, and translated for each backend. An
  access out of bounds is not undefined: the implementation clamps it
  or drops it, so the program is memory safe and silently wrong.

The vendors' own: CUDA C++ and HIP are C++ with kernels marked
`__global__`; Metal Shading Language is C++ compiled by Apple's
toolchain or from source at run time; Vulkan takes SPIR-V, which GLSL
and HLSL compile to. rust-gpu compiles a subset of Rust to SPIR-V, and
Zig has a SPIR-V backend of its own.

Two things follow for deox. Every language that writes kernels in
itself compiles a restricted subset: no allocation, no recursion, no
foreign calls. And none of them keeps all of its CPU checks: Futhark
and Julia keep bounds, none checks races, and none makes a float
result the same on the device as on the CPU.

## The decision

Two layers, the first useful without the second:

1. **Vulkan through the FFI.** Vulkan's header is C, every vendor
   ships a driver for Linux, Windows and Android, MoltenVK runs it on
   Metal for macOS and iOS, and Mesa's lavapipe is a Vulkan device on
   the CPU, which CI can run with no GPU. Its kernels are SPIR-V, a
   documented binary format that the compiler can write itself.
   `std/gpu` wraps it as a device, buffers and a way to run a module.
2. **`@kernel` functions**, a subset of deox that the checker
   holds to rules of its own and a new generator writes as SPIR-V,
   embedded in the program and run through layer 1.

Why Vulkan and SPIR-V and not the others:

- **CUDA and PTX** are one vendor's. LLVM has an NVPTX backend, which
  the LLVM backend's IR could reach, but Apple's clang is built
  without it (`clang -print-targets` lists neither NVPTX nor SPIR-V),
  and the CUDA driver is not in any distribution's main archive. It is
  the last step, for the cards where Vulkan leaves speed behind.
- **SPIR-V through LLVM**, as the issue first proposed: LLVM's SPIR-V
  backend writes OpenCL's flavour (the `Kernel` capability) well and
  Vulkan's (`Shader`) partially, it is in no released Apple clang, and
  the driver would need a second LLVM to build a program. The module
  has no dependencies and keeps none (CONTRIBUTING.md); SPIR-V is
  words in a list, and writing them in Go is the kind of thing
  internal/cgen already does for C and for IR.
- **Metal**, natively: Apple only, Objective-C, and kernels in a
  language of C++'s. MoltenVK translates SPIR-V to it.
- **WebGPU**: the nicest API of the four, and the only one a browser
  offers, so the wasm32 target (#67) will want it. But wgpu-native and
  Dawn are in no distribution's archive, and both take SPIR-V, so a
  later `std/gpu` over `webgpu.h` reuses layer 2 unchanged.

`std/gpu` is in the standard library, though SPEC §1 keeps the library
to what the compiler and the runtime need, because the compiler does
need it: `dev.run(kernel, ...)` is a call the checker types against the
kernel's signature, as it types `Simd`'s operations, and the generated
module is handed to the package. The Vulkan declarations under it are
written by `deox bind` and committed (`std/gpu/vk.dx`), not imported
from `vulkan/vulkan.h`, so that checking the library needs no Vulkan
headers; `link "vulkan"` is in that file, so only a program that
imports `gpu` links the loader.

## Driving the GPU

```
import "gpu"

fn main() -> Result[(), Error] {
    let dev = gpu.open()?                     // the first device, or why there is none
    let xs = dev.upload([1.0, 2.0, 3.0, 4.0] as [4]f32)?   // gpu.Buffer[f32]
    let mut ys = dev.zeroed[f32](4)?
    dev.run(saxpy, 4, 2.0, &xs, &mut ys)?     // four invocations of saxpy
    println(f"{ys.read()?}")                    // [2, 4, 6, 8]
    return Ok(())
}
```

- **A device** is an owned value: the instance, the physical device,
  the logical device and one compute queue. `gpu.open()` takes the
  first discrete GPU, then the first integrated one, then any;
  `gpu.devices()` lists them and `gpu.open_named(name)` picks one.
  The error says what was missing: no loader (`libvulkan`), no driver,
  no device with a compute queue.
- **A buffer** `gpu.Buffer[T]` is device memory of `n` elements of a
  plain type: a fixed-width number, `bool` as `u32`, a `Simd`, or a
  `@c` struct of those. Its drop frees the memory. It is read and
  written from the host by copies (`upload`, `read`, `write`), never
  mapped into the program: a mapped buffer is memory another processor
  writes, which a borrow cannot describe.
- **Running** is synchronous: `run` records the dispatch, submits it,
  and waits on a fence, a foreign call that the scheduler gives its
  worker away for (SPEC §6.2), so other tasks run meanwhile. The
  borrows in the call are the borrow rules of any call: `&mut ys` is
  exclusive, so `ys` cannot be both read and written by one dispatch.
- **A raw module**: `unsafe { dev.run_spirv(words, "main", n, ...) }`
  runs SPIR-V the program brings, for a kernel written in GLSL or
  taken from elsewhere. It is unsafe because nothing checks what the
  module does with the buffers.

## Kernels

A kernel is a top-level function marked `@kernel`, whose first
parameter is the invocation's index:

```
/// ys[i] = a * xs[i] + ys[i], one element an invocation.
@kernel fn saxpy(i: int, a: f32, xs: []f32, ys: mut []f32) {
    if i >= xs.len() || i >= ys.len() { return }
    ys[i] = a * xs[i] + ys[i]
}
```

It is also an ordinary function: a program may call it on the CPU, and
`gpu.cpu()` is a device that runs a kernel as a loop over its indices,
which is the reference every test compares the GPU with and what a
program falls back to without a GPU.

**What a kernel may contain.** Parameters after the index are numbers,
`bool`, `Simd`, `@c` structs of those, and slices `[]T` and `mut []T`
of those, which are the dispatch's buffers. None holds a secret: a
`Secret[T]`, a struct with a `@secret` field and the rest are refused a
kernel at check time, on a device and on `gpu.cpu()` alike, since a
device's memory is outside the secret model and nothing wipes it
(#1636). Nor does the body, or a function it calls, make one, call for
one or read a package-level one, on any of its paths, even one only
the CPU runs. The body has `let`, `var`,
`if`, `while`, `for` over a range, `match` over integers and enums
without payloads, arithmetic, the casts of §4.4, `math`'s functions on
one number, and calls of other functions that keep the same rules,
which are inlined, since SPIR-V has no recursion and the checker
refuses a cycle. It has no `List`, string, `Map`, box, closure,
interface, `onexit`, allocation, foreign call, task, channel, panic
other than the checks, or package-level `var`; a package-level `let`
of static data (SPEC §11.12) is a constant of the module.

**No races.** §1 says safe code cannot race on shared data, and a
dispatch is thousands of invocations at once. Three rules keep that:

- A `[]T` parameter may be read at any index: nothing writes it during
  the dispatch, since a buffer passed `&mut` cannot be passed again.
- A `mut []T` parameter is indexed only at the invocation's own index,
  `ys[i]`, where `i` is the first parameter itself, so each element has
  one writer. `ys[i + 1]` is refused, read or write.
- Or a `mut []T` of `u32` or `i32` is used only through the atomics,
  `gpu.atomic_add(&hist, k, 1)` and its kin, at any index. One
  parameter is one or the other, never both.

Work that needs invocations to share partial results, a reduction or a
tiled matrix product, needs workgroup memory and barriers (step 7),
settled on the issue (#78) as follows:

```
/// Each invocation's sums[i] is the total of its group of 64.
@kernel(workgroup: 64) fn partial(i: int, xs: []f32, sums: mut []f32, tile: group [64]f32) {
    let l = gpu.local_index()
    tile[l] = if i < xs.len() { xs[i] } else { 0.0 }
    gpu.barrier()
    for step in 0..6 {
        let half = 32 >> step
        if l < half { tile[l] = tile[l] + tile[l + half] }
        gpu.barrier()
    }
    if i < sums.len() { sums[i] = tile[0] }
}
```

- **The group.** `@kernel(workgroup: N)` takes N by name, as `@test`
  takes `seeds`: a literal power of two up to 1024. The first
  parameter stays the dispatch's index; `gpu.local_index()` is the
  invocation's place in its group and `gpu.group_index()` the group's,
  both `int`s, called in a kernel alone. `run`'s `n` is a multiple of
  N, or `run` is an `Error`.
- **Group memory.** A parameter `tile: group [N]T`, an array of a
  kernel's plain values, is the group's memory, which `run` takes no
  argument for: zero at the start of the dispatch, one per group.
- **Barriers.** `gpu.barrier()` makes every write before it visible to
  the group after it. The checker requires every invocation of a group
  to reach each one: a barrier is a statement at the top level of the
  kernel's body, or of a `for` over a range whose bounds are parameters
  or constants, nested so as deep as wanted, and nowhere else; a
  kernel with a barrier has no `return`. A function it calls may
  return: the barriers are the kernel's own.
- **No races.** Between two barriers an invocation writes a `shared`
  parameter only at `tile[gpu.local_index()]`, or a name bound to it,
  and reads it at any index, as a `mut []T` is written at the
  invocation's own index.
- **On `gpu.cpu()`.** A group's invocations run phase by phase, each
  cut at each barrier: all of them up to the first, then all of them up
  to the next, so that `gpu.cpu()` stays the reference a GPU's results
  are compared with.

**Checks.** A bounds check and an overflow trap are kept, as on the
CPU, and proven away by the same pass (internal/checker/bounds.go): in
`saxpy` the first line proves both indices. A check that fails writes
its kind, its position in the source, and the invocation's index to a
small status buffer that every dispatch carries (the first to fail
wins, by an atomic compare-and-swap), and the invocation returns. When
the fence is signalled `run` reads the status and panics, on the host,
with the CPU's message and where it happened:

```
panic: index out of range
  in kernel main.saxpy (/src/app/main.dx:4), invocation 4096
  at main.main (/src/app/main.dx:12)
```

What the other invocations wrote is in the buffers, and nothing reads
it: the process is ending (§7.6).

**Floats.** §4.3 makes a float result the same on every target. Vulkan
gives `OpFAdd`, `OpFSub` and `OpFMul` correctly rounded, and the
`NoContraction` decoration forbids fusing them, so `+ - *` keep the
rule exactly. `/` and `sqrt` would not: Vulkan allows 2.5 ULP for a
division and less for a square root, and the transcendental functions
are what each driver makes them. So a kernel's `/` and `math.sqrt` are
correctly rounded in software on a device, written with integers,
which every device computes exactly (std/gpu/soft.dx), and the fast
forms are named, `gpu.fast_div(a, b)` and `gpu.fast_sqrt(x)`, so that
a program that wants the hardware's says so. `math.exp_f32` and
`math.log_f32` are written in deox with `+ - *` alone, so a kernel
computes them as the processor does (docs/tensors.md, step 13), and
`gpu.fast_exp` and `gpu.fast_log` are the hardware's. The rest of
`math` is refused in a kernel on a GPU until it is written the same
way, and runs on `gpu.cpu()`.

A device may flush a subnormal float to zero, in an operand or a
result, which is where its answer differs from the processor's; most
GPUs do, Mesa's lavapipe among them (`shaderDenormPreserveFloat32` is
false). A program accepts that by name: `gpu.open_flushing()` is the
device `open` takes, and a float kernel runs only on a device opened
so; on another, `run` is an `Error` that says to. CI tests floats
through it, on lavapipe.

**Lowering.** A new generator, internal/gpugen, writes one SPIR-V module
for the kernels a program passes to `run`, from the checked tree as
internal/cgen does: `Shader` capability, the `GLCompute` execution
model, each slice a storage buffer of a runtime array whose length is
`OpArrayLength`, an overflow test per operation as in cgen's C
(`OpIAddCarry` for an unsigned add, the sign test for a signed one,
`OpUMulExtended` and `OpSMulExtended` for products). The module is
static data in the C unit, `std/gpu` creates its shader module once a
device, and a `Simd[f32, 4]` is a SPIR-V vector of four.

## Errors

Each says what to write:

```
error: a kernel's first parameter is its invocation's index: write
       @kernel fn saxpy(i: int, ...)
error: ys is a mut []f32 of a kernel, indexed at its own invocation only:
       write ys[i], or make ys a []f32 and write the result elsewhere
error: hist is used through gpu.atomic_add and indexed: use one or the
       other; write gpu.atomic_load(&hist, k) to read it
error: a kernel cannot allocate: List[f32] is a heap value; pass a
       mut []f32 buffer and write into it
error: a kernel cannot call itself, through blur and blur_row: write
       the recursion as a loop
error: saxpy's parameter ys is a mut []f32: pass a gpu.Buffer[f32],
       &mut ys
error: gpu.Buffer[T] holds plain values: string is not one; encode it
       as bytes in a Buffer[u8]
```

## Alternatives not taken

- **Bindings only.** Layer 1 alone is what C and Go offer: kernels in
  GLSL in a string. It gives the speed and none of the checks, and a
  kernel in deox that also runs on the CPU is what makes the GPU's
  result testable.
- **A dataflow library, as Futhark is a language**: `gpu.map(xs, f)`
  over closures. It cannot race, but every kernel beyond a map is a new
  combinator in the library, and a stencil or a histogram is awkward
  in it. `@kernel` with the own-index rule is a map with an index,
  which writes a stencil directly.
- **Robust access, as WGSL does**: clamping an index makes the program
  safe and the answer wrong. §2.6 asks for the trap.
- **A GPU backend from LLVM IR** (NVPTX, AMDGPU, SPIR-V): three
  vendors' backends, none in the toolchain a Mac ships, and a kernel
  subset still to define. The subset comes first; NVPTX is step 9.

## How it would be built

Each step stands alone, with its own test:

1. **Vulkan through the FFI.** `deox bind vulkan/vulkan.h` binds the
   real header, and what internal/bind lacks for it is added (its
   handles are pointers to opaque structs, its `PFN_` typedefs function
   pointers, its unions opaque). A program under
   internal/cgen/testdata creates an instance, picks a device with a
   compute queue, uploads two storage buffers, runs a SPIR-V module
   written out by hand as a `[N]u32` that adds them, and prints the
   sum. Test: `TestVulkan` in internal/cgen builds it against the
   header and runs it, skipping, saying why, when there is no Vulkan
   header, loader or device; CI installs `libvulkan-dev` and
   `mesa-vulkan-drivers` and does not allow the skip, so lavapipe runs
   it.

   *Done.* internal/bind needed nothing: `deox bind` reads vulkan.h
   whole, and every struct the compute path uses is bound with its
   fields, `@size` and `@offset`; what it makes opaque (the unions such
   as `VkClearValue`, the bit-fields of the video headers) is off that
   path. Two macros are not bound, `VK_API_VERSION_1_1` and
   `VK_WHOLE_SIZE`, function-like and `(~0ULL)`, and the program writes
   their values. cmd/deox/testdata/vulkan.dx imports `vulkan/vulkan.h`
   as a package, makes three host-visible storage buffers, and runs a
   module that adds two of them, a `[165]u32` whose assembly is in its
   comment. Tested by `TestVulkan` in cmd/deox, which runs it through
   `deox run` and skips, saying why, without clang, the header, the
   loader or a device; and by `TestVulkanModule`, which assembles the
   comment with `spirv-as`, compares the words, and runs `spirv-val`.
   The driver job installs `libvulkan-dev`, `mesa-vulkan-drivers` and
   `spirv-tools`, and allows neither skip. Found on the way: `&x` in
   `unsafe` needs `let mut x` even where a `*T` is wanted, so every
   create-info struct is declared mutable.
2. **`std/gpu` with raw modules.** The binding of step 1 committed as
   `std/gpu/vk.dx`, `Device`, `Buffer[T]`, `upload`, `zeroed`, `read`,
   `write`, `devices`, and `run_spirv`, with the errors above for a
   missing loader or device. Test: std/gpu's `_test.dx` runs step 1's
   module through the package, a buffer's drop frees it (the device's
   memory budget before and after), and each error.

   *Done.* std/gpu is gpu.dx over vk.dx, which is `deox bind`'s output
   for vulkan.h trimmed to the 150 declarations gpu.dx reaches and made
   private, with the command in its comment; it says `link "vulkan"`.
   `run_spirv` takes the module as a pointer and a count of words,
   `run_spirv(&code[0], code.len(), "main", groups, xs.binding(), ...)`:
   the language has no unsafe functions, and a raw pointer is what
   only unsafe code can make. Its buffers are a variadic part of
   `Binding`s, the handle and the size of each, which hold no borrow;
   step 3's `run` is the call the checker types. A buffer is in memory
   that is host-visible and coherent, the only kind lavapipe has; a
   discrete GPU's own memory and a staging copy are for when a
   benchmark asks. The dispatch ends with a barrier from the shader's
   writes to the host's reads, which step 1's program did without.
   The memory budget extension is not on Debian's lavapipe, so the
   device counts what its live buffers hold, `dev.allocated()`, which
   a drop takes back down. A missing loader cannot be an `Error`: the
   program does not link, the cost of `link "vulkan"` over `dlopen`.
   Tested by std/gpu's `_test.dx`, under both backends: step 1's
   module adds two buffers into a third, a dispatch of fewer groups
   leaves the rest zero, `f64`s and a `@c` struct round trip, a drop
   gives its memory back and a buffer outlives the `Device` value it
   came from, `devices` lists the device `open` took, and the errors,
   the missing driver among them, by the test running itself again
   with `VK_DRIVER_FILES` naming no manifest. `TestStdPackages` skips
   the package where there is no libvulkan to link, which is macOS's
   case until step 8; the fast, sanitizer and LLVM jobs install the
   loader and lavapipe. Found on the way: Debian's lavapipe reports
   `shaderDenormPreserveFloat32` false, so the rule of "Floats" would
   refuse float kernels on CI's only device, and the last open
   question has to be settled before step 5. The sketch's `[...] as [4]f32` above is not a
   conversion the language has: an array literal takes its type from
   a declaration, `let xs: [4]f32 = [...]`.
3. **`@kernel` in the checker, and `gpu.cpu()`.** The attribute in
   SYNTAX.md §16, the subset, the race rules and `run`'s typing; no
   SPIR-V yet: `run` on a GPU device refuses a kernel, `gpu.cpu()`
   runs it. Test: every error above in
   internal/checker/testdata/err/kernel.dx; saxpy and a histogram on
   `gpu.cpu()` in `TestPrograms`.

   *Done.* internal/checker/kernel.go checks each `@kernel` once the
   package's bodies are: the declaration (top-level, not generic, no
   result, `i: int` first, plain values and buffers after it), the
   race rules on its `mut []T` parameters, and, walking what it calls,
   the subset, with every refusal at the operation and the kernel that
   reaches it named; a function of another package is walked as well
   and refused at the call, with its first reason. A call is allowed
   to a function with a body that keeps the rules, to a builtin whose
   signature holds only a kernel's values (`std/math`'s), and to the
   atomics. A cycle is found by the walk's stack. `dev.run` is a
   builtin method of `Device` that the checker types against a
   signature made from the kernel's (`Info.KernelRuns`), so the borrow
   rules are the ordinary ones: a buffer passed `&ys` and `ys` in one
   dispatch is refused as any call refuses it. The C backend emits the
   dispatch where it is written: `Device.kernel_start`, which a Vulkan
   device answers with `Error.Unsupported` until step 4, and on
   `gpu.cpu()` a loop calling the kernel with each buffer as a slice of
   the host memory it is in; the LLVM backend leaves the function that
   holds a dispatch to C, as it does an arena's `make`. `gpu.cpu()`'s
   buffers are `calloc`ed, counted by `allocated` as a device's are,
   and `run_spirv` on it is an `Error`. The atomics are ten generic
   builtins, `atomic_add` to `atomic_store`, refused at the call on
   anything but `u32` and `i32`; on the processor they are the plain
   operations, wrapping. Tested by kernel.dx, which has every error
   above and the ones the rules add, by kernels.dx in `TestPrograms`
   (saxpy, called through `run` and directly, and a histogram of a
   thousand values), skipped where there is no Vulkan loader to link,
   which the C half of CI's backends job now installs, and by std/gpu's
   tests of the atomics, of `cpu()`'s buffers and of both refusals.
   Found on the way: the language spells a mutable borrow `&ys`, not
   `&mut ys`, so the sketch's dispatches are written `dev.run(saxpy, 4,
   2.0, xs, &ys)`, and a `[]T` parameter takes the buffer itself, `xs`.
4. **internal/gpugen: integers and control flow.** Integer kernels,
   their checks and the status buffer, and the panic on the host.
   Test: each program of step 3 under lavapipe against `gpu.cpu()`,
   value for value; `spirv-val` over every module when SPIRV-Tools is
   installed; `TestKernelTraps` for an index and an overflow.

   *Done.* internal/gpugen writes a kernel's module from the checked
   tree: a GLCompute entry point of 64 invocations a workgroup that
   returns past `n`, the status buffer at binding 0, the arguments at
   binding 1 (`n` as a u64, then the scalar parameters at their natural
   alignment, a bool as a u32), and the buffers from binding 2, each a
   runtime array decorated `NonWritable` when its parameter is a `[]T`.
   Integers are of 32 and 64 bits, all declared unsigned, the
   instructions reading them signed or not as the deox type is;
   locals are Function variables, loaded and stored, so no phi is
   written. The checks are the C backend's, and the ones the checker
   proved (`Info.InBounds`, `Info.SafeOps`) are left out: `+` and `-`
   by `OpIAddCarry` and `OpISubBorrow` unsigned and the sign test
   signed, `*` by `OpUMulExtended` and `OpSMulExtended`, a division by
   zero and `min / -1`, a shift count past the width, a negation, a
   conversion that does not fit, and an index. A function a kernel
   calls, of scalars, is a function of the module, not inlined: SPIR-V
   calls functions, and refuses only recursion, which the checker has.
   A check that fails in a callee sets a Private flag that each call
   site tests and returns on. The device's `shaderInt64` is enabled
   when it has it, and a device without it refuses kernels: the index
   is an `int`. The C backend writes the module as static data at the
   dispatch, the argument buffer's bytes, the bindings and the sites'
   messages, and calls `Device.kernel_dispatch`, which runs the module
   through `run_spirv`, reads the status and panics with the site and
   the invocation. A kernel of what gpugen does not write yet (a float,
   a struct, an array, an atomic, a narrow integer, a buffer of bools)
   is `Error.Unsupported` on a Vulkan device, naming the step that brings
   it, and runs on `gpu.cpu()`. Tested by integers.dx in `TestPrograms`,
   two kernels (one with a loop, a call, a match, a conditional
   expression, shifts, a bool parameter and 64-bit signed arithmetic)
   run on the device and on `gpu.cpu()` for 1, 63, 64, 65 and 1000
   invocations and compared element for element; by
   `TestModulesValidate`, `spirv-val --target-env vulkan1.1` over every
   kernel of internal/gpugen/testdata, which the fast and arm64 jobs
   install SPIRV-Tools for; by `TestKernelTraps`, an index past the end
   in the kernel and an overflow in a function it calls, each panicking
   with its message, its line and an invocation; and by std/gpu's test
   of a kernel on the device. Found on the way: the status needs no
   compare-and-swap loop, one `OpAtomicCompareExchange` of 0 for 1 says
   which invocation is first; and a shader module a dispatch, rather
   than one a device, costs a millisecond on lavapipe, so it waits for
   a benchmark (step 7). The device now keeps its pipelines
   (docs/tensors.md, step 18).
5. **Floats.** `+ - *` with `NoContraction`, the denormal check, and
   `/`, `sqrt` and `math` as the first open question settles. Test:
   mathsame.dx's operations as a kernel, the same bits as the CPU on
   lavapipe.

   *Done.* The two open questions were settled on the issue (#78): `/`
   and `sqrt` correctly rounded in software with the fast forms named,
   the rest of `math` refused on a GPU; flushing accepted by name. The
   design's "Floats" says so. internal/gpugen writes f32s and f64s
   (`Float64` and the device's `shaderFloat64`, enabled when it has
   it): `+ - *` and the conversions decorated `NoContraction`, the
   comparisons ordered but `!=`, which is unordered, a float to an
   integer checked to fit, truncated toward zero, a NaN fitting
   nothing, `to_bits` and `from_bits` as `OpBitcast`. `/` is a call of
   std/gpu's `div_f32` or `div_f64` and `math.sqrt` of `sqrt_f64`
   (std/gpu/soft.dx), which compute on the bits with integers alone: the
   significands divided one bit a round, the root two bits a round,
   then rounded to nearest, ties to even, to a subnormal, a normal
   number or infinity, NaNs, infinities and zeros as IEEE 754 has them.
   `fast_div` is `OpFDiv` and `fast_sqrt` GLSL.std.450's `Sqrt`; both
   are the hardware's on the processor too. A module that uses floats
   says so, and `kernel_dispatch` refuses it on a device not opened by
   `open_flushing`, and an f64 one on a device without `shaderFloat64`.
   Tested by floats.dx in `TestPrograms`, eighteen of mathsame.dx's
   operations, the f32 ones and the conversions among them, over 512
   pairs on lavapipe and on `gpu.cpu()`, the same bits; by soft_test.dx,
   300,000 random divisions and square roots of each width against the
   processor's, whose are correctly rounded, and every pair of the
   edges; and by std/gpu's tests of the refusal, of `open_flushing` and
   of the fast forms. Found on the way: lavapipe turns a float made an
   integer and back into a truncation, which keeps the sign of a zero,
   unless the conversions are decorated `NoContraction`, which a driver
   takes as exact; so every float instruction is. A device that keeps
   subnormals (`shaderDenormPreserveFloat32`) still needs
   `open_flushing` for floats: asking it to keep them takes the
   `DenormPreserve` execution mode and `VK_KHR_shader_float_controls`
   enabled at the device, which no device of CI has to test it on.
6. **Atomics and vectors.** `gpu.atomic_*` on `u32` and `i32`, and
   `Simd` parameters and values as SPIR-V vectors. Test: a histogram
   of a million values against the CPU's; ok/simd.dx's operations in
   a kernel.

   *Done.* An atomic is the device's own, `OpAtomicIAdd` to
   `OpAtomicXor`, `OpAtomicExchange`, `OpAtomicLoad` and `OpAtomicStore`,
   signed or unsigned for `min` and `max` as the buffer's element is, at
   device scope with no order: an invocation's other writes are its own
   elements, which no other reads in the dispatch. Its index is checked.
   A `Simd[T, N]` is a SPIR-V vector and a `Mask[T, N]` one of bools,
   for N of 2 and 4 and lanes of 32 and 64 bits, in a buffer at the
   stride C lays them out at and as a parameter at their size. An
   operation is written lane by lane through the scalar code and put
   back together, so that each lane keeps its check and its rounding
   (a vector's `/` is the software division of each lane); the
   operators, `splat`, `load` from a buffer, the comparisons into a
   `Mask`, `choose`, `any`, `all`, `count`, the masks' and the
   integers' bitwise operations, `reverse`, `shuffle`, a lane by index,
   `min` and `max` and the reductions with the C backend's order for a
   NaN and a zero's sign, `reduce_sum` of floats in its tree of
   adjacent pairs, `abs`, `sqrt`, `to_bits`, `from_bits`, the wrapping
   forms and the conversions of each lane. Not yet: three lanes, lanes
   of 8 and 16 bits, `fma` (Vulkan does not promise a fused one),
   `floor`, `ceil`, `trunc` and `round`, the saturating and checked
   forms, the shifts, `store`, `first`, `bits`, `reduce_sum` of 64-bit
   lanes and a `Mask` as a parameter, each refused on a device by what
   it is. Tested by vectors.dx in `TestPrograms`: a histogram of a
   million values into 97 bins, with an atomic minimum and maximum
   beside it, and nineteen of simd.dx's operations on `Simd[f32, 4]`
   over 300 pairs and a kernel of `Simd[f64, 2]` and `Simd[i64, 2]`,
   each on lavapipe and on `gpu.cpu()`, the same lane for lane. Found on
   the way: an early return after a failed check, out of a function
   that returns a vector, takes `OpConstantNull`, which any type has.
7. **Workgroups.** Shared memory and barriers, as "Kernels" above
   says. Test: a reduction and a tiled matrix product
   against `gpu.cpu()`, and a benchmark of the product against the CPU
   with `Simd`.

   *Done.* The parser reads `shared` as a parameter's mode before an
   array type (`ast.Param.Shared`, a `mut` parameter to the rest of the
   compiler). `checker/workgroup.go` holds the rules:
   - `@kernel(workgroup: N)` takes N by name, a literal power of two up
     to 1024.
   - A shared parameter is a `[N]T` of a kernel's values, in a kernel
     with a group, and `run` takes no argument for it.
   - `gpu.local_index()`, `group_index()` and `barrier()` are called
     in a kernel's own body, in a kernel with a group.
   - A barrier is a statement at the top level, or of `for` loops
     whose bounds are the group's (constants, parameters other than
     the index, lengths, enclosing such loops' variables), with no
     `break` or `continue`.
   - A kernel with a barrier has no `return`.
   - A tile is written only at `tile[gpu.local_index()]` or a `let`
     bound to it, and used only indexed or measured.

   The decision recorded on #78 says nothing of the functions a kernel
   calls, so a callee may return; the barriers are the kernel's own.
   Invocation `i` is the `(i % N)`-th of group `i / N`, which is how
   both backends write the two indices: cgen writes them where they
   are called, and leaves a grouped kernel to C under LLVM.

   On `gpu.cpu()`, `run` refuses an n that is not a multiple of N. It
   zeroes each group's tiles and calls the invocations one after
   another, or, when the kernel has a barrier, runs them as tasks
   (`dx_gpu_group_run`). `dx_gpu_barrier` parks each until every
   invocation still running is there. In internal/gpugen, a shared
   parameter is a `Workgroup` array, the barrier is
   `OpControlBarrier` of the workgroup with acquire-release on its
   memory, the local size is N, and a grouped kernel is dispatched
   with whole groups and so has no early return for the invocations
   past n.

   A check that fails in a kernel with a barrier still returns from
   its invocation. RADV goes on without it (tested by hand), and `run`
   panics with the check's message as before. Vulkan does not promise
   that, so a device that waited would hang the dispatch.

   Tests:
   - the checker's `err/workgroup.dx`: every error, and the kernels
     that pass;
   - std/gpu's `workgroup_test.dx`: a reduction whose rounds are a
     parameter, a barrier that shows a neighbour's write, and the
     refused n, each on `gpu.cpu()` and a device;
   - gpugen's `testdata/workgroups.dx`, run by cgen's `TestPrograms`
     on lavapipe in CI: a reduction of 4096 values in groups of 64, and
     a 64 by 64 product in tiles of 16 by 16 through two tiles of
     group memory, each the same on the device as on `gpu.cpu()`. The
     product's small whole numbers keep every sum exact, so it is also
     the processor's plain product. spirv-val passes them.

   `bench/matmul/gpu` times the product against std/tensor's `Simd`
   kernel. On an AMD Radeon 8060S (RADV), at 1024 by 1024, the device
   takes 12 ms and the processor 252 ms (bench/RESULTS.md). `gpu.cpu()`
   with barriers is slow, a task an invocation: 2 seconds at 256 by
   256. It is the reference, not a fallback to time.
8. **macOS through MoltenVK.** Whatever MoltenVK's translation to Metal
   needs, and whether `NoContraction` survives it. Test: steps 4 to 7
   on the macOS job when MoltenVK is installed.

   *Done.* MoltenVK needed two extensions, both enabled by `open` when
   they are offered:
   - `VK_KHR_portability_enumeration` on the instance, with its flag,
     without which a current loader does not list MoltenVK;
   - `VK_KHR_portability_subset` on the device, which a portability
     driver's device is created with.

   `target.LibraryFlags` finds Homebrew's `vulkan-loader` on macOS as
   it does `openssl@3`. `NoContraction` survives the translation to
   Metal. std/gpu's `a_float_kernel_rounds_each_operation` runs
   `a * b + c` on f32s, with one triple whose fused result (2^-24)
   differs from the twice-rounded one (0) and 4096 more. On MoltenVK,
   as on RADV, every result is `gpu.cpu()`'s, bit for bit.

   MoltenVK compiles Metal with fast math unless a shader says
   otherwise, and fast math need not keep a signed zero: on the macOS
   runner std/tensor/device's `neg_scale_and_relu_are_the_processors`
   got 0 for `-0 * 0.37`. So a kernel on floats asks, for each width it
   computes on, that its signed zeros, infinities and NaNs be kept
   (SPV_KHR_float_controls' `SignedZeroInfNanPreserve`, which MoltenVK's
   default honours), and `open` enables `VK_KHR_shader_float_controls`
   where the device offers it, as Vulkan 1.1 needs.
   `TestFloatsKeepSignedZeros` (internal/gpugen) holds the modules to
   it. That was not enough on the macOS runner, whose GPU is Apple's
   paravirtual device: the same test still got 0, with MoltenVK's fast
   math turned off as well (`MVK_CONFIG_FAST_MATH_ENABLED=0`). So on
   that device, and on it only, the test takes a 0 for a -0 from
   `scale`; every other result is still held to the processor's bit
   for bit.

   Metal has no f64, so a kernel on f64s is the `Error` it is on any
   device without `shaderFloat64`. The fast forms' test leaves its f64
   half to such a device, and gpugen's float and vector programs,
   which compute on f64, are not run on macOS.

   The macOS job installs `molten-vk` and `vulkan-loader`. It runs
   std/gpu's tests, which it no longer allows to be skipped, and the
   integer and workgroup programs of internal/gpugen/testdata. All
   passed on macOS 15 (run 46290621556), so steps 4 to 7 run on Metal,
   barriers and group memory included.

9. **CUDA.** The LLVM backend's IR for a kernel with the
   `nvptx64-nvidia-cuda` triple, through an upstream clang, and the
   driver API's `cuModuleLoadData`, for the cards where Vulkan is
   slower. Only when a user needs it; nothing in CI can run it.

   *Deferred.* Only when a user needs it: there is no CUDA hardware in
   CI, or on the machines the steps were built on, to run a kernel.
   The user decided on #78 to close the issue with steps 1 to 8 and
   this one left for when a program asks for it.

## Open questions

- **32-bit targets.** `std/gpu` and `std/tensor/device` are built for
  the 64-bit CPUs alone, amd64, arm64 and riscv64 (#1022; the user's
  choice, 2026-12-06): on `linux/386` or `linux/arm`, `import "gpu"`
  says that the package has no files for the target, as `import "os"`
  does on `none`. vk.dx declares Vulkan's structs with the sizes and
  offsets of an 8-byte pointer, and nothing here tests a 32-bit Vulkan
  driver. A layout per pointer size would bring it there.
- **Asynchrony.** `run` waits, and a run through `dev.later()` is
  recorded and waited for with the others at the next read, write or
  `flush()` (docs/tensors.md, step 21; the user's choice, 2026-12-06:
  implicit, with `flush()`). The program still waits there.
  Overlapping uploads with dispatches, or two submissions, wants a
  queue whose submissions are values the program waits on, which may
  be tasks of a scope (docs/scopes.md).
- **Two and three dimensions.** `i: int` is one dimension; an image
  filter wants `(x, y)`. A `gpu.Index2` first parameter would be the
  same rule with two components.
- **Devices that keep subnormals.** One whose
  `shaderDenormPreserveFloat32` is true could run floats without
  `open_flushing`, its module asking for `DenormPreserve` with
  `VK_KHR_shader_float_controls` enabled at the device; that waits for
  a device to test it on.
- **`f16`** (#79) in buffers and kernels, which machine learning (#86)
  wants first, behind Vulkan's `shaderFloat16`.
