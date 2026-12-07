// std/ui's applier (ui_wasi.dx): a frame's changes to the document,
// written by the page's program as one list of operations in its
// memory, applied here in one call (docs/components.md, the patch
// list). Each element, attribute and text crossed from WebAssembly in
// a call of its own before, a dozen calls for each DOM operation.
//
// Nothing that crosses is HTML. Elements are made with createElement
// or createElementNS, texts with createTextNode, attributes with
// setAttribute: never innerHTML, insertAdjacentHTML or a parsed
// fragment, so a text or a value that holds markup stays that text.
//
// The list (ui_wasi.dx writes it): an operation's byte, then its
// arguments. A number is LEB128, unsigned. A string is its length in
// bytes and its UTF-8. A name (a tag, an attribute's name) is a
// number: 0 and the string, or 1 plus the index of a name the list
// defined before with NAME. A path is its length and the index of each
// child to take, from the mount's first node down; it is resolved when
// its operation is applied, against the document as the operations
// before it have left it, which is how diff.dx orders its patches.
//
// A subtree is a small stack program: OPEN pushes an element, TEXT
// makes a text, CLOSE pops; a node made or closed goes into the
// element under it, or, at the bottom, becomes the subtree that the
// next REPLACE, INSERT or MOUNT puts in place. The stack lives with the
// mount between calls, so that the program may apply a list in parts
// whenever it grows large, even in the middle of a subtree. START
// (a new run on this mount) and FRAME (a new frame) clear it, which
// also drops what a run that stopped in a frame left there.

const START = 1, FRAME = 2, NAME = 5;
const OPEN = 10, ATTR = 11, TEXT = 12, CLOSE = 13;
const REPLACE = 20, INSERT = 21, REMOVE = 22, MOVE = 23, CLEAR = 24;
const SET_TEXT = 25, SET_ATTR = 26, REMOVE_ATTR = 27, MOUNT = 30;

const SVG = "http://www.w3.org/2000/svg";
const decoder = new TextDecoder();
const states = new WeakMap();

// The properties a page shows now, which an attribute only starts:
// they are set with the attribute and cleared with it.
const FLAGS = new Set(["checked", "disabled", "selected"]);

function setAttr(e, name, value, bare) {
  e.setAttribute(name, value);
  if (name === "value") e.value = value;
  else if (bare && FLAGS.has(name)) e[name] = true;
}

function removeAttr(e, name) {
  e.removeAttribute(name);
  if (name === "value") e.value = "";
  else if (FLAGS.has(name)) e[name] = false;
}

// Whether an animation frame has begun since mount's last render:
// the loop renders a message at once when one has, and waits for the
// frame otherwise, so that a flood of messages is a render a frame
// (run_wasi.dx).
const rendered = new WeakMap();

export function mark_rendered(mount) {
  const mark = { bell: null };
  rendered.set(mount, mark);
  requestAnimationFrame(() => {
    if (rendered.get(mount) !== mark) return;
    rendered.delete(mount);
    if (mark.bell) mark.bell.dispatchEvent(new Event("ring"));
  });
}

export function frame_since(mount) {
  return !rendered.has(mount);
}

// The loop's bell, rung when the frame after mount's last render
// begins: what a render that waits for it wakes to.
export function ring_at_frame(mount, bell) {
  const mark = rendered.get(mount);
  if (mark) mark.bell = bell;
  else bell.dispatchEvent(new Event("ring"));
}

export function apply_ops(mount, view) {
  // A copy: what applying does may run a listener of the program's,
  // which may grow its memory, and a grown memory leaves the view of
  // it that came in pointing at nothing.
  const ops = view.slice();
  let st = states.get(mount);
  if (!st) {
    st = { names: [], stack: [], built: null };
    states.set(mount, st);
  }
  let i = 0;
  const num = () => {
    let n = 0, scale = 1, b;
    do {
      b = ops[i++];
      n += (b & 127) * scale;
      scale *= 128;
    } while (b & 128);
    return n;
  };
  const str = () => {
    const n = num();
    let s = "";
    if (n <= 24) {
      for (let k = i; k < i + n; k++) {
        if (ops[k] >= 128) { s = null; break; }
        s += String.fromCharCode(ops[k]);
      }
    } else s = null;
    if (s === null) s = decoder.decode(ops.subarray(i, i + n));
    i += n;
    return s;
  };
  const name = () => {
    const r = num();
    return r === 0 ? str() : st.names[r - 1];
  };
  const node = () => {
    const n = num();
    let at = mount.firstChild;
    const path = [];
    for (let k = 0; k < n; k++) {
      const c = num();
      path.push(c);
      at = at?.childNodes[c];
    }
    if (!at) throw new Error(`ui: the document has no node at [${path}]: something else changed it`);
    return at;
  };
  const add = (n) => {
    if (st.stack.length > 0) st.stack[st.stack.length - 1].appendChild(n);
    else st.built = n;
  };
  const take = () => {
    const b = st.built;
    if (b === null) throw new Error("ui: nothing was built to put in place");
    st.built = null;
    return b;
  };
  while (i < ops.length) {
    const op = ops[i++];
    switch (op) {
      case START: st.names = []; st.stack = []; st.built = null; break;
      case FRAME: st.stack = []; st.built = null; break;
      case NAME: { const id = num(); st.names[id] = str(); break; }
      case OPEN: {
        const svg = ops[i++] === 1;
        const tag = name();
        st.stack.push(svg ? document.createElementNS(SVG, tag) : document.createElement(tag));
        break;
      }
      case ATTR: { const n = name(); const v = str(); setAttr(st.stack[st.stack.length - 1], n, v, ops[i++] === 1); break; }
      case TEXT: add(document.createTextNode(str())); break;
      case CLOSE: add(st.stack.pop()); break;
      case REPLACE: node().replaceWith(take()); break;
      case INSERT: { const p = node(); const at = num(); p.insertBefore(take(), p.childNodes[at] ?? null); break; }
      case REMOVE: {
        const p = node(); const at = num();
        const c = p.childNodes[at];
        if (!c) throw new Error(`ui: the document has no child ${at} to remove`);
        c.remove();
        break;
      }
      case MOVE: {
        const p = node(); const from = num(); const to = num();
        const c = p.childNodes[from];
        if (!c) throw new Error(`ui: the document has no child ${from} to move`);
        c.remove();
        p.insertBefore(c, p.childNodes[to] ?? null);
        break;
      }
      case CLEAR: node().replaceChildren(); break;
      case SET_TEXT: { const p = node(); p.textContent = str(); break; }
      case SET_ATTR: { const p = node(); const n = name(); const v = str(); setAttr(p, n, v, ops[i++] === 1); break; }
      case REMOVE_ATTR: { const p = node(); removeAttr(p, name()); break; }
      case MOUNT: mount.replaceChildren(take()); break;
      default: throw new Error(`ui: an operation ${op} the applier does not know, at byte ${i - 1}`);
    }
  }
}
