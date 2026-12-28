# A JavaScript FFI for the browser: a design sketch

Status: built. Every step of "How it would be built" is done, and its
*Done* paragraph says what was built and how it is tested; the open
questions at the end are still open. It was written to find out how a
deox program built for WebAssembly can call the page's JavaScript and be called by it, what
each crossing of the boundary costs, how a JavaScript `Promise` meets
the runtime's tasks, and how the boundary shows in capabilities
(docs/capabilities.md).

Issue: [#67](https://github.com/poolpOrg/deox/issues/67).

## Why

`deox web` (cmd/deox/webcmd.go) builds a program for `wasi/wasm32` and
writes it beside a host, runtime/deox_host.js, that gives the module
WASI over what a page has: memory files, the clocks, randomness, the
standard streams. One thing of the page's own is there: `std/web`'s
fetch, an import (`deox_web.fetch`) the runtime declares with clang's
`import_module` and `import_name` and the host fills. (Since #1116
std/web fetches through `extern "js"` itself, and that import is gone:
docs/web-client.md.) That is the whole
of what a program reaches of the browser. It cannot touch the
document, listen to a click, draw on a canvas, read `localStorage`, or
call a library the page already loaded; and nothing in the page can
call into it once `_start` has begun.

And the one crossing there is shows what the general one must not do.
A fetch suspends the **whole module** (JavaScript Promise Integration,
`WebAssembly.Suspending`): the program's other tasks wait with it,
though the runtime has a scheduler of its own (runtime/deox_tasks.c,
tasks switched by binaryen's Asyncify) that could run them.

The ways other languages offer this:

- **Go** (`syscall/js`): one dynamic type, `js.Value`, with `Get`,
  `Set`, `Call`, `New`, and `js.FuncOf` for callbacks. Nothing is
  typed; every number is a float64; a callback that blocks deadlocks
  the program, and a promise is waited for by hand with a channel.
- **Rust** (`wasm-bindgen`): typed imports, `#[wasm_bindgen] extern
  "C" { fn alert(s: &str); }`, a code generator that writes the JS
  glue, `JsValue` handles, `wasm-bindgen-futures` to turn a `Promise`
  into a `Future`. Precise and fast, and a second tool in the build.
- **Emscripten**: `EM_JS` and `EM_ASM` put JS text in the C source;
  `embind` for classes; Asyncify or JSPI to wait.
- **Zig, C with clang**: `extern` with an import module and name, and
  the page writes all the glue by hand, numbers only.
- **AssemblyScript, Kotlin/Wasm**: typed imports and the GC proposal's
  references; strings converted at the boundary.

deox is placed between Rust's typed imports and Go's dynamic value,
without a generator. The checker already holds foreign declarations
(`extern "c" fn`, SPEC §9) to a set of representable types; the
runtime already has tasks that park and a scheduler that knows what
each waits for; and the effects checker (docs/effects.md) already
proves `@noblock`, which is exactly what a call from JavaScript must
keep.

## The idea

A JavaScript function is declared as a C one is, with the ABI `"js"`:

```
// app_wasi.dx
extern "js" fn set_title(s: string)
extern "js" fn now_ms() -> f64
```

and implemented in a JavaScript module **beside the file that declares
it**, with the same name and `.js` for `.dx`:

```
// app_wasi.js
export function set_title(s) { document.title = s; }
export function now_ms() { return performance.now(); }
```

- The declaration is a WebAssembly import whose module is the JS
  file's path relative to the program's root (`app/app_wasi.js`, or
  `std/dom/dom_wasi.js`) and whose name is the function's.
  `deox web` copies each such file into the output, under `js/`, at
  that path: a program's own as written, the standard library's
  without their comments unless the build is `-g`'s (internal/jsstrip,
  which takes out comments and nothing else); the host imports every module the wasm module names and
  fills the imports from its exports. An export missing, or a file
  missing, stops the module before it starts, naming the function and
  the file, where today a missing import is filled with `ENOSYS`.
- `run(wasm, { js: { "app/app_wasi.js": {...} } })` gives the host the
  implementations directly, for a page that bundles its own.
- A call is foreign, so it is in `unsafe` as a C call is: the JS
  module has the whole of the module's memory. A package wraps its
  JS in safe functions, as std wraps C.
- An `extern "js"` is a declaration for `wasi/wasm32` alone: it goes in
  a file with the `_wasi` suffix or under `@build(os == "wasi")`. Under
  a WASI runtime that is not a page (wasmtime) a program that declares
  one does not start, as a program that fetches does not today.

### What crosses, and what it costs

A WebAssembly import takes numbers. Everything else is lowered to
numbers by the generated code on the deox side and raised again by a
small wrapper the host builds from the signature, which the compiler
writes into a custom section of the module (`deox.js`), one entry per
import and export. No glue is generated as JavaScript source and no
second tool runs.

| deox | JavaScript | Cost |
| --- | --- | --- |
| `bool` | `boolean` | none |
| `i8`…`i32`, `u8`…`u32`, `f32`, `f64` | `number` | none |
| `i64`, `u64`, `int` | `bigint` | none: the JS API maps wasm's i64 to BigInt |
| `string` | `string` | a copy and a UTF-8 decode, O(n), each way |
| `[]u8` | `Uint8Array` | none: a view of the slice in the module's memory |
| `mut []u8` | `Uint8Array` | none; what JS writes into it is in the slice |
| `js.Value` | any value | a slot in the host's table, held until dropped |
| `js.Promise[T]` | a `Promise` | a slot, and the result's conversion when it settles |
| `Result[T, js.Error]` | `T`, or a throw | a `try` around the call |

- A number that JS gives where a `bigint` is declared, or the other
  way, is a `TypeError` thrown by the host's wrapper, which is a panic
  unless the result is a `Result`. `f64` is the type of a JS number.
- A slice's view is valid for the call only: it is detached if the
  memory grows, which can happen when JS calls back into the module, so
  a view must not be kept. That is what a `[]u8` parameter says anyway
  (a borrow for the call, SPEC §2.9).
- A `string` result is encoded by the host into memory the runtime
  allocates (an export, `dx_js_alloc`) and handed over as an owned
  string: one copy, no second one.
- A `js.Value` is an owned handle (`std/js`), an index into a table of
  the host's; its drop releases the slot, `v.copy()` takes a second
  one. It is not shareable: it belongs to the one thread there is, and
  that is all there is.
- An `extern "js"` whose result is not a `Result` turns a throw into a
  panic with the exception's message. With `Result[T, js.Error]` the
  throw is the error, its `message()` the exception's `String(e)`.

What else a signature names is an error that lists the table above.

### Promises park the task, not the module

`js.Promise[T]` is the result of an import whose JS returns a promise.
`p.wait()` takes it by `own` and returns `Result[T, js.Error]`; it
**parks the calling task**, and the scheduler runs the others:

```
extern "js" fn fetch_text(url: string) -> js.Promise[string]

fn load(urls: []string) -> Result[List[string], Error] {
    with s = task.scope() {
        let hs = urls.map(fn(u) { return s.start(fn() { return unsafe { fetch_text(u) }.wait() }) })
        s.wait()?
        return Ok(hs.map(fn(h) { return h.take() }))
    }
}
```

The host numbers the promise as it numbers a fetch and attaches a
`then` that records the settlement. The waiting task parks on the
number, as a fetch's does (docs/web-event-loop.md): when no task is
ready the scheduler returns to the page, which settles the number
between two of its runs and readies the task. So the module waits only
when every task waits, the page runs meanwhile, and no JSPI is needed.
(This was first sketched as a suspending import, `dx_js.idle`; #83 made
the scheduler return to the page instead, and promises park on that.)

### Calls from JavaScript

`@export("name")` (SPEC §9) on a top-level function whose signature
uses the types above makes a WebAssembly export, wrapped by the host
on the instance it returns:

```
@export("greet") fn greet(name: string) -> string {
    return f"hello, {name}"
}
```

```
const app = await start(wasm, opts);   // _start has run main
app.exports.greet("ada");              // "hello, ada"
```

- An exported function runs on the caller's stack, in a borrowed task
  context, as a C callback does (SPEC §9), so it **cannot park**: JS
  has a frame below it that no unwind can save. The checker holds it to
  `@noblock`, as if written, and says so: an export that may park is an
  error whose fix is to return a promise instead.
- `js.promise(f)` starts `f`, a `fn() -> Result[T, E]`, as a task and
  returns a `js.Promise[T]` that settles with its result: the async
  export.

  ```
  @export("load") fn load_export(url: string) -> js.Promise[string] {
      return js.promise(fn() { return unsafe { fetch_text(url) }.wait() })
  }
  ```
- `js.func(f)` makes a JS function of a deox closure, for an API that
  takes a callback (`requestAnimationFrame`, `addEventListener`). It is
  `@noblock`, as an export is, and lives until its `js.Func` is
  dropped. While one lives, or the program exports a function to
  JavaScript, the page reports no deadlock: a call may come at any time
  and wake a task, as for C's ways in (SPEC §11.16).
- **Events as channels.** `js.events(target, "click", cap)` returns a
  receiver that the host feeds, `cap` deep, dropping the oldest when
  full. A task that loops on it may park and fetch and sleep:

  ```
  for ev in dom.by_id("go").events("click", 16) {
      let r = fetch_json(url).wait()?
      ...
  }
  ```
  A task receiving from one counts as waiting on JavaScript, so the
  scheduler idles rather than finding a deadlock.

### The life of a page program

The main task's end is the program's, as everywhere (SPEC §11.15).
A program that serves the page's events keeps its main task alive by
waiting on them, as the loop above does, or on a scope of tasks that
do. When main returns, `_start` returns, the host releases every slot
and every `js.Func`, and a later call to an export throws "the program
has ended".

`start(wasm, opts)` beside `run` returns as soon as `_start` is
suspended or done, with the instance's exports; `run` stays what it
is, the whole run.

### `std/js` and `std/dom`

`std/js` holds the types above and the dynamic value, over a handful
of imports of its own (`std/js/js_wasi.js`):

- `js.global() -> js.Value`, `v.get(name)`, `v.set(name, x)`,
  `v.call(name, args)`, `v.new(args)`, `v.index(i)`,
  `js.Value.from(x)` for a number, string, bool or byte slice, and
  `v.as_f64()`, `v.as_string()`, `v.as_bool()`, `v.bytes()`, each an
  `Option` when the kind differs; `v.kind()` is JS's `typeof`, with
  `null` and arrays told apart.
- `js.Error`, `js.Promise[T]`, `js.Func`, `js.promise`, `js.func`,
  `js.events`.

`std/dom` is a small typed layer for the essentials, so that a page
program needs no JS of its own: `dom.by_id`, `dom.query`,
`Element.text`/`set_text`, `set_attr`, `append`, `remove`, `create`,
`events`, `dom.location()`, `dom.storage()` (`localStorage`), and
`dom.frame()`, a promise of the next animation frame.

### Capabilities

An `extern "js"` outside the standard library is charged `ffi`, as an
`extern "c"` is (`caps.go`), and its call `unsafe`. `std/js`'s roots
are `ffi` too: `js.global()` reaches everything the page can, the
network and storage included. `deox audit` lists each JS import with
its file, as it lists foreign calls. Whether `std/dom` can be charged
something narrower is an open question below.

## Alternatives not taken

- **JS text in the deox source**, as Emscripten's `EM_JS`: the
  language would hold a second language in strings, unchecked,
  unformatted, and the grammar would grow. A file beside the
  declaration is checked by the page's own tools.
- **Generating JS glue**, as wasm-bindgen does: the glue is written
  once, generically, in deox_host.js, driven by the signatures in a
  custom section. A build stays one tool.
- **`externref`**: the reference-types proposal would let a handle be
  a real reference, but clang's `__externref_t` cannot be stored in
  memory, so it cannot be a field of a struct or an element of a list.
  A table index can. The host may still use a `WebAssembly.Table` for
  the slots.
- **Every import may return a promise, decided when it runs**: every
  JS call would then be a possible park, and nothing could be
  `@noblock`. The promise is in the declared type.
- **Callbacks that park**: they would need a stack switch through a JS
  frame, which neither Asyncify nor JSPI gives. A callback that must
  wait starts a task, through `js.promise` or a channel.

## How it would be built

Each step is one pull request, with its tests:

1. **`extern "js"` with numbers.** The ABI `"js"` in the checker: the
   signature's types limited to `bool`, the fixed-width integers,
   `int` and the floats; the declaration only in a file built
   for `wasi`; the call in `unsafe`; charged `ffi`. The C backend
   emits it as an import with `import_module` set to the paired file's
   path. `deox web` copies the paired `.js` files under `js/`, and the
   host imports them and refuses to start when a file or an export is
   missing. Tests: each error in internal/checker/testdata/err;
   `TestWeb` runs a program that adds through JS, takes a `bigint`
   back and reads a `bool`, and one whose JS lacks an export; a caps
   test that an `extern "js"` is charged `ffi`.

   *Done.* `checkABI` and `checkJSSignature` (internal/checker/js.go)
   hold the declaration to the rules above, each error tested by
   `TestExternJS` under wasi/wasm32 and by testdata/err/externjs.dx
   natively, along with an ABI that is neither `"c"` nor `"js"`;
   `Info.JS` records each function's import module and file, and caps.go
   charges it `ffi`, which `TestExternJS` checks. The C backend
   (internal/cgen/js.go) declares the import with clang's
   `import_module` and `import_name` and wraps it in a static function
   that narrows a result below 32 bits, so a `u8` holds a `u8` and a
   `bool` 0 or 1 whatever the JS returned. `deox web` copies the files
   `cgen.JSFiles` names under `js/`; deox_host.js imports each module
   the wasm module names that ends in `.js`, from there or from its `js`
   option, and throws, naming the file and the function, when an export
   is missing. `TestWeb`'s `js` case runs a program under node that
   adds, doubles a `bigint`, halves into an `f32`, reads `bool`s and
   narrows a `u8` and an `i8`, then the same site with an export
   removed. Until step 2 brings the host's wrappers, a parameter arrives
   as WebAssembly's JS API gives it: a `bool` as 0 or 1, a `u32` at or
   above 2^31 as a negative number, a `u64` as a signed `bigint`, and a
   JS number returned where a `bigint` is declared is a `TypeError`
   that ends the run.
2. **Strings, byte slices and throws.** The `deox.js` custom section
   with each import's signature; the host's wrappers; `dx_js_alloc`;
   `Result[T, js.Error]`. Tests: round trips of strings with every
   UTF-8 length, an empty one, a `mut []u8` filled by
   `crypto.getRandomValues`, a throw as an error and as a panic.

   *Done.* `checkJSSignature` (internal/checker/js.go) takes a
   borrowed `string` or `[]u8` and a `mut []u8`, a `string` result, and
   a `Result[T, js.Error]` of any result or of `()`; `js.Error` is the
   whole of std/js for now, a struct of the thrown text with its
   `message()`. A `mut` that is not a slice's, an `own` string or
   slice, another slice, a `[]u8` result and a Result of another error
   are each an error that `TestExternJS` tests. The C backend
   (internal/cgen/js.go) passes a string or a slice as its data's
   address and its length, takes a string result as the address of the
   data of a buffer the host filled through the export `dx_js_alloc`
   (deox_core.c), and a Result as the thrown message's address or 0,
   with the value written through a last parameter; it calls the import
   directly rather than through `dx_foreign_call`'s thunk, since a
   module has one stack. Each import's line of the `deox.js` custom
   section, which inline assembly writes, wasm-ld concatenates across
   units and binaryen keeps, is its module, its name, its parameters'
   kinds and its result's, tab-separated (`main/app_wasi.js parse
   string ?f64`). deox_host.js builds a wrapper from it: a `bool`
   parameter as a `boolean`, a `u32` and a `u64` unsigned, a string
   decoded, a `[]u8` a `Uint8Array` over the memory; a result held to
   its JS type, or a `TypeError`; a throw the Result's error, or the
   export `dx_js_panic`, which panics with "f threw " and `String(e)`.
   `TestWeb`'s `js strings` case runs, under node, round trips of the
   empty string and of each UTF-8 length, a sum over a `[]u8`, a
   `mut []u8` filled by `crypto.getRandomValues`, the raised
   parameters, a `SyntaxError`, a `RangeError` and a thrown string as
   errors, a `bigint` result, a `number` where a `bigint` is declared as
   a `TypeError`, and a throw as a panic that ends the run; its `js`
   case now sees a `u64` arrive unsigned. std/js's tests check the
   error and its conversion to the boxed one.
3. **`js.Value` and `std/js`.** The slot table, drop and copy; the
   dynamic API. Tests: std/js's own under node, a slot count that
   returns to zero after a loop of a million values.

   *Done.* `js.Value` (std/js/js_wasi.dx) is a struct of a slot, an
   `i32`, whose drop releases it and whose `copy()` takes a second one
   through two builtins, `release` and `dup`, that call the host's
   `deox_js` imports (deox_core.h); `js.live_values()` is the count of
   slots held. deox_host.js keeps the table, slot 0 never given and a
   released slot given again. `checkJSSignature` takes a borrowed
   `js.Value` parameter and a `js.Value` result, or a Result of one;
   one that is `own` or `mut` is an error, each tested by
   `TestExternJS`. The C backend passes the slot, and the host's
   wrapper gives the function the value it holds and holds what it
   returns in a new slot (kind `value` in the `deox.js` section). The
   dynamic API is std/js's own extern "js" functions, in
   std/js/js_wasi.js: `global`, `null`, `undefined`, `array`,
   `Value.from_f64`, `from_string`, `from_bool`, `from_bytes` (a copy),
   `get`, `set`, `index`, `push`, `call` and `new`, whose Result holds
   what they throw, `kind`, and `as_f64`, `as_string`, `as_bool` and
   `bytes`, each `None` when the kind differs. A `js.Value.from(x)` of
   any of those kinds would need an overload, which deox does not
   have, hence one constructor per kind. `js_global` is charged `ffi`
   in caps_roots.go; a value handed over is used for free. `TestWeb`'s
   `js values` case runs the API under node, values across both ways,
   a throw as a call's error, and a million values made, copied, pushed
   and popped that leave the table as it was.
4. **Promises and the idle.** `js.Promise[T]`, `wait`, `DX_WAIT_JS`,
   `dx_js.idle`; sleeping through it; `std/web` over it, so that a
   fetch parks its task alone. Tests: two tasks, one waiting on a
   promise the JS settles later while the other prints; a rejection as
   an error; a fetch beside a task that keeps counting.

   *Done.* `js.Promise[T]` (std/js/js_wasi.dx) is a struct of a
   number, the result of an `extern "js"` function whose T crosses back
   as a result does, or is `()`; `checkJSSignature` refuses one of
   another T and one as a parameter, each tested by `TestExternJS`.
   The host numbers what the function returns, resolved by
   `Promise.resolve`, from the counter of fetches, and settles it as a
   fetch through `dx_web_settle`. `p.wait()` takes it by `own` and calls
   the builtin `take[T]`, whose body (internal/cgen/js.go) parks the
   task on the number through `dx_rt_js_wait` (deox_wasi.c), which
   factors the fetch's park out as `dx_web_park` and does not park on a
   promise that has settled already, and then calls an import
   `deox_js.take_` and T's key, whose wrapper is built from its line in
   the `deox.js` section as an `extern "js"` function's: the value held
   to T, or the rejection, or a value of another type's `TypeError`, as
   the Result's error. Only the runtime with tasks defines
   `dx_rt_js_wait`, so a program that waits is linked with the
   scheduler. Dropping a promise lets the host forget it. Sleeping is
   the scheduler's return to the page and std/web's fetch already parks
   its task alone (#83, `TestWeb`'s `page` case), so this step adds no
   idle of its own. `TestWeb`'s `js promises` case runs, under node, a
   task waiting on a promise that another task resolves through JS, a
   rejection, a `number` where a `bigint` is declared, a promise that
   settled before its wait, one of `()`, one of a `js.Value` and one
   dropped unwaited, with no value left held.
5. **Exports.** `@export` with JS types, held to `@noblock`, the
   `start` entry of the host; `js.promise`, `js.func`, `js.events`.
   Tests: the error for an export that parks; JS calling an export
   while a task waits; an async export awaited from JS; events fed
   faster than read.

   *Done.* In a build for `wasi/wasm32`, an `@export` whose parameters
   and result all have a JavaScript kind is an export to JavaScript
   (`checkJSExport`, internal/checker/js.go, recorded in
   `Info.JSExports`): its parameters are borrowed, not a promise, and
   its result is not a `[]u8`. The effects pass holds it to `@noblock`
   as if written, with an error that says to return a promise; a closure
   given to `js.promise` is not part of its reach, as a spawn's is not.
   `TestJSExport` tests each error. The C backend (`jsExport`,
   internal/cgen/js.go) writes a WebAssembly export of that name that
   raises a string or bytes from a buffer of `dx_js_alloc`, a value from
   a slot, which it drops after the call, and lowers the result, a
   string's through `dx_js_ret_len` and `dx_js_ret_free`, with a line
   of module `export` in the `deox.js` section. The call runs between
   `dx_js_enter` and `dx_js_leave` (deox_wasi.c), which give the stack
   limit of the stack it runs on, the module's own when the page calls
   while the program waits, and count the depth under which a park
   panics (deox_tasks.c), the runtime's guard for a `js.Func`, which the
   checker does not see. deox_host.js's `start` returns, once the
   program first waits or has ended, its wrapped exports and `done`,
   the promise `run` now returns; an export wakes the program after the
   call, so that what it started runs, and throws once it has ended.
   `js.promise(f)` takes a number for a promise of the host's, which a
   task of a builtin `run` resolves through `resolve_` and T's key, an
   import wrapped as an `extern "js"` function, or rejects with the
   error's message; since it is numbered as a waited promise is, a task
   may also `wait` on it. `js.func(f)` copies a `fn(js.Value) ->
   js.Value` to the heap, whose address the host's function passes to
   the export `dx_js_invoke` with its arguments as an array; `Func`'s
   drop frees it, and a call after throws. `js.events(target, name,
   cap)` is an `Events` that a for loop drives rather than a channel:
   its `next()` waits on a promise of the next event from
   std/js/js_wasi.js, whose listener queues up to cap and drops the
   oldest, so a task receiving waits on the page as one waiting on any
   promise does, and the scheduler waits instead of finding a deadlock.
   `TestWeb`'s `js exports` case runs, under node, exports of strings,
   numbers, values and bytes called while the main task waits on
   events, an async export awaited and another rejected, a `js.Func`
   called, five events dispatched at once into a queue of two, and an
   export called after the program has ended.
6. **`std/dom`, an example page and a browser in CI.** `std/dom`, an
   example under `examples/web/` (a counter that fetches), and a test
   that serves it and drives a headless Chromium
   (`--headless --dump-dom --virtual-time-budget`), with a CI job that
   installs it; `deox audit` lists JS imports. Tests: the page's final
   DOM against the expected one; audit's golden output.

   *Done.* std/dom (std/dom/dom_wasi.dx) is written over std/js, with a
   file of JavaScript, dom_wasi.js, for `frame` alone: `by_id`, `query`,
   `create`, `body`, `Element`'s `text`, `set_text`, `attr`, `set_attr`,
   `append`, `remove`, `events` and `value`, `location`, `storage` and
   its `get`, `set` and `remove`, and `frame`, a `js.Promise[f64]` of the
   next animation frame. It is charged `ffi` through `js.global`, as
   the sketch says; whether it can be charged less is still the open
   question below. Built for anything else the package is empty, and its
   one native test only compiles it so. examples/web is a counter that
   builds its page, fetches its greeting with std/web and counts the
   clicks on its button; built for anything else, page.dx says how to
   run it. `TestWebBrowser` (cmd/deox/browser_test.go) builds it with
   deox web, serves it with a greeting beside it, and loads it with
   `?arg=selftest`, under which it clicks its own button three times,
   in a headless Chromium (`--headless --dump-dom
   --virtual-time-budget`), whose final DOM it compares with the one
   expected. The test takes the browser from `DEOX_BROWSER` or finds
   one by its usual names, and skips without one; ci.yml's driver job
   sets `DEOX_BROWSER` to the runner image's Google Chrome, which it
   has preinstalled, so the job requires it. Since #467 it loads the
   page in WebKitGTK too, through WebKitWebDriver and a WebDriver
   client of its own (cmd/deox/webdriver_test.go), on an Xvfb display
   it starts where there is none: the driver job installs Ubuntu's
   `webkit2gtk-driver` and `xvfb` and sets `DEOX_WEBKIT_DRIVER`, so
   it requires that half as well. Since #1102 it loads it in a
   headless Firefox too, through geckodriver and the same client: the
   test takes `DEOX_FIREFOX_DRIVER` or geckodriver on the PATH, which
   GitHub's Ubuntu image has beside Firefox, and the driver job allows
   no skip of it. And in Safari, through safaridriver
   and the same client, where `DEOX_SAFARI_DRIVER` names it: the
   driver job keeps the page it built (`DEOX_WEB_SITE_OUT`) as an
   artifact, and ci.yml's safari job, on a macOS runner when the macos
   job runs, enables safaridriver and serves that page
   (`DEOX_WEB_SITE`), with no WebAssembly toolchain of its own.
   `deox audit` lists an
   `extern "js"` declaration with the file the page loads it from
   (caps.go), for the targets that build it; `TestAuditJS` checks a
   page program's audit against testdata/audit/page.golden.

## Open questions

- **A target of its own.** A page and wasmtime both build
  `wasi/wasm32` today, and a program that imports JS does not start in
  wasmtime. `os == "web"` (Go has `js` beside `wasip1`) would let a
  package hold a page's file and a WASI one apart, at the price of a
  target to test. The steps above work without it.
- **A narrower capability for the page.** `std/dom` edits a document,
  which is not a file or a socket; but setting an `img`'s `src` sends
  a request. Charging all of it `ffi`, as above, is safe and coarse;
  a `web` capability would need its own roots.
- **Which browser in CI.** Answered: Chromium and Firefox headless,
  WebKitGTK on a display of its own on every pull request, and Safari
  on a macOS runner when the macos job runs. Only the first page,
  examples/web, runs in all four: the component pages of
  docs/components.md are driven over DevTools, Chromium alone.
- **Typed records across.** A `@c` struct could cross as a JS object
  with its fields, read from memory by the wrapper; worth it when a
  user needs it, not before.
