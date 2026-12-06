// The tests of a package in a web page, or in node: `deox web -test DIR`
// builds them into a module and writes this file beside it and
// deox_host.js. runTests runs each test as `deox test` does, in a
// process of its own: here, a fresh instance of the module, so a test
// that panics ends its own instance and fails alone. It writes what
// deox test writes, a line a test, the output of each that fails, and
// a total:
//
//   import { runTests } from "./deox_test.js";
//   const wasm = await (await fetch("tests.wasm")).arrayBuffer();
//   const r = await runTests(wasm, { stdout: (text) => out.append(text) });
//   // r.passed, r.failed, r.names
//
// A test that never ends holds the page, as one would hold deox test
// until its timeout: the page has no process to kill.

import { run } from "./deox_host.js";

// duration writes milliseconds as deox test writes a time.
function duration(ms) {
  if (ms === 0) return "0s";
  if (ms < 1000) return `${ms}ms`;
  return `${ms / 1000}s`;
}

export async function runTests(wasm, opts = {}) {
  const write = opts.stdout ?? ((t) => console.log(t));
  const module = wasm instanceof WebAssembly.Module ? wasm : await WebAssembly.compile(wasm);
  const files = opts.files ?? {};

  let listed = "";
  let listErr = "";
  const listing = await run(module, {
    args: ["test", "--list"],
    files,
    stdout: (t) => { listed += t; },
    stderr: (t) => { listErr += t; },
  });
  if (listing.code !== 0) {
    throw new Error(`listing the tests failed (status ${listing.code}): ${listErr}`);
  }
  const names = listed.split(/\s+/).filter((n) => n !== "");

  let passed = 0;
  let failed = 0;
  for (const name of names) {
    let output = "";
    const collect = (t) => { output += t; };
    const start = performance.now();
    let code;
    try {
      ({ code } = await run(module, { args: ["test", "--run", name], files, stdout: collect, stderr: collect }));
    } catch (e) {
      code = -1;
      output += `${e}\n`;
    }
    const ms = Math.round(performance.now() - start);
    if (code === 0) {
      passed++;
      write(`ok   ${name} (${duration(ms)})\n`);
    } else {
      failed++;
      write(`FAIL ${name} (${duration(ms)})\n`);
    }
    if (code !== 0 || opts.verbose) {
      for (const line of output.replace(/\n+$/, "").split("\n")) {
        if (line !== "") write(`     ${line}\n`);
      }
    }
  }
  write(failed > 0 ? `FAIL: ${passed} passed, ${failed} failed\n` : `ok: ${passed} passed\n`);
  return { passed, failed, names };
}
