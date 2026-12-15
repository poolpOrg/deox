#!/usr/bin/env python3
"""Build the website: render the repository into htdocs/.

    python3 htdocs/build.py            (from the repository's root)
    python3 htdocs/build.py --clean    remove what a build wrote

The hand-written pages link to the rest of the repository, and this
writes those targets beside them, in the site's own look, so that no
link leaves for GitHub for what the repository holds:

  SPEC.html, SYNTAX.html, README.html, docs/, bench/RESULTS.html, ...
      every Markdown file reached from the seeds, rendered; and every
      file or directory those pages link to: a .dx file as highlighted
      source, another file as text, a directory as its README or as a
      listing.
  std/            the standard library's reference, `deox doc -html`,
                  dressed as the site.
  examples/       each example's page, its source as it is (so the
                  playground can load it), and index.json, the list the
                  playground offers: the examples, the home page's
                  snippets, and the programs the docs show, whose
                  blocks get a button that opens them there.
  install.sh      a copy of the installer.

Every output is rewritten on each run, and none is committed:
htdocs/.gitignore keeps only the sources, and .github/workflows/site.yml
builds the site from main and publishes it on the branch `site`
(`scripts/test.sh ci-job prose` runs this, and fails when it errors or
touches a source). The compiler is $DEOX,
else ./deox, else `deox` on PATH; only the standard library is read, no
C compiler runs, and the output is the same on every machine: the
library is documented for linux/amd64 whatever this one is.
The renderer covers the Markdown these files use: ATX headings with
GitHub's anchors, paragraphs, fenced and indented code, lists, tables,
block quotes, and the inline forms.
"""
import html
import importlib.util
import json
import os
import re
import shutil
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
HTDOCS = os.path.join(ROOT, "htdocs")
GITHUB = "https://github.com/poolpOrg/deox"

# The hand-written site, which a build never touches and .gitignore keeps.
SOURCES = {"README.md", "build.py", "check.py", "live.py", "index.html", "personas.html",
           "security.html", "performance.html", "targets.html",
           "compare.html", "for-you.html",
           "playground.html", "playground.js", "presets.json", "data.json",
           "main.js", "style.css", "404.html", "CNAME", "assets", "snippets",
           ".gitignore"}

# What an example draws, shown on its own page above its source: the
# image under htdocs/, its size, what it shows, and how it was made.
EXAMPLE_IMAGES = {
    "examples/ray.dx": ("assets/ray.webp", 1920, 1080,
                        "A field of small coloured spheres, matte, metal and glass, on a grey plane under a pale sky; in the middle a large mirror-like metal sphere reflecting the field, with a clear glass one and a brown matte one behind it; spheres off the focal plane, near and far, are blurred by the lens's depth of field.",
                        "This program's own output, 1920 by 1080 at 128 samples a pixel: "
                        "<code>DEOX_WORKERS=4 ray 1920 1080 128 &gt; ray.ppm</code>, converted to WebP."),
}

# Where the rendering starts; a directory means every Markdown and .dx file
# under it. Links reach the rest.
SEEDS = ["README.md", "SPEC.md", "SYNTAX.md", "CONTRIBUTING.md", "LICENSE", "docs", "examples",
         "bench/RESULTS.md", "editors"]

NAV = [("index.html#features", "Features"), ("personas.html", "Who for"),
       ("playground.html", "Playground"),
       ("security.html", "Security"), ("performance.html", "Performance"),
       ("targets.html", "Targets"), ("compare.html", "Compare"),
       ("docs/README.html", "Docs"), ("std/index.html", "Std")]

MAX_TEXT = 1 << 20  # a file larger than this is copied, not shown


def compiler():
    for c in (os.environ.get("DEOX"), os.path.join(ROOT, "deox"), shutil.which("deox")):
        if c and os.path.exists(c):
            return c
    sys.exit("build.py: no deox compiler: build one with `go build -o deox ./cmd/deox`")


def run(args, **kw):
    r = subprocess.run(args, cwd=ROOT, capture_output=True, text=True, **kw)
    if r.returncode != 0:
        sys.exit(f"build.py: {' '.join(args)} failed:\n{r.stdout}{r.stderr}")
    return r.stdout


def esc(s):
    return html.escape(s, quote=True)


# ---------- the site's chrome around a generated page ----------

def page(title, body, depth, current=None, description=""):
    rel = "../" * depth
    nav = "".join(
        f'    <a href="{rel}{href}"{" aria-current=\"page\"" if name == current else ""}>{name}</a>\n'
        for href, name in NAV)
    desc = f'<meta name="description" content="{esc(description)}">\n' if description else ""
    return f"""<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{esc(title)}</title>
{desc}<meta name="theme-color" content="#f4f1ea">
<link rel="icon" href="{rel}assets/logo.svg" type="image/svg+xml">
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link href="https://fonts.googleapis.com/css2?family=Pixelify+Sans:wght@400;600&family=IBM+Plex+Mono:ital,wght@0,400;0,600;1,400&display=swap" rel="stylesheet">
<link rel="stylesheet" href="{rel}style.css">
</head>
<body>
<div class="wip-banner" role="alert">Work in progress: do not use.</div>

<header class="topbar">
  <a class="brand" href="{rel}index.html"><img src="{rel}assets/logo.svg" alt="" width="28" height="28"><span>deox</span></a>
  <nav aria-label="Main">
{nav}    <a href="{GITHUB}" class="nav-gh">GitHub</a>
  </nav>
</header>

<div class="doc">
{body}
</div>

<footer class="footer">
  <p class="continue">deox</p>
  <p>deox · ISC license · © 2026 Gilles Chehade</p>
</footer>

<script src="{rel}main.js" defer></script>
</body>
</html>
"""


def crumbs(path, depth):
    """A breadcrumb from the home page to a repository path."""
    rel = "../" * depth
    parts = path.split("/")
    out = [f'<a href="{rel}index.html">deox</a>']
    out += [esc(p) for p in parts[:-1]]
    out.append(f"<b>{esc(parts[-1])}</b>")
    return '<nav class="crumbs">' + " › ".join(out) + "</nav>"


# ---------- Markdown ----------

FENCE = re.compile(r"^(\s*)(`{3,})\s*(\S*)(.*)$")
# The words after a fence's language that tie the block to a program
# (internal/tutorial): the whole file, a run of its lines, or a file that
# must not check.
TIED = re.compile(r"\b(file|part|fails)=(\S+\.dx)\b")
# An exercise of the course (docs/course.md): the block is its starter,
# and the playground opens the starter with the exercise's tests.
EXERCISE = re.compile(r"\bexercise=(\S+)")
HEAD = re.compile(r"^(#{1,6})\s+(.*?)\s*#*\s*$")
LIST = re.compile(r"^(\s*)([-*+]|\d+[.)])\s+(.*)$")
TABLE_SEP = re.compile(r"^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$")
HR = re.compile(r"^\s*([-*_])(\s*\1){2,}\s*$")
# A line that is one HTML comment, such as the markers of a generated
# list (internal/lists), is left out of the page.
COMMENT = re.compile(r"^\s*<!--.*-->\s*$")
CODE_SPAN = re.compile(r"(`+)(.+?)\1", re.S)
SLUG_DROP = re.compile(r"[^\w\- ]")


def slug(text, taken):
    """GitHub's anchor for a heading, so that links written for GitHub
    still land: lower case, punctuation dropped, spaces to hyphens, a
    counter when the same heading comes again."""
    s = SLUG_DROP.sub("", text.lower()).replace(" ", "-")
    base, n = s, 1
    while s in taken:
        s = f"{base}-{n}"
        n += 1
    taken.add(s)
    return s


class Markdown:
    def __init__(self, site, srcdir, outdir):
        self.site, self.srcdir, self.outdir = site, srcdir, outdir
        self.ids = set()
        self.title = None

    def render(self, text):
        return self.blocks(text.replace("\r\n", "\n").split("\n"))

    def starts_block(self, lines, i):
        line = lines[i]
        if FENCE.match(line) or HEAD.match(line) or LIST.match(line) or HR.match(line) or COMMENT.match(line):
            return True
        if line.lstrip().startswith(">"):
            return True
        return "|" in line and i + 1 < len(lines) and "|" in lines[i + 1] and TABLE_SEP.match(lines[i + 1])

    def blocks(self, lines):
        out, i, n = [], 0, len(lines)
        while i < n:
            line = lines[i]
            if not line.strip() or COMMENT.match(line):
                i += 1
                continue
            m = FENCE.match(line)
            if m:
                indent, fence, lang, info = m.groups()
                body, i = [], i + 1
                while i < n and not re.match(r"^\s*" + re.escape(fence) + r"\s*$", lines[i]):
                    body.append(lines[i][len(indent):] if lines[i].startswith(indent) else lines[i])
                    i += 1
                i += 1
                out.append(self.code(body, lang) + self.run_button(lang, info))
                continue
            m = HEAD.match(line)
            if m:
                out.append(self.heading(len(m.group(1)), m.group(2)))
                i += 1
                continue
            if HR.match(line):
                out.append("<hr>")
                i += 1
                continue
            if line.lstrip().startswith(">"):
                body = []
                while i < n and lines[i].lstrip().startswith(">"):
                    body.append(re.sub(r"^\s*> ?", "", lines[i]))
                    i += 1
                out.append("<blockquote>\n" + self.blocks(body) + "\n</blockquote>")
                continue
            if "|" in line and i + 1 < n and "|" in lines[i + 1] and TABLE_SEP.match(lines[i + 1]):
                rows = []
                while i < n and lines[i].strip() and "|" in lines[i]:
                    rows.append(lines[i])
                    i += 1
                out.append(self.table(rows))
                continue
            m = LIST.match(line)
            if m:
                ordered = m.group(2)[0].isdigit()
                items = []
                while i < n:
                    m = LIST.match(lines[i])
                    if not m or m.group(2)[0].isdigit() != ordered:
                        break
                    width = len(m.group(1)) + len(m.group(2)) + 1
                    item, i = [m.group(3)], i + 1
                    while i < n:
                        l = lines[i]
                        if not l.strip():
                            j = i
                            while j < n and not lines[j].strip():
                                j += 1
                            if j < n and lines[j].startswith(" " * width):
                                item.extend([""] * (j - i))
                                i = j
                                continue
                            break
                        if LIST.match(l) and len(l) - len(l.lstrip()) < width:
                            break
                        lead = len(l) - len(l.lstrip())
                        if lead >= 2:
                            item.append(l[min(lead, width):])
                        elif item[-1].strip():
                            item.append(l.strip())  # a wrapped line, not indented
                        else:
                            break
                        i += 1
                    items.append(item)
                out.append(self.list(items, ordered))
                continue
            if line.startswith("    "):
                body = []
                while i < n and (lines[i].startswith("    ") or not lines[i].strip()):
                    body.append(lines[i][4:])
                    i += 1
                while body and not body[-1].strip():
                    body.pop()
                out.append(self.code(body, ""))
                continue
            para, i = [line.strip()], i + 1
            while i < n and lines[i].strip() and not self.starts_block(lines, i):
                para.append(lines[i].strip())
                i += 1
            out.append("<p>" + self.inline("\n".join(para)) + "</p>")
        return "\n".join(out)

    def code(self, body, lang):
        attr = ' data-lang="dx"' if lang in ("dx", "deox", "deox") else ""
        return f'<pre class="code"{attr}>' + html.escape("\n".join(body), quote=False) + "</pre>"

    def run_button(self, lang, info):
        """A button under a block tied to a program the playground offers,
        which opens that program there."""
        e = EXERCISE.search(info) if lang == "dx" else None
        if e:
            entry = self.site.exercises.get(os.path.normpath(os.path.join(self.srcdir, e.group(1))))
            if not entry or not entry["wasm"]:
                return ""
            href = os.path.relpath("playground.html", self.outdir or ".") + "?example=" + entry["file"]
            return f'\n<p class="actions run"><a class="btn btn-small" href="{esc(href)}">Do this exercise in the playground</a></p>'
        m = TIED.search(info) if lang == "dx" else None
        if not m:
            return ""
        path = os.path.normpath(os.path.join(self.srcdir, m.group(2)))
        entry = self.site.programs.get(path)
        if not entry or not entry["wasm"]:
            return ""
        label = {"file": "Run in the playground", "part": "Run the whole program in the playground",
                 "fails": "See the error in the playground"}[m.group(1)]
        href = os.path.relpath("playground.html", self.outdir or ".") + "?example=" + path
        return f'\n<p class="actions run"><a class="btn btn-small" href="{esc(href)}">{label}</a></p>'

    def heading(self, level, text):
        inner = self.inline(text)
        plain = html.unescape(re.sub(r"<[^>]+>", "", inner))
        if level == 1 and self.title is None:
            self.title = plain
        id = slug(plain, self.ids)
        return f'<h{level} id="{esc(id)}"><a href="#{esc(id)}">{inner}</a></h{level}>'

    def list(self, items, ordered):
        tag = "ol" if ordered else "ul"
        out = [f"<{tag}>"]
        for item in items:
            if any(not l.strip() for l in item) or any(self.starts_block(item, k) for k in range(len(item))):
                out.append("<li>\n" + self.blocks(item) + "\n</li>")
            else:
                out.append("<li>" + self.inline("\n".join(item)) + "</li>")
        out.append(f"</{tag}>")
        return "\n".join(out)

    def table(self, rows):
        def cells(r):
            r = r.strip()
            if r.startswith("|"):
                r = r[1:]
            if r.endswith("|") and not r.endswith("\\|"):
                r = r[:-1]
            return [c.strip().replace("\\|", "|") for c in re.split(r"(?<!\\)\|", r)]

        head = cells(rows[0])
        aligns = []
        for c in cells(rows[1]):
            left, right = c.startswith(":"), c.endswith(":")
            aligns.append("center" if left and right else "right" if right else "left" if left else "")
        aligns += [""] * (len(head) - len(aligns))

        def tr(cs, tag):
            cs = cs + [""] * (len(head) - len(cs))
            tds = []
            for c, a in zip(cs, aligns):
                style = f' style="text-align:{a}"' if a else ""
                tds.append(f"<{tag}{style}>{self.inline(c)}</{tag}>")
            return "<tr>" + "".join(tds) + "</tr>"

        body = "\n".join(tr(cells(r), "td") for r in rows[2:])
        return "<table>\n<thead>\n" + tr(head, "th") + "\n</thead>\n<tbody>\n" + body + "\n</tbody>\n</table>"

    def inline(self, s):
        parts, pos = [], 0
        for m in CODE_SPAN.finditer(s):
            parts.append(self.text(s[pos:m.start()]))
            c = m.group(2)
            if len(c) > 2 and c[0] == " " and c[-1] == " " and c.strip():
                c = c[1:-1]
            parts.append("<code>" + html.escape(c, quote=False) + "</code>")
            pos = m.end()
        parts.append(self.text(s[pos:]))
        return "".join(parts)

    def text(self, s):
        s = html.escape(s, quote=False)
        s = re.sub(r"\\(&lt;|&gt;|&amp;|[\\`*_{}\[\]()#+\-.!|~])",
                   lambda m: m.group(1) if m.group(1).startswith("&") else f"&#{ord(m.group(1))};", s)
        s = re.sub(r"\*\*(?=\S)(.+?)(?<=\S)\*\*", r"<strong>\1</strong>", s)
        s = re.sub(r"(?<!\w)__(?=\S)(.+?)(?<=\S)__(?!\w)", r"<strong>\1</strong>", s)
        s = re.sub(r"(?<![\w*])\*(?=[^\s*])(.+?)(?<=[^\s*])\*(?![\w*])", r"<em>\1</em>", s)
        s = re.sub(r"(?<!\w)_(?=[^\s_])(.+?)(?<=[^\s_])_(?!\w)", r"<em>\1</em>", s)
        s = re.sub(r"&lt;(https?://[^\s&]+)&gt;", lambda m: f'<a href="{m.group(1)}">{m.group(1)}</a>', s)
        s = re.sub(r"!\[([^\]]*)\]\(([^)\s]+)\)",
                   lambda m: f'<img src="{self.href(m.group(2))}" alt="{m.group(1)}">', s)
        s = re.sub(r"\[((?:[^\[\]]|\[[^\]]*\])+)\]\(([^)\s]+)(?:\s+&quot;[^&]*&quot;)?\)",
                   lambda m: f'<a href="{self.href(m.group(2))}">{m.group(1)}</a>', s)
        s = re.sub(r"(?<![=\"\w/>])(https?://[^\s<)]*[^\s<).,;:!?\]])", r'<a href="\1">\1</a>', s)
        return s

    def href(self, dest):
        """The address a link reaches: a page of this site for anything in
        the repository, which is then queued to be rendered."""
        dest = html.unescape(dest)
        m = re.match(re.escape(GITHUB) + r"/(?:blob|tree)/[^/]+/([^#?]*)(#.*)?$", dest)
        if m:
            path, frag = m.group(1).rstrip("/"), m.group(2) or ""
            return esc(self.site.link(path, frag, self.outdir))
        if dest.startswith("#") or re.match(r"^[a-zA-Z][a-zA-Z0-9+.-]*:", dest):
            return esc(dest)
        path, _, frag = dest.partition("#")
        if path == "":
            return esc(dest)
        target = os.path.normpath(os.path.join(self.srcdir, path))
        if target == ".":
            target = ""
        return esc(self.site.link(target, "#" + frag if frag else "", self.outdir))


# ---------- the site ----------

class Site:
    def __init__(self, deox):
        self.deox = deox
        self.queue = []
        self.done = set()
        self.warnings = []
        self.programs = {}  # examples/index.json's entries by repository path
        self.exercises = {}  # its exercises' entries by their directory

    def out_path(self, path):
        """Where a repository path is rendered, relative to htdocs/."""
        if path == "":
            return "README.html"
        if path.startswith("htdocs/"):
            return path[len("htdocs/"):]
        if path == "std" or path.startswith("std/"):
            rest = path[len("std/"):] if path != "std" else ""
            return "std/index.html" if rest == "" else "std/" + rest.replace("/", ".") + ".html"
        full = os.path.join(ROOT, path)
        if os.path.isdir(full):
            if os.path.exists(os.path.join(full, "README.md")):
                return os.path.join(path, "README.html")
            return os.path.join(path, "index.html")
        if path.endswith(".md"):
            return path[:-3] + ".html"
        return path + ".html"

    def link(self, path, frag, from_dir):
        """The href from a page in from_dir (relative to htdocs/) to a
        repository path, queued for rendering when it is not yet."""
        full = os.path.join(ROOT, path)
        if path.startswith("..") or not os.path.exists(full):
            self.warnings.append(f"a link to {path or '.'} which does not exist")
            return f"{GITHUB}/blob/main/{path}{frag}"
        out = self.out_path(path)
        if path.startswith("std") and not os.path.exists(os.path.join(HTDOCS, out)):
            self.warnings.append(f"a link to {path}, which has no page under std/")
            out = "std/index.html"
        elif not path.startswith("htdocs/") and not path.startswith("std"):
            self.add(path)
        return os.path.relpath(out, from_dir or ".") + frag

    def add(self, path):
        if path in self.done or path in self.queue:
            return
        self.queue.append(path)

    def render_all(self):
        while self.queue:
            path = self.queue.pop(0)
            self.done.add(path)
            self.render(path)

    def write(self, out, content):
        full = os.path.join(HTDOCS, out)
        os.makedirs(os.path.dirname(full), exist_ok=True)
        with open(full, "w", encoding="utf-8") as f:
            f.write(content)

    def render(self, path):
        full = os.path.join(ROOT, path)
        out = self.out_path(path)
        outdir = os.path.dirname(out)
        depth = out.count("/")
        if os.path.isdir(full):
            if os.path.exists(os.path.join(full, "README.md")):
                self.add(os.path.join(path, "README.md"))
            else:
                self.write(out, self.listing(path, outdir, depth))
            return
        if path.endswith(".md"):
            md = Markdown(self, os.path.dirname(path), outdir)
            with open(full, encoding="utf-8") as f:
                body = md.render(f.read())
            title = md.title or os.path.basename(path)
            content = crumbs(path, depth) + "\n<main>\n" + body + "\n</main>"
            self.write(out, page(f"{title} · deox", content, depth, current=self.section(path)))
            return
        # Any other file the pages link to: shown as text when it is text,
        # copied as it is otherwise. A .dx file is also copied, so that
        # the playground and curl can take the source itself.
        size = os.path.getsize(full)
        text = None
        if size <= MAX_TEXT:
            try:
                with open(full, encoding="utf-8") as f:
                    text = f.read()
            except UnicodeDecodeError:
                text = None
        if text is None:
            self.copy(path, path)
            self.write(out, page(f"{path} · deox", crumbs(path, depth) + f'\n<main>\n<p><a href="{esc(os.path.basename(path))}">{esc(path)}</a>, {size} bytes.</p>\n</main>', depth))
            return
        if path.endswith(".dx"):
            self.copy(path, path)
        attr = ' data-lang="dx"' if path.endswith(".dx") else ""
        actions = ""
        entry = self.programs.get(path)
        if path.endswith(".dx") and (path.startswith("examples/") or entry and entry["wasm"]):
            rel = "../" * depth
            actions = (f'<p class="actions"><a class="btn btn-primary" href="{rel}playground.html?example={esc(path)}">Run in the playground</a> '
                       f'<a class="btn" href="{esc(os.path.basename(path))}" download>Download</a></p>\n')
        shot = ""
        if path in EXAMPLE_IMAGES:
            src, width, height, alt, caption = EXAMPLE_IMAGES[path]
            if not os.path.exists(os.path.join(HTDOCS, src)):
                self.warnings.append(f"{path}'s image, htdocs/{src}, does not exist")
            shot = (f'<figure class="shot"><img src="{"../" * depth}{esc(src)}" width="{width}" height="{height}" '
                    f'loading="lazy" decoding="async" alt="{esc(alt)}"><figcaption>{caption}</figcaption></figure>\n')
        content = (crumbs(path, depth) + "\n<main>\n" + actions + shot + f'<pre class="code source"{attr}>'
                   + html.escape(text, quote=False) + "</pre>\n</main>")
        self.write(out, page(f"{path} · deox", content, depth, current=self.section(path)))

    def section(self, path):
        return "Docs" if path.endswith(".md") else None

    def copy(self, path, out):
        full = os.path.join(HTDOCS, out)
        os.makedirs(os.path.dirname(full), exist_ok=True)
        shutil.copyfile(os.path.join(ROOT, path), full)

    def listing(self, path, outdir, depth):
        """A directory with no README: its files, each linked to its page,
        a .dx file with its first comment as its description."""
        rows = []
        for name in sorted(os.listdir(os.path.join(ROOT, path))):
            if name.startswith(".") or name == "__pycache__":
                continue
            child = os.path.join(path, name) if path else name
            full = os.path.join(ROOT, child)
            desc = ""
            if name.endswith(".dx"):
                desc = first_comment(full)
            href = self.link(child, "", outdir)
            label = name + "/" if os.path.isdir(full) else name
            rows.append(f'<li><a href="{esc(href)}">{esc(label)}</a>' + (f"<span>{esc(desc)}</span>" if desc else "") + "</li>")
        body = crumbs(path + "/", depth) + "\n<main>\n<h1>" + esc(path) + '/</h1>\n<ul class="files">\n' + "\n".join(rows) + "\n</ul>\n</main>"
        return page(f"{path}/ · deox", body, depth)


def first_comment(full):
    """The description of a program: the first sentence of the comment
    it opens with, without the "name:" the examples start with."""
    lines = []
    with open(full, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line.startswith("//"):
                lines.append(line.lstrip("/").strip())
            elif line or lines:
                break
    text = re.sub(r"^[\w.-]+:\s*", "", " ".join(lines))
    m = re.match(r'Snippets for the "([^"]+)" section', text)
    if m:
        return m.group(1)
    m = re.match(r"(.*?[.!?])(\s|$)", text)
    text = m.group(1) if m else text
    return text[0].upper() + text[1:] if text else ""


def build_std(deox):
    """The standard library's reference, as `deox doc -html` writes it,
    with the site's chrome in place of its own style."""
    out = os.path.join(HTDOCS, "std")
    shutil.rmtree(out, ignore_errors=True)
    run([deox, "doc", "-html", "-target", "linux/amd64", "-o", out, "std"])
    n = 0
    for name in os.listdir(out):
        if not name.endswith(".html"):
            continue
        with open(os.path.join(out, name), encoding="utf-8") as f:
            src = f.read()
        title = re.search(r"<title>(.*?)</title>", src, re.S).group(1)
        body = re.search(r"<body>\s*(.*)</body>", src, re.S).group(1)
        if name == "index.html":
            title, body = "Standard library", body.replace("<h1>Packages</h1>", "<h1>Standard library</h1>", 1)
        with open(os.path.join(out, name), "w", encoding="utf-8") as f:
            f.write(page(f"{html.unescape(title)} · deox std", body, 1, current="Std"))
        n += 1
    return n


def presets():
    """presets.json: what the playground runs each example with, its
    shared files folded in."""
    with open(os.path.join(HTDOCS, "presets.json"), encoding="utf-8") as f:
        data = json.load(f)
    shared = data.get("shared", {})
    out = {}
    for path, p in data.items():
        if path in ("_", "shared", "first"):
            continue
        files = {name: shared[name] for name in p.get("use", [])}
        files.update(p.get("files", {}))
        preset = {"args": p.get("args", ""), "files": files}
        if "stdin" in p:
            preset["stdin"] = p["stdin"]
        if p.get("browser") is False:
            preset["browser"] = False
            preset["why"] = p.get("why", "")
        out[path] = preset
    return out


def first_programs():
    """presets.json's "first": the programs the playground's menu opens
    with, in order, each with the title the menu shows."""
    with open(os.path.join(HTDOCS, "presets.json"), encoding="utf-8") as f:
        return {p["file"]: (n, p["title"]) for n, p in enumerate(json.load(f).get("first", []), 1)}


def doc_programs():
    """The programs the docs show, whole or in part, by the words on their
    fences (internal/tutorial): each with its page's title and the
    arguments its first output block runs it with, and whether it is
    shown failing to check. A file in a package directory of its own is
    left out: the playground takes one file."""
    progs = {}
    args = {}
    for dirpath, dirs, files in os.walk(os.path.join(ROOT, "docs")):
        dirs.sort()
        for f in sorted(files):
            if not f.endswith(".md"):
                continue
            title = f[:-3]
            with open(os.path.join(dirpath, f), encoding="utf-8") as fh:
                for line in fh:
                    h = HEAD.match(line)
                    if h and len(h.group(1)) == 1 and title == f[:-3]:
                        title = re.sub(r"[`*_]", "", h.group(2))
                    m = FENCE.match(line)
                    if not m or m.group(3) not in ("dx", "text"):
                        continue
                    info = m.group(4)
                    if m.group(3) == "text":
                        o = re.search(r"\boutput=(\S+)", info)
                        a = re.search(r"\bargs=(\S+)", info)
                        if o and a:
                            args.setdefault(os.path.normpath(os.path.relpath(os.path.join(dirpath, o.group(1)), ROOT)), a.group(1))
                        continue
                    t = TIED.search(info)
                    if not t:
                        continue
                    path = os.path.normpath(os.path.relpath(os.path.join(dirpath, t.group(2)), ROOT))
                    if os.path.basename(os.path.dirname(path)) != "code":
                        continue
                    p = progs.setdefault(path, {"title": title, "fails": False})
                    p["fails"] = p["fails"] or t.group(1) == "fails"
    for path, p in progs.items():
        p["args"] = args.get(path, "")
    return progs


def doc_exercises():
    """The exercises the course's pages show (exercise= on a dx fence,
    internal/tutorial): each directory with its page's title, its starter
    and its tests, as repository paths."""
    out = {}
    for dirpath, dirs, files in os.walk(os.path.join(ROOT, "docs")):
        dirs.sort()
        for f in sorted(files):
            if not f.endswith(".md"):
                continue
            title = None
            with open(os.path.join(dirpath, f), encoding="utf-8") as fh:
                for line in fh:
                    h = HEAD.match(line)
                    if h and len(h.group(1)) == 1 and title is None:
                        title = re.sub(r"[`*_]", "", h.group(2))
                    m = FENCE.match(line)
                    if not m or m.group(3) != "dx":
                        continue
                    e = EXERCISE.search(m.group(4))
                    if not e:
                        continue
                    d = os.path.normpath(os.path.relpath(os.path.join(dirpath, e.group(1)), ROOT))
                    names = sorted(n for n in os.listdir(os.path.join(ROOT, d)) if n.endswith(".dx"))
                    starters = [os.path.join(d, n) for n in names if not n.endswith("_test.dx")]
                    tests = [os.path.join(d, n) for n in names if n.endswith("_test.dx")]
                    if len(starters) == 1 and tests:
                        out[d] = {"title": title or f[:-3], "file": starters[0], "tests": tests}
    return out


def page_programs():
    """The page programs of examples/ (docs/playground-pages.md): each
    directory with a _wasi.dx file, by its path, with its files but the
    tests, the one named after the directory first, or else its first
    _wasi.dx. The playground opens such a program as a whole, a tab a
    file, and runs it in a frame."""
    out = {}
    for name in sorted(os.listdir(os.path.join(ROOT, "examples"))):
        d = os.path.join("examples", name)
        if not os.path.isdir(os.path.join(ROOT, d)):
            continue
        dx = sorted(n for n in os.listdir(os.path.join(ROOT, d)) if n.endswith(".dx") and not n.endswith("_test.dx"))
        wasi = [n for n in dx if n.endswith("_wasi.dx")]
        if not wasi:
            continue
        main = name + ".dx" if name + ".dx" in dx else wasi[0]
        out[d] = [os.path.join(d, n) for n in [main] + [n for n in dx if n != main]]
    return out


def wasm_checks(site, paths):
    """{path: whether `deox check -target wasi/wasm32 path` passes}, the
    checks run side by side: one at a time they were 19 of build.py's
    20 seconds (214 of them, 15 December). As many at once as
    $GOMAXPROCS, which the lanes set to cap a local run, else the CPUs."""
    def one(path):
        r = subprocess.run([site.deox, "check", "-target", "wasi/wasm32", path], cwd=ROOT, capture_output=True, text=True)
        return r.returncode == 0
    workers = int(os.environ.get("GOMAXPROCS") or 0) or os.cpu_count() or 4
    with ThreadPoolExecutor(max_workers=workers) as pool:
        return dict(zip(paths, pool.map(one, paths)))


def build_examples(site):
    """examples/index.json: what the playground offers, whether each
    program builds for the browser (wasi/wasm32), and its preset."""
    given = presets()
    first = first_programs()
    pages = page_programs()
    files = sorted(os.listdir(os.path.join(ROOT, "examples")))
    programs = []
    for name in files:
        if name.endswith(".dx"):
            programs.append(os.path.join("examples", name))
        elif os.path.join("examples", name) in pages:
            continue
        elif os.path.isdir(os.path.join(ROOT, "examples", name)):
            for sub in sorted(os.listdir(os.path.join(ROOT, "examples", name))):
                if sub.endswith(".dx"):
                    programs.append(os.path.join("examples", name, sub))
    programs += [os.path.join("htdocs/snippets", n) for n in sorted(os.listdir(os.path.join(HTDOCS, "snippets")))
                 if n.endswith(".dx") and not n.endswith("_refused.dx")]
    docs = doc_programs()
    programs += list(docs)
    exercises = doc_exercises()
    wasm = wasm_checks(site, programs + list(pages) + list(exercises))
    index = []
    for path in programs:
        name = os.path.basename(path)[:-3]
        file = path[len("htdocs/"):] if path.startswith("htdocs/") else path
        entry = {"name": name, "file": file, "title": first_comment(os.path.join(ROOT, path)),
                 "wasm": wasm[path], "kind": "snippet" if path.startswith("htdocs/") else "example"}
        if path in docs:
            d = docs[path]
            entry.update(title=d["title"], kind="doc")
            if d["args"]:
                entry["preset"] = {"args": d["args"], "files": {}}
            if d["fails"]:
                # Shown failing to check: the playground prints the same
                # error, which is the point of the block.
                entry.update(wasm=True, fails=True)
        if path in first:
            # One of the programs the menu opens with: its place there,
            # and the title it has there.
            entry["first"], entry["title"] = first.pop(path)
        if path in given:
            entry["preset"] = given.pop(path)
            if entry["preset"].get("browser") is False:
                # `deox check` passes, and `deox web` would not: what the
                # program links, or asks of the system, the browser has not.
                entry["wasm"] = False
                entry["why"] = entry["preset"].pop("why")
                del entry["preset"]["browser"]
        index.append(entry)
        site.programs[path] = entry
        if not path.startswith("htdocs/"):
            site.add(path)
    for d, members in pages.items():
        # A page program is built as a package (deox web DIR) and sent
        # whole: its entry is the directory, and each of its files
        # opens it, at that file's tab.
        entry = {"name": os.path.basename(d), "file": d, "files": members, "title": first_comment(os.path.join(ROOT, members[0])),
                 "wasm": wasm[d], "kind": "page"}
        if d in first:
            entry["first"], entry["title"] = first.pop(d)
        if d in given:
            entry["preset"] = given.pop(d)
        index.append(entry)
        site.programs[d] = entry
        for path in members:
            site.programs[path] = entry
            site.add(path)
    for d, ex in exercises.items():
        # An exercise is built with its tests (deox web -test): what the
        # browser must take is the package, starter and tests together.
        entry = {"name": os.path.basename(d), "file": ex["file"], "tests": ex["tests"], "title": ex["title"],
                 "wasm": wasm[d], "kind": "exercise"}
        index.append(entry)
        site.programs[ex["file"]] = entry
        site.exercises[d] = entry
        for path in [ex["file"]] + ex["tests"]:
            site.add(path)
    for path in list(given) + list(first):
        site.warnings.append(f"presets.json names {path}, which is not an example")
    site.write("examples/index.json", json.dumps(index, indent=1) + "\n")
    return index


def remove_generated():
    for name in os.listdir(HTDOCS):
        if name in SOURCES:
            continue
        full = os.path.join(HTDOCS, name)
        if os.path.isdir(full):
            shutil.rmtree(full)
        else:
            os.remove(full)


def main():
    remove_generated()
    if "--clean" in sys.argv:
        return
    deox = compiler()
    packages = build_std(deox)
    site = Site(deox)
    for seed in SEEDS:
        full = os.path.join(ROOT, seed)
        if os.path.isdir(full):
            site.add(seed)
            for dirpath, dirs, files in os.walk(full):
                dirs[:] = sorted(d for d in dirs if not d.startswith(".") and d != "node_modules" and d != "__pycache__")
                for f in sorted(files):
                    if f.endswith(".md") or f.endswith(".dx"):
                        site.add(os.path.relpath(os.path.join(dirpath, f), ROOT))
        else:
            site.add(seed)
    examples = build_examples(site)
    site.render_all()
    shutil.copyfile(os.path.join(ROOT, "install.sh"), os.path.join(HTDOCS, "install.sh"))
    # The commit the site was built from, for what checks the live site
    # against main (live.py); a tree that is no checkout has none.
    rev = subprocess.run(["git", "-C", ROOT, "rev-parse", "HEAD"], capture_output=True, text=True)
    if rev.returncode == 0 and re.fullmatch(r"[0-9a-f]{40,64}", rev.stdout.strip()):
        with open(os.path.join(HTDOCS, "revision.txt"), "w", encoding="utf-8") as fh:
            fh.write(rev.stdout.strip() + "\n")

    # What still points at GitHub for something the repository holds.
    left = []
    for dirpath, _, files in os.walk(HTDOCS):
        for f in files:
            if f.endswith(".html"):
                with open(os.path.join(dirpath, f), encoding="utf-8") as fh:
                    for m in re.finditer(re.escape(GITHUB) + r"/(?:blob|tree)/[^\"'\s)]*", fh.read()):
                        left.append(f"{os.path.relpath(os.path.join(dirpath, f), HTDOCS)}: {m.group(0)}")
    # The code the hand-written pages show is still in the files they
    # took it from (check.py, which this file sits beside).
    spec = importlib.util.spec_from_file_location("check", os.path.join(HTDOCS, "check.py"))
    check = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(check)
    drifted = check.excerpts()[0]
    for w in sorted(set(site.warnings)):
        print("WARN", w)
    for l in sorted(set(left)):
        print("LEFT", l)
    print(f"{packages} packages under std/, {len(site.done)} pages, {sum(e['wasm'] for e in examples)}/{len(examples)} programs build for the browser, "
          f"{len(set(site.warnings))} warnings, {len(set(left))} links left to GitHub")
    if drifted:
        sys.exit("build.py: the pages show code that is no longer in its file; update the page or the file:\n" + "\n".join(drifted))


if __name__ == "__main__":
    main()
