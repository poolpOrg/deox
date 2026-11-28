# deox-lang.org

The website of deoxlang: an 8-bit page with a 90s feel. Plain HTML, CSS
and a little JavaScript, no build step.

- `index.html` — the page
- `style.css` — the look: pixel borders, scanlines, the grid floor
- `main.js` — the highlighter for the samples, tabs, copy buttons
- `404.html`, `CNAME`, `assets/logo.svg`

To look at it: `python3 -m http.server -d htdocs` and open http://localhost:8000.
It can be served as is by GitHub Pages (the `CNAME` names deox-lang.org).
The code samples are taken from `examples/` and `docs/tutorial/` of the
language's repository, and the scores from `bench/RESULTS.md`; update
them by hand when those change.
