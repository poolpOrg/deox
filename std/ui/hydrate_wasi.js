// std/ui's walk for ui.hydrate (hydrate_wasi.dx, docs/hydration.md): the
// first render of a view, written as ui_wasi.dx writes any (ui_wasi.js
// has the encoding), walked over the nodes a mount already holds, the
// server's HTML of the view, instead of making new ones. A module of
// its own, so that a page that never hydrates never loads it: the host
// loads a module when the program imports a function of it.
//
// OPEN takes the next node, which must be an element of the tag and
// namespace given. ATTR checks the attribute as the server wrote it:
// typing changes a field's value property, not its attribute, so it
// holds after the person typed; no property is written, so what they
// typed or ticked stays; an attribute the view does not name, an
// extension's, is left alone. TEXT takes a text node that starts with
// the text and splits off the rest, which the parser had joined to it,
// and makes a node for an empty text. CLOSE checks nothing is left in
// the element. At the first difference the walk says so once on the
// console and answers false, and the program shows the view anew.
//
// Once the walk took the nodes over, replay_adopted, called when the
// component's listeners are in place, sends the view's handlers what
// the person did before the module loaded (docs/hydration.md, step 2):
// the events a browser sent when they did it, an input event on each
// field whose text is not what the server's HTML gave it, a change
// event on each box whose tick is not and on the radio a group's
// choice moved to, and input then change on a select whose choice
// moved.

import { guard } from "./ui_wasi.js";

const NAME = 5, OPEN = 10, ATTR = 11, TEXT = 12, CLOSE = 13;
const SVG = "http://www.w3.org/2000/svg", HTML = "http://www.w3.org/1999/xhtml";
const decoder = new TextDecoder();
// The fields a walk took over whose text or tick the person changed,
// by mount, until replay_adopted sends their events.
const changed = new WeakMap();

export function adopt_ops(mount, view) {
  const ops = view.slice(), names = [];
  let i = 0, failed = false;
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
    i += n;
    return decoder.decode(ops.subarray(i - n, i));
  };
  const name = () => {
    const r = num();
    return r === 0 ? str() : names[r - 1];
  };
  // Whitespace around the root, which the server's page may have.
  for (const c of [...mount.childNodes]) if (c.nodeType === 3 && c.data.trim() === "") c.remove();
  // An empty mount has nothing to take over: the view is shown in it as
  // run shows it, with nothing said, so that a page may hydrate whether
  // or not its server sent the view.
  if (mount.childNodes.length === 0) {
    changed.delete(mount);
    return false;
  }
  // Each level is a node walked and the index of its next child.
  const levels = [{ node: mount, i: 0 }];
  const fail = (why) => {
    if (failed) return;
    failed = true;
    console.warn(`ui.hydrate: the document is not the view at [${levels.map((l) => l.i - 1)}], ${why}: it is built anew`);
  };
  while (i < ops.length && !failed) {
    const op = ops[i++], top = levels[levels.length - 1];
    if (op === NAME) {
      const id = num();
      names[id] = str();
    } else if (op === OPEN) {
      const svg = ops[i++] === 1, tag = name();
      const n = top.node.childNodes[top.i++];
      if (n && n.localName === tag && n.namespaceURI === (svg ? SVG : HTML)) levels.push({ node: n, i: 0 });
      else fail(`<${tag}>`);
    } else if (op === ATTR) {
      const n = name(), v = str();
      i++;
      if (top.node.getAttribute(n) !== v) fail(n);
      else if (n.startsWith("data-ui-prevent-")) guard(mount, n.slice(16));
      else if (n === "data-ui-keys") guard(mount, "keydown");
    } else if (op === TEXT) {
      const t = str(), n = top.node.childNodes[top.i++];
      if (t === "") top.node.insertBefore(document.createTextNode(""), n ?? null);
      else if (n?.nodeType === 3 && n.data.startsWith(t)) { if (n.data.length > t.length) n.splitText(t.length); }
      else fail("a text");
    } else if (op === CLOSE) {
      levels.pop();
      if (top.i !== top.node.childNodes.length) fail(`more in <${top.node.localName}>`);
    } else {
      throw new Error(`ui.hydrate: an operation ${op} the walk does not know, at byte ${i - 1}`);
    }
  }
  if (!failed && levels[0].i !== mount.childNodes.length) fail("more in the mount");
  if (failed) return false;
  // What the person changed, against what the server's HTML gave each
  // field (its default value, tick or choice), which the walk found to
  // be the view's.
  // The events are the ones a browser sends for the change: a box's
  // change; a radio's on the one that became ticked alone, not on the
  // one a group's choice unticked; a select's input then change; a
  // field's input.
  const fields = [];
  for (const e of mount.querySelectorAll("input, textarea, select")) {
    if (e.type === "checkbox") {
      if (e.checked !== e.defaultChecked) fields.push([e, ["change"]]);
    } else if (e.type === "radio") {
      if (e.checked && !e.defaultChecked) fields.push([e, ["change"]]);
    } else if (e.localName === "select") {
      if ([...e.options].some((o) => o.selected !== o.defaultSelected)) fields.push([e, ["input", "change"]]);
    } else if (e.value !== e.defaultValue) {
      fields.push([e, ["input"]]);
    }
  }
  changed.set(mount, fields);
  return true;
}

// Sends the events of what the person changed before mount was taken
// over, in the document's order, as the browser would have when they
// did it: the component's listeners hear them as any other.
export function replay_adopted(mount) {
  for (const [e, names] of changed.get(mount) ?? []) for (const name of names) e.dispatchEvent(new Event(name, { bubbles: true }));
  changed.delete(mount);
}
