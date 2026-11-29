"""A reference for examples/llama, with nothing past Python's standard
library: the same GGUF read, the same tokenizer and the same model in
f64, so that the example's f32 logits are held to it within 1e-4. A
Q8_0 matrix's product quantizes its input as llama.cpp does, in f32.

    python3 llama_ref.py MODEL.gguf PROMPT COUNT
"""
import math
import struct
import sys


def f32(x):
    return struct.unpack("<f", struct.pack("<f", x))[0]


def f16(x):
    return struct.unpack("<e", struct.pack("<e", x))[0]


class Reader:
    def __init__(self, data):
        self.d = data
        self.at = 0

    def take(self, fmt):
        n = struct.calcsize(fmt)
        v = struct.unpack_from("<" + fmt, self.d, self.at)
        self.at += n
        return v[0]

    def text(self):
        n = self.take("Q")
        s = self.d[self.at:self.at + n].decode("utf-8")
        self.at += n
        return s

    def value(self, kind):
        fmts = {0: "B", 1: "b", 2: "H", 3: "h", 4: "I", 5: "i", 6: "f", 7: "?", 10: "Q", 11: "q", 12: "d"}
        if kind in fmts:
            return self.take(fmts[kind])
        if kind == 8:
            return self.text()
        if kind == 9:
            inner = self.take("I")
            return [self.value(inner) for _ in range(self.take("Q"))]
        raise ValueError("GGUF value type %d" % kind)


def read_gguf(path):
    data = open(path, "rb").read()
    r = Reader(data)
    assert r.d[:4] == b"GGUF"
    r.at = 8
    ntensors, nkv = r.take("Q"), r.take("Q")
    kv = {}
    for _ in range(nkv):
        k = r.text()
        kv[k] = r.value(r.take("I"))
    infos = {}
    for _ in range(ntensors):
        name = r.text()
        dims = [r.take("Q") for _ in range(r.take("I"))]
        infos[name] = (dims, r.take("I"), r.take("Q"))
    align = kv.get("general.alignment", 32)
    base = (r.at + align - 1) // align * align
    tensors = {}
    for name, (dims, kind, off) in infos.items():
        cols = dims[0]
        rows = 1
        for d in dims[1:]:
            rows *= d
        at = base + off
        if kind == 0:
            xs = list(struct.unpack_from("<%df" % (rows * cols), data, at))
            tensors[name] = ("dense", rows, cols, xs)
        elif kind == 1:
            xs = list(struct.unpack_from("<%de" % (rows * cols), data, at))
            tensors[name] = ("dense", rows, cols, xs)
        elif kind == 8:
            scales, quants = [], []
            for b in range(rows * cols // 32):
                p = at + b * 34
                scales.append(struct.unpack_from("<e", data, p)[0])
                quants.extend(struct.unpack_from("<32b", data, p + 2))
            tensors[name] = ("q8", rows, cols, (scales, quants))
        else:
            raise ValueError("tensor type %d" % kind)
    return kv, tensors


def row(t, r):
    kind, rows, cols, x = t
    if kind == "dense":
        return x[r * cols:(r + 1) * cols]
    scales, quants = x
    nb = cols // 32
    return [scales[r * nb + j // 32] * quants[r * cols + j] for j in range(cols)]


def round_away(x):
    return math.floor(x + 0.5) if x >= 0 else -math.floor(-x + 0.5)


def apply(t, x):
    kind, rows, cols, w = t
    if kind == "dense":
        return [sum(w[r * cols + j] * x[j] for j in range(cols)) for r in range(rows)]
    scales, quants = w
    nb = cols // 32
    xd, xq = [], []
    for b in range(nb):
        blk = [f32(v) for v in x[b * 32:(b + 1) * 32]]
        amax = max(abs(v) for v in blk)
        d = f32(amax / 127)
        inv = f32(1 / d) if d != 0 else 0.0
        xd.append(f16(d))
        xq.extend(round_away(f32(v * inv)) for v in blk)
    out = []
    for r in range(rows):
        s = 0.0
        for b in range(nb):
            base = r * cols + b * 32
            isum = sum(quants[base + j] * xq[b * 32 + j] for j in range(32))
            s += isum * scales[r * nb + b] * xd[b]
        out.append(s)
    return out


def rms_norm(x, w, eps):
    s = sum(v * v for v in x) / len(x)
    k = 1 / math.sqrt(s + eps)
    return [x[i] * k * w[i] for i in range(len(x))]


def rope(x, heads, dim, pos, base):
    for h in range(heads):
        for i in range(dim // 2):
            theta = pos * base ** (-2 * i / dim)
            c, s = math.cos(theta), math.sin(theta)
            a, b = x[h * dim + 2 * i], x[h * dim + 2 * i + 1]
            x[h * dim + 2 * i] = a * c - b * s
            x[h * dim + 2 * i + 1] = a * s + b * c


class Model:
    def __init__(self, kv, t):
        self.t = t
        self.embd = kv["llama.embedding_length"]
        self.layers = kv["llama.block_count"]
        self.heads = kv["llama.attention.head_count"]
        self.kv_heads = kv.get("llama.attention.head_count_kv", self.heads)
        self.ff = kv["llama.feed_forward_length"]
        self.eps = kv.get("llama.attention.layer_norm_rms_epsilon", 1e-5)
        self.base = kv.get("llama.rope.freq_base", 10000.0)
        self.keys = [[] for _ in range(self.layers)]
        self.values = [[] for _ in range(self.layers)]
        self.pos = 0

    def step(self, token):
        t = self.t
        dim = self.embd // self.heads
        group = self.heads // self.kv_heads
        x = list(row(t["token_embd.weight"], token))
        pos = self.pos
        for l in range(self.layers):
            p = "blk.%d." % l
            h = rms_norm(x, t[p + "attn_norm.weight"][3], self.eps)
            q = apply(t[p + "attn_q.weight"], h)
            k = apply(t[p + "attn_k.weight"], h)
            v = apply(t[p + "attn_v.weight"], h)
            rope(q, self.heads, dim, pos, self.base)
            rope(k, self.kv_heads, dim, pos, self.base)
            self.keys[l].append(k)
            self.values[l].append(v)
            att = [0.0] * self.embd
            for hd in range(self.heads):
                kh = hd // group
                scores = [sum(q[hd * dim + i] * self.keys[l][s][kh * dim + i] for i in range(dim)) / math.sqrt(dim)
                          for s in range(pos + 1)]
                top = max(scores)
                es = [math.exp(s - top) for s in scores]
                total = sum(es)
                for s in range(pos + 1):
                    for i in range(dim):
                        att[hd * dim + i] += es[s] / total * self.values[l][s][kh * dim + i]
            o = apply(t[p + "attn_output.weight"], att)
            x = [x[i] + o[i] for i in range(self.embd)]
            h = rms_norm(x, t[p + "ffn_norm.weight"][3], self.eps)
            a = apply(t[p + "ffn_gate.weight"], h)
            b = apply(t[p + "ffn_up.weight"], h)
            z = [a[i] / (1 + math.exp(-a[i])) * b[i] for i in range(self.ff)]
            d = apply(t[p + "ffn_down.weight"], z)
            x = [x[i] + d[i] for i in range(self.embd)]
        self.pos += 1
        y = rms_norm(x, t["output_norm.weight"][3], self.eps)
        out = t.get("output.weight", t["token_embd.weight"])
        return apply(out, y)


def byte_runes():
    printable = lambda c: 33 <= c <= 126 or 161 <= c <= 172 or 174 <= c <= 255
    m, n = {}, 0
    for b in range(256):
        if printable(b):
            m[chr(b)] = b
        else:
            m[chr(256 + n)] = b
            n += 1
    return m


def letter(c):
    return 97 <= c <= 122 or 65 <= c <= 90 or c >= 0x80


def digit(c):
    return 48 <= c <= 57


def space(c):
    return c in (32, 9, 10, 13, 11, 12)


def other(c):
    return not (letter(c) or digit(c) or space(c))


def words(s):
    out, i, n = [], 0, len(s)
    while i < n:
        end = i
        if s[i] == 39 and i + 1 < n:
            c = s[i + 1:i + 2]
            if c in (b"s", b"t", b"m", b"d"):
                end = i + 2
            elif s[i + 1:i + 3] in (b"re", b"ve", b"ll"):
                end = i + 3
        if end == i:
            j = i + 1 if s[i] == 32 and i + 1 < n and not space(s[i + 1]) else i
            for cls in (letter, digit, other):
                if cls(s[j]):
                    end = j
                    while end < n and cls(s[end]):
                        end += 1
                    break
            else:
                w = i
                while w < n and space(s[w]):
                    w += 1
                end = w - 1 if w < n and w - i > 1 else w
        out.append(s[i:end])
        i = end
    return out


class Tokenizer:
    def __init__(self, kv):
        runes = byte_runes()
        tokens = kv["tokenizer.ggml.tokens"]
        types = kv.get("tokenizer.ggml.token_type", [])
        self.pieces, self.ids = [], {}
        for i, tok in enumerate(tokens):
            if i < len(types) and types[i] == 3:
                self.pieces.append(None)
                continue
            p = bytes(runes[c] for c in tok)
            self.ids.setdefault(p, i)
            self.pieces.append(p)
        self.ranks = {}
        for r, m in enumerate(kv["tokenizer.ggml.merges"]):
            a, b = m.split(" ", 1)
            key = (self.ids[bytes(runes[c] for c in a)], self.ids[bytes(runes[c] for c in b)])
            self.ranks.setdefault(key, r)
        self.bos = kv.get("tokenizer.ggml.bos_token_id")
        self.eos = kv.get("tokenizer.ggml.eos_token_id")

    def encode(self, s):
        out = [] if self.bos is None else [self.bos]
        for w in words(s.encode("utf-8")):
            syms = [self.ids[bytes([c])] for c in w]
            while len(syms) > 1:
                best = None
                for i in range(len(syms) - 1):
                    r = self.ranks.get((syms[i], syms[i + 1]))
                    if r is not None and (best is None or r < best[1]):
                        best = (i, r)
                if best is None:
                    break
                i = best[0]
                joined = self.ids.get(self.pieces[syms[i]] + self.pieces[syms[i + 1]])
                if joined is None:
                    break
                syms[i:i + 2] = [joined]
            out.extend(syms)
        return out


def main():
    path, prompt, count = sys.argv[1], sys.argv[2], int(sys.argv[3])
    kv, tensors = read_gguf(path)
    model = Model(kv, tensors)
    tok = Tokenizer(kv)
    ids = tok.encode(prompt)
    print("prompt: " + " ".join(map(str, ids)))
    for t in ids:
        logits = model.step(t)
    made = []
    for _ in range(count):
        print("logits: " + " ".join(repr(v) for v in logits))
        best = max(range(len(logits)), key=lambda i: (logits[i], -i))
        made.append(best)
        if best == tok.eos or model.pos == kv["llama.context_length"]:
            break
        logits = model.step(best)
    print("tokens: " + " ".join(map(str, made)))


main()
