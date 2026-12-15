# GPU kernels

A chapter of the reference (docs/reference.md): what a `@kernel` is
for, its rules, and the errors it raises. Why kernels are built this
way, and how, is in their design sketch, docs/gpu.md.

## What they are for

A kernel is a function a GPU runs thousands of times at once, once for
each index of a dispatch, over buffers of numbers. It is written in
deox, checked like any function, and compiled to SPIR-V for Vulkan.
Use it for work that is the same arithmetic over large arrays:
matrices, images, simulations, the layers of a model.

## The rules

- **`@kernel fn name(i: int, ...)`**: the first parameter is the
  invocation's index. The others are numbers, `bool`, `Simd`, `@c`
  structs of those, and slices: `[]T` is read, `mut []T` written.
  None of them holds a secret: a secret is never a kernel's argument
  (#1636), nor a value its code makes, calls for or reads.
- **No races.** A `mut []T` is indexed only at the invocation's own
  index, `ys[i]`, so each element has one writer; or it is a `u32` or
  `i32` buffer used only through `gpu.atomic_add` and its kin. A `[]T`
  is read at any index.
- **What a kernel may not do**: allocate (`List`, strings, maps, boxes),
  use closures or interfaces, recurse, call foreign code, start tasks,
  or panic other than by the checks. Bounds and overflow checks stay;
  one that fails panics on the host, with the source position and the
  invocation's index.
- **Floats** are those of the CPU: `+ - *` are not fused, and `/` and
  `math.sqrt` are correctly rounded in software; `gpu.fast_div` and
  `gpu.fast_sqrt` are the hardware's, by name.
- **Shared memory and barriers**: `@kernel(workgroup: 64)`, a
  parameter `tile: group [64]f32` for the group's memory, and
  `gpu.barrier()` at the top level of the body or of a counted `for`.
- **Driving it**: `gpu.open()` takes the machine's GPU, `dev.upload(xs)`
  and `dev.zeroed[T](n)` make buffers, `dev.run(kernel, n, args...)`
  runs `n` invocations and waits, parking only its task, and
  `buf.read()` copies the result back. `gpu.cpu()` runs a kernel as a
  loop on the processor: the reference a GPU is tested against, and a
  fallback where there is none.
- A kernel is also an ordinary function, which a program may call.

## An example

`saxpy`, run twice on the CPU device, which runs exactly the code a
GPU would:

```dx file=code/kernels_saxpy.dx
import "gpu"

/// ys[i] = a * xs[i] + ys[i], one element an invocation.
@kernel fn saxpy(i: int, a: f32, xs: []f32, ys: mut []f32) {
    if i >= xs.len() || i >= ys.len() {
        return
    }
    ys[i] = a * xs[i] + ys[i]
}

fn main() -> ()! {
    // gpu.open() takes the machine's GPU; gpu.cpu() runs the same
    // kernel as a loop, the reference a GPU's results are compared with.
    let dev = gpu.cpu()
    let host: [4]f32 = [1.0, 2.0, 3.0, 4.0]
    let xs = dev.upload(host[..])?
    let mut ys = dev.zeroed[f32](4)?
    dev.run(saxpy, 4, 2.0, xs, &ys)?
    dev.run(saxpy, 4, 1.0, xs, &ys)?
    println(f"{ys.read()?}")
    return Ok
}
```

```text output=code/kernels_saxpy.dx
[3, 6, 9, 12]
```

## Errors

A `mut []T` written at another invocation's index:

```dx fails=code/kernels_neighbour.dx
@kernel fn smooth(i: int, xs: []f32, ys: mut []f32) {
    if i + 1 >= ys.len() {
        return
    }
    ys[i + 1] = xs[i]
}

fn main() {
}
```

```text error
code/kernels_neighbour.dx:5:7: ys is a mut []f32 of a kernel, indexed at its own invocation only: write ys[i], or make ys a []f32 and write the result elsewhere; see docs/chapters/kernels.md
1 error(s)
```

An allocation in a kernel:

```dx fails=code/kernels_alloc.dx
@kernel fn collect(i: int, xs: []f32, ys: mut []f32) {
    let mut seen = [f32][]
    seen.push(xs[i])
    ys[i] = seen[0]
}

fn main() {
}
```

```text error
code/kernels_alloc.dx:2:20: a kernel cannot allocate: List[f32] is a heap value; pass a mut []f32 buffer and write into it; see docs/chapters/kernels.md
code/kernels_alloc.dx:3:14: a kernel cannot call List.push, which takes or gives what a device has no layout for; see docs/chapters/kernels.md
code/kernels_alloc.dx:4:13: a kernel cannot allocate: List[f32] is a heap value; pass a mut []f32 buffer and write into it; see docs/chapters/kernels.md
3 error(s)
```
