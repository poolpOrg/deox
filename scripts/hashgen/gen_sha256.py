#!/usr/bin/env python3
"""Writes std/crypto/sha256/sha256.dx: the rounds are generated, the rest is a template."""
import sys

K = [
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]
# The constants are checked against their definition: the first 32 bits
# of the fractional parts of the cube roots of the first 64 primes.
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
for i, p in enumerate(primes(64)):
    assert K[i] == icbrt(p << 96) & 0xffffffff, i


def add(*xs):
    e = xs[0]
    for x in xs[1:]:
        e = f"u32.wrapping_add({e}, {x})"
    return e


def rotr(x, n):
    return f"((({x}) >> {n}) | (({x}) << {32 - n}))".replace(f"(({x}))", f"({x})").replace(f"(({x}) ", f"({x} ")


def rr(x, n):
    return f"(({x} >> {n}) | ({x} << {32 - n}))"


def rounds():
    out = []
    x = [f"x{i}" for i in range(8)]
    for t in range(64):
        a, b, c, d, e, f, g, h = [x[(i - t) % 8] for i in range(8)]
        w = f"w{t % 16}"
        if t >= 16:
            w2 = f"w{(t - 2) % 16}"
            w7 = f"w{(t - 7) % 16}"
            w15 = f"w{(t - 15) % 16}"
            s1 = f"{rr(w2, 17)} ^ {rr(w2, 19)} ^ ({w2} >> 10)"
            s0 = f"{rr(w15, 7)} ^ {rr(w15, 18)} ^ ({w15} >> 3)"
            out.append(f"{w} = {add(w, s1, w7, s0)}")
        S1 = f"{rr(e, 6)} ^ {rr(e, 11)} ^ {rr(e, 25)}"
        ch = f"{g} ^ ({e} & ({f} ^ {g}))"
        out.append(f"{h} = {add(h, S1, ch, '0x%08x' % K[t], w)}")
        out.append(f"{d} = {add(d, h)}")
        S0 = f"{rr(a, 2)} ^ {rr(a, 13)} ^ {rr(a, 22)}"
        maj = f"({a} & {b}) | ({c} & ({a} | {b}))"
        out.append(f"{h} = {add(h, S0, maj)}")
    return "\n".join("    " + l for l in out)


def be(p, i):
    return f"(u32({p}[{i}]) << 24) | (u32({p}[{i + 1}]) << 16) | (u32({p}[{i + 2}]) << 8) | u32({p}[{i + 3}])"


TEMPLATE = open(sys.argv[1]).read()
body = TEMPLATE
body = body.replace("@@ROUNDS@@", rounds())
body = body.replace("@@LOADW@@", "\n".join(f"    var w{i} = m[{i}]" for i in range(16)))
body = body.replace("@@LOADX@@", "\n".join(f"    var x{i} = st[{i}]" for i in range(8)))
body = body.replace("@@STOREX@@", "\n".join(f"    st[{i}] = u32.wrapping_add(st[{i}], x{i})" for i in range(8)))
body = body.replace("@@WORDS_P@@", "\n".join(f"            {be('p', 4 * i)}," for i in range(16)))
open(sys.argv[2], "w").write(body)
