# deox.cc

The website of deoxlang: a quiet 1-bit page with an early-90s feel and a
dark mode. Plain HTML, CSS and a little JavaScript, no build step.

- `index.html`: the home page.
- `personas.html`: who deox is for, persona by persona.
- `style.css`: the look (frames with a hard shadow, dithering, the pixel
  face for headings), in light and dark.
- `main.js`: the highlighter for the samples, the tabs, the copy buttons.
- `snippets/`: the files the code on `personas.html` is taken from.
- `check.py`: checks that code (see below).
- `404.html`, `CNAME`, `assets/logo.svg`.

To look at it: `python3 -m http.server -d htdocs` from the repository's
root, then open http://localhost:8000.

## Publishing

GitHub Pages serves this directory at https://deox.cc.
`.github/workflows/pages.yml` publishes it on every push to main that
changes it, and can be run by hand from the Actions tab. Pages can only
serve a branch's root or its `docs/`, and `docs/` is the documentation,
so the workflow uploads `htdocs/` instead. In the repository's Settings,
under Pages, the source is "GitHub Actions" and the custom domain is
deox.cc. `check.py` and this file are not published.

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
