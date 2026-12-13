// std/dom's own JavaScript (dom_wasi.dx): what is not a property or a
// method call.

export function next_frame() { return new Promise((r) => requestAnimationFrame(r)); }

// The index of each node to take from root down to node, or null when
// node is not in root.
export function path_to(root, node) {
  const path = [];
  for (let n = node; n !== root; n = n.parentNode) {
    if (!n || !n.parentNode) return null;
    path.push(Array.prototype.indexOf.call(n.parentNode.childNodes, n));
  }
  return path.reverse();
}
