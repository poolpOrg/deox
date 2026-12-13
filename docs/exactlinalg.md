# Exact linear algebra: a design sketch

Status: built. Steps 1 to 4 of "How it would be built" are done:
this page, std/linalg/exact over fields and over the integers, and
the site's lines on them. It is written to find
out where exact linear algebra lives beside std/linalg's floating-point
routines, what a matrix over a ring looks like when `Tensor` is for
numbers only, and which algorithms keep exact arithmetic fast enough:
fraction-free elimination, and modular methods over the integers.

Issue: [#556](https://github.com/poolpOrg/deox/issues/556).

It takes the rings of docs/rational-complex.md (`bigint.Int`,
`rational.Rational`) and of docs/polynomials.md
([#554](https://github.com/poolpOrg/deox/issues/554): `ntheory.Mod[M]`,
`poly.Poly[T]`), and shared the latter's first open question, whether
the `field` bound promises an exact `/`, which is now settled: it does,
and `bigint.Int` has no `/` (SPEC §11.1).

## Why

std/linalg solves, factors and finds eigenvalues over `float`, which is
what a physicist or a data scientist wants. A mathematician wants the
other thing: the determinant of an integer matrix as an integer, the
nullspace of a matrix over the rationals as rational vectors, the rank
of a matrix over GF(2), and a lattice's reduced basis. A float
elimination gives a rank that depends on a tolerance, and a determinant
of 10^30 to sixteen digits.

Today a deox program does this by hand. std/math/rational's
gauss_test.dx is one Gaussian elimination written once over `field`,
which solves the same systems over `Rational`, `float` and `Complex[float]`.
So the generic code works, but it is a test, over lists of lists, with
no rank, no nullspace, no determinant, and nothing for the integers.

## How others do it

- **SymPy.** `Matrix` holds expressions; `DomainMatrix` holds elements
  of a domain (`ZZ`, `QQ`, `GF(p)`, polynomial rings) in a dense or a
  sparse form, and is what `Matrix` calls underneath for speed. It has
  `det` (Bareiss over the integers, or Berkowitz), `rref`, `nullspace`,
  `inv`, `charpoly`, `hermite_normal_form`, `smith_normal_form` and
  `lll`. The reference the tests compare with.
- **PARI/GP.** Matrices are column vectors of entries of any type:
  `matdet`, `matrank`, `matker`, `matsolve`, `mathnf` and `matsnf`
  (column conventions), `qflll`. Multimodular methods over the integers.
- **FLINT.** `fmpz_mat`, `fmpq_mat`, `nmod_mat`, `fq_mat`, one type per
  ring: `fmpz_mat_det` is multimodular with early termination,
  `fmpz_mat_hnf` and `fmpz_mat_snf` modular, and `fmpz_lll` a
  floating-point LLL with exact checks.
- **Sage, Magma.** Matrix spaces over a parent ring, dispatching to
  FLINT, NTL or LinBox by ring.
- **Julia.** `Matrix{Rational{BigInt}}` works through the generic `\`
  and `det`, by LU with fractions; Nemo has FLINT's types.
- **Rust and Go.** Nothing in std; `nalgebra` and `ndarray` are generic
  over a scalar trait that `BigRational` can implement, for the float
  algorithms only.

What carries over: one generic type with algorithms chosen by what the
ring allows, as SymPy's `DomainMatrix` does; Bareiss and Berkowitz as
the fraction-free determinants; multimodular methods for large integer
matrices; SymPy's conventions for the normal forms, so the results
compare as they are. What does not: one type per ring (FLINT), which
generics make unnecessary, and floating-point LLL, whose exact checks
are the hard part.

## The design

### Where it lives

`std/linalg/exact`, a package of its own beside std/linalg, with its
own matrix type. std/linalg keeps `Tensor` and floats.

`Tensor[T]` is bounded by `numeric`, and it should stay so: its
kernels, its SIMD paths, its GPU and BLAS backends and its broadcasting
assume numbers in contiguous memory of a known size. A `Rational` or a
`Poly` is neither trivial nor of a fixed size. Widening `Tensor` to
`ring` would cost those paths a `match type` in every kernel and buy
nothing an exact matrix needs: an exact algorithm does no
broadcasting, and no BLAS call.

### `exact.Matrix[T]`

```
pub struct Matrix[T: ring + equatable + copyable] {
    rows: int
    cols: int
    es: List[T]       // row-major, rows * cols entries
}
```

The same bound as `Poly[T]`, so the entries can be integers, rationals,
residues, complex numbers, polynomials, or any ring of the program's
own. Dense and row-major. The fields are private, so the shape always
matches the length.

- Construction: `exact.from[T](rows, cols, es: []T)`,
  `from_rows(rows: [][]T)`, `zeros[T](rows, cols)`,
  `identity[T](n)`, `diagonal(ds: []T)`; `from_tensor[T: numeric](t)`
  and `to_tensor()` for a numeric `T`.
- Reading: `rows()`, `cols()`, `at(i, j) -> T`, `row(i)`, `col(j)`,
  `transpose()`, `submatrix(rs, cs)`; `map[U](f)` changes the ring, so a
  matrix over the integers is reduced modulo p or lifted to the
  rationals.
- Arithmetic: `+`, `-`, `*` (the matrix product), unary `-`,
  `scale(c: T)` for an entry beside a matrix, and `pow(n: u64)` for `**`
  on a square matrix. A shape mismatch panics with both shapes in the
  message, as `Tensor`'s does; `checked_mul` returns an `Option`.
- `==` and `hash` are the derived ones. `format()` writes the rows as
  `[[1, 2], [3, 4]]`, each entry by its own `format`; LaTeX is #469's.

`Matrix[T]` is no `ring` to the bound. `Matrix[T].zero()` has no shape
to give, and a square size in the type, `Matrix[T, N: int]`, would
make every rank, nullspace and submatrix change type with its size. A
block matrix is written out as a matrix.

### The algorithms, by what the ring allows

Each function is bounded by what it needs, and the bound says which
rings it runs over:

| Function | Bound | Algorithm | Rings it serves |
|---|---|---|---|
| `det_ring` | `ring` | Berkowitz, no division, O(n^4) | any: `Poly[T]`, `Mod[M]` with M composite |
| `charpoly` | `ring` | Berkowitz | any; the result is a `Poly[T]` |
| `det` | `field` | Bareiss, fraction-free, O(n^3) | rationals, GF(p) |
| `rref`, `rank`, `nullspace`, `inverse`, `solve` | `field` | Gauss–Jordan | rationals, GF(p) |
| `det_int`, `hnf`, `snf`, `lll` | over `bigint.Int` | below | the integers |

- **Bareiss** divides at each step by the previous pivot, and the
  division is always exact. With row swaps for a zero pivot, it is the
  determinant over GF(p) and over the rationals, on numerators and a
  common denominator, which keeps every entry an integer. Over
  `bigint.Int`, which has no `/`, the same algorithm is `det_int`, its
  exact divisions written `div_trunc`.
- **Gauss–Jordan** needs a true field. Over the rationals it reduces
  to a fraction-free form first and divides once per row at the end,
  as SymPy's `rref` over `QQ` does, so the entries grow no more than
  Bareiss's.
- `rref(a) -> (Matrix[T], List[size])` gives the reduced row echelon
  form and the pivot columns. `rank` is the number of pivots.
  `nullspace(a) -> List[Matrix[T]]` gives one column vector per free
  column, with a 1 in its own place, as SymPy's `nullspace` does.
  `inverse(a) -> Option[Matrix[T]]` is `None` for a singular matrix.
  `solve(a, b) -> Option[Matrix[T]]` gives a solution with the free
  variables zero, `None` when the system has none, and the nullspace
  gives the rest.

A `field` bound promises an exact `/`, so these functions check
nothing of their own. `bigint.Int` is no field and cannot be passed to
them, and its checker error names the integer paths. Over a composite
`M`, `Mod[M]`'s `/` panics at the first pivot with no inverse.

### Over the integers

- **Multimodular determinant.** For a large `Matrix[bigint.Int]`,
  Hadamard's bound says how many primes are needed. The determinant
  modulo primes near 2^62, by elimination over GF(p), is put together
  by the Chinese remainder theorem (#554's `crt`), with early
  termination when the result stays the same over a few primes in a
  row, as FLINT's is. `Mod[M]` carries its modulus in the type, so
  these primes, chosen while the program runs, use private word-size
  routines that take the modulus as an argument; the public type stays
  as #554 designs it. `det_int` switches to this from Bareiss past a
  size that step 3 measures.
- **Hermite normal form.** `hnf(a) -> Matrix[bigint.Int]`, in SymPy's
  convention (`hermite_normal_form`: columns, as Cohen's algorithm
  2.4.5), so the result compares with SymPy's as it is. For a square
  matrix of full rank, the modular form (Domich–Kannan–Trotter, Cohen
  2.4.8) works modulo the determinant, which keeps the entries from
  exploding. `hnf_with_transform` also gives the unimodular matrix.
- **Smith normal form.** `snf(a) -> List[bigint.Int]` gives the
  invariant factors d1 | d2 | …, and `snf_with_transforms` the
  unimodular U and V with `U * a * V` diagonal. Step 3 checks both
  against the product and against SymPy's `smith_normal_form`.
- **LLL**, if it stays small: `lll(basis, delta: Rational) ->
  Matrix[bigint.Int]`, the integral LLL of de Weger (Cohen 2.6.7),
  exact throughout, with delta 3/4 by default. A reduced basis is not
  unique, so the test checks the reduction conditions and that the
  lattice is unchanged (equal HNFs), and compares with SymPy's `lll`
  where it runs the same algorithm. LLL is what #554's van Hoeij
  factoring would need. If it grows beyond a few hundred lines, it is
  a step of its own.

## Errors

```
exact: shapes 2x3 and 2x3 do not multiply; the columns of the left must be the rows of the right
exact: det of a 2x3 matrix; a determinant needs a square matrix
```

A singular matrix is an answer, not an error: `inverse` and `solve`
return `None`, and `det` returns zero.

## Alternatives not taken

- **Exact entries in `Tensor`.** See "Where it lives".
- **Generic functions over `List[List[T]]`,** as the rational Gauss
  test does. No shape invariant, a row per allocation, and no place
  for methods.
- **A sparse matrix.** Sparse exact elimination (Wiedemann, structured
  Gauss) matters for matrices of thousands of rows from sieves and
  graphs. That is a different library; dense comes first.
- **Floating-point LLL** (Schnorr–Euchner, as FLINT's), faster on large
  lattices. The exact form is short and needs no proof of its
  precision.
- **Binding FLINT,** for the reasons docs/polynomials.md gives.

## How it would be built

Every test runs under both backends. Reference data comes from SymPy,
pinned by a checked-in script that prints its version, run in a
scratchpad venv.

1. **The sketch:** this document.

   *Done.* This page.

2. **Over fields.** std/linalg/exact with `Matrix[T]`, its
   construction and arithmetic, `det`, `det_ring`, `rref`, `rank`,
   `nullspace`, `inverse` and `solve`, and `charpoly` once
   std/math/poly is in (#554 step 3). Test: `scripts/exact_vectors.py`
   draws matrices over `QQ` and over GF(p) for small and large p, of
   full rank and rank-deficient, and writes SymPy's `det`, `rank`,
   `rref`, `nullspace`, `inv` and `charpoly`. The test compares each by
   block as bigint's vectors do. Over GF(p) it needs #554 step 2's
   `Mod[M]`. Identities beside the vectors: `a * inverse(a)` is the
   identity, `a * v` is zero for each nullspace vector, and `det` equals
   `det_ring`.

   *Done.* std/linalg/exact holds `Matrix[T]` with the construction,
   reading and arithmetic above, `set`, `entries`, `is_zero` and
   `shape_text`, and `det`, `det_ring`, `charpoly`, `rref`, `rank`,
   `nullspace`, `inverse` and `solve`. It differs from this page in
   five places:
   - **The bound adds `formattable`,** as `Poly[T]`'s does: `format`
     is a method, and `charpoly` returns a `Poly[T]`, which needs it.
   - **There is no `hash`,** as `Poly` has none, until a method can be
     declared only where `T` is `hashable`. `==` is the derived one.
   - **`to_tensor` is a function,** `exact.to_tensor(m)`, not a method
     bounded by `numeric`. Conditional methods (#602) are not yet on
     this branch's base.
   - **`from_rows` takes a `List[List[T]]`.**
   - **`rref` is Gauss–Jordan on the entries as they are,** with no
     fraction-free pass over the rationals. The form is unique, so the
     result is SymPy's either way. A fraction-free pass is a measure for
     step 3, beside `det_int`'s.

   `scripts/exact_vectors.py` compares the results with SymPy 1.14.0's
   `DomainMatrix`. It draws 400 matrices over the rationals, 300 over
   each of GF(2) and GF(7), and 200 over each of GF(10^9+7) and
   GF(2^61-1), up to 6x6, square or not, a third of them with a row
   that is a combination of two others. For each it compares `det`,
   `charpoly`, `rank`, `rref` with its pivots, `nullspace` and
   `inverse`. Beside each case the test checks the identities: `det`
   equals `det_ring`, `a` times its inverse is the identity on both
   sides, `a` times each nullspace vector is zero, rank and nullity add
   up to the columns, and a matrix with no inverse has a zero `det`.

   SymPy 1.14's `DomainMatrix.nullspace` over GF(p) leaves some vectors
   scaled by -1. The script passes `divide_last=True`, which gives the
   convention of `Matrix.nullspace` and of this package. The unit tests
   add:
   - the Hilbert matrix of order 6, whose determinant is
     1/186313420339200000 and whose inverse has integer entries;
   - `det_ring` over `Mod[6]`, where 6 is composite;
   - `det_ring` of x I - A over `Poly[Rational]`, which equals
     `charpoly(A)`.

3. **Over the integers.** `det_int`, Bareiss and the multimodular
   determinant over `bigint.Int`, with the size where one gives way to the other
   measured; `hnf` and `snf` with their transforms; and `lll` if it
   stays small. Test: SymPy's `det`, `hermite_normal_form` and
   `smith_normal_form` over drawn integer matrices, among them
   singular, unimodular and Hilbert-like ones with large entries. The
   transforms are checked by their products and determinants of ±1, and
   `lll` by its conditions and the unchanged lattice.

   *Done.* std/linalg/exact/integer.dx holds `det_int`, `det_bareiss`
   and `det_multimodular`, `hnf`, `hnf_with_transform` and
   `hnf_modulo`, `snf` and `snf_with_transforms`, and `lll` and
   `lll_with_transform`. It differs from this page in five places:
   - **The switch to the multimodular determinant depends on the
     entries' size as well as the rows.** Measured on random matrices
     of 4 to 256 bits, the two cross at about 10 rows for entries of up
     to 8 bits, 16 for 16 bits, 32 for 32 bits and 40 above. Bareiss's
     entries grow with the rows, and the primes' work grows with the
     entries. `det_int` follows that table, and `det_bareiss` and
     `det_multimodular` are public for a caller who knows better.
   - **No early termination.** The primes, the largest below 2^62,
     are as many as Hadamard's bound asks, so the result is proved,
     not likely. Most of the multimodular time is the eliminations'
     `u128` remainders, which Montgomery's form would cut.
   - **`hnf` reduces a square matrix of full rank modulo its
     determinant,** `hnf_modulo` (Cohen's 2.4.8, SymPy's path with `D`),
     and uses Cohen's 2.4.5 otherwise. Both give SymPy's
     `hermite_normal_form`. `hnf_with_transform(a)` gives h and a
     unimodular u with a * u equal to h preceded by zero columns, whose
     columns of u span the kernel.
   - **`lll` is SymPy's algorithm,** over the rationals (Cohen's
     2.6.3), not de Weger's integral one, so its basis is SymPy's to
     the entry. delta has no default, since a default parameter cannot
     be a `Rational`. Rows that are linearly dependent give `None`.
   - **SymPy 1.14's `lll` is wrong past 2^53.** It rounds with
     `math.floor`, which takes its `PythonMPQ` through a float, and on
     entries near 2^63 its basis is not reduced and it fails its own
     assertion. It also misses a dependent last row. The script runs
     its algorithm with the floor made exact, and decides dependence by
     the rank.

   `snf_with_transforms` follows SymPy's `smith_normal_decomp`:
   invariant factors d1 | d2 | ..., zeros past the rank, and s * a * t
   their diagonal.

   The tests:
   - scripts/exact_vectors.py draws 400 integer matrices up to 5x5,
     with entries of 1 to 64 bits and a third of them rank-deficient.
     For each, `det`, `hermite_normal_form`, `invariant_factors` and
     `lll` (rows no more than columns) must match SymPy's. It also
     draws 40 square matrices of 12 to 16 rows for `det`, which reach
     both of `det_int`'s paths.
   - Beside each drawn case, agrees_test.dx checks what holds whatever
     SymPy says:
     - the four determinants agree;
     - a * u is [0 | h], with u unimodular, and `hnf_modulo` by the
       product of the pivots gives h too;
     - s * a * t is the diagonal of the factors, each dividing the next,
       with s and t unimodular;
     - an LLL basis is t * a for a unimodular t, with the same Hermite
       form as the input's rows.
   - integer_test.dx has:
     - SymPy's docstring examples;
     - a unimodular product of elementary matrices;
     - the Hilbert matrix of order 8 scaled by lcm(1..15), against
       SymPy's determinant, factors and Hermite form;
     - a 40x40 determinant of 32-bit entries, about twenty primes,
       against Bareiss, and the same matrix made singular;
     - empty and zero matrices, and dependent rows for `lll`.

   All of it runs under both backends and with -O.
4. **The site.** The maths sections of htdocs/for-you.html and
   htdocs/personas.html.

   *Done.* personas.html's "Exact linear algebra" claim has steps 2
   and 3: the field routines against SymPy on 1,400 matrices, and
   `det_int`, `hnf`, `snf` and `lll` on 440 integer matrices, with
   SymPy's LLL past 2^53. Lattice reduction and normal forms are off
   its "Not yet a fit" and the mathematician's "Not yet" on
   for-you.html.

## Open questions

- **`field` and an exact `/`.** *Settled*, as docs/polynomials.md's
  first open question says: a `div` promises an exact division, and
  `bigint.Int` has none. So Gauss–Jordan, which would be wrong over the
  integers, cannot be called on them, and their determinant is
  `det_int`.
- **Exact matrices over `Complex[Rational]`.** Out while `Complex` is
  bounded by `numeric` (docs/rational-complex.md's last open question).
- **Interop with `Tensor`.** `from_tensor` and `to_tensor` copy. A
  float matrix solved exactly, by converting each `float` to its exact
  `Rational`, is one line with `map`. Whether std/linalg should offer
  it as `solve_exact` is left to users' asking.
- **Eigenvalues.** Exact eigenvalues are the roots of `charpoly`, so
  #554's `real_roots` gives the real ones isolated exactly. Wrapping
  that as `eigenvalues` is small once both are in.

## Complex adjoints

`exact.adjoint(m)` takes the conjugate transpose of a
`Matrix[complex.Complex[T]]`: entry `(i, j)` becomes the conjugate at
`(j, i)`. It preserves empty dimensions and returns a new matrix.
`transpose()` only exchanges indices and does not conjugate.

For complex matrices, `adjoint(a * b)` equals
`adjoint(b) * adjoint(a)` up to floating-point rounding. A unitary
matrix's adjoint is its inverse. This supplies a foundation for quantum
gates without a separate complex or matrix representation
([#1526](https://github.com/poolpOrg/deox/issues/1526)). It does not
assert that an arbitrary matrix is unitary or model qubit ownership.
Like `Complex.conj`, conjugation uses the part type's negation, including
its overflow checks for integer types.
