// The checks of page_wasi.dx, which need the document as the browser
// reads it.

// "" when the children of el serialize as the HTML html parses to, and
// what differs otherwise. Both sides are serialized by the browser, so
// that its rules (bare attributes, which characters it escapes) are the
// same on both; the HTML is parsed into an inert template, here in the
// test only: the applier under test never parses HTML.
export function same_html(el, html) {
  const t = document.createElement("template");
  t.innerHTML = html;
  const want = t.innerHTML, got = el.innerHTML;
  if (want === got) return "";
  let at = 0;
  while (at < want.length && want[at] === got[at]) at++;
  return `the document differs at ${at}: ${JSON.stringify(got.slice(Math.max(0, at - 40), at + 60))} where ui.html gives ${JSON.stringify(want.slice(Math.max(0, at - 40), at + 60))}`;
}

// The properties a page shows of each input, button and option with an
// id under el, in document order.
export function props(el) {
  const out = [];
  for (const e of el.querySelectorAll("input[id], button[id], option[id]")) {
    const input = e.tagName === "INPUT";
    out.push(`${e.id} value=${input ? e.value : ""} checked=${input ? e.checked : false} disabled=${e.disabled} selected=${e.tagName === "OPTION" ? e.selected : false}`);
  }
  return out.join("; ");
}

// How many elements under el match sel.
export function count(el, sel) { return el.querySelectorAll(sel).length; }
