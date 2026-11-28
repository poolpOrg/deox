# deox.cc

The website of deoxlang: a quiet 1-bit page with an early-90s feel and a
dark mode. Plain HTML, CSS and a little JavaScript, and a script that
renders the rest of the repository into it.

Hand-written, and committed:

- `index.html`: the home page.
- `personas.html`: who deox is for, persona by persona.
- `playground.html`, `playground.js`: write a program, run it in the
  page (see Playground below). `presets.json`: what each example runs
  with there, its arguments, files and standard input; an example not
  in it runs with `selftest` when it has one. `data.json` is what the
  web snippet fetches from the page.
- `style.css`: the look (frames with a hard shadow, dithering, the pixel
  face for headings), in light and dark.
- `main.js`: the highlighter for the samples, the tabs, the copy buttons.
- `assets/`: the logo and the mascot. `snippets/`: the files the code
  on `personas.html` is taken from.
- `build.py`: writes the rest (below). `check.py` checks the code on the
  pages. `404.html`, `CNAME`.

Written by `build.py`, and committed with the rest, because the server
pulls the repository and serves `htdocs/` as it is. Run `build.py`
before committing a change to the pages, the examples, the
documentation or the standard library; `scripts/test.sh ci-job prose`
fails when `htdocs/` is not what the script writes from the tree.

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
  program builds for the browser.
- `install.sh`: a copy of the installer.

Nothing on the site links to GitHub for what the repository holds;
`build.py` prints every link that still does, and every link to a path
that does not exist.

## Building and looking at it

From the repository's root:

    go build -o deox ./cmd/deox
    python3 htdocs/build.py
    go run ./cmd/deox-play -htdocs htdocs

then open http://localhost:8484. `deox-play` serves the pages and
answers the playground; `python3 -m http.server -d htdocs` serves the
pages alone, with the playground unable to compile. `build.py --clean`
removes what a build wrote.

Build again whenever the repository changes, and commit the result:
the pages under `std/`, `docs/` and `examples/` are only as current as
the last run.

## Playground

`playground.html` sends the program to `api/compile`, served by
[`cmd/deox-play`](../cmd/deox-play/main.go): a small Go service that
runs `deox web` on it and answers with the WebAssembly module, or with
the compiler's errors; `api/fmt` runs `deox fmt`, `api/host.js` is the
host that runs a module in the page (`internal/cgen/runtime/deox_host.js`).
The module then runs in the browser, with files in memory and no
network, as `deox web` describes.

The service needs what `deox web` needs: a `deox`, clang with the wasm32
target and `wasm-ld`, a wasi-libc sysroot (`$WASI_SYSROOT`), and
binaryen for programs with tasks. It compiles what anyone sends it, with
clang, so run it as an unprivileged user in a container, with its
timeout and limits on (`-timeout`, `-max-source`, `-jobs`). Flags:

    deox-play -addr :8484 -deox deox -timeout 30s -max-source 65536 -jobs 2 -cache 128

In production the static site is served by nginx and `/api/` is
proxied to the service:

    location /api/ {
        proxy_pass http://127.0.0.1:8484;
        proxy_read_timeout 60s;
        client_max_body_size 1m;
    }

Without the service the pages work and the playground says it cannot
compile.

## Publishing

The server pulls the repository on a timer and serves `htdocs/` as it
is: a push to `main` with a fresh build publishes it. GitHub Pages is
off for the repository, and no workflow deploys it; `CNAME` names
deox.cc. `build.py`, `check.py`, `presets.json` and this file are in
the directory but are not pages. The playground needs `deox-play`
running on the server, behind `/api/` (above).

## Keeping the code honest

Every code sample on `personas.html` is an excerpt of a file under
`snippets/` or `examples/`. Before changing a page that shows code, run
this from the repository's root:

    go build -o deox ./cmd/deox
    DEOX=./deox python3 htdocs/check.py

It runs `deox check` on every snippet, checks the snippets are formatted
as `deox fmt` would, checks that each excerpt still matches its file,
and checks that the examples shown as refused are still refused with the
message the page prints.

The samples on `index.html` and the benchmark figures on both pages are
copied by hand from `examples/`, `docs/tutorial/` and
`bench/RESULTS.md`. Update them when those change.
