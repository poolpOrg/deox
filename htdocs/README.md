# deox.cc

The website of deox: a quiet 1-bit page with an early-90s feel and a
dark mode. Plain HTML, CSS and a little JavaScript, and a script that
renders the rest of the repository into it.

Hand-written, and committed:

- `index.html`: the home page.
- `personas.html`: who deox is for, persona by persona, with what
  matters to each job and a picker to find it.
- `security.html`: what safe code cannot do, and how each promise is
  kept.
- `performance.html`: the benchmarks, and what makes deox fast.
- `targets.html`: every target, and how each one is tested.
- `compare.html`: deox next to C, C++, Rust, Go, Zig, V, Nim, Python
  and Swift.
- `for-you.html`: a stub that sends an old link to a job on to its place
  on `personas.html`.
- `playground.html`, `playground.js`: write a program, run it in the
  page (see The playground, below). `presets.json`: what each example
  runs with there, its arguments, files and standard input; an example
  not in it runs with `selftest` when it has one. Its `first` list is
  the programs the menu opens with, in order. `data.json` is what
  the web snippet fetches from the page.
- `style.css`: the look (frames with a hard shadow, dithering, the pixel
  face for headings), in light and dark.
- `main.js`: the highlighter for the samples, the tabs, the copy buttons.
- `assets/`: the logo and the mascot. `snippets/`: the files the code
  on `personas.html` is taken from.
- `build.py`: writes the rest (below). `check.py` checks the code on the
  pages. `404.html`, `CNAME`.

Written by `build.py`, and not committed: `.gitignore` here keeps only
the hand-written files above, and the site is built from `main` when it
is published (below). `scripts/test.sh ci-job prose` runs the build and
fails when it errors or touches a hand-written file.

- `std/`: the reference of every package of the standard library,
  `deox doc -html`, dressed as the site.
- `SPEC.html`, `SYNTAX.html`, `README.html`, `CONTRIBUTING.html`,
  `docs/`, `bench/RESULTS.html`, `editors/`, and whatever those pages
  link to: the repository's Markdown rendered, a `.dx` file as
  highlighted source, another file as text, a directory as its README
  or as a listing. A page's address is its repository path with `.html`
  for `.md`, or appended (`examples/maze.dx.html`); its anchors are
  GitHub's, so a link written for GitHub lands on the same heading.
- `examples/`: each example's page and its source as it is, and
  `index.json`, the list the playground offers with whether each
  program builds for the browser. The list also holds the programs the
  tutorial and the reference show (a block tied to a file by
  `file=`, `part=` or `fails=`, as `internal/tutorial` reads them),
  and each such block gets a button that opens its program in the
  playground, with the arguments of its first `output=` block. An
  exercise of the course (an `exercise=` block) is in the list with
  its tests, and its button opens both.
- `install.sh`: a copy of the installer.

Nothing on the site links to GitHub for what the repository holds;
`build.py` prints every link that still does, and every link to a path
that does not exist.

## Building and looking at it

From the repository's root:

    go build -o deox ./cmd/deox
    python3 htdocs/build.py
    python3 -m http.server -d htdocs

then open http://localhost:8000. `build.py --clean` removes what a
build wrote.

Build again whenever the repository changes: the pages under `std/`,
`docs/` and `examples/` are only as current as the last run. There is
nothing to commit from a build.

## The playground

`playground.html` sends the program to `api/compile`, served by
[`cmd/deox-play`](../cmd/deox-play/main.go): a small Go service that
runs `deox web` on it and answers with the WebAssembly module, or with
the compiler's errors; `api/fmt` runs `deox fmt`, `api/host.js` is the
host that runs a module in the page. The module then runs in the
browser, with files in memory and no network, as `deox web` describes.
Without the service the pages work and the playground says it cannot
compile.

The menu opens with "Start here": the programs Go's playground offers,
written in deox, in its order (`presets.json`, `first`). Every other
program follows under "More examples", in the groups and the order the
list had: the course's exercises, `examples/`, the pages' snippets, and
the programs of the tutorial and the reference.

An exercise of the course ([docs/course.md](../docs/course.md)) opens
from the button under its block on the course's page, or from the
list. Its starter is in the editor and its tests are in tabs of their
own, read only, since they are what grades it. **Run the tests** sends
both to `api/test`, which runs `deox web -test` on them, and the page
runs each test in a fresh instance of the module with
`api/deox_test.js`, printing what `deox test` prints.

To try it locally, with a `deox` on `PATH` that can build for
wasi/wasm32 (clang with the wasm32 target and `wasm-ld`, a wasi-libc
sysroot in `$WASI_SYSROOT`, binaryen for programs with tasks):

    go run ./cmd/deox-play -htdocs htdocs

and open http://localhost:8484. On the server, nginx proxies `/api/`
to the service, which runs in a sandbox:
[`deploy/README.md`](../deploy/README.md).

## Publishing

[`.github/workflows/site.yml`](../.github/workflows/site.yml) builds
the site from `main` on every push to it and every quarter of an hour,
and commits the whole of `htdocs/` to the branch `site`. The server
pulls that branch on a timer and serves its `htdocs/` as it is, and
runs the playground's service
([`deploy/README.md`](../deploy/README.md)). GitHub Pages is off for
the repository; `CNAME` names deox.cc. `build.py`, `check.py`,
`live.py`, `presets.json` and this file are in the directory but are
not pages.

### Is the live site main's?

Three things stand between a commit on main and deox.cc: the build of
the site, the server's pull of the branch `site`, and the server's
rebuild of the playground's compiler. `live.py` asks the site what it
serves and says which of them is behind, and by how much:

    git fetch origin main site
    python3 -I htdocs/live.py

- **site build**: `build.py` writes the commit it builds from in
  `revision.txt`, so the head of the branch `site` says which commit of
  main it is. It must be main's head, or main's head must be younger
  than the grace (20 minutes).
- **server pull**: what deox.cc serves must be that head: its
  `revision.txt`, and the bytes of every file at the top of `htdocs/`
  and of forty below it, each compared with the blob the branch holds.
- **playground rebuild**: `/api/revision` states the commit the
  compiler was built from; it must be main's head, within the grace,
  and no build may have failed since.
- **playground probe**: the first program of `presets.json`'s `first`,
  compiled by the service and run under node with this tree's host,
  must print what is written there. It is the one compile the check
  asks for.
- **server disk**: `/api/health` states what is free on the server's
  disk, which a full build cache has filled twice and which the pull
  and the rebuild both need, what was free a day ago, and the weekly
  count of old kernels and `/var/log`; under 2 GiB, or losing enough a
  day to be under a build's 1 GiB within three days, it is stale
  ([`deploy/README.md`](../deploy/README.md), When the disk fills).
- **server deploy**: `/api/health` states the commit the updater, the
  sandbox and the units were installed from, by `deploy/setup.sh` or
  since by the self-update; `deploy/` there must be main's, unless the
  self-update is pinned, and a self-update that failed its checks is a
  failure.

A line starts with `ok`, `STALE`, `MISSING` (a site built before
`revision.txt`, a service built before `/api/revision` or before
`/api/health` said these), `FAIL` or
`CANNOT tell`; the status is 0 when all is current, 1 when something is
stale or missing, 2 when the site did not answer. It sends nothing but
GETs for pages and that one program, about seventy requests in a few
seconds, and needs python3, git, and node for the probe.

## Keeping the code honest

Every code sample on the hand-written pages is an excerpt of a file under
`snippets/` or `examples/`. Before changing a page that shows code, run
this from the repository's root:

    go build -o deox ./cmd/deox
    DEOX=./deox python3 htdocs/check.py

It runs `deox check` on every snippet, checks the snippets are formatted
as `deox fmt` would, checks that each excerpt still matches its file,
and checks that the examples shown as refused are still refused with the
message the page prints. A snippet named `*_wasi.dx` is checked for
`wasi/wasm32` alone, with the JavaScript module beside it.

The samples under "A taste" on `index.html` are excerpts too, of
`examples/` and `docs/tutorial/code/`: `data-parts` on a block says its
runs of lines, between blank lines, are each an excerpt, so a block can
show a few declarations of a longer file. `build.py` compares every
excerpt with its file on each build and fails on one that has drifted,
so a change to an example that a page shows fails the pull request that
makes it, in the `prose` job.

`check.py` also runs the programs `presets.json` lists under `first`,
which the playground's menu opens with, and holds each to the output
written there.

The hero's terminal on `index.html` and the benchmark figures on both
pages are copied by hand from `examples/` and `bench/RESULTS.md`; so
are the figures on `security.html` and `performance.html`. Update them
when those change.
