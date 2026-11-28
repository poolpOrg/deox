#!/usr/bin/env python3
"""Compile time of typed JSON against the same code written by hand.

For a struct of N fields of mixed types, writes two programs that encode
a value and decode it back: one with json.encode and json.decode, which
the compiler unrolls per field (docs/reflection.md), and one with the
same work written out field by field over the public Value API. Times a
cold `deox build` of each (a fresh DEOX_CACHE, so the standard library
is compiled too) and of each again with the cache warm (the program's
own unit only), best of three, and checks that both print the same.

    python3 bench/reflect/compiletime.py            # N = 10, 50, 200
    python3 bench/reflect/compiletime.py 20 400     # other sizes

DEOX is the driver to time ("deox" on the PATH by default).
"""

import os
import shutil
import subprocess
import sys
import tempfile
import time

KINDS = ["int", "string", "f64", "bool", "Option[string]", "List[int]"]


def value(kind, i):
    return {
        "int": str(i),
        "string": f'"s{i}"',
        "f64": f"{i}.5",
        "bool": "true" if i % 2 else "false",
        "Option[string]": f'Some("o{i}")' if i % 2 else "None",
        "List[int]": f"ints({i % 4})",
    }[kind]


def header(n):
    fields = "\n".join(f"    pub f{i}: {KINDS[i % len(KINDS)]}" for i in range(n))
    values = ", ".join(f"f{i}: {value(KINDS[i % len(KINDS)], i)}" for i in range(n))
    return f"""import "encoding/json"

struct S {{
{fields}
}}

fn ints(k: int) -> List[int] {{
    let mut out = List[int]()
    for i in 0..k {{ out.push(i) }}
    return out
}}

fn sample() -> S {{ return S{{ {values} }} }}
"""


def reflective(n):
    return header(n) + """
fn main() {
    print(stamp())
    let text = json.encode(sample())
    let back = json.decode[S](text) or panic("decode")
    print(json.encode(back))
}
"""


def by_hand(n):
    enc, dec = [], []
    for i in range(n):
        k = KINDS[i % len(KINDS)]
        sep = "" if i == 0 else ","
        enc.append(f'    out.push("{sep}\\"f{i}\\":")')
        enc.append({
            "int": f'    out.push(f"{{s.f{i}}}")',
            "string": f"    out.push(json.Value.String(s.f{i}.copy()).encode())",
            "f64": f"    out.push(json.Value.Number(s.f{i}).encode())",
            "bool": f'    out.push(if s.f{i} {{ "true" }} else {{ "false" }})',
            "Option[string]": f'    match s.f{i} {{\n        Some(x) => out.push(json.Value.String(x.copy()).encode())\n        None    => out.push("null")\n    }}',
            "List[int]": f'    out.push("[")\n    for j in 0..s.f{i}.len() {{\n        if j > 0 {{ out.push(",") }}\n        out.push(f"{{s.f{i}.get(j) or 0}}")\n    }}\n    out.push("]")',
        }[k])
        dec.append({
            "int": f'        f{i}: int(num(v, "f{i}")?),',
            "string": f'        f{i}: text(v, "f{i}")?,',
            "f64": f'        f{i}: num(v, "f{i}")?,',
            "bool": f'        f{i}: flag(v, "f{i}")?,',
            "Option[string]": f'        f{i}: opt_text(v, "f{i}")?,',
            "List[int]": f'        f{i}: int_list(v, "f{i}")?,',
        }[k])
    enc_body = "\n".join(enc)
    dec_body = "\n".join(dec)
    return header(n) + f"""
fn bad(key: string) -> json.Error {{ return json.Error.Mismatch(path: key.copy(), msg: "is wrong") }}

fn num(v: json.Value, key: string) -> Result[f64, json.Error] {{
    return match v.get(key) {{
        Some(x) => match x.as_number() {{
            Some(n) => Ok(n)
            None    => Err(bad(key))
        }}
        None    => Err(bad(key))
    }}
}}

fn text(v: json.Value, key: string) -> Result[string, json.Error] {{
    return match v.get(key) {{
        Some(x) => match x.as_string() {{
            Some(s) => Ok(s)
            None    => Err(bad(key))
        }}
        None    => Err(bad(key))
    }}
}}

fn flag(v: json.Value, key: string) -> Result[bool, json.Error] {{
    return match v.get(key) {{
        Some(x) => match x.as_bool() {{
            Some(b) => Ok(b)
            None    => Err(bad(key))
        }}
        None    => Err(bad(key))
    }}
}}

fn opt_text(v: json.Value, key: string) -> Result[Option[string], json.Error] {{
    return match v.get(key) {{
        Some(x) => if x.is_null() {{ Ok(None) }} else {{
            match x.as_string() {{
                Some(s) => Ok(Some(s))
                None    => Err(bad(key))
            }}
        }}
        None    => Ok(None)
    }}
}}

fn int_list(v: json.Value, key: string) -> Result[List[int], json.Error] {{
    let mut out = List[int]()
    let x = v.get(key) or return Err(bad(key))
    for i in 0..x.len() {{
        match x.at(i) {{
            Some(e) => match e.as_number() {{
                Some(n) => out.push(int(n))
                None    => return Err(bad(key))
            }}
            None    => {{ }}
        }}
    }}
    return Ok(out)
}}

fn encode(s: S) -> string {{
    let mut out = strbuf()
    out.push("{{")
{enc_body}
    out.push("}}")
    return out.into_string()
}}

fn decode(t: string) -> Result[S, json.Error] {{
    let v = json.parse(t)?
    return Ok(S{{
{dec_body}
    }})
}}

fn main() {{
    print(stamp())
    let t = encode(sample())
    let back = decode(t) or panic("decode")
    print(encode(back))
}}
"""


def stamp(src):
    """Gives the program a stamp() of its own, which main prints."""
    with open(src) as f:
        text = f.read().split("\nfn stamp()")[0]
    with open(src, "w") as f:
        f.write(text + f'\nfn stamp() -> string {{ return "{time.monotonic_ns()}" }}\n')


def build(deox, src, cache, out):
    start = time.monotonic()
    r = subprocess.run([deox, "build", "-o", out, src], env={**os.environ, "DEOX_CACHE": cache},
                       stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    if r.returncode != 0:
        sys.exit(f"deox build {src}:\n{r.stderr}")
    return time.monotonic() - start


def best(deox, src, warm_cache, out, cold):
    times = []
    for _ in range(3):
        if cold:
            cache = tempfile.mkdtemp()
            times.append(build(deox, src, cache, out))
            shutil.rmtree(cache)
        else:
            # The library is in the cache; the program's unit is not,
            # since what main prints changes each time.
            stamp(src)
            times.append(build(deox, src, warm_cache, out))
    return min(times)


def main():
    deox = os.environ.get("DEOX", "deox")
    sizes = [int(a) for a in sys.argv[1:]] or [10, 50, 200]
    work = tempfile.mkdtemp()
    warm = os.path.join(work, "cache")
    print("| fields | json.encode/decode, cold | by hand, cold | json.encode/decode, warm | by hand, warm |")
    print("| --- | --- | --- | --- | --- |")
    for n in sizes:
        row = [str(n)]
        outs = []
        for name, gen in (("reflective", reflective), ("byhand", by_hand)):
            src = os.path.join(work, f"{name}{n}.dx")
            with open(src, "w") as f:
                f.write(gen(n))
            stamp(src)
            binary = os.path.join(work, f"{name}{n}")
            build(deox, src, warm, binary)
            outs.append(subprocess.run([binary], check=True, capture_output=True, text=True).stdout.split("\n", 1)[1])
            row.append((best(deox, src, warm, binary, True), best(deox, src, warm, binary, False)))
        if outs[0] != outs[1]:
            sys.exit(f"{n} fields: the two programs disagree:\n{outs[0]}\n{outs[1]}")
        (rc, rw), (hc, hw) = row[1], row[2]
        print(f"| {n} | {rc:.2f} s | {hc:.2f} s | {rw:.2f} s | {hw:.2f} s |")
    shutil.rmtree(work)


if __name__ == "__main__":
    main()
