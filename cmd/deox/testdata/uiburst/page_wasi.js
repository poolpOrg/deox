// The burst of page_wasi.dx: the button clicked n times in one turn,
// each click's listeners run before this returns. It waits for the
// task that called it to give the page back, so that the component's
// button is in the document.

export function burst(n) {
  setTimeout(() => {
    const b = document.getElementById("b");
    for (let i = 0; i < n; i++) b.click();
  }, 0);
}
