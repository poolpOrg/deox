// deox.cc: syntax colours, tabs, copy buttons.
(() => {
  "use strict";

  // --- a small highlighter for deoxlang, enough for the samples ---
  const KW = new Set("fn let mut pub if else for while loop match return break continue spawn select case chan defer errdefer unsafe extern own ref weak discard or true false nil import struct enum interface type in with from where borrow link default".split(" "));
  const TY = /^(int|uint|size|u8|u16|u32|u64|i8|i16|i32|i64|f32|f64|bool|string|rune|Option|Result|Error|Ok|Err|Some|None|[A-Z][A-Za-z0-9_]*)$/;
  const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  const TOKEN = /(\/\/[^\n]*)|([rf]?"(?:\\.|[^"\\])*")|('(?:\\.|[^'\\])')|(\b\d[\d_]*(?:\.\d+)?\b)|([A-Za-z_][A-Za-z0-9_]*)(\s*\()?|([\s\S])/g;

  function highlight(src) {
    let out = "", m;
    TOKEN.lastIndex = 0;
    while ((m = TOKEN.exec(src))) {
      if (m[1]) out += `<span class="com">${esc(m[1])}</span>`;
      else if (m[2] || m[3]) out += `<span class="str">${esc(m[2] || m[3])}</span>`;
      else if (m[4]) out += `<span class="num">${m[4]}</span>`;
      else if (m[5]) {
        const w = m[5], call = m[6] || "";
        if (KW.has(w)) out += `<span class="kw">${w}</span>${esc(call)}`;
        else if (TY.test(w)) out += `<span class="ty">${w}</span>${esc(call)}`;
        else if (call) out += `<span class="fn">${w}</span>${esc(call)}`;
        else out += w;
      } else out += esc(m[7]);
    }
    return out;
  }
  document.querySelectorAll("pre.code[data-lang=dx]").forEach((pre) => {
    pre.innerHTML = highlight(pre.textContent);
  });

  // --- tabs, with arrow keys ---
  const tabs = [...document.querySelectorAll('[role="tab"]')];
  function select(tab) {
    tabs.forEach((t) => {
      const on = t === tab;
      t.setAttribute("aria-selected", on);
      t.tabIndex = on ? 0 : -1;
      document.getElementById(t.getAttribute("aria-controls")).hidden = !on;
    });
  }
  tabs.forEach((t, i) => {
    t.addEventListener("click", () => select(t));
    t.addEventListener("keydown", (e) => {
      const d = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
      if (!d) return;
      const next = tabs[(i + d + tabs.length) % tabs.length];
      select(next);
      next.focus();
    });
  });

  // --- the job picker of for-you.html: one job at a time, kept in the
  // address's #fragment. Without JavaScript every job is on the page.
  const picker = document.getElementById("job-select");
  const jobs = [...document.querySelectorAll("section.job")];
  if (picker && jobs.length) {
    const show = (id) => {
      const all = id === "all";
      const job = jobs.find((s) => s.id === id) || jobs[0];
      jobs.forEach((s) => (s.hidden = !all && s !== job));
      picker.value = all ? "all" : job.id;
    };
    picker.parentElement.hidden = false;
    picker.addEventListener("change", () => {
      history.replaceState(null, "", "#" + picker.value);
      show(picker.value);
    });
    window.addEventListener("hashchange", () => show(location.hash.slice(1)));
    show(location.hash.slice(1));
  }

  // --- copy buttons ---
  document.querySelectorAll("[data-copy]").forEach((b) => {
    b.addEventListener("click", async () => {
      const text = document.getElementById(b.dataset.copy).textContent;
      try {
        await navigator.clipboard.writeText(text);
        b.textContent = "Copied";
      } catch {
        b.textContent = "Error";
      }
      setTimeout(() => (b.textContent = "Copy"), 1400);
    });
  });

})();
