# Tensors, autodiff and inference: a design sketch

Status: built. Steps 1 to 8 of "How it would be built" are done, and
their *Done* paragraphs say what was built and how it is tested. It is
written to find out what deoxlang needs to give a machine-learning
programmer a first answer: an n-dimensional array that runs at the
speed of its instructions, gradients of a program over such arrays,
and a small language model run from its weights file. Training at
scale and the GPU (#78) come later, and this sketch leaves room for
them without designing them.

Issue: [#86](https://github.com/poolpOrg/deox/issues/86).

## Why

The website's list of personas says of machine learning: not covered
yet. What is missing, concretely:

- **No array of more than one dimension.** A matrix is a `List[f64]`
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
that meets the bound is a number: `fn full[T: numeric](n: size, x: T)`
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
print(f"{y.shape_text()} {y.at([1, 0])}")   // [2, 2] 7.5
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
  type buys dispatch, which deoxlang does not have). A mismatch panics,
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
- **No broadcasting by rule.** `a + b` wants two equal shapes. A bias
  added to every row is `x + b.expand(x.shape())`, which copies, or the
  fused `x.add_rows(b)`, which does not. NumPy's rule makes
  `[3] + [3, 1]` a `[3, 3]` with no word; here it is a panic that says
  which call was meant.
- **A tensor is a value** in the ownership sense: it moves, it is
  copied by `t.copy()` only, and dropping it frees its buffer. It is
  shareable, so a task scope (docs/scopes.md) can hand rows of one to
  its tasks.

Operators come from the methods of docs/operators.md, with the shapes
it fixes: `+`, `-`, `*` and `/` element by element (`*` is the
element-wise product, as in NumPy), unary `-`, `t * k`, `k * t` and
`t / k` by a `T`. The product of matrices is `a.matmul(b)`: deoxlang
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

let mut g = grad.Tape[f32].new()
let w = g.param(tensor.randn[f32]([2, 8], &rng))
let b = g.param(tensor.zeros[f32]([8]))
let start = g.mark()
for _ in 0..1000 {
    g.rewind(start)                           // drop last step's nodes
    let x = g.input(xs.copy())
    let h = g.relu(g.add_rows(g.matmul(x, w), b))
    let loss = g.mse(h, g.input(ys.copy()))
    g.backward(loss)
    g.step_sgd(0.1)                           // every param -= 0.1 * grad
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
panic: tensor shapes [2, 3] and [3] differ, and + wants one shape; to
       add a row to every row, write x.add_rows(b) or b.expand([2, 3])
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
- **Broadcasting**, NumPy's rule: shorter code and wrong answers that
  look right.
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

## Open questions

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
- **Training at scale**: optimisers beyond SGD (Adam is a page),
  checkpoints, data loaders, and data-parallel training across tasks.
  None is needed to answer the persona; each is a library.
- **The GPU** (#78): a backend for `Tensor` whose buffer lives in
  device memory. Nothing here closes it off, since the kernels are
  behind methods and the buffer is reached through `data()`; how a
  device tensor moves and drops is #78's to design.
