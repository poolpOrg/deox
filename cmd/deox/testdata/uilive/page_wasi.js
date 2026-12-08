// The acts of page_wasi.dx, each in one turn, as a person's would be
// at speed: what is typed and the key that sends it, a paste and Enter,
// a click on a box, a pick in a select, a letter typed in the middle of
// a field. After each, a pause for the render, then what the element
// holds is noted. The report goes back through the report field.

const pause = () => new Promise((done) => setTimeout(done, 100));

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
    await pause();
    out.push(`typed=[${$("draft").value}]`);
    // A paste and Enter in one turn.
    typed($("draft"), "pasted text");
    enter($("draft"));
    await pause();
    out.push(`pasted=[${$("draft").value}]`);
    // A click on the box, which the component holds off.
    $("box").click();
    await pause();
    out.push(`box=${$("box").checked}`);
    // A pick of b, which the component does not take.
    $("pick").value = "b";
    $("pick").dispatchEvent(new Event("change", { bubbles: true }));
    await pause();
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
    await pause();
    n.focus();
    n.setSelectionRange(2, 2);
    n.setRangeText("X", 2, 2, "end");
    writes = 0;
    n.dispatchEvent(new Event("input", { bubbles: true }));
    await pause();
    out.push(`note=${n.value} caret=${n.selectionStart} writes=${writes}`);
    typed($("report-in"), out.join(" "));
  }, 0);
}
