// deox.cc/playground: the program goes to the service at api/ (cmd/deox-play),
// which answers with a WebAssembly module or the compiler's errors; the
// module runs here through the host the service serves (deox_host.js),
// with the files of the panel under / and the arguments of the box.
// Examples come from examples/index.json, which build.py writes with each
// one's preset from presets.json: its arguments, files and standard input.
// An exercise of the course (docs/course.md) opens its starter with its
// tests in tabs of their own, read only; the service builds them with
// deox web -test (api/test), and deox_test.js runs each test in a fresh
// instance of the module. A page program, one whose build wrote the
// standard library's JavaScript (the service lists it in X-Deox-JS),
// runs in a frame with no origin above the output (docs/playground-pages.md).

const API = "api";
const DEFAULT = "examples/hello/hello.dx";
const TEXT_LIMIT = 256 * 1024; // a file the program wrote is shown as text below this

const $ = (id) => document.getElementById(id);
const src = $("src"), out = $("out"), status = $("status"), args = $("args"), stdin = $("stdin");
const select = $("example"), runButton = $("run"), fmtButton = $("fmt"), shareButton = $("share");
const filesBox = $("files"), filesSummary = $("files-summary");
const testsArea = $("tests"), testTabs = $("test-tabs"), srcTab = $("src-name");
const inputs = $("inputs"), inputsToggle = $("inputs-toggle");
const pageBox = $("page");

let examples = [];
// The host and the test runner, imported once for each version.
const hosts = new Map();
let running = false;
// The exercise open, { tests: [{ name, text }] }, or null for a program.
let exercise = null;
// The program of several files open, a page program of examples/:
// { name, files: [{ name, text }], at }, at the file in the editor; or
// null for a program of one file.
let pkg = null;
// The files under /: name -> { text } or { bytes }, and whether the last run wrote it.
const files = new Map();
const written = new Set();

const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true });

// ---- the program's source: an example, a shared link, or the last one typed ----

const b64 = {
  encode: (s) => btoa(String.fromCharCode(...encoder.encode(s))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, ""),
  decode: (s) => new TextDecoder().decode(Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0))),
};

function setSource(text, name) {
  src.value = text;
  $("src-name").textContent = name;
  try { localStorage.setItem("playground.src", text); localStorage.setItem("playground.name", name); } catch {}
}

// ---- a program of several files: a tab a file, each editable ----

function setPackage(p) {
  pkg = null;
  if (p && p.files && p.files.length) {
    // Before pkg is set, so that it drops an exercise's tabs and leaves
    // the files alone.
    setExercise(null);
    pkg = { name: p.name || "main", files: p.files.map((f) => ({ name: String(f.name), text: String(f.text) })), at: 0 };
    src.value = pkg.files[0].text;
    srcTab.textContent = pkg.files[0].name;
    for (const [i, f] of pkg.files.entries()) {
      if (i === 0) continue;
      const b = document.createElement("button");
      b.type = "button";
      b.className = "tab";
      b.setAttribute("role", "tab");
      b.textContent = f.name;
      b.title = "A file of the program";
      b.addEventListener("click", () => showFile(i));
      testTabs.append(b);
    }
    showFile(0);
  }
  savePackage();
}

function showFile(i) {
  if (pkg.files[pkg.at]) pkg.files[pkg.at].text = src.value;
  pkg.at = i;
  src.value = pkg.files[i].text;
  src.hidden = false;
  testsArea.hidden = true;
  const tabs = [srcTab, ...testTabs.children];
  tabs.forEach((b, k) => { b.classList.toggle("on", k === i); b.setAttribute("aria-selected", String(k === i)); });
  savePackage();
}

// The files as the editor has them, by name, as /api/compile takes them.
function packageFiles() {
  pkg.files[pkg.at].text = src.value;
  return Object.fromEntries(pkg.files.map((f) => [f.name, f.text]));
}

function savePackage() {
  try { localStorage.setItem("playground.pkg", pkg ? JSON.stringify(pkg) : ""); } catch {}
}

// ---- an exercise: the starter in the editor, its tests in tabs ----

function showTab(i) {
  if (pkg) { showFile(i + 1); return; }
  // -1 is the starter; otherwise the test file at i, read only.
  src.hidden = i >= 0;
  testsArea.hidden = i < 0;
  if (i >= 0) testsArea.value = exercise.tests[i].text;
  const tabs = [srcTab, ...testTabs.children];
  tabs.forEach((b, k) => { b.classList.toggle("on", k - 1 === i); b.setAttribute("aria-selected", String(k - 1 === i)); });
}

function setExercise(ex) {
  exercise = ex && ex.tests && ex.tests.length ? ex : null;
  testTabs.textContent = "";
  runButton.textContent = exercise ? "Run the tests" : "Run";
  for (const [i, t] of (exercise ? exercise.tests : []).entries()) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "tab";
    b.setAttribute("role", "tab");
    b.textContent = t.name;
    b.title = "The tests that grade the exercise: read only";
    b.addEventListener("click", () => showTab(i));
    testTabs.append(b);
  }
  showTab(-1);
  try { localStorage.setItem("playground.exercise", exercise ? JSON.stringify(exercise) : ""); } catch {}
}

// ---- the inputs drawer: arguments, standard input and files ----

// The button says how many inputs the program is given, so that an
// example's arguments and files are not a surprise behind a closed drawer.
function markInputs() {
  const n = (args.value.trim() ? 1 : 0) + (stdin.value ? 1 : 0) + files.size;
  inputsToggle.textContent = n ? `Inputs (${n})` : "Inputs";
}

function showInputs(open) {
  inputs.hidden = !open;
  inputsToggle.setAttribute("aria-expanded", String(open));
  if (open) $("inputs-close").focus(); else inputsToggle.focus();
}

function applyPreset(e) {
  const p = (e && e.preset) || {};
  args.value = p.args ?? (e && /\bselftest\b/.test(src.value) ? "selftest" : "");
  stdin.value = p.stdin ?? "";
  files.clear();
  written.clear();
  for (const [name, text] of Object.entries(p.files ?? {})) files.set(name, { text });
  renderFiles();
}

async function loadExample(file) {
  const page = examples.find((e) => e.kind === "page" && (e.file === file || e.files.includes(file)));
  if (page) {
    const sources = [];
    for (const f of page.files) {
      const r = await fetch(f);
      if (!r.ok) throw new Error(`${f}: ${r.status}`);
      sources.push({ name: f.split("/").pop(), text: await r.text() });
    }
    setPackage({ name: page.name, files: sources });
    const at = page.files.indexOf(file);
    if (at > 0) showFile(at);
    applyPreset(page);
    const url = new URL(location);
    url.searchParams.set("example", page.file);
    url.hash = "";
    history.replaceState(null, "", url);
    return page.file;
  }
  setPackage(null);
  const r = await fetch(file);
  if (!r.ok) throw new Error(`${file}: ${r.status}`);
  const text = await r.text();
  const entry = examples.find((e) => e.file === file);
  let ex = null;
  if (entry && entry.kind === "exercise") {
    const tests = [];
    for (const t of entry.tests) {
      const tr = await fetch(t);
      if (!tr.ok) throw new Error(`${t}: ${tr.status}`);
      tests.push({ name: t.split("/").pop(), text: await tr.text() });
    }
    ex = { tests };
  }
  setSource(text, file.split("/").pop());
  setExercise(ex);
  applyPreset(entry);
  const url = new URL(location);
  url.searchParams.set("example", file);
  url.hash = "";
  history.replaceState(null, "", url);
  return file;
}

async function loadExamples() {
  try {
    examples = await (await fetch("examples/index.json")).json();
  } catch {
    select.innerHTML = '<option value="">no examples: run build.py</option>';
    return;
  }
  select.innerHTML = "";
  const option = (e, text) => {
    const o = document.createElement("option");
    o.value = e.file;
    o.textContent = e.wasm ? text + (e.fails ? " (does not compile, on purpose)" : "") : `${e.name} (not for the browser${e.why ? ": " + e.why : ""})`;
    o.disabled = !e.wasm;
    return o;
  };
  // The menu opens with a few programs to read first, in the order
  // presets.json gives them; everything else follows, under "More examples".
  const start = document.createElement("optgroup");
  start.label = "Start here";
  for (const e of examples.filter((e) => e.first).sort((a, b) => a.first - b.first)) start.append(option(e, e.title));
  if (start.children.length) select.append(start);
  const labels = { page: "pages, drawn above the output", exercise: "exercises of the course", example: "examples/", snippet: "from the pages", doc: "from the tutorial and the reference" };
  for (const kind of ["page", "exercise", "example", "snippet", "doc"]) {
    const group = document.createElement("optgroup");
    group.label = `More examples: ${labels[kind]}`;
    for (const e of examples.filter((e) => e.kind === kind && !e.first)) group.append(option(e, e.title ? `${e.name} — ${e.title}` : e.name));
    select.append(group);
  }
  const custom = document.createElement("option");
  custom.value = "";
  custom.textContent = "your program";
  select.prepend(custom);
}

async function initialSource() {
  const params = new URLSearchParams(location.search);
  const hash = new URLSearchParams(location.hash.slice(1));
  if (hash.get("state")) {
    try {
      const s = JSON.parse(b64.decode(hash.get("state")));
      setPackage(null);
      setSource(s.src || "", s.name || "shared.dx");
      setExercise(s.tests ? { tests: s.tests } : null);
      if (s.pkg) setPackage(s.pkg);
      say("a shared program is someone else's code: what you type into it, or give it in Inputs, can be sent elsewhere");
      args.value = s.args || "";
      stdin.value = s.stdin || "";
      files.clear();
      for (const [name, text] of Object.entries(s.files || {})) files.set(name, { text });
      renderFiles();
      select.value = "";
      return;
    } catch {}
  }
  const example = params.get("example");
  if (example) {
    try { select.value = await loadExample(example); return; } catch (e) { say(String(e), true); }
  }
  let savedPkg = null;
  try { savedPkg = JSON.parse(localStorage.getItem("playground.pkg") || "null"); } catch {}
  if (savedPkg) {
    setPackage(savedPkg);
    if (savedPkg.at > 0 && savedPkg.at < pkg.files.length) showFile(savedPkg.at);
    const entry = examples.find((e) => e.kind === "page" && e.name === pkg.name);
    applyPreset(entry);
    select.value = "";
    return;
  }
  let saved = null;
  try { saved = localStorage.getItem("playground.src"); } catch {}
  if (saved) {
    let name = "main.dx";
    try { name = localStorage.getItem("playground.name") || name; } catch {}
    setSource(saved, name);
    let ex = null;
    try { ex = JSON.parse(localStorage.getItem("playground.exercise") || "null"); } catch {}
    setExercise(ex);
    applyPreset(examples.find((e) => e.file.endsWith("/" + name)));
    select.value = "";
    return;
  }
  try { select.value = await loadExample(DEFAULT); } catch (e) { say(String(e), true); }
}

// ---- the files panel ----

function renderFiles() {
  filesBox.textContent = "";
  for (const [name, f] of files) {
    const row = document.createElement("div");
    row.className = "file" + (written.has(name) ? " written" : "");
    const head = document.createElement("div");
    head.className = "file-head";
    const nameInput = document.createElement("input");
    nameInput.value = name;
    nameInput.spellcheck = false;
    nameInput.setAttribute("aria-label", "File name");
    nameInput.addEventListener("change", () => {
      const to = nameInput.value.trim().replace(/^\/+/, "");
      if (!to || to === name) { nameInput.value = name; return; }
      files.delete(name);
      files.set(to, f);
      renderFiles();
    });
    const note = document.createElement("span");
    note.textContent = f.bytes ? `${f.bytes.length} bytes, binary` : written.has(name) ? "written by the program" : "";
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "btn btn-small";
    remove.textContent = "Remove";
    remove.addEventListener("click", () => { files.delete(name); written.delete(name); renderFiles(); });
    head.append(nameInput, note);
    if (f.bytes) {
      const a = document.createElement("a");
      a.className = "btn btn-small";
      a.textContent = "Download";
      a.download = name.split("/").pop();
      a.href = URL.createObjectURL(new Blob([f.bytes]));
      head.append(a);
    }
    head.append(remove);
    row.append(head);
    if (!f.bytes) {
      const body = document.createElement("textarea");
      body.className = "editor small";
      body.spellcheck = false;
      body.value = f.text;
      body.setAttribute("aria-label", `The content of ${name}`);
      body.addEventListener("input", () => { f.text = body.value; written.delete(name); row.classList.remove("written"); note.textContent = ""; });
      row.append(body);
    }
    filesBox.append(row);
  }
  filesSummary.textContent = files.size === 0 ? "Files (none)" : `Files (${files.size})`;
  markInputs();
}

function addFile() {
  let name = "new.txt", k = 1;
  while (files.has(name)) name = `new${++k}.txt`;
  files.set(name, { text: "" });
  renderFiles();
  $("files-panel").open = true;
  if (inputs.hidden) showInputs(true);
  const inputs = filesBox.querySelectorAll("input");
  inputs[inputs.length - 1].focus();
}

// The files as the program left them: what it wrote or changed replaces
// what the panel had, as text when it reads as text.
function takeFiles(result) {
  let n = 0;
  for (const [path, data] of Object.entries(result)) {
    const name = path.replace(/^\/+/, "");
    const had = files.get(name);
    if (had && had.text !== undefined && encoder.encode(had.text).length === data.length) {
      let same = true;
      const was = encoder.encode(had.text);
      for (let i = 0; i < data.length && same; i++) same = was[i] === data[i];
      if (same) continue;
    }
    if (had && had.bytes && had.bytes.length === data.length && had.bytes.every((b, i) => b === data[i])) continue;
    let entry = { bytes: data };
    if (data.length <= TEXT_LIMIT && !data.includes(0)) {
      try { entry = { text: decoder.decode(data) }; } catch {}
    }
    files.set(name, entry);
    written.add(name);
    n++;
  }
  for (const name of [...files.keys()]) {
    if (!(("/" + name) in result) && !(name in result)) { files.delete(name); written.delete(name); }
  }
  renderFiles();
  return n;
}

// ---- arguments: split on spaces, with quotes for an argument that has one ----

function argv() {
  const list = [];
  const re = /"([^"]*)"|'([^']*)'|(\S+)/g;
  let m;
  while ((m = re.exec(args.value))) list.push(m[1] ?? m[2] ?? m[3]);
  return list;
}

// ---- output ----

function clear() { out.textContent = ""; }
function append(text, cls) {
  const s = document.createElement("span");
  if (cls) s.className = cls;
  s.textContent = text;
  out.append(s);
  out.scrollTop = out.scrollHeight;
}
function say(text, isError) {
  status.textContent = text;
  status.classList.toggle("err", !!isError);
}

// ---- compile and run ----

async function compile(source, route = "compile", type = "text/plain") {
  const t0 = performance.now();
  let r;
  try {
    r = await fetch(`${API}/${route}`, { method: "POST", headers: { "Content-Type": type }, body: source });
  } catch (e) {
    throw new Error("the playground service is not reachable; the program cannot be compiled here");
  }
  const ms = Math.round(performance.now() - t0);
  if (r.status === 422) return { errors: await r.text(), ms };
  if (!r.ok) throw new Error(`compiling failed: ${r.status} ${(await r.text()).trim()}`);
  return { wasm: await r.arrayBuffer(), ms, cached: r.headers.get("X-Cache") === "hit", js: jsList(r.headers.get("X-Deox-JS")), version: versionOf(r.headers.get("X-Deox-Version")) };
}

// versionOf reads X-Deox-Version, the version of the build's JavaScript
// the service serves at api/js/VERSION/: the standard library's, the
// host (deox_host.js) and the test runner (deox_test.js). A service
// from before sends none, and its host is at api/ itself.
function versionOf(header) {
  return /^[0-9a-f]{16}$/.test(header || "") ? header : "";
}

// jsURL is where the service serves name (deox_host.js, deox_test.js)
// of a build of that version, relative to this page.
function jsURL(name, version) {
  return version ? `./${API}/js/${version}/${name}` : `./${API}/${name}`;
}

function importOnce(url) {
  if (!hosts.has(url)) hosts.set(url, import(url));
  return hosts.get(url);
}

// jsList reads X-Deox-JS, "dom/dom_wasi.js@VERSION,...": the standard
// library's JavaScript the module imports, each served at
// api/js/VERSION/PATH. Anything else in it is left out.
function jsList(header) {
  const list = [];
  for (const entry of (header || "").split(",")) {
    const m = /^([a-z][a-z0-9_]*\/[a-z][a-z0-9_]*\.js)@([0-9a-f]{16})$/.exec(entry.trim());
    if (m) list.push({ path: m[1], version: m[2] });
  }
  return list;
}

// ---- a page program: a frame with no origin ----
//
// The frame is sandbox="allow-scripts" and nothing else, so its origin
// is opaque: it cannot read this page, its storage or its cookies, nor
// navigate it, open a window, raise a dialog, post a form or download.
// Its document is the one frameDocument writes, never the program's:
// a policy that lets script come from the service's api/ alone (and
// the bootstrap below, by its nonce), allows WebAssembly, and connects
// nowhere; an empty body; and the bootstrap. The bootstrap says it is
// ready, takes the module and what the program is given in one
// message from this page, imports the host and the standard library's
// JavaScript from the service, and runs the program, posting back what
// it prints and how it ends. A message here counts only when it comes
// from the frame of the last Run, and is only ever shown as text.

// frameMain is the bootstrap, run in the frame: its source is written
// into the frame's document, so it may use nothing from this file.
function frameMain() {
  const post = (m) => parent.postMessage(m, "*");
  // An opaque origin has no localStorage: reading it throws. The
  // program gets a store in memory in its place, gone at the next Run.
  const store = (() => {
    const m = new Map();
    return {
      getItem: (k) => (m.has(String(k)) ? m.get(String(k)) : null),
      setItem: (k, v) => { m.set(String(k), String(v)); },
      removeItem: (k) => { m.delete(String(k)); },
      clear: () => m.clear(),
      key: (i) => [...m.keys()][i] ?? null,
      get length() { return m.size; },
    };
  })();
  for (const name of ["localStorage", "sessionStorage"]) {
    try { Object.defineProperty(globalThis, name, { value: store, configurable: true }); } catch {}
  }
  const types = { txt: "text/plain; charset=utf-8", html: "text/html; charset=utf-8", css: "text/css; charset=utf-8", js: "text/javascript; charset=utf-8", json: "application/json", svg: "image/svg+xml", png: "image/png" };
  let begun = false;
  addEventListener("message", async (e) => {
    if (e.source !== parent || begun) return;
    begun = true;
    const m = e.data;
    // web.get of a relative path is answered from the program's files;
    // any other address fails as a fetch the page refuses does. No
    // request leaves the frame, which its policy forbids anyway.
    // A request's signal is kept as fetch keeps it: one aborted before
    // or while it is answered fails, as a cancelled request does.
    globalThis.fetch = (input, init = {}) => new Promise((resolve, reject) => {
      const signal = init.signal;
      const abort = () => reject(signal.reason ?? new DOMException("The request was aborted", "AbortError"));
      if (signal?.aborted) return abort();
      signal?.addEventListener("abort", abort, { once: true });
      setTimeout(() => {
        if (signal?.aborted) return;
        signal?.removeEventListener("abort", abort);
        // std/web makes a relative path absolute against the page's
        // address, document.baseURI, which in this srcdoc frame is the
        // playground's. Such an address is the program's relative path
        // again, but only when the URL parser, which resolves dot
        // segments, encoded ones included, puts it at the frame's origin,
        // with no user or password, under the frame's base directory,
        // whose path ends with "/". Any other address stays refused.
        let path = input;
        if (typeof path === "string" && /^[a-z][a-z0-9+.-]*:/i.test(path)) {
          const base = new URL(".", document.baseURI);
          let u = null;
          try { u = new URL(path); } catch {}
          if (u && u.origin === base.origin && u.username === "" && u.password === "" && u.pathname.startsWith(base.pathname)) {
            path = u.pathname.slice(base.pathname.length);
          }
        }
        if (typeof path !== "string" || /^[a-z][a-z0-9+.-]*:/i.test(path) || path.startsWith("//")) return reject(new TypeError("Failed to fetch"));
        const name = path.replace(/[?#].*$/, "").replace(/^(\.?\/)+/, "");
        if (!Object.hasOwn(m.files, name)) return resolve(new Response("404 page not found\n", { status: 404, statusText: "Not Found", headers: { "Content-Type": types.txt } }));
        resolve(new Response(m.files[name], { status: 200, statusText: "OK", headers: { "Content-Type": types[name.split(".").pop()] ?? "application/octet-stream" } }));
      }, 0);
    });
    try {
      const host = await import(m.version ? `${m.api}js/${m.version}/deox_host.js` : m.api + "host.js");
      const js = {};
      for (const f of m.js) js[f.path] = await import(`${m.api}js/${f.version}/${f.path}`);
      const input = {};
      for (const [name, data] of Object.entries(m.files)) input["/" + name] = data;
      const r = await host.run(m.wasm, {
        args: m.args, stdin: m.stdin, files: input, js,
        stdout: (text) => post({ kind: "stdout", text }),
        stderr: (text) => post({ kind: "stderr", text }),
      });
      post({ kind: "done", code: r.code, jspi: !!r.jspi, files: r.files || {} });
    } catch (err) {
      post({ kind: "error", text: String((err && err.message) || err) });
    }
  });
  post({ kind: "ready" });
}

function frameDocument(api, nonce) {
  // api is an absolute URL from new URL(): it holds no quote, space or
  // semicolon, which it percent-encodes.
  const policy = [
    "default-src 'none'",
    `script-src ${api} 'nonce-${nonce}' 'wasm-unsafe-eval'`,
    "style-src 'unsafe-inline'",
    "img-src data:",
    "base-uri 'none'",
    "form-action 'none'",
  ].join("; ");
  return `<!doctype html><html lang="en"><head><meta charset="utf-8">` +
    `<meta http-equiv="Content-Security-Policy" content="${policy}">` +
    // No referrer on what the frame asks for, and no DNS prefetch,
    // which no policy governs: Chromium does not let a page turn it on
    // again once it is off.
    `<meta name="referrer" content="no-referrer"><meta http-equiv="x-dns-prefetch-control" content="off">` +
    `<style>body { font-family: system-ui, sans-serif; margin: 12px; }</style></head><body>` +
    `<script type="module" nonce="${nonce}">(${frameMain.toString()})();</script></body></html>`;
}

// The frame of the last Run: { el, ready, wasm, ... }, or null.
let page = null;

function dropPage() {
  if (page) { clearTimeout(page.timer); page.el.remove(); }
  page = null;
  pageBox.hidden = true;
  pageBox.parentElement.classList.remove("has-page");
}

function runPage(c, args, files) {
  dropPage();
  const nonceBytes = crypto.getRandomValues(new Uint8Array(18));
  const nonce = btoa(String.fromCharCode(...nonceBytes));
  const api = new URL(API + "/", location.href).href;
  const el = document.createElement("iframe");
  el.setAttribute("sandbox", "allow-scripts");
  // A navigation of the frame must not carry this page's address, which
  // for a shared program holds its source and its inputs.
  el.setAttribute("referrerpolicy", "no-referrer");
  el.title = "The program's page";
  el.srcdoc = frameDocument(api, nonce);
  // A program that only computes with js has nothing to show; it runs
  // in a frame all the same, hidden.
  const draws = c.js.some((f) => f.path === "dom/dom_wasi.js");
  page = { el, ready: false, c, t0: 0, message: { api, version: c.version, js: c.js, wasm: c.wasm, args, stdin: stdin.value, files } };
  page.timer = setTimeout(() => {
    if (page && page.el === el && !page.ready) say("the program's page did not start", true);
  }, 10000);
  // What no policy and no sandbox token stops: the frame navigating
  // itself (location, a link without a target, a meta refresh). That
  // request leaves before anything here can see it, and may carry what
  // the program was given; what follows it is stopped: the first load
  // is the frame's own document, and a second one drops the frame.
  let loads = 0;
  el.addEventListener("load", () => {
    if (++loads < 2 || !page || page.el !== el) return;
    dropPage();
    append("the program's page navigated its frame away from the playground's document; the frame is stopped\n", "err");
    say("stopped: the program's page navigated away", true);
  });
  pageBox.append(el);
  pageBox.hidden = !draws;
  pageBox.parentElement.classList.toggle("has-page", draws);
  say(`compiled in ${c.ms} ms${c.cached ? ", cached" : ""}; starting the page…`);
}

addEventListener("message", (e) => {
  if (!page || e.source !== page.el.contentWindow) return;
  const m = e.data;
  if (!m || typeof m !== "object") return;
  const c = page.c;
  switch (m.kind) {
    case "ready":
      if (page.ready) return;
      page.ready = true;
      page.t0 = performance.now();
      page.el.contentWindow.postMessage(page.message, "*", [page.message.wasm]);
      page.message = null;
      say(`compiled in ${c.ms} ms${c.cached ? " (cached)" : ""}; running in the page above, until it ends or Run starts it again`);
      break;
    case "stdout":
    case "stderr":
      append(String(m.text), m.kind === "stderr" ? "err" : "");
      break;
    case "done": {
      const ms = Math.round(performance.now() - page.t0);
      const code = Number(m.code);
      const parts = [`compiled in ${c.ms} ms${c.cached ? " (cached)" : ""}`, `ran in ${ms} ms`, `exited with status ${code}`];
      const result = {};
      for (const [path, data] of Object.entries(m.files && typeof m.files === "object" ? m.files : {})) {
        if (data instanceof Uint8Array) result[path] = data;
      }
      const wrote = takeFiles(result);
      if (wrote) parts.push(`wrote ${wrote} file${wrote > 1 ? "s" : ""}: see Inputs`);
      if (!m.jspi) parts.push("no JSPI in this browser (Inputs, About)");
      say(parts.join(", "), code !== 0);
      break;
    }
    case "error":
      append(String(m.text) + "\n", "err");
      say("could not run the program", true);
      break;
  }
});

// runTests builds the exercise, the starter as edited and its tests, and
// runs each test in a fresh instance, printing what deox test prints.
async function runTests() {
  const body = { files: { [srcTab.textContent]: src.value } };
  for (const t of exercise.tests) body.files[t.name] = t.text;
  const c = await compile(JSON.stringify(body), "test", "application/json");
  if (c.errors) {
    append(c.errors, "err");
    say(`the compiler refused it (${c.ms} ms)`, true);
    return;
  }
  const tester = await importOnce(jsURL("deox_test.js", c.version));
  say(`compiled in ${c.ms} ms${c.cached ? ", cached" : ""}; running the tests…`);
  const r = await tester.runTests(c.wasm, {
    stdout: (t) => append(t, t.startsWith("FAIL") || t.startsWith("     ") ? "err" : ""),
  });
  const total = r.names.length;
  say(`compiled in ${c.ms} ms${c.cached ? " (cached)" : ""}; ${r.passed} of ${total} test${total === 1 ? "" : "s"} pass` +
    (r.failed === 0 ? ": the exercise is done" : ""), r.failed > 0);
}

async function run() {
  if (running) return;
  running = true;
  runButton.disabled = true;
  clear();
  dropPage();
  say("compiling…");
  try {
    if (exercise) {
      await runTests();
      return;
    }
    const c = pkg ? await compile(JSON.stringify({ files: packageFiles() }), "compile", "application/json") : await compile(src.value);
    if (c.errors) {
      append(c.errors, "err");
      say(`the compiler refused it (${c.ms} ms)`, true);
      return;
    }
    const name = pkg ? pkg.name : $("src-name").textContent.replace(/\.dx$/, "") || "main";
    if (c.js.length) {
      const given = {};
      for (const [n, f] of files) given[n] = f.bytes ?? f.text;
      runPage(c, [name, ...argv()], given);
      return;
    }
    const host = await importOnce(jsURL("deox_host.js", c.version));
    say(`compiled in ${c.ms} ms${c.cached ? ", cached" : ""}; running…`);
    const input = {};
    for (const [n, f] of files) input["/" + n] = f.bytes ?? f.text;
    const t0 = performance.now();
    const r = await host.run(c.wasm, {
      args: [name, ...argv()],
      stdin: stdin.value,
      files: input,
      stdout: (t) => append(t, ""),
      stderr: (t) => append(t, "err"),
    });
    const ms = Math.round(performance.now() - t0);
    const wrote = takeFiles(r.files || {});
    const parts = [`compiled in ${c.ms} ms${c.cached ? " (cached)" : ""}`, `ran in ${ms} ms`, `exited with status ${r.code}`];
    if (wrote) parts.push(`wrote ${wrote} file${wrote > 1 ? "s" : ""}: see Inputs`);
    if (!r.jspi) parts.push("no JSPI in this browser (Inputs, About)");
    say(parts.join(", "), r.code !== 0);
  } catch (e) {
    append(String(e.message || e) + "\n", "err");
    say("could not run the program", true);
  } finally {
    running = false;
    runButton.disabled = false;
  }
}

async function format() {
  let r;
  try {
    r = await fetch(`${API}/fmt`, { method: "POST", headers: { "Content-Type": "text/plain" }, body: src.value });
  } catch {
    say("the playground service is not reachable", true);
    return;
  }
  const text = await r.text();
  if (r.status === 422) {
    clear();
    append(text, "err");
    say("deox fmt refused it", true);
    return;
  }
  if (!r.ok) { say(`formatting failed: ${r.status}`, true); return; }
  const at = src.selectionStart;
  if (pkg) { src.value = text; pkg.files[pkg.at].text = text; savePackage(); } else setSource(text, $("src-name").textContent);
  src.selectionStart = src.selectionEnd = Math.min(at, text.length);
  say("formatted as deox fmt would");
}

async function share() {
  const state = { src: src.value, name: $("src-name").textContent, args: args.value, stdin: stdin.value, files: {} };
  if (exercise) state.tests = exercise.tests;
  if (pkg) state.pkg = { name: pkg.name, files: Object.entries(packageFiles()).map(([name, text]) => ({ name, text })) };
  for (const [n, f] of files) if (f.text !== undefined) state.files[n] = f.text;
  const url = new URL(location);
  url.search = "";
  url.hash = "state=" + b64.encode(JSON.stringify(state));
  history.replaceState(null, "", url);
  try {
    await navigator.clipboard.writeText(url.toString());
    say("the address of this program, with its arguments and files, is in the clipboard");
  } catch {
    say("the address bar now holds this program, with its arguments and files");
  }
}

// ---- wiring ----

runButton.addEventListener("click", run);
fmtButton.addEventListener("click", format);
shareButton.addEventListener("click", share);
$("add-file").addEventListener("click", addFile);
inputsToggle.addEventListener("click", () => showInputs(inputs.hidden));
$("inputs-close").addEventListener("click", () => showInputs(false));
args.addEventListener("input", markInputs);
stdin.addEventListener("input", markInputs);
srcTab.addEventListener("click", () => showTab(-1));
select.addEventListener("change", async () => {
  if (!select.value) { if (!pkg) setExercise(null); return; }
  try { await loadExample(select.value); clear(); say(pkg ? "loaded, a tab a file, with its files; run it" : "loaded, with its arguments and files; run it"); } catch (e) { say(String(e), true); }
});
src.addEventListener("input", () => {
  select.value = "";
  if (pkg) { pkg.files[pkg.at].text = src.value; savePackage(); return; }
  try { localStorage.setItem("playground.src", src.value); } catch {}
});
src.addEventListener("keydown", (e) => {
  if (e.key === "Tab" && !e.shiftKey) {
    e.preventDefault();
    const [a, b] = [src.selectionStart, src.selectionEnd];
    src.setRangeText("    ", a, b, "end");
    src.dispatchEvent(new Event("input"));
  }
});
document.addEventListener("keydown", (e) => {
  if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); run(); }
  if (e.key === "Escape" && !inputs.hidden) showInputs(false);
});

await loadExamples();
await initialSource();
markInputs();
