#!/usr/bin/env python3
"""Writes std/crypto/sha512/sha512.dx: constants and rounds are generated, the rest is a template."""
import hashlib
import math
import sys

M = (1 << 64) - 1


def primes(n):
    out, c = [], 2
    while len(out) < n:
        if all(c % p for p in out): out.append(c)
        c += 1
    return out


def icbrt(n):
    x = int(round(n ** (1 / 3)))
    while x * x * x > n: x -= 1
    while (x + 1) ** 3 <= n: x += 1
    return x


# FIPS 180-4 defines the constants: the first 64 bits of the fractional
# parts of the cube roots of the first 80 primes, and of the square roots
# of the first 8 (SHA-512) and of the 9th to 16th (SHA-384).
P = primes(80)
K = [icbrt(p << 192) & M for p in P]
IV512 = [math.isqrt(p << 128) & M for p in P[:8]]
IV384 = [math.isqrt(p << 128) & M for p in P[8:16]]


def rotr(x, n): return ((x >> n) | (x << (64 - n))) & M


def compress(st, block):
    w = [int.from_bytes(block[8 * i:8 * i + 8], "big") for i in range(16)]
    for t in range(16, 80):
        s0 = rotr(w[t - 15], 1) ^ rotr(w[t - 15], 8) ^ (w[t - 15] >> 7)
        s1 = rotr(w[t - 2], 19) ^ rotr(w[t - 2], 61) ^ (w[t - 2] >> 6)
        w.append((w[t - 16] + s0 + w[t - 7] + s1) & M)
    a, b, c, d, e, f, g, h = st
    for t in range(80):
        t1 = (h + (rotr(e, 14) ^ rotr(e, 18) ^ rotr(e, 41)) + ((e & f) ^ (~e & g)) + K[t] + w[t]) & M
        t2 = ((rotr(a, 28) ^ rotr(a, 34) ^ rotr(a, 39)) + ((a & b) ^ (a & c) ^ (b & c))) & M
        a, b, c, d, e, f, g, h = (t1 + t2) & M, a, b, c, (d + t1) & M, e, f, g
    return [(x + y) & M for x, y in zip(st, [a, b, c, d, e, f, g, h])]


def sha512_with(iv, msg, outlen):
    data = msg + b"\x80" + b"\0" * ((111 - len(msg)) % 128) + (8 * len(msg)).to_bytes(16, "big")
    st = list(iv)
    for i in range(0, len(data), 128):
        st = compress(st, data[i:i + 128])
    return b"".join(x.to_bytes(8, "big") for x in st)[:outlen]


# The Python model above must be SHA-512 and SHA-384 before it is trusted
# to derive the SHA-512/t starting states (FIPS 180-4 section 5.3.6).
for m in (b"", b"abc", b"x" * 111, b"y" * 112, b"z" * 300):
    assert sha512_with(IV512, m, 64) == hashlib.sha512(m).digest()
    assert sha512_with(IV384, m, 48) == hashlib.sha384(m).digest()


def iv_t(t):
    gen = [x ^ 0xa5a5a5a5a5a5a5a5 for x in IV512]
    d = sha512_with(gen, b"SHA-512/%d" % t, 64)
    return [int.from_bytes(d[8 * i:8 * i + 8], "big") for i in range(8)]


IV256 = iv_t(256)
IV224 = iv_t(224)
for m in (b"", b"abc", b"z" * 300):
    assert sha512_with(IV256, m, 32) == hashlib.new("sha512_256", m).digest()
    assert sha512_with(IV224, m, 28) == hashlib.new("sha512_224", m).digest()


def add(*xs):
    e = xs[0]
    for x in xs[1:]:
        e = f"u64.wrapping_add({e}, {x})"
    return e


def rr(x, n):
    return f"(({x} >> {n}) | ({x} << {64 - n}))"


def rounds():
    out = []
    x = [f"x{i}" for i in range(8)]
    for t in range(80):
        a, b, c, d, e, f, g, h = [x[(i - t) % 8] for i in range(8)]
        w = f"w{t % 16}"
        if t >= 16:
            w2 = f"w{(t - 2) % 16}"
            w7 = f"w{(t - 7) % 16}"
            w15 = f"w{(t - 15) % 16}"
            s1 = f"{rr(w2, 19)} ^ {rr(w2, 61)} ^ ({w2} >> 6)"
            s0 = f"{rr(w15, 1)} ^ {rr(w15, 8)} ^ ({w15} >> 7)"
            out.append(f"{w} = {add(w, s1, w7, s0)}")
        S1 = f"{rr(e, 14)} ^ {rr(e, 18)} ^ {rr(e, 41)}"
        ch = f"{g} ^ ({e} & ({f} ^ {g}))"
        out.append(f"{h} = {add(h, S1, ch, '0x%016x' % K[t], w)}")
        out.append(f"{d} = {add(d, h)}")
        S0 = f"{rr(a, 28)} ^ {rr(a, 34)} ^ {rr(a, 39)}"
        maj = f"({a} & {b}) | ({c} & ({a} | {b}))"
        out.append(f"{h} = {add(h, S0, maj)}")
    return "\n".join("    " + l for l in out)


def be(p, i):
    return " | ".join(
        (f"(u64({p}[{i + k}]) << {56 - 8 * k})" if k < 7 else f"u64({p}[{i + k}])") for k in range(8))


def iv(words):
    rows = []
    for i in range(0, 8, 4):
        rows.append("            " + ", ".join("0x%016x" % w for w in words[i:i + 4]) + ",")
    return "\n".join(rows)


body = open(sys.argv[1]).read()
body = body.replace("@@ROUNDS@@", rounds())
body = body.replace("@@LOADW@@", "\n".join(f"    var w{i} = m[{i}]" for i in range(16)))
body = body.replace("@@LOADX@@", "\n".join(f"    var x{i} = st[{i}]" for i in range(8)))
body = body.replace("@@STOREX@@", "\n".join(f"    st[{i}] = u64.wrapping_add(st[{i}], x{i})" for i in range(8)))
body = body.replace("@@WORDS_P@@", "\n".join(f"            {be('p', 8 * i)}," for i in range(16)))
body = body.replace("@@IV512@@", iv(IV512)).replace("@@IV384@@", iv(IV384))
body = body.replace("@@IV256@@", iv(IV256)).replace("@@IV224@@", iv(IV224))
open(sys.argv[2], "w").write(body)
