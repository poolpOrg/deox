// The host of a deox WebAssembly program (-target wasi/wasm32) in a
// web page, or in node: WASI preview 1 over what a page has, and the
// browser's fetch (std/web). `deox web` writes it beside the module and
// a page that runs it; anything else may import it:
//
//   import { run } from "./deox_host.js";
//   const code = await run(await (await fetch("app.wasm")).arrayBuffer(), {
//     args: ["app", "selftest"],
//     stdout: (text) => out.append(text),
//     stderr: (text) => err.append(text),
//     files: { "/data/in.txt": "hello\n" },
//   });
//
// A program's extern "js" functions (docs/js.md) come from the files
// deox web writes under js/, beside this one, or from the js option,
// which maps each file's name in the module to its functions:
//
//   await run(wasm, { js: { "app/app_wasi.js": { add: (a, b) => a + b } } });
//
// start, beside run, returns once the program first waits on the page,
// with its exports to JavaScript (@export) and done, what run returns:
//
//   const app = await start(wasm, opts);
//   app.exports.greet("ada");
//
// Files live in memory, under the one preopened directory, /, from the
// files option on; they are gone when the run ends, and `run` returns
// them with the status, as result.files. Standard input is the stdin
// option. A module with tasks, and every module that fetches, is
// entered through dx_web_start in place of _start: when no task is
// ready its scheduler returns, saying how long until the first sleeper
// wakes, or that it waits on a fetch, and a timer or the fetch's
// settling calls dx_web_resume, so the page goes on while its tasks
// sleep and fetch, in any browser (docs/web-event-loop.md). A fetch
// parks only the task that made it. deox web gives a program that
// sleeps the scheduler even when it has no tasks: a page cannot block,
// so a module that asks the host itself to sleep (poll_oneoff) stops
// with an error that says to build it so. What WASI asks that a page
// has no notion of is ENOSYS.

const ERR = {
  SUCCESS: 0, ACCES: 2, BADF: 8, EXIST: 20, INVAL: 28, IO: 29, ISDIR: 31, LOOP: 32,
  NOENT: 44, NOSYS: 52, NOTDIR: 54, NOTEMPTY: 55, NOTSUP: 58, PERM: 63, NOTCAPABLE: 76,
};
const FILETYPE = { UNKNOWN: 0, CHAR: 2, DIR: 3, FILE: 4, LINK: 7 };
const ALL_RIGHTS = 0xffffffffffffffffn;

class Exit extends Error {
  constructor(code) {
    super(`exit ${code}`);
    this.code = code;
  }
}

const now = () => BigInt(Date.now()) * 1000000n;
const encoder = new TextEncoder();
// One decoder for every string the module hands over: a wasm string
// lowered for an extern "js" function, a path, an argument. Made once:
// a decoder made for each string was a tenth of the time a std/ui page
// took to make a thousand rows (docs/components.md).
const decoder = new TextDecoder();

let inode = 1;
function dir() { return { type: "dir", entries: new Map(), ino: inode++, mtime: now() }; }
function file(data) { return { type: "file", data, ino: inode++, mtime: now() }; }
function link(target) { return { type: "link", target, ino: inode++, mtime: now() }; }

function bytesOf(v) {
  if (v instanceof Uint8Array) return v;
  if (typeof v === "string") return encoder.encode(v);
  if (v instanceof ArrayBuffer) return new Uint8Array(v);
  throw new TypeError("a file is a string, a Uint8Array or an ArrayBuffer");
}

export async function run(wasm, opts = {}) {
  return (await start(wasm, opts)).done;
}

// jspi {
// Whether this browser runs a module built for JSPI: WebAssembly's
// Suspending and promising.
export const hasJSPI = typeof WebAssembly.Suspending === "function" && typeof WebAssembly.promising === "function";

// runPicked runs the page's program from base (its directory's URL,
// with a trailing slash): app.jspi.wasm where the browser has JSPI and
// deox web wrote one, app.wasm otherwise, and app.wasm too when the
// JSPI module fails before the program starts (deoxBeforeStart): a
// browser whose JSPI fails to compile or instantiate it loses only a
// second download. An error once the program has started, a JSPI that
// fails at a task's first park among them, is the program's: not retried.
export async function runPicked(base, opts = {}) {
  const load = async (name) => {
    let r;
    try {
      r = await fetch(base + name);
    } catch (e) {
      throw Object.assign(new Error(`${name}: ${e}`), { deoxBeforeStart: true });
    }
    if (!r.ok) throw Object.assign(new Error(`${name}: ${r.status}`), { deoxBeforeStart: true });
    return r.arrayBuffer();
  };
  if (hasJSPI && opts.jspi !== false) {
    try {
      return await run(await load("app.jspi.wasm"), opts);
    } catch (e) {
      if (!e?.deoxBeforeStart) throw e;
      console.warn("deox: the JSPI module did not start (" + e.message + "); running app.wasm instead");
    }
  }
  return run(await load("app.wasm"), opts);
}
// jspi }

// start runs the program as run does, and returns once it first waits
// on the page, or has ended, with exports, its functions exported to
// JavaScript (@export, docs/js.md), and done, the promise of what run
// returns. An export runs at once, on the caller's stack, and what it
// starts (js.promise) runs when it has returned; once the program has
// ended, an export throws.
export async function start(wasm, opts = {}) {
  const args = opts.args ?? ["main"];
  const env = Object.entries(opts.env ?? {}).map(([k, v]) => `${k}=${v}`);
  const write = { 1: opts.stdout ?? ((t) => console.log(t)), 2: opts.stderr ?? ((t) => console.error(t)) };
  const decoders = { 1: new TextDecoder(), 2: new TextDecoder() };
  const stdin = bytesOf(opts.stdin ?? "");
  let stdinPos = 0;

  // The file system: a tree under /, preopened as descriptor 3.
  const root = dir();
  const put = (path, node) => {
    const parts = path.split("/").filter((p) => p !== "");
    let d = root;
    for (const p of parts.slice(0, -1)) {
      if (!d.entries.has(p)) d.entries.set(p, dir());
      d = d.entries.get(p);
    }
    d.entries.set(parts[parts.length - 1], node);
  };
  for (const [path, content] of Object.entries(opts.files ?? {})) put(path, file(bytesOf(content).slice()));

  const fds = new Map();
  fds.set(3, { node: root, path: "/", pos: 0n, preopen: "/" });
  let nextFd = 4;

  let memory, exports;
  const view = () => new DataView(memory.buffer);
  const u8 = () => new Uint8Array(memory.buffer);
  const str = (ptr, len) => decoder.decode(u8().subarray(ptr, ptr + len));

  // Path lookup from a directory: the node, its parent and its last
  // name. Symbolic links are followed but for the last element when
  // follow is false, as WASI's lookupflags say.
  function lookup(base, path, follow, depth = 0) {
    if (depth > 32) return { err: ERR.LOOP };
    let parts = path.split("/").filter((p) => p !== "" && p !== ".");
    let d = path.startsWith("/") ? root : base;
    const stack = [];
    for (let i = 0; i < parts.length; i++) {
      const p = parts[i];
      const last = i === parts.length - 1;
      if (d.type !== "dir") return { err: ERR.NOTDIR };
      if (p === "..") {
        d = stack.pop() ?? root;
        if (last) return { node: d, parent: stack[stack.length - 1] ?? root, name: "." };
        continue;
      }
      let n = d.entries.get(p);
      if (n && n.type === "link" && (!last || follow)) {
        const rest = parts.slice(i + 1).join("/");
        const target = n.target.startsWith("/") ? n.target : n.target;
        const r = lookup(d, target + (rest ? "/" + rest : ""), follow, depth + 1);
        return r;
      }
      if (last) return { node: n, parent: d, name: p };
      if (!n) return { err: ERR.NOENT };
      stack.push(d);
      d = n;
    }
    return { node: d, parent: stack[stack.length - 1] ?? root, name: "." };
  }

  const fdNode = (fd) => fds.get(fd);

  function filestat(ptr, node) {
    const v = view();
    for (let i = 0; i < 64; i++) v.setUint8(ptr + i, 0);
    v.setBigUint64(ptr, 1n, true);
    v.setBigUint64(ptr + 8, BigInt(node.ino ?? 0), true);
    const t = node.type === "dir" ? FILETYPE.DIR : node.type === "file" ? FILETYPE.FILE : node.type === "link" ? FILETYPE.LINK : FILETYPE.CHAR;
    v.setUint8(ptr + 16, t);
    v.setBigUint64(ptr + 24, 1n, true);
    const size = node.type === "file" ? node.data.length : node.type === "link" ? encoder.encode(node.target).length : 0;
    v.setBigUint64(ptr + 32, BigInt(size), true);
    const m = node.mtime ?? now();
    v.setBigUint64(ptr + 40, m, true);
    v.setBigUint64(ptr + 48, m, true);
    v.setBigUint64(ptr + 56, m, true);
  }

  function iovecs(ptr, len) {
    const v = view();
    const out = [];
    for (let i = 0; i < len; i++) out.push([v.getUint32(ptr + 8 * i, true), v.getUint32(ptr + 8 * i + 4, true)]);
    return out;
  }

  function writeTo(f, iovs, at) {
    let n = 0;
    for (const [p, l] of iovs) {
      const src = u8().subarray(p, p + l);
      const node = f.node;
      const end = Number(at) + l;
      if (end > node.data.length) {
        const grown = new Uint8Array(end);
        grown.set(node.data);
        node.data = grown;
      }
      node.data.set(src, Number(at));
      at += BigInt(l);
      n += l;
    }
    f.node.mtime = now();
    return n;
  }

  function readFrom(f, iovs, at) {
    let n = 0;
    const data = f.node.data;
    for (const [p, l] of iovs) {
      const start = Number(at);
      const k = Math.max(0, Math.min(l, data.length - start));
      u8().set(data.subarray(start, start + k), p);
      at += BigInt(k);
      n += k;
      if (k < l) break;
    }
    return n;
  }

  // A wait of no time is answered; any other would hold the page, which
  // is the scheduler's to wait on, between two calls of the module.
  function pollOneoff(inPtr, outPtr, nsubs, neventsPtr) {
    const v = view();
    let wait = 0n;
    for (let i = 0; i < nsubs; i++) {
      const s = inPtr + 48 * i;
      if (v.getUint8(s + 8) !== 0) continue; // only clocks: there is no fd readiness here
      let t = v.getBigUint64(s + 24, true);
      if (v.getUint16(s + 40, true) & 1) t = t > now() ? t - now() : 0n; // an absolute time
      if (t > wait) wait = t;
    }
    if (wait > 0n) throw new Error("the program sleeps, and a page cannot block: build it with deox web, which links the scheduler, whose waits are the page's");
    const w = view();
    for (let i = 0; i < nsubs; i++) {
      const s = inPtr + 48 * i, e = outPtr + 32 * i;
      w.setBigUint64(e, w.getBigUint64(s, true), true);
      w.setUint16(e + 8, 0, true);
      w.setUint8(e + 10, w.getUint8(s + 8));
    }
    w.setUint32(neventsPtr, nsubs, true);
    return ERR.SUCCESS;
  }

  // What the module's tasks wait on, std/js's promises: each has a
  // number, which a task parks on, and its settling waits in settled
  // until the driver below tells the module, between two runs of its
  // scheduler.
  const settled = [];
  let nextWait = 1;
  let wake = null;

  // Each entry's mark, "// wasi NAME", lets deox web keep only the
  // functions a page's modules import (cgen.WebHostOnly); the marks
  // run to "// wasi }". An import none of these defines is ENOSYS.
  const wasi = {
    // wasi args_sizes_get
    args_sizes_get(argcPtr, sizePtr) {
      const v = view();
      v.setUint32(argcPtr, args.length, true);
      v.setUint32(sizePtr, args.reduce((n, a) => n + encoder.encode(a).length + 1, 0), true);
      return 0;
    },
    // wasi args_get
    args_get(argvPtr, bufPtr) {
      for (const a of args) {
        view().setUint32(argvPtr, bufPtr, true);
        argvPtr += 4;
        const b = encoder.encode(a);
        u8().set(b, bufPtr);
        u8()[bufPtr + b.length] = 0;
        bufPtr += b.length + 1;
      }
      return 0;
    },
    // wasi environ_sizes_get
    environ_sizes_get(countPtr, sizePtr) {
      const v = view();
      v.setUint32(countPtr, env.length, true);
      v.setUint32(sizePtr, env.reduce((n, a) => n + encoder.encode(a).length + 1, 0), true);
      return 0;
    },
    // wasi environ_get
    environ_get(envPtr, bufPtr) {
      for (const a of env) {
        view().setUint32(envPtr, bufPtr, true);
        envPtr += 4;
        const b = encoder.encode(a);
        u8().set(b, bufPtr);
        u8()[bufPtr + b.length] = 0;
        bufPtr += b.length + 1;
      }
      return 0;
    },
    // wasi clock_res_get
    clock_res_get(id, resPtr) {
      view().setBigUint64(resPtr, 1000n, true);
      return 0;
    },
    // wasi clock_time_get
    clock_time_get(id, precision, timePtr) {
      const t = id === 0 ? now() : BigInt(Math.round(performance.now() * 1e6));
      view().setBigUint64(timePtr, t, true);
      return 0;
    },
    // wasi random_get
    random_get(ptr, len) {
      const b = u8().subarray(ptr, ptr + len);
      for (let i = 0; i < len; i += 65536) crypto.getRandomValues(b.subarray(i, Math.min(len, i + 65536)));
      return 0;
    },
    // wasi proc_exit
    proc_exit(code) { throw new Exit(code); },
    // wasi sched_yield
    sched_yield() { return 0; },
    // wasi fd_write
    fd_write(fd, iovs, iovsLen, nwrittenPtr) {
      const list = iovecs(iovs, iovsLen);
      if (fd === 1 || fd === 2) {
        let n = 0;
        let text = "";
        for (const [p, l] of list) {
          text += decoders[fd].decode(u8().subarray(p, p + l), { stream: true });
          n += l;
        }
        if (text) write[fd](text);
        view().setUint32(nwrittenPtr, n, true);
        return 0;
      }
      const f = fdNode(fd);
      if (!f || f.node.type !== "file") return f ? ERR.ISDIR : ERR.BADF;
      if (f.append) f.pos = BigInt(f.node.data.length);
      const n = writeTo(f, list, f.pos);
      f.pos += BigInt(n);
      view().setUint32(nwrittenPtr, n, true);
      return 0;
    },
    // wasi fd_pwrite
    fd_pwrite(fd, iovs, iovsLen, offset, nwrittenPtr) {
      const f = fdNode(fd);
      if (!f || f.node.type !== "file") return ERR.BADF;
      view().setUint32(nwrittenPtr, writeTo(f, iovecs(iovs, iovsLen), offset), true);
      return 0;
    },
    // wasi fd_read
    fd_read(fd, iovs, iovsLen, nreadPtr) {
      if (fd === 0) {
        let n = 0;
        for (const [p, l] of iovecs(iovs, iovsLen)) {
          const k = Math.min(l, stdin.length - stdinPos);
          u8().set(stdin.subarray(stdinPos, stdinPos + k), p);
          stdinPos += k;
          n += k;
        }
        view().setUint32(nreadPtr, n, true);
        return 0;
      }
      const f = fdNode(fd);
      if (!f) return ERR.BADF;
      if (f.node.type !== "file") return ERR.ISDIR;
      const n = readFrom(f, iovecs(iovs, iovsLen), f.pos);
      f.pos += BigInt(n);
      view().setUint32(nreadPtr, n, true);
      return 0;
    },
    // wasi fd_pread
    fd_pread(fd, iovs, iovsLen, offset, nreadPtr) {
      const f = fdNode(fd);
      if (!f || f.node.type !== "file") return ERR.BADF;
      view().setUint32(nreadPtr, readFrom(f, iovecs(iovs, iovsLen), offset), true);
      return 0;
    },
    // wasi fd_seek
    fd_seek(fd, offset, whence, newPtr) {
      const f = fdNode(fd);
      if (!f) return fd <= 2 ? ERR.NOTSUP : ERR.BADF;
      if (f.node.type !== "file") return ERR.INVAL;
      const base = whence === 0 ? 0n : whence === 1 ? f.pos : BigInt(f.node.data.length);
      const p = base + offset;
      if (p < 0n) return ERR.INVAL;
      f.pos = p;
      view().setBigUint64(newPtr, p, true);
      return 0;
    },
    // wasi fd_tell
    fd_tell(fd, ptr) {
      const f = fdNode(fd);
      if (!f) return ERR.BADF;
      view().setBigUint64(ptr, f.pos, true);
      return 0;
    },
    // wasi fd_close
    fd_close(fd) {
      if (fd <= 2) return 0;
      if (!fds.has(fd)) return ERR.BADF;
      fds.delete(fd);
      return 0;
    },
    // wasi fd_sync
    fd_sync() { return 0; },
    // wasi fd_datasync
    fd_datasync() { return 0; },
    // wasi fd_advise
    fd_advise() { return 0; },
    // wasi fd_fdstat_set_flags
    fd_fdstat_set_flags() { return 0; },
    // wasi fd_fdstat_get
    fd_fdstat_get(fd, ptr) {
      const v = view();
      let type;
      if (fd <= 2) type = FILETYPE.CHAR;
      else {
        const f = fdNode(fd);
        if (!f) return ERR.BADF;
        type = f.node.type === "dir" ? FILETYPE.DIR : FILETYPE.FILE;
      }
      v.setUint8(ptr, type);
      v.setUint16(ptr + 2, fdNode(fd)?.append ? 1 : 0, true);
      v.setBigUint64(ptr + 8, ALL_RIGHTS, true);
      v.setBigUint64(ptr + 16, ALL_RIGHTS, true);
      return 0;
    },
    // wasi fd_prestat_get
    fd_prestat_get(fd, ptr) {
      const f = fdNode(fd);
      if (!f || !f.preopen) return ERR.BADF;
      view().setUint8(ptr, 0);
      view().setUint32(ptr + 4, encoder.encode(f.preopen).length, true);
      return 0;
    },
    // wasi fd_prestat_dir_name
    fd_prestat_dir_name(fd, ptr, len) {
      const f = fdNode(fd);
      if (!f || !f.preopen) return ERR.BADF;
      u8().set(encoder.encode(f.preopen).subarray(0, len), ptr);
      return 0;
    },
    // wasi fd_filestat_get
    fd_filestat_get(fd, ptr) {
      if (fd <= 2) {
        filestat(ptr, { type: "char", ino: fd + 1 });
        return 0;
      }
      const f = fdNode(fd);
      if (!f) return ERR.BADF;
      filestat(ptr, f.node);
      return 0;
    },
    // wasi fd_filestat_set_size
    fd_filestat_set_size(fd, size) {
      const f = fdNode(fd);
      if (!f || f.node.type !== "file") return ERR.BADF;
      const n = new Uint8Array(Number(size));
      n.set(f.node.data.subarray(0, Math.min(f.node.data.length, n.length)));
      f.node.data = n;
      f.node.mtime = now();
      return 0;
    },
    // wasi fd_filestat_set_times
    fd_filestat_set_times() { return 0; },
    // wasi fd_readdir
    fd_readdir(fd, buf, bufLen, cookie, usedPtr) {
      const f = fdNode(fd);
      if (!f || f.node.type !== "dir") return ERR.NOTDIR;
      const names = [...f.node.entries.keys()].sort();
      let at = buf;
      const end = buf + bufLen;
      for (let i = Number(cookie); i < names.length; i++) {
        const name = encoder.encode(names[i]);
        const node = f.node.entries.get(names[i]);
        const head = new Uint8Array(24);
        const hv = new DataView(head.buffer);
        hv.setBigUint64(0, BigInt(i + 1), true);
        hv.setBigUint64(8, BigInt(node.ino), true);
        hv.setUint32(16, name.length, true);
        hv.setUint8(20, node.type === "dir" ? FILETYPE.DIR : node.type === "link" ? FILETYPE.LINK : FILETYPE.FILE);
        const whole = new Uint8Array(24 + name.length);
        whole.set(head);
        whole.set(name, 24);
        // What does not fit is cut, as WASI says: the caller sees a full
        // buffer and asks again from the cookie.
        const room = end - at;
        u8().set(whole.subarray(0, Math.min(room, whole.length)), at);
        at += Math.min(room, whole.length);
        if (at >= end) break;
      }
      view().setUint32(usedPtr, at - buf, true);
      return 0;
    },
    // wasi path_open
    path_open(dirfd, lookupflags, pathPtr, pathLen, oflags, rightsBase, rightsInh, fdflags, fdPtr) {
      const base = fdNode(dirfd);
      if (!base || base.node.type !== "dir") return ERR.BADF;
      const path = str(pathPtr, pathLen);
      const r = lookup(base.node, path, (lookupflags & 1) !== 0);
      if (r.err) return r.err;
      let node = r.node;
      const creat = oflags & 1, directory = oflags & 2, excl = oflags & 4, trunc = oflags & 8;
      if (node && excl && creat) return ERR.EXIST;
      if (!node) {
        if (!creat) return ERR.NOENT;
        if (!r.parent || r.parent.type !== "dir") return ERR.NOENT;
        node = file(new Uint8Array(0));
        r.parent.entries.set(r.name, node);
        r.parent.mtime = now();
      }
      if (node.type === "link") return ERR.LOOP;
      if (directory && node.type !== "dir") return ERR.NOTDIR;
      if (trunc && node.type === "file") {
        node.data = new Uint8Array(0);
        node.mtime = now();
      }
      const fd = nextFd++;
      fds.set(fd, { node, path, pos: 0n, append: (fdflags & 1) !== 0 });
      view().setUint32(fdPtr, fd, true);
      return 0;
    },
    // wasi path_filestat_get
    path_filestat_get(dirfd, flags, pathPtr, pathLen, ptr) {
      const base = fdNode(dirfd);
      if (!base) return ERR.BADF;
      const r = lookup(base.node, str(pathPtr, pathLen), (flags & 1) !== 0);
      if (r.err) return r.err;
      if (!r.node) return ERR.NOENT;
      filestat(ptr, r.node);
      return 0;
    },
    // wasi path_filestat_set_times
    path_filestat_set_times(dirfd, flags, pathPtr, pathLen, atim, mtim, fst) {
      const base = fdNode(dirfd);
      if (!base) return ERR.BADF;
      const r = lookup(base.node, str(pathPtr, pathLen), (flags & 1) !== 0);
      if (r.err) return r.err;
      if (!r.node) return ERR.NOENT;
      if (fst & 4) r.node.mtime = mtim; // MTIM
      if (fst & 8) r.node.mtime = now(); // MTIM_NOW
      return 0;
    },
    // wasi path_create_directory
    path_create_directory(dirfd, pathPtr, pathLen) {
      const base = fdNode(dirfd);
      if (!base) return ERR.BADF;
      const r = lookup(base.node, str(pathPtr, pathLen), false);
      if (r.err) return r.err;
      if (r.node) return ERR.EXIST;
      if (!r.parent) return ERR.NOENT;
      r.parent.entries.set(r.name, dir());
      return 0;
    },
    // wasi path_remove_directory
    path_remove_directory(dirfd, pathPtr, pathLen) {
      const base = fdNode(dirfd);
      if (!base) return ERR.BADF;
      const r = lookup(base.node, str(pathPtr, pathLen), false);
      if (r.err) return r.err;
      if (!r.node) return ERR.NOENT;
      if (r.node.type !== "dir") return ERR.NOTDIR;
      if (r.node.entries.size > 0) return ERR.NOTEMPTY;
      r.parent.entries.delete(r.name);
      return 0;
    },
    // wasi path_unlink_file
    path_unlink_file(dirfd, pathPtr, pathLen) {
      const base = fdNode(dirfd);
      if (!base) return ERR.BADF;
      const r = lookup(base.node, str(pathPtr, pathLen), false);
      if (r.err) return r.err;
      if (!r.node) return ERR.NOENT;
      if (r.node.type === "dir") return ERR.ISDIR;
      r.parent.entries.delete(r.name);
      return 0;
    },
    // wasi path_rename
    path_rename(fd1, p1, l1, fd2, p2, l2) {
      const a = fdNode(fd1), b = fdNode(fd2);
      if (!a || !b) return ERR.BADF;
      const from = lookup(a.node, str(p1, l1), false);
      if (from.err) return from.err;
      if (!from.node) return ERR.NOENT;
      const to = lookup(b.node, str(p2, l2), false);
      if (to.err) return to.err;
      if (!to.parent) return ERR.NOENT;
      if (to.node && to.node.type === "dir" && to.node.entries.size > 0) return ERR.NOTEMPTY;
      from.parent.entries.delete(from.name);
      to.parent.entries.set(to.name, from.node);
      return 0;
    },
    // wasi path_symlink
    path_symlink(oldPtr, oldLen, dirfd, newPtr, newLen) {
      const base = fdNode(dirfd);
      if (!base) return ERR.BADF;
      const r = lookup(base.node, str(newPtr, newLen), false);
      if (r.err) return r.err;
      if (r.node) return ERR.EXIST;
      r.parent.entries.set(r.name, link(str(oldPtr, oldLen)));
      return 0;
    },
    // wasi path_readlink
    path_readlink(dirfd, pathPtr, pathLen, buf, bufLen, usedPtr) {
      const base = fdNode(dirfd);
      if (!base) return ERR.BADF;
      const r = lookup(base.node, str(pathPtr, pathLen), false);
      if (r.err) return r.err;
      if (!r.node) return ERR.NOENT;
      if (r.node.type !== "link") return ERR.INVAL;
      const t = encoder.encode(r.node.target);
      u8().set(t.subarray(0, bufLen), buf);
      view().setUint32(usedPtr, Math.min(bufLen, t.length), true);
      return 0;
    },
    // wasi path_link
    path_link(fd1, flags, p1, l1, fd2, p2, l2) {
      const a = fdNode(fd1), b = fdNode(fd2);
      if (!a || !b) return ERR.BADF;
      const from = lookup(a.node, str(p1, l1), (flags & 1) !== 0);
      if (from.err) return from.err;
      if (!from.node) return ERR.NOENT;
      const to = lookup(b.node, str(p2, l2), false);
      if (to.err) return to.err;
      if (to.node) return ERR.EXIST;
      to.parent.entries.set(to.name, from.node);
      return 0;
    },
    // wasi poll_oneoff
    poll_oneoff: pollOneoff,
    // wasi }
  };


  // The page's values a program holds, std/js's js.Value (docs/js.md):
  // each is a slot of this table, which a value's drop releases and
  // its copy takes again. Slot 0 is never given, and a released one is
  // given again.
  const slots = [undefined];
  const free = [];
  let live = 0;
  const hold = (v) => {
    const i = free.length > 0 ? free.pop() : slots.length;
    slots[i] = v;
    live++;
    return i;
  };
  const deoxJS = {
    release(i) {
      slots[i] = undefined;
      free.push(i);
      live--;
    },
    dup(i) { return hold(slots[i]); },
    live() { return live; },
    settled(id) { return promises.get(id)?.done ? 1 : 0; },
    forget(id) { promises.delete(id); },
    // js.promise: a promise the program settles, numbered as one it
    // waits on is, so that it may be both.
    promise_new() {
      let res, rej;
      const id = promise(new Promise((a, b) => { res = a; rej = b; }));
      resolvers.set(id, [res, rej]);
      return id;
    },
    reject(id, msg) {
      resolvers.get(id)?.[1](new Error(msg));
      resolvers.delete(id);
    },
    // js.func: a JS function that calls a closure of the program's,
    // through dx_js_invoke, until the js.Func is dropped.
    func_new(c) {
      funcs.add(c);
      return hold((...a) => {
        if (ended) throw new Error("the program has ended");
        if (!funcs.has(c)) throw new Error("the program has dropped this js.Func");
        const r = callIn(() => exports.dx_js_invoke(c, hold(a)));
        if (r === undefined) return undefined;
        const v = slots[r];
        deoxJS.release(r);
        wake?.();
        return v;
      });
    },
    func_drop(c) { funcs.delete(c); },
  };
  const resolvers = new Map();
  const funcs = new Set();
  const resolve = (id, v) => {
    resolvers.get(id)?.[0](v);
    resolvers.delete(id);
  };
  let ended = false;
  // A panic in a call of the page's into the program, a js.Func's or an
  // export's, ends the program as a task's does (#2062): the trap is
  // kept for the run loop, which ends the page with it, and nothing of
  // the program runs again. A js.Func's caller (an event, a timer, a
  // microtask) is the browser's, so it gets undefined; an export's is
  // the page's own code, so it gets the trap.
  let callInFault = null;
  const callIn = (f, rethrow) => {
    try {
      return f();
    } catch (e) {
      if (!(e instanceof WebAssembly.RuntimeError)) throw e;
      callInFault ??= e;
      ended = true;
      wake?.();
      if (rethrow) throw e;
      return undefined;
    }
  };

  // The promises the program holds, std/js's js.Promise: each is
  // numbered, and each settles by readying the task that waits on it; take_ gives the value it was resolved with,
  // or throws the rejection, for the wrapper of the take_ import of the
  // promised type.
  const promises = new Map();
  const promise = (r) => {
    const id = nextWait++;
    const p = { done: false, js: Promise.resolve(r) };
    promises.set(id, p);
    p.js.then((v) => [true, v], (e) => [false, e]).then(([ok, v]) => {
      Object.assign(p, { done: true, ok, v });
      settled.push([id, 0]);
      wake?.();
    });
    return id;
  };
  const take = (id) => {
    const p = promises.get(id);
    promises.delete(id);
    if (!p.ok) throw p.v;
    return p.v;
  };

  // An extern "js" function's wrapper (docs/js.md): it raises what
  // the program lowered to numbers, a string or a []u8 being an address
  // and a length, holds the result to the declared type, and gives it
  // back lowered, a string as the address of the data of a buffer from
  // dx_js_alloc, a js.Value as a slot it holds. A throw, the TypeError of a result of the wrong type
  // included, is the error of a Result, whose value is then written to
  // the address the last parameter gives, or a panic.
  const jsString = (s) => {
    const b = encoder.encode(s);
    const p = exports.dx_js_alloc(b.length);
    u8().set(b, p);
    return p;
  };
  const jsIn = (kind, v) => {
    switch (kind) {
      case "bool": return v !== 0;
      case "u32": return v >>> 0;
      case "u64": return BigInt.asUintN(64, v);
      case "value": return slots[v];
    }
    return v;
  };
  const jsOut = (name, kind, r) => {
    if (kind === "value") return hold(r);
    if (kind === "promise") return promise(r);
    const want = kind === "string" ? "string" : kind === "bool" ? "boolean" : kind === "i64" || kind === "u64" ? "bigint" : "number";
    if (typeof r !== want) throw new TypeError(`${name} returned ${r === null ? "null" : typeof r}, and the program declares ${kind}, a ${want}`);
    if (kind === "string") return jsString(r);
    return kind === "bool" ? (r ? 1 : 0) : r;
  };
  const jsStore = (kind, p, v) => {
    const d = view();
    switch (kind) {
      case "bool": case "u8": d.setUint8(p, v); break;
      case "i8": d.setInt8(p, v); break;
      case "i16": case "u16": d.setInt16(p, v, true); break;
      case "i32": case "u32": case "string": case "value": case "promise": d.setInt32(p, v, true); break;
      case "i64": d.setBigInt64(p, v, true); break;
      case "u64": d.setBigUint64(p, v, true); break;
      case "f32": d.setFloat32(p, v, true); break;
      case "f64": d.setFloat64(p, v, true); break;
    }
  };
  const jsWrap = (name, f, sig) => {
    const caught = sig.result.startsWith("?");
    const result = caught ? sig.result.slice(1) : sig.result;
    return (...raw) => {
      const args = [];
      let i = 0;
      for (const kind of sig.params) {
        if (kind === "string") args.push(str(raw[i], raw[i + 1]));
        else if (kind === "bytes") args.push(new Uint8Array(memory.buffer, raw[i], raw[i + 1]));
        else args.push(jsIn(kind, raw[i]));
        i += kind === "string" || kind === "bytes" ? 2 : 1;
      }
      let r;
      try {
        r = f(...args);
        if (result !== "-") r = jsOut(name, result, r);
      } catch (e) {
        if (caught) return jsString(String(e));
        exports.dx_js_panic(jsString(`${name} threw ${String(e)}`));
      }
      if (!caught) return result === "-" ? undefined : r;
      if (result !== "-") jsStore(result, raw[i], r);
      return 0;
    };
  };

  // Every import the module names: WASI's, the browser's, the
  // program's own JS (extern "js", from the files under js/ or the js
  // option), and ENOSYS for what this host does not have. A program's
  // JS function that is not there stops the module before it starts.
  // A module compiled once may be run many times, each in an instance
  // of its own, as deox_test.js runs a package's tests.
  // An error before the program starts, compiling or instantiating its
  // module, is marked deoxBeforeStart: nothing of the program has run,
  // so a page that has two modules may run the other (runPicked).
  const early = async (f) => {
    try {
      return await f();
    } catch (e) {
      const err = e instanceof Error ? e : new Error(String(e));
      err.deoxBeforeStart = true;
      throw err;
    }
  };
  const module = wasm instanceof WebAssembly.Module ? wasm : await early(() => WebAssembly.compile(wasm));
  const imports = { wasi_snapshot_preview1: {}, deox_js: {} };
  // A module built with deox web -jspi imports its park, dx.park, where
  // one built with Asyncify has it merged in: that import is how this
  // host knows to run its tasks through the browser's JSPI, each task a
  // call of the module's that a park suspends alone (deox_tasks.c). A
  // page with no such module runs as it always has.
  //
  // What only a -jspi module needs is between the lines "// jspi {" and
  // "// jspi }": deox web writes it for a page built with -jspi, and
  // the part after "// jspi } else {" for any other (cgen.WebHostFor),
  // so that a page built without -jspi does not download the -jspi run
  // loop.
  const jspi = WebAssembly.Module.imports(module).some((i) => i.module === "dx" && i.name === "park");
  // jspi {
  if (jspi && (typeof WebAssembly.Suspending !== "function" || typeof WebAssembly.promising !== "function")) {
    const err = new Error("this page was built with deox web -jspi and needs WebAssembly JSPI, which this browser does not have: Chromium 137, Firefox 153 and Safari 27 or later have it, as does WebKitGTK 2.54.4; build the page without -jspi for any other");
    err.deoxBeforeStart = true;
    throw err;
  }
  // A parked task's resume, by the task's number, and the run loop's
  // word that the task it resumed or started has parked again or ended.
  const parked = new Map();
  let segmentDone = null;
  const jspiPark = (task) => new Promise((resume) => {
    parked.set(task, resume);
    segmentDone?.();
  });
  // jspi } else {
  if (jspi) throw new Error("this module was built with deox web -jspi and this page's host without it: rebuild the page with deox web -jspi, or the module without -jspi");
  // jspi }
  const loaded = new Map();
  const jsModule = async (name) => {
    if (opts.js?.[name]) return opts.js[name];
    if (!loaded.has(name)) {
      const url = new URL("js/" + name, opts.jsBase ?? import.meta.url);
      loaded.set(name, import(url.href).catch((e) => {
        throw new Error(`the program's JavaScript ${name} could not be loaded from ${url.href}: ${e.message ?? e}`);
      }));
    }
    return loaded.get(name);
  };
  // Each extern "js" function's signature, a line of the module's
  // deox.js section (internal/cgen/js.go): the module, the name, the
  // parameters' kinds and the result's, "-" for none, "?" before the
  // value of a Result that catches a throw.
  const sigs = new Map();
  for (const sec of WebAssembly.Module.customSections(module, "deox.js")) {
    for (const line of new TextDecoder().decode(sec).split("\n")) {
      const [mod, name, params, result] = line.split("\t");
      if (result !== undefined) sigs.set(mod + "\t" + name, { params: params ? params.split(",") : [], result });
    }
  }
  for (const imp of WebAssembly.Module.imports(module)) {
    if (imp.kind !== "function") continue;
    let have;
    if (imp.module === "wasi_snapshot_preview1") have = wasi[imp.name];
    // jspi {
    else if (jspi && imp.module === "dx" && imp.name === "park") have = new WebAssembly.Suspending(jspiPark);
    // jspi }
    else if (imp.module === "deox_js") {
      have = imp.name.startsWith("take_") ? take : imp.name.startsWith("resolve_") ? resolve : deoxJS[imp.name];
      const sig = sigs.get(imp.module + "\t" + imp.name);
      if (sig) have = jsWrap("the promise", have, sig);
    }
    else if (imp.module.endsWith(".js")) {
      const m = await jsModule(imp.module);
      have = m[imp.name];
      if (typeof have !== "function") throw new Error(`${imp.module} has no exported function ${imp.name}, which the program declares extern "js"`);
      const sig = sigs.get(imp.module + "\t" + imp.name);
      if (sig) have = jsWrap(imp.name, have, sig);
    }
    (imports[imp.module] ??= {})[imp.name] = have ?? (() => ERR.NOSYS);
  }
  // No program code runs here: deox writes no start section (the entry
  // is _start or dx_web_start), so a throw is still before the start.
  const instance = await early(() => WebAssembly.instantiate(module, imports));
  memory = instance.exports.memory;
  exports = instance.exports;
  const ex = instance.exports;

  // The program's exports to JavaScript, each wrapped from its line of
  // the deox.js section, whose module is "export": the arguments
  // lowered as an extern "js" function's results are, a string or the
  // bytes into a buffer of dx_js_alloc, a value into a slot, and the
  // result raised, a value or a promise taken over from the program.
  const jsExports = {};
  for (const [key, sig] of sigs) {
    const [mod, name] = key.split("\t");
    if (mod !== "export" || typeof ex[name] !== "function") continue;
    const f = ex[name];
    jsExports[name] = (...a) => {
      if (ended) throw new Error(`${name}: the program has ended`);
      const raw = sig.params.map((kind, i) => {
        const v = a[i];
        switch (kind) {
          case "string": return jsString(String(v));
          case "bytes": {
            const b = bytesOf(v);
            const p = exports.dx_js_alloc(b.length);
            u8().set(b, p);
            return p;
          }
          case "value": return hold(v);
          case "bool": return v ? 1 : 0;
        }
        return v;
      });
      let r = callIn(() => f(...raw), true);
      switch (sig.result) {
        case "-": r = undefined; break;
        case "string": {
          const s = str(r, ex.dx_js_ret_len());
          ex.dx_js_ret_free();
          r = s;
          break;
        }
        case "value": {
          const v = slots[r];
          deoxJS.release(r);
          r = v;
          break;
        }
        case "promise": {
          const p = promises.get(r);
          promises.delete(r);
          r = p.js;
          break;
        }
        case "bool": r = r !== 0; break;
        case "u32": r = r >>> 0; break;
        case "u64": r = BigInt.asUintN(64, r); break;
      }
      // What it started runs when the page next resumes the program.
      wake?.();
      return r;
    };
  }

  let first;
  const waiting = new Promise((r) => { first = r; });
  const done = (async () => {
    let code = 0;
    try {
      // jspi {
      if (jspi) {
        // The page drives the scheduler: each turn, the next ready task
        // is resumed from its park, or started, and the loop waits until
        // it parks again or ends; with none ready, it waits as the loop
        // below does, for a sleeper's time or the page's settling.
        const jspiRun = WebAssembly.promising(ex.dx_jspi_run);
        let fault = null, mainEnded = false;
        ex.dx_web_start();
        for (;;) {
          const task = ex.dx_jspi_pick();
          if (task !== 0) {
            const segment = new Promise((r) => { segmentDone = r; });
            const resume = parked.get(task);
            if (resume) {
              parked.delete(task);
              resume();
            } else {
              jspiRun(task).then((isMain) => {
                if (isMain) mainEnded = true;
                segmentDone?.();
              }, (e) => {
                fault ??= e;
                segmentDone?.();
              });
            }
            await segment;
            segmentDone = null;
            if (fault) throw fault;
            if (callInFault) throw callInFault;
            if (mainEnded) ex.dx_jspi_exit();
            continue;
          }
          first();
          if (settled.length === 0) {
            const wait = ex.dx_jspi_wait();
            let timer;
            await new Promise((r) => {
              wake = r;
              if (wait >= 0n) timer = setTimeout(r, Number(wait) / 1e6);
            });
            clearTimeout(timer);
            wake = null;
          }
          if (callInFault) throw callInFault;
          for (const [id, len] of settled.splice(0)) ex.dx_web_settle(id, len);
        }
      }
      // jspi }
      if (typeof ex.dx_web_start === "function") {
        // The scheduler's idle is the page's: it returns the nanoseconds
        // to wait, or -1 to wait on a fetch alone, and ends the program
        // through proc_exit, which throws. A fetch that settles wakes it
        // early; the module hears of it only here, off its stack.
        for (let wait = ex.dx_web_start(); ; wait = ex.dx_web_resume()) {
          first();
          if (settled.length === 0) {
            let timer;
            await new Promise((r) => {
              wake = r;
              if (wait >= 0n) timer = setTimeout(r, Number(wait) / 1e6);
            });
            clearTimeout(timer);
            wake = null;
          }
          if (callInFault) throw callInFault;
          for (const [id, len] of settled.splice(0)) ex.dx_web_settle(id, len);
        }
      }
      ex._start();
    } catch (e) {
      if (e instanceof Exit) code = e.code;
      else if (e instanceof WebAssembly.RuntimeError) code = 134; // a panic's abort, as on a system
      else if ((e instanceof RangeError && /call stack/i.test(e.message)) || (e?.name === "InternalError" && /too much recursion/i.test(e.message))) {
        // The engine's own call stack ran out before the program's check
        // of its stack in linear memory did: on the C backend a
        // recursion keeps its frames in WebAssembly's locals (#1431): a
        // RangeError in V8 and JavaScriptCore, SpiderMonkey's
        // InternalError "too much recursion" in Firefox. It
        // ends as the panic the check would have made, with no cleanup:
        // the engine threw the frames away, so no drop, onexit, guard's
        // release or wipe of a secret ran, as none does where a native
        // program dies of a signal.
        write[2]("panic: stack overflow\n(the engine's call stack ran out: no cleanup ran)\n");
        code = 134;
      }
      else throw e;
    } finally {
      ended = true;
      first();
    }
    for (const fd of [1, 2]) {
      const rest = decoders[fd].decode();
      if (rest) write[fd](rest);
    }
    // The files as the program left them, for the page to show.
    const files = {};
    const walk = (d, prefix) => {
      for (const [name, n] of d.entries) {
        const p = prefix + "/" + name;
        if (n.type === "dir") walk(n, p);
        else if (n.type === "file") files[p] = n.data;
      }
    };
    walk(root, "");
    return { code, files };
  })();
  await waiting;
  return { exports: jsExports, done };
}
