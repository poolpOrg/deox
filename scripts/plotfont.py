#!/usr/bin/env python3
# The subset of Liberation Sans in std/plot/font/sans.bin, made again
# from the source font (docs/plotting.md, step 3):
#
#   python3 scripts/plotfont.py /usr/share/fonts/liberation/LiberationSans-Regular.ttf std/plot/font/sans.bin
#
# It was made from Liberation Sans 2.1.5. Python 3 alone, no package.
#
# Writes the outlines of Liberation Sans for the characters plot uses,
# in a small format of its own: "PLTF", 1, units per em, a count, and
# for each character its code point (u16), advance (u16), number of
# contours (u16), and for each contour its number of points (u16) and
# each point as a flag byte (1 on the curve) and x, y (i16), big-endian.
import struct, sys
src, out = sys.argv[1], sys.argv[2]
d = open(src, 'rb').read()
n = struct.unpack('>H', d[4:6])[0]
tabs = {}
for i in range(n):
    tag, _, off, ln = struct.unpack('>4sIII', d[12+16*i:28+16*i])
    tabs[tag.decode()] = (off, ln)
head = tabs['head'][0]
upem = struct.unpack('>H', d[head+18:head+20])[0]
locfmt = struct.unpack('>h', d[head+50:head+52])[0]
maxp = tabs['maxp'][0]; nglyphs = struct.unpack('>H', d[maxp+4:maxp+6])[0]
hhea = tabs['hhea'][0]; nh = struct.unpack('>H', d[hhea+34:hhea+36])[0]
hmtx = tabs['hmtx'][0]
loca = tabs['loca'][0]; glyf = tabs['glyf'][0]
def adv(g):
    g = min(g, nh-1); return struct.unpack('>H', d[hmtx+4*g:hmtx+4*g+2])[0]
def gloc(g):
    if locfmt == 0:
        a, b = struct.unpack('>HH', d[loca+2*g:loca+2*g+4]); return glyf+2*a, glyf+2*b
    a, b = struct.unpack('>II', d[loca+4*g:loca+4*g+8]); return glyf+a, glyf+b
def outline(g):
    a, b = gloc(g)
    if a == b: return []
    nc = struct.unpack('>h', d[a:a+2])[0]
    p = a + 10
    if nc >= 0:
        ends = struct.unpack('>%dH' % nc, d[p:p+2*nc]); p += 2*nc
        il = struct.unpack('>H', d[p:p+2])[0]; p += 2 + il
        npts = ends[-1] + 1 if nc else 0
        flags = []
        while len(flags) < npts:
            f = d[p]; p += 1; flags.append(f)
            if f & 8:
                r = d[p]; p += 1; flags.extend([f]*r)
        xs = []; x = 0
        for f in flags:
            if f & 2:
                v = d[p]; p += 1; x += v if f & 16 else -v
            elif not f & 16:
                x += struct.unpack('>h', d[p:p+2])[0]; p += 2
            xs.append(x)
        ys = []; y = 0
        for f in flags:
            if f & 4:
                v = d[p]; p += 1; y += v if f & 32 else -v
            elif not f & 32:
                y += struct.unpack('>h', d[p:p+2])[0]; p += 2
            ys.append(y)
        cs = []; s = 0
        for e in ends:
            cs.append([(flags[i] & 1, xs[i], ys[i]) for i in range(s, e+1)]); s = e + 1
        return cs
    # A composite: its parts, moved.
    cs = []
    while True:
        fl, gi = struct.unpack('>HH', d[p:p+4]); p += 4
        if fl & 1:
            a1, a2 = struct.unpack('>hh', d[p:p+4]); p += 4
        else:
            a1, a2 = struct.unpack('>bb', d[p:p+2]); p += 2
        assert fl & 2, 'point-matched composites are not handled'
        sx = sy = 1.0
        if fl & 8:
            sx = sy = struct.unpack('>h', d[p:p+2])[0] / 16384; p += 2
        elif fl & 0x40:
            sx, sy = [v / 16384 for v in struct.unpack('>hh', d[p:p+4])]; p += 4
        elif fl & 0x80:
            raise Exception('2x2 composites are not handled')
        for c in outline(gi):
            cs.append([(f, round(x*sx) + a1, round(y*sy) + a2) for f, x, y in c])
        if not fl & 0x20: break
    return cs
cm = tabs['cmap'][0]
nt = struct.unpack('>H', d[cm+2:cm+4])[0]
for i in range(nt):
    pl, en, o = struct.unpack('>HHI', d[cm+4+8*i:cm+12+8*i])
    if pl == 3 and en == 1: sub = cm + o
segx2 = struct.unpack('>H', d[sub+6:sub+8])[0]; seg = segx2 // 2
ends = struct.unpack('>%dH' % seg, d[sub+14:sub+14+segx2])
starts = struct.unpack('>%dH' % seg, d[sub+16+segx2:sub+16+2*segx2])
deltas = struct.unpack('>%dh' % seg, d[sub+16+2*segx2:sub+16+3*segx2])
ro = sub + 16 + 3*segx2
ros = struct.unpack('>%dH' % seg, d[ro:ro+segx2])
def glyph(c):
    for i in range(seg):
        if starts[i] <= c <= ends[i]:
            if ros[i] == 0: return (c + deltas[i]) & 0xFFFF
            a = ro + 2*i + ros[i] + 2*(c - starts[i])
            g = struct.unpack('>H', d[a:a+2])[0]
            return 0 if g == 0 else (g + deltas[i]) & 0xFFFF
    return 0
codes = list(range(0x20, 0x7f)) + list(range(0xa0, 0x100)) + list(range(0x391, 0x3aa)) + list(range(0x3b1, 0x3ca)) + [0x2212]
body = b''; count = 0
for c in codes:
    g = glyph(c)
    if g == 0: continue
    cs = outline(g)
    body += struct.pack('>HHH', c, adv(g), len(cs))
    for ct in cs:
        body += struct.pack('>H', len(ct))
        for f, x, y in ct: body += struct.pack('>Bhh', f, x, y)
    count += 1
# The missing glyph, for any other character: code point 0.
cs = outline(0)
body += struct.pack('>HHH', 0, adv(0), len(cs))
for ct in cs:
    body += struct.pack('>H', len(ct))
    for f, x, y in ct: body += struct.pack('>Bhh', f, x, y)
count += 1
open(out, 'wb').write(b'PLTF' + struct.pack('>HHH', 1, upem, count) + body)
print(count, 'glyphs,', 10 + len(body), 'bytes')
