#!/usr/bin/env python3
"""The FFT: std/fft against NumPy's and SciPy's pocketfft (docs/fft.md,
steps 3 and 8).

Builds bench/fft/deox/fft.dx with -O under both backends, checks that
its transforms agree with numpy.fft's within 1e-9 of the largest
magnitude printed (scipy.fft's for the cosine and sine transforms, which
NumPy has not, in a table of their own), and only then times each case: the best of --runs
processes, each timing one transform of its case over --ms
milliseconds. The table goes to stdout and bench/out/fft.md.

    python3 bench/fft/run.py [--ms N] [--runs N] [--check] [--python PY]

--python is the interpreter with NumPy and SciPy (default: this one).
"""
import argparse
import os
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
OUT = os.path.join(REPO, "bench", "out")


def run(cmd):
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit(f"{' '.join(cmd)}\n{r.stdout}{r.stderr}")
    return r.stdout


def build(py):
    os.makedirs(OUT, exist_ok=True)
    deox = os.path.join(OUT, "deox")
    subprocess.run(["go", "build", "-o", deox, "./cmd/deox"], cwd=REPO, check=True)
    src = os.path.join(HERE, "deox", "fft.dx")
    c, llvm = os.path.join(OUT, "fft_deox"), os.path.join(OUT, "fft_deox_llvm")
    run([deox, "build", "-O", "-o", c, src])
    run([deox, "build", "-O", "-backend=llvm", "-o", llvm, src])
    pyfile = os.path.join(HERE, "py", "fft.py")
    return {
        "deox": lambda mode, ms: [c, mode, ms],
        "deox, LLVM": lambda mode, ms: [llvm, mode, ms],
        "NumPy": lambda mode, ms: [py, "-I", pyfile, mode, ms, "numpy"],
        "SciPy": lambda mode, ms: [py, "-I", pyfile, mode, ms, "scipy"],
        "SciPy, all cores": lambda mode, ms: [py, "-I", pyfile, mode, ms, "scipy-all"],
    }


def call(cmd, mode, ms="0"):
    out = {}
    for line in run(cmd(mode, ms)).splitlines():
        f = line.split()
        out[(f[0], f[1])] = f[2:]
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--ms", type=int, default=300)
    ap.add_argument("--runs", type=int, default=3)
    ap.add_argument("--check", action="store_true")
    ap.add_argument("--python", default=sys.executable)
    a = ap.parse_args()
    bins = build(a.python)
    ref = call(bins["NumPy"], "check")
    for key, want in call(bins["SciPy"], "check").items():
        ref.setdefault(key, want)
    for label in bins:
        got = call(bins[label], "check")
        for key, want in ref.items():
            if label == "NumPy" and key not in got:
                continue
            w = [float(x) for x in want]
            g = [float(x) for x in got[key]]
            scale = max(abs(x) for x in w)
            for x, y in zip(g, w):
                if abs(x - y) > 1e-9 * scale:
                    sys.exit(f"{label}: {key}: {x!r} against NumPy's {y!r}")
    print(f"outputs agree: {len(ref)} cases", file=sys.stderr)
    if a.check:
        return
    times = {}
    for _ in range(a.runs):
        for label in bins:
            for key, f in call(bins[label], "bench", str(a.ms)).items():
                t = times.setdefault(key, {})
                t[label] = min(t.get(label, float("inf")), float(f[0]))
    info = run([a.python, "-I", os.path.join(HERE, "py", "fft.py"), "info"]).strip()
    labels = list(bins)
    report = [f"{info}; {os.cpu_count()} cores.", "",
              "| case | size | " + " | ".join(labels) + " | deox / NumPy |",
              "|---|---:|" + "---:|" * (len(labels) + 1)]

    def fmt(s):
        return f"{s * 1e6:,.1f} µs" if s < 1e-3 else f"{s * 1e3:,.2f} ms"

    trig = [k for k, t in times.items() if "NumPy" not in t]
    for key, t in times.items():
        if key in trig:
            continue
        cells = " | ".join(fmt(t[l]) for l in labels)
        report.append(f"| {key[0]} | {key[1]} | {cells} | {t['deox'] / t['NumPy']:.2f}× |")
    if trig:
        tl = [l for l in labels if l != "NumPy"]
        report += ["", "| case | size | " + " | ".join(tl) + " | deox / SciPy |",
                   "|---|---:|" + "---:|" * (len(tl) + 1)]
        for key in trig:
            t = times[key]
            cells = " | ".join(fmt(t[l]) for l in tl)
            report.append(f"| {key[0]} | {key[1]} | {cells} | {t['deox'] / t['SciPy']:.2f}× |")
    text = "\n".join(report) + "\n"
    with open(os.path.join(OUT, "fft.md"), "w") as f:
        f.write(text)
    print(text)


if __name__ == "__main__":
    main()
