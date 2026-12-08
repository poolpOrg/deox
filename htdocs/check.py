#!/usr/bin/env python3
"""Check the code on the website against the compiler.

    python3 htdocs/check.py            (from the repository's root)

Every <pre ... data-from="PATH"> in the pages is an excerpt: its lines
must appear, in order and consecutively, in PATH (relative to the
repository's root), comparing each line without its indentation. With
data-parts the excerpt is several: the runs of lines between its blank
lines, each of which must appear consecutively, so that a page can show
the declarations it wants out of a longer file. build.py runs this
part of the check on every build, and fails on an excerpt that is no
longer in its file. Every
.dx file under htdocs/snippets must pass `deox check`, except those
named *_refused.dx, which must fail with the message the page shows in
its <pre class="out" data-from="..."> block. web.dx is checked for
wasi/wasm32 as well, a snippet named *_wasi.dx for wasi/wasm32 alone,
and every snippet that checks must already be in the style of `deox
fmt`. Every program presets.json lists under "first", the ones the
playground's menu opens with, must build for the browser, be in the
style of `deox fmt`, and print what presets.json says it prints.

The compiler is $DEOX, else ./deox, else `deox` on PATH.
"""
import glob
import html
import json
import os
import re
import shutil
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PAGES = ["htdocs/index.html", "htdocs/personas.html", "htdocs/security.html",
         "htdocs/performance.html",
         "htdocs/targets.html",
         "htdocs/compare.html",
         "htdocs/for-you.html"]
PRE = re.compile(r'<pre([^>]*)\bdata-from="([^"]+)"([^>]*)>(.*?)</pre>', re.S)


def compiler():
    for c in (os.environ.get("DEOX"), os.path.join(ROOT, "deox"), shutil.which("deox")):
        if c and os.path.exists(c):
            return c
    sys.exit("check.py: no deox compiler: build one with `go build -o deox ./cmd/deox`")


def text_of(inner):
    return html.unescape(re.sub(r"<[^>]+>", "", inner))


def lines(s):
    return [l.strip() for l in s.strip("\n").splitlines()]


def parts(want):
    """The runs of lines between an excerpt's blank lines."""
    out, run = [], []
    for l in want + [""]:
        if l:
            run.append(l)
        elif run:
            out.append(run)
            run = []
    return out


def excerpts():
    """The excerpts of the pages against their files, which needs no
    compiler: the failures, the messages the pages show for the files
    that are refused, and how many excerpts were compared."""
    failures = []
    expected = {}  # refused file -> messages the page shows
    count = 0
    for page in PAGES:
        src = open(os.path.join(ROOT, page), encoding="utf-8").read()
        for m in PRE.finditer(src):
            attrs, path, inner = m.group(1) + m.group(3), m.group(2), text_of(m.group(4))
            full = os.path.join(ROOT, path)
            if not os.path.exists(full):
                failures.append(f"{page}: {path} does not exist")
                continue
            if 'class="out"' in attrs:
                expected.setdefault(path, []).extend(l for l in lines(inner) if l)
                continue
            have = lines(open(full, encoding="utf-8").read())
            for want in (parts(lines(inner)) if "data-parts" in attrs else [lines(inner)]):
                n = len(want)
                if not any(have[i:i + n] == want for i in range(len(have) - n + 1)):
                    failures.append(f"{page}: an excerpt is not in {path}:\n  " + "\n  ".join(want))
            count += 1
    return failures, expected, count


def first_programs(deox):
    """The programs the playground's menu opens with (presets.json,
    "first"): each builds for the browser, is formatted, and prints what
    presets.json says; a page program, a directory, is not run."""
    failures = []
    with open(os.path.join(ROOT, "htdocs/presets.json"), encoding="utf-8") as f:
        first = json.load(f).get("first", [])
    for p in first:
        path = p["file"]
        if not os.path.exists(os.path.join(ROOT, path)):
            failures.append(f"presets.json: {path} does not exist")
            continue
        r = subprocess.run([deox, "check", "-target", "wasi/wasm32", path], cwd=ROOT, capture_output=True, text=True)
        if r.returncode != 0:
            failures.append(f"{path}: does not build for the browser:\n  {(r.stdout + r.stderr).strip()}")
            continue
        r = subprocess.run([deox, "fmt", "-l", path], cwd=ROOT, capture_output=True, text=True)
        if r.returncode != 0 or r.stdout.strip():
            failures.append(f"{path}: not in the style of deox fmt; run deox fmt {path}")
        if os.path.isdir(os.path.join(ROOT, path)):
            # A page program, which draws and prints nothing: built for
            # the browser and formatted is what is checked here, and
            # cmd/deox's TestPlaygroundPage runs one in the playground.
            continue
        try:
            r = subprocess.run([deox, "run", path], cwd=ROOT, capture_output=True, text=True, timeout=120)
        except subprocess.TimeoutExpired:
            failures.append(f"{path}: still running after two minutes")
            continue
        if r.returncode != 0 or r.stdout != p["prints"]:
            failures.append(f"{path}: exit status {r.returncode}, and it prints:\n{r.stdout}{r.stderr}presets.json says it prints:\n{p['prints']}")
    return failures, len(first)


def main():
    deox = compiler()
    failures, expected, count = excerpts()

    files = sorted(glob.glob(os.path.join(ROOT, "htdocs/snippets/*.dx")))
    examples = sorted({p for page in PAGES for p in re.findall(r'data-from="(examples/[^"]+\.dx)"',
                       open(os.path.join(ROOT, page), encoding="utf-8").read())})
    wasi = ["-target", "wasi/wasm32"]
    targets = [(f, wasi if f.endswith("_wasi.dx") else []) for f in files]
    targets += [(os.path.join(ROOT, e), []) for e in examples]
    targets.append((os.path.join(ROOT, "htdocs/snippets/web.dx"), wasi))
    for f, flags in targets:
        rel = os.path.relpath(f, ROOT)
        r = subprocess.run([deox, "check", *flags, f], cwd=ROOT, capture_output=True, text=True)
        out = r.stdout + r.stderr
        if rel.endswith("_refused.dx"):
            if r.returncode == 0:
                failures.append(f"{rel}: expected `deox check` to fail, and it passed")
            for msg in expected.get(rel, []):
                # the page shows the message without the file:line:col prefix
                if msg not in out:
                    failures.append(f"{rel}: the compiler no longer says: {msg}\n  it says: {out.strip()}")
            if not expected.get(rel):
                failures.append(f"{rel}: no page shows its message")
        elif r.returncode != 0:
            failures.append(f"{rel} {' '.join(flags)}: deox check failed:\n  {out.strip()}")
        elif rel.startswith("htdocs/") and (not flags or rel.endswith("_wasi.dx")):
            r = subprocess.run([deox, "fmt", "-l", f], cwd=ROOT, capture_output=True, text=True)
            if r.returncode != 0 or r.stdout.strip():
                failures.append(f"{rel}: not in the style of deox fmt; run deox fmt {rel}")

    more, ran = first_programs(deox)
    failures += more

    for f in failures:
        print("FAIL", f)
    print(f"{count} excerpts, {len(targets)} checks, {ran} programs run, {len(failures)} failures")
    sys.exit(1 if failures else 0)


if __name__ == "__main__":
    main()
