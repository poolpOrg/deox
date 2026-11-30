#!/usr/bin/env python3
"""Linear algebra and ODE solvers: std/linalg and std/ode against
NumPy, SciPy and plain C (docs/numerics.md, step 4).

Builds bench/numerics/deox/numerics.dx twice, as it is and with
-with blas, and bench/numerics/c/numerics.c over CBLAS and LAPACK;
checks that every build computes the same results within a tolerance,
and the C transliteration of std/ode the same bits; and only then
times each case, the best of --runs processes each timing its case
for --ms milliseconds. The tables go to stdout and
bench/out/numerics.md.

    python3 bench/numerics/run.py [--ms N] [--runs N] [--check] [--python PY]

--python is the interpreter with NumPy and SciPy (default: this one).
The C program links -lopenblas, as -with blas does: what that library
is on this machine, OpenBLAS or another BLAS under its name, is in the
report, from ldd.
"""
import argparse
import os
import platform
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
OUT = os.path.join(REPO, "bench", "out")

LINALG = ["gemm", "gemv", "solve", "eigh"]


def run(cmd):
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit(f"{' '.join(cmd)}\n{r.stdout}{r.stderr}")
    return r.stdout


def build(py):
    os.makedirs(OUT, exist_ok=True)
    deox = os.path.join(OUT, "deox")
    subprocess.run(["go", "build", "-o", deox, "./cmd/deox"], cwd=REPO, check=True)
    src = os.path.join(HERE, "deox", "numerics.dx")
    plain, blas = os.path.join(OUT, "numerics_deox"), os.path.join(OUT, "numerics_deox_blas")
    run([deox, "build", "-O", "-o", plain, src])
    run([deox, "build", "-O", "-with", "blas", "-o", blas, src])
    c = os.path.join(OUT, "numerics_c")
    run(["cc", "-std=gnu11", "-O2", "-o", c, os.path.join(HERE, "c", "numerics.c"), "-lopenblas", "-lm"])
    pyfile = os.path.join(HERE, "py", "numerics.py")
    # Each program's command for a mode, check or bench, and its
    # arguments: the C program takes its variant after the mode.
    return {
        "deox": lambda mode, *rest: [plain, mode, *rest],
        "deox -with blas": lambda mode, *rest: [blas, mode, *rest],
        "NumPy / SciPy": lambda mode, *rest: [py, "-I", pyfile, mode, *rest],
        "C": lambda mode, *rest: [c, mode, "plain", *rest],
        "C, CBLAS and LAPACK": lambda mode, *rest: [c, mode, "blas", *rest],
    }, {"deox -with blas": blas, "C": c}


def call(cmd, mode, *rest):
    """The program's lines, by case: (name, size) -> the fields after."""
    out = {}
    for line in run(cmd(mode, *rest)).splitlines():
        f = line.split()
        out[(f[0], int(f[1]))] = f[2:]
    return out


def agree(label, got, ref, linalg_tol, ode_tol):
    for key, want in ref.items():
        if key not in got:
            continue
        g = got[key]
        nums_g, nums_w = [float(x) for x in g[:-2]], [float(x) for x in want[:-2]]
        tol = linalg_tol if key[0] in LINALG else ode_tol
        for a, b in zip(nums_g, nums_w):
            if abs(a - b) > tol * max(1.0, abs(b)):
                sys.exit(f"{label}: {key[0]} {key[1]}: {a!r} against deox's {b!r}")


def libs(binary):
    if platform.system() != "Linux":
        return "?"
    r = subprocess.run(["ldd", binary], capture_output=True, text=True)
    names = sorted({l.split()[0] for l in r.stdout.splitlines() if "blas" in l or "lapack" in l})
    return ", ".join(names) or "none"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--ms", type=int, default=300)
    ap.add_argument("--runs", type=int, default=3)
    ap.add_argument("--check", action="store_true")
    ap.add_argument("--python", default=sys.executable)
    a = ap.parse_args()
    bins, files = build(a.python)
    ref = call(bins["deox"], "check")
    for label in bins:
        if label == "deox":
            continue
        got = call(bins[label], "check")
        # The C transliteration of std/ode takes the same steps to the
        # same bits; NumPy, SciPy and BLAS sum in other orders.
        exact = label == "C"
        agree(label, got, ref, 1e-9, 0.0 if exact else 1e-6)
        if exact:
            for key, want in ref.items():
                if key[0] not in LINALG and got.get(key) != want:
                    sys.exit(f"C: {key[0]}: {got.get(key)} against deox's {want}")
    print(f"outputs agree: {len(ref)} cases", file=sys.stderr)
    if a.check:
        return
    times = {}
    for _ in range(a.runs):
        for label in bins:
            for key, f in call(bins[label], "bench", str(a.ms)).items():
                t = times.setdefault(key, {})
                secs, steps, evals = float(f[0]), int(f[1]), int(f[2])
                if label not in t or secs < t[label][0]:
                    t[label] = (secs, steps, evals)
    info = run([a.python, "-I", os.path.join(HERE, "py", "numerics.py"), "info"]).strip().splitlines()
    report = [f"deox -with blas links {libs(files['deox -with blas'])}; the C program links "
              f"{libs(files['C'])}; NumPy: {'; '.join(info)}.", ""]
    labels = list(bins)
    report.append("| case | size | " + " | ".join(labels) + " | deox / C |")
    report.append("|---|---:|" + "---:|" * (len(labels) + 1))

    def fmt(s):
        return f"{s * 1e3:,.3f} ms" if s < 1 else f"{s:,.2f} s"

    for key, t in times.items():
        if key[0] not in LINALG:
            continue
        cells = " | ".join(fmt(t[l][0]) if l in t else "—" for l in labels)
        ratio = f"{t['deox'][0] / t['C'][0]:.2f}×" if "C" in t and "deox" in t else "—"
        report.append(f"| {key[0]} | {key[1]} | {cells} | {ratio} |")
    report += ["", "| problem | method | deox | C | SciPy | steps (deox, SciPy) | evaluations (deox, SciPy) | SciPy / deox |",
               "|---|---|---:|---:|---:|---:|---:|---:|"]
    methods = {"robertson": "Radau", "vdp": "Radau", "rk4": "RK4"}
    for key, t in times.items():
        if key[0] in LINALG:
            continue
        d, c, s = t.get("deox"), t.get("C"), t.get("NumPy / SciPy")
        name = key[0] if key[0] != "rk4" else f"rk4, {key[1]:,} steps"
        steps = f"{d[1]:,}, {s[1]:,}" if s else f"{d[1]:,}, —"
        evals = f"{d[2]:,}, {s[2]:,}" if s else f"{d[2]:,}, —"
        ratio = f"{s[0] / d[0]:.0f}×" if s else "—"
        report.append(f"| {name} | {methods.get(key[0], 'Dormand–Prince')} | {fmt(d[0])} | {fmt(c[0])} | "
                      f"{fmt(s[0]) if s else '—'} | {steps} | {evals} | {ratio} |")
    text = "\n".join(report) + "\n"
    with open(os.path.join(OUT, "numerics.md"), "w") as f:
        f.write(text)
    print(text)


if __name__ == "__main__":
    main()
