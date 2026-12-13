# SIMD vectors

A chapter of the reference (docs/reference.md): what `Simd[T, N]` is
for, its rules, and the errors it raises. Why it is built this way,
and how, is in its design sketch, docs/simd.md.

## What it is for

A vector holds several numbers, its lanes, and an operation on it works
on every lane at once, in one instruction where the processor has one.
Use it in an inner loop that does the same arithmetic on many numbers:
signal processing, image kernels, physics, the wide paths of a cipher.
The same program compiles on every target, and one wider than the
target's registers is split into several.

## The rules

- **`Simd[T, N]`** is `N` lanes of `T`, a fixed-width number (`i8` to
  `i64`, `u8` to `u64`, `f32`, `f64`; not `int`). `N` is a power of two,
  and the vector is at most 512 bits.
- **It is a value**: copied, compared with `==` (true when every lane
  is equal), hashed with integer lanes and formatted. An array literal
  adapts to it, `let v: Simd[f32, 4] = [1.0, 2.0, 3.0, 4.0]`, and
  `arr as Simd[f32, 4]` and `v as [4]f32` convert. `v[i]` is a lane.
- **Arithmetic is lane by lane**, with both operands of one type:
  `Simd[f32, 4].splat(k)` makes a vector of one number. Integer lanes
  trap on overflow as integers do, and have named wrapping and
  saturating forms, `Simd[u32, 4].wrapping_add(a, b)`. Integer lanes
  have no `/`.
- **Comparisons are methods that give a mask**: `a.lt(b)`, `a.eq(b)`
  and the rest give a `Mask[T, N]`, with `any()`, `all()`, `count()`
  and `m.choose(a, b)`, which takes each lane from `a` where the mask
  is set. `<` on vectors is refused: a vector has no order.
- **Loads and stores** are from and to slices, with one bounds check
  for all the lanes: `Simd[f32, 8].load(xs, i)`, `v.store(&ys, i)`. A
  loop whose condition proves `i + N <= xs.len()` needs none.
- **Reductions**: `reduce_sum()`, `reduce_min()`, `reduce_max()`, in an
  order that is fixed, so a float sum is the same on every target.
  `a.fma(b, c)` is the one fused multiply-add; nothing else is fused.
- **Shuffles** take their lanes as a literal: `v.shuffle([3, 2, 1, 0])`.

## An example

Lane-by-lane arithmetic, a clamp through a mask, and a dot product
eight lanes at a time with a scalar tail:

```dx file=code/simd_dot.dx
/// The dot product of xs and ys over their common length: eight lanes
/// at a time, then the rest one by one.
fn dot(xs: []f32, ys: []f32) -> f32 {
    let mut acc = Simd[f32, 8].splat(0.0)
    let mut i = 0
    while i + 8 <= xs.len() && i + 8 <= ys.len() {
        acc = Simd[f32, 8].load(xs, i).fma(Simd[f32, 8].load(ys, i), acc)
        i += 8
    }
    let mut total = acc.reduce_sum()
    while i < xs.len() && i < ys.len() {
        total += xs[i] * ys[i]
        i += 1
    }
    return total
}

fn main() {
    let a: Simd[f32, 4] = [1.0, 2.0, 3.0, 4.0]
    let b = Simd[f32, 4].splat(0.5)
    let c = a * b + a
    println(f"{c}, lane 2 is {c[2]}")
    let lo = Simd[f32, 4].splat(2.0)
    println(f"clamped: {c.lt(lo).choose(lo, c)}")
    let mut xs = [f32][]
    let mut ys = [f32][]
    for k in 0..20 {
        xs.push(k as f32)
        ys.push(2.0)
    }
    println(f"dot: {dot(xs[..], ys[..])}")
}
```

```text output=code/simd_dot.dx
[1.5, 3, 4.5, 6], lane 2 is 4.5
clamped: [2, 3, 4.5, 6]
dot: 380
```

## Errors

A vector multiplied by a plain number:

```dx fails=code/simd_scalar.dx
fn main() {
    let v: Simd[f32, 4] = [1.0, 2.0, 3.0, 4.0]
    println(f"{v * 2.0}")
}
```

```text error
code/simd_scalar.dx:3:18: cannot apply * to Simd[f32, 4] and untyped float; both operands of * have one type: write v * Simd[f32, 4].splat(k); see docs/chapters/simd.md
1 error(s)
```

Two vectors compared with `<`:

```dx fails=code/simd_order.dx
fn main() {
    let a: Simd[f32, 4] = [1.0, 2.0, 3.0, 4.0]
    let b = Simd[f32, 4].splat(2.5)
    if a < b {
        println("less")
    }
}
```

```text error
code/simd_order.dx:4:10: Simd[f32, 4] has no order, and < gives a bool; compare the lanes with a.lt(b), a Mask, and use .any(), .all() or .choose(); see docs/chapters/simd.md
1 error(s)
```

A number of lanes that is not a power of two:

```dx fails=code/simd_width.dx
fn main() {
    let v: Simd[f32, 3] = [1.0, 2.0, 3.0]
    println(f"{v}")
}
```

```text error
code/simd_width.dx:2:12: Simd[f32, 3]: a Simd has a power of two lanes; write Simd[f32, 4] and leave a lane unused; see docs/chapters/simd.md
1 error(s)
```
