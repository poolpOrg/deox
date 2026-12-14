#!/usr/bin/env python3
"""Build and measure every benchmark in every language.

Each benchmark lives in bench/<name>/<lang>/ with one source file (a
package directory for Go). Per language it measures the compile wall
time, the stripped binary size, the run wall time and the peak
resident set, checks that every implementation prints the same thing,
and writes a Markdown report to bench/out/report.md.

The runs are interleaved: every binary is built first, then each round
runs every (benchmark, language) once, in an order rotated from round
to round, so that a drift of the machine or a passing load falls on
every column alike rather than on one. The report gives the median of
the runs, with the min and the max beside it. A benchmark one of whose
languages spread over more than NOISY of its median (max less min) is
given EXTRA rounds more, of it alone, every language of it, and is
marked noisy: one whose runs fall in two modes, as tasks' and
hashmap's did on 2026-12-14, so that a best of 5 had picked a
different one from one run of the suite to the next.

    python3 suite.py [--runs N] [--only a,b,c] [--micro] [--reuse]

With --reuse, the binaries and the compiler a previous run left in
bench/out are measured again and nothing is built: the compile times
and sizes are that run's (bench/out/build.json). A first run under
load can so check that everything builds and agrees, and a second one
on a quiet machine only time the runs.

With --micro, or --only micro, the library micro-benchmarks in
bench/micro (@bench functions, see SPEC §8.5) run through
`deox test -bench` and their ns/op join the report.
"""
import argparse
import glob
import json
import os
import platform
import re
import shutil
import statistics
import subprocess
import sys
import tempfile
import threading
import time

ROOT = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(ROOT, "out")
DATA = os.path.join(ROOT, "data")

# name -> (arguments, outputs must agree)
BENCHES = {
    "wordcount": (None, True),  # the corpus, filled in below
    "binarytrees": (["18"], True),
    "nbody": (["5000000"], True),
    "mandelbrot": (["2000"], True),
    "sieve": (["50000000"], True),
    "hashmap": (["2000000"], True),
    "strings": (["2000000"], True),
    "dispatch": (["1000000"], True),
    "tasks": ([], False),  # prints its own timings
    # docs/tensors.md, step 4: std/tensor's f32 kernel, the loop it
    # replaced, and C's; deox and C only, each printing its timings.
    "matmul": (["512"], False),
    # A Lisp interpreter (examples/lisp.dx), deox only: over counted
    # boxes and over arenas.
    "lisp": (["25"], True),
    # docs/f16.md, step 6: a dot product stored in f16, bf16 and f32,
    # computed in f32.
    "dot": (["100000"], True),
    # #608 step 9: lists pushed, stored into, copied and changed, kept,
    # sorted and nested, deox only: copy-on-write against it.
    "lists": (["10000000"], True),
}
# arena is a deox version written over arenas (docs/arenas.md), in
# bench/<name>/arena/ where there is one, built by the C backend; simd
# one written over portable vectors (docs/simd.md), in
# bench/<name>/simd/, built by each backend.
LANGS = ["c", "rust", "go", "zig", "v", "deox", "llvm", "arena", "simd", "simd-llvm"]
LABEL = {"c": "C (cc -O2)", "rust": "Rust (rustc -O)", "go": "Go (go build)", "zig": "Zig (ReleaseFast)", "v": "V (-prod)", "deox": "deox (C backend)", "llvm": "deox (LLVM backend)", "arena": "deox, arenas (C backend)", "simd": "deox, Simd (C backend)", "simd-llvm": "deox, Simd (LLVM backend)"}
# The compilers of the languages that are not on every machine: $ZIG and
# $V, else on PATH. A language whose compiler is missing is left out.
TOOL = {"rust": "rustc", "zig": os.environ.get("ZIG", "zig"), "v": os.environ.get("V", "v")}
# A run longer than this is stopped and reported as a timeout.
TIMEOUT = 120
# A benchmark whose spread, (max - min) / median, in any of its
# languages, is over NOISY after the first rounds gets EXTRA rounds more.
NOISY = 0.15
EXTRA = 10
# The two deox backends build the same source.
SRC_LANG = {"llvm": "deox", "simd-llvm": "simd"}
# What is left out, and why: (benchmark, language) pairs.
SKIP = set()


def wall(cmd, env=None, cwd=None):
    t0 = time.perf_counter()
    r = subprocess.run(cmd, capture_output=True, text=True, env=env, cwd=cwd)
    t = time.perf_counter() - t0
    if r.returncode != 0:
        sys.exit(f"{' '.join(cmd)}\n{r.stdout}{r.stderr}")
    return t


# What a run built: "name_lang" -> [compile seconds, stripped bytes],
# kept in bench/out/build.json for --reuse.
BUILT = {}


def build(name, lang, gocache, reuse=False):
    src_dir = os.path.join(ROOT, name, SRC_LANG.get(lang, lang))
    binary = os.path.join(OUT, f"{name}_{lang}")
    key = f"{name}_{lang}"
    if reuse:
        if key not in BUILT or not os.path.exists(binary):
            sys.exit(f"--reuse: {binary} was not built by the run before; run the suite once without --reuse")
        return binary, BUILT[key][0], BUILT[key][1]
    if lang == "c":
        src = glob.glob(os.path.join(src_dir, "*.c"))
        t = wall(["cc", "-std=gnu11", "-O2", "-o", binary, *src, "-lm", "-lpthread"])
    elif lang == "rust":
        src = glob.glob(os.path.join(src_dir, "*.rs"))
        t = wall([TOOL["rust"], "-O", "-o", binary, *src])
    elif lang == "go":
        # GOAMD64=v1, baseline x86-64 as every other entry is built for,
        # whatever the environment says (it is ignored off amd64).
        env = dict(os.environ, GOCACHE=gocache, GOFLAGS="-buildvcs=false", GOAMD64="v1")
        # The package path is relative to bench/, whatever directory
        # the suite is run from.
        t = wall(["go", "build", "-o", binary, "./" + os.path.relpath(src_dir, ROOT) + "/"], env=env, cwd=ROOT)
    elif lang == "zig":
        src = glob.glob(os.path.join(src_dir, "*.zig"))
        # Cold: an empty cache, the standard library compiled again.
        cache = tempfile.mkdtemp()
        # -mcpu=baseline: Zig's default target is this machine's own
        # processor (F16C, AVX2 or AVX-512 here), where every other entry
        # is built for the architecture's baseline (#1038, dot): C's cc
        # -O2 is -march=x86-64, rustc's x86_64 target has SSE2 alone, Go
        # is GOAMD64=v1, and deox's release builds are baseline unless
        # -cpu says otherwise.
        t = wall([TOOL["zig"], "build-exe", "-O", "ReleaseFast", "-mcpu=baseline", "--cache-dir", cache, "--global-cache-dir", cache, "-femit-bin=" + binary, *src])
        shutil.rmtree(cache, ignore_errors=True)
    elif lang == "v":
        src = glob.glob(os.path.join(src_dir, "*.v"))
        t = wall([TOOL["v"], "-prod", "-o", binary, *src])
    elif lang in ("llvm", "simd-llvm"):
        src = glob.glob(os.path.join(src_dir, "*.dx"))
        t = wall([os.path.join(OUT, "deox"), "build", "-backend=llvm", "-o", binary, *src])
    else:
        src = glob.glob(os.path.join(src_dir, "*.dx"))
        t = wall([os.path.join(OUT, "deox"), "build", "-o", binary, *src])
    stripped = binary + ".stripped"
    shutil.copy(binary, stripped)
    subprocess.run(["strip", stripped], check=True, capture_output=True)
    BUILT[key] = [t, os.path.getsize(stripped)]
    return binary, t, os.path.getsize(stripped)


def measure(binary, args):
    """One run: wall seconds, peak RSS in bytes, and stdout; a time of
    None when the run took longer than TIMEOUT. The peak is the child's
    own, from wait4, as /usr/bin/time would report it."""
    with tempfile.TemporaryFile() as so, tempfile.TemporaryFile() as se:
        t0 = time.perf_counter()
        p = subprocess.Popen([binary, *args], stdout=so, stderr=se)
        timer = threading.Timer(TIMEOUT, p.kill)
        timer.start()
        _, status, usage = os.wait4(p.pid, 0)
        t = time.perf_counter() - t0
        timed_out = not timer.is_alive()
        timer.cancel()
        p.returncode = os.waitstatus_to_exitcode(status)
        if timed_out:
            return None, 0, ""
        so.seek(0)
        se.seek(0)
        stdout, stderr = so.read().decode(), se.read().decode()
    if p.returncode != 0:
        sys.exit(f"{binary} failed:\n{stdout}{stderr}")
    # ru_maxrss is in KiB on Linux, in bytes on macOS.
    peak = usage.ru_maxrss if platform.system() == "Darwin" else usage.ru_maxrss * 1024
    return t, peak, stdout


def spread(times):
    """(max - min) / median of a list of run times."""
    m = statistics.median(times)
    return (max(times) - min(times)) / m if m > 0 else 0.0


def noisy_benchmarks(samples, threshold=NOISY):
    """The benchmarks with a language whose spread is over threshold:
    samples maps (benchmark, language) to its run times."""
    out = []
    for (name, lang), times in samples.items():
        if len(times) > 1 and spread(times) > threshold and name not in out:
            out.append(name)
    return out


def rounds(cells, n, runner, samples, timed_out):
    """n interleaved rounds over cells, the order rotated each round: one
    run a cell a round through runner(cell), which returns its seconds,
    or None for a run over the limit, after which the cell runs no more.
    Times go to samples[cell]; timed-out cells to timed_out."""
    for r in range(n):
        k = r % len(cells) if cells else 0
        for cell in cells[k:] + cells[:k]:
            if cell in timed_out:
                continue
            t = runner(cell)
            if t is None:
                timed_out.add(cell)
                continue
            samples.setdefault(cell, []).append(t)


def measure_all(cells, runs, runner, extra=EXTRA, threshold=NOISY):
    """runs interleaved rounds over cells, then extra rounds more over
    every cell of each noisy benchmark (noisy_benchmarks): the samples,
    the cells that timed out, and the noisy benchmarks."""
    samples, timed_out = {}, set()
    rounds(cells, runs, runner, samples, timed_out)
    noisy = noisy_benchmarks(samples, threshold)
    rounds([c for c in cells if c[0] in noisy], extra, runner, samples, timed_out)
    return samples, timed_out, noisy


def micro_report():
    """Runs bench/micro through the test runner's bench mode and returns
    its table: one row per @bench function with its ns/op."""
    r = subprocess.run([os.path.join(OUT, "deox"), "test", "-bench", os.path.join(ROOT, "micro")], capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit(f"micro benchmarks failed:\n{r.stdout}{r.stderr}")
    rows = ["\n## Library micro-benchmarks (C backend)\n", "| function | ns/op | iterations |", "|---|---:|---:|"]
    for line in r.stdout.splitlines():
        m = re.match(r"bench\s+(\S+)\s+(\d+) ns/op\s+\((\d+) iterations\)", line)
        if m:
            rows.append(f"| {m.group(1)} | {int(m.group(2)):,} | {int(m.group(3)):,} |")
            print(f"micro        {m.group(1):22} {int(m.group(2)):9,} ns/op", file=sys.stderr)
    return "\n".join(rows) + "\n"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--runs", type=int, default=5)
    ap.add_argument("--only", default="")
    ap.add_argument("--micro", action="store_true")
    ap.add_argument("--reuse", action="store_true")
    a = ap.parse_args()
    names = [n for n in BENCHES if not a.only or n in a.only.split(",")]
    micro = a.micro or a.only == "micro"
    if a.reuse:
        with open(os.path.join(OUT, "build.json")) as f:
            BUILT.update(json.load(f))
    else:
        shutil.rmtree(OUT, ignore_errors=True)
        os.makedirs(OUT)
    if "wordcount" in names:
        if not os.path.isdir(DATA):
            subprocess.run(["go", "run", ".", "-dir", DATA, "-n", "8", "-size", str(32 << 20)], cwd=os.path.join(ROOT, "gen"), check=True)
        BENCHES["wordcount"] = (sorted(glob.glob(os.path.join(DATA, "*.txt"))), True)
    if not a.reuse:
        subprocess.run(["go", "build", "-o", os.path.join(OUT, "deox"), "./cmd/deox"], cwd=os.path.dirname(ROOT), check=True)
    gocache = tempfile.mkdtemp()
    # Every binary first, then the runs, interleaved (the module doc).
    built = {}
    for name in names:
        for lang in LANGS:
            if not os.path.isdir(os.path.join(ROOT, name, SRC_LANG.get(lang, lang))):
                continue
            if lang in TOOL and shutil.which(TOOL[lang]) is None:
                continue
            if (name, lang) in SKIP:
                continue
            built[(name, lang)] = build(name, lang, gocache, a.reuse)
    shutil.rmtree(gocache, ignore_errors=True)
    if not a.reuse:
        with open(os.path.join(OUT, "build.json"), "w") as f:
            json.dump(BUILT, f)
    cells = list(built)
    rss, outs = {}, {}

    def runner(cell):
        t, peak, out = measure(built[cell][0], BENCHES[cell[0]][0])
        if t is None:
            print(f"{cell[0]:12} {cell[1]:7} over {TIMEOUT} s", file=sys.stderr)
            return None
        rss[cell] = max(rss.get(cell, 0), peak)
        outs[cell] = out
        return t

    samples, timed_out, noisy = measure_all(cells, a.runs, runner)
    lines = []
    summary = []
    for name in names:
        args, compare = BENCHES[name]
        n = a.runs + (EXTRA if name in noisy else 0)
        lines.append(f"\n### {name}\n")
        if name in noisy:
            lines.append(f"Noisy: a language spread over {NOISY:.0%} of its median in {a.runs} rounds, so {EXTRA} more were run.\n")
        lines.append(f"| language | compile (s) | stripped (KiB) | run (ms, median of {n}) | min | max | peak RSS (MiB) |")
        lines.append("|---|---:|---:|---:|---:|---:|---:|")
        times, best, outs_n = {}, {}, {}
        for lang in LANGS:
            cell = (name, lang)
            if cell not in built:
                continue
            binary, ct, size = built[cell]
            if cell in timed_out:
                lines.append(f"| {LABEL[lang]} | {ct:.2f} | {size // 1024} | over {TIMEOUT} s | — | — | — |")
                continue
            ts = samples[cell]
            times[lang], best[lang], outs_n[lang] = statistics.median(ts), min(ts), outs[cell]
            lines.append(f"| {LABEL[lang]} | {ct:.2f} | {size // 1024} | {times[lang] * 1000:.1f} | {min(ts) * 1000:.1f} | {max(ts) * 1000:.1f} | {rss[cell] // (1 << 20)} |")
            print(f"{name:12} {lang:7} {times[lang] * 1000:9.1f} ms (min {min(ts) * 1000:.1f}, max {max(ts) * 1000:.1f}, {len(ts)} runs)  {rss[cell] // (1 << 20):5} MiB", file=sys.stderr)
        if compare and outs_n:
            # Against C's, or the first there is for a benchmark C has none of.
            first = "c" if "c" in outs_n else next(iter(outs_n))
            ref = sorted(outs_n[first].splitlines())
            for lang, out in outs_n.items():
                if sorted(out.splitlines()) != ref:
                    sys.exit(f"{name}: {lang} output differs from {LABEL[first]}:\n{out}\n--- {LABEL[first]} ---\n{outs_n[first]}")
            lines.append(f"\noutputs agree: `{outs_n[first].splitlines()[-1].strip()}`")
        else:
            for lang, out in outs_n.items():
                lines.append(f"\n{LABEL[lang]}:\n")
                lines.append("```\n" + out.strip() + "\n```")
        summary.append((name, times, best))
    langs_head = "| benchmark | C | Rust | Go | Zig | V | deox C backend | deox LLVM backend | deox arenas | deox Simd, C backend | deox Simd, LLVM backend |"
    head = [langs_head + " C backend / C | LLVM backend / C | LLVM / C backend |", "|---|" + "---:|" * 13]
    lows = [langs_head, "|---|" + "---:|" * 10]
    for name, times, best in summary:
        row, low = f"| {name} |", f"| {name} |"
        for lang in LANGS:
            if lang in times:
                row += f" {times[lang] * 1000:.1f} |"
                low += f" {best[lang] * 1000:.1f} |"
            elif (name, lang) in timed_out:
                row += f" >{TIMEOUT} s |"
                low += f" >{TIMEOUT} s |"
            else:
                row += " — |"
                low += " — |"
        for num, den in (("deox", "c"), ("llvm", "c"), ("llvm", "deox")):
            row += f" {times[num] / times[den]:.2f}× |" if num in times and den in times else " — |"
        head.append(row)
        lows.append(low)
    method = (f"Run times are the median of {a.runs} interleaved rounds, {a.runs + EXTRA} for a benchmark marked noisy "
              f"(a language spread over {NOISY:.0%} of its median); the details give the min and the max. "
              "Entries of bench/RESULTS.md before 2026-12-14's method change give the best of 5 run back to back; "
              "the second table gives each one's best run, which compares with them.")
    noisy_line = f"\n\nNoisy, so run {a.runs + EXTRA} times: {', '.join(noisy)}." if noisy else ""
    report = ("## Summary (run time, ms, median)\n\n" + method + noisy_line + "\n\n" + "\n".join(head)
              + "\n\n### Best run (ms), as entries before the method change give it\n\n" + "\n".join(lows)
              + "\n\n## Details\n" + "\n".join(lines) + "\n")
    if not names:
        report = ""
    if micro:
        report += micro_report()
    with open(os.path.join(OUT, "report.md"), "w") as f:
        f.write(report)
    print(report)


if __name__ == "__main__":
    main()
