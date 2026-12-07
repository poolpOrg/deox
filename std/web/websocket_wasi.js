// std/web's WebSocket (websocket_wasi.dx): each connection has a
// number, the browser's WebSocket, the messages it received and not
// yet taken, the task waiting for one, and how it ended. Nothing here
// rejects: an outcome is an object the program reads.

const sockets = new Map();
let next = 1;

function wakeup(s) {
  const w = s.waiter;
  s.waiter = null;
  w?.();
}

export function ws_open(url, protocols, timeoutMs) {
  const id = next++;
  let opened;
  const s = {
    ws: null, queue: [], waiter: null, state: "connecting", why: "",
    code: 1006, reason: "", timer: null, closedWaiters: [],
    opened: new Promise((r) => { opened = r; }),
  };
  s.settle = (v) => opened(v);
  sockets.set(id, s);
  try {
    s.ws = new WebSocket(url, protocols === "" ? [] : protocols.split("\n"));
  } catch (e) {
    s.state = "closed";
    opened({ error: "malformed", what: `${url}: ${e.message ?? e}` });
    return id;
  }
  s.ws.binaryType = "arraybuffer";
  if (timeoutMs > 0) {
    s.timer = setTimeout(() => {
      if (s.state !== "connecting") return;
      // Settled here, not by the close event, which a browser may not
      // fire for a connection it never made (WebKitGTK, for a port it
      // refuses to dial).
      s.why = "timeout";
      s.state = "closed";
      s.ws.close();
      opened({ error: "timeout" });
    }, timeoutMs);
  }
  s.ws.onopen = () => {
    clearTimeout(s.timer);
    s.state = "open";
    opened({ error: "", protocol: s.ws.protocol, extensions: s.ws.extensions });
  };
  s.ws.onmessage = (ev) => {
    s.queue.push(typeof ev.data === "string"
      ? { kind: "text", text: ev.data }
      : { kind: "binary", bytes: new Uint8Array(ev.data) });
    wakeup(s);
  };
  s.ws.onerror = () => {};
  s.ws.onclose = (ev) => {
    clearTimeout(s.timer);
    const was = s.state;
    s.state = "closed";
    s.code = ev.code;
    s.reason = ev.reason;
    // Before the handshake ended: the page says no more than that it
    // could not open it, unless this side stopped it.
    if (was === "connecting") opened({ error: s.why || "open" });
    wakeup(s);
    for (const r of s.closedWaiters.splice(0)) r(true);
  };
  return id;
}

export function ws_opened(id) {
  return sockets.get(id)?.opened ?? Promise.resolve({ error: "open" });
}

export function ws_abort_open(id) {
  const s = sockets.get(id);
  if (!s || s.state !== "connecting") return;
  s.why = "cancelled";
  s.state = "closed";
  s.ws.close();
  s.settle({ error: "cancelled" });
}

export function ws_next(id) {
  const s = sockets.get(id);
  if (!s) return { kind: "closed", code: 1006, reason: "" };
  if (s.queue.length > 0) return s.queue.shift();
  if (s.state === "closed") return { kind: "closed", code: s.code, reason: s.reason };
  return { kind: "none" };
}

export function ws_ready(id) {
  const s = sockets.get(id);
  if (!s || s.queue.length > 0 || s.state === "closed") return Promise.resolve();
  return new Promise((r) => { s.waiter = r; });
}

export function ws_wake(id) {
  const s = sockets.get(id);
  if (s) wakeup(s);
}

function refused(s) {
  if (!s || s.state === "closed") return "closed";
  if (s.state === "closing") return "closing";
  return "";
}

export function ws_send_text(id, data) {
  const s = sockets.get(id);
  const no = refused(s);
  if (no !== "") return no;
  s.ws.send(data);
  return "";
}

export function ws_send_bytes(id, data) {
  const s = sockets.get(id);
  const no = refused(s);
  if (no !== "") return no;
  s.ws.send(data.slice());
  return "";
}

export function ws_close(id, code, reason) {
  const s = sockets.get(id);
  const no = refused(s);
  if (no !== "") return no;
  s.state = "closing";
  s.queue.length = 0;
  s.ws.close(code, reason);
  return "";
}

export function ws_closed(id, timeoutMs) {
  const s = sockets.get(id);
  if (!s || s.state === "closed") return Promise.resolve(true);
  return new Promise((r) => {
    s.closedWaiters.push(r);
    if (timeoutMs > 0) setTimeout(() => r(false), timeoutMs);
  });
}

export function ws_free(id) {
  const s = sockets.get(id);
  if (!s) return;
  sockets.delete(id);
  if (s.ws && (s.state === "open" || s.state === "connecting")) s.ws.close();
  wakeup(s);
}
