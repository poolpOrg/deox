# Plotting: a design sketch

Status: built. Steps 1 to 4 of "How it would be built" are done:
`std/plot` draws the four kinds of chart as SVG and as PNG, a chart
shows as its SVG in the deox kernel, and each step's *Done* paragraph
says how it is tested. It is
written to find out what deox needs so that someone who has just
computed something, a column of a frame, a tensor or a list of
numbers, can look at it without leaving the language: a line, scatter,
bar or histogram chart, written as SVG or PNG, and shown inline in a
notebook.

Issue: [#460](https://github.com/poolpOrg/deox/issues/460).

## Why

The website names plotting as what is missing for data science,
physics and mathematics (htdocs/for-you.html: "Not yet: plotting", and
"Not yet a fit if you need plots"). Today a deox program that wants a
chart writes a CSV and opens it in another language. `std/frame` reads
and groups the data, and `std/tensor` computes over it. Then the
answer is a column of numbers that no one can see.

What that person wants is small and repeated: the loss of a training
run by step, a measurement against a model, the distribution of a
column, a total per group. Four kinds of chart cover most of it. What
they need from each is axes whose ticks are round numbers, a legend
when there is more than one series, and an output that is the same
bytes every time, so that a chart can be a test's golden file and a
report's figure.

## How others do it

- **matplotlib** (Python): a figure holds axes, and axes hold artists.
  There are two faces, a state machine (`plt.plot`) and objects
  (`fig, ax = plt.subplots()`). It renders through backends: Agg, its
  own antialiased rasterizer in C++, for PNG, and a writer for SVG and
  PDF. It is enormous and configurable without end. Its defaults took a
  decade to become good.
- **Vega-Lite and Altair**: a chart is a description (data, a mark, an
  encoding of fields to channels: x, y, color) that a renderer turns
  into a picture. The grammar of graphics, after Wilkinson, and
  ggplot2 in R. It is declarative, and the scales and legends follow
  from the encoding.
- **Plotters** (Rust): a drawing area over a backend (bitmap, SVG,
  canvas), and charts built on it with a builder: `ChartBuilder::on(&area)
  .build_cartesian_2d(0..10, 0..100)`. The PNG backend rasterizes in
  Rust and draws text through a font library.
- **gonum/plot** (Go): `plot.New()`, then `plotter.NewLine(points)` and
  `p.Add(...)`, then `p.Save(4*vg.Inch, 4*vg.Inch, "out.png")`. Its
  `vg` package draws to SVG, PDF and images, with fonts embedded in
  the module.
- **Julia's Plots.jl and Makie**: one call for the common case
  (`plot(x, y)`), and attributes as keyword arguments.

What deox takes from them: from Vega-Lite, a chart that is a value
which describes what to draw and has no drawing state; from
gonum/plot and Plotters, a library with no dependency, which renders
in the language; and from Julia, one call for the common case.
matplotlib's state machine is left out. A global current figure is
shared mutable state, which SPEC §6.2 does not allow anyway.

## Where it lives

In std, as `plot`. It is one package, with no C and no dependency
beyond std:

- `plot`: charts, scales, ticks, layout and the SVG writer.
- `plot`'s PNG writer. It rasterizes the same drawing that the SVG
  writer writes, encodes it with `compress/zlib`, and computes the
  CRC-32 of each chunk. The CRC is `archive/zip`'s today, which a
  `hash/crc32` would share.

It is not under `frame` or `tensor`, since a list of numbers is the
first thing to plot. It reads frames and tensors through small
adapters, so it depends on them. They don't depend on it.

## The idea

A chart is a value: its series, its axes and its labels. Drawing is
a function of that value alone, with no global state and no clock.
The same chart gives the same SVG text and the same PNG bytes on
every machine, under both backends. This is what makes a chart a
golden file.

```dx fragment
import "plot"

let xs = [float][]
let ys = [float][]
for i in 0..100 {
    xs.push(i as float / 10.0)
    ys.push(math.sin(i as float / 10.0))
}
let c = plot.line(xs, ys).title("sin x").x_label("x").y_label("sin x")
c.write("sin.svg")?            // or sin.png, once step 3 is in: chosen by the extension
```

`plot.line`, `plot.scatter`, `plot.bar` and `plot.histogram` each make
a `Chart` with one series. `chart.line(xs, ys)` and the others add a
series to a chart that has one already: two lines on one pair of
axes, or points over a fitted line. Every option is a method that
returns the chart changed. A chart is an ordinary value, so a function
can take one, add to it and return it.

## Chart kinds

- **Line**: `line(xs: []float, ys: []float)`. Points joined in the order
  given. A NaN in `ys` breaks the line, as in matplotlib, so a gap in a
  measurement stays a gap.
- **Scatter**: `scatter(xs: []float, ys: []float)`. One marker per point:
  a circle by default, or `.marker(Marker.Square)` and the others, and
  `.radius(r)`.
- **Bar**: `bar(labels: []string, values: []float)`. A category axis,
  one bar per label, in the order given. Several bar series stand side
  by side in each category. `.stacked()` piles them up instead.
- **Histogram**: `histogram(values: []float, bins: Bins)`. `Bins` is
  `Bins.Count(n)`, `Bins.Width(w)` or `Bins.Edges(e)`, and `Bins.Auto`
  by default, which is NumPy's "auto" rule, from std/stats: the
  narrower of the Freedman–Diaconis and Sturges widths. std/stats
  counts the bins (`stats.histogram`). A bin is closed on the
  left and open on the right, as NumPy's are, and the last bin is
  closed on both sides. NaNs are left out and counted, and
  `chart.dropped()` says how many.

Each series takes `.name(s)`, which is its entry in the legend, and
`.color(c)`. Colors come from a fixed palette of eight that is
readable by the common forms of color blindness, the Okabe–Ito
palette. A series without a color takes the next one.

## Axes and scales

An axis is a scale and a range:

- **Linear**, the default.
- **Log**: `.x_log()` or `.y_log()`, base 10. A value at or below
  zero is refused on a log axis, with an error that names the series
  and the index of the first such value.
- **Category**, the x axis of a bar chart, which is not chosen.

The range is the data's, extended to round ticks, unless it is given
with `.x_range(lo, hi)`. The ticks use the extended Wilkinson
algorithm (Talbot, Lin and Hanrahan, 2010), which is what Vega and
matplotlib's `MaxNLocator` approximate. It picks a step of 1, 2, 2.5
or 5 times a power of ten that covers the range with five to ten
ticks, scored for simplicity, coverage and density. On a log axis the
ticks are the powers of ten, and their multiples 2 and 5 when there
are fewer than four powers.

A tick's label is the shortest decimal that tells it apart from its
neighbors at the step's precision: 0.5, 1, 1.5, and not 0.50000001. It
switches to `1e6` above six digits. The text is written by `plot`
itself, digit by digit from the step, and not through `format`, so
that it never depends on how the C library prints a float.

A date axis, from a `time.Date` column, is an open question.

## Over frames and tensors

The slices are the core API. The adapters are thin:

```dx fragment
let f = frame.read_csv_infer(os.open("runs.csv")?)?
// A Result: the columns are checked at run time.
let c = plot.line_of(f, "step", "loss")?.line_of(f, "step", "val_loss")?.y_log()

let t: Tensor[float] = ...                          // shape [n] or [n, 2]
let h = plot.histogram(t.data(), plot.Bins.Auto)
let l = plot.line_of_tensor(t)?
```

- `line_of(f: Frame, x: string, y: string)`, `scatter_of` and
  `bar_of` read two columns. `histogram_of` reads one. A column of
  `i64`, `float` or `Decimal` is converted to `float`; a string column is
  the labels of a bar chart; a null is a NaN. A missing column, or one
  of a type that is not a number, is `frame.Error`'s `NoColumn` or
  `Mistyped`, the first with the message that `f.column` gives. The series is named
  after the y column.
- A `Tensor[T]` is read through `data()` and `to[float]()`: shape `[n]`
  is ys over 0..n, and shape `[n, 2]` is the points. Any other rank is
  an error that names the shape (`shape_text()`).

This keeps `plot` from needing a generic data source: three shapes of
input (two slices, two columns, a tensor) cover what the users above
hold.

## Layout and text

A chart has a size in pixels, 640 by 480 by default, set with
`.resize(w, h)`. In SVG the pixel is the user unit, and in PNG `.scale(k)`
multiplies it, 2 for a screen with dense pixels. The plot area is what
is left after the title, the axis labels, the tick labels and the
legend are placed. Their sizes come from the text's width.

Text is the hard part of a chart library, and this sketch keeps it
small:

- **One font**, Liberation Sans Regular, embedded in `plot`: its
  advance widths for layout (step 2), and its outlines for PNG (step
  3), for printable ASCII, Latin-1, the Greek letters (μ, σ, Δ and the
  rest) and the minus sign. It is under the SIL Open Font License 1.1,
  which allows embedding and redistribution. It replaces DejaVu Sans,
  which the first draft named, for two reasons: it is metric-compatible
  with Arial and Helvetica, so an SVG viewer that falls back to either
  lays the text out as `plot` measured it; and it is installed with
  most Linux desktops, so its widths were read without a download.
  The SVG names it first in its `font-family`, then Arial, Helvetica
  and `sans-serif`.
- **No shaping.** Characters outside the subset are drawn as a box, and
  the SVG keeps them, so a viewer with the font shows them. Right to
  left text is out of scope.
- Tick labels are 11 px, axis labels 12 px and the title 14 px. A
  label of the x axis that would overlap its neighbor is rotated 45°.

## Output

- **SVG**: `chart.svg() -> Result[string, Error]`. It is SVG 1.1 text
  that is the same for the same chart: coordinates printed with at
  most two decimals by `plot`'s own writer, elements in drawing order,
  no identifiers drawn from a counter or the clock, and no metadata.
  The one identifier, the clip path's, is made of the plot area's
  rectangle. A line is one `<path>` per run between NaNs, and a scatter
  is one element per point. A chart of a million points is still
  written, but slowly. Thinning a series is an open question.
- **PNG**: `chart.png() -> Result[string, Error]`. An 8-bit RGB
  image of the chart's own SVG, read back and drawn, so that the two
  never disagree and the layout is done once. A scanline rasterizer
  samples each pixel at 16 by 16 points under the nonzero rule, in
  integers once a coordinate is rounded to a sixteenth of a pixel, so
  that the pixels are the same on every machine. Strokes are expanded
  to polygons, with round joins where the SVG asks for them, and a
  line one pixel wide along an axis is moved to the middle of its
  pixels, so that it is sharp. The image is filtered with Paeth for
  each row and compressed by `compress/zlib` at a fixed level, so the
  bytes depend only on the chart. No color profile is written. The
  pixels are sRGB.
- `chart.write(path)` chooses by the extension, `.svg` or `.png`, and
  refuses anything else, naming the two it knows.

PDF is left out. An SVG becomes a PDF through any tool that reads SVG,
and a second vector writer is a second set of golden files.

## In a notebook

The deox kernel (docs/repl.md, "Notebooks") shows a cell's result as
`text/plain` today. A chart should show as an image. The protocol
grows one rule: a shown value whose type has the method

```dx fragment
fn mime_bundle() -> Map[string, string]
```

is sent by `deox repl -json` with that map beside its text, as
`"data": {"image/svg+xml": "<svg ...", "text/plain": "..."}`. The
kernel puts it into its `execute_result` as it is. This is the shape
of Jupyter's own display data, with binary types such as `image/png`
in base64, as Jupyter wants. `Chart` has the method, which returns
SVG, and its `format()` is a line that says what it is:
`Chart(line, 2 series, 640x480)`. Nothing in the protocol is about
charts, so a frame could show as an HTML table the same way, later.

## Errors

New errors, each with the fix:

```text
plot.line: xs has 100 values and ys has 99: a line needs one y for each x
plot.Chart.y_log: series "loss" has a value at or below 0 at index 12, which a log axis cannot show; drop the values at or below zero, or keep the axis linear
frame: no column "steps"; the columns are step, loss, val_loss
plot.Chart.write: out.jpg: plot writes .svg
plot.histogram: all 4 values are NaN: there is nothing to count
```

The first four are errors in the `Result` of `write`, `svg` and `png`,
or of the adapters, and not panics. A chart is often built from data
that just arrived.

## Alternatives not taken

- **Bind a C library** (cairo, or plotutils). cairo draws well and has
  text through FreeType and Pango, but it is a large dependency on
  every target, and its output changes with its version. Golden files
  would follow the system's cairo. Rasterizing in deox keeps the bytes
  ours.
- **SVG only, and leave PNG to the viewer.** A notebook shows SVG, but
  a report, a README or a terminal that shows images wants PNG, and a
  PNG golden file tests the rasterizer that step 3 needs anyway.
- **matplotlib's state machine.** It is shared mutable state, and
  SPEC §6.2 does not allow it in any case.
- **A grammar of graphics** (encodings of fields to channels). It is
  powerful, but it is a second language. Four kinds of chart with
  methods are what the first users need. The chart value leaves room
  for a description under it later.

## How it would be built

Each step stands alone, with its own test, and is one pull request:

1. **This sketch.** `docs/plotting.md`.

   *Done.* This page, in #480. Steps 2 and 3 changed it where what
   was built differs: Liberation Sans in place of DejaVu Sans, and the
   rasterizer's 16 by 16 samples.
2. **SVG output for the four kinds.** `std/plot`: `Chart`, the
   series, the scales, the extended Wilkinson ticks, the layout with
   the font's advance widths, and `svg()`. Tests: golden SVG files in
   `std/plot/testdata` for each kind, one with two series and a
   legend, one with a log axis and one with a NaN gap, compared byte
   for byte under both backends; the ticks against a table of ranges
   and the steps that the algorithm picks; the adapters over a frame
   read from CSV and a tensor of each shape; and each error above.
   The golden files are checked to parse as XML by `TestPlotSvg` in
   internal/cgen, with Go's encoding/xml, and viewed by hand once.
   The advance widths go in as a table, before the outlines do.

   *Done.* `std/plot` has `Chart` and its four kinds (`line`,
   `scatter`, `bar`, `histogram`, each a function and a method that
   adds a series), the options above as methods that return the chart
   changed, linear and log axes, a category axis for bars, the
   extended Wilkinson ticks (std/plot/ticks.dx), Freedman-Diaconis
   bins, the Okabe-Ito palette, a legend when two series or more have
   one name at least, and `svg`, `write` and `mime_bundle`. The
   adapters are `line_of`, `scatter_of`, `bar_of` and `histogram_of`
   over a frame, and `line_of_tensor` and `scatter_of_tensor`. `write`
   is in a file of its own, under `@build(os != "none")`, so the rest of
   `plot` checks for a kernel's target too. The
   widths of Liberation Sans 2.1.5 are a table read from its `hmtx`
   (std/plot/font.dx). Labels and coordinates are written digit by
   digit (`fixed`, `num`), and the data of the tests comes from an LCG
   and polynomials, so that no libm function stands between a chart
   and its bytes. A scatter's data gets 4% of room on each side, so
   that no marker is cut in half at an edge.

   Tests: std/plot/plot_test.dx compares seven charts with
   std/plot/testdata byte for byte: two lines with a legend, two
   scatters with circles and crosses, bars side by side with a
   negative value, stacked bars of a size given, two histograms (one
   with `Bins.Auto` and one with `Bins.Width`), a log axis, and a line
   broken by NaNs and clipped by `x_range`. They pass under both
   backends, and `PLOT_UPDATE=dir deox test std/plot` writes them out
   again. The other tests cover the ticks of six ranges (one of a
   single value) and of three log ranges, the writing of numbers, the
   font's widths, the bins and what they drop, each error's message,
   the adapters over a frame read from CSV (a null, a decimal, a
   missing column, a str column) and over a tensor of each shape, and
   `format` and `mime_bundle`. `TestPlotSvg` in internal/cgen reads
   the golden files as XML. They were looked at as PNGs through
   rsvg-convert.
3. **PNG output.** The embedded font's outlines (TrueType `glyf`,
   quadratic curves flattened to lines), the rasterizer, strokes, and
   the PNG writer. The outlines are Liberation Sans's `glyf`, read
   from the copy installed with the system's fonts, as its widths were;
   no download. Tests: golden PNG
   files for the same charts as step 2; the PNG decoded by Go's
   image/png in internal/cgen, to check that it reads and that its
   pixels match a few probes (the background, a bar's fill, the axis
   line); and the rasterizer against shapes whose coverage is known
   exactly (a square on half pixels, a triangle).

   *Done.* `png` draws the chart's SVG (std/plot/draw.dx reads back the
   elements `render` writes), through a rasterizer in integers
   (std/plot/raster.dx: 256 samples a pixel, the nonzero rule, a clip
   rectangle) and a PNG writer (std/plot/png.dx: CRC-32, Paeth, zlib
   at level 6). Text is drawn from std/plot/font/sans.bin, a subset of
   Liberation Sans: the outlines of 242 characters of its version
   2.1.5 (ASCII, Latin-1, Greek, U+2212 and the missing glyph), taken
   from the system's copy, with its composites flattened, in a format
   of `plot`'s own that carries no font name. scripts/plotfont.py
   makes it again from the source font. Its license, the SIL Open
   Font License 1.1, is std/plot/font/OFL.txt beside it.
   A circle is 32 points from a table, not from `sin` and `cos`, and no
   libm function is called between a chart and its pixels. `write`
   takes `.png`.

   Tests: the seven charts of step 2's tests, and an eighth whose
   labels turn by 45 degrees, are compared with std/plot/testdata as
   PNG as well as SVG, byte for byte, under both backends. The rasterizer is
   held to coverage known exactly: a square on half pixels (64, 128 and
   256 samples), a diagonal (120 of 256), two outlines that overlap
   drawn once, a hole, and a clip at a sixteenth. `TestPlotPng` in
   internal/cgen decodes each golden PNG with Go's image/png and checks
   its size against its SVG, its white corner, and the palette's first
   color and the axes' ink, exactly. The images were looked at beside
   rsvg-convert's drawing of the same SVG.
4. **In Jupyter.** `mime_bundle` in `deox repl -json` and the kernel.
   Tests: `TestJSON` in internal/repl with a value that has the method
   and one that does not; `TestJupyter` with a cell whose result is a
   chart, checking that the `execute_result` carries `image/svg+xml`.

   *Done.* The code generator's show function of an input
   (`pushDisplay` in internal/cgen/repl.go) calls a shown value's
   `mime_bundle`, when its type has the method with that signature,
   and sends the map to the driver after the value's text, as a
   `display` frame of length-prefixed fields (deox_repl.c). The driver
   attaches it to the shown line (`shownValue` in internal/repl), and
   `deox repl -json` writes it as `"data"`. A type with `mime_bundle`
   is left to the compiled path, since the fast path never calls it.
   The kernel's `execute_result` takes the last shown value's data,
   with the cell's shown lines as `text/plain`; an earlier value with
   data of its own is a `display_data` message where it is
   (`outputs` in editors/jupyter/deox_kernel/client.py). A chart
   shows as its SVG; a notebook draws it as the browser would.

   Tests: `TestJSONDisplay` in internal/repl, a type of the session's
   with `mime_bundle`, shown as a let's value and as an expression,
   and a value without the method, which carries no data.
   editors/jupyter/test_client.py checks the client's replies and
   `outputs` with nothing but Python, and through `jupyter_client` a
   cell whose result is a chart of `std/plot`, its `execute_result`
   carrying `image/svg+xml`.

## Open questions

- **Dates on an axis.** A `time.Date` column wants ticks at whole
  days, months and years. This is a scale of its own, and one users
  will ask for early.
- **Large series.** A line of ten million points is a 100 MB SVG.
  Thinning a series to what the pixels can show (min and max per
  column, as Datashader does) would be another step.
- **Subplots.** A grid of charts in one image, sharing axes. The chart
  value would become a cell of a figure.
- **Error bars and filled bands**, for the physicist's measurement
  against a model. They are small additions to line and scatter, once
  the four kinds are in.
