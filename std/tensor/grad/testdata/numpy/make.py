#!/usr/bin/env python3
"""Write numpy.txt: NumPy's broadcasting of the cases that
std/tensor/broadcast_test.dx and std/tensor/grad/broadcast_test.dx
compare with (docs/tensors.md, "Broadcasting"). It lives under grad so
that both packages can embed it: a package embeds only files below its
own directory.

Run with NumPy 2.3.5, the version numpy.txt was written with:

    uv venv /tmp/np-ref && uv pip install -p /tmp/np-ref numpy==2.3.5
    /tmp/np-ref/bin/python make.py > numpy.txt

Each case is two shapes. When they broadcast, it gives two operands of
small integers (the second without zeros), the gradient of a result
from upstream, also small integers, and what NumPy computes from them:
a + b, a - b, a * b and a / b; the gradient of each operand of each
operation, the upstream gradient times the operation's partial
derivative summed over the axes the operand was broadcast along, as
PyTorch's and JAX's unbroadcasting does; and the first operand's sum,
mean and max along each axis with keepdims. Every value but the
quotients and their gradients is an integer or a mean of integers, so
the order NumPy sums in does not change a bit of it. When the shapes do
not broadcast, the case says so.

Floats are printed by repr, which reads back to the same f64.
"""

import numpy as np

CASES = [
    ((2, 3), (3,)),
    ((2, 3), (2, 1)),
    ((3,), (3, 1)),
    ((4, 1, 5), (3, 1)),
    ((), (2, 3)),
    ((2, 3), ()),
    ((0, 3), (1, 3)),
    ((1,), (4,)),
    ((2, 1, 3), (1, 4, 1)),
    ((5,), (5,)),
    ((3, 1, 2, 1), (4, 1, 1)),
    ((1, 1), (2, 3)),
    ((2, 3), (2,)),
    ((4, 2, 5), (3, 5)),
    ((3,), (4,)),
]


def unbroadcast(g, shape):
    """g summed back to shape, which broadcast to g's shape."""
    lead = g.ndim - len(shape)
    g = g.sum(axis=tuple(range(lead))) if lead else g
    axes = tuple(i for i, n in enumerate(shape) if n == 1 and g.shape[i] != 1)
    return g.sum(axis=axes, keepdims=True) if axes else g


def show(name, x):
    x = np.asarray(x, dtype=np.float64)
    shape = ",".join(str(n) for n in x.shape)
    print(name, "[" + shape + "]", " ".join(repr(float(v)) for v in x.ravel()))


def main():
    rng = np.random.default_rng(459)
    print(f"# numpy {np.__version__}")
    for sa, sb in CASES:
        print("case", "[" + ",".join(map(str, sa)) + "]", "[" + ",".join(map(str, sb)) + "]")
        try:
            out = np.broadcast_shapes(sa, sb)
        except ValueError:
            print("refused")
            continue
        a = rng.integers(-5, 6, size=sa).astype(np.float64)
        b = rng.integers(1, 6, size=sb).astype(np.float64) * rng.choice([-1.0, 1.0], size=sb)
        d = rng.integers(-3, 4, size=out).astype(np.float64)
        show("a", a)
        show("b", b)
        show("d", d)
        show("add", a + b)
        show("sub", a - b)
        show("mul", a * b)
        show("div", a / b)
        show("add_da", unbroadcast(d, sa))
        show("add_db", unbroadcast(d, sb))
        show("sub_da", unbroadcast(d, sa))
        show("sub_db", unbroadcast(-d, sb))
        show("mul_da", unbroadcast(d * b, sa))
        show("mul_db", unbroadcast(d * a, sb))
        show("div_da", unbroadcast(d / b, sa))
        show("div_db", unbroadcast(-(d * a / (b * b)), sb))
        for axis in range(a.ndim):
            show(f"sum_keep{axis}", a.sum(axis=axis, keepdims=True))
            if a.shape[axis] > 0:
                show(f"mean_keep{axis}", a.mean(axis=axis, keepdims=True))
                show(f"max_keep{axis}", a.max(axis=axis, keepdims=True))
        print("end")


if __name__ == "__main__":
    main()
