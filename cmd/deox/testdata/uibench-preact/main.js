// The keyed benchmark's page, with Preact: the page that
// ../uibench/page_wasi.dx is with std/ui, for cmd/deox's TestUIBench to
// time beside it (docs/components.md, step 7).
//
// It is written by hand against Preact's h and its hooks, without JSX
// and without a build. Its shape follows js-framework-benchmark's own
// keyed Preact page (frameworks/keyed/preact-hooks/src/main.jsx at
// commit c821254606a2450de0d90f5c95042ab4ab862e0b): one component that
// holds the rows and the selected row in two states, rows drawn in
// place with a key each, and no memoisation. Two things differ, so
// that both pages do the same work: the tbody has an id, which the
// script that times the pages looks for, and the labels' words are
// ../uibench's, not the benchmark's own.

"use strict";

const { h, render } = preact;
const { useState } = preactHooks;

const adjectives = [
  "quiet", "bright", "heavy", "narrow", "steep", "gentle", "sudden", "distant", "hollow", "eager",
  "rough", "tidy", "patient", "brisk", "faded", "sturdy", "curious", "level", "ample", "modest",
  "crisp", "solemn", "nimble", "plain", "warm",
];
const colours = ["amber", "teal", "ivory", "crimson", "olive", "slate", "violet", "copper", "indigo", "khaki", "coral"];
const nouns = ["lantern", "harbour", "ladder", "orchard", "compass", "kettle", "bridge", "anchor", "meadow", "window", "barrel", "garden", "hammer"];

// A generator of the page's own, the same on every run: a 32-bit
// step, which costs JavaScript what ../uibench's 64-bit one costs
// deox, next to nothing. The rows are not the same as its rows; their
// number, their shape and the lengths of their labels are.
let seed = 0x9e3779b9;
let nextId = 1;

function pick(below) {
  seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
  return (seed >>> 8) % below;
}

function make(count) {
  const rows = new Array(count);
  for (let i = 0; i < count; i++) {
    const label = adjectives[pick(adjectives.length)] + " " + colours[pick(colours.length)] + " " + nouns[pick(nouns.length)];
    rows[i] = { id: nextId++, label: label };
  }
  return rows;
}

function action(id, label, fn) {
  return h("div", { class: "col-sm-6 smallpad" },
    h("button", { type: "button", class: "btn btn-primary btn-block", id: id, onClick: fn }, label));
}

function App() {
  const [rows, setRows] = useState([]);
  const [selected, setSelected] = useState(0);

  const run = () => { setRows(make(1000)); setSelected(0); };
  const runLots = () => { setRows(make(10000)); setSelected(0); };
  const add = () => setRows((was) => was.concat(make(1000)));
  const update = () => {
    const now = rows.slice(0);
    for (let i = 0; i < now.length; i += 10) {
      now[i] = { id: rows[i].id, label: rows[i].label + " !!!" };
    }
    setRows(now);
  };
  const clear = () => { setRows([]); setSelected(0); };
  const swap = () => {
    if (rows.length > 998) {
      const now = rows.slice(0);
      const row = now[1];
      now[1] = now[998];
      now[998] = row;
      setRows(now);
    }
  };
  const remove = (id) => setRows((was) => was.filter((row) => row.id !== id));

  return h("div", { class: "container", id: "main" },
    h("div", { class: "jumbotron" },
      h("div", { class: "row" },
        h("div", { class: "col-md-6" }, h("h1", null, "Preact keyed")),
        h("div", { class: "col-md-6" },
          h("div", { class: "row" },
            action("run", "Create 1,000 rows", run),
            action("runlots", "Create 10,000 rows", runLots),
            action("add", "Append 1,000 rows", add),
            action("update", "Update every 10th row", update),
            action("clear", "Clear", clear),
            action("swaprows", "Swap Rows", swap))))),
    h("table", { class: "table table-hover table-striped test-data" },
      h("tbody", { id: "tbody" },
        rows.map((row) => {
          const id = row.id;
          return h("tr", { key: id, class: selected === id ? "danger" : "" },
            h("td", { class: "col-md-1" }, id),
            h("td", { class: "col-md-4" }, h("a", { onClick: () => setSelected(id) }, row.label)),
            h("td", { class: "col-md-1" },
              h("a", { onClick: () => remove(id) },
                h("span", { class: "glyphicon glyphicon-remove", "aria-hidden": "true" }))),
            h("td", { class: "col-md-6" }));
        }))));
}

render(h(App), document.getElementById("mount"));
