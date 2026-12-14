// The ticks of page_wasi.dx: box i clicked, then a wait until row i
// shows it ticked, a hundred times; the mean time from a click to the
// row's change is reported, in milliseconds. Before each click a frame
// passes, so that std/ui renders at once rather than at the next frame
// (run_wasi.dx renders a message at once when a frame has begun since
// its last render): the time is the update, the view, the diff and the
// patches', not the frame's.
const frame = () => new Promise((done) => requestAnimationFrame(() => setTimeout(done, 0)));

const shown = (i) => new Promise((done) => {
  const row = document.getElementById(`row-${i}`);
  if (row.classList.contains("done")) return done();
  const watch = new MutationObserver(() => {
    if (row.classList.contains("done")) { watch.disconnect(); done(); }
  });
  watch.observe(row, { attributes: true });
});

export function tick_all() {
  setTimeout(async () => {
    const times = [];
    for (let k = 0; k < 100; k++) {
      const i = (k * 7) % 200;
      await frame();
      const t0 = performance.now();
      document.getElementById(`box-${i}`).click();
      await shown(i);
      times.push(performance.now() - t0);
    }
    times.sort((a, b) => a - b);
    const mean = times.reduce((a, b) => a + b, 0) / times.length;
    const r = document.getElementById("report-in");
    r.value = `mean=${mean.toFixed(2)}ms median=${times[50].toFixed(2)}ms`;
    r.dispatchEvent(new Event("input", { bubbles: true }));
  }, 0);
}
