// The turn of page_wasi.dx: a click, a window event, a popstate and a
// click, each dispatched before the next, all before the turn ends. It
// waits for the task that called it to give the page back, so that the
// component's button is in the document.

export function mixed() {
  setTimeout(() => {
    const b = document.getElementById("b");
    b.click();
    window.dispatchEvent(new Event("ping"));
    window.dispatchEvent(new PopStateEvent("popstate"));
    b.click();
  }, 0);
}
