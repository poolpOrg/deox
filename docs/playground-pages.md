# A playground that shows a page: a design sketch

Status: done. All six steps are done: the server builds
examples/web in 3.9 to 5.2 s and examples/todo in 9.5 to 11.0 s, the
service answers a page program with its module and the standard
JavaScript it imports, the playground runs it in a frame with no
origin above its output, and its menu offers both, a tab a file,
built into the service's cache ahead of the first click; its nginx
sends the modules gzipped, and the web persona opens examples/todo in
it. The open questions are answered on this page's
recommendations, for the user's veto ("Answers taken", at the end). It
was written to find out what the website's playground
needs in order to run a program that draws a page, with `std/dom` or
`std/ui`, where today it runs programs that print: what the service
sends back, where the page is drawn and what it is kept from doing,
how a program of several files gets into the menu, what tests it, and
what it costs the server.

Issue: [#1102](https://github.com/poolpOrg/deox/issues/1102).

That issue is the survey of the web persona; this page is its line
"The playground shows no page".

## Why

The persona page tells a front-end author that deox builds a page:
`deox web`, `std/dom`, `std/ui`, a to-do list measured against Preact.
The one place on the site where a reader runs deox without installing
it cannot show any of that. The playground compiles a program to
WebAssembly and runs it in the reader's browser, and what it shows is
the program's standard output. Its menu has no program that touches
the DOM, and one typed in by hand does not run.

Why it does not run today, which is what the design starts from:

- `POST /api/compile` (cmd/deox-play) runs `deox web -o out main.dx`
  and answers with `out/app.wasm` alone. `deox web` writes more: the
  JavaScript of the program's `extern "js"` functions, each under
  `js/` at the path the module imports it from. A program that imports
  `dom` needs `js/dom/dom_wasi.js`, and one that imports `js`
  needs `js/js/js_wasi.js`; examples/web and examples/todo need both. The playground's page has neither, so
  the host stops the module before it starts and says which file it
  could not load.
- That refusal is also what keeps the playground safe. The module runs
  in the playground's own document, on deox.cc's origin. A program
  with `std/dom` there could rewrite the page around it, and one with
  `std/js` can reach anything JavaScript can: the site's storage, a
  request to `/api/` as the reader. The playground opens programs from
  a link (`?example=`, and the Share button's address), so the program
  is not always the reader's own. Serving the two files without
  changing where the module runs would make every shared link a
  script run on deox.cc.

So the work is two things that must land together: the files a page
program needs, and a place to run it that is not the site.

## The design

### Where a page program runs: a frame with no origin

A page program runs in an `<iframe>` the playground creates for each
run, with `sandbox="allow-scripts"` and nothing else, its document
given as `srcdoc`. Without `allow-same-origin` the frame's origin is
opaque: it is not deox.cc, it cannot read the playground's document,
cookies or storage, and a request it makes carries none of the
reader's. Without `allow-top-navigation`, `allow-popups`,
`allow-forms`, `allow-modals` and `allow-downloads` it cannot leave
the frame, open a window, post a form, raise a dialog or save a file.

The frame's document is written by the playground, not by the
program: an empty `<body>`, a `<meta http-equiv="Content-Security-Policy">`
that allows scripts from the service's `api/` only, and
connections to nowhere (see "What the page may fetch" below), and one
module script. That script imports the host from the service,
which answers any origin, takes the module and the program's
JavaScript from the playground by `postMessage`, runs the program with
`start`, and posts back what it wrote to standard output and standard
error, its exit status if it ends, and an error if it throws. The
playground shows those in the output pane it already has, under the
frame.

The frame stands where the output pane is: the pane splits, the page
above and the text below, and a program that draws nothing gets the
whole pane as now. Run makes a new frame and drops the old one, which
is also how a page program is stopped: a page program does not end by
itself, it waits for events.

What the frame is kept from doing, in one list, because it is the
part to review:

- reading or changing the playground's document, storage or cookies
  (opaque origin);
- requests with the reader's cookies to deox.cc or anywhere (opaque
  origin, and the policy's `connect-src`);
- navigating the window, opening others, dialogs, forms, downloads
  (the sandbox's missing tokens);
- loading script from anywhere but the service's `api/` (the
  policy's `script-src`);
- `localStorage`, which an opaque origin does not have: see the open
  questions, since examples/todo keeps its list there.

What it is not kept from, first: sending out what the reader gives
the program. The frame can navigate itself (`location`, a link
without a target, a meta refresh), which no policy directive and no
sandbox token stops in today's browsers, and that one request can
carry in its address what the program was given: what the reader
typed into it, its standard input, its arguments and its files. A
shared program is someone else's code. Nothing else of the reader's
can go: not the playground's page, not the programs kept in its
storage, not cookies or storage, since the frame's origin is null;
and the request carries no referrer, so not the shared address
either. The playground sees the frame's second load and drops the
frame, saying so, which stops what the page would do next but not the
request that left. DNS prefetch, which no policy governs either, is
turned off in the frame's document, which Chromium holds to.

What it is not kept from, besides: using the reader's CPU and memory. A loop
that never ends freezes a text program's tab today, and will freeze
the frame, which a browser may or may not run in another process.
That is unchanged.

### What the service sends back

A page program is a web build like any other; what differs is that
its JavaScript must come with it. Two kinds:

- **The standard library's**: `dom/dom_wasi.js` (526 bytes) and
  `js/js_wasi.js` (2,063 bytes) today. They are the compiler's, the same for
  every program, and change only when the playground is rebuilt.
- **The program's own**: a `_wasi.js` file beside a `_wasi.dx` file
  of the program's, for its own `extern "js"` functions. Neither
  examples/web nor examples/todo has one.

The answer keeps one request and one response: `POST /api/compile`
answers with the module as now, and adds a header, `X-Deox-JS`, that
lists the modules the build wrote under `js/`. The page then asks for
each it does not have yet at `GET /api/js/PATH`, which serves the
standard library's JavaScript from the compiler the service runs, by
path, read-only, cacheable until the next rebuild. A program that
prints lists nothing and nothing changes for it.

The program's own JavaScript is not accepted at first: a build whose
`js/` holds a file that is not the standard library's is answered as
a build that failed, with a sentence that says the playground runs
the standard library's JavaScript only. It is an open question
whether to lift that; inside the frame it would be safe, and the cost
is a second kind of file in the request and in the menu.

Whether a program is a page program is not declared: the playground
makes the frame when `X-Deox-JS` names `dom/dom_wasi.js`. A
program that only imports `js` to compute something keeps the text
pane, and still runs in a frame without a visible body, since `js`
reaches as far as `dom` does.

### A program of several files

examples/web is one file that matters (`page_wasi.dx`) and one stub;
examples/todo is three, with `todo.dx` the component and
`page_wasi.dx` what touches the page. The service already builds a
package of several files for the course: `POST /api/test` takes
`{"files": {"name.dx": "source"}}`, up to eight files, each name a
plain one, and builds them in a fresh directory. `POST /api/compile`
takes the same body when its content type is JSON, and one program as
text as now.

In the page, a program of several files uses what an exercise uses:
the tabs above the editor, one a file. In the menu it is an entry of
`presets.json` that names a directory and its files, as an exercise's
entry does, and build.py folds it into `examples/index.json`. The
first entry is examples/web, the counter that fetches a greeting; the
second examples/todo.

### What the page may fetch

examples/web fetches `greeting.txt` from the server beside its page.
In the frame there is no server beside the page, and the policy
allows no connection. The playground already gives a program files
(Inputs, and `presets.json`'s `files`); for a page program the frame's
script answers `web.get` of a relative path from those files and
refuses any other address with the error a failed fetch gives. No
request leaves the frame. Whether to allow real requests, to deox.cc's
own static files or anywhere, is an open question.

### The load on the server

What a page program adds to the service, against what is in place
(deploy/README.md: one compile at a time, 20 s each, sources up to
64 KiB, 30 compiles a minute for one address with a burst of 10, a
cache of 256 modules):

- **A longer compile.** A page program waits, so `deox web` builds it
  with the scheduler and runs binaryen over it, as it does for a
  program with tasks; and `std/ui` is more code than a program that
  prints. On the development machine (an AMD Ryzen AI MAX+ 395, at a
  load average of 15 to 25, one build each, an empty build cache),
  `deox web` took 1.5 s for examples/web and 5.2 s for examples/todo.
  The server has one CPU and is slower: its times are not measured,
  step 1 measures them, and a compile that does not fit well inside
  the 20 s is a reason to stop there. Step 1 measured them on one
  core of the development machine first (below); the server's wait on
  a run there.
- **A larger answer.** The module of examples/web is 252 KB, 74 KB
  gzipped; that of examples/todo 675 KB, 197 KB gzipped (the same
  builds, 2026-12-07). nginx should gzip `application/wasm` for
  `/api/`, which deploy/nginx does not set today.
- **A larger cache entry**, for the same reason: 256 modules of
  todo's size are 170 MB, against the service's 1 GB. The cache could
  count bytes and not entries.
- **`/api/js/`** is a static file a build, read from disk, outside the
  compile limit, cacheable by the browser.
- **No new process and no new state**: the frame runs in the reader's
  browser; the service still holds nothing between requests.

### What stays text-only

- The course's exercises: their tests run each in a fresh instance
  and print `deox test`'s report. A test of a page stays for a later
  step.
- The programs of the documentation, which open in the playground
  from their page: they print.
- Standard input, arguments and written files, in Inputs: a page
  program gets its arguments and its files; standard input stays for
  text programs.
- Format works on the file shown, as now. Share's address carries one
  source, its arguments and its input files; the several sources of a
  page program go in it too, since step 4.

## Alternatives not taken

- **Run the page program in the playground's own document**, in a
  `<div>`. No barrier at all between a shared link's program and
  deox.cc.
- **A frame on another host name** (`play.deox.cc`) instead of an
  opaque origin. It gives the page storage and a real origin, at the
  cost of a certificate, a server block and a second place to deploy.
  Kept as the answer if the opaque origin proves too narrow.
- **Send the site `deox web` writes as an archive** and open it in a
  new tab. The reader loses the editor beside the page, and the tab
  is on deox.cc's origin again.
- **Render on the server** and send HTML. It shows `ui.html`, not a
  page that answers a click.
- **A Web Worker.** It has no DOM.

## How it would be built

Each step is a pull request that leaves the playground working.

1. **This page**, and the time examples/web and examples/todo take
   to build on the server's machine (`deox web` run there by hand,
   which needs the user or the session that hosts the server), added
   to "The load on the server". If todo does not build well inside
   the timeout, the design changes before any code.
   *Done.* On main at f1b7b5318, `deox web` run on
   one core of the development machine (`taskset -c 3`, `nice -n 19`,
   `GOMAXPROCS=1`, at a load average of 7 to 10), with an empty build
   cache and again with it filled:

   | program | time | peak memory | app.wasm | gzip -9 | output |
   |---|---:|---:|---:|---:|---:|
   | examples/web | 1.6 s, 1.5 s | 121 MiB | 139,071 B | 51,429 B | 178 KiB |
   | examples/todo | 3.7 s, 3.7 s | 167 MiB | 427,369 B | 136,532 B | 465 KiB |

   The modules are smaller than the 2026-12-07 builds above, which
   counted debug information a page no longer carries (#1122). What
   each compile costs the service, against its limits (one compile at
   a time, 20 s, 1 GiB for the service, 90% of the CPU):
   - **CPU:** the times above, one compile holding the one slot; the
     server's vCPU is slower by a factor step 1 still has to measure.
   - **Memory:** 121 and 167 MiB at the peak, one at a time.
   - **Disk:** the output directory, 178 and 465 KiB, in the
     service's private /tmp, removed after the answer; the build cache
     the compiler keeps is 20 MiB and does not grow with each run.
   - **The module cache:** 256 of todo's modules are 109 MB, held in
     the service's memory, under its 1 GiB.
   - **Abuse:** the limits stay as they are: 30 compiles a minute for
     one address with a burst of 10, sources of 64 KiB, bodies of
     128 KiB. A page compile holds the slot two to four times as long
     as a program that prints, so a reader waits longer behind others.
   - **The menu's two programs** cost a compile once per rebuild of
     the playground: the cache answers the rest.

   On the server, on 2026-12-08, as the service runs the compiler:
   through deox-sandbox, which names the wasi sysroot
   (`WASI_SYSROOT`), puts binaryen on the path, sets
   `DEOX_WASM_CLANG=clang-20` and binds only its working directory, as
   the user deox-play under deox-play.service's limits. As root, from a
   fresh clone of main that the line removes after:

       d=$(mktemp -d) && git clone -q --depth 1 https://github.com/poolpOrg/deox $d/deox && chown -R deox-play: $d && systemd-run --wait --pipe -p User=deox-play -p WorkingDirectory=$d/deox -p MemoryMax=1G -p MemorySwapMax=0 -p CPUQuota=90% -p TasksMax=64 /opt/deox/bin/deox-sandbox web -o out examples/web; rm -rf $d

   Two runs, the second probably with the file cache warm from the
   first, each exit 0:

   | program | first run | second run |
   |---|---:|---:|
   | examples/web | 5.15 s | 3.88 s |
   | examples/todo | 10.99 s | 9.55 s |

   That is two and a half to three times the development machine's
   single core, and about 15% from one run to the next. The
   memory systemd-run reports is bubblewrap's own, not the
   compiler's, so the server's peak memory is not measured; the
   development machine's 121 and 167 MiB stand for it.

   What it means. todo takes 9.5 to 11 s of the one compile slot, on
   this page's 10 s line and taken as over it, so question 7's answer
   holds: the menu's two entries get modules built ahead, and only an
   edited program is compiled (built into the service's cache at its
   start rather than served as static files: step 4). For an edited
   todo the 20 s stays: it is 1.8 times the slower run, room for a
   server that is busy with the site's pull or the playground's
   rebuild, which run at idle priority beside the service. If the
   journal shows page builds stopped at 20 s, the timeout for a JSON
   body (a page program) alone goes to 30 s. A page program stopped there
   is told that the compile took longer than 20 s, that a page program
   builds here in about 11 s, longer while the service builds another,
   and to try again in a moment (step 2), rather than the timeout being
   lengthened and the one slot held longer. A faster build mode does not help: `DEOX_MODE=fast` gives the
   same module in about the same time, the time being in the passes a
   page program needs (Asyncify) rather than in clang's optimisation.
   What the slot costs others: a compile that finds it taken waits up
   to 10 s and is then told "the service is busy, try again in a
   moment" (a 429), so while a page program builds, a program that
   prints may be told so too. The playground shows it as "compiling
   failed: 429 the service is busy, try again in a moment", and a
   timeout as "compiling failed: 504" with the service's message. Whether one slot and 20 s
   are enough is read from `/api/health` before either changes: since
   the service started, the builds it ran, those stopped at the
   timeout, and the requests refused busy (step 2).
2. **The service.** `X-Deox-JS` on `/api/compile`, `GET /api/js/PATH`
   for the standard library's files, the JSON body of several files,
   the refusal of a program's own JavaScript. Tests in cmd/deox-play,
   with its fake compiler: the header, the paths served and those
   refused (no `..`, nothing outside `js/`), a several-file build's
   cache key.

   *Done.* cmd/deox-play answers a page program's compile with the
   module and `X-Deox-JS`, the paths under `js/` of the standard
   library's JavaScript it imports, which `Access-Control-Expose-Headers`
   lets the page read; the cache keeps the list with the module.
   Each entry is `PATH@VERSION`, the path the module imports and the
   version of the whole set: the first 16 hex digits of a SHA-256 over
   every file's path and bytes. `GET /api/js/VERSION/PATH` serves the
   file from a copy built into the service (`deox.StdJS`, the
   `_wasi.js` files of the toolchain it is built with, embedded alone,
   so the binary does not carry the whole library), only when VERSION
   is the set's, and cached as immutable for a year: a URL names one
   content, so a browser never pairs a module with an older file it
   kept. The version is the set's and not each file's because the
   files import each other by relative paths (`ui/ui_wasi.js` imports
   `../dom/dom_wasi.js`), and an import resolved from a file's URL
   must land on a URL that serves the other file. The path is a key of that copy and no file is opened.
   A test in the root package holds the copy to every `_wasi.js` of
   std, since the embed pattern names one directory level. A build
   whose `js/` holds a file that is not the standard library's, by
   path and by bytes, is a 422 that says so, and is not cached.

   deox and deox-play come from one commit: update-playground builds
   both from one checkout in one step and installs both before it
   restarts the service. Were they ever apart, the compiler's files
   would not match the service's copy and a page program would be
   refused with a 422 that names the file; no module would be served
   with JavaScript of another commit.
   `POST /api/compile` with a JSON body takes a package of 1 to 8
   files under an exercise's names, within the 64 KiB a request has,
   built as one package with its directory cut from the compiler's
   output. Each cache key starts with its kind (`main`, `page`,
   `test`), so no body of one kind takes another's entry. A page
   program stopped at the timeout is told that a page builds here in
   about 11 s; `/api/health` states, since the service started, the
   builds it ran (`builds`), those stopped at the timeout
   (`timeouts`), the requests refused because the slot stayed taken
   (`busy`), and when it started (`since`). Tested by
   TestCompilePageJS, TestStdJS, TestCompilePackage,
   TestPageTimeoutNote and TestHealthCounters with the fake
   compiler, and once by hand with the real one: examples/web sent as
   two files built to its module and four standard files, each served
   as the library has it.
3. **The frame.** playground.js makes the sandboxed frame and its
   document, passes the module and the JavaScript in, shows what
   comes back; the pane splits. A browser test: `TestPlaygroundPage`
   serves htdocs and the service as `deox-play -htdocs` does, opens
   the playground on examples/web in a headless Chromium through the
   WebDriver client the other browser tests use, and checks the DOM
   inside the frame after three clicks, the text pane, and that the
   frame's script cannot read `parent.document`.

   *Done.* playground.js runs a program whose build lists standard
   JavaScript in `X-Deox-JS` in a frame, and every other program in
   the page as before. The frame is `sandbox="allow-scripts"`, its
   document a `srcdoc` the playground writes, with this policy:

   - `default-src 'none'`: nothing that is not named below, and so no
     connection, frame, worker, font or media;
   - `script-src` the service's `api/` URL, the bootstrap by a nonce
     drawn for each Run, and `'wasm-unsafe-eval'` for the module;
   - `style-src 'unsafe-inline'`, for the styles a program sets;
   - `img-src data:`;
   - `base-uri 'none'` and `form-action 'none'`.

   No `blob:`: the module comes by `postMessage` and is compiled from
   its bytes, and nothing is loaded from a blob. The bootstrap says it
   is ready, takes one message from the playground (the module, the
   arguments, standard input, the files, and the `X-Deox-JS` list),
   imports the host and each standard file from
   `api/js/VERSION/`, and runs the program, posting back what it
   prints and how it ends. The playground takes a message only from
   the frame of the last Run, and shows what it says as text. In the
   frame, `localStorage` and `sessionStorage` are a store in memory,
   and `fetch` answers a relative path from the program's files, a 404
   for one it does not have, and fails for any other address, keeping
   the request's signal, so a cancelled request fails as it would. A
   path std/web made absolute against the page's address (the
   frame's `document.baseURI` is the playground's) is read as the
   relative path it was, when the URL parser puts it at the frame's
   origin, with no user or password, under the playground's
   directory, dot segments resolved; any other address stays refused.
   The output pane grows and splits, the page above and the text
   below; a program that imports `js` but not `dom` runs in a hidden
   frame. Run drops the frame first, which is how a page program is
   stopped. `TestPlaygroundPage`, in cmd/deox, runs deox-play with
   `-htdocs` and this deox, opens examples/web in the playground as a
   shared address with its greeting as a file and `selftest`, clicks
   Run in a headless Chromium over DevTools, and checks the counter
   the program drew inside the frame after its three clicks, the
   status and text pane, and, from the program's own world, that
   `parent.document` throws a SecurityError, that the frame's origin
   is `null` and that its `localStorage` is the store in memory. From
   that world it then tries what the policy and the sandbox forbid,
   each at an address of the service that deox-play logs, and checks
   the log holds none of them: a fetch and an XMLHttpRequest to an
   absolute address, an image from it, a form posted to it, and
   `window.top.location` and a link with `target=_top` set to it, after
   which the window still shows the playground and the frame the
   program's page; an inline script without the nonce does not run.
   Last it runs the program again, puts the previous Run's frame back
   in the playground, where it loads its bootstrap again, and has it
   post output and an exit status: the playground's status and text
   pane do not change. And last the program's page navigates its own
   frame to an address of the service: the playground drops the frame
   and says so. The request reaches the service before that, which the
   test logs and does not hold: it is what no browser lets the
   playground stop (see "Where a page program runs"). The frame has
   `referrerpolicy="no-referrer"` and a document whose referrer policy
   is the same, and DNS prefetch off. The playground's About says what
   a shared program can send, and a shared address, when it opens,
   says it in the status line.

   The host and the test runner are versioned with the standard
   library's files, as the values lane asked on reading step 2: the
   service serves `deox_host.js` and `deox_test.js` (which imports
   `./deox_host.js`) at `/api/js/VERSION/` too, the version now taken
   over all of them, and every module comes with `X-Deox-Version`, so
   the playground runs a module with the host of its own build. The
   fixed paths `/api/host.js`, `/api/deox_host.js` and
   `/api/deox_test.js` stay for a page loaded before, answered with
   `Cache-Control: no-cache`.
4. **The menu.** `presets.json`'s entries for examples/web and
   examples/todo, build.py's index, the tabs for their files. The
   site job checks that both build for the browser, as it checks the
   first programs.

   *Done.* build.py takes a
   directory of examples/ with a `_wasi.dx` file as one page program:
   its entry in `examples/index.json` has the kind `page`, the
   directory as `file`, and `files`, its files but the tests, the one
   named after the directory first (else its first `_wasi.dx`). Its
   files leave the list of single programs, and each still opens it,
   at its tab, from its page and from a block tied to it.
   `presets.json` lists examples/web and examples/todo last under
   "first", as "A page: a counter" and "A page: a to-do list", and
   gives examples/web its `greeting.txt`. check.py holds a directory in
   "first" to building for the browser and to `deox fmt`, and does not
   run it: it draws, and `TestPlaygroundPage` runs examples/web. The
   playground opens a page program with a tab a file, each editable,
   sends them as one JSON body, and keeps them in the browser's
   storage and in Share's address, which now carries a program of
   several files. `TestPlaygroundPage` opens examples/web so, as two
   tabs.

   The modules built ahead (answer 7) are built by the service, not
   served as static files: a module the site's build made with its own
   deox could go with another version of the host and the standard
   JavaScript than the service serves. update-playground copies the
   page programs of the commit it runs (each directory of examples/
   with a `_wasi.dx` file, its files but the tests) to
   `/opt/deox/warm`, at each deploy and when only examples/ moved; the
   service may not read `/srv`, where the checkout is. deox-play's
   `-warm` builds each into its cache in the background and keeps it
   there, where no visitor's build evicts it, keyed as the page's
   request of the same files: the menu's first click is a hit. The
   warm-up starts once the service's first build has ended, which
   after a deploy is the updater's check (a warm-up that held the one
   slot for todo's 11 s could make that check wait past the 10 s a
   build waits for a slot and put the previous binaries back), or after
   a minute; builds one program at a time, with the slot, the timeout
   and the sandbox a visitor's build has; looks again every five
   minutes and builds a program whose files changed; and counts what
   it built and what failed in `/api/health` (`warmed`,
   `warm_failed`), never stopping the service. The two modules add
   0.9 MB to the cache in memory and nothing on the disk. What is left
   uncovered: for about 15 s after a restart (the check, web's 4 to
   5 s, todo's 10 to 11 s) a first click compiles, and one that comes
   while todo warms may wait for the slot; after a commit that moves
   only examples/, up to five minutes; and when the site's build and
   the service's are of commits whose examples differ.

   On deox.cc, 2026-12-08: the self-update that brought `-warm`
   replaced update-playground while the older one was running, which
   never called `install_warm`. So the first pass found no
   `/opt/deox/warm` and counted it (`warmed 0`, `warm_failed 1`), and
   the service served on. Once the new updater had run, the next pass
   built both (`warmed 2`, `warm_failed 0`). examples/todo's first
   click from the menu then took 23 ms from the cache, where it had
   taken an 11,283 ms compile before. A first install can show that
   one failure for a few minutes.
5. **The server.** nginx's gzip for `application/wasm`, the cache
   counted in bytes if step 1's sizes ask for it, deploy/README.md.

   *Done.* deploy/nginx's two sites compress `application/wasm` and
   the site's text for a client that asks (`gzip_types`, with
   `gzip_vary`, level 5, from 1 KiB). Tried with this file under a
   local nginx in front of deox-play: examples/web's module, 139,071
   bytes, came back as 52,076 gzipped, and the same module once
   unzipped. The cache stays counted in entries: 256 of todo's 675 KB
   are 170 MB, beside a compile's peak of about 170 MiB, under the
   service's 1 GB, so step 1's sizes do not ask for bytes. nginx's
   configuration is not part of the self-update: it reaches the
   server when `setup.sh` runs again (deploy/README.md).
6. **The persona page.** The web persona's "Start here" says "try a
   page" and links examples/todo in the playground; #1102's line is
   ticked.

   *Done.* htdocs/personas.html's web persona says "try a page in
   the playground" and opens examples/todo there
   (`playground.html?example=examples/todo`), in place of the line
   that said the playground showed text. Steps 2 to 4 are on deox.cc
   since #1378, and step 5's nginx since setup.sh ran on the server on
   2026-12-13. A page program posted to deox.cc's `/api/compile` as the
   playground posts it comes back gzipped: examples/web's module,
   258,061 bytes, in 94,374, and examples/todo's, 414,653 bytes, in
   140,638, each unzipping to the module sent without gzip.
   #1102's line is ticked.

## Open questions

1. **The sandbox.** Is an opaque-origin frame (`sandbox="allow-scripts"`
   and a policy that allows no connection) the barrier wanted, or a
   second host name from the start? Recommended: the opaque origin,
   with the host name kept as the way out.
2. **`localStorage`.** examples/todo keeps its list there, and an
   opaque origin has none. (A) The frame's script gives the program a
   store in memory, gone at each Run (recommended: the page works,
   and nothing of the reader's is kept); (B) the example is changed
   to do without when storage is refused; (C) a second host name, for
   real storage.
3. **Fetch.** (A) `web.get` answered from the program's files only,
   no request leaving the frame (recommended); (B) requests to
   deox.cc's static files allowed; (C) any address allowed, as a
   page on the web has.
4. **A program's own JavaScript.** Refused at first (recommended), or
   accepted as files of the request and run in the frame?
5. **Where the page shows.** The output pane split in two
   (recommended), or a tab beside the output, or the frame taking the
   whole pane with the text under a fold?
6. **Which programs.** examples/web then examples/todo (recommended),
   or a smaller `std/ui` counter written for the playground, if todo
   is too slow to build or too large to send?
7. **The limits.** If examples/todo takes more than a few seconds to
   compile on the server, is the answer a longer timeout for page
   programs, a module built ahead and served as a static file for the
   menu's two entries (editing it then compiles), or a smaller
   example?
8. **Who builds it.** Steps 2 to 4 touch cmd/deox-play, playground.js
   and a browser test: the site lane's files but for the test, which
   sits in cmd/deox beside the main lane's. One lane for all of it,
   or the test with the main lane?

## Answers taken

On 2026-12-08 the leader had the site lane go ahead on this page's own
recommendations, each listed in the pull request for the user's veto:

1. The sandbox: the opaque-origin frame, `sandbox="allow-scripts"`
   and a policy that allows no connection.
2. `localStorage`: (A), a store in memory given by the frame's
   script, gone at each Run.
3. Fetch: (A), `web.get` answered from the program's files only.
4. A program's own JavaScript: refused at first.
5. Where the page shows: the output pane split in two.
6. Which programs: examples/web, then examples/todo.
7. The limits: the 20 s timeout stays; if todo takes more than 10 s
   on the server, the menu's two entries get a module built ahead,
   served as a static file, and editing them compiles as now. Changed
   by the leader on 2026-12-08, for the user's veto: built ahead into
   the service's cache at its start rather than served as a static
   file, which could go with another version of the host (step 4).
8. Who builds it: the site lane, steps 2 to 6; the browser test in
   cmd/deox is read by the main lane, whose files sit beside it.
