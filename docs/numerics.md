# Numerics: a design sketch

Status: built. Each step of "How it would be built" that is
done has a *Done* paragraph saying what was built and how it is
tested; steps 5 to 10 added sparse matrices, their solvers and BDF
for large stiff systems ([#557](https://github.com/poolpOrg/deox/issues/557)),
in "Large and sparse systems" below, and steps 11 to 15 added
quadrature, roots, minimization and interpolation
([#560](https://github.com/poolpOrg/deox/issues/560)), in
"Integrals, roots, minima and interpolants". It says which ODE
solvers the standard library would have and how a program calls them over `float` slices and over numbers with
units, how BLAS and LAPACK would be reached through `bind` with
deox code in their place when the library is not there, and how
the results would be measured, before any of it is written.

Issue: [#461](https://github.com/poolpOrg/deox/issues/461).

## Why

The site tells a physicist or a games programmer what is missing:
"an ODE solver or a linear algebra library of the BLAS kind"
(htdocs/for-you.html). The pieces under them are in. Units of measure
are checked at compile time and erased (docs/units.md).
`std/tensor` has a row-major `Tensor[T]` whose `matmul` runs on
vector kernels that give the same bits on every target
(docs/tensors.md). `deox bind` and `import "header.h"` reach any C
library (SPEC §9). What a program cannot do today is integrate
`dy/dt = f(t, y)` without writing its own Runge–Kutta loop, as
examples/orbit.dx writes velocity Verlet, or solve `A x = b` without
writing its own elimination.

Two packages would close that:

- **`std/ode`**: three solvers, a fixed-step RK4, an adaptive
  Dormand–Prince 5(4), and an implicit Radau IIA for stiff systems.
- **`std/linalg`**: `gemm`, `gemv`, `solve`, `eigh` and `eig` over
  `Tensor[f32]` and `Tensor[f64]`, in deox, or on BLAS and LAPACK
  when the program is built with them.

## How others do it

- **SciPy** (`scipy.integrate.solve_ivp`) takes `fun(t, y)` returning
  a new array, a time span, `y0`, a method name (`RK45`, `RK23`,
  `DOP853`, `Radau`, `BDF`, `LSODA`), `rtol` and `atol`. It returns
  the times, the states, the counts of evaluations, and with
  `dense_output` an interpolant. Every call of `fun` goes through
  Python, which is most of its time on a small system.
- **Julia's DifferentialEquations.jl** has the most solvers of any
  library, takes any array type as the state (with units, through
  Unitful), and specialises the solver on the user's function. Its
  size comes from that genericity.
- **Hairer and Wanner's Fortran codes** (DOPRI5, DOP853, RADAU5) are
  what SciPy's `RK45`, `DOP853` and `Radau` follow: the same step
  size control, the same error norm, the same dense output.
- **SUNDIALS' CVODE** is BDF and Adams for large systems, with sparse
  and iterative linear solvers; LSODA switches between the two by
  stiffness.
- **NumPy and SciPy's linear algebra** call whatever BLAS and LAPACK
  the wheel was built with, usually OpenBLAS, on Apple's machines
  Accelerate. Their arrays are strided, so a row-major array goes to
  a column-major LAPACK by a copy or by asking for the transpose.
- **Rust's nalgebra and faer** are in Rust, with BLAS optional.
  ndarray-linalg binds LAPACK, choosing the library by a Cargo
  feature, which is chosen at build time.
- **SciPy's `scipy.sparse`** has COO for building and CSR and CSC for
  computing, among seven formats; `splu` calls SuperLU with a COLAMD
  ordering by default, and `cg`, `gmres` and their kin take a matrix
  or a `LinearOperator`. Its `BDF` takes a `jac_sparsity` and finds
  the Jacobian by differences in groups of columns.
- **SuiteSparse** (Davis) is the reference for sparse direct
  methods: CSparse, the small one, whose left-looking LU and AMD
  ordering fit in a book; UMFPACK, which MATLAB's `\` and Julia's
  `lu` call; CHOLMOD for symmetric positive definite matrices.
  Julia's `SparseMatrixCSC` is CSC only, and calls it.
- **Eigen's `SparseMatrix`** is CSC or CSR by a template parameter,
  with its own `SparseLU` (SuperLU's algorithm, COLAMD) and
  `ConjugateGradient` and `BiCGSTAB` beside it.
- **QUADPACK** (Piessens, de Doncker and others, 1983) is what
  SciPy's `quad`, GSL's `gsl_integration_qags` and R's `integrate`
  call or follow: adaptive Gauss–Kronrod with Wynn's epsilon
  extrapolation. Julia's QuadGK is the same idea without the
  extrapolation, and Boost.Math adds tanh-sinh for endpoint
  singularities.
- **MINPACK** (Moré, Garbow and Hillstrom, 1980) is Powell's hybrid
  method for systems (`hybrd`) and Levenberg–Marquardt for least
  squares (`lmder`), which SciPy's `root`, `fsolve` and
  `curve_fit` call. SciPy's `optimize` has Brent's `brentq` and
  `fminbound` beside them, and Nelder–Mead and BFGS in Python;
  Julia's Roots and Optim have the same set, and GSL its own.
- **SciPy's `interpolate`** holds every 1-D interpolant as a
  piecewise polynomial (`PPoly`), with `CubicSpline` and
  `PchipInterpolator` building one; GSL's `gsl_spline` and Julia's
  Interpolations have the same kinds.
- **Go's gonum** has a pure Go BLAS and LAPACK, and a cgo
  implementation that a program registers by hand
  (`blas64.Use(netlib.Implementation{})`).

What this sketch takes: SciPy's shape of call and its counts,
and for steps 12 to 14 QUADPACK's and MINPACK's algorithms as SciPy
calls them, because
step 2 is tested against SciPy and step 4 benchmarked against it;
Hairer's algorithms as SciPy uses them, so that the same tolerances
take about the same steps; and gonum's two implementations behind one
API, with the choice made at build time, as Cargo makes it, not by a
global the program sets.

## Where it lives

- `std/ode` imports `std/math` and, for Radau's linear systems,
  `std/linalg`. It knows nothing of BLAS.
- `std/linalg` imports `std/tensor` and `std/math/complex`. Its
  portable code is deox, and for `gemm` it is std/tensor's
  `matmul_f32` and `matmul_f64` kernels (std/tensor/kernels.dx),
  not a second copy of them. Its BLAS and LAPACK code is in files of
  its own with a build condition (below).
- `std/tensor` uses `std/linalg` for nothing in step 2. In step 3,
  `Tensor.matmul` on `f32` and `f64` calls BLAS's `gemm` in a build
  with BLAS. That needs `std/tensor` to call down into the binding
  without importing `std/linalg`, which imports it, so the binding
  sits under both, in `std/linalg/blas`, a private package of
  bindings and nothing else.

A matrix is a `Tensor[T]` of rank 2. There is no `Matrix` type: a
second type for the same row-major buffer would need conversions both
ways, and std/tensor's `matmul`, `transpose`, `at` and `row` are what
a matrix needs. `linalg` functions check the rank and panic on a wrong
one, with the shape, as `matmul` does.

## The ODE solvers

### The problem and the call

```
import "ode"

/// The Van der Pol oscillator, stiff for a large mu.
fn vdp(mu: float) -> fn(float, []float, mut []float) {
    return fn(t: float, y: []float, dy: mut []float) {
        dy[0] = y[1]
        dy[1] = mu * (1.0 - y[0] * y[0]) * y[1] - y[0]
    }
}

let sol = ode.solve(vdp(1000.0), 0.0, 3000.0, [2.0, 0.0],
                    ode.Options{ method: ode.Method.Radau, rtol: 1e-6, atol: 1e-9 })?
println(f"{sol.len()} steps, y(3000) = {sol.last()[0]}")
println(f"{sol.stats.f_evals} evaluations, {sol.stats.lu} LU")
```

- **The right-hand side writes into a slice.** `f(t, y, dy)` fills
  `dy`, as Hairer's codes and C's GSL do, rather than returning a new
  list as SciPy's `fun` does. A solver evaluates `f` six to twelve
  times a step, and a list per evaluation would be most of the time
  of a small system. `dy` is `mut []float`, so the borrow rules say
  that `f` writes only there.
- **A closure captures by borrow.** `solve` takes `f` as a
  borrow-mode parameter and does not keep it (SPEC §2.9), so a
  closure can read the program's parameters in place, `mu` above,
  without a copy and without a struct of parameters threaded through.
- **The state is `[]float`.** `y0` is borrowed and copied once. The
  solver keeps its stages in lists it allocates once at the start, so
  a step allocates nothing, and the solver is `@noalloc` between its
  first step and its last, the result list's growth aside.
- **Options** have defaults, as SciPy's do: `Method.Dopri5`,
  `rtol: 1e-3`, `atol: 1e-6`, no maximum step, `max_steps: 100000`,
  a first step chosen by Hairer's rule. `atol` is one number or, by
  `atol_each`, one per component.
- **The result** is a `Solution`: `t` as a `List[float]`, the states in
  one `List[float]` of `n` per step, read by `sol.y(i)` as a borrowed
  `[]float`, `sol.last()`, `sol.len()`, and `stats` with the counts
  SciPy gives (`f_evals`, `jac_evals`, `lu`, `steps`, `rejected`).
  `t_eval` asks for the states at given times instead of at each
  step, from the dense output.
- **Dense output.** `Options{ dense: true }` keeps each step's
  interpolant: Dormand–Prince's of order 4 and Radau's collocation
  polynomial of order 3. `sol.at(t, &out)` writes the state at any
  time in the span into `out`.
- **Errors** are a `Result`, never a panic, because a solver given a
  stiff problem with an explicit method fails in normal use:
  `StepTooSmall(t, h)`, `TooManySteps(t, n)`, `NotFinite(t)` (a NaN
  or an infinity in `f`'s output), and for Radau `Singular(t)`, when
  the Newton matrix cannot be factored. Each names the time reached,
  and `TooManySteps` says to try `Method.Radau` when the step size
  had collapsed.

A **stepper** gives the solver one step at a time, for a loop that
does something between steps, a game's frame or a simulation's
collision test:

```
let mut s = ode.stepper(f, 0.0, y0, opts)?
while s.t() < t_end {
    s.step()?
    draw(s.t(), s.y())
}
```

`solve` is the stepper in a loop. `ode.rk4(f, t0, y0, h, n)` is the
fixed-step method with no error control, for a game's physics or a
textbook's exercise, and returns the states at `n` steps of `h`.

### The three methods

- **RK4**, the classical fourth-order method, fixed step. It is the
  method people know and expect to find, and the one whose order a
  test can check by halving `h`.
- **Dormand–Prince 5(4)** (DOPRI5), adaptive, the default. Seven
  stages with the first same as last, so six evaluations a step; a
  fifth-order solution with a fourth-order error estimate; Hairer's step
  size controller; dense output of
  order 4. It is SciPy's `RK45`, MATLAB's `ode45` and Julia's
  `DP5`: the method most problems should try first, and the one step
  2 can compare with SciPy step for step.
- **Radau IIA of order 5** (RADAU5), implicit, for stiff systems.
  Three stages, solved by a simplified Newton iteration on the
  Jacobian `J = df/dy`, which Hairer's transformation turns into one
  real `n × n` system and one complex one, each factored once and
  reused while Newton converges.

Why Radau IIA and not BDF:

- **It is L-stable at order 5.** BDF is A-stable only at orders 1 and
  2; at 3 to 5 its stability region leaves out a wedge around the
  imaginary axis, so a stiff problem with oscillating modes, a
  mechanical system with stiff springs or a circuit, makes it drop
  its order or its step. Radau IIA's stability region is the whole
  left half-plane, and the stiff modes are damped to zero.
- **It is one step.** Its state is the current point and nothing
  else, as Dormand–Prince's is, so the stepper, dense output, a
  changed step size and a restart after an event are the same code
  as for the explicit method. A variable-order BDF carries a history
  of past points and its order, rescaled at every change of step.
- **It is accurate at tight tolerances.** At order 5 it takes fewer,
  larger steps than BDF when `rtol` is `1e-8` or below, which is
  where a physicist who wants an answer, rather than a plot, sets it.
- **It is what SciPy's `Radau` is**, a port of RADAU5, so step 2's
  comparison with SciPy holds the same algorithm to the same results.

BDF is the better choice for a large system, thousands of components
or more, where a Radau step's two factorizations of `n × n` and the
complex arithmetic cost more than BDF's one real one. That needs
sparse Jacobians and sparse solvers, which "Large and sparse systems"
below designs, as steps 5 to 8.

**The Jacobian** is the program's, or a finite difference.
`Options{ jac: some_fn }` gives `fn(t: float, y: []float, j: mut []float)`,
writing the `n × n` matrix row by row. Without one, Radau forms it by
forward differences with Hairer's increments, `n` evaluations of `f`,
and counts them in `stats.f_evals`. The Jacobian is recomputed only
when Newton converges slowly, as RADAU5 does.

### Determinism

The solvers are deox over `float`, with no vector paths and no
threads: a step is a few small loops, and the time is in `f`. Floating
point in deox is IEEE with no contraction unless `fma` is written
(SPEC §4.3), so a solve gives the same bits on every target and under
both backends, and the tests hold the C and LLVM backends to equal
results, not a tolerance. Radau's linear systems use std/linalg's
portable LU, never BLAS, for the same reason (below).

## With units of measure

A function generic only in units is compiled once, whatever its units
(docs/units.md, step 3). So the solver over units is the same machine
code as over `float`, with a signature the checker reads:

```
pub fn solve_in[U: unit, T: unit](
    f: fn(float[T], []float[U], mut []float[U / T]),
    t0: float[T], t1: float[T], y0: []float[U],
    opts: OptionsIn[U]) -> Result[SolutionIn[U, T], Error]
```

- **`dy` has the unit of `y` over the unit of `t`.** A derivative
  written in metres per second for a state in metres and a time in
  seconds checks; one in metres, or a time in hours where seconds
  were meant, is a compile error, the slip examples/orbit.dx shows.
- **`atol` has `y`'s unit and `rtol` none.** The error norm, each
  component's error over `atol + rtol * |y|`, is then a plain number,
  and the checker proves it rather than a comment saying so.
- **`sol.at(t)` takes `float[T]` and `sol.y(i)` is `[]float[U]`.**
- `solve_in` is a thin layer over `solve`: units are erased, so it
  casts nothing at run time and is one instance with `solve`'s body.

One unit for the whole state is the limit of a slice: `[]float[U]` has
one `U`. Most real states mix them, a position and a velocity, a
temperature and a concentration. Step 2 offers two ways, and leaves a
third to the open questions:

- **Scale to plain numbers at the boundary.** The program divides by
  its reference units, `x / (1.0 * si.m)`, which the checker accepts
  as a `float`, integrates over `[]float`, and multiplies back. This is
  nondimensionalisation, what a numerical analyst does anyway to keep
  the components of a similar size for one `rtol`.
- **A state of one unit per solve**, `solve_in`, for problems that
  have one: heat in a rod, a chain of masses' positions with their
  velocities integrated as a second solve.

## BLAS and LAPACK

### What `std/linalg` has

```
import "linalg"
import "tensor"

let a = tensor.from[float]([4.0, 1.0, 1.0, 3.0], [2, 2])
let b = tensor.from[float]([1.0, 2.0], [2])
let x = linalg.solve(a, b)?            // A x = b, by LU with partial pivoting
let e = linalg.eigh(a)?                // symmetric: values ascending, vectors in columns
let c = linalg.gemm(1.0, a, a, 0.0, tensor.full[float]([2, 2], 0.0))  // alpha A B + beta C
```

- **`gemm(alpha, a, b, beta, c)`** and **`gemv(alpha, a, x, beta,
  y)`**, BLAS's two most used routines, on `f32` and `f64`, with `a`
  and `b` transposed by flags (`gemm_t`), since a copy to transpose
  is what BLAS exists to avoid. `a.matmul(b)` is `gemm(1, a, b, 0)`.
- **`solve(a, b)`** for a square `a` and a `b` of rank 1 or 2, and
  **`lu(a)`**, a factorization that solves many right-hand sides.
  `Singular(k)` names the pivot that was zero.
- **`eigh(a)`** for a symmetric `a`: real values and orthonormal
  vectors. **`eig(a)`** for any square `a`: values and vectors as
  `Complex[float]` (std/math/complex), since a real matrix has complex
  pairs. `NotConverged` if the QR iteration did not converge in its
  bound of sweeps.
- Errors are a `Result`: a singular matrix is data, not a bug. A
  wrong rank or mismatched shapes is a bug, and panics with both
  shapes, as std/tensor does.

That is issue #461's list. `cholesky`, `qr`, `svd`, `det` and `inv`
follow the same pattern and are left until someone asks, except that
`det` and `inv` will be asked for and should be refused in favour of
`lu` and `solve` in their documentation, as NumPy's should.

### The portable code

Every function has a deox implementation, which is the one a
program gets unless it is built with BLAS, and the reference every
BLAS test is compared with:

- `gemm` is std/tensor's kernels, with `alpha`, `beta` and the
  transposed forms added around them. `gemv` is a dot product per
  row on the same `Simd` rules.
- `lu` and `solve` are a blocked LU with partial pivoting, row-major,
  which is the natural order for elimination by rows.
- `eigh` is Householder tridiagonalisation and the implicit QL
  algorithm, `eig` Hessenberg reduction and Francis's double-shift
  QR, both as EISPACK's `tred2`/`tql2` and `orthes`/`hqr2` are
  written and as the public-domain JAMA has them. They are well
  understood, a few hundred lines each, and accurate, if not fast on
  large matrices: that is LAPACK's job.

The portable code keeps std/tensor's promise: the same bits on every
target, under both backends, whatever the number of tasks.

### Binding the libraries

`std/linalg/blas` is written by `deox bind` from `cblas.h` for BLAS
and from LAPACK's Fortran symbols for LAPACK, and kept, as std/gpu's
vk.dx is, to what `std/linalg` calls, so that checking the package
needs no headers:

- **BLAS through CBLAS**, which takes `CblasRowMajor`, so row-major
  tensors go to `cblas_dgemm` as they are.
- **LAPACK through its Fortran symbols**, `dgetrf_`, `dgetrs_`,
  `dsyevd_`, `dgeev_`, not LAPACKE: macOS's Accelerate has CBLAS and
  the Fortran LAPACK and no LAPACKE, and every Linux LAPACK has the
  Fortran symbols. Fortran is column-major, so a row-major `a` is
  passed as its transpose and the routine asked to work on that:
  `dgetrs_` with `trans = 'T'` solves `A x = b` from the LU of `Aᵀ`,
  a symmetric matrix is its own transpose for `dsyevd_`, and
  `dgeev_`'s left vectors of `Aᵀ`, conjugated, are the right vectors
  of `A`.
- **Linking**: `link "openblas"` on Linux and the BSDs, where
  OpenBLAS carries CBLAS and LAPACK in one library, and Accelerate on
  macOS. Calls run in `unsafe`, as foreign calls do, and the
  scheduler gives a worker away for a long one (SPEC §6.2).

### Choosing at build time

A program is built with BLAS or without it, by a flag:

```
deox build -with blas prog.dx
```

`-with blas` sets a name that build conditions can test, and
`std/linalg` has its two implementations in files that ask for it:
`portable.dx` under `@build(!with("blas"))` and `lapack.dx` under
`@build(with("blas"))`, which imports `std/linalg/blas`. Without the
flag the bindings are not in the build, nothing is linked, and the
program is what it is today. With it, a machine without OpenBLAS
fails at the link with the package to install, as std/gpu fails
without libvulkan.

Why at build time:

- **No global to set.** gonum's `blas64.Use` is a global, and a
  package-level `let mut` in deox may hold only a trivially
  copyable value, unsynchronised (SPEC §8): an interface value with
  the implementation cannot be one. A choice made once, before the
  program exists, needs no synchronisation.
- **No `dlopen`.** Loading the library when the program starts, and
  falling back if it is not there, would give one binary for both
  cases. It would also give a binary whose numbers depend on the
  machine it is copied to, and it needs a `dlopen` in `ffi` and calls
  through pointers that `deox bind` does not write today. A program
  that wants it can build twice.
- **`@build` is the mechanism the library has.** Platform files
  choose code by `os` and `arch` today (SPEC §8.5); a named condition
  is the same selection with one more input, and every tool that
  reads a package for a target reads it with the same names.

That is a language change: §8.5's build conditions gain `with("name")`,
and §10's driver and `deox test`, `deox check` and the language server
gain `-with`. An unknown name in `with(...)` is not an error, unlike
an unknown `os`, since the names are the program's to choose; a
misspelt one is caught by the build lacking what it wanted.

### What a build with BLAS changes

- **`Tensor.matmul`** on `f32` and `f64` calls `cblas_sgemm` and
  `cblas_dgemm` above a size, `m * n * k` of 64³ or more, where the
  call costs less than it saves. Below it, and for other element
  types, the kernels run as before. std/tensor's gradients
  (std/tensor/grad) use `matmul`, so they follow.
- **The bits are BLAS's.** An OpenBLAS `gemm` sums in an order that
  depends on its kernel for the processor and on its threads, so a
  build with BLAS gives different last bits from one without, and
  from another machine's. That is the trade a program makes by
  passing `-with blas`, and the documentation of `matmul` and of
  `linalg` says so. The tests compare BLAS's results with the
  portable code's within the error bound of the operation,
  `n · ε · |A| · |B|` for a product, and hold the portable code to
  its bits.
- **Radau keeps the portable LU** in both builds. An ODE solve is
  then the same on every machine, BLAS or not, and its matrices are
  small enough, `n` in the tens, that LAPACK would not be faster.

## Large and sparse systems

Steps 5 to 10 ([#557](https://github.com/poolpOrg/deox/issues/557))
reach the systems the first four left out: a discretised PDE, a
circuit or a chemical network of thousands of unknowns, whose
matrices are mostly zeros. A dense `n × n` matrix of 10,000 unknowns
is 800 MB and its LU 10¹² operations; the same five-point Laplacian
stored sparse is 50,000 numbers, and its LU, ordered well, a few
times that. Three pieces are needed, each on the one before:
sparse matrices, solvers for them, and BDF in std/ode, which uses
both.

### The formats

```
import "linalg/sparse"

let mut b = sparse.builder(n, n)       // COO: triplets, in any order
for i in 0..n {
    b.push(i, i, 4.0)
    if i > 0 { b.push(i, i - 1, -1.0) }
    if i + 1 < n { b.push(i, i + 1, -1.0) }
}
let a = b.to_csr()                     // duplicates added, rows sorted
let y = a.matvec(x[..])                // a List[float]; matvec_into(x, &y)
let at = a.transpose()                 // a Csr again, a copy
let c = a.matmul(at)                   // sparse by sparse
let d = a.matmul_dense(t)              // by a Tensor[float] of rank 2
```

- **Three formats, as SciPy has them.** `Coo`, the builder, takes
  triplets in any order and with repeats, which is how a finite
  element or a finite difference code produces them; `push` appends
  and never searches. `Csr` (compressed rows) is what a product with a
  vector and an iterative solver read, row by row. `Csc` (compressed
  columns) is what a left-looking LU reads, column by column, and is
  a `Csr` of the transpose with the same three arrays. `to_csr` and
  `to_csc` sort each row's or column's indices and add repeats, in
  the order they were pushed, as SciPy's `tocsr` adds them. A format is built and then read: there is no
  `a[i, j] = v` on a `Csr`, which would move every element after it;
  a program edits a `Coo` and converts again.
- **The indices are `u32`, the row pointers `int`.** A product with
  a vector is bound by memory, not arithmetic: each element is a
  number and an index read once, and an index of four bytes instead
  of eight reads a quarter less memory. A dimension past 2³² - 1 is
  refused by `builder`, with the size; the number of elements, the
  pointers, may pass 2³² on a large machine. SciPy chooses `int32` or
  `int64` by the size; one type keeps the code single.
- **The elements are `f64`, and `f32` by the same code**, generic over
  `T: floating`. Complex elements, for a frequency-domain circuit, wait
  for someone to ask (Open questions).
- **A matrix is not a tensor.** `Csr` is its own type in its own
  package, as `device.Tensor` is (docs/tensors.md): an operation of a
  sparse and a dense matrix is written out, `a.matmul_dense(t)`, and
  `to_dense()` and `sparse.from_dense(t, drop)` are the conversions.
  std/tensor's operations stay dense and branch-free.
- **The products are in order.** `matvec` sums each row's products in
  index order, as SciPy's `csr_matvec`, with no `fma` and no lanes, so
  its result is SciPy's bit for bit, and the tests say so. `matmul` of
  two sparse matrices is Gustavson's algorithm, row by row with a
  dense accumulator of one row, as SciPy's `csr_matmat`, and so its
  sums are in SciPy's order too; its result's rows are sorted.

Where it lives: `std/linalg/sparse` imports std/tensor for the dense
conversions and products and std/linalg for nothing; std/ode imports
it for BDF. Like std/linalg's portable code, it is deox only, with
the same bits on every target and backend. SuiteSparse and SuperLU,
the libraries SciPy and Julia call, are an open question for a `-with`
build, as BLAS was for std/linalg.

### Solving

Two kinds of solver, for two kinds of system:

```
let f = sparse.lu(a.to_csc())?           // AMD ordering, then LU
let x = f.solve(b[..])?
let r = sparse.cg(a, b[..], sparse.Jacobi.of(a), sparse.tol(1e-10, 0.0))?
let g = sparse.gmres(a, b[..], sparse.Ilu0.of(a)?, sparse.tol(1e-8, 0.0).restart(30))?
println(f"{r.iterations} iterations, residual {r.residual}")
```

- **A direct LU**, `sparse.lu(a)` on a `Csc`, left-looking with
  partial pivoting, as Gilbert and Peierls's algorithm and CSparse's
  `cs_lu`: each column of L and U from a sparse triangular solve
  whose pattern is found by a depth-first search, so its cost is the
  arithmetic it does and not `n` per column. Before it, a
  **fill-reducing ordering** of the columns: the approximate minimum
  degree of Amestoy, Davis and Duff (AMD) on the pattern of `Aᵀ + A`.
  Without one, the LU of the five-point Laplacian on a 100 by 100
  grid fills to a band of 100, about 2·10⁶ elements; with it, a few
  times the 50,000 of the matrix. The pivot is the diagonal when it
  is at least `pivot_threshold` (0.1 by default) of the largest in
  its column, as SuperLU's `diag_pivot_thresh` and UMFPACK's
  symmetric strategy prefer it, which keeps the ordering's fill;
  otherwise the largest. `f.solve` solves any number of right-hand
  sides, and `f.refactor(a)` factors a matrix of the same pattern
  again with the same ordering and pivots where they are still good
  enough, which is what BDF does at each new Jacobian. `Singular(k)`
  names the column with no usable pivot.

  AMD on `Aᵀ + A` and not COLAMD, SciPy's default for `splu`: the
  systems these steps aim at, a PDE's matrix and BDF's `I - γ h J`
  of it, are structurally symmetric or nearly, with a strong
  diagonal, and for them the symmetric ordering with diagonal pivots
  fills less; it is also the simpler of the two, and UMFPACK and
  SuperLU both offer it. A matrix far from symmetric, a circuit's,
  may fill more than under COLAMD, which the tests measure against
  SciPy's `nnz` of L and U (Open questions).
- **Iterative solvers**, for a system too large to factor or for a
  matrix given only as a product: `cg` for a symmetric positive
  definite matrix and `gmres` with restarts for any other, as SciPy's.
  Each takes an operator, anything with `n()` and `apply(x, y)`
  (`sparse.Operator`), which a `Csr` is and a program's matrix-free
  product can be, and a preconditioner, anything with `apply(r, z)`:
  `Jacobi`, the diagonal, and `Ilu0`, an incomplete LU with the
  matrix's own pattern, or `sparse.none()`. The stopping test is
  SciPy's, `‖r‖ ≤ max(rtol ‖b‖, atol)`, and the result is the
  solution, the iterations and the last residual; `NotConverged`
  carries the iterations and the residual reached, since a solver
  that ran out of iterations has an answer that may be good enough.
  Their sums are dot products in index order, so a solve is the same
  on every target, and close to SciPy's iteration for iteration,
  though not its bits: SciPy's dot products are BLAS's.

### BDF in std/ode

```
let opts = ode.options().bdf().tol(1e-6, 1e-9).sparse_jac(pattern)
let sol = ode.solve(heat, 0.0, 1.0, y0[..], opts)?
```

- **SciPy's `BDF`, line for line**, as std/ode's `RK45` and `Radau`
  are SciPy's: the numerical differentiation formulas of orders 1 to
  5 with Klopfenstein and Shampine's κ, a quasi-constant step with
  the history held as backward differences and rescaled when the step
  changes, the order raised or lowered by the error estimates of the
  orders around it, and a simplified Newton iteration on
  `I - c h J`, factored once and reused while it converges. So the
  tests compare steps and evaluations with SciPy's, as for Radau.
- **The Jacobian, dense or sparse.** Dense, it is what Radau takes:
  the program's `solve_jac`, or forward differences. Sparse, the
  program gives a `Csr` from its Jacobian, or only the pattern,
  `sparse_jac(pattern)`, and the solver finds the values by
  differences in groups of columns that share no row (Curtis, Powell
  and Reid), as SciPy's `jac_sparsity` does: a tridiagonal Jacobian
  of any size costs three evaluations of `f`, not `n`. The Newton
  matrix is then factored by `sparse.lu` and refactored, with its
  ordering kept, at each new Jacobian or step.
- **Why both Radau and BDF.** The reasons above for Radau stand for
  the systems they were given for: small, stiff, oscillating, at
  tight tolerances. BDF is for the large: one real matrix to factor,
  where Radau has a real and a complex one of the same size, which
  for a sparse matrix of 10⁵ unknowns is the difference between
  feasible and not; and it is what SciPy's and MATLAB's users reach
  for there (`BDF`, `ode15s`). Neither is the default, as neither is
  in SciPy; the step-too-small message names both.
- **Not yet: a Newton–Krylov BDF**, CVODE's, whose Newton systems are
  solved by GMRES without a matrix at all. std/linalg/sparse's
  `gmres` over an `Operator` is the piece it would need (Open
  questions).

## Integrals, roots, minima and interpolants

Steps 11 to 15 ([#560](https://github.com/poolpOrg/deox/issues/560))
add what a physicist or an engineer reaches for between an ODE and a
linear system: the area under a measured or computed curve, the
temperature where a balance is zero, the parameters that fit, and a
smooth curve through a table. SciPy keeps them in `integrate`,
`optimize` and `interpolate`; here they are three small packages.

### Where they live

- **`std/quad`**: adaptive Gauss–Kronrod on a finite or infinite
  interval, and fixed Gauss–Legendre rules. It imports `std/math`.
- **`std/optimize`**: a root and a minimum in one variable, roots of
  systems, and minima in several. It imports `std/math`, and
  `std/linalg` for Newton's linear systems.
- **`std/interp`**: interpolants in one dimension, linear, cubic
  splines and PCHIP. It imports `std/math`.

Not one package: each is a few hundred lines with nothing shared but
`std/math`, and a program that wants a spline does not want MINPACK.
Not in `std/ode` either, whose name would then be wrong; `std/quad`
is SciPy's `integrate` without its ODE half, which std/ode already is.

### Quadrature

```
import "quad"

let r = quad.quad(fn(x: float) => math.exp(-x * x), 0.0, math.inf())?
println(f"{r.value} ± {r.error} in {r.evals} evaluations")   // √π / 2

let g = quad.gauss_legendre(8)
let s = g.integrate(fn(x: float) => x * x * x * x, -1.0, 1.0)  // 2/5, to rounding
```

- **`quad(f, a, b, opts)` is QUADPACK's**, as SciPy's `quad` calls
  it: QAGS on a finite interval, the 21-point Gauss–Kronrod pair on
  each piece, the piece of largest error bisected, and Wynn's epsilon
  algorithm extrapolating the sequence of sums, which is what lets it
  integrate `1/√x` on `[0, 1]`; QAGI on an infinite or half-infinite
  one, mapped onto `(0, 1]` by `x = a + (1 - t) / t` and integrated
  by the 15-point pair. Line for line, so the tests compare the
  number of evaluations with SciPy's as well as the value, as BDF's
  compare steps.
- **Options** as SciPy's defaults: `epsabs` and `epsrel` of
  `1.49e-8`, `limit` of 50 subintervals, with `points` for known
  breaks inside the interval (QAGP) left to the open questions.
- **The result** is a `Quad` of `value`, `error` (QUADPACK's estimate
  of the absolute error), `evals` and `intervals`.
- **Errors** are QUADPACK's `ier`, as an `Error` that keeps the best
  estimate, since a program that asked for `1e-12` may still want the
  `1e-9` it got: `Subdivisions(value, error)` (the limit reached),
  `RoundOff(value, error)`, `BadIntegrand(value, error)` (a
  singularity it cannot resolve), `Divergent(value, error)`, and
  `NotFinite(x)` for a NaN or an infinity from `f`. SciPy warns and
  returns the value; a `Result` makes the program decide, and `or`
  takes the estimate when it is good enough.
- **Fixed rules**: `gauss_legendre(n)` gives a `Rule` of `n` nodes
  and weights on `[-1, 1]`, computed once by Newton's method on the
  three-term recurrence and compared with SciPy's `roots_legendre`;
  `rule.integrate(f, a, b)` maps them, as SciPy's `fixed_quad`. Exact for polynomials of
  degree `2n - 1`, and no allocation per call, for an inner loop.
- **`f` is called, not vectorised.** SciPy's `fixed_quad` calls `f`
  once on an array of nodes to save Python's per-call cost; a deox
  closure costs a call, so `f` takes one `float` and returns one.

### Roots and minima

```
import "optimize"

// The root of cos x = x in [0, 1], by Brent's method.
let r = optimize.root_scalar(fn(x: float) => math.cos(x) - x, 0.0, 1.0)?

// A minimum of Rosenbrock's function from (-1.2, 1), by BFGS.
let m = optimize.minimize(rosen, [-1.2, 1.0], optimize.bfgs().grad(rosen_grad))?
println(f"{m.x[0]}, {m.x[1]}: f = {m.f} after {m.iterations} iterations")
```

- **One variable.** `root_scalar(f, a, b, opts)` is Brent's method on
  a bracket where `f` changes sign, as SciPy's `brentq`, with its
  `xtol` of `2e-12`, `rtol` of `4 ε` and 100 iterations.
  `minimize_scalar(f, a, b, opts)` is Brent's golden section with
  parabolic steps on a bounded interval, as SciPy's `bounded` method
  (`fminbound`), `xatol` of `1e-5`. Both are SciPy's code line for
  line, so iterations and evaluations are compared exactly.
- **Systems.** `root(f, x0, opts)` with `f(x, out)` writing `n`
  residuals, as std/ode's `f` writes `dy`. Two methods:
  - **Newton's**, with the program's Jacobian, `jac(x, j)` writing
    `n × n` numbers row by row as std/ode's `solve_jac` takes it, or
    forward differences; each step `std/linalg`'s `solve`, with
    backtracking on `‖f‖²` when the full step does not decrease it.
    SciPy has no Newton for systems (its `newton` is elementwise), so
    the test script carries its own, in NumPy, as solve.py carries
    ILU(0), and the iterations are compared with it.
  - **Powell's hybrid method**, MINPACK's `hybrd` and `hybrj`, which
    SciPy's `root(method="hybr")` and `fsolve` call: a dogleg between
    the Newton and the gradient step inside a trust region, with
    Broyden's rank-one updates of the QR of the Jacobian between
    evaluations of it. The default, as in SciPy, because it converges
    from further away. Line for line, with `nfev` and `njev` compared.
- **Minima in several variables.** `minimize(f, x0, opts)` with `f(x)`
  returning a number:
  - **Nelder–Mead**, SciPy's: its initial simplex (5% of each
    component, `0.00025` for a zero), `xatol` and `fatol` of `1e-4`,
    `200 n` iterations, and its `adaptive` coefficients as an option.
    No derivatives, for a noisy or a non-smooth `f`.
  - **BFGS**, SciPy's: the inverse Hessian updated each step, the
    step by the line search of Moré and Thuente (MINPACK-2's
    `dcsrch`, SciPy's `line_search_wolfe1`), with its fallback,
    `gtol` of `1e-5` on the gradient's largest component, and the
    gradient by `grad(x, g)` or by forward differences.
- **The result** is `Root` or `Minimum`: `x`, `f`, `iterations`,
  `f_evals`, `jac_evals` where there is one. **Errors**:
  `NoBracket(fa, fb)` when `f(a)` and `f(b)` have the same sign,
  `NotConverged(iterations, x)`, `NotFinite(x)`, and for Newton
  `Singular(iteration)`. Unlike std/linalg's `NotConverged`, these
  keep the last `x`, as a minimizer's best point so far is what a
  program falls back on.

### Interpolation

```
import "interp"

let s = interp.cubic(xs[..], ys[..], interp.Bc.NotAKnot)?
println(f"{s.at(0.5)}, slope {s.deriv(0.5)}, area {s.integral(0.0, 1.0)}")
let p = interp.pchip(xs[..], ys[..])?          // no overshoot
let l = interp.linear(xs[..], ys[..])?
```

- **`linear`, `cubic` and `pchip`** each give a piecewise polynomial,
  a `Piecewise` of breakpoints and per-piece coefficients in the power
  basis of `x - xᵢ`, as SciPy's `PPoly` holds them: `at(x)`,
  `deriv(x)`, `deriv2(x)`, `integral(a, b)` and `roots()` are then one
  piece of code for the three. `at_all(xs, out)` evaluates a slice.
- **Cubic splines** as SciPy's `CubicSpline`, with `Bc.NotAKnot` by
  default, `Bc.Natural` and `Bc.Clamped(d0, dn)` for the end slopes.
  The system is tridiagonal but for not-a-knot's two rows, solved by
  a banded elimination in deox where SciPy calls LAPACK's
  `gbsv`, so the coefficients agree within a few ulps, not bits.
- **PCHIP** as SciPy's `PchipInterpolator`: each node's slope the
  weighted harmonic mean of its neighbouring secants, zero where they
  change sign, and SciPy's one-sided end slopes, so that monotone
  data gives a monotone curve. Elementwise, so its coefficients are
  SciPy's bit for bit.
- **Outside the data** the polynomial of the end piece is extended,
  as SciPy's `extrapolate=True`, its default; `linear` included,
  where `numpy.interp` holds the end values instead (Open questions).
- **Errors**: `Unsorted(i)` for breakpoints not strictly increasing,
  `TooFew(n)` for fewer points than the interpolant needs, and
  `Lengths(nx, ny)`.

### With units

Each package has an `_in` form over units, as `solve_in` is std/ode's,
generic only in units and so one instance with the plain code:

```
pub fn quad_in[X: unit, Y: unit](f: fn(float[X]) -> float[Y],
    a: float[X], b: float[X], opts: OptionsIn[Y * X]) -> Result[QuadIn[Y * X], Error]
pub fn root_scalar_in[X: unit, Y: unit](f: fn(float[X]) -> float[Y],
    a: float[X], b: float[X]) -> Result[RootIn[X, Y], Error]
pub fn cubic_in[X: unit, Y: unit](xs: []float[X], ys: []float[Y], bc: BcIn[Y / X])
    -> Result[PiecewiseIn[X, Y], Error]
```

- **An integral has the integrand's unit times the variable's.** A
  power in watts over seconds integrates to joules, and assigning it
  to a `float[si.W]` is a compile error. `epsabs` has the integral's
  unit and `epsrel` none.
- **A root has the variable's unit**, and `xtol` with it; `f`'s unit
  is free, as only its sign is used. A minimum's `x` has the
  variable's unit and `f` the function's.
- **An interpolant's slope is `Y / X`, its curvature `Y / X**2`, its
  integral `Y * X`**, and a clamped spline's end slopes are `Y / X`.
- **Systems and minima in several variables are plain `float`**, as
  std/ode's state is: one unit for a slice is rare among a system's
  unknowns, and the program scales at the boundary. `Vec2[U]`-like
  states are the same open question as std/ode's.

The plain forms stay because inference does not reach into a
closure's body: `quad_in(fn(x: float) => x * x, 0.0, 1.0)` cannot find
`Y` from `x * x` and asks for `quad_in[1, 1]`, while a named function
or a closure with its result type written infers both. The plain
`quad` is that one instance with the units written for the program.

### Testing against SciPy

As steps 6 to 8: a script in each package's `testdata/scipy`, naming
SciPy and NumPy's versions, writes the cases and SciPy's answers, and
a test reads them.

- **Quadrature**: smooth, oscillatory, peaked and endpoint-singular
  integrands (`1/√x`, `log x`, `x^-0.9`), a Gaussian and a Lorentzian
  over `(-∞, ∞)`, an exponential over `[0, ∞)`, each at two
  tolerances; the value within SciPy's error estimate of SciPy's and
  of an exact value where there is one (mpmath to 30 digits), the
  number of evaluations exact. Gauss–Legendre nodes and weights for
  `n` of 1 to 100 within two ulps of `roots_legendre`.
- **Roots and minima**: Brent's iterations exact on a dozen functions
  of Alefeld, Potra and Shi's test set; `hybr`'s `nfev` exact on
  Moré, Garbow and Hillstrom's test problems (Powell's singular
  function, Rosenbrock, Helical valley); Nelder–Mead's and BFGS's
  iterations and evaluations exact on Rosenbrock and two others.
- **Interpolation**: each interpolant at 1,000 points in and beyond
  the data, its derivatives and integrals, against SciPy's: PCHIP to
  the bit, the splines within `1e-14` relative.

## Benchmarks

Step 4 writes `bench/numerics/run.py` beside bench/crypto's and adds a
section to bench/RESULTS.md, in its form: the machine, the
toolchains, the command, the best of five runs, and a table per kind.

**Linear algebra**, `n` of 64, 256, 1024 and 2048, `f64` and `f32`:

| case | portable deox | deox `-with blas` | NumPy | plain C | C with CBLAS |
|---|---|---|---|---|---|
| `gemm` | std/tensor's kernels | OpenBLAS | `a @ b` | the triple loop, `-O2` | `cblas_dgemm` |
| `gemv` | | | | | |
| `solve` | blocked LU | `dgetrf_`/`dgetrs_` | `numpy.linalg.solve` | an LU in C | LAPACK |
| `eigh` | QL | `dsyevd_` | `numpy.linalg.eigh` | | LAPACK |

NumPy and C with CBLAS call the same OpenBLAS as `-with blas`, so
those three columns measure what each language costs around one
library call, and the portable column against the plain C one
measures deox's own loops. GFLOP/s are given for `gemm` and
`gemv`, time for the rest.

**ODE solvers**, each to `rtol` `1e-6` and `1e-10`, with the error
against a reference solution at the end point:

- Non-stiff, Dormand–Prince: the Arenstorf orbit (a closed orbit that
  a sloppy solver does not close) and the Lorenz system to `t = 20`.
- Stiff, Radau: Robertson's chemical kinetics to `t = 10¹¹`, and Van
  der Pol with `μ = 1000`.
- Fixed step, RK4: an N-body system of the outer planets, a million
  steps, beside bench/nbody's symplectic loop.

Against `scipy.integrate.solve_ivp` (`RK45`, `Radau`) and a plain C
transliteration of the deox code in `bench/numerics/c`, written
for this benchmark as bench/wordcount's versions are. The table gives
time, steps and evaluations. The same method with the same controller
takes about the same steps in SciPy and in deox, which checks the
comparison is like for like; the time then mostly measures SciPy's
call into Python per evaluation, which is the honest result and not a
flattering one, so a second SciPy column times a right-hand side
compiled with `numba` where it is installed.

## Errors

```
ode: at t = 0.0123: the step size fell to 1.7e-17, below what f64 can
step from t; the problem may be stiff: try Method.Radau
linalg: solve: the matrix is singular: pivot 3 of 4 is zero
linalg: gemm: a is [3, 4] and b is [5, 2]: a's columns are not b's rows
```

The first two are `Error`s with their payloads, the third a panic, as
a shape mismatch is in std/tensor.

## Alternatives not taken

- **BDF as the only stiff solver.** Above: not L-stable past order
  2, and a multistep history the stepper has to manage. It is the
  right method for large sparse systems, and steps 5 to 8 add it for
  them, beside Radau.
- **More sparse formats.** SciPy has seven, among them DIA, BSR and
  LIL; COO to build and CSR and CSC to compute are what every library
  above shares, and what the solvers read.
- **COLAMD as the LU's ordering**, as SciPy's `splu` and Eigen's
  `SparseLU` default to. Above, under "Solving": AMD on `Aᵀ + A` is
  the better ordering for the structurally symmetric systems these
  steps are for, and the simpler.
- **A sparse layout inside `Tensor[T]`**, as PyTorch's sparse tensors
  are. Every dense kernel would branch on it, and a sparse matrix's
  operations are few and different.
- **LSODA's automatic switching.** It needs both a stiff and a
  non-stiff method of the same family and a stiffness detector; the
  error message that says to try Radau is the switch, made by a
  person, once.
- **Returning a new list from `f`**, as SciPy's `fun` does. A list per
  evaluation, and a solve is thousands of evaluations.
- **A state of any type**, as DifferentialEquations.jl takes, through
  an interface with addition and scaling. The stages then call
  through the interface per component operation, or the solver is
  compiled per state type; a slice is what a solver's loops want, and
  both of the ways above to give it units work on one.
- **BLAS always**, as NumPy does. It makes a C library a dependency of
  every program that multiplies two tensors, and gives up std/tensor's
  same bits everywhere for every program, not only those that ask.
- **LAPACKE.** Row-major and friendlier, but not in Accelerate, and
  the transposes it hides are three cases here.
- **A `Matrix` type.** Above: a second type over the same buffer.
- **One package for steps 12 to 14**, SciPy's `scipy` namespace in
  one. Above, under "Where they live": three of a few hundred lines
  each, with nothing shared but `std/math`.
- **Tanh-sinh as the default quadrature**, as Boost.Math and mpmath
  prefer for high precision and endpoint singularities. QUADPACK is
  what SciPy's users compare against and what step 12's tests can
  match evaluation for evaluation; tanh-sinh is an open option for
  `Float[P]` later.
- **Vectorised integrands**, `f` called on a slice of nodes as
  SciPy's `fixed_quad` calls it. A deox closure costs one call per
  node, not one per interpreter round trip, so the slice saves little
  and makes every integrand write a loop.
- **More root finders**: SciPy's `ridder`, `toms748`, `bisect`,
  `newton` and `halley` in one variable. Brent's method is the one
  SciPy's `root_scalar` picks for a bracket, and is never much worse
  than the others.

## How it would be built

1. **The sketch:** this document.

   *Done.* This page, in #524. Where what was built differs from it,
   the *Done* paragraph of that step says so.

2. **ODE solvers:** `std/ode` with `rk4`, `solve` and the stepper over
   `[]float`, Dormand–Prince and Radau IIA, dense output, the counts,
   the errors, and `solve_in` over units. Radau's LU is a private
   portable one, moved into std/linalg by step 3. Tests on problems
   with known solutions: exponential decay, the harmonic oscillator
   (its energy over a thousand periods), a Kepler orbit closing on
   itself; RK4's order from halving `h`; and against SciPy's results
   for the Arenstorf orbit, Lorenz, Robertson and Van der Pol, written
   by a committed Python script into test data, as msgpack's reference
   bytes are written by a committed Go program, and compared within
   the tolerances with the step counts close to SciPy's. A unit
   mistake in a derivative is refused, in err/. The site's line loses
   "an ODE solver".

   *Done.* `std/ode` has `solve` and `solve_jac` (with the program's
   Jacobian), `rk4`, `stepper` and `stepper_jac`, `options()` with
   `radau`, `tol`, `dense_output`, `at_times` and `with_max_step`, and
   a `Solution` with `len`, `t`, `y`, `last`, `at` and `stats`.
   Dormand–Prince (std/ode/rk45.dx) and Radau IIA (std/ode/radau.dx)
   follow SciPy's `RK45` and `Radau` line for line: the coefficients,
   the first step, the RMS error norm, the controller, Radau's Newton
   iteration on Hairer's transformed system with its stopping rule,
   its predicted step and its rule for a new Jacobian, and the dense
   output of order 4 and 3. Where it differs from this page:
   - **Options are built, not written as a literal.** A struct literal
     names every field (SPEC §11.2), so a program starts from
     `ode.options()` and chains `.radau().tol(1e-6, 1e-9)`, or sets a
     public field.
   - **The stepper takes f at each step**, `s.step(f)`. A closure
     captures by borrow when it is passed and cannot be kept, so a
     stepper that held f would need f to own what it reads.
   - **No `Singular` error.** A Newton matrix with a zero pivot gives a
     step that does not converge, which is halved, as in SciPy, and
     ends in `StepTooSmall` if it never does. `BadInput` is new: a
     negative tolerance, an `atol_each` of the wrong length, a
     `t_eval` outside the span.
   - **A Jacobian by differences is forward differences** with
     Hairer's increments, not SciPy's adaptive `num_jac`, so the
     comparison with SciPy gives both sides the Jacobian.
   - **`solve_in` copies.** The solvers are written over `float`, and
     `solve_in` calls `solve` with a closure that copies the state into
     a list of `float[U]` and the derivative out of one of `float[U / T]`
     at each call of f, n numbers each way: one instance whatever the
     units, as planned, but not free. `options_in[U, T](atol)` gives
     `OptionsIn` with `atol` in U and the times in T, and `SolutionIn`
     the states and times with their units.
   - **Radau's LU** is a private real one and a complex one, the
     complex one pivoting on `|re| + |im|` as LAPACK's `zgetrf` does.

   Tested by std/ode's `ode_test.dx`, under both backends: exponential
   decay forwards and backwards in time with both methods, the
   oscillator's energy after a thousand periods within 1e-6, a Kepler
   ellipse of eccentricity 0.5 back at its start after one period
   within 1e-8, RK4's error falling by about 16 when h is halved, a
   stiff problem whose solution is `cos t` on which Radau takes fewer
   than a tenth of Dormand–Prince's steps, with the Jacobian and by
   differences, the interpolants against `sin` and `cos`, `t_eval`, a
   stepper taking `solve`'s steps exactly, and each error with its
   message. `units_test.dx` solves a spring in metres and seconds, and
   err/odeunits.dx in internal/checker holds the refusals: a
   derivative in metres for a state in metres, and times in hours for
   a solve in seconds. `scipy_test.dx` reads `testdata/scipy/scipy.txt`,
   written by `testdata/scipy/make.py` with SciPy 1.16.3 and NumPy
   2.3.5, and solves its five cases: the Arenstorf orbit at `rtol`
   1e-6 and 1e-10, Lorenz to t = 5, and with Radau and their Jacobians
   Robertson to t = 1e5 and Van der Pol at μ = 1000 to t = 3000. Four
   take SciPy's steps and evaluations exactly, Van der Pol 1287 steps
   to SciPy's 1282, and the test allows 2%. The states at the end and
   at ten times from the interpolants agree within two tolerances
   taken at the state's largest component; at `rtol` 1e-10 the
   Arenstorf orbit's y, near 0 at the end, is 1.1 of those after 1095
   steps. Changing Dormand–Prince's safety factor from 0.9 to 0.85
   makes the test fail, at 186 steps to 179.
3. **BLAS and LAPACK bindings:** `std/linalg` with `gemm`, `gemv`,
   `solve`, `lu`, `eigh` and `eig`, portable and on OpenBLAS and
   Accelerate; `with("name")` in build conditions and `-with` in the
   driver and the tools; `Tensor.matmul` on BLAS in a build with it.
   Tests: each function against known matrices (Hilbert, Wilkinson,
   a rotation's complex eigenvalues), the portable code held to its
   bits under both backends, BLAS held to it within the error bound
   in a CI job that installs OpenBLAS, and std/tensor's own tests run
   again under `-with blas`. The site's line loses the BLAS clause.

   *Done,* in two parts. The first is `-with NAME` and
   `@build(with("NAME"))`, in SPEC §8.5 and §10; the language server
   and `deox doc` read a package as a default build does, with no name.
   The second is `std/linalg` with `gemm`, `gemm_t`, `gemv`, `lu` and
   `LU.solve`, `solve`, `eigh` and `eig`, an `Error` of `Singular` and
   `NotConverged`, and `lu_in`, `lu_solve_in`, `clu_in` and
   `clu_solve_in` over slices, which std/ode's Radau now calls in place
   of its own. Where it differs from this page:
   - **The bindings are one package for both builds.**
     `std/linalg/blas` binds `cblas_dgemm`, `cblas_sgemm`,
     `cblas_dgemv`, `cblas_sgemv`, `dgetrf_`, `dgetrs_`, `dsyev_` and
     `dgeev_` in `cblas.dx`, under `with("blas")`, with `link
     "openblas"` beside it and `link "framework:Accelerate"` on macOS.
     `none.dx`, under `!with("blas")`, has the same functions, which
     panic, and `linked()` false: a package with no file for a build
     is an error, and std/tensor imports it in every build. So
     std/linalg and std/tensor have no file per build of their own;
     they ask `blas.linked()`, a constant in each build.
   - **`dsyev_`, not `dsyevd_`**, for one workspace instead of two.
   - **The inputs are copied.** A pointer to a slice's first element
     is taken only from a slice that may be written (SPEC §11.19), so
     what BLAS only reads is copied first: n² numbers against gemm's
     n³ operations.
   - **`gemv`'s deox code is a dot product per row in order**, not
     the `Simd` kernels; `gemm`'s is std/tensor's `matmul`.
   - **An eigenvector of a complex eigenvalue** is defined up to a
     complex factor, which differs between the builds. `Eig.vector(k)`
     is of unit length in both, and the tests hold `A v = λ v`, not the
     vectors' components.
   - **Accelerate is not tested.** CI has no macOS step for `-with
     blas`; the darwin file is what Apple documents, and the open
     question below on linking it is settled by `framework:` in
     `link`, which macOS builds already use.
   - **OpenBLAS's threads** are left to `OPENBLAS_NUM_THREADS`, as the
     open question below asks.

   `Tensor.matmul` on `f32` and `f64` calls `cblas_sgemm` or
   `cblas_dgemm`, or gemv for a vector, when `m k n` is 64³ or more in
   a build with BLAS, and the kernels otherwise. Tested by std/linalg's
   `linalg_test.dx`, in both builds and under both backends: `gemm_t`
   in its four transposes against the sum written out, within
   `4 k ε`, on `f32` and on `int`; `gemv`; a Hilbert system of 6, whose
   condition number is about 1.5e7, solved to 1e-8, with one and two
   right-hand sides; a singular matrix's pivot and message; `eigh` of
   the second difference of 8, `2 - 2 cos(kπ/9)`, with its vectors
   orthonormal and `A v = λ v` within 1e-13; and `eig` of a rotation,
   `i` and `-i`, of the companion of `(x - 1)(x - 2)(x - 3)`, and of a
   7 by 7 matrix of full rank with complex pairs, the residuals within
   1e-12 and the sum of the eigenvalues the trace. `blas_test.dx`,
   under `-with blas`, holds LAPACK's `solve`, `eigh` and `eig` to the
   deox code's answers in the same build, within 1e-10, 1e-13 and
   1e-12. std/linalg/blas's tests call each binding on a small
   matrix. std/tensor's `blas_test.dx` holds a 70 by 64 by 66 product
   on BLAS within `k ε` of the kernels', and different in some last
   bits, which shows it was BLAS's; below 64³ the kernels' bits are
   kept; and its bit-for-bit tests of the kernels call them by name
   in that build. The CI job `blas` installs Ubuntu's
   `libopenblas-dev` and runs std/linalg, std/linalg/blas, std/tensor,
   std/tensor/grad and std/ode with `-with blas` under both backends;
   locally the same ran on Arch Linux's reference BLAS, CBLAS and
   LAPACK, through a `libopenblas.so` that names them. The
   second-difference matrix stands in for Wilkinson's, as its
   eigenvalues have a closed form.
4. **A benchmark** in bench/RESULTS.md against NumPy, SciPy and
   plain C, as above.

   *Done.* `bench/numerics/run.py` builds `bench/numerics/deox/numerics.dx`
   with and without `-with blas` and `bench/numerics/c/numerics.c`, and
   runs `bench/numerics/py/numerics.py` under NumPy and SciPy. It checks
   that all of them compute the same results, and that the C
   transliteration of std/ode gets the same bits, steps and
   evaluations. Then it times every case, and writes the tables of
   bench/RESULTS.md's section of 2026-11-30. Where it differs from the
   plan above:
   - The linear algebra is gemm at 64, 256 and 1024, gemv at 1024 and
     4096, solve at 256 and 1024, and eigh at 128 and 512. 2048 is left
     out, as plain C's triple loop alone takes seconds there.
   - RK4 integrates the Arenstorf orbit in 200,000 fixed steps rather
     than the outer planets, whose data would be a download.
   - There is no column for a right-hand side compiled by numba: numba
     is not installed, and installing it would be a download too.
   - The BLAS columns ran on Arch Linux's reference netlib BLAS and
     LAPACK, not on OpenBLAS, and say so. NumPy's column is the
     OpenBLAS in its wheel, on 32 threads.

   What it found: std/ode takes SciPy's steps and runs 80 to 240 times
   as fast, and takes 1.4 to 2 times as long as the same code in C.
   std/linalg's gemm, on std/tensor's kernels, is 1.8 times as fast as
   C's loop at 1024. The copy that `-with blas` makes of its inputs
   doubles gemv's time on netlib, as long a pass over memory as the
   product itself.

5. **The sketch of #557:** "Large and sparse systems" above, the
   "How others do it" entries for sparse matrices, and these steps.

   *Done.* This page's "Large and sparse systems" and the entries
   above. Where what is built differs from it, the *Done* paragraph
   of that step says so.

6. **Sparse matrices:** `std/linalg/sparse` with `Coo`, `Csr` and
   `Csc`, the conversions between them and to and from a dense
   `Tensor[float]`, `transpose`, `matvec`, `matmul` of two sparse
   matrices and `matmul_dense`. Tested against SciPy's results,
   written by a committed script into test data with its SciPy and
   NumPy versions: conversions with repeats and unsorted triplets,
   `matvec` and the sparse product bit for bit, on random matrices
   of a few densities and on the five-point Laplacian; under both
   backends.

   *Done.* `std/linalg/sparse` has `builder[T](rows, cols)`, a `Coo`
   with `push`, `len`, `shape`, `to_csr` and `to_csc`; `Csr` and `Csc`
   with `shape`, `nnz`, `indptr`, `indices`, `values`, `get` (a binary
   search in the row or column), `matvec`, `transpose`, `to_dense` and
   the conversion to the other; `Csr`'s `matvec_into`, `matmul` and
   `matmul_dense`; and `from_dense(t, drop)`. Where it differs from
   the sketch above:
   - **The element type is named**, `sparse.builder[float](n, n)`, as
     the builder has no element to infer it from.
   - **The conversions are two stable counting sorts**, by the minor
     index and then the major, so each row's repeats are next to each
     other in the order they were pushed and are added in it. SciPy
     adds them in the order its sort of each row leaves them, which
     this does not promise to be; the test data's repeats are
     integers, which add exactly in any order.
   - **An exactly zero sum of a product is not stored**, as SciPy's
     `csr_matmat` drops it; an explicit zero pushed into a `Coo` is
     kept, as SciPy keeps it.
   - **`Csc` has `matvec` too**, column by column. Each element of the
     result adds its products in the order of the columns, as `Csr`'s
     does, and the test holds it to SciPy's bits as well.

   Tested by `scipy_test.dx`, which reads `testdata/scipy/scipy.txt`,
   written by `testdata/scipy/make.py` with SciPy 1.16.3 and NumPy
   2.3.5. Six cases: a 4 by 5 matrix by hand with unsorted triplets,
   repeats, an explicit zero and an empty row and column; random
   matrices of 40 by 30, 200 by 200 and 50 by 300, with integer
   repeats among their triplets, at densities of 1 to 15 percent; the
   five-point Laplacian of a 12 by 12 grid by itself; and a product
   that cancels to an exact zero. Each case's CSR and CSC, from the
   `Coo` and from each other, `matvec` on both, the product with a
   sparse matrix and with a dense one of three columns, and the
   transpose are SciPy's bit for bit. Reversing the order of
   `matvec`'s sum makes the test fail. `sparse_test.dx` checks the
   accessors, the dense conversions, `f32` elements and empty
   matrices by hand. internal/checker's `sparseshape.dx` holds the
   panic of a product of mismatched shapes. All of it passes under
   both backends and `-effects`.

7. **Solvers:** `sparse.lu` with AMD on `Aᵀ + A`, `solve` and
   `refactor`; `cg` and `gmres` over `Operator`, with `Jacobi` and
   `Ilu0`. Tested against SciPy: solutions within the tolerances on
   the Laplacian, a convection-diffusion matrix and a circuit-like
   unsymmetric one, the fill of L and U beside SuperLU's, the
   iterations of CG and GMRES beside SciPy's, `Singular` and
   `NotConverged` with their messages; timed against SciPy's `splu`.

   *Done.* `sparse.lu(a)` and `lu_with(a, ordering, threshold)` on a
   `Csc[float]` give an `Lu` with `solve`, `refactor`, `nnz` and
   `ordering`; `cg` and `gmres` take any `Operator` (`n()` and
   `apply(x, y)`, which `Csr` now has) and any `Preconditioner`
   (`solve(r, z)`): `none()`, `Jacobi.of(a)` and `Ilu0.of(a)`, with a
   `Tol` from `tol(rtol, atol)` and its `restart` and `max_iter`, and
   return a `Solved` of `x`, `iterations` and `residual`. The `Error`
   is `Singular(column)`, `ZeroDiagonal(row)`, for Jacobi and ILU(0),
   and `NotConverged(iterations, residual)`. Where it differs from the
   sketch:
   - **The ordering is exact minimum degree, not AMD.** It eliminates
     the node of fewest neighbours on the elimination graph of
     `Aᵀ + A`, the lowest of equals, and makes its neighbours a clique,
     with each degree exact: the ordering AMD approximates to be
     faster. Its fill is within 2% of SuperLU's `MMD_AT_PLUS_A` on the
     test's 20 by 20 Laplacian and 9% below it on the circuit-like
     matrix, but 20% to 25% above it on Laplacians of 100 and 200
     squared. And it is slow: on the 200 by 200 grid, 40,000 unknowns,
     the ordering takes 556 ms of `lu`'s 760, where SciPy's `splu`
     takes 60 ms in all. The factorization alone, 204 ms, is about
     three times SuperLU's supernodal one. AMD's quotient graph is the
     open question below.
   - **`refactor` keeps the ordering and chooses the pivots again** by
     the same threshold, rather than keeping the pivots where they are
     still good enough: the same work, and no second rule.
   - **`NotConverged` does not carry the last iterate**, as an `Error`
     holds the numbers that explain it; a program that wants it with
     fewer iterations sets `max_iter` and reads the residual.
   - **Each solver is SciPy's line for line**: CG's loop and its
     strict test `‖r‖ < atol`; GMRES preconditioned on the left, with
     Givens rotations as LAPACK's `dlartg`, `max_iter` counting
     restarts, and SciPy's adaptive tolerance for the inner iterations.
     So the iterations are SciPy's exactly, not to a tolerance.

   Tested by `scipy_solve_test.dx`, which reads
   `testdata/scipy/solve.txt`, written by `testdata/scipy/solve.py`
   with SciPy 1.16.3 and NumPy 2.3.5: the five-point Laplacian of a 20
   by 20 grid, an upwind convection-diffusion matrix on the same grid,
   and a circuit-like unsymmetric matrix of 300 with three couplings a
   row. The LU's solutions agree with `splu`'s within `1e-12` of their
   largest, and its fill is held to at most a quarter over SuperLU's
   `MMD_AT_PLUS_A` (7,458 to 7,344, 7,458 to 7,344 and 9,713 to
   10,615; COLAMD gives 10,048, 10,048 and 13,044). CG with no
   preconditioner, Jacobi and ILU(0) on the Laplacian, and GMRES with
   each on all three, take SciPy's iterations exactly, 11 to 130, and
   agree with its solutions within `1e-8`; ILU(0) is computed in the
   script, as SciPy has none. Halving GMRES's inner tolerance makes the
   test fail, at 133 iterations to 130. `lu_test.dx` holds the rest:
   the 30 by 30 Laplacian solved to `1e-12` with less than half the
   natural order's fill (20,702 to 54,058), pivoting off a zero
   diagonal, the threshold at 0.1 and 1, `refactor` with new values,
   each error's message, ILU(0) of a tridiagonal matrix being its LU,
   so that GMRES takes one iteration, `NotConverged` and `b = 0`, and
   CG over a matrix-free `Operator`. All of it under both backends
   and `-effects`.

8. **BDF:** `ode.options().bdf()` in std/ode, as SciPy's `BDF`, with a
   dense or a sparse Jacobian and `sparse_jac(pattern)`. Tested
   against SciPy on Robertson, its steps and evaluations, and on a
   large discretised PDE, a 1-D Brusselator of a few thousand
   unknowns, with a sparse Jacobian; the counts of evaluations that
   grouped differences save.

   *Done.* `Method.Bdf`, `options().bdf()` and `sparse_jac(pattern)`,
   an `Options.jac_pattern` of a `sparse.Csr[float]` whose values are
   ignored, with `solve`, `solve_jac`, the stepper and dense output as
   for the other methods. std/ode/bdf.dx is SciPy's `BDF` line for
   line: `compute_R` and `change_D`, `solve_bdf_system` with its four
   iterations and its stopping rule, the step's loop with its new
   Jacobian at the prediction when Newton fails, and the choice of the
   order from the three error estimates. Where it differs from the
   sketch:
   - **A sparse Jacobian of the program's is the pattern's values.**
     The `jac` that `solve_jac` takes for a dense Jacobian, which
     writes n × n numbers row by row, writes the pattern's elements in
     its CSR order for a sparse one, so one signature serves both and
     the solver keeps a single list of values, with no matrix built a
     step.
   - **The groups of columns are greedy in column order**, where
     SciPy's `group_columns` takes the columns in a random order of
     seed 0. On the Brusselator's pattern both make four groups.
   - **The Newton matrix keeps its ordering**: the first LU orders it
     and each later one is `refactor`, where SciPy's `splu` orders
     every matrix again.
   - **The dense output is in the power basis** of the step's `x`, as
     std/ode's other interpolants are, converted from SciPy's product
     form, so it agrees with SciPy's to rounding, not to the bit.
   - **The sparse path allocates**: each LU builds its matrix and each
     Newton iteration's solve returns a new list. The dense path, as
     Radau's, does not.

   Tested by `bdf_test.dx`, which reads `testdata/scipy/bdf.txt`,
   written by `testdata/scipy/bdf.py` with SciPy 1.16.3 and NumPy
   2.3.5: Robertson to `t = 1e5` and Van der Pol at μ = 1000 to 3000
   with their dense Jacobians, and the 1-D Brusselator of Hairer and
   Wanner on 500 points, 1000 unknowns, to `t = 10`, with its sparse
   Jacobian given and again with only its pattern. The steps, the
   evaluations of f and of the Jacobian, and the LU factorizations
   are SciPy's exactly in all four (327, 1848 and 224 steps; 68, 419
   and 42 LU), not within 2% as the Radau comparison allows. With only
   the pattern, each of the two Jacobians costs five evaluations, the
   point and four groups, where columns one at a time would cost
   1000; SciPy does not count those, and the test checks that std/ode
   counts them. The states at the end and from the interpolants at ten
   times, every 50th component of the Brusselator, agree within two
   tolerances. Changing Newton's iterations from 4 to 5 makes the test
   fail, at 330 steps to 327. By hand: decay forwards and backwards,
   the stiff problem whose solution is `cos t` with its Jacobian and by
   differences in the same steps, Van der Pol by dense differences
   against its Jacobian, a stepper taking `solve`'s steps with its
   interpolant at each step's end within `1e-12` of the state, and a
   pattern of the wrong size. Under both backends and `-effects`. The
   Brusselator takes 61 ms with its Jacobian and 58 ms with only its
   pattern, under `-O`; SciPy's `BDF` takes 44 and 57.

9. **AMD:** the ordering of step 7 replaced by Amestoy, Davis and
   Duff's approximate minimum degree on a quotient graph, with
   element absorption and mass elimination, for its speed on large
   grids and a fill nearer SuperLU's (Open questions, "AMD's quotient
   graph"). Tested against SciPy's fill and timed against `splu` as
   step 7 was.

   *Done.* std/linalg/sparse/amd.dx is SuiteSparse's `amd_2` and its
   postorder, from the published algorithm, with AMD's defaults:
   approximate external degrees bounded by what is left, supervariables
   found by a hash, mass elimination, aggressive absorption, garbage
   collection of the quotient graph's lists, and the rows of more than
   10 √n neighbours, 16 at least, ordered last. `Ordering.MinDegree`
   is now `Ordering.Amd`, still the default. Where it differs from the
   sketch:
   - **Its fill is SuperLU's MMD's, not below it.** On step 7's
     matrices it is 7,404 to `MMD_AT_PLUS_A`'s 7,344 on the 20 by 20
     Laplacian and the convection-diffusion matrix (exact minimum
     degree gave 7,458), and 9,715 to 10,615 on the circuit-like one.
     On the 100 by 100 and 200 by 200 grids, numbered row by row, it is
     11% over (412,664 to 371,346, and 2,163,822 to 1,952,434), where
     exact minimum degree was 20% to 25% over. That gap is MMD's luck
     with the row-by-row numbering: on the 100 by 100 grid numbered
     at random, by four seeds, MMD fills 416,198 to 433,220 and AMD
     413,058 to 422,682, below MMD in three and 0.1% over in the
     fourth; on 20 by 20 and 30 by 30
     grids numbered at random, AMD is below MMD in 8 of 12 and within
     3% in the others. The test holds AMD to within 1% of MMD on step
     7's three matrices.
   - **The ordering is no longer the time.** On the 200 by 200 grid,
     40,000 unknowns, `lu` takes 163 to 175 ms, of which the ordering
     takes 12 to 20, where it took 760 with 556 in the exact minimum
     degree; SciPy's `splu` takes 55 to 65 ms on the same machine. What
     is left is the factorization, left-looking and column by column,
     about two and a half times SuperLU's supernodal one (Open
     questions, "SuiteSparse or SuperLU under `-with`").

   Tested by `scipy_solve_test.dx`, its bound on the fill tightened
   from a quarter over SuperLU's to 1%, and by `lu_test.dx`: the 30 by
   30 Laplacian's fill held at 20,462 (MMD's is 20,196); the order
   with the least room AMD runs in, where garbage collection compacts
   the lists twice, the same as with room to spare, on that grid and
   on an unsymmetric matrix; and a matrix of 400 with a row and column
   joined to all, rows joined to none and two components, whose order
   is a permutation with the dense node last and whose LU solves.
   Turning off supervariables makes both tests fail, at 20,870. Mass
   elimination and aggressive absorption save work, not fill, and on
   a grid run 3 times and once in 7,509 pivots; turning either off
   leaves the order's fill as it is on every matrix above, so the
   tests see them only through the permutations and solves being
   right. Under both backends and `-effects`.

10. **The site:** the physics sections of htdocs/for-you.html and
    htdocs/personas.html lose "sparse matrices, and BDF".

    *Done.* for-you.html's physicist names BDF among the ODE solvers
    and the sparse LU, CG and GMRES, and its "Not yet" keeps only step
    9's ordering; personas.html's ODE claim says BDF takes SciPy's
    steps, evaluations and factorizations exactly.

11. **The sketch of #560:** "Integrals, roots, minima and
    interpolants" above, the "How others do it" entries for QUADPACK,
    MINPACK and SciPy's `interpolate`, and these steps.

    *Done.* This page's "Integrals, roots, minima and interpolants" and
    the entries above. Where what is built differs from it, the *Done*
    paragraph of that step says so.

12. **Quadrature:** `std/quad` with `quad` (QUADPACK's QAGS and QAGI)
    and `gauss_legendre`, and `quad_in` over units. Tested against
    SciPy's `quad`, its values and evaluations, and `roots_legendre`.

    *Done.* `quad(f, a, b, opts)` with `options()`, `with_tol` and
    `with_limit`, a `Quad` of `value`, `error`, `evals` and
    `intervals`, and an `Error` whose `message` says why;
    `gauss_legendre(n)`, a `Rule` with `nodes`, `weights`, `integrate`
    and `integrate_in`; and `quad_in` with `options_in` and `QuadIn`.
    std/quad/quad.dx is QUADPACK's `dqagse`, `dqagie`, `dqk21`,
    `dqk15i`, `dqpsrt` and `dqelg`, written from the published
    routines, which are in the public domain, as SciPy's wheel carries
    no source; its constants were checked first to integrate
    polynomials to their degrees within 6e-17. Where it differs from
    the sketch:
    - **A sixth error, `NoConvergence(value, error)`**, QUADPACK's ier
      4, rounding in the extrapolation's table, which the sketch left
      out.
    - **The rules are tested against mpmath, not `roots_legendre`.**
      SciPy's weights are 1e-12 off at 50 nodes and 1e-11 at 100;
      `gauss_legendre`'s nodes and weights, by Newton's method on the
      recurrence, are within 4 ε of mpmath's to 40 digits for every
      `n` tested, and `integrate` agrees with SciPy's `fixed_quad`
      within what SciPy's weights allow.
    - **`quad_in` takes its options**, as `solve_in` does: a default
      parameter cannot depend on a unit parameter. `quad.options_in()`
      takes its unit from the call.
    - **An interval from ∞ to ∞, or -∞ to -∞, is 0**, with no
      evaluation.

    Tested by `scipy_test.dx`, which reads `testdata/scipy/quad.txt`,
    written by `testdata/scipy/quad.py` with SciPy 1.16.3, NumPy 2.3.5
    and mpmath 1.3.0, from SciPy's `_qagse` and `_qagie`, the wrappers
    `quad` calls, which return QUADPACK's ier: 26 integrals, smooth,
    oscillatory, peaked, singular at an end, on half and whole infinite
    lines and reversed, with each of ier 0 to 5; and a sweep of 194
    over nine families of integrands, their parameters, three
    tolerances and two limits. In all of them the ier, the evaluations
    and the pieces are SciPy's exactly, the value within `1e-13` of
    SciPy's and the error estimate within `1e-9`, and where mpmath
    gives the integral, the value is within the estimate of it, or of
    rounding. That holds where the integrand's values are SciPy's bit
    for bit, which the test checks by a hash of all of them that the
    script also writes. On another libm, as Android's, `cos` or `pow`
    rounds apart in the last bit, and QUADPACK's error estimate, a
    difference of two sums to the power 1.5, and the extrapolation's,
    a difference of its last results, carry that into their second
    digit, and at tight tolerances into another count. There, the test
    holds the outcome, or two that rounding alone decides, and the two
    values within their estimates of each other; it passes so under
    five perturbations of every value by an ulp, where the exact
    comparison does not. A
    wider sweep of 2,976, not checked in, agreed as fully. Changing
    the estimate's exponent of 1.5, the first `small` of 0.375, the
    count of failed extrapolations before ier 5, the test for
    divergence, the epsilon algorithm's test for an irregular table or
    the count of rounding steps before ier 2 makes the test fail; for
    the last two the wider sweep found the integrals they decide, five
    and two, and one of each is in the checked-in sweep. Three changes make
    no difference to any of the 2,976 and are not tested: the order of
    pieces of exactly equal error, in `dqpsrt` and in the bisection,
    and the table's cap at 50 sums. `quad_test.dx` holds the rest: a
    closure reading its parameter, an empty interval, a reversed one
    negating in the same evaluations, a pole at the rule's centre as
    `NotFinite`, one piece too few for a peak, each error's message,
    watts over seconds integrating to joules by `quad_in` and
    `integrate_in` with `quad`'s evaluations, and rules of 1 to 29
    nodes exact to degree `2n - 1` and not `2n`. internal/checker's
    `quadunits.dx` holds the compile errors: an integral of watts over
    seconds taken for watts, and bounds in hours. All of it under both
    backends and `-effects`.

13. **Roots and minimization:** `std/optimize` with `root_scalar`
    (Brent), `minimize_scalar` (bounded Brent), `root` (Newton and
    MINPACK's hybrid Powell) and `minimize` (Nelder–Mead and BFGS),
    and the `_in` forms of the first two. Tested against SciPy's
    `optimize`, iterations and evaluations exactly.

    *Done.* `root_scalar` and `minimize_scalar` with their options and a
    `Scalar`; `root` and `root_jac` with `hybr()` or `newton()` and a
    `Root`; `minimize` and `minimize_grad` with `nelder_mead()` or
    `bfgs()` and a `Minimum`; `root_scalar_in` and `minimize_scalar_in`
    with a `ScalarIn`; and an `Error` of `NoBracket`, `NotConverged`,
    `NoProgress`, `Singular` and `NotFinite`, with its `message`.
    std/optimize is SciPy's code line for line: `brentq`, the C of
    `Zeros/brentq.c`, and MINPACK's `hybrd`, `hybrj`, `fdjac1`, `qrfac`,
    `qform`, `dogleg`, `r1updt`, `r1mpyq` and `enorm`, written from the
    published routines, as SciPy's wheel carries neither; the bounded
    Brent, Nelder–Mead, BFGS, Moré and Thuente's `dcsrch` and `dcstep`,
    and `line_search_wolfe2` with `_zoom`, from SciPy's Python. Where
    it differs from the sketch:
    - **The gradient and the Jacobian are arguments**, of
      `minimize_grad` and `root_jac`, not of the options, as std/ode's
      `solve_jac` takes its Jacobian: an option holding a closure would
      have to own it.
    - **`NotConverged` and `NoProgress` carry the evaluations** and the
      last point; `NoProgress` is the hybrid method's statuses 3 to 5
      and BFGS's lost precision, and Newton's step that 30 halvings
      cannot make decrease.
    - **SciPy's `nfev` for the hybrid method is MINPACK's plus two**,
      the calls its wrapper makes at `x0` before MINPACK starts; std's
      `f_evals` is MINPACK's own count.
    - **BFGS by differences takes SciPy's iterations, and its
      evaluations within one gradient's.** With the program's gradient
      the counts are SciPy's exactly. By differences, a step of √ε
      turns the last bit of an iterate into the gradient's eighth digit,
      and NumPy's matrix products, which OpenBLAS rounds with fused
      multiply-adds, put the second iterate of Rosenbrock two ulps from
      std's: 111 evaluations and 37 gradients to SciPy's 114 and 38,
      the same 31 iterations and a minimum within 1e-4. The other four
      problems match exactly.
    - **Newton's method has no SciPy counterpart** for systems, so the
      script carries the same method in NumPy and the test holds std's
      to its iterations and evaluations exactly.
    - **The `_in` forms take their tolerance as an argument**, in the
      variable's unit, rather than in options.

    Tested by `scipy_test.dx`, which reads
    `testdata/scipy/optimize.txt`, written by
    `testdata/scipy/optimize.py` with SciPy 1.16.3 and NumPy 2.3.5,
    each function written in both operation for operation: `brentq` on
    eleven functions at two tolerances, with no bracket and with the
    iteration limit reached; the bounded method on six at two
    tolerances and with its evaluations run out; Nelder–Mead, plain and
    adaptive, and BFGS with and without the gradient on Rosenbrock in
    2 and 5 variables, Beale, Himmelblau and a bowl from 0; the hybrid
    method with and without the Jacobian on Rosenbrock, Powell's
    singular function (status 5), the helical valley, Broyden's
    tridiagonal system and the trigonometric one of 5, and with its
    evaluations run out; Newton on four of them. The outcome, the
    iterations and the evaluations are SciPy's exactly, as above, and
    the points within `1e-15` of SciPy's, relative, BFGS's with the
    gradient within `1e-10` and Newton's within `1e-12`. That holds
    where the functions give the bits they gave SciPy, which the test
    checks by a hash of their values that the script also writes: all
    of them for Brent, Nelder–Mead and the hybrid method, and those at
    x0 for Newton, whose later iterates LAPACK rounds apart. On another
    libm, as Android's, `cos`, `exp` or `pow` rounds apart in the last
    bit and the paths part from SciPy's; there the test holds the
    outcome and the point or the minimum to the method's tolerance,
    and passes so under five perturbations of every value by an ulp.
    BFGS's functions call no libm function and are held everywhere.
    Changing
    Brent's test for a short step or its tolerance, the golden section
    or the bounded tolerance, Nelder–Mead's step for a zero component,
    `wolfe1`'s first step, `dcsrch`'s extrapolation bound, the BFGS
    update, the step of the differences, the hybrid method's halving
    of its bound, its Broyden update, its dogleg, its first bound or
    its count of slow steps, or Newton's test for a decrease each
    makes the test fail. Three changes do not and are not tested:
    Nelder–Mead's contraction test and its order of equal values,
    which only exact ties of f decide, and the hybrid method's status
    4, which none of the problems reaches. `optimize_test.dx` holds the
    rest: a root at an end in no iteration, closures reading their
    parameters, no bracket, NaN from each kind of method, a singular
    Newton system, each error's message, and a ball's landing time and
    highest point with units in `root_scalar`'s steps. internal/checker's
    `optimizeunits.dx` holds the compile errors: a root in seconds
    taken for metres, and a tolerance in metres. All of it under both
    backends and `-effects`.

14. **Interpolation:** `std/interp` with `linear`, `cubic` (natural,
    clamped and not-a-knot) and `pchip`, one `Piecewise` with `at`,
    `deriv`, `integral` and `roots`, and `cubic_in` and its kin.
    Tested against SciPy's `CubicSpline` and `PchipInterpolator`.

    *Done.* `linear`, `pchip` and `cubic` with `Bc.NotAKnot`,
    `Bc.Natural` and `Bc.Clamped(d0, dn)`, each a `Piecewise` with
    `at`, `deriv`, `deriv2`, `at_all`, `integral`, `roots`,
    `breakpoints`, `degree` and `coefficients`; `linear_in`, `pchip_in`,
    `cubic_in`, `natural_in` and `clamped_in`, a `PiecewiseIn[X, Y]`;
    and an `Error` of `Lengths`, `TooFew`, `Unsorted` and `NotFinite`.
    The construction is SciPy's `CubicHermiteSpline`, `CubicSpline` and
    `PchipInterpolator`, from SciPy's Python, and the evaluation
    `PPoly`'s, from `_ppoly.pyx`'s `find_interval`, `evaluate_poly1` and
    `integrate`. Where it differs from the sketch:
    - **The splines are SciPy's bit for bit, not within ulps.** SciPy's
      `solve_banded` calls LAPACK's `dgtsv`, not `gbsv`, for a
      tridiagonal system, and std/interp is `dgtsv`'s elimination with
      its row interchanges. Only three points with not-a-knot ends,
      the one parabola, which SciPy solves by `dgesv` and OpenBLAS's
      own LU, are within `7.5e-15` instead.
    - **The integral sums in SciPy's order**, from the start's
      antiderivative negated, through the whole pieces, to the end's:
      the difference of the ends first was 8 ulps from SciPy's over an
      extrapolated range.
    - **The roots are found by bisection** between each piece's
      turning points, to the last bit, where SciPy takes a companion
      matrix's eigenvalues: they agree within `1e-9`. A root at a
      breakpoint is given once, where SciPy finds it from both pieces
      a few ulps apart, and a piece that is 0 throughout gives none,
      where SciPy gives NaN.
    - **The units forms are one function a boundary condition**,
      `cubic_in`, `natural_in` and `clamped_in` with the end slopes in
      `Y / X`, rather than a `BcIn[Y / X]`.
    - **`NotFinite(i)`** joins the sketch's three errors, for a NaN or
      an infinity among the points.

    Tested by `scipy_test.dx`, which reads `testdata/scipy/interp.txt`,
    written by `testdata/scipy/interp.py` with SciPy 1.16.3 and NumPy
    2.3.5: eight datasets (`sin` on an irregular grid, Runge's
    function, steps with flat runs, two that reach each of PCHIP's
    edge cases, and 2, 3 and 4 points), each by linear, PCHIP, and the
    spline with not-a-knot, natural, clamped and given-slope ends, 48
    interpolants: the values and both derivatives at 29 points across
    and a unit beyond the data and at every breakpoint, the integrals
    over five ranges, one reversed and one beyond the ends, all bit for
    bit, and the roots. The interpolants call no libm function, so the
    bits hold on every platform. Changing PCHIP's end slope of three
    secants, its sign test at the ends or its weights, `dgtsv`'s pivot
    test, the not-a-knot or natural end equations, the Hermite
    coefficients, the integral's order or the roots' merging makes the
    test fail; changing the zero-secant test, the last power of the
    evaluation or the last breakpoint's interval does not, as each is
    equivalent in IEEE arithmetic. `interp_test.dx` holds the rest: each
    error's message, a cubic reproduced with its derivatives, the
    natural and clamped ends, PCHIP monotone on steps where the spline
    turns back, linear extension and `at_all`, integrals adding and
    reversing, roots at 0, and heights in metres over seconds giving a
    velocity in m/s, an acceleration in m/s², an area in m·s and a
    root in seconds. internal/checker's `interpunits.dx` holds the
    compile errors: a slope and an integral taken for metres. All of it
    under both backends and `-effects`.

15. **The site:** the physics sections of htdocs/for-you.html and
    htdocs/personas.html name quadrature, roots, minimization and
    splines.

    *Done.* personas.html's game, physics and HPC section has
    "Integrals, roots and splines", with SciPy's counts and the
    figures of steps 12 to 14, and an integral of watts over seconds
    refused as watts (htdocs/snippets/numerics.dx and
    numerics_refused.dx); for-you.html's physicist links it.

## Open questions

- **States of mixed units.** A state struct, `struct Orbit { r:
  Vec2[si.m], v: Vec2[si.m / si.s] }`, and its derivative struct,
  checked by `fields[T]` (docs/reflection.md) to have each field's
  unit over `T`, and packed to a slice by code the compiler unrolls.
  That would give every component its unit, at the cost of a second
  struct for the derivative. Is it worth a step of its own after 2?
- **Events.** SciPy stops or records where a function of the state
  crosses zero, by root finding on the dense output: a ball hitting
  the ground. The stepper lets a program do this itself; is it
  common enough for `Options`?
- **Large and sparse systems.** Designed in "Large and sparse
  systems", as steps 5 to 10; the questions they leave follow.
- **SuiteSparse or SuperLU under `-with`.** UMFPACK or SuperLU in a
  build that asks, as BLAS is for std/linalg: faster, supernodal and
  threaded, and with the bits of a library. Since step 9 the
  ordering is quick and the left-looking factorization is what is
  left: two and a half times `splu` on a 200 by 200 grid.
- **AMD's quotient graph.** Settled by step 9: AMD orders a 200 by
  200 grid in under 20 ms, with fill on par with SuperLU's MMD.
- **AMD or COLAMD on matrices far from symmetric.** On step 7's
  circuit-like matrix the symmetric ordering fills less than COLAMD
  and than SuperLU's MMD; a matrix much further from symmetric may
  still call for COLAMD as an option of `lu`.
- **Least squares.** `curve_fit`, MINPACK's Levenberg–Marquardt
  (`lmder`), is what a physicist fitting a model to data calls first,
  and shares `hybrd`'s QR and trust region. Step 13 makes it a small
  addition; is it a step of its own after 13, with `curve_fit`'s
  covariance of the parameters?
- **Integrands with known breaks or weights.** QUADPACK's QAGP takes
  the points where the integrand is not smooth, and QAWO and QAWF the
  oscillatory weights `cos ωx` and `sin ωx`, for a Fourier integral.
  SciPy offers both through `quad`'s `points` and `weight`. Which
  are worth porting after step 12?
- **Integrals in several dimensions.** `dblquad` and `nquad` nest
  `quad`; cubature (Genz and Malik's) is better past two. Nested
  `quad` needs nothing new: is that enough?
- **Linear interpolation outside the data.** Step 14 extends the end
  piece, as SciPy's `PPoly`; `numpy.interp` holds the end values, and
  a table of measurements usually wants that. An option, or a second
  function?
- **Interpolation on a grid in two or more dimensions**, SciPy's
  `RegularGridInterpolator`, for a table of a function of two
  variables. Linear on a grid is small; splines in several
  dimensions are not.
- **Inference of units through a closure's body.** The plain forms of
  "With units" exist because `quad_in(fn(x: float) => x * x, ...)`
  cannot find `Y`. If the checker inferred a unit parameter from a
  closure's result, one `_in` form would serve both, in std/ode too.
- **Complex sparse matrices**, for frequency-domain circuits and
  Helmholtz problems: `T: floating` becomes a bound that `Complex[float]`
  meets, which the dense std/linalg does not have either.
- **A Newton–Krylov BDF**, CVODE's: GMRES on the Newton system with
  the Jacobian only as products by differences. For systems too large
  even for a sparse LU, a 3-D PDE's.
- **Cholesky.** A sparse symmetric positive definite matrix, the
  commonest kind, is factored in half the work and memory by a
  Cholesky with AMD (CHOLMOD's). `cg` covers it for now.
- **Threads in OpenBLAS.** OpenBLAS starts its own threads, which
  compete with deox's workers in a task scope that calls `matmul` from
  several tasks. Should a build with BLAS set it to one thread per
  call under a task scope, or leave `OPENBLAS_NUM_THREADS` to the
  user?
- **Linking Accelerate.** `link` gives `-l` flags; macOS's Accelerate
  is a framework. Whether `link` takes a framework, or the darwin
  file says it another way, is for step 3 to settle, as std/gpu's
  step 8 settled Vulkan on macOS.
- **The name of `-with`.** `-with blas` and `with("blas")` read well,
  but `with` is a keyword in deox's statements. `-feature` and
  `feature("blas")` are the alternative, which Cargo's users know.
- **Tensors with units.** `Tensor[T: numeric]` does not take
  `float[si.m]`, since a number with a unit is not `numeric`
  (docs/units.md). A `Tensor[float[U]]` whose `matmul` gives `U**2`
  needs a tensor generic in a unit, which std/tensor is not.
