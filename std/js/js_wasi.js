// std/js's functions (js_wasi.dx): the host's wrapper gives each the
// values the program's slots hold and holds what each returns.

export function js_global() { return globalThis; }
export function js_null() { return null; }
export function js_undefined() { return undefined; }
export function js_number(x) { return x; }
export function js_string(s) { return s; }
export function js_bool(b) { return b; }
export function js_bytes(b) { return b.slice(); }
export function js_array() { return []; }
export function js_push(a, x) { a.push(x); }
export function js_get(v, name) { return v[name]; }
export function js_set(v, name, x) { v[name] = x; }
export function js_index(v, i) { return v[i]; }
export function js_call(v, name, args) {
  const f = v[name];
  if (typeof f !== "function") throw new TypeError(`${name} is not a function`);
  return f.apply(v, args);
}
export function js_new(v, args) { return new v(...args); }
export function js_kind(v) {
  if (v === null) return "null";
  if (Array.isArray(v)) return "array";
  return typeof v;
}
export function js_f64(v) { return v; }
export function js_text(v) { return v; }
export function js_truth(v) { return v; }
const view = (v) =>
  v instanceof ArrayBuffer ? new Uint8Array(v)
  : ArrayBuffer.isView(v) ? new Uint8Array(v.buffer, v.byteOffset, v.byteLength)
  : null;
export function js_byte_len(v) { return view(v)?.length ?? -1; }
export function js_copy_bytes(v, dst) { dst.set(view(v)); }
