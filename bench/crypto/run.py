#!/usr/bin/env python3
"""SHA-256, AES-GCM and AES-GCM-SIV: std/crypto against OpenSSL.

Builds bench/crypto/c/crypto.c over OpenSSL's EVP and
bench/crypto/deox/crypto.dx with both deoxlang backends, checks that
every build computes the same digests and sealed messages, and only
then times each: SHA-256, and AES-128 and AES-256 in GCM and
GCM-SIV, sealing, of 64
bytes, 1 KiB, 16 KiB and 1 MiB, in MB (10^6 bytes) a second. The
table goes to stdout and bench/out/crypto.md.

    python3 bench/crypto/run.py [--ms N] [--runs N] [--check]

--ms is each measurement's time, 250 by default, and each is the best
of --runs, 3 by default; --check builds and compares and times
nothing. OpenSSL is found as the driver finds it:
$DEOX_OPENSSL_DIR, else on macOS Homebrew's openssl@3, else the
system's.
"""
import argparse
import os
import platform
import shutil
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
OUT = os.path.join(REPO, "bench", "out")
NAMES = {"sha256": "SHA-256", "aes128gcm": "AES-128-GCM seal", "aes256gcm": "AES-256-GCM seal",
         "aes128gcmsiv": "AES-128-GCM-SIV seal", "aes256gcmsiv": "AES-256-GCM-SIV seal"}


def openssl_prefix():
    if os.environ.get("DEOX_OPENSSL_DIR"):
        return os.environ["DEOX_OPENSSL_DIR"]
    if platform.system() != "Darwin":
        return None
    if shutil.which("brew"):
        r = subprocess.run(["brew", "--prefix", "openssl@3"], capture_output=True, text=True)
        if r.returncode == 0 and os.path.isdir(r.stdout.strip()):
            return r.stdout.strip()
    for p in ("/opt/homebrew/opt/openssl@3", "/usr/local/opt/openssl@3"):
        if os.path.isdir(p):
            return p
    return None


def run(cmd):
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit(f"{' '.join(cmd)}\n{r.stdout}{r.stderr}")
    return r.stdout


def build():
    os.makedirs(OUT, exist_ok=True)
    deox = os.path.join(OUT, "deox")
    subprocess.run(["go", "build", "-o", deox, "./cmd/deox"], cwd=REPO, check=True)
    c = os.path.join(OUT, "crypto_openssl")
    flags = []
    prefix = openssl_prefix()
    if prefix:
        flags = ["-I" + os.path.join(prefix, "include"), "-L" + os.path.join(prefix, "lib")]
    run(["cc", "-std=gnu11", "-O2", *flags, "-o", c, os.path.join(HERE, "c", "crypto.c"), "-lcrypto"])
    bins = {"OpenSSL": c}
    src = os.path.join(HERE, "deox", "crypto.dx")
    for label, backend in (("deoxlang C backend", "c"), ("deoxlang LLVM backend", "llvm")):
        b = os.path.join(OUT, "crypto_" + backend)
        run([deox, "build", "-backend=" + backend, "-o", b, src])
        bins[label] = b
    return bins


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--ms", type=int, default=250)
    ap.add_argument("--runs", type=int, default=3)
    ap.add_argument("--check", action="store_true")
    a = ap.parse_args()
    bins = build()
    ref = run([bins["OpenSSL"], "check"])
    for label, b in bins.items():
        got = run([b, "check"])
        if got != ref:
            sys.exit(f"{label} computes other bytes than OpenSSL:\n{got}--- OpenSSL ---\n{ref}")
    print(f"outputs agree: {len(ref.splitlines())} digests", file=sys.stderr)
    if a.check:
        return
    rates = {}
    for _ in range(a.runs):
        for label, b in bins.items():
            for line in run([b, "bench", str(a.ms)]).splitlines():
                name, n, rate = line.split()
                r = rates.setdefault((name, int(n)), {})
                r[label] = max(r.get(label, 0), int(rate) / 1e6)
    labels = list(bins)
    rows = ["| algorithm | size | " + " | ".join(f"{l} (MB/s)" for l in labels) + " | OpenSSL / C backend |",
            "|---|---:|" + "---:|" * (len(labels) + 1)]
    for (name, n), r in rates.items():
        size = f"{n // 1024} KiB" if n >= 1024 and n < 1 << 20 else (f"{n >> 20} MiB" if n >= 1 << 20 else f"{n} B")
        cells = " | ".join(f"{r[l]:,.1f}" for l in labels)
        rows.append(f"| {NAMES[name]} | {size} | {cells} | {r['OpenSSL'] / r['deoxlang C backend']:.1f}× |")
    report = "\n".join(rows) + "\n"
    with open(os.path.join(OUT, "crypto.md"), "w") as f:
        f.write(report)
    print(report)


if __name__ == "__main__":
    main()
