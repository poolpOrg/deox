// std/dom's own JavaScript (dom_wasi.dx): what is not a property or a
// method call.

export function next_frame() { return new Promise((r) => requestAnimationFrame(r)); }
