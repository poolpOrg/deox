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
//
// ADOPT, right after START, makes the first render a walk of what the
// mount already holds, the server's HTML (ui.hydrate, docs/hydration.md):
// OPEN, ATTR, TEXT and CLOSE take the nodes that are there, in order,
// instead of making new ones, and MOUNT ends the walk. At the first node
// that is not the tree's the walk stops, says so once on the console,
// and adopted() answers false: the program then shows the tree anew.

import { path_to } from "../dom/dom_wasi.js";

const START = 1, FRAME = 2, NAME = 5;
const OPEN = 10, ATTR = 11, TEXT = 12, CLOSE = 13;
const REPLACE = 20, INSERT = 21, REMOVE = 22, MOVE = 23, CLEAR = 24;
const SET_TEXT = 25, SET_ATTR = 26, REMOVE_ATTR = 27, MOUNT = 30, ADOPT = 31;

const SVG = "http://www.w3.org/2000/svg", HTML = "http://www.w3.org/1999/xhtml";
const decoder = new TextDecoder(), encoder = new TextEncoder();
const states = new WeakMap();

// The properties a page shows now, which an attribute only starts:
// they are set with the attribute and cleared with it.
const FLAGS = new Set(["checked", "disabled", "selected"]);

// A live property (value, checked, selected) comes on every render:
// each is set only where the element differs, so that a value equal to
// what the reader typed leaves the caret and the selection where they
// are, and an attribute already right is not written again.
function setAttr(e, name, value, bare) {
  if (e.getAttribute(name) !== value) e.setAttribute(name, value);
  if (name.startsWith("data-ui-prevent-")) guard(applying, name.slice(16));
  else if (name === "data-ui-keys") guard(applying, "keydown");
  if (name === "value") {
    // A progress's or a meter's value is a number: compared as text.
    if (String(e.value) !== value) e.value = value;
  } else if (bare && FLAGS.has(name)) {
    if (e[name] !== true) e[name] = true;
  }
}

function removeAttr(e, name) {
  if (e.hasAttribute(name)) e.removeAttribute(name);
  if (name === "value") {
    if (String(e.value) !== "") e.value = "";
  } else if (FLAGS.has(name)) {
    if (e[name] !== false) e[name] = false;
  }
}

// Whether an animation frame has begun since mount's last render:
// the loop renders a message at once when one has, and waits for the
// frame otherwise, so that a flood of messages is a render a frame
// (run_wasi.dx).
const rendered = new WeakMap();

// Whether the last first render with ADOPT took the mount's nodes
// over, or stopped at a difference (apply_ops).
export function adopted(mount) {
  return states.get(mount)?.adopted === true;
}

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

// ui.prevent and ui.prevent_keys: a listener on the mount for each
// event marked, added with the first mark, that stops the default when
// the target or an element around it has the mark.
let applying = null;
const guards = new WeakMap();
const MAC = /Mac|iPhone|iPad/.test(navigator.platform);

function guard(mount, name) {
  let g = guards.get(mount);
  if (!g) guards.set(mount, g = new Set());
  if (g.has(name)) return;
  g.add(name);
  mount.addEventListener(name, (ev) => {
    for (let e = ev.target; e && e !== mount; e = e.parentNode) {
      if (e.nodeType === 1 && (e.hasAttribute("data-ui-prevent-" + name) || (name === "keydown" && keyed(e.getAttribute("data-ui-keys"), ev)))) {
        ev.preventDefault();
        return;
      }
    }
  }, true);
}

// Whether the keyboard event is one of keys (ui.dx's prevent_keys).
function keyed(keys, ev) {
  if (!keys || typeof ev.key !== "string") return false;
  return keys.split(" ").some((k) => {
    const parts = k.split("+");
    let key = parts.pop();
    if (key === "" && parts.length > 0) { parts.pop(); key = "+"; }
    if (key === "Space") key = " ";
    const want = { ctrl: false, shift: false, alt: false, meta: false };
    for (const p of parts) want[p === "Mod" ? (MAC ? "meta" : "ctrl") : p.toLowerCase()] = true;
    return ev.key.toLowerCase() === key.toLowerCase() && ev.ctrlKey === want.ctrl &&
      ev.shiftKey === want.shift && ev.altKey === want.alt && ev.metaKey === want.meta;
  });
}

export function apply_ops(mount, view) {
  applying = mount;
  // A copy: what applying does may run a listener of the program's,
  // which may grow its memory, and a grown memory leaves the view of
  // it that came in pointing at nothing.
  const ops = view.slice();
  let st = states.get(mount);
  if (!st) {
    st = { names: [], stack: [], built: null, adopt: null, adopted: false };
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
  // The walk of ADOPT (st.adopt): the levels walked, each a node and
  // the index of its next child, and why the walk stopped, once it has;
  // past that, the operations are read and nothing is done.
  const fail = (a, why) => {
    if (a.failed) return;
    a.failed = why;
    console.warn(`ui.hydrate: the document is not the view at [${a.levels.map((l) => l.i - 1)}], ${why}: it is built anew`);
  };
  while (i < ops.length) {
    const op = ops[i++];
    const a = st.adopt;
    if (a && op >= OPEN && op <= CLOSE) {
      const top = a.levels[a.levels.length - 1];
      if (op === OPEN) {
        const svg = ops[i++] === 1, tag = name();
        const n = top.node.childNodes[top.i++];
        if (!a.failed && !(n && n.localName === tag && n.namespaceURI === (svg ? SVG : HTML))) fail(a, `<${tag}>`);
        a.levels.push({ node: a.failed ? top.node : n, i: 0 });
      } else if (op === ATTR) {
        const n = name(), v = str();
        i++;
        // The attribute as the server wrote it: typing changes a field's
        // value property, not its attribute, so this holds after the
        // person typed. No property is written, so what they typed or
        // ticked stays (choice F); an attribute the tree does not name,
        // an extension's, is left alone.
        if (!a.failed && top.node.getAttribute(n) !== v) fail(a, n);
        else if (n.startsWith("data-ui-prevent-")) guard(mount, n.slice(16));
        else if (n === "data-ui-keys") guard(mount, "keydown");
      } else if (op === TEXT) {
        const t = str(), n = top.node.childNodes[top.i];
        // An empty text has no node in the HTML, and texts side by side
        // are one: one is made, the other split.
        if (a.failed) {}
        else if (t === "") top.node.insertBefore(document.createTextNode(""), n ?? null);
        else if (n?.nodeType === 3 && n.data.startsWith(t)) { if (n.data.length > t.length) n.splitText(t.length); }
        else fail(a, "a text");
        top.i++;
      } else {
        a.levels.pop();
        if (!a.failed && top.i !== top.node.childNodes.length) fail(a, `more in <${top.node.localName}>`);
      }
      continue;
    }
    if (a && op === MOUNT) {
      if (!a.failed && a.levels[0].i !== mount.childNodes.length) fail(a, "more in the mount");
      st.adopted = !a.failed;
      st.adopt = null;
      continue;
    }
    switch (op) {
      case START: st.names = []; st.stack = []; st.built = null; st.adopt = null; st.adopted = false; break;
      case ADOPT: {
        // Whitespace around the root, which the server's page may have.
        for (const c of [...mount.childNodes]) if (c.nodeType === 3 && c.data.trim() === "") c.remove();
        st.adopt = { levels: [{ node: mount, i: 0 }], failed: null, skip: 0 };
        break;
      }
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
  for (const [id, act] of elementActs.splice(0)) {
    const e = document.getElementById(id);
    if (e) act === 2 ? e.focus() : act === 3 ? e.blur() : e.scrollIntoView({ block: "nearest", inline: "nearest" });
  }
}

// What ui.focus (2), ui.blur (3) and ui.scroll_into_view (4) ask of
// the element whose id is id, done in order once the next patch is
// applied, so that the update's own elements are there. An id that is
// not is passed over. One list for the page: two components each
// started with ui.start share it, and the first patch either applies
// does what both asked, by id in the whole document.
const elementActs = [];

export function element_after_patch(id, act) {
  elementActs.push([id, act]);
}

// The page's events for the loop of run_wasi.dx. A listener does here
// what must be done while the event is dispatched (a followed link's
// and a handled form's preventDefault) and reads what a handler may ask
// of the event, then puts a record of it in the loop's queue, kept
// with the loop's bell, and rings the bell. No event enters the
// program until the loop takes it, so a turn of the page that
// dispatches many fills no queue of the program's and drops nothing.
//
// A record is an object, { seq, kind, ... }: kind EVENT with name,
// path, value and key; FOLLOW with url; HEARD with at; MOVED. seq orders
// it with the messages commands send (next_seq), which come through
// the program's channel, so that the loop takes both in the order they
// came. A name data-ui-on-NAME is on_event's flag: the event is NAME
// and the record's value is the event whole (written). It has a
// listener of its own beside the other one of the same event, each
// running in the order it was added; a handled form is not sent by
// either.

const EVENT = 1, FOLLOW = 2, HEARD = 3, MOVED = 4;
let seq = 0;
const queues = new WeakMap();

function queue(bell) {
  let q = queues.get(bell);
  if (!q) queues.set(bell, q = { records: [], current: null, offs: [], stopped: false });
  return q;
}

function put(bell, record) {
  const q = queue(bell);
  if (q.stopped) return;
  record.seq = seq++;
  q.records.push(record);
  bell.dispatchEvent(new Event("ring"));
}

function hear(q, target, name, f, capture) {
  target.addEventListener(name, f, capture);
  q.offs.push(() => target.removeEventListener(name, f, capture));
}

// The address a click asks the page to go to: the href of the link of
// the component's that the click is in, when the click is a plain one.
// A click with a modifier key held or with another button than the
// first, and a link that names a target or a download, are the
// browser's: a new tab, a new window, a file.
function followed(ev, target) {
  if ((typeof ev.button === "number" ? ev.button : 0) !== 0) return null;
  for (const held of ["ctrlKey", "metaKey", "shiftKey", "altKey"]) {
    if (ev[held] === true) return null;
  }
  let a;
  try { a = target.closest("a[data-ui-link]"); } catch { return null; }
  if (a === null || typeof a !== "object") return null;
  if (a.getAttribute("target") !== null || a.getAttribute("download") !== null) return null;
  return a.getAttribute("href");
}

// The events named name of everything in mount, taken as they go down
// to their target, so that those that do not rise back (focus, blur)
// are heard too.
export function listen_events(mount, bell, name) {
  const whole = name.startsWith("data-ui-on-");
  const heard = whole ? name.slice(11) : name;
  hear(queue(bell), mount, heard, (ev) => {
    const target = ev.target;
    // A link is followed by one listener, the other's.
    if (heard === "click" && !whole) {
      const url = followed(ev, target);
      if (url !== null) {
        // A link of the component's: the page's address changes and
        // no page is loaded.
        ev.preventDefault();
        put(bell, { kind: FOLLOW, url });
      }
    }
    const path = path_to(mount, target);
    if (path !== null) {
      // path[0], the root's index, always 0, carries the depth of the
      // nearest ui.stop_propagation instead.
      for (let e = target, d = path.length - 1; e && e !== mount; e = e.parentNode, d--) {
        if (e.nodeType === 1 && e.hasAttribute("data-ui-stop-" + heard)) { path[0] = d; break; }
      }
      const value = typeof target.value === "string" ? target.value : "";
      const key = typeof ev.key === "string" ? ev.key : "";
      put(bell, { kind: EVENT, name, path, value: whole ? written(mount, name, ev, value, key) : value, key });
    }
    // A form that is handled is not also sent by the browser, whichever
    // kind of handler hears it.
    if (heard === "submit") ev.preventDefault();
  }, true);
}

// The event whole, as ui.dx's event_of reads it. The place in the
// element is from the padding of the nearest element
// around the target with the flag (data-ui-on-NAME, ui.on_event's),
// from its box, not from offsetX and offsetY, which each browser reads
// from another element.
function written(mount, flag, ev, value, key) {
  const n = (v) => (typeof v === "number" && isFinite(v) ? v : 0);
  const mods = ev.ctrlKey | ev.shiftKey << 1 | ev.altKey << 2 | ev.metaKey << 3;
  let e = ev.target;
  while (e && e !== mount && !(e.nodeType === 1 && e.hasAttribute(flag))) e = e.parentNode;
  let ox = 0, oy = 0;
  if (e && e !== mount && typeof ev.clientX === "number") {
    const r = e.getBoundingClientRect();
    ox = ev.clientX - r.left - e.clientLeft;
    oy = ev.clientY - r.top - e.clientTop;
  }
  // A wheel's turn in pixels: Firefox gives lines (deltaMode 1) where
  // the others give pixels, and a page (2) now and then.
  // A page across is the window's width, one down its height.
  const line = ev.deltaMode === 1 ? lineHeight(e && e !== mount ? e : mount) : 1;
  const ux = ev.deltaMode === 2 ? window.innerWidth : line, uy = ev.deltaMode === 2 ? window.innerHeight : line;
  // What a drop or a paste carries: its text, its first address and
  // how many files, the first two after the key with their lengths in
  // bytes, as deox counts them, since the text may hold a newline.
  // Each part is made well formed first, a lone surrogate replaced:
  // measured apart and joined after, one ending in half a pair and the
  // next beginning with the other half would make one character of two,
  // and the lengths would cut the text in the wrong places.
  const wf = (s) => decoder.decode(encoder.encode(s));
  const dt = ev.dataTransfer || ev.clipboardData;
  let data = "", url = "", files = 0;
  if (dt) {
    data = wf(dt.getData("text/plain"));
    url = wf(dt.getData("text/uri-list").split(/\r?\n/).find((l) => l && l[0] !== "#") || "");
    files = dt.files ? dt.files.length : 0;
  }
  const bytes = (s) => encoder.encode(s).length;
  return [ev.clientX, ev.clientY, ox, oy, ev.button, mods, n(ev.deltaX) * ux, n(ev.deltaY) * uy, bytes(data), bytes(url), files].map(n).join(" ") + "\n" + key + "\n" + data + url + wf(value);
}

// The height of a line of text in e, in pixels: its line-height, or,
// when that is "normal", its font size times 1.2, what browsers take.
function lineHeight(e) {
  const s = getComputedStyle(e);
  const h = parseFloat(s.lineHeight);
  return isFinite(h) ? h : (parseFloat(s.fontSize) || 16) * 1.2;
}

// The window's events named name, for the command at.
export function listen_window_events(bell, name, at) {
  hear(queue(bell), window, name, () => put(bell, { kind: HEARD, at }), false);
}

// popstate: the reader went back or forward.
export function listen_moved(bell) {
  hear(queue(bell), window, "popstate", () => put(bell, { kind: MOVED }), false);
}

// The page's address was changed by a command: the loop is told as it
// is of one the reader went to.
export function put_moved(bell) {
  put(bell, { kind: MOVED });
}

// The order of a message a command sends, among the records.
export function next_seq() {
  return seq++;
}

// The order of the first record waiting, or -1.
export function record_seq(bell) {
  const r = queue(bell).records;
  return r.length > 0 ? r[0].seq : -1;
}

// Takes the first record waiting; its kind.
export function record_take(bell) {
  const q = queue(bell);
  q.current = q.records.shift();
  return q.current.kind;
}

// A field of the record taken: 0 its event's name, 1 the target's
// value, 2 the key, 3 a link's address.
export function record_text(bell, i) {
  const c = queue(bell).current;
  const v = i === 0 ? c.name : i === 1 ? c.value : i === 2 ? c.key : c.url;
  return v ?? "";
}

export function record_path_len(bell) {
  return queue(bell).current.path.length;
}

export function record_path_at(bell, i) {
  return queue(bell).current.path[i];
}

export function record_at(bell) {
  return queue(bell).current.at;
}

// The loop has stopped: its listeners are removed, and what waits is
// dropped.
export function stop_listening(bell) {
  const q = queue(bell);
  q.stopped = true;
  for (const off of q.offs) off();
  q.offs = [];
  q.records = [];
}
