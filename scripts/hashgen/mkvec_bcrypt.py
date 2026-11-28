#!/usr/bin/env python3
"""Writes std/crypto/bcrypt/vectors_test.dx: known answers for bcrypt.

Published hashes are read from two files and nothing is typed here:

  PHPT  ext/standard/tests/strings/crypt_blowfish.phpt of
        github.com/php/php-src: the test vectors of Openwall's
        crypt_blowfish (its wrapper.c), which John the Ripper carries too,
        with the sign-extension cases of $2x$ and $2a$
  PYCA  tests/test_bcrypt.py of github.com/pyca/bcrypt: the vectors of
        OpenBSD's regression test and of the Python library

Every one is checked again by two implementations that share no code:
the Python bcrypt package (pip install bcrypt, written in Rust) and the
C library's crypt(3) (libxcrypt, which is crypt_blowfish). A hash is
listed as one that verifies when both agree it does, or, where a
password has a zero byte or more than 72 bytes, which crypt(3) cannot
take or bcrypt refuses, when the one that takes it does. The grid is
computed by the Python package and confirmed by crypt(3).

  mkvec_bcrypt.py PHPT PYCA OUT
"""
import ast
import ctypes
import ctypes.util
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mkvec import stream

import bcrypt

ALPHABET = "./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

_crypt = ctypes.CDLL(ctypes.util.find_library("crypt"))
_crypt.crypt.restype = ctypes.c_char_p
_crypt.crypt.argtypes = [ctypes.c_char_p, ctypes.c_char_p]


def crypt(pw, setting):
    """crypt(3), or None where it cannot be asked: a zero byte ends its
    password."""
    if b"\0" in pw:
        return None
    return _crypt.crypt(pw, setting)


def encode64(data):
    bits = "".join(f"{b:08b}" for b in data)
    bits += "0" * (-len(bits) % 6)
    return "".join(ALPHABET[int(bits[i:i + 6], 2)] for i in range(0, len(bits), 6))


def php_string(lit):
    """The bytes of a PHP string literal with its quotes."""
    body = lit[1:-1]
    if lit[0] == "'":
        return body.encode("latin-1")
    return re.sub(r"\\x([0-9a-fA-F]{2})", lambda m: chr(int(m.group(1), 16)), body).encode("latin-1")


def openwall(path):
    """The (password, hash) pairs of the first table of the PHP test."""
    text = open(path, encoding="latin-1").read()
    table = text[text.index("$tests =array("):text.index("$tests2")]
    out = []
    for m in re.finditer(r"array\('(\$2[a-z]\$[^']+)', ('[^']*'|\"[^\"]*\")\)", table):
        out.append((php_string(m.group(2)), m.group(1).encode()))
    assert len(out) == 28, len(out)
    return out


def pyca(path):
    """The (password, hash) pairs of the two tables of the Python
    library's test, read as literals and not run."""
    tree = ast.parse(open(path, encoding="utf-8").read())
    out = []
    for node in tree.body:
        if isinstance(node, ast.Assign) and getattr(node.targets[0], "id", "") in ("_test_vectors", "_2y_test_vectors"):
            for pw, _, hashed in ast.literal_eval(node.value):
                out.append((pw, hashed))
    assert len(out) >= 25, len(out)
    return out


def verdict(pw, hashed):
    """What the two references say of a published pair: True when it
    verifies, False when it does not, and how many of them said so."""
    answers = []
    try:
        answers.append(bcrypt.checkpw(pw[:72], hashed))
    except ValueError:
        pass
    c = crypt(pw, hashed)
    # crypt(3) knows $2x$ and keeps a countermeasure under $2a$ that the
    # others do not have; it is asked about $2b$ and $2y$ only.
    if c is not None and hashed[:4] in (b"$2b$", b"$2y$"):
        answers.append(c == hashed)
    assert answers and all(a == answers[0] for a in answers), (pw, hashed, answers)
    return answers[0], len(answers)


def main():
    phpt, pyca_path, out = sys.argv[1], sys.argv[2], sys.argv[3]
    big = stream(20000)
    L = [
        "// Known answers, written by a script and not by hand. `published` holds",
        "// hashes that others published: the test vectors of Openwall's",
        "// crypt_blowfish, as the test of PHP's crypt carries them, and those of",
        "// OpenBSD's regression test and of the Python bcrypt library, from the",
        "// test of that library, at costs up to 10. Each was checked again by the",
        "// Python bcrypt package and, where it can be asked, by crypt(3) of the C",
        "// library. `verifies` says whether the password is the one hashed, as",
        "// OpenBSD defines the scheme: false for the two `$2a$` hashes that",
        "// crypt_blowfish makes differently on purpose, as a countermeasure to",
        "// its old sign-extension bug. `refused` holds the `$2x$` hashes, which",
        "// only that bug explains. `grid` is computed by the Python package and",
        "// confirmed by crypt(3): costs 4 to 8 with passwords of 0, 1, 55, 56, 71",
        "// and 72 bytes, cut from the test input at 1000 with its zero bytes made",
        "// 0x80, the salt cut at 2000 and further on for each.",
        "",
        "struct Published {",
        "    source: string",
        "    password: string",
        "    encoded: string",
        "    verifies: bool",
        "}",
        "",
    ]
    seen = set()
    rows, refused = [], []
    both = 0
    for source, pairs in (("openwall", openwall(phpt)), ("pyca", pyca(pyca_path))):
        for pw, hashed in pairs:
            if (pw, hashed) in seen:
                continue
            seen.add((pw, hashed))
            scheme = hashed[:4]
            if scheme == b"$2x$":
                assert crypt(pw, hashed) == hashed, "crypt(3) and a $2x$ vector"
                refused.append((source, pw, hashed))
                continue
            if int(hashed[4:6]) > 10:
                continue
            ok, n = verdict(pw, hashed)
            both += n == 2
            rows.append((source, pw, hashed, ok))
    assert sum(1 for r in rows if not r[3]) == 2, "the two countermeasure hashes"
    L.append(f"let published: [{len(rows)}]Published = [")
    for source, pw, hashed, ok in rows:
        L.append(f'    Published{{ source: "{source}", password: "{pw.hex()}", encoded: "{hashed.decode()}", verifies: {"true" if ok else "false"} }},')
    L.append("]")
    L.append("")
    L.append(f"let refused: [{len(refused)}]Published = [")
    for source, pw, hashed in refused:
        L.append(f'    Published{{ source: "{source}", password: "{pw.hex()}", encoded: "{hashed.decode()}", verifies: false }},')
    L.append("]")
    L.append("")
    L.append("struct Cell {")
    L.append("    cost: size")
    L.append("    password: size")
    L.append("    salt: size")
    L.append("    encoded: string")
    L.append("}")
    L.append("")
    cells = []
    at = 2000
    for cost in (4, 5, 6, 7, 8):
        for plen in (0, 1, 55, 56, 71, 72):
            pw = bytes(b or 0x80 for b in big[1000:1000 + plen])
            salt = big[at:at + 16]
            setting = f"$2b${cost:02}$".encode() + encode64(salt).encode()
            hashed = bcrypt.hashpw(pw, setting)
            assert crypt(pw, setting) == hashed, "bcrypt and crypt(3)"
            assert plen < 2 or any(b >= 0x80 for b in pw)
            cells.append((cost, plen, at, hashed.decode()))
            at += 16
    L.append(f"let grid: [{len(cells)}]Cell = [")
    for c in cells:
        L.append('    Cell{ cost: %d, password: %d, salt: %d, encoded: "%s" },' % c)
    L.append("]")
    L.append("")
    open(out, "w").write("\n".join(L))
    print(f"bcrypt: {len(rows)} published hashes ({both} confirmed by both references), {len(refused)} of $2x$, {len(cells)} in the grid")


if __name__ == "__main__":
    main()
