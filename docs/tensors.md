# Tensors, autodiff and inference: a design sketch

Status: being built. Steps 1 to 21 of "How it would be built" are
done, and their *Done* paragraphs say what was built and how it is
tested; steps 22 to 26 are the plan of
[#965](https://github.com/poolpOrg/deox/issues/965), training beyond
SGD, of which steps 22 to 24 are done and 25 but for one part; steps 9 to 12 added broadcasting, tensors on the GPU and a
training run on either
([#459](https://github.com/poolpOrg/deox/issues/459)). It was written
to find out what deox needs to give a machine-learning programmer
a first answer: an n-dimensional array that runs at the speed of its
instructions, gradients of a program over such arrays, and a small
language model run from its weights file. Steps 9 to 12 ask the next
question, whether a small model trains, on the processor and on the
GPU of #78. Steps 13 to 17
([#744](https://github.com/poolpOrg/deox/issues/744)) added device
tensors of `f16`, `bf16` and `f64`, and `exp`, `log`, the softmax and
the cross entropy on the device; steps 18 to 21
([#798](https://github.com/poolpOrg/deox/issues/798)) make a training
step on the device cheaper.

Issue: [#86](https://github.com/poolpOrg/deox/issues/86).

## Why

The website's list of personas says of machine learning: not covered
yet. What is missing, concretely:

- **No array of more than one dimension.** A matrix is a `List[float]`
  and an index computed by hand, `data[i * cols + j]`, in every
  program that has one. docs/operators.md gives a user type `m[i, j]`
  and `v * k`, and its example is that `Matrix`; nothing in std is
  one.
- **No kernel a program can count on.** A product of matrices is three
  nested loops. `Simd[f32, 8]` and `a.fma(b, c)` are in (docs/simd.md,
  steps 1 to 3), and nothing uses them for a dot product, a matrix
  product or a softmax.
- **No gradients.** Training anything, a linear regression included,
  means deriving the backward pass by hand.
- **No half-precision numbers.** Weights ship as f16 and bf16, or as
  blocks of 4- and 8-bit integers with an f16 scale. #79 adds the
  types.
- **No model.** Nothing reads a weights file or runs a transformer.

Writing this found two gaps in the language, both small. A type
parameter bounded by `numeric` cannot be copied, though every type
that meets the bound is a number: `fn full[T: numeric](n: int, x: T)`
cannot push `x` twice ("T cannot be copied; it owns a unique
resource"), so a numeric parameter is written `T: numeric + trivial`
everywhere. And it has no zero: `T()` is "T has no default value",
though §11.2 gives every number the default 0, and `0 as T` is
"untyped int constant cannot be converted to T". Step 1 fixes both.

## How others do it

- **NumPy and PyTorch.** One array type whose element type is a value
  at run time (`dtype`), strided views that share a buffer,
  broadcasting of shapes by rule, and kernels in C, C++ and CUDA.
  PyTorch's autograd records each operation on a tape as it runs and
  walks it backwards (`loss.backward()`). Shapes and element types are
  both checked at run time, and a broadcast that should have been an
  error is a wrong answer, not a message.
- **JAX.** Functions of arrays are traced into a graph and
  transformed (`grad`, `jit`, `vmap`) as wholes. Powerful, and it rests
  on a Python front end and XLA behind it.
- **Julia.** `Array{T, N}` is in the language, with the element type
  and the rank in the type and the shape at run time; generic code is
  compiled per element type. Gradients come from libraries: Zygote
  transforms the source, Enzyme differentiates LLVM IR after
  optimisation.
- **Swift for TensorFlow** put differentiation in the compiler
  (`@differentiable`, derivatives synthesised from function bodies). It
  was archived in 2021; the part that survived upstream is a large
  piece of the Swift compiler.
- **Rust.** `ndarray` is a library array generic over the element and
  the dimension. `candle` (Hugging Face) is dynamic like PyTorch, with
  a tape for gradients and a separate `QTensor` for quantized weights,
  and reads GGUF and safetensors. `burn` is generic over a backend.
- **Go.** `gonum` for dense linear algebra, `gorgonia` for graphs and
  gradients; neither in the standard library.
- **C.** `llama.cpp` runs most open models through `ggml`, a library of
  contiguous tensors whose element type is a value, a graph built and
  then computed, and hand-written SIMD kernels for a dozen quantized
  formats. `llama2.c` runs a small Llama in some 700 lines of plain C
  over `float` arrays, which is the size of what a first inference
  needs.
- **Mojo** has its tensors and kernels in its own libraries over MLIR.

Two choices come out of this. The element type is either in the type
(Julia, `ndarray`) or a value (NumPy, PyTorch, candle, ggml). Gradients
are either a tape built at run time (PyTorch, candle, micrograd) or a
transformation of the program (JAX, Zygote, Enzyme, Swift).

## The design, in three layers

**The language** gets only what a library cannot do: the vector types
of docs/simd.md, f16 and bf16 (#79), `m[i, j]` (docs/operators.md,
done), the two fixes above, and one more step, `match type` on a type
parameter (below), so that a generic kernel can take a vector path for
`f32`.

**The standard library** gets `std/tensor`, a dense array, and
`std/tensor/grad`, gradients over it. They are in std rather than in a
module for the reason `image` is in Go's: the array is the type that
every other library passes. Dataframes (#75) want a column of `f64`, a
model library wants a weight, an audio filter wants a buffer of
samples; if each module brings its own, none of them can hand the
others anything. The semantics have been stable for twenty years, the
package is small, and SPEC §1's non-goals leave no ecosystem to put it
in.

**Models stay out of std.** The weights formats and the quantized
block layouts move monthly (llama.cpp has added a dozen block types
since 2023), and a model's architecture is a program, not a library.
The inference of step 7 is `examples/llama`, a program in the
repository that the suite builds and checks, as `examples/` already
holds programs that are also tests. A program that needs every model
llama.cpp runs binds it (step 8).

## The array

```
import "tensor"

let x = tensor.from[f32]([1.0, 2.0, 3.0, 4.0, 5.0, 6.0], [2, 3])
let w = tensor.full[f32]([3, 2], 0.5)
let y = x.matmul(w)                     // [2, 2]
let z = (y + y) * 0.5 - y               // element by element, all zeros
println(f"{y.shape_text()} {y.at([1, 0])}")   // [2, 2] 7.5
```

- **The element type is in the type.** `Tensor[T: numeric]`: `f32`,
  `f64`, the integers, and `f16` and `bf16` once #79 is in. `x + y` on
  a `Tensor[f32]` and a `Tensor[f64]` is a compile error, with the
  conversion to write, `y.to[f32]()`. A dynamic `dtype` would move that
  error to run time for no gain: a weights file's tensors have their
  types in the file, and the loader, which reads them, is the one
  place that converts.
- **The shape is a value.** `t.shape()` is a `[]size`, its length the
  rank. Shapes come from files and from arguments, so a shape in the
  type would only move the check to a conversion (Julia's rank in the
  type buys dispatch, which deox does not have). A mismatch panics,
  as an index out of range does (§2.6), with both shapes and the call
  to write in the message.
- **Contiguous and row-major, always.** The elements are a `List[T]`
  in C's order. There are no strided views: `t.transpose()` and
  `t.slice(...)` copy, and `t.reshape([...])` takes the tensor by `own`
  and moves its buffer, so it is free. ggml and llama2.c work this way,
  the kernels are simpler for it, and a view is what the borrow rules
  already have: `t.row(i)` is a `borrow []T` over the last axis, and
  `t.data()` and `t.data_mut()` the whole buffer, so a kernel is
  written over slices with the bounds proofs of §2.6.
- **Broadcasting, by NumPy's rule** (step 10, below): `a + b` on a
  `[4, 3]` and a `[3]` adds the row to each of the four. Steps 1 to 8
  had no broadcasting, and a bias was `x.add_rows(b)`; training code
  wants it everywhere (a mean subtracted along an axis, a scale per
  channel), so "Broadcasting" below takes the rule and says what it
  costs.
- **A tensor is a value** in the ownership sense: it moves, it is
  copied by `t.copy()` only, and dropping it frees its buffer. It is
  shareable, so a task scope (docs/scopes.md) can hand rows of one to
  its tasks.

Operators come from the methods of docs/operators.md, with the shapes
it fixes: `+`, `-`, `*` and `/` element by element (`*` is the
element-wise product, as in NumPy), unary `-`, `t * k`, `k * t` and
`t / k` by a `T`. The product of matrices is `a.matmul(b)`: deox
has no `@` operator, `@` begins an attribute, and one more fixed method
shape for one operator is not worth the token. Each operator allocates
its result, as any method returning a new value does, and the in-place
forms are named, `a.add_from(b)`, `a.scale_by(k)`, for a loop that
must not allocate (and for `@noalloc`, docs/effects.md).

Element access is `t.at([i, j, k])` and `t.set([i, j, k], x)`, an index
per axis passed as a slice. `t[i, j]` is not offered: `index` has one
arity per type (docs/operators.md), and a tensor's rank is a value.
Element access is rare in tensor code; the kernels walk slices.

The rest is the vocabulary every array library has, each a method:
`sum`, `max`, `mean` over all elements or along one axis, `argmax`,
`map(f)` with a closure, `exp`, `log`, `tanh`, `sqrt`, `relu` and
`softmax(axis)`, `concat`, `stack`, `to[U]()` between element types,
and `f"{t}"`, which prints as NumPy prints.

## Broadcasting

Elementwise operations take operands of different shapes when NumPy
would, and give what NumPy gives, so that a formula read in a paper or
a PyTorch program means the same here.

```
let x = tensor.from[f32]([1.0, 2.0, 3.0, 4.0, 5.0, 6.0], [2, 3])
let b = tensor.from[f32]([10.0, 20.0, 30.0], [3])
let y = x + b                                  // [2, 3]: b added to each row
let mu = x.mean_along_keep(1)                  // [2, 1]
let centred = x - mu                           // each row less its mean
let outer = tensor.from[f32]([1.0, 2.0], [2, 1]) * b   // [2, 3]
```

**The rule.** The shapes are matched from their last axes. A shorter
shape is taken as having axes of 1 in front. Each pair of axes must be
equal, or one of them 1, and the result's axis is the other one; an
axis of 0 against 1 gives 0, and 0 against anything but 0 or 1 is a
mismatch. The result's rank is the greater of the two. An operand is
read as if repeated along each axis where it has 1 and the result has
more: its stride there is 0. Nothing is copied to do it; the kernel
walks the result and reads each operand through its strides.

| a | b | a + b |
|---|---|---|
| `[2, 3]` | `[3]` | `[2, 3]` |
| `[2, 3]` | `[2, 1]` | `[2, 3]` |
| `[3]` | `[3, 1]` | `[3, 3]` |
| `[4, 1, 5]` | `[3, 1]` | `[4, 3, 5]` |
| `[]` | `[2, 3]` | `[2, 3]` |
| `[0, 3]` | `[1, 3]` | `[0, 3]` |
| `[2, 3]` | `[2]` | a panic |

**What broadcasts.** `+`, `-`, `*` and `/`, and their tape operations
`g.add`, `g.sub`, `g.mul` and `g.div`. A tensor of rank 0, `[]`, is a scalar that broadcasts to
anything, so `t * k` and `t * tensor.full[T]([], k)` agree. The
in-place forms take what fits the left operand without growing it:
`a.add_from(b)` broadcasts `b` to `a`'s shape and panics when the
result would be larger than `a`, since `a`'s buffer is the result's.
`matmul` keeps its own shapes and does not broadcast a batch axis:
NumPy's `matmul` does, and that is a separate rule for when a batched
product is wanted. `expand` stays, the copy of what broadcasting
reads, and `add_rows` stays, now the same as `+` on its shapes.

**The mismatch** is a panic naming both shapes and the axis, counted
from the end as the rule counts: `+ of [2, 3] and [2]: the last axes
are 3 and 2, and neither is 1; to apply it along the first axis,
reshape the second to [2, 1]`.

**What it costs.** Steps 1 to 8 took no broadcasting because the rule
turns some mistakes into answers: a `[3]` of predictions less a
`[3, 1]` of targets is a `[3, 3]` with no complaint, and its mean is a
loss that trains on the wrong thing. Three things keep that case in
view. `mse` refuses a prediction and a target whose shapes differ in
anything but leading axes of 1, so a loss is never computed over an
outer product (`cross_entropy` takes its labels as indices, and has
no second shape). The `_keep` forms of the reductions, `sum_along_keep`,
`mean_along_keep` and `max_along_keep`, keep the reduced axis as 1, so
that `x - x.mean_along_keep(1)` broadcasts as it reads, where
`x - x.mean_along(1)` on a `[2, 3]` against a `[2]` is the panic
above. And a program that wants none of it writes `check_same` itself:
`tensor.same_shape(a, b)` is public.

## Kernels

A generic function is compiled once per element type (§3.1), so the
reference kernels are written once, scalar, over `T`. `f32` and `f64`
then need vector paths, and a generic body cannot write
`Simd[T, 8]`: a lane is a fixed-width number, and `T` may be any
numeric. What lets the generic `matmul` call its `f32` kernel is a
`match` on the type parameter itself:

```
pub fn (a: Tensor[T]) matmul(b: Tensor[T]) -> Tensor[T] {
    check_matmul(a.shape(), b.shape())
    match type T {
        f32 => return matmul_f32(a, b)
        f64 => return matmul_f64(a, b)
        _   => return matmul_any(a, b)
    }
}
```

Since `float` is a type of its own (#608 step 5), the 64-bit kernels
and BLAS are reached from two arms, `float` and `f64` (#955): the
kernels are written over `float` slices, which they view as `[]f64`
lanes, and the `f64` arm hands them its elements viewed as `[]float`
(SPEC §4.4), with one pass over a result to make it a `List[f64]`.
A `Tensor[f64]` gives the bits of a `Tensor[float]`, and so do
`linalg`'s products.

`match type f.type` exists for a field's type (docs/reflection.md);
step 3 allows it on a type parameter of the function or its receiver,
with each arm checked with `T` narrowed to its type and only the arm
that matches compiled per instance. The `_` arm is required when the
bound is not a union of the arms, which is how it is checked once, at
the declaration.

The vector kernels follow docs/simd.md's rules, and so mean the same
on every target: a dot product sums eight lanes with `fma` in a fixed
order and reduces them as a tree, and each output element of a
`matmul` is that dot product. Rows are split across the tasks of a
task scope when the product is large enough, which changes which core
computes an element and never the order of its sum. A test can then
hold the vector kernel to a scalar loop written in the same order, bit
for bit, rather than to a tolerance.

There is no BLAS. A program that wants OpenBLAS or Accelerate calls it
through `import "cblas.h"` (§9) over `t.data()`.

## Gradients

Reverse mode, on a tape, as a library: `std/tensor/grad`.

```
import "tensor"
import "tensor/grad"

let mut g = grad.host[f32]()                  // a grad.Tape[grad.Host[f32]]
let w = g.param(tensor.randn[f32]([2, 8], &rng))
let b = g.param(tensor.zeros[f32]([8]))
let start = g.mark()
for _ in 0..1000 {
    g.rewind(start)                           // drop last step's nodes
    let x = g.input(xs.copy())
    let h = g.relu(g.add_rows(g.matmul(x, w), b))
    let loss = g.mse(h, g.input(ys.copy()))
    g.backward(loss)?
    g.step_sgd(0.1)?                          // every param -= 0.1 * grad
}
```

- **The tape owns everything.** A node holds its value, the operation
  that made it and the indices of its inputs, and after `backward` its
  gradient. A `Var` is a node's index and the tape's identity: a
  trivial value, so it is passed and kept freely, with no borrow and
  no count. A `Var` of another tape, or of a node `rewind` dropped,
  panics with what happened.
- **Parameters come first.** `param` nodes are placed before `mark()`,
  and `rewind(mark)` drops the nodes after it and the gradients, so a
  training step reuses the tape's storage and the weights stay where
  they are. `g.value(w)` and `g.grad(w)` are borrows of the tensors.
- **Each operation is a method of the tape**, `g.matmul(x, w)`, and
  not `x * w` on `Var`s. An operator method takes two values and
  returns one (§3.1), and a `Var` cannot reach its tape without either
  a global, which tasks would share, or a `ref` handle in every `Var`,
  which costs a count and an exclusivity check per operation.
- **The set of operations is closed** and each has its backward rule
  beside it: the element-wise operations, `matmul`, `add_rows`,
  `sum` and `mean`, `relu`, `tanh`, `exp`, `log`, `softmax`,
  `cross_entropy`, `mse`, `reshape`, `transpose`, `concat`. A program
  adds an operation by giving `g.custom(inputs, forward, backward)` two
  closures.

**The gradient of a broadcast** is summed back to the operand's
shape. If `y = a + b` and `b` was read as repeated along an axis, every
element of `y` along that axis depends on the same element of `b`, so
`b`'s gradient there is the sum of `y`'s. `sum_to(d, shape)` does it:
it sums `d` over the leading axes `shape` lacks, then over each axis
where `shape` has 1 and `d` has more, keeping it as 1. The rules
become, for a result gradient `d`:

| y | da | db |
|---|---|---|
| `a + b` | `sum_to(d, a)` | `sum_to(d, b)` |
| `a - b` | `sum_to(d, a)` | `sum_to(-d, b)` |
| `a * b` | `sum_to(d * b, a)` | `sum_to(d * a, b)` |
| `a / b` | `sum_to(d / b, a)` | `sum_to(-d * a / (b * b), b)` |

where `d * b` and the others broadcast as the forward operation did,
and `sum_to` of a shape `d` already has is `d` itself, so equal shapes
cost nothing more than today. PyTorch's `sum_to_size` and JAX's
`_unbroadcast` are the same function.

A transformation of the program, Zygote's or Enzyme's, is not taken.
Reflection reads a type's fields and never a function's body
(docs/reflection.md, rule 1), the C backend is the one every program
goes through and Enzyme works on LLVM IR, and Swift's experience is
that the compiler side is larger than the rest of this sketch
together. The tape is ordinary code, checked by the ownership rules
like any other, and it is what PyTorch, candle and micrograd use.

Forward mode comes for free once docs/operators.md's `ring` is in: a
`Dual` number with `add`, `mul`, `zero` and `one` makes any function
`fn f[T: ring](x: T) -> T` give its derivative. It needs nothing from
this sketch.

## On a device

A tensor on the GPU is another type, in another package:

```
import "gpu"
import "tensor"
import "tensor/device"

let dev = gpu.open_flushing()?
let x = device.upload(dev, xs)?           // a device.Tensor[f32], a copy
let w = device.upload(dev, ws)?
let y = x.matmul(w)?.relu()?              // kernels of std/gpu, on dev
let back = y.to_host()?                   // a tensor.Tensor[f32], a copy
```

- **A separate type**, `device.Tensor[T]` in `std/tensor/device`, and
  not a storage enum inside `tensor.Tensor[T]`. std/gpu links the
  Vulkan loader, and a program that imports it needs one to link
  (docs/gpu.md): every program that adds two arrays would then need
  Vulkan. Two types also make the move visible: an operation of a host
  tensor and a device one is a type error, with the copy to write, and
  never a copy the library makes behind the call.
- **Its storage** is a `gpu.Buffer[T]` and its shape a `List[size]`,
  row-major and contiguous as on the host. The buffer holds its device,
  so a tensor keeps the device open, and dropping it frees the memory.
  `device.upload(dev, t)` copies a host tensor's `data()` into a new
  buffer, and `to_host()` reads it back into a new `tensor.Tensor[T]`:
  both copies, as a buffer is never mapped into the program
  (docs/gpu.md, "Driving the GPU").
- **The operations return a `Result`**, since a device runs out of
  memory and a host's array does not in a way a program handles; they
  are methods and not operators, as an operator returns its value
  alone. `T` is `f32`, `f16` or `bf16`, the last two kept two to a
  word and computed in `f32` (step 16); `f64` needs `shaderFloat64`,
  which the device may not have (step 17).
- **The kernels** are `@kernel` functions of the package, one
  invocation an element of the result: the elementwise operations
  with broadcasting, the strides of each operand passed in a small
  buffer; `neg`, `scale`, `relu`; `sum_along` and `sum_to`, one
  invocation an element of the result summing in order; and `matmul`,
  the tiled kernel of bench/matmul/gpu, two tiles of 16 by 16 in
  shared memory. `exp` and `log` are `math.exp_f32` and
  `math.log_f32`, written with `+ - *` so that a kernel computes them
  as the processor does (step 13), and the softmax along the last axis
  takes each line's max and sum in one kernel and each element in
  another (step 14). `tanh` is `math.tanh_f32`, a code of the map
  kernel (step 20).
- **The kernels are recorded, and run together** (step 21). An
  operation returns its tensor without waiting for the device: its
  kernels are recorded, and the device runs what is recorded, in
  order, when a tensor is read, by `to_host`, or when 64 dispatches
  are recorded or their buffers hold 16 MiB. An error the device has
  while it runs them is that read's, not the operation's. `t.flush()`
  runs them at once, for a program that wants the error, or the time,
  at a point it chose.
- **The same bits where the floats allow.** `+ - *` are correctly
  rounded on both, and `/` on the device is std/gpu's `div_f32`,
  correctly rounded in software, so an elementwise result is the
  processor's bit for bit, but that the device flushes subnormals
  (`open_flushing`) where the processor keeps them. A `matmul` element
  on the device is its `k` products summed in order without `fma`,
  since the device has no fused multiply-add that is exact; the
  processor's `f32` kernel sums eight lanes with `fma`. The two agree
  to a tolerance, and the device's agrees bit for bit with a scalar
  product in its order, which is what step 11 tests it against.
- **Gradients on the device** (step 12) keep the tape of
  `std/tensor/grad` and its rules, written once. The tape is generic
  over a backend, `grad.Tape[B: grad.Backend]`, an interface with two
  associated types, the element and the array, and the operations the
  rules call as methods of the backend, each returning a `Result`.
  `grad.host[T]()` makes a tape over `grad.Host[T]`, whose array is
  `tensor.Tensor[T]` and whose operations are the tensor's;
  `grad.on(device.backend[f32](dev))` one over `device.Tensor[f32]`.
  The interface is met by a backend and not by the arrays themselves
  for two reasons: an operation of `tensor.Tensor[T]` returns its
  value, not a `Result`, and std/grad cannot add methods to a type of
  std/tensor (SPEC §3.1), so the arrays would have needed a second
  set of methods each. A backend also holds what an array does not, the
  device to make `ones` and `zeros` on, and std/tensor/device meets the
  interface structurally, so std/tensor/grad does not import std/gpu
  and a program that trains on the processor does not link Vulkan. A
  device error during a step is kept by the tape, the nodes after it
  have no value, and `backward` and `step_sgd` return it, since a tape
  operation returns a `Var`.

## Inference

`examples/llama` runs a Llama-architecture model from a GGUF file:
RMSNorm, rotary positions, attention with a cache of keys and values,
SwiGLU, and greedy or seeded sampling, over `Tensor[f32]` with the
kernels above. A first version reads F32, F16 and Q8_0 tensors; Q8_0
weights stay quantized, and their matrix-vector product is a kernel of
its own that the example declares, not one std promises. f16 is decoded
from its bits with `f32.from_bits` arithmetic until #79 gives the type.
The tokenizer is the byte-level BPE the file carries.

GGUF is the format because a GGUF file is a header, a table of typed
keys and values, a table of tensors and the aligned data, all little
endian (`std/encoding/binary`), and it is what llama.cpp's users
already have. ONNX is a protocol-buffer graph of some two hundred
operators, which wants a runtime of its own. safetensors, a JSON header
and raw data, is a page of code once GGUF's loader exists, and is left
to the example's second version.

## Errors

The checker's, each with the edit that fixes it:

```
error: match type T has no arm for every type T may be: T is any
       numeric; add a last arm _ => ...
error: an arm of match type T names string, which T: numeric never is;
       remove the arm
error: cannot add Tensor[f32] and Tensor[f64]; convert one side,
       b.to[f32]()
```

And the library's panics, each saying what call was meant:

```
panic: + of [2, 3] and [2]: the last axes are 3 and 2, and neither is
       1; to apply it along the first axis, reshape the second to [2, 1]
panic: matmul of [2, 3] by [2, 3]: the inner sizes 3 and 2 differ;
       did you mean a.matmul(b.transpose())?
panic: reshape of [2, 3] (6 elements) to [4, 2] (8 elements)
panic: at([1, 2]) on a tensor of rank 3: give an index per axis
panic: a Var of another tape, or of a node rewind(mark) dropped
```

## Alternatives not taken

- **A dynamic element type**, as in PyTorch, candle and ggml: one type
  for every tensor of a weights file, and every mismatch of types a
  panic. Static types cost one conversion in the loader.
- **The rank in the type**, `Tensor[T, 2]`: it buys `t[i, j]` for
  matrices and costs a conversion every time a shape comes from a
  file, and an index still has one arity per type.
- **Strided views** sharing a buffer: a transpose and a slice that copy
  nothing, at the cost of every kernel taking strides and of a buffer
  shared by values that may be changed.
- **No broadcasting**, which steps 1 to 8 took: a `[3, 3]` from a
  `[3]` and a `[3, 1]` is a panic. It moves every bias and every
  normalisation to a named method, `add_rows` and the ones that would
  follow, and every formula from NumPy or PyTorch to a rewrite. Step 10
  takes the rule, with the losses' check and the `_keep` reductions
  ("Broadcasting").
- **Strict broadcasting**, only a shorter operand stretched to a longer
  one and never both, so that `[3]` and `[3, 1]` stays a panic: it
  forbids the outer product, `col * row`, which attention and every
  pairwise distance write, and differs from NumPy in the cases a test
  against NumPy would find.
- **A device inside `Tensor`**, PyTorch's `.to("cuda")`: one type for
  both, at the cost of linking Vulkan into every program that uses an
  array, and of copies the library makes when two tensors meet on
  different sides.
- **Differentiation in the compiler**: above.
- **Binding ggml** as `std/tensor`: it would make every array a foreign
  object and every operation `unsafe` beneath, and its graph-then-compute
  model would be the only one std had.

## How it would be built

Each step stands alone, with its own test:

1. **A numeric type parameter is a number.** `numeric` implies
   `trivial`, and so `copyable` (`isTrivial` and `isCopyable` in
   internal/types/types.go), and `shareable`, since every type that
   meets it is a built-in number or a named one over a number; and
   `T()` on a `numeric` parameter is its zero (`hasDefault` in
   internal/checker/expr.go), which the C generator already emits per
   instance as zeroed memory. SPEC §3.1 says so. Test:
   internal/checker/testdata/ok with a generic `full` and `sum` over
   `T: numeric` that copy `T` and start from `T()`, run under both
   backends; err cases for `T()` on an unbounded parameter and on
   `T: equatable`, refused with a message that names the bound to add.

   *Done.* A type parameter bounded by `numeric` is trivial, copyable
   and shareable (`isTrivial`, `isCopyable` and `isShareable` in
   internal/types/types.go), and `T()` on it is its zero (`hasDefault`
   in internal/checker/expr.go); the C generator compiles each instance
   with the concrete number, whose default it already emits. `T()` on
   any other type parameter is refused with a message of its own, which
   names the bound to add, rather than the struct message ("construct
   it with its fields") it had. Tested by ok/numericparam.dx, which
   copies a `T`, starts sums from `T()` over `int`, `f32`, a named
   `f64` and an empty `List[u16]`, keeps `T` in a generic struct and
   sends one through a channel to another task, under `TestPrograms`
   and `TestLLVMBackend`; and by err/numericparam.dx, `T()` on an
   unbounded and on an `equatable` parameter. SPEC §3.1 says the rule.
2. **`std/tensor`, the array.** `Tensor[T: numeric]` with `from`,
   `full`, `zeros`, `ones` (through a literal at the call), `shape`,
   `at`, `set`, `row`, `data`, `reshape`, `transpose`, `slice`,
   `concat`, `expand`, `add_rows`, the operators, the in-place forms,
   the reductions and the element functions above, `matmul` written
   once over `T`, `to[U]()` and formatting. SPEC §8.2 lists the
   package. Test: std/tensor/tensor_test.dx against values computed by
   hand, and every panic above by its message.

   *Done.* std/tensor is the package, with every name above. What
   building it settled: `t.data_mut()` is not offered, since only
   `index_mut` returns a mutable borrow (SPEC §2.9), and
   `t.into_list()` and `tensor.from_list(xs, shape)` move the buffer
   out and back instead, which is how a kernel changes a tensor it
   owns; the reductions along an axis are named `sum_along`,
   `max_along`, `mean_along` and `argmax_along`, beside `sum()` and the
   others over every element, since a method has one result type;
   `transpose` reverses the axes, as NumPy's does; `expand` matches
   from the last axis and repeats an axis of size 1; `matmul` takes a
   matrix or a vector on the right; `exp`, `log`, `tanh`, `sqrt` and
   `softmax` compute in `f64` and round to `T`, until step 4; and
   `t.shape_text()` is the shape as text, since a slice does not
   format. A type parameter bounded by `numeric` is now `formattable`
   too (`formattable` in internal/checker/expr.go and
   internal/types/reflect.go), so `format()` and the messages need no
   second bound. The `matmul` hint names `a.matmul(b.transpose())` or
   `a.transpose().matmul(b)` only when that product would multiply.
   Tested by std/tensor/tensor_test.dx, values computed by hand for
   every operation, and the message of each panic, read from the
   function that makes it; by ok/tensorshape.dx under `TestPrograms`,
   a program that dies on `x + b` with that message; and by
   ok/numericparam.dx, which now formats a `T` over `int`, `f32`, a
   named `f64` and a named `f64` with its own `format()`, under both
   backends. SPEC §8.2 lists the package, §3.1 says the rule.
3. **`match type T`.** On a type parameter of the function or its
   receiver, in the checker (exhaustiveness against the bound, `_`
   required when the bound is not a union of the arms) and in the C
   generator, which compiles one arm per instance. Test: an ok program
   whose arms print, run for `f32`, `i64` and a named number; both
   errors above in internal/checker/testdata/err.

   *Done.* `match type T` parses beside `match type f.type`, told
   apart by the `.type` that follows the handle (`Param` on
   ast.MatchExpr; the formatter and the tree-sitter grammar know it).
   The checker (internal/checker/typematch.go) takes a type parameter
   of the function or its receiver, not a constant or a unit one;
   every arm names types, joined by `|`, that the bounds allow, never
   an interface, a type with a type parameter in it, or a type an
   earlier arm named, and a last `_` is required, since no bound of a
   type parameter is a union. An arm that names one type is checked
   with `T` narrowed to it (`TypeParam.Narrow`, which `types.Identical`
   follows only while that arm is checked), so `List[T]` passes for
   `List[f32]` and the arm's `f32` comes back as the `T` the match
   gives; an arm of several types leaves `T` as it is. The C generator
   compiles, per instance, the first arm that names the bound type, or
   `_`, under a comment that says which; a named number such as `type
   Meters = f64` takes `_`. The LLVM backend needs nothing, since a
   generic instance stays C. Tested by ok/matchtypeparam.dx under
   `TestPrograms` and `TestLLVMBackend`, which prints from arms for
   `f32`, `i64`, `i32`, `u8` and a named `f64`, hands a `[]T` to a
   function of `[]f32`, gives an `f64` literal from an arm as a `T`,
   and matches the parameter of a generic struct's receiver; by
   err/matchtypeparam.dx, both errors above and the others; and by a
   case of the tree-sitter corpus. SPEC §3.1 says the rule, SYNTAX.md
   shows it.
4. **The `f32` and `f64` kernels.** Dot products, `matmul` and its
   matrix-vector case in `Simd[f32, 8]` and `Simd[f64, 4]` with `fma`,
   blocked for the cache, rows across a task scope above a size; sum,
   max and softmax over lanes. Test: each kernel held bit for bit to a
   scalar loop in the same order, for sizes that are and are not
   multiples of the width, under both backends, under arm64's qemu and
   in the portable form of `TestSimdLowerings`; a benchmark in bench/
   against the step 2 loop and against C at `-O2`.

   *Done.* std/tensor/kernels.dx holds them, and `matmul`, `sum`,
   `max` and `softmax` take them through `match type T`. A dot product
   keeps one vector of lanes, lane `l` summing with `fma` the products
   at `l`, `l + N` and so on, reduces it as `reduce_sum`'s tree of
   adjacent pairs, and adds the tail's products in order with `fma`
   (a one-lane `Simd[f32, 1]` for `f32`, since `math.fma` is `f64`'s).
   `matmul` transposes `b` once, so that a column is a row; computes
   four columns of a row at a time, each in its own vector, which reads
   the row once for four and leaves each element's order as `dot`'s;
   takes 64 columns to a block; and above `m * k * n` of 2^21 splits the
   rows into at most 16 parts across a task scope, which shares the
   operands through one `ref` and copies nothing per task
   (kernels_tasks.dx; on `os = "none"`, which has no tasks,
   kernels_flat.dx computes the rows in one pass). `sum` is
   the same with `+`; `max` takes the lanes' max and then one lane's
   with each element of the tail, so a NaN is passed over and `-0.0`
   is below `0.0` on every target, where the scalar `max` keeps the
   first of equals and a NaN at the front; `softmax` along the last
   axis takes `max` and `sum` of each line and divides in lanes, the
   exponentials alone in `f64` until there is a vector `exp`. Along
   another axis, and for every other `T`, the step 2 loops remain;
   `exp`, `log`, `tanh` and `sqrt` compute in `f64` as before. Tested
   by std/tensor/kernels_test.dx, each kernel bit for bit against a
   scalar loop written in that order, for sizes on either side of the
   lanes, for products past a block, of rows not a multiple of four,
   by a vector, of no rows or columns, and one split across tasks, a
   NaN and signed zeros in `max`; by ok/tensorkernels.dx, checksums of
   the bits of each kernel, under `TestPrograms`, `TestLLVMBackend`,
   both forms of `TestSimdLowerings` and, in `TestCrossBuildRuns`, the
   other architecture's qemu against this one's. bench/matmul times a
   512 by 512 product: on a ten-core arm64 Mac the kernel takes 12 ms,
   the step 2 loop, which a tensor of a named `f32` still takes, 1.6 s,
   and C's i-k-j loop at `-O2` 106 ms; at 1024, 284 ms against C's
   3.5 s. SPEC §8.2 says which operations are in lanes.
5. **`std/tensor/grad`.** The tape, `param`, `input`, `mark`,
   `rewind`, the operations above with their backward rules, `custom`,
   `backward`, `grad` and `step_sgd`. Test: every operation's gradient
   against central differences in `f64`; a two-layer network that
   learns XOR from a fixed seed (`std/math/random`) in a set number of
   steps; a stale `Var` and one of another tape panic.

   *Done.* std/tensor/grad is the package, with every name above and
   `scale`, `neg`, `sub` and `div`; std/tensor gains `randn(shape,
   &rng)`, which the example above uses. What building it settled: a
   `Var` holds the tape's identity, its node's index and the epoch the
   node was made in, which `rewind` ends, so a `Var` of a dropped node
   is caught even when a new node has taken its index; the identities
   come from a package-level `sync.AtomicInt`, the one way std has to
   count across tapes, so the package is not built for `os = "none"`
   (internal/checker/none_test.go lists it); `cross_entropy(logits,
   labels)` takes the class of each row as a `[]size`, PyTorch's
   convention, its rule softmax less one-hot over the rows; `sum`,
   `mean`, `mse` and `cross_entropy` give a tensor of shape `[]`, and
   `backward` refuses a loss of more than one element, naming
   `g.sum(x)` or `g.mean(x)`; a parameter the loss does not reach gets
   a gradient of zeros, so `step_sgd` and `grad` need no case for it;
   and the panic of a misused `Var` is two messages, one for another
   tape and one for a dropped node, each naming the operation. Tested
   by std/tensor/grad/grad_test.dx: every operation's gradient against
   central differences in `f64`, through a weighted sum so that each
   element has a gradient of its own, a value used twice, a custom
   operation and a chain of them; a network of 8 tanh units that
   learns XOR from `random.seed(42)` in 2000 steps of SGD; a
   parameter the loss does not reach; a rewind that keeps the
   parameters; and the messages of the refusals, read from the
   function that makes them. ok/gradstale.dx, under `TestPrograms`, is
   a program that dies of a stale `Var`. SPEC §8.2 lists the package.
6. **`f16` and `bf16` elements**, after #79: `Tensor[f16]` and
   `Tensor[bf16]` as storage, `to[f32]()` and back, and the kernels
   converting a block of lanes at a time. Test: round trips over every
   bit pattern of `f16`; `matmul` of f16 inputs equal to the `f32`
   product of their conversions.

   *Done.* `Tensor[f16]` and `Tensor[bf16]` needed nothing of their
   own, since `numeric` holds both and every generic method computes
   on them as the scalar does, widened and rounded per operation. What
   is new is in kernels.dx: `widen_f16` and `widen_bf16` load eight
   lanes and convert them with `as Simd[f32, 8]`, `narrow_f16` and
   `narrow_bf16` the other way, the tail as the scalar `as`. `to[U]()`
   takes them between `f32` and either format, through a `match type
   U` inside the `match type T`. `matmul`, `sum`, `max` and `softmax`
   along the last axis widen their operands once, call the `f32`
   kernel, and round each result once, so a `matmul` is the `f32`
   product of its operands' conversions, by construction, and a `sum`
   is rounded once rather than at each addition as the scalar loop
   would; the cost is an `f32` copy of the operands, small beside the
   `m * k * n` of a product. Tested by std/tensor/half_test.dx: every
   bit pattern of `f16` and of `bf16` to `f32` and back, each lane bit
   for bit the scalar's, a NaN as a NaN; every point halfway between
   neighbouring `f16`s and the `f32`s beside it, a sample of `bf16`'s,
   narrowed as the scalar narrows; `matmul` of both formats, by a
   matrix and by a vector, for the step 4 shapes, `sum`, `max` and
   `softmax` against the `f32` kernels of the conversions; and a
   `max` past NaNs. ok/tensorkernels.dx gains checksums of an `f16`
   and a `bf16` product and of the conversions, which `TestPrograms`,
   `TestLLVMBackend`, both forms of `TestSimdLowerings` and
   `TestCrossBuildRuns` compare. SPEC §8.2 says so.
7. **`examples/llama`.** The GGUF reader, the model, the tokenizer and
   the sampler, with an expected output in internal/cgen/cgen_test.go.
   Test: a GGUF of a tiny model with weights from a fixed seed, written
   by the test, run by the example and by a reference in Python with no
   dependencies (tests already compare with python), the logits within
   1e-4 of each other since Python's floats are `f64`, and the greedy
   tokens equal; the same model with Q8_0 weights, its tokens equal to
   llama.cpp's when `llama-cli` is installed and skipped, saying so,
   when it is not.

   *Done.* examples/llama is five files: gguf.dx reads the header, the
   keys and values and the tensor table, every count checked against
   the file's length; weights.dx reads F32 and F16 tensors into a
   `Tensor[f32]`, F16 through `f16.from_bits` now that #79 gives the
   type, and keeps Q8_0 ones quantized, whose matrix-vector product
   quantizes its input to Q8_0 too and sums each block's products as
   integers, as llama.cpp's CPU does; model.dx is RMSNorm, rotary
   positions on adjacent pairs (llama.cpp's for this architecture),
   attention over grouped key heads with a cache, and SwiGLU, each
   matrix by a vector through `Tensor.matmul`; bpe.dx is GPT-2's
   byte-level BPE, its split into words written out by hand for ASCII,
   a byte past ASCII taken for a letter; main.dx samples greedily, or
   from the softmax over `-temp` with `-seed`, and stops at the end of
   text or of the context. It prints the prompt's tokens, the tokens
   it made and their text with the bytes that are not printable
   escaped, and with `-logits` every step's logits. Tested by
   `TestLlama` (internal/cgen/llama_test.go), over a model of two
   layers, an embedding of 64, four heads over two key heads and a
   vocabulary of 295, written by llamaGGUF from a fixed seed, its
   embeddings in F16: the greedy output under both backends is
   `llamaWant` in cgen_test.go, and the Q8_0 model's `llamaQ8Want`;
   the logits within 1e-4 of testdata/llama_ref.py's, Python in `f64`
   with nothing past its standard library (7e-6 apart on arm64), and
   the tokens equal; breaking the sign of the rotation fails it. The
   Q8_0 model is held to llama.cpp's `llama-completion` or
   `llama-cli`, with an `f32` cache of keys and values, on the CPU and
   without flash attention, and skipped, saying so, when neither is
   installed or the `llama-cli` is one that only chats. Against
   llama.cpp at ad6c668 its sixteen tokens are equal, and so are the
   F32 model's; with flash attention on, llama.cpp's default on the
   CPU, the Q8_0 model's sixth token differs, its softmax summed in
   another order picking the other side of a near tie. The Q8_0
   model is not held to Python: the reference's activations, in
   `f64`, round to other integers than the example's `f32` ones at a
   few places, which changes the logits by a few hundredths and soon
   the tokens.
8. **Binding llama.cpp.** `examples/llamacpp`, `import "llama.h"`
   (§9) with `link "llama"`, an owned model and context whose `drop`
   frees them, and generation of a few tokens. Test: skipped, saying
   so, when the header is not found; otherwise the greedy tokens of
   step 7's model equal the example's. What `deox bind` cannot bind in
   `llama.h` is listed here when it is done.

   *Done.* examples/llamacpp is one file: `import "llama.h"` bound when
   it is checked, `link "llama"`, a `Model` and a `Context` that own
   llama.cpp's pointers and free them in `drop`, the context made after
   the model so that it is dropped first. It loads on the CPU, makes a
   context without flash attention and with an `f32` cache of keys and
   values, tokenizes with the special tokens, decodes the prompt as one
   batch and each token after it alone, takes the greatest logit, and
   prints examples/llama's three lines. Tested by `TestLlamaCpp`
   (internal/cgen/llamacpp_test.go) on step 7's two models under both
   backends: the prompt's tokens and the greedy tokens are `llamaWant`
   and `llamaQ8Want`, examples/llama's, against llama.cpp ad6c668; it
   is skipped, saying so, when clang does not find `llama.h`, looking
   in Homebrew's prefix on macOS as TestGrid does. `deox bind` binds
   239 of `llama.h`'s functions; what it cannot bind is left opaque or
   out: `llama_model_kv_override`, whose value is an anonymous union
   (used through pointers), `ggml_opt_optimizer_params`, whose `adamw`
   is an anonymous struct, and so `llama_opt_init`, which takes it by
   value. The `ggml_type` constants are not bound, since `llama.h`
   uses the type and not its values: the example writes
   `GGML_TYPE_F32` as `0`.

9. **The sketch of #459.** This page's "Broadcasting", the gradient
   of a broadcast in "Gradients", and "On a device".

   *Done.* NumPy's rule as it is, tested against NumPy in step 10; the
   gradient summed back by `sum_to`; device tensors as a type of their
   own in `std/tensor/device`, over `gpu.Buffer[T]`, compared with the
   processor bit for bit but for subnormals and `matmul`'s order.
10. **Broadcasting.** The rule in `+ - * /` of `tensor.Tensor[T]` and
    in the in-place forms; `sum_to`; the `_keep` reductions; the tape's
    four rules through `sum_to`, and `mse`'s check.
    Tested against NumPy's results on the same inputs: shapes of every
    case of the table, the values written out by a script run once and
    checked in, and the gradients against finite differences and
    against `numpy`'s sums over the broadcast axes.

    *Done.* `+ - * /` keep their loop for one shape and broadcast
    otherwise (`zip`), walking the result a row at a time over its last
    axis, each operand's row found from the row's number with a stride
    of 0 where it has 1 (`row_offset`), so that only the result is
    allocated; `add_from`, `sub_from` and `mul_from` broadcast the right
    operand into the left one's shape and allocate nothing.
    `broadcast_shape`, `same_shape` and `sum_to` are public, with
    `sum_along_keep`, `mean_along_keep` and `max_along_keep`. The tape's
    `add`, `sub`, `mul` and `div` sum each operand's gradient back with
    `sum_to`, and `mse` refuses shapes that differ in more than leading
    axes of 1, and sums its gradients back over those. SPEC's paragraph
    on `tensor` says so. Comparing with NumPy found that `neg` was
    `T() - x`, which makes `+0` of a zero where IEEE 754 and NumPy make
    `-0`; it is `-x` now.

    Tested by `std/tensor/broadcast_test.dx` and
    `std/tensor/grad/broadcast_test.dx` against
    `std/tensor/grad/testdata/numpy/numpy.txt`, which `make.py` beside it
    wrote with NumPy 2.3.5: fifteen pairs of shapes, three of them
    refused, among them a scalar, an axis of 0, an outer product and
    axes of 1 on both sides. For each, the broadcast shape; `+ - * /`
    both ways round; the in-place forms where the left operand does not
    grow; `sum_to`; the `_keep` reductions along each axis; and the
    gradient of each operand through the tape. The operands are small
    integers, so every value is NumPy's bit for bit, the quotients being
    one correctly rounded division each, but for the gradients of `/`,
    sums of quotients in an order NumPy chooses, held to a relative
    `1e-12`. The tape's four operations are also checked against
    central differences on a column against a row, a scalar against a
    matrix and a leading axis added, and `mse` on a `[1, 3]` against a
    `[3]`. The file lives under `grad` because a package embeds only
    what is below its own directory. ok/tensorshape.dx under
    `TestPrograms`, which died on a `[2, 3]` plus a `[3]`, now prints
    their sum and dies on a `[2, 3]` plus a `[2]`, with the message
    above.
11. **Device tensors.** `std/tensor/device`: upload, `to_host`, the
    elementwise kernels with broadcasting, `relu`, `sum_along`,
    `sum_to` and `matmul`, on `gpu.cpu()` and on lavapipe in CI. Tested
    against the processor bit for bit where "On a device" says the
    floats allow, and against a scalar product in the device's order
    for `matmul`.

    *Done.* `std/tensor/device` holds `device.Tensor[T]`, a `List[size]`
    of dims, a `gpu.Buffer[T]` and the `gpu.Device` it is on, with
    `upload(dev, t)`, `to_host()`, `shape`, `len` and `reshape`, which
    moves the buffer. `add`, `sub`, `mul` and `div` broadcast as the
    host's do; `neg`, `scale` and `relu`; `sum_to` and `sum_along`; and
    `matmul` of a matrix or a vector. Each runs a `@kernel` of the
    package: one for equal shapes, one that finds each operand's
    element from the result's index and the strides in a small buffer
    of `u32`s, one for the three unary operations, one that sums each
    element of the target over the axes it lacks or has as 1, in the
    tensor's order, and for `matmul` the tiled kernel of
    bench/matmul/gpu, padded at the edges with zeros, which add nothing
    to a sum that starts at `+0`, and a second kernel that puts its
    blocks in row-major order. `T` is generic, and each operation's
    `match type T` runs the `f32` kernels: `upload` refuses any other
    type with `gpu.Error.Unsupported`, and a tensor of no elements with
    `gpu.Error.Empty`, since a buffer holds at least one.

    The tests found a bug of std/gpu's. Whether a kernel calls
    `gpu.barrier()` was decided when its `run` was checked, and a
    kernel declared after the function that runs it had not been
    checked yet. So `gpu.cpu()` ran its group one invocation after
    another, each passing the barrier alone, and `matmul` read tiles
    the others had not written. The C generator now asks
    (`checker.KernelBarriers`) once every body is checked, and
    std/gpu's workgroup_test.dx has a kernel declared after its run.

    Tested by `std/tensor/device/device_test.dx` on `gpu.cpu()` and on
    a Vulkan device opened with `gpu.open_flushing()`, lavapipe in CI
    and a Radeon here. Every operation is compared with
    `tensor.Tensor`'s on the same inputs, pseudo-random `f32`s between
    -10 and 10, far from the subnormals the device flushes:
    - the element-wise operations over nine pairs of shapes, equal or
      broadcast both ways, a scalar among them, bit for bit;
    - `neg`, `scale` and `relu`, with `+0` and `-0` among the inputs,
      bit for bit;
    - `sum_to` five shapes and `sum_along` each axis, bit for bit;
    - `matmul` of five pairs, square, ragged at every edge, a single
      row or column, and a vector, bit for bit against a scalar
      product in its order and to a relative `1e-4` against
      `tensor.Tensor`'s `fma` kernel;
    - `upload`'s two refusals.

    All pass under both backends and under `-effects`. The package is
    in the lists of what links Vulkan and what is hosted, and the
    Android emulator and the iOS simulator skip it as they skip
    std/gpu.
12. **A training run.** The tape over the array interface; an example
    trains a small model, a multilayer perceptron on a dataset made in
    the program, on the processor and on the device, to the same loss
    within a tolerance; the times of both recorded in this page.

    *Done.* `grad.Tape[B: grad.Backend]` is generic over a backend
    ("On a device", above): `grad.Backend` declares the element and
    the array as associated types and 35 operations, the tensor's own
    and the five gradients whose arithmetic is on the element type,
    `sum`'s, `mean`'s, `mse`'s, `relu`'s and the cross entropy's, since
    an associated type takes no bound and generic code cannot multiply
    a `B.Elem`. `grad.Host[T]` runs
    `tensor.Tensor[T]`'s operations, so the host's gradients are the
    ones before the change bit for bit, NumPy's test of step 10
    included. `grad.host[f32]()` replaces `grad.Tape[f32].new()`, and
    `backward` and `step_sgd` return a `Result`.

    `device.Backend[T]` runs the operations with a kernel on the device,
    with three new ones: a copy, `transpose` (each element read through
    the reversed strides), and `relu`'s gradient. `exp`, `log`, `tanh`,
    the softmax, the cross entropy and its gradient, `concat` and
    `slice` run on the host with `tensor.Tensor`'s and `grad.Host`'s
    own, a copy each way, as std/gpu has no math functions; so do the
    scalars of the `sum`, `mean` and `mse` rules. `sum_to` to a
    tensor's own shape is now a copy, as the host's is: a sum from
    `+0` turned `-0` into `+0`.

    The checker could not see `Tape[Host[f64]]`'s associated types
    when it came from a function's result, `host[T]()`'s
    `Tape[Host[T]]`, as no bound check had recorded them for that
    instance. `types.Subst` now infers an associated type from the
    concrete type's methods, as the bound check does, when none is
    recorded.

    Tested by `std/tensor/device/train_test.dx` on `gpu.cpu()` and on
    a Vulkan device: a loss through every operation but `custom`, whose
    value and the three parameters' gradients agree with the host's to
    a relative `1e-4`; and a perceptron of 2 inputs, 16 hidden units
    and 3 classes, trained 40 steps of SGD from the same weights on 64
    points of a dataset made in the test, whose loss at every step is
    within `1e-3` of the host's, and whose weights after the last step
    are too. Under both backends and `-effects`, with std/tensor/grad's
    own tests, unchanged but for the API.

    `bench/train/train.dx` is the example: the same perceptron, its
    batch, width and number of steps given on the command line, timed
    on the processor and the device. On an AMD Ryzen AI Max+ 395 and
    its Radeon 8060S (RADV), the milliseconds of a step, under `-O`,
    the uploads excluded, with the same loss on both to the digits
    printed but in the last row:

    | batch | hidden | processor | Radeon 8060S | `gpu.cpu()` |
    |---|---|---|---|---|
    | 128 | 32 | 0.18 | 9.4 | 66 |
    | 1024 | 256 | 10 | 13 | |
    | 4096 | 512 | 44 to 76 | 43 | |
    | 3072 | 1024 | 135 to 150 | 45 | |

    The processor's times vary with the load of the machine, which ran
    other builds. Small, the device loses: a step is some forty
    dispatches, each allocating its result, uploading its shape and
    waiting for the device, about a quarter of a millisecond each,
    and the cross entropy goes to the host and back. It wins from a
    few million multiplications a step, three times faster at the
    largest that std/gpu dispatches: an element-wise kernel runs in
    groups of 64, and `run` refuses more than 65,535 groups, so a
    tensor of more than 4,194,240 elements cannot be computed on the
    device (open questions).

Steps 13 to 17 are #744's: device tensors beyond `f32`, and `exp`,
`log` and the softmax, with their gradients, as kernels. The persona
page gives them as the reason the machine-learning persona would not
pick deox yet. The user settled five choices on the issue:
- `exp` and `log` are one faithful deox implementation, used by the
  processor's `f32` kernels as well as the device's, rather than
  correctly rounded `f32` or the hardware's functions, which are named
  `fast_exp` and `fast_log`;
- `f16` and `bf16` are stored on the device and computed in `f32`, the
  host's rule, rather than with `shaderFloat16`;
- an `f64` tensor is refused on a device without `shaderFloat64`, and
  `exp` and `log` on the device are `f32` only, `f16` and `bf16`
  through it;
- the softmax is one invocation per row, in the host's order;
- the gradients of `exp`, `log` and the softmax run on the device, and
  so does the cross entropy, through the log of the softmax.

13. **`exp` and `log` written once, for the processor and the device.**
    `math.exp_f32` and `math.log_f32`, deox functions that use only
    `+ - *` and integer operations: a range reduction by `ln 2` in two
    parts, a polynomial, and the exponent put back by its bits. A kernel
    may call them, since a function whose signature holds only a
    kernel's values runs on a device (docs/gpu.md), and `+ - *` are
    correctly rounded there with `NoContraction`. So they give the same
    bits on the processor, on `gpu.cpu()` and on every Vulkan device,
    which libm's do not promise. They are faithful, within one ulp of
    the exact result. `gpu.fast_exp` and
    `gpu.fast_log` are GLSL.std.450's `Exp` and `Log`, named as
    `fast_div` is, for a program that wants the hardware's. Test:
    - every `f32` input, all 2^32, against libm's `f64` `exp` and `log`
      rounded to `f32`, within one ulp. This is a local run, a few
      minutes on the processor, whose count of results that differ by
      one ulp this page records; CI runs one input in 4,096 of them;
    - the special inputs: NaN, the infinities, the zeros, the
      subnormals, and the thresholds where `exp` overflows to infinity
      and underflows to zero;
    - a kernel over 2^20 of those inputs on lavapipe and on
      `gpu.cpu()`, the processor's bits for bit, but where the device
      flushes a subnormal (`open_flushing`).

    *Done.* std/math/expf.dx holds `exp_f32` and `log_f32`, Cephes's
    polynomials evaluated in `f32` with `+ - *` alone: `exp` reduces
    by `ln 2` in two parts, found by adding `1.5 * 2^23` and reading
    the low bits, and scales by `2^k` in two products of which only
    the second rounds, to a subnormal below `2^-126`; `log` splits off
    the exponent by its bits, a subnormal first scaled by `2^23`. The
    constants are written as their exact decimal values. Neither is
    `@realtime`, whose overflow checks refuse even `-23`.

    Every `f32` input, run under `-O` on the processor against glibc's
    `f64` `exp` and `log` rounded to `f32`: `exp_f32` is at most
    0.9866 ulps from the exact result, at 59.2802, and differs from
    the rounded `f64` at 18,084,321 inputs; `log_f32` at most 0.8291
    ulps, at 0.699977, and differs at 13,667,027. None is an ulp off.
    A C version of the same code, built with `-ffp-contract=off`, gave
    the same bits.

    std/math/expf_test.dx takes one input in 4,096, holds each to
    under an ulp and pins the bits of the whole sample, so a target
    whose arithmetic differed would fail; and the special values: the
    largest finite result, at 88.72283172607421875, the first
    infinite, the smallest subnormal and the zero past it, NaN, the
    infinities and the zeros. std/gpu/expf_test.dx runs both in a
    kernel over the same sample, subnormals left out, on `gpu.cpu()`
    and on a device opened with `open_flushing()`, and every result
    but a subnormal one is the processor's bit for bit, on lavapipe
    and on a Radeon 8060S (RADV). `gpu.fast_exp` and `gpu.fast_log`
    are GLSL.std.450's `Exp` and `Log`, `f32` only since GLSL has no
    `f64` form, and the C library's `expf` and `logf` on the
    processor; their test holds them to `1e-5` of `math.exp` and
    `math.log`. Both pass under both backends and `-effects`. A kernel
    that calls a builtin of `math` other than `sqrt` is refused with a
    message that now names `exp_f32` and `log_f32`.
14. **`exp`, `log` and the softmax on the device.** `device.Tensor[f32]`
    gains `exp`, `log` and `softmax` along the last axis, each a
    `@kernel` of std/tensor/device. `tensor.Tensor[f32]`'s `exp`, `log`
    and `softmax_f32` switch to `math.exp_f32` and `math.log_f32`, so
    the processor and the device give one answer. That changes the
    host's bits from today's, which rounded libm's `f64` to `f32`, by
    at most one ulp. The softmax is one invocation per row: the row's
    maximum, then the exponentials of the differences, their sum in
    order and the divisions through `div_f32`, which is the order of
    the host's `softmax_f32`. Test:
    std/tensor/device's tests, bit for bit against `tensor.Tensor[f32]`
    for `exp` and `log` over the inputs of step 11 and step 13's
    special values; the softmax over rows of 1, 7, 64 and 1,000
    elements, a row of equal values, a row holding `-inf` and one
    holding a NaN; under both backends and `-effects`. The time of a
    softmax of 1,024 rows of 1,024 elements, on the processor and the
    device, goes in this page.

    *Done.* `device.Tensor[T]` gains `exp` and `log`, two more codes of
    the map kernel, which call `math.exp_f32` and `math.log_f32`, and
    `softmax(axis)` along the last axis, which panics for another and
    says to transpose. A kernel may write its `mut` buffer only at its
    own invocation's index, so the softmax is two kernels: one an
    invocation a line, which takes the line's max and the sum of the
    exponentials less it, eight lanes of `+0` each adding every eighth
    element, then the lanes in a tree of adjacent pairs and the tail
    one by one, as `sum_f32`'s `Simd[f32, 8]` adds them; and one an
    element, which computes its exponential again, to the same bits,
    and divides it by its line's sum. The max is a scalar `lane_max`
    that takes a `Simd` lane's rules, NaN skipped and `-0` below `+0`,
    which are associative, so a line's max does not depend on the
    order its elements meet. `device.Backend[T]` runs `exp`, `log` and
    a softmax along the last axis on the device; along another, still
    on the host. On the processor, `tensor.Tensor`'s `exp` and `log`
    use `exp_f32` and `log_f32` for `f32`, and for `f16` and `bf16`
    through `f32`; `f64` keeps libm's. `softmax_f32` takes
    `exp_f32(x - max)`, the difference rounded in `f32`, where it took
    libm's `exp` of the difference in `f64`.

    Tested by `std/tensor/device/device_test.dx` on `gpu.cpu()` and on
    a device opened with `open_flushing()`: `exp` over four shapes of
    step 11's inputs and `log` over their magnitudes, and each over
    its edges, the zeros, the infinities, NaN, the largest finite
    `exp`, `-87`, near 1 for `log`; the softmax of lines of 1, 7, 8,
    64 and 1,000 elements, a rank-3 tensor, a line of equal values,
    and lines holding two `-inf`s and a NaN; every result the
    processor's bit for bit, a NaN for a NaN. std/tensor's
    `softmax_f32_in_order` now builds its reference with `exp_f32`.
    std/tensor, std/tensor/device and std/tensor/grad pass under both
    backends and `-effects`, on a Radeon 8060S (RADV) here and on
    lavapipe in CI.

    A softmax of 1,024 lines of 1,024 elements, under `-O`, the best of
    five runs, three times, on a machine whose load average was near
    50 from other builds: 7.7 to 8.6 ms on the processor, 2.5 to 4.0 ms
    on the Radeon 8060S, the upload and the read back excluded.
15. **Their gradients, and the cross entropy, on the device.**
    `device.Backend[f32]` runs the rules of `exp` (the gradient times
    the result, kept from the forward pass), of `log` (the gradient
    over the input, through `div_f32`) and of the softmax (per row,
    `y * (g - sum(g * y))`, the sum in order) as kernels. The cross
    entropy becomes the log of the softmax picked at each label, so a
    training step no longer goes to the host and back. Test:
    train_test.dx's loss and gradients through every operation, now
    held to the host bit for bit where both use the same kernels and
    to the tolerances of step 12 where `matmul` is in the path; the
    perceptron trained as in step 12. bench/train's table is measured
    again, with the round trip gone.

    *Done.* The rules of `exp`, `log` and the softmax were already the
    backend's `mul`, `div`, `sub` and `sum_along`, so step 14 put them
    on the device. What went to the host and back was the cross
    entropy: `device.Backend` now takes each row's softmax with step
    14's kernels, then `ce_kernel`, one invocation that adds
    `-log_f32` of each row's probability at its label, the rows in
    order, and divides by `m`; and `ce_grad_kernel`, one invocation an
    element, the probability less 1 at its row's label, times `d / m`.
    `grad.Host`'s cross entropy for `f32` now sums in `f32` with
    `log_f32`, in that order, where it summed libm's `log` in `f64`; the
    other types keep the `f64` sum. A softmax along another axis than
    the last, `tanh`, `concat` and `slice` still run on the host.

    Tested by `std/tensor/device/train_test.dx`'s
    `the_cross_entropy_and_its_gradient_are_the_hosts`: the loss and
    the gradient of logits of 1 by 2, 8 by 3, 64 by 10 and 300 by 17,
    each the host's bit for bit, on `gpu.cpu()` and on a device; and
    step 12's tests, unchanged, within their tolerances. std/tensor,
    std/tensor/device and std/tensor/grad pass under both backends and
    `-effects`.

    bench/train, its step timed before and after steps 14 and 15, one
    build of each run in turn, twice, on the machine of step 12 with a
    load average of 20 to 40 from other builds: on the Radeon, 10 to 13
    ms a step at a batch of 128, 16 to 25 at 1,024 by 256, 37 to 49 at
    4,096 by 512 and 42 to 50 at 3,072 by 1,024, before and after
    alike, within the noise; the losses are those of step 12. The
    round trip was not where the time went: a step is still some forty
    dispatches, each allocating its result and waiting for the device
    (open questions, "Asynchrony on the device").
16. **`f16` and `bf16` device tensors.** `device.Tensor[f16]` and
    `device.Tensor[bf16]` store their elements two to a `u32` word, in
    the host's byte order, so `upload` and `to_host` copy the bytes as
    they are. A kernel unpacks a pair with integer operations, computes
    in `f32` and rounds each result once, ties to even, as
    `tensor.Tensor[f16]` does (step 6). Each invocation writes the two
    elements of its word, so no two write the same word, and a tensor
    of odd length has a pad element that nothing reads. The device
    needs neither `shaderFloat16` nor 16-bit storage, so every device
    runs them. `exp`, `log` and the softmax go through
    the `f32` functions, as on the host. Test: every bit pattern of
    `f16` and of `bf16` through `upload` and `to_host` unchanged; the
    element-wise operations, `exp`, `log` and the softmax bit for bit
    against `tensor.Tensor[f16]` and `[bf16]`; `matmul` bit for bit
    against a scalar product of the `f32` conversions in the device's
    order, and to a tolerance against the host's `fma` kernel, as in
    step 11; on lavapipe, `gpu.cpu()` and the macOS runner.

    *Done.* A device tensor's buffer now holds `u32` words for every
    element type, since a kernel cannot take a buffer of 16-bit floats:
    an `f32` each, its bits, which every kernel reads with
    `f32.from_bits` and writes with `f32.to_bits`, free in SPIR-V; or two
    `f16`s or `bf16`s, the first in the low half, packed by `upload` and
    unpacked by `to_host`. An operation on an `f16` or `bf16` tensor
    widens it to an `f32` tensor with `widen_kernel`, exactly, runs the
    `f32` operation, and rounds the result with `narrow_kernel`, one
    invocation a word, to nearest even; both are the runtime's
    `dx_f16_to_f32`, `dx_f16_from_f32` and their `bf16` kin, written in
    integers. That is `tensor.Tensor`'s rule for these types, an
    operation computed in `f32` and rounded once, but for `sum_to`,
    whose host loop adds in `T`, rounding each sum: `sum_kernel` takes
    a kind and rounds its sum to it after each addition. A copy moves
    the words as they are; a transpose widens and narrows, so a
    signalling NaN comes back quiet, where the host's moves its bits.
    `upload` refuses any other type than `f32`, `f16` and `bf16`. The
    cross entropy's kernels are `f32` only, so a tape trains on `f32`
    device tensors.

    Tested by `f16_and_bf16_tensors_are_the_processors` in
    `std/tensor/device/device_test.dx`, on `gpu.cpu()` and on a device:
    every bit pattern of `f16` and of `bf16`, and an odd count, through
    `upload` and `to_host` unchanged; for each type, `+ - * /` over
    four pairs of shapes, broadcast or not, `neg`, `scale`, `relu`,
    `exp`, `log`, the softmax, `sum_to` both ways, `transpose` and a
    copy, each `tensor.Tensor`'s bit for bit, a NaN for a NaN; and
    `matmul` bit for bit against the `f32` scalar product of the
    conversions in the device's order, rounded once, and within 1% of
    `tensor.Tensor`'s. std/tensor, std/tensor/device and
    std/tensor/grad pass under both backends and `-effects` on a
    Radeon 8060S (RADV) here, and on lavapipe in CI.
17. **`f64` device tensors.** On a device with `shaderFloat64`, which
    lavapipe and RADV have, `device.Tensor[f64]` runs the `f64`
    kernels gpugen already writes (docs/gpu.md, step 5). On one
    without, MoltenVK's among them since Metal has no `f64`, and many
    phones' GPUs, `upload` of an `f64` tensor is
    `gpu.Error.Unsupported`, as an `f64` kernel already is there, and
    the program keeps its `f64` work on the processor. `exp` and `log`
    on `f64` stay on the processor: the device's are `f32` only. Test:
    the operations of step 11 on `f64`, bit for bit against the host's
    on lavapipe; the refusal on the macOS runner. This step also
    updates the persona page's "not yet a fit if" line for machine
    learning.

    *Done.* An `f64` element is two words of the buffer, the low one
    first. `upload` refuses an `f64` tensor with
    `gpu.Error.Unsupported` on a device for which std/gpu's new
    `Device.has_f64()` is false, which is a Vulkan device without
    `shaderFloat64`, and says to keep the tensor on the processor or
    convert it; `gpu.cpu()` has them. The element-wise operations, the
    broadcast ones, `neg`, `scale`, `relu`, `sum_to`, `transpose`, a
    copy and `matmul` have `f64` kernels, each invocation computing its
    element and writing the half of it that is its word, since a kernel
    writes its own index alone; `matmul` is a plain loop of its `k`
    products in order, not the tiled kernel. `exp`, `log` and the
    softmax of an `f64` device tensor panic and say to take them on the
    processor, as the user decided on #744. The persona page's line is
    the site's to change (htdocs), and is left to it.

    Tested by `f64_tensors_are_the_processors_or_refused`: on a device
    without `f64`, the refusal and its message; on one with, `+ - * /`
    over three pairs of shapes, `neg`, `scale`, `relu`, `sum_to` both
    ways, `transpose`, a copy and the round trip, each
    `tensor.Tensor[f64]`'s bit for bit, and `matmul` of a matrix and
    of a vector bit for bit against a scalar product in order and
    within `1e-12` of `tensor.Tensor`'s. `gpu.cpu()` and the Radeon
    8060S have `f64`; the refusal runs on the macOS runner in CI.
    std/gpu, std/tensor, std/tensor/device and std/tensor/grad pass
    under both backends and `-effects`.

Steps 18 to 21 are [#798](https://github.com/poolpOrg/deox/issues/798)'s:
step 15 found that a training step on the device costs its dispatches,
some forty, each built and waited for, and not the trips to the host.
Each is measured with bench/train before and after. The user was away
when they were planned; their design choices were made by the author
and are listed in the open questions for the user's review.

18. **Pipelines kept per device.** std/gpu's `run` built a shader
    module, its two layouts and a compute pipeline for every dispatch
    and destroyed them after it (docs/gpu.md, step 4, left this for a
    benchmark). The device now keeps them, by the module's words, its
    entry point and its bindings, until it is dropped; nothing in the
    API changes. Test: a kernel run again builds nothing and another
    builds its own, each still computing what it did; std/gpu's and
    std/tensor/device's tests; bench/train before and after.

    *Done.* `gpu.Device`'s core holds a map from a hash of a module's
    words, entry point and binding count to its `Pipe`: the shader
    module, the descriptor set layout, the pipeline layout and the
    pipeline, and the words, entry and count they were built from,
    which a hit is compared with, so that two modules never share one;
    a pipeline whose hash another's has is built, used and not kept.
    `run_spirv`, which every kernel's dispatch goes through, looks the
    pipeline up and builds it on a miss, destroying what it built if a
    call fails; the descriptor pool, command pool and fence are still a
    dispatch's own. The core destroys the pipelines before the device.
    A device stays in one task (a `ref mut`), so the map needs no lock.

    Tested by std/gpu's `a_device_keeps_the_pipelines_it_built`: a
    kernel run four times with different arguments builds its pipeline
    once, another kernel builds one more and keeps it, and every result
    is right; std/gpu and std/tensor/device pass under both backends
    and `-effects`, on a Radeon 8060S (RADV) here and on lavapipe in CI.

    bench/train on the Radeon, the milliseconds of a step, before and
    after, each build run in turn, twice, on a machine with a load
    average near 20 from other builds, so the spread is wide:

    | batch | hidden | before | after |
    |---|---|---|---|
    | 128 | 32 | 27 to 66 | 11 to 13 |
    | 1024 | 256 | 18 to 29 | 15 |
    | 4096 | 512 | 51 to 64 | 32 to 40 |
    | 3072 | 1024 | 46 to 55 | 36 to 47 |

    The processor's times did not change, and the losses are the same.
    What remains of a dispatch is its descriptor pool, command pool,
    fence, the two small buffers of its status and arguments, and the
    wait; steps 19 and 21 take those.
19. **Result buffers reused.** Each operation allocates its result
    with `vkAllocateMemory`, and each dispatch two small buffers more.
    A device keeps the buffers that were dropped, by size class, and
    hands them out again, zeroed where `zeroed` is asked for. Test:
    `allocated()` back to what it was once every tensor is dropped;
    buffers of each size class reused; std/gpu's and std/tensor/device's
    tests; bench/train.

    *Done.* A Vulkan buffer is made at its size class, a power of two
    from 256 bytes, and bound at its own size, so a kernel's `len()` is
    unchanged. When it is dropped its device keeps it, mapped, unless
    it already keeps eight of its class, and `alloc` hands out a kept
    one of the class before making one: so do a dispatch's status and
    argument buffers, which come and go with each `run`. `allocated()`
    counts the live buffers alone, and the new `pooled()` the kept
    ones, which the device frees when it is dropped. `zeroed` zeroes a
    reused buffer as it does a new one. `gpu.cpu()`'s buffers, host
    memory from `calloc`, are not kept.

    Tested by std/gpu's `a_device_reuses_the_buffers_dropped`: a buffer
    dropped leaves `allocated()` where it was and `pooled()` higher; a
    buffer of the same class takes it back, `zeroed` reading zeros where
    the last owner wrote ones; twelve of one class dropped together
    leave eight kept. std/gpu, std/tensor/device and std/tensor/grad
    pass under both backends and `-effects` on the Radeon 8060S.

    bench/train on the Radeon, the milliseconds of a step, before and
    after, each run in turn, twice, at a load average near 25:

    | batch | hidden | before | after |
    |---|---|---|---|
    | 128 | 32 | 6.7 to 7.9 | 4.6 to 5.0 |
    | 1024 | 256 | 11.8 to 12.6 | 9.6 to 11.9 |
    | 4096 | 512 | 41.0 to 41.4 | 27.3 to 28.8 |
    | 3072 | 1024 | 41.0 to 44.9 | 27.5 to 27.8 |

    The losses are the same. Once the first step has run, a step's
    dispatches allocate no device memory; each still makes its
    descriptor pool, command pool and fence, which step 21 takes.
20. **`tanh` on the device.** `math.tanh_f32`, written as `exp_f32`
    is, faithful over every `f32` input, which `tensor.Tensor[f32]`'s
    `tanh` switches to, and a code of the map kernel, so that
    `device.Backend` sends only `concat`, `slice` and a softmax along
    another axis than the last to the host. Test: as step 13's, every
    input against libm's `f64` `tanh` rounded, a sample pinned, the
    edges; the device's bit for bit against the processor's.

    *Done.* std/math/tanhf.dx holds `tanh_f32` and, for it,
    `expm1_f32`, fdlibm's `expm1f` in `f32` alone. fdlibm's `tanhf`,
    `-t / (t + 2)` with `t = expm1(-2|x|)` below 1, is up to 2.19 ulps
    off there, and `1 - 2 / (t + 2)` with `t = expm1(2|x|)` from 0.625
    still 1.31: the error of `t` and two roundings add up where the
    result is in a binade below `t`'s. So `tanh_f32` is Cephes's odd
    polynomial below 0.625; from 0.625 to 1 a polynomial of degree 6
    in `d = |x| - 0.8125`, fitted with mpmath and rounded to `f32`,
    whose constant term `tanh(0.8125)` is in two parts so that the sum
    rounds once; `1 - 2 / (expm1_f32(2|x|) + 2)` from 1 to 9; and 1
    past 9, with `x`'s sign. Its `/` is correctly rounded on a device
    as on the processor (std/gpu's `division_is_correctly_rounded`).

    Every `f32` input, run under `-O` on the processor against glibc's
    `f64` `tanh` and `expm1`, in ulps of the exact result's binade:
    `tanh_f32` is at most 0.9466 ulps from the exact result, at
    1.000133037567138671875, and differs from the rounded `f64` at
    4,877,236 inputs; `expm1_f32` at most 0.8128, at
    0.3628464639186859130859375, and differs at 12,920,593. None is an
    ulp off. A C version of the same code, built with
    `-ffp-contract=off`, gave the same bits for all 2^32.

    std/math/tanhf_test.dx samples and pins both as expf_test.dx does
    `exp_f32`, and checks the special values: the zeros' signs, the
    infinities, NaN, the switches at 0.625, 1 and 9, `expm1`'s largest
    finite result and -1 past `-27 ln 2`, and that `tanh` is odd.
    std/gpu/expf_test.dx runs both in a kernel over its sample on
    `gpu.cpu()` and `open_flushing()`. `tensor.Tensor`'s `tanh` of an
    `f32`, `f16` or `bf16` is `tanh_f32`'s, as `exp` is `exp_f32`'s;
    std/tensor/device's `tanh` is code 6 of the map kernel, and
    `device.Backend`'s runs on the device but for an `f64` tensor,
    which the host's `f64` `tanh` takes. std/tensor/device's
    `tanh_is_the_processors` holds the device's to the host's bit for
    bit over three shapes spread over -6 to 6 and the edges of each
    range, and its half-precision test adds `tanh`. std/math,
    std/gpu, std/tensor, std/tensor/device and std/tensor/grad pass
    under both backends and `-effects` on the Radeon 8060S.
21. **Several dispatches in one submission.** std/tensor/device records
    its operations into the device's open command buffer, with a
    barrier between each, and submits and waits only when the program
    reads a result, by `to_host` or a buffer's `read`, so that a
    training step is one wait, not forty. Test: a step's results bit
    for bit those of one dispatch at a time; an error of any dispatch
    reported at the read; bench/train.

    *Begun: what a dispatch records into is the device's.* The part
    that waits on no decision. `gpu.Device`'s core keeps a command
    pool, made so that beginning its one command buffer resets it, a
    fence, reset before each submission, and a descriptor pool of one
    set, reset before each dispatch, whose set was waited for; a module
    of more buffers than the pool holds, a power of two from 4, has it
    made again larger. `run_spirv` made and destroyed all three for
    every dispatch. Each dispatch is still submitted and waited for on
    its own, and nothing in the API changes: the recording of several
    into one submission is what remains, and its shape is the open
    question below.

    Tested by std/gpu's `a_device_keeps_what_its_dispatches_record_into`:
    the first dispatch makes the three, six more of two kernels make
    none, a kernel of six buffers makes a larger descriptor pool once,
    which then serves both, and every result is right. std/gpu,
    std/tensor/device and std/tensor/grad pass under both backends and
    `-effects` on the Radeon 8060S.

    bench/train on the Radeon, the milliseconds of a step, before and
    after, each run in turn, twice, at a load average of 35 to 40:

    | batch | hidden | before | after |
    |---|---|---|---|
    | 128 | 32 | 9.4 to 11.1 | 4.2 to 4.7 |
    | 1024 | 256 | 17.2 to 18.2 | 10.9 to 11.5 |
    | 4096 | 512 | 45.2 to 46.5 | 41.0 to 42.5 |
    | 3072 | 1024 | 45.6 to 52.1 | 40.4 to 41.6 |

    The losses are the same. A dispatch now costs its descriptor set,
    its recording, its submission and its wait.

    *Done.* The user chose the implicit shape, with a `flush()`.
    `gpu.Device.later()` is the same device through a handle whose
    runs are recorded into the device's command buffer and not waited
    for, each followed by a barrier that shows what it wrote to the
    next and to the host. They are submitted together, with one wait,
    by `flush()`, by a buffer's `read` or `write`, by a run through
    the device itself, which comes after them, and when 64 are
    recorded, 512 buffers are bound or the buffers held pass 16 MiB,
    so that a chain over large tensors does not keep every
    intermediate result. A run's status and arguments, and a buffer
    the program drops while runs are recorded, are held until they
    have run, then given back to the pool of step 19; a kernel's
    failed check panics at the flush, the first in the order the
    kernels ran, and a Vulkan error is the flush's. `submissions()`
    counts them. std/tensor/device computes through `later()`, so its
    operations return at once and `to_host` runs them;
    `device.Tensor`'s `flush()` is the device's.

    Two costs showed once the waits were gone, and went with them. A
    kernel's pipeline was found by hashing and comparing its module's
    words at every dispatch, a quarter of the processor's time in a
    step: a kernel's module, which the compiler wrote and nothing
    changes, is now found by its address. And the buffers of a
    submission, all live until it has run, outnumbered the eight the
    pool kept of a class, so each dispatch allocated device memory
    again: a class now keeps as many buffers as a submission may hold
    of it, 16 MiB of them, at least eight as before and at most 256.

    Tested by std/gpu's `runs_through_later_are_submitted_together`:
    three runs, each of the last one's result, are no submission until
    a read and one at it, their results right; a buffer dropped while
    a run that reads it waits is not handed out again, so zeros asked
    for meanwhile do not reach the run; `flush()` submits, and does
    nothing with nothing recorded; a write waits for the runs before
    it; seventy runs are two submissions; and a run through the device
    comes after those recorded. std/tensor/device's
    `operations_are_submitted_together_at_a_read`: five operations and
    a `to_host` are one submission whose result is the processor's bit
    for bit, but for a zero's sign; and every other test of
    std/tensor/device and std/tensor/grad, whose operations now run
    recorded, still holds the device's results to the processor's.
    No test makes a dispatch fail on the device: a kernel's check that
    fails there panics, which a test cannot expect yet. std/gpu,
    std/tensor/device and std/tensor/grad pass under both backends and
    `-effects` on the Radeon 8060S.

    bench/train on the Radeon, the milliseconds of a step, before and
    after, each run in turn, three times, at a load average of 50 to
    68; the device's time now ends once what was recorded has run:

    | batch | hidden | before | after |
    |---|---|---|---|
    | 128 | 32 | 5.5 to 6.9 | 1.9 to 3.9 |
    | 1024 | 256 | 11.4 to 12.4 | 9.1 to 9.4 |
    | 4096 | 512 | 40.2 to 42.8 | 37.5 to 38.0 |
    | 3072 | 1024 | 43.0 to 44.5 | 36.8 to 38.5 |

    The losses are the same. Twenty steps of the first are some 800
    dispatches in 13 submissions. Since step 17 a step of it went from
    27 to 66 ms to 2 to 4; the larger ones are the kernels' own time.

Steps 22 to 26 are the plan of
[#965](https://github.com/poolpOrg/deox/issues/965), training beyond
SGD. The choices they take, which the user approved on 2026-12-06,
are listed under "Open questions".

22. **Momentum and Adam.** `std/tensor/grad` gains optimisers, values
    that hold what a rule keeps from one step to the next and are
    generic over the backend as the tape is: `g.sgd(lr, momentum)`
    keeps a velocity per parameter, `v = momentum * v + g` then
    `p -= lr * v`, and `g.adam(lr)` the two moments and the count
    of steps of Kingma and Ba's Algorithm 1, with its bias correction
    and `eps` added outside the square root. `opt.step(&g)` is what
    `g.step_sgd(lr)` is today, and `step_sgd` stays, as the optimiser
    with no state. The rules are written once, over the backend's
    operations; Adam needs one the interface lacks, the square root of
    each element. On the host it is the processor's; on the device it
    goes to the host and back until step 25, as `slice` does today,
    and a parameter's update is a new tensor, as `step_sgd`'s is.
    Test: three steps of each rule on a parameter of four elements,
    against numbers worked by hand from the formulas, exact in `f64`
    and to a rounding in `f32`; momentum 0 is `step_sgd` bit for bit;
    a state made for one tape and given another is refused, saying
    so; and the perceptron of step 12 reaches its loss in fewer steps
    with each than with SGD, on the host.

    *Done.* std/tensor/grad/optim.dx. A tape makes its optimisers,
    `g.sgd(lr, momentum)`, `g.adam(lr)` and `g.adam_with(lr, beta1,
    beta2, eps)`, so that the backend is the tape's and the optimiser
    knows whose parameters it steps: `step` on another tape panics
    with what happened, as a `Var` of another tape does. The rates
    are `float`s whatever the elements are, public fields a program
    may change between steps, and `grad.Backend` gains two operations
    for them: `elem(x)`, a float as an element, and `sqrt(a)`. What
    an optimiser keeps is a list of arrays by the parameter's node, a
    velocity, or two moments made of zeros at a parameter's first
    step, so a parameter the loss does not reach has none and one
    made later gets its own; `velocity_of`, `first_moment`,
    `second_moment` and `steps` read them, for a test and for step
    23's checkpoints. A momentum of 0 keeps nothing and calls
    `step_sgd`. Adam's two corrections are folded as PyTorch folds
    them, the rate divided by `1 - beta1**t` and the square root by
    `sqrt(1 - beta2**t)`, which is the paper's rule in two scalars
    and no array more.

    Tested by std/tensor/grad's optim_test.dx: three steps of each on
    `[1, -2, 0.5, 3]` under the loss `sum(p * p)`, whose gradient is
    `2p`, against the numbers the formulas give, the parameter, the
    velocity and both moments, to 1e-15 for momentum and 1e-14 for
    Adam in `f64` and to 1e-5 in `f32`; the first step of momentum is
    `0.8 p` and of Adam the rate off each element, as its sign says;
    momentum 0 against `step_sgd` over five steps, bit for bit; a
    parameter not reached and one made after a step; the refusal of
    another tape, by its text; and a network of 2-8-1 that learns XOR
    to a loss of 0.01 in fewer steps with each rule than with
    `step_sgd`. std/tensor/device's optim_test.dx runs three steps of
    each over a device's tensors, on `gpu.cpu()` and on the Vulkan
    device, against the processor's, to 1e-6. Both packages pass
    under both backends, and std/tensor/grad under `-effects`.

23. **Checkpoints.** `std/tensor/checkpoint` writes named tensors to
    a file and reads them back: a model's parameters, and an
    optimiser's state, which is tensors too and a few numbers. The
    format is the one of safetensors, which this page then documents
    in full: eight bytes, the length of a header; the header, a JSON
    object from each name to its element type, its shape and where
    its bytes begin and end, with a `__metadata__` object of strings
    for the rest (the step count, the rates); then the elements,
    little-endian, in order. std has what it needs, `encoding/json`
    and `encoding/binary`, and files written so are read by the
    Python libraries that read that format. `checkpoint.save(path,
    names, tensors, metadata)` and `checkpoint.load(path)` work on
    host tensors; `grad.Tape` gains `values()` and `set_values()` for
    its parameters, and each optimiser `state()` and `restore()`. A
    device's tensors are saved through `to_host` and loaded through
    `upload`. Test: a file's bytes spelled out in the test load as
    the tensors they say; what is saved loads bit for bit, for `f32`,
    `f64`, `f16` and `bf16`; a header that lies about a length, a
    shape or an element type is an error and not a panic; and a
    training run stopped after ten steps, saved, loaded and continued
    for ten gives the bits of twenty steps run at once, with SGD,
    momentum and Adam.

    *Done.* std/tensor/checkpoint. A `Checkpoint` is named tensors, in
    the order of their bytes, and strings by key: `c.put(name, t)`
    and `c.set(key, value)` fill one, `c.tensor[T](name)`, `c.get`,
    `names`, `kind` and `shape` read it, `encode` and `decode` are
    the file's bytes, and `save` and `load` the file, written beside
    its place and moved into it. The layout is in the package's
    comment, byte by byte: the header's length, the header, padded
    with spaces so that the elements begin at a multiple of eight
    bytes, and the elements. A file may hold the format's integer
    types and `BOOL`, which `decode` checks and `tensor` does not
    read. `decode` trusts nothing: a length past the end, a header
    that is not the object asked for, a type the format lacks, a
    shape whose product is not the bytes there are, or would not fit
    an `int`, and tensors that overlap or leave a gap are each an
    `Error` that says which.

    A tape and its optimiser are put and taken whole, on the
    processor: `c.put_tape(g)` writes the parameters as `param.0`,
    `param.1`, in the order they were made, and `c.take_tape(&g)`
    gives them to a tape with the same parameters, checking every
    shape and type before it changes one; `put_sgd` and `put_adam`
    add the velocities or the two moments, numbered alike, the rates
    as an `F64` tensor, exact, and Adam's count of steps among the
    strings; `take_sgd` and `take_adam` give them back, rates
    included. For these `grad.Tape` gains `params()` and
    `set_value(v, a)`, and the optimisers `set_velocity`,
    `set_moments` and `set_steps`, where the plan wrote `values()`,
    `set_values()`, `state()` and `restore()`: one parameter at a
    time, so that a tape on a device saves through `to_host` and
    loads through `upload` with the same calls.

    Tested by std/tensor/checkpoint's checkpoint_test.dx: a file
    spelled out byte by byte loads as its two tensors and its string,
    and `encode` writes those bytes; NaNs with a payload, a negative
    zero, a subnormal and an infinity come back bit for bit in `f32`,
    `f64`, `f16` and `bf16`, with a tensor of no elements among them
    and a string JSON escapes; twenty files that lie, each refused by
    its message; a network trained twenty steps against one stopped
    at ten, saved, and taken by a new tape and a new optimiser made
    with other rates, the same bits, with `step_sgd`, momentum and
    Adam, and a run of nineteen steps differs, so the comparison
    sees a step; a checkpoint of another shape or type refused before
    the tape changes; and a file saved, loaded and gone. It passes
    under both backends and `-effects`. No file was read by another
    tool: checking one against the Python library is a download that
    was not asked for.

24. **A data loader.** `std/tensor/data` cuts a dataset into batches:
    `data.loader(features, labels, batch)` over two host tensors
    whose first axis is the examples, with `shuffle(&rng)` to draw a
    new order from a `random.Rng` the program seeded, a Fisher-Yates
    shuffle of the indices, and `drop_last()` for a last batch that
    is short. A `for` loop over it gives each batch as two tensors, a
    copy of its rows; an epoch is one loop. `data.from_frame(f,
    feature_columns, label_column)` makes the two tensors from a
    `frame.Frame`'s numeric columns, so a CSV or a Parquet file is
    read as std/frame reads it, and nothing here parses a file. The
    batches are host tensors: a program that trains on a device
    uploads each. Test: the same seed gives the same batches and
    another seed others; every example is in exactly one batch of an
    epoch; the last batch is short, or dropped; a frame with a null
    or a text column among those asked for is an error that names
    it; and the perceptron trains from a frame read from a CSV file
    of the test's own.

    *Done.* std/tensor/data. `data.loader(features, labels, batch)`
    is an iterator of pairs of tensors, a copy of a batch's rows from
    each of the two, whose first axis is the examples and whose other
    axes are kept; `while let Some((x, y)) = batches.next()` is an
    epoch, and `shuffle(&rng)` or `restart()` begins the next, in a
    new order drawn from the program's `random.Rng` or in the same.
    `drop_last()` leaves a short last batch out, `batches()` and
    `len()` count, and `order()` shows the epoch's order.
    `data.classes(y)` is a batch of labels as the whole numbers
    `cross_entropy` takes. `data.from_frame(f, features, label)`
    makes the two tensors from a frame's columns: `f64`, `i64`,
    `bool` as 1 or 0, and a decimal, which is what a CSV file's `1.5`
    is read as, as the float nearest it; a column the frame does not
    have, one of text or of instants, and one with a null are each
    an `Error` that names it.

    Tested by std/tensor/data's data_test.dx: ten examples in batches
    of four, 4, 4 and 2, in the dataset's order, each row with its
    label, again after `restart()`, and two batches after
    `drop_last()`; one seed gives two loaders the same three epochs
    and another seed others, every example once in each, and a second
    shuffle another order; rows of rank 3 and labels of rank 2 keep
    their axes; tensors that are not a dataset, and a batch of zero,
    are refused, and a batch larger than the dataset is the dataset;
    a frame read from a CSV text gives its numbers and refuses a text
    column, a missing one and a null by name; and a perceptron of
    2-4-2 trained with Adam on forty points read from a CSV text, in
    batches of eight shuffled each epoch, takes its loss below a
    tenth. It passes under both backends and `-effects`.

25. **`concat`, `slice`, a softmax along any axis and Adam's step, on
    the device.** What `device.Backend` still sends to the host, each
    as kernels over the elements of its result. `slice` gathers
    through a buffer of strides, as the transpose kernel does.
    `concat` is a kernel that reads two sources and picks by index,
    folded for more operands, since a kernel writes a buffer only at
    its own index and takes a fixed number of them. The softmax of
    step 14 takes the stride and the length of its lines, and sums in
    the host's order, eight lanes of every eighth element, then the
    tree, then the tail: another order would differ in the last bit.
    The square root is std/gpu's `sqrt_f32`, correctly rounded in
    software as `div_f32` is, and Adam's step is one kernel that
    writes the parameter and the two moments, each at its own index:
    one dispatch and no intermediate buffer, where the rule written
    over the backend's operations is a dozen. Test: each against the
    host's, bit for bit, on every axis of a tensor of rank 3, for
    `f32`, `f16` and `bf16`; their gradients against the host
    tape's; a step of Adam on the device against the host's, bit for
    bit; and `submissions()` shows that the step no longer reads a
    tensor back.

    *Begun: `slice`, `concat`, the square root and Adam's step.*
    `device.Tensor` gains `slice(axis, start, end)`, `sqrt()`
    and the function `device.concat(ts, axis)`, and `device.Backend`
    calls them where it copied to the processor and back.
    `slice_kernel` is one invocation a word of the result, which is
    where it was in the source: blocks of the result from blocks of
    the tensor, at an offset, with no buffer of strides. `concat` is
    `concat_kernel`, two tensors' blocks in turn, folded for more
    operands. Both move words, so an `f64` tensor's two words go as
    they are; an `f16` or `bf16` one goes through its `f32` widening,
    as its other operations do. The square root is code 7 of the map
    kernels, `gpu.sqrt_f32` and `gpu.sqrt_f64`. A slice of no
    elements is the device's error, since a buffer holds at least
    one. Adam's step is `adam_kernel`, behind a new operation of
    `grad.Backend`, `adam_step`, the whole step where a backend has
    it as one: the device's writes the parameter and the two moments,
    each at its own index, in one dispatch with no buffer between,
    and returns false for another element type than `f32`, as the
    processor always does, and then the rule over the other
    operations runs.

    Tested by std/tensor/device's shape_test.dx and optim_test.dx, on
    `gpu.cpu()` and the Vulkan device: every slice and every concat,
    of one, two and three tensors, along each axis of a tensor of
    rank 3 against the processor's bit for bit, in `f32`, `f16`,
    `bf16` and, where the device has them, `f64`; the root of 500
    numbers and of zeros of both signs, a subnormal, an infinity and
    a negative number; a tape's concat, a slice and a root with no
    submission before a read, and the gradients through concat to the
    processor's; five steps of Adam whose parameter and both moments
    are the processor's bit for bit, but for a zero's sign, with no
    submission in a step; and an `f16` parameter, which takes the
    rule. The package's 22 tests and std/tensor/grad's 20 pass under
    both backends and `-effects` on the Radeon 8060S.

    *Left: the softmax along another axis than the last.* The
    processor has two: along the last axis its `f32` kernel, eight
    lanes, which step 14's device kernels give bit for bit; along
    another, each line in `float`, in order, rounded to the element
    type, which a device without `f64` cannot give. Whether the
    processor's becomes the one kernel along every axis, or the
    device's is held to a tolerance there, is the user's to say; it
    still goes to the processor and back.

26. **Dispatches of any length.** `gpu.Device.run` refuses more than
    65,535 workgroups, so an element-wise operation stops at
    4,194,240 elements and `matmul` at 65,535 blocks of 16 by 16.
    `run` stays one dispatch, which is its contract; std/tensor/device
    splits an operation of more into several, recorded into one
    submission (step 21), each kernel given the index its first
    invocation has, and `matmul` split by rows of blocks. Test: an
    element-wise operation and a sum over 5,000,000 elements, and a
    `matmul` past the limit, against the host's; an operation of
    exactly the limit and of one more; and bench/train at a size that
    did not run.

## Open questions

- **Steps 18 to 21, decided while the user was away (#798).** For the
  user's review; the steps change if an answer differs.
  - *Where the pipelines are kept*: in the device, for its life, and
    not in a cache a program builds and passes, nor on disk with
    Vulkan's pipeline cache, which would make a module's build at
    start-up cheaper and is left for later.
  - *Buffers*: reused by size class within a device, rather than one
    arena per training step that the program frees.
  - *The shape of step 21*, decided by the user on 2026-12-06:
    recording is implicit in std/tensor/device, flushed at a read,
    with an explicit `flush()`, rather than a `gpu.Batch` that the
    program opens and submits. The implicit form changes no program,
    and `flush()` says where a wait is for a program that wants to.
- **`f16` arithmetic on the device.** Step 16 computes `f16` and
  `bf16` in `f32`, which every device can. `shaderFloat16` arithmetic
  where the device has it would be faster on some GPUs, with other
  bits than the host's, so a named form, as `fast_exp` is.
- **A softmax over long rows.** Step 14's is one invocation per row,
  summing in order, the host's bits. A tree of partial sums in shared
  memory would be faster on rows of thousands of elements and equal to
  the host's to a tolerance.
- **`f64` `exp` and `log` on the device**, left out of #744: a device
  with `shaderFloat64` could run an `f64` version written the same way.
- **`+=` that reuses the buffer.** `a += b` is written out as
  `a = a + b` (§3.1), which allocates a third tensor and drops the
  first. An `add_assign` shape, `fn (a: mut T) add_assign(b: T)`, would
  let `+=` be the in-place form; it belongs to docs/operators.md.
- **Memory-mapped weights.** std has no `mmap`; step 7 reads the file.
  A seven-billion-parameter model wants the file mapped and its
  tensors borrowed from the mapping, a borrow of something that is not
  a value, which the arenas sketch is the nearest design to.
- **`t[i, j]` for every rank** would need an `index` that takes a
  variadic list of indices (§3.4).
- **Steps 22 to 26, decided by the user on 2026-12-06 (#965)**, "Yes,
  all fine" to each, with what the plan takes and what it leaves:
  - *Momentum's form*: PyTorch's, `v = momentum * v + g` and
    `p -= lr * v`, rather than Sutskever's, where the rate is inside
    the velocity. The two differ when the rate changes during a run.
  - *Adam*: the paper's, with bias correction and `eps` outside the
    square root, defaults 0.9, 0.999 and 1e-8. No weight decay yet:
    AdamW is a line more, as a later option of the same value.
  - *Where the state lives*: in an optimiser value the program holds,
    not in the tape, so that a tape is still only values and
    gradients and two optimisers can be compared on one model.
  - *The checkpoint's format*: safetensors' layout, written with
    `encoding/json` and `encoding/binary`, over MessagePack (std has
    a typed encoder, and no other tool reads the result), Parquet
    (columnar, for tables) and GGUF (examples/llama reads it; it is a
    format for inference, with no place for an optimiser's state).
    The test spells a file's bytes out and needs no download; a
    file is not checked against the Python library, which would be
    one, and was not asked for.
  - *A loader of host tensors*, uploaded by the program, rather than
    one that uploads: a device tensor is another type (step 11), and
    the copy stays visible.
  - *Files*: through std/frame, so no reader of images or of a
    dataset's own format; those are libraries over `data.loader`.
  - *Adam on the device*: one fused kernel in step 25, rather than
    only the rule over the backend's operations, which allocates a
    result per operation; the rule stays, as what the kernel is
    tested against.
  - *Where a long operation is split*: in std/tensor/device, not in
    `gpu.Device.run`, whose callers count on one dispatch.
  - *The order*: 22, 23 and 24 are on the host and stand alone; 25
    and 26 are on the device and can follow in either order.
- **Data-parallel training across tasks**, a batch split over the
  processor's cores or over devices, is left after #965.
- **`math` on the device.** Steps 13 to 15 bring `exp`, `log` and the
  softmax, and step 20 `tanh`. `concat`, `slice` and a softmax along
  another axis than the last still go to the host and back in
  `device.Backend`: step 25.
- **`fma` on the device.** The processor's `f32` product uses it and
  the device's cannot, so the two agree to a tolerance. A software
  `fma` would make them agree bit for bit at a cost per product that
  the timings of step 12 can weigh.
- **A batched `matmul`**, NumPy's broadcast of the leading axes, for
  attention over a batch.
- **Larger dispatches.** `gpu.Device.run` refuses more than 65,535
  workgroups, the count a device is sure to run on one axis, so an
  element-wise operation of std/tensor/device stops at 4,194,240
  elements and `matmul` at 65,535 blocks of 16 by 16. Splitting a
  dispatch into several, each told its first index, or a dispatch over
  two axes, would lift it; step 12's timings stop there. Step 26.
- **Asynchrony on the device.** Step 21 records a tensor's operations
  and submits them together, but the program still waits for a
  submission where it reads. Not waiting, a read that is a value the
  program takes later, is docs/gpu.md's open question.
