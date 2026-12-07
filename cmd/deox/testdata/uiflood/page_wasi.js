// The flood of page_wasi.dx: n messages posted to the window, each
// delivered in a task of its own, while a MutationObserver counts the
// renders (each changes the count the page shows) and an animation
// frame loop counts the frames, from the first message to the tally.

let renders = 0, frames = 0, t0 = 0, counting = false;

export function flood(n) {
  new MutationObserver(() => { renders++; }).observe(document.body, { subtree: true, childList: true, characterData: true });
  counting = true;
  t0 = performance.now();
  const tick = () => { if (counting) { frames++; requestAnimationFrame(tick); } };
  requestAnimationFrame(tick);
  for (let i = 0; i < n; i++) window.postMessage("tick", "*");
}

// "renders=R frames=F ms=T": what the flood cost, read once it is over.
export function tally() {
  counting = false;
  return `renders=${renders} frames=${frames} ms=${Math.round(performance.now() - t0)}`;
}
