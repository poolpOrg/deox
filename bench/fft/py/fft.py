"""NumPy's and SciPy's transforms of bench/fft's cases: numpy.fft
(pocketfft, in C++ since NumPy 2.0) and scipy.fft (pocketfft's C++ with
its vector code, on one worker and on all of them). In check mode, a
few bins of each, as bench/fft/deox/fft.dx prints them; in bench mode,
the best time of one transform over a budget of milliseconds.

    python fft.py check|bench [MS] numpy|scipy|scipy-all|info
"""

import os
import sys
import time

import numpy as np
import scipy
import scipy.fft

CASES = ([("complex", [n]) for n in [1024, 4096, 65536, 1048576, 1000, 6000, 1009, 65537]]
         + [("real", [n]) for n in [4096, 1048576]]
         + [("complex2", [512, 512]), ("real2", [1024, 1024]), ("complex3", [64, 64, 64])]
         + [("dct2", [4096]), ("dct2", [1048576]), ("dct4", [4096]), ("dct4", [4095]),
            ("dst2", [4096]), ("dct2n", [512, 512])])

# The cosine and sine transforms, which NumPy has not (docs/fft.md, step 8).
TRIG = {"dct2", "dct4", "dst2", "dct2n"}


def inputs(name, shape):
    j = np.arange(int(np.prod(shape)), dtype=np.int64)
    re = ((j * 7919) % 1009) / 1009.0 - 0.5
    im = ((j * 104729) % 997) / 997.0 - 0.5
    if name.startswith("real") or name in TRIG:
        return re.reshape(shape)
    return (re + 1j * im).reshape(shape)


def transform(lib, name, x):
    if lib == "numpy":
        f = {"complex": np.fft.fft, "real": np.fft.rfft, "complex2": np.fft.fftn,
             "real2": np.fft.rfftn, "complex3": np.fft.fftn}[name]
        return f(x)
    workers = os.cpu_count() if lib == "scipy-all" else 1
    if name in TRIG:
        f, t = {"dct2": (scipy.fft.dct, 2), "dct4": (scipy.fft.dct, 4),
                "dst2": (scipy.fft.dst, 2), "dct2n": (scipy.fft.dctn, 2)}[name]
        return f(x, type=t, workers=workers)
    f = {"complex": scipy.fft.fft, "real": scipy.fft.rfft, "complex2": scipy.fft.fftn,
         "real2": scipy.fft.rfftn, "complex3": scipy.fft.fftn}[name]
    return f(x, workers=workers)


def main():
    mode = sys.argv[1]
    if mode == "info":
        print(f"numpy {np.__version__} scipy {scipy.__version__} python {sys.version.split()[0]}")
        return
    budget = float(sys.argv[2]) / 1000.0
    lib = sys.argv[3]
    for name, shape in CASES:
        if lib == "numpy" and name in TRIG:
            continue
        x = inputs(name, shape)
        key = f"{name} {'x'.join(str(d) for d in shape)}"
        if mode == "check":
            y = transform(lib, name, x).reshape(-1)
            print(key + "".join(f" {float(y[k].real)!r} {float(y[k].imag)!r}" for k in [1, y.size // 3, y.size - 1]))
            continue
        best, start, iters = float("inf"), time.perf_counter(), 0
        while iters == 0 or time.perf_counter() - start < budget:
            t0 = time.perf_counter()
            transform(lib, name, x)
            best = min(best, time.perf_counter() - t0)
            iters += 1
        print(f"{key} {best:.6g}")


if __name__ == "__main__":
    main()
