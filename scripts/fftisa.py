#!/usr/bin/env python3
"""Writes std/fft/isa_amd64.dx and std/fft/isa_other.dx: the lane
kernels of simd_f64.dx, first_f64.dx and rsimd_f64.dx and of their f32
forms, compiled again for AVX2 and for AVX-512, and the functions that
choose among them (#964).

    python3 scripts/fftisa.py          # writes them
    python3 scripts/fftisa.py -check   # fails if they are not what it would write

Without a @cpu attribute a function is compiled for the baseline of its
target, which on amd64 is SSE2: a Simd[f64, 4] is two 128-bit halves
there. Each variant is the same source under @cpu, with its functions
renamed, so that the C compilers use the wider registers; the
operations and their order are the same, and no flag lets a multiply
and an add fuse (-ffp-contract=off, internal/target/cc.go), so the bits
are the baseline's. The entry points take the plan's isa, chosen once
when the plan is made: 2 for AVX-512, 1 for AVX2, 0 for neither.
Elsewhere than amd64 the entry points call the baseline.
"""

import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
FFT = os.path.join(os.path.dirname(HERE), "std", "fft")

SOURCES = ["simd_f64.dx", "first_f64.dx", "rsimd_f64.dx", "simd_f32.dx", "first_f32.dx", "rsimd_f32.dx"]

# What the rest of std/fft calls; everything else is called only from
# within the kernel files.
ENTRIES = ["pass", "first", "separate", "rpass3", "rpass_back3", "rpass5", "rpass_back5", "rpass", "rpass_back"]

VARIANTS = [("avx2", '@cpu("avx2")'), ("avx512", '@cpu("avx2", "avx512")')]

FN = re.compile(r"^fn (\w+)\((.*)\)( -> [^{]+)? \{$", re.M)


def kernels():
    """Every function of the kernel files: its name, its parameters and
    its source, with any comment above it."""
    out = []
    for src in SOURCES:
        with open(os.path.join(FFT, src)) as f:
            text = f.read()
        for m in FN.finditer(text):
            start = m.start()
            end = text.index("\n}\n", start) + 3
            out.append((m.group(1), m.group(2), (m.group(3) or "").strip(), text[start:end]))
    return out


def renamed(body, names, suffix):
    for name in sorted(names, key=len, reverse=True):
        body = re.sub(r"\b" + name + r"\(", name + "_" + suffix + "(", body)
    return body


def args_of(params):
    """The call's arguments: a mut parameter passed on as a borrow."""
    out = []
    for p in params.split(","):
        name, typ = p.split(":", 1)
        out.append(("&" if typ.strip().startswith("mut ") else "") + name.strip())
    return ", ".join(out)


def entry_names(fns):
    return [n for n, _, _, _ in fns if re.sub(r"_f(32|64)$", "", n) in ENTRIES]


def amd64(fns):
    names = [n for n, _, _, _ in fns]
    out = [
        "// Written by scripts/fftisa.py: edit the kernel files it reads and",
        "// run it.",
        "//",
        "// The lane kernels compiled again for AVX2 and for AVX-512, and the",
        "// entry points that choose among them by the plan's isa (#964). The",
        "// script says why.",
        '@build(arch == "amd64")',
        "",
        'import "internal/cpu"',
        "",
        "// The widest instructions the CPU has, as the plans keep it: 2 for",
        "// AVX-512, 1 for AVX2, 0 for neither.",
        "fn isa_now() -> int {",
        "    if cpu.avx2() && cpu.avx512() { return 2 }",
        "    if cpu.avx2() { return 1 }",
        "    return 0",
        "}",
    ]
    for n, params, ret, _ in fns:
        if n not in entry_names(fns):
            continue
        a = args_of(params)
        r = f" {ret}" if ret else ""
        if ret:
            out += [
                "",
                f"fn {n}_on(isa: int, {params}){r} {{",
                f"    if isa == 2 {{ return {n}_avx512({a}) }}",
                f"    if isa == 1 {{ return {n}_avx2({a}) }}",
                f"    return {n}({a})",
                "}",
            ]
        else:
            out += [
                "",
                f"fn {n}_on(isa: int, {params}) {{",
                "    if isa == 2 {",
                f"        {n}_avx512({a})",
                "    } else if isa == 1 {",
                f"        {n}_avx2({a})",
                "    } else {",
                f"        {n}({a})",
                "    }",
                "}",
            ]
    for suffix, attr in VARIANTS:
        for n, _, _, body in fns:
            out += ["", attr + " " + renamed(body, names, suffix).rstrip("\n")]
    return "\n".join(out) + "\n"


def other(fns):
    out = [
        "// Written by scripts/fftisa.py: edit the kernel files it reads and",
        "// run it.",
        "//",
        "// The entry points of isa_amd64.dx where there are no variants: the",
        "// baseline kernels.",
        '@build(arch != "amd64")',
        "",
        "fn isa_now() -> int => 0",
    ]
    for n, params, ret, _ in fns:
        if n not in entry_names(fns):
            continue
        a = args_of(params)
        r = f" {ret}" if ret else ""
        call = f"return {n}({a})" if ret else f"{n}({a})"
        out += ["", f"fn {n}_on(isa: int, {params}){r} {{", f"    {call}", "}"]
    return "\n".join(out) + "\n"


def main():
    fns = kernels()
    files = {"isa_amd64.dx": amd64(fns), "isa_other.dx": other(fns)}
    for name, text in files.items():
        path = os.path.join(FFT, name)
        if sys.argv[1:] == ["-check"]:
            with open(path) as f:
                if f.read() != text:
                    sys.exit(f"std/fft/{name} is not what scripts/fftisa.py writes")
            continue
        with open(path, "w") as f:
            f.write(text)


if __name__ == "__main__":
    main()
