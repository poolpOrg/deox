"""wasmsize.py FILE [--funcs N] [--json OUT]

Sections of a WebAssembly module, then every function body and data
segment with its size, its name from the name section, raw and as a
share of the module gzipped. Prints a table; with --json writes every
function and segment for grouping elsewhere.
"""
import gzip
import json
import sys

SECTION = {0: "custom", 1: "type", 2: "import", 3: "function", 4: "table", 5: "memory",
           6: "global", 7: "export", 8: "start", 9: "element", 10: "code", 11: "data", 12: "datacount"}


def uleb(b, i):
    r = s = 0
    while True:
        x = b[i]
        i += 1
        r |= (x & 0x7F) << s
        s += 7
        if x < 0x80:
            return r, i


def name(b, i):
    n, i = uleb(b, i)
    return b[i:i + n].decode("utf-8", "replace"), i + n


def gz(data):
    return len(gzip.compress(data, 9))


def main():
    path = sys.argv[1]
    b = open(path, "rb").read()
    assert b[:4] == b"\0asm", "not a wasm module"
    i = 8
    sections = []
    nimports = 0
    bodies = []
    datas = []
    fnames = {}
    exports = []
    customs = []
    while i < len(b):
        sid = b[i]
        size, j = uleb(b, i + 1)
        end = j + size
        label = SECTION.get(sid, str(sid))
        if sid == 0:
            cname, k = name(b, j)
            label = "custom " + cname
            customs.append((cname, end - j))
            if cname == "name":
                while k < end:
                    sub = b[k]
                    ssize, k2 = uleb(b, k + 1)
                    if sub == 1:
                        cnt, m = uleb(b, k2)
                        for _ in range(cnt):
                            idx, m = uleb(b, m)
                            nm, m = name(b, m)
                            fnames[idx] = nm
                    k = k2 + ssize
        elif sid == 2:
            cnt, k = uleb(b, j)
            for _ in range(cnt):
                _, k = name(b, k)
                _, k = name(b, k)
                kind = b[k]
                k += 1
                if kind == 0:
                    _, k = uleb(b, k)
                    nimports += 1
                elif kind == 1:
                    k += 1
                    flags, k = uleb(b, k)
                    _, k = uleb(b, k)
                    if flags & 1:
                        _, k = uleb(b, k)
                elif kind == 2:
                    flags, k = uleb(b, k)
                    _, k = uleb(b, k)
                    if flags & 1:
                        _, k = uleb(b, k)
                elif kind == 3:
                    k += 2
        elif sid == 7:
            cnt, k = uleb(b, j)
            for _ in range(cnt):
                nm, k = name(b, k)
                kind = b[k]
                idx, k = uleb(b, k + 1)
                exports.append((nm, kind, idx))
        elif sid == 10:
            cnt, k = uleb(b, j)
            for n in range(cnt):
                bsize, k2 = uleb(b, k)
                bodies.append((nimports + n, b[k:k2 + bsize]))
                k = k2 + bsize
        elif sid == 11:
            cnt, k = uleb(b, j)
            for n in range(cnt):
                flags, k = uleb(b, k)
                if flags == 0:
                    k += 1  # i32.const
                    off, k = uleb(b, k)  # leb, signed in truth; fine for display
                    k += 1  # end
                elif flags == 2:
                    _, k = uleb(b, k)
                    k += 1
                    off, k = uleb(b, k)
                    k += 1
                else:
                    off = None
                dsize, k = uleb(b, k)
                datas.append((n, off, b[k:k + dsize]))
                k += dsize
        sections.append((label, end - i, b[i:end]))
        i = end
    total, gtotal = len(b), gz(b)
    print(f"module {total} bytes, {gtotal} gzip -9, {nimports} imported functions, {len(bodies)} bodies, {len(datas)} data segments, names for {len(fnames)} functions")
    print()
    print("| section | bytes | share | gzip -9 alone |")
    print("|---|---:|---:|---:|")
    for label, size, raw in sections:
        print(f"| {label} | {size} | {100 * size / total:.1f}% | {gz(raw)} |")
    out = {"functions": [], "data": [], "exports": exports}
    for idx, body in bodies:
        out["functions"].append({"index": idx, "name": fnames.get(idx, f"f{idx}"), "size": len(body)})
    for n, off, d in datas:
        out["data"].append({"index": n, "offset": off, "size": len(d), "gzip": gz(d)})
    if "--json" in sys.argv:
        json.dump(out, open(sys.argv[sys.argv.index("--json") + 1], "w"))
    k = int(sys.argv[sys.argv.index("--funcs") + 1]) if "--funcs" in sys.argv else 25
    print()
    print(f"| largest functions | bytes |")
    print("|---|---:|")
    for f in sorted(out["functions"], key=lambda f: -f["size"])[:k]:
        print(f"| {f['name']} | {f['size']} |")
    print()
    print("| data segment | offset | bytes | gzip -9 |")
    print("|---|---:|---:|---:|")
    for d in out["data"]:
        print(f"| {d['index']} | {d['offset']} | {d['size']} | {d['gzip']} |")
    print()
    print("exports:", ", ".join(e[0] for e in exports))


main()
