#!/usr/bin/env python3
"""Writes std/fft/first_f64.dx and std/fft/first_f32.dx: the first pass
of one line, of radix 2, 3, 4, 5 or 8, in Simd lanes across its
butterflies, four f64 or eight f32 at a time.

    python3 scripts/fftfirst.py          # writes them
    python3 scripts/fftfirst.py -check   # fails if they are not what it would write

The butterflies are core.dx's bf2 to bf5 and bf8, with the same operations in
the same order; what differs with the lanes is how the outputs are
interleaved into place, which this script works out as shuffles.
"""

import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
FFT = os.path.join(os.path.dirname(HERE), "std", "fft")

HEAD = """// Written by scripts/fftfirst.py: edit that script and run it.
//
// The first pass of one line in Simd[{T}, {N}] lanes across its
// butterflies (#964, docs/fft.md steps 4 and 5), for a radix of 2 to
// 5 or 8. A pass is vectorized across its s sequences (simd_{T}.dx),
// and the first pass of a single line has s = 1, which fills no
// vector: here {N} butterflies p are computed at once instead. Their
// inputs, at p + t·m, are contiguous; their twiddles e^(−2πi·p·u/n)
// come from twr for u = 1 and from the plan's table ftr and fti for u
// from 2 on; their outputs, at r·p + u, are interleaved from the lanes
// into place by shuffles. Each lane computes what bf2 to bf5 and bf8
// compute for its p, with the same operations in the same order, so
// the bits are the scalar pass's.

// The butterflies p0 to p1 of the first pass, of radix r: p1 − p0 a
// multiple of {N} and p0 above zero, whose butterfly takes no twiddle.
fn first_{T}(n: int, twr: []{T}, twi: []{T}, ftr: []{T}, fti: []{T}, w: mut []{T}, g: Pass, r: int, p0: int, p1: int) {{
    let mut p = p0
    while p + {N} <= p1 {{
        if r == 4 {{
            first4_{T}(twr, twi, ftr, fti, &w, g, p)
        }} else if r == 8 {{
            first8_{T}(twr, twi, ftr, fti, &w, g, p, twr[n / 8])
        }} else if r == 2 {{
            first2_{T}(twr, twi, &w, g, p)
        }} else if r == 3 {{
            first3_{T}(twr, twi, ftr, fti, &w, g, p, twr[n / 3], twi[n / 3])
        }} else {{
            first5_{T}(twr, twi, ftr, fti, &w, g, p, twr[n / 5], -twi[n / 5], twr[2 * n / 5], -twi[2 * n / 5])
        }}
        p += {N}
    }}
}}
"""

# Each radix: its extra parameters, and its butterfly from the loaded
# a0..a(r-1) to the outputs y0..y(r-1), as core.dx's bf computes them.
BODY = {
    2: ("", """    let y0r = a0r + a1r
    let y0i = a0i + a1i
    let y1r = a0r - a1r
    let y1i = a0i - a1i
"""),
    3: (", half: {T}, b: {T}", """    let vh = {V}.splat(half)
    let tr = a1r + a2r
    let ti = a1i + a2i
    let midr = a0r + vh * tr
    let midi = a0i + vh * ti
    let ddr = a1r - a2r
    let ddi = a1i - a2i
    let dr = {V}.splat(-b) * ddi
    let di = {V}.splat(b) * ddr
    let y0r = a0r + tr
    let y0i = a0i + ti
    let y1r = midr + dr
    let y1i = midi + di
    let y2r = midr - dr
    let y2i = midi - di
"""),
    4: ("", """    let t0r = a0r + a2r
    let t0i = a0i + a2i
    let t1r = a0r - a2r
    let t1i = a0i - a2i
    let t2sr = a1r + a3r
    let t2si = a1i + a3i
    let t3sr = a1i - a3i
    let t3si = -(a1r - a3r)
    let y0r = t0r + t2sr
    let y0i = t0i + t2si
    let y1r = t1r + t3sr
    let y1i = t1i + t3si
    let y2r = t0r - t2sr
    let y2i = t0i - t2si
    let y3r = t1r - t3sr
    let y3i = t1i - t3si
"""),
    5: (", kc1: {T}, ks1: {T}, kc2: {T}, ks2: {T}", """    let c1 = {V}.splat(kc1)
    let s1 = {V}.splat(ks1)
    let c2 = {V}.splat(kc2)
    let s2 = {V}.splat(ks2)
    let t1r = a1r + a4r
    let t1i = a1i + a4i
    let t2r = a2r + a3r
    let t2i = a2i + a3i
    let t3r = a1r - a4r
    let t3i = a1i - a4i
    let t4r = a2r - a3r
    let t4i = a2i - a3i
    let m1r = a0r + (c1 * t1r + c2 * t2r)
    let m1i = a0i + (c1 * t1i + c2 * t2i)
    let m2r = a0r + (c2 * t1r + c1 * t2r)
    let m2i = a0i + (c2 * t1i + c1 * t2i)
    let n1r = s1 * t3i + s2 * t4i
    let n1i = -(s1 * t3r + s2 * t4r)
    let n2r = s2 * t3i - s1 * t4i
    let n2i = -(s2 * t3r - s1 * t4r)
    let y0r = a0r + (t1r + t2r)
    let y0i = a0i + (t1i + t2i)
    let y1r = m1r + n1r
    let y1i = m1i + n1i
    let y2r = m2r + n2r
    let y2i = m2i + n2i
    let y3r = m2r - n2r
    let y3i = m2i - n2i
    let y4r = m1r - n1r
    let y4i = m1i - n1i
"""),
    8: (", k: {T}", """    let h = {V}.splat(k)
    let et0r = a0r + a4r
    let et0i = a0i + a4i
    let et1r = a0r - a4r
    let et1i = a0i - a4i
    let et2r = a2r + a6r
    let et2i = a2i + a6i
    let et3r = a2i - a6i
    let et3i = -(a2r - a6r)
    let e0r = et0r + et2r
    let e0i = et0i + et2i
    let e1r = et1r + et3r
    let e1i = et1i + et3i
    let e2r = et0r - et2r
    let e2i = et0i - et2i
    let e3r = et1r - et3r
    let e3i = et1i - et3i
    let ot0r = a1r + a5r
    let ot0i = a1i + a5i
    let ot1r = a1r - a5r
    let ot1i = a1i - a5i
    let ot2r = a3r + a7r
    let ot2i = a3i + a7i
    let ot3r = a3i - a7i
    let ot3i = -(a3r - a7r)
    let o0r = ot0r + ot2r
    let o0i = ot0i + ot2i
    let o1r = ot1r + ot3r
    let o1i = ot1i + ot3i
    let o2r = ot0r - ot2r
    let o2i = ot0i - ot2i
    let o3r = ot1r - ot3r
    let o3i = ot1i - ot3i
    let r1r = h * (o1r + o1i)
    let r1i = h * (o1i - o1r)
    let r2r = o2i
    let r2i = -o2r
    let r3r = h * (o3i - o3r)
    let r3i = -(h * (o3r + o3i))
    let y0r = e0r + o0r
    let y0i = e0i + o0i
    let y1r = e1r + r1r
    let y1i = e1i + r1i
    let y2r = e2r + r2r
    let y2i = e2i + r2i
    let y3r = e3r + r3r
    let y3i = e3i + r3i
    let y4r = e0r - o0r
    let y4i = e0i - o0i
    let y5r = e1r - r1r
    let y5i = e1i - r1i
    let y6r = e2r - r2r
    let y6i = e2i - r2i
    let y7r = e3r - r3r
    let y7i = e3i - r3i
"""),
}


def interleave(srcs, n, out, base, tmp):
    """Lines that store the vectors srcs, each of n lanes, interleaved:
    lane l of srcs[u] at base + r·l + u. Each output vector is built by
    shuffling two partial vectors at a time, a partial being an
    expression and, for each of its lanes that is placed, which output
    lane it goes to."""
    r = len(srcs)
    lines = []
    for j in range(r):
        # Output vector j holds elements r·n·... j·n to j·n + n − 1 of the
        # interleaved sequence, element e being lane e // r of srcs[e % r].
        parts = []
        by = {}
        for pos in range(n):
            e = j * n + pos
            u, lane = e % r, e // r
            if u not in by:
                by[u] = {}
                parts.append((srcs[u], by[u]))
            by[u][pos] = lane
        while len(parts) > 1:
            nxt = []
            for i in range(0, len(parts), 2):
                if i + 1 == len(parts):
                    nxt.append(parts[i])
                    continue
                (ea, ma), (eb, mb) = parts[i], parts[i + 1]
                idx = []
                for pos in range(n):
                    if pos in ma:
                        idx.append(ma[pos])
                    elif pos in mb:
                        idx.append(n + mb[pos])
                    else:
                        idx.append(0)
                name = f"{tmp}{len(lines)}"
                lines.append(f"    let {name} = {ea}.shuffle_with({eb}, [{', '.join(map(str, idx))}])")
                m = {pos: pos for pos in list(ma) + list(mb)}
                nxt.append((name, m))
            parts = nxt
        expr, m = parts[0]
        if any(m[pos] != pos for pos in range(n)):
            idx = [m[pos] for pos in range(n)]
            expr = f"{expr}.shuffle([{', '.join(map(str, idx))}])"
        off = f"{base} + {j * n}" if j else base
        lines.append(f"    {expr}.store(&{out}, {off})")
    return lines


def radix(r, t, n):
    v = f"Simd[{t}, {n}]"
    extra, body = BODY[r]
    extra = extra.format(T=t)
    tables = f", ftr: []{t}, fti: []{t}" if r > 2 else ""
    L = [f"fn first{r}_{t}(twr: []{t}, twi: []{t}{tables}, w: mut []{t}, g: Pass, p: int{extra}) {{"]
    L.append("    let m = g.m")
    for k in range(r):
        L.append(f"    let a{k}r = {v}.load(w, g.xo + p + {k} * m)" if k else f"    let a0r = {v}.load(w, g.xo + p)")
        L.append(f"    let a{k}i = {v}.load(w, g.im + g.xo + p + {k} * m)" if k else f"    let a0i = {v}.load(w, g.im + g.xo + p)")
    L += body.format(V=v).rstrip("\n").split("\n")
    for u in range(1, r):
        if u == 1:
            L.append(f"    let v1r = {v}.load(twr, p)")
            L.append(f"    let v1i = {v}.load(twi, p)")
        else:
            off = f"{u - 2} * m + p" if u > 2 else "p"
            L.append(f"    let v{u}r = {v}.load(ftr, {off})")
            L.append(f"    let v{u}i = {v}.load(fti, {off})")
        L.append(f"    let z{u}r = y{u}r * v{u}r - y{u}i * v{u}i")
        L.append(f"    let z{u}i = y{u}r * v{u}i + y{u}i * v{u}r")
    L.append(f"    let o = g.yo + {r} * p")
    zr = ["y0r"] + [f"z{u}r" for u in range(1, r)]
    zi = ["y0i"] + [f"z{u}i" for u in range(1, r)]
    L += interleave(zr, n, "w", "o", "xr")
    L += interleave(zi, n, "w", "g.im + o", "xi")
    L.append("}")
    return "\n".join(L) + "\n"


def file(t, n):
    out = HEAD.format(T=t, N=n)
    for r in (2, 3, 4, 5, 8):
        out += "\n" + radix(r, t, n)
    return out


def main():
    for t, n in (("f64", 4), ("f32", 8)):
        out = file(t, n)
        path = os.path.join(FFT, f"first_{t}.dx")
        if sys.argv[1:] == ["-check"]:
            with open(path) as f:
                if f.read() != out:
                    sys.exit(f"std/fft/first_{t}.dx is not what scripts/fftfirst.py writes")
            continue
        with open(path, "w") as f:
            f.write(out)


if __name__ == "__main__":
    main()
