// std/web's fetch (web_wasi.dx): each request has a number, its
// AbortController and the promise of its outcome. The outcome is an
// object, never a rejection, so that the program tells a timeout, a
// cancel, a request fetch refuses and a fetch that failed apart.

const fetches = new Map();
let next = 1;

export function web_start(method, url, heads, body, timeoutMs, follow) {
  const id = next++;
  const f = { ctl: new AbortController(), why: "", timer: null, promise: null };
  fetches.set(id, f);
  if (timeoutMs > 0) {
    f.timer = setTimeout(() => {
      f.why = "timeout";
      f.ctl.abort();
    }, timeoutMs);
  }
  // Everything that reads the module's memory happens before the first
  // await: body is a view of it, and the memory may grow meanwhile.
  const headers = new Headers();
  const lines = heads.split("\n");
  let refused = null;
  for (let i = 0; i + 1 < lines.length; i += 2) {
    try {
      headers.append(lines[i], lines[i + 1]);
    } catch (e) {
      refused ??= `header ${lines[i]}: ${e.message ?? e}`;
    }
  }
  const init = { method, headers, signal: f.ctl.signal, redirect: follow ? "follow" : "error" };
  if (method !== "GET" && method !== "HEAD") init.body = body.slice();
  f.promise = (async () => {
    if (refused !== null) return { error: "malformed", what: refused };
    try {
      const r = await fetch(url, init);
      const data = new Uint8Array(await r.arrayBuffer());
      let hs = "";
      for (const [k, v] of r.headers) hs += k + "\n" + v + "\n";
      return { error: "", status: r.status, reason: r.statusText, url: r.url, headers: hs, body: data };
    } catch (e) {
      // What the page will not say (a refused connection, CORS, a
      // refused redirect): no more than that it failed.
      return { error: f.why || "fetch" };
    } finally {
      clearTimeout(f.timer);
    }
  })();
  return id;
}

export function web_wait(id) {
  const f = fetches.get(id);
  if (!f) return Promise.resolve({ error: "fetch" });
  return f.promise.finally(() => fetches.delete(id));
}

// The page's address, against which a relative URL is made absolute,
// as fetch makes it.
export function web_base() {
  if (typeof document !== "undefined") return document.baseURI;
  return globalThis.location?.href ?? "";
}

export function web_abort(id) {
  const f = fetches.get(id);
  if (!f || f.why !== "") return;
  f.why = "cancelled";
  f.ctl.abort();
}
