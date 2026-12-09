// The acts of page_wasi.dx, each in one turn, as a person's would be
// at speed: what is typed and the key that sends it, a paste and Enter,
// a click on a box, a pick in a select, a letter typed in the middle of
// a field. After each, the page waits for the render that follows it,
// then notes what the element holds. The report goes back through the
// report field.
//
// The render is known by #seen, the count of the acts' messages the
// component has handled: it shows n once the render after the nth is
// done, which also puts back what the reader changed. A fixed pause
// read too early where the browser gave the loop no frame in time
// (headless WebKitGTK on a loaded runner): the loop renders at once
// only when a frame has passed since its last render.
// A wait that gives up, after five seconds, is named in the report.
let handled = 0;
const stalled = [];
const rendered = (messages) => new Promise((done) => {
  handled += messages;
  const want = String(handled);
  const until = Date.now() + 5000;
  const look = () => {
    if (document.getElementById("seen").textContent === want) done();
    else if (Date.now() > until) {
      stalled.push(want);
      done();
    } else setTimeout(look, 5);
  };
  look();
});

function typed(e, value) {
  e.value = value;
  e.dispatchEvent(new Event("input", { bubbles: true }));
}

function enter(e) {
  e.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
}

export function act() {
  setTimeout(async () => {
    const $ = (id) => document.getElementById(id);
    const out = [];
    // A letter and Enter in one turn: the draft goes "" -> "x" -> ""
    // with no render between.
    typed($("draft"), "x");
    enter($("draft"));
    await rendered(2);
    out.push(`typed=[${$("draft").value}]`);
    // A paste and Enter in one turn.
    typed($("draft"), "pasted text");
    enter($("draft"));
    await rendered(2);
    out.push(`pasted=[${$("draft").value}]`);
    // A click on the box, which the component holds off.
    $("box").click();
    await rendered(1);
    out.push(`box=${$("box").checked}`);
    // A pick of b, which the component does not take.
    $("pick").value = "b";
    $("pick").dispatchEvent(new Event("change", { bubbles: true }));
    await rendered(1);
    out.push(`pick=${$("pick").value}`);
    // A letter typed in the middle of the note: the render after it
    // sends the value the field holds, which must not be written to it,
    // or a browser may move the caret. The field's own value accessor,
    // in front of the prototype's, counts the writes.
    const n = $("note");
    const own = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value");
    let writes = 0;
    Object.defineProperty(n, "value", {
      configurable: true,
      get() { return own.get.call(this); },
      set(v) { writes++; own.set.call(this, v); },
    });
    typed(n, "abcd");
    await rendered(1);
    n.focus();
    n.setSelectionRange(2, 2);
    n.setRangeText("X", 2, 2, "end");
    writes = 0;
    n.dispatchEvent(new Event("input", { bubbles: true }));
    await rendered(1);
    out.push(`note=${n.value} caret=${n.selectionStart} writes=${writes}`);
    if (stalled.length > 0) out.push(`no render after message ${stalled.join(",")}`);
    typed($("report-in"), out.join(" "));
  }, 0);
}
