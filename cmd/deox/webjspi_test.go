package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// nodeJSPIRun runs the page's module under node with the page's host,
// as a browser would, and prints what it wrote, its code and which way
// its tasks ran, from the module's own import of dx.park; with "nojspi"
// first, in an engine without JSPI.
const nodeJSPIRun = `import { readFileSync } from "node:fs";
if (process.argv[2] === "nojspi") delete WebAssembly.Suspending;
const { run } = await import(new URL("./deox_host.js", import.meta.url).href);
const wasm = readFileSync(new URL("./app.wasm", import.meta.url));
// Which way the tasks run is the module's to say: one built with -jspi
// imports its park, dx.park (deox_host.js).
const jspi = WebAssembly.Module.imports(new WebAssembly.Module(wasm)).some((i) => i.module === "dx" && i.name === "park");
try {
  const r = await run(wasm, { stdout: (s) => process.stdout.write(s), stderr: (s) => process.stdout.write(s) });
  console.log("code " + r.code + " jspi " + jspi);
} catch (e) {
  console.log("error: " + e.message);
}
`

// windowOut is jspi/window.dx's whole output, its code but: no drop of a
// call-in's cycle anywhere, before "waited" least of all (#2047), and the
// chain run to its end (#2062).
const windowOut = "T received\nwaited\nchain 40\n"

// TestWebJSPI builds programs with tasks for a page both ways, with
// -asyncify and with -jspi, on both backends, and runs each under node
// with the page's host (deox_host.js): the same output and code either
// way, the -jspi module run through JSPI and the other not, a task's
// panic ending the page with 134, and a -jspi page in an engine without
// JSPI refused with why, where it would otherwise hang.
func TestWebJSPI(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	if out, err := exec.Command("node", "-e", `process.exit(typeof WebAssembly.Suspending === "function" && typeof WebAssembly.promising === "function" ? 0 : 1)`).CombinedOutput(); err != nil {
		v, _ := exec.Command("node", "--version").Output()
		t.Skipf("this node (%s) has no JSPI: %v %s", strings.TrimSpace(string(v)), err, out)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	run := func(t *testing.T, dir string, args ...string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(nodeJSPIRun), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("node", append([]string{"run.mjs"}, args...)...)
		cmd.Dir = dir
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	// A page that waits on the page alone: node, with no timer or I/O
	// of the host's left, ends with the host's wait unsettled ("Detected
	// unsettled top-level await"), where a browser keeps the page open;
	// d bounds a hang. What it printed, and whether d stopped it.
	runFor := func(t *testing.T, dir string, d time.Duration) (string, bool) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(nodeJSPIRun), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", "run.mjs")
		cmd.Dir = dir
		out, _ := cmd.CombinedOutput()
		return string(out), ctx.Err() != nil
	}
	for _, c := range []struct{ prog, want string }{
		{"tasks.dx", "sum 96\ncode 0 jspi "},
		{"boom.dx", "panic: a task panics"},
		{"reverse.dx", "overwritten 0\ncode 0 jspi "},
		{"deep.dx", "panic: stack overflow"},
		// A task's end, and main's, collect until no cycle is left, and
		// a group counts its task out only after (#2047): in a page,
		// with Asyncify and with -jspi.
		{"../wasmend/taskend.dx", wasmTaskEndOut + "code 0 jspi "},
		// The same at the end of a task js.run starts, no closure task
		// of a group or a scope (dx_spawn), and at main's end in a
		// program with no task (#2047, the leader's rows).
		{"jsrun.dx", "drop js.run's task 1\ndrop js.run's task 2\ndrop js.run's task 3\nresolved 1\nmain waited\ncode 0 jspi "},
		{"../freestanding/endchains.dx", endChainsWant + "code 0 jspi "},
		// A page's call-in between a task's pick and its resume: it
		// buffers into the program's roots, never the picked task's,
		// whose end would run its drops between "T received" and
		// "waited" (gpu's review; before the fix, under -jspi, "drop
		// made by a call-in, step 2" came between them). The whole
		// output is held: main waits for the chain with a sleeper, as
		// the runtime counts a wait (#2062; a page whose main waits on a
		// js.Func alone waits for it since #2064: functimer.dx).
		{"window.dx", windowOut + "code 0 jspi "},
		// The page's calls into the program between two tasks' runs
		// (#2062). A call-in's panic runs its own cleanups, not the
		// parked task's, and ends the page; a call-in, between a task's
		// pick and its resume too, runs under no scrub mark, so a
		// closure that holds a key scrubs its own frame; a deadlock is
		// reported as one, with no cleanup of main's and against no
		// task's stack. No row may print a drop.
		{"callinpanic.dx", "callback runs\npanic: the callback panics\ncode 134 jspi "},
		{"callinscrub.dx", "T kept its mark: true\ncall-ins under a mark: 0 before the closure, 0 after, of 40\ncode 0 jspi "},
		{"pagedeadlock.dx", "panic: every task is waiting, and nothing can wake one: a deadlock\n"},
		// The running drop list (#2068): while A is parked inside a drop
		// of its chain, B's release and a call-in's are each done when
		// they return, the call-in's drops on its own stack.
		// A recursive value's cells, freed from the running task's
		// list (#2078): each release ends its own chain.
		{"cells.dx", "B released its chain: 3000 of 3000 dropped\nC, a call-in, released its chain: 1000 of 1000 dropped\nA released its chain: 3000 of 3000 dropped\nat the end: A 3000, B 3000, C 1000\ncode 0 jspi "},
		{"droplist.dx", "B released its chain: 9000 of 9000 dropped\nC, a call-in, released its chain: 3000 of 3000 dropped, 0 on another stack\nA released its chain: 9000 of 9000 dropped\nat the end: A 9000, B 9000, C 3000, 0 of C's on another stack\ncode 0 jspi "},
		// A drop that panics in a release (#2101): the panic's cleanup
		// drops the cells the release had queued, then main's keep is
		// released whole, in a page as under wasmtime
		// (TestWasmEndCollect); the page ends with the panic.
		{"../wasmend/cellunwind.dx", "keep 100 of 100; the panicking chain 24 of 50\n"},
		{"../wasmend/cellqueued.dx", "keep 100 of 100; the panicking chain 48 of 50\n"},
		// A task's end collects a cycle and a member's drop panics: the
		// panic's cleanup drops the other member too, through the
		// collection's pad (#2121; gpu's row). Before, "drop b" alone.
		{"collectpanic.dx", "drop b\ndrop a\n"},
		// Sleepers that watch their group's stop wake in deadline order
		// after the page stalls past several deadlines, and a cancel
		// still ends such a sleep at once (#2130).
		{"sleeporder.dx", "woke in order 43210\ncode 0 jspi "},
		{"sleepcancel.dx", "woke at the cancel: true\nwaited\ncode 0 jspi "},
		// A call from the page runs in no task between two runs (#2079):
		// a group it opens is no child of the task that ran last, so
		// cancelling that task's group leaves it alone; and a group whose
		// last handle it drops is not its own, so the drop waits, which a
		// call from the page cannot, and says so.
		{"callingroup.dx", "the call-in's task: cancelled false\n"},
		{"callindrop.dx", "panic: a function JavaScript called would park"},
		// A live js.Func is a way in, as an export is for C (SPEC
		// §11.16, #2064): main waiting on a channel only a callback
		// feeds waits for it, where the page reported a deadlock before
		// any came. A js.Func dropped before the wait leaves no way in,
		// and a panic whose cleanup waits ends the page with the panic
		// even while one is live.
		{"functimer.dx", "woke with 1\ncode 0 jspi "},
		{"funcclick.dx", "main waits for a click\nclick heard\nwoke with 1\ncode 0 jspi "},
		{"funcdropped.dx", "panic: every task is waiting, and nothing can wake one: a deadlock\n"},
		{"funcpanic.dx", "panic: main panics (and its cleanup waited: every task is waiting, and nothing can wake one)"},
		// An export alone is a way in too (asm's probe): the page waits
		// for a call, with no deadlock and no end, until node, holding
		// nothing else, ends with the host's wait unsettled.
		{"exportwait.dx", "main waits\n"},
		// A function that panics under a Mutex's lock poisons it and
		// releases it (#2105): the cleanup that locks it again panics
		// naming the first panic, where it waited for the lock.
		{"poisoned.dx", "panic: poisoned mutex: a function panicked holding its lock: f panics holding the lock"},
	} {
		for _, backend := range wasmBackends {
			for _, jspi := range []bool{false, true} {
				name := strings.TrimSuffix(filepath.Base(c.prog), ".dx") + "/" + backend
				// One module a row: -asyncify builds app.wasm alone, the
				// module node runs, where deox web with neither flag would
				// build app.jspi.wasm beside it, never loaded here (#2321).
				args := []string{"web", "-backend=" + backend, "-asyncify"}
				if jspi {
					name += "/jspi"
					args = []string{"web", "-backend=" + backend, "-jspi"}
				}
				t.Run(name, func(t *testing.T) {
					out := filepath.Join(t.TempDir(), "web")
					args := append(args, "-o", out, filepath.Join(wd, "testdata", "jspi", c.prog))
					if o, errs, code := cli(t, cache, wd, "", args...); code != 0 {
						t.Fatalf("deox %s: exit %d\n%s%s", strings.Join(args, " "), code, o, errs)
					}
					var got string
					if c.prog == "exportwait.dx" {
						var stopped bool
						got, stopped = runFor(t, out, 30*time.Second)
						if stopped || !strings.HasPrefix(got, "main waits\n") || !strings.Contains(got, "unsettled top-level await") || strings.Contains(got, "panic:") || strings.Contains(got, "code ") {
							t.Errorf("want %q, then the host's wait left unsettled, with no report and no end (stopped by the bound: %v):\n%s", c.want, stopped, got)
						}
					} else {
						got = run(t, out)
					}
					way := "jspi false"
					if jspi {
						way = "jspi true"
					}
					if !strings.Contains(got, c.want) {
						t.Errorf("want %q:\n%s", c.want, got)
					}
					if c.prog == "poisoned.dx" && (strings.Contains(got, "cleanup waited") || strings.Contains(got, "took the lock")) {
						t.Errorf("the cleanup waited for the lock, or took it:\n%s", got)
					}
					if strings.HasPrefix(c.prog, "callin") || c.prog == "pagedeadlock.dx" {
						if strings.Contains(got, "drop ") {
							t.Errorf("a cleanup of a parked task's ran:\n%s", got)
						}
					}
					if c.prog == "window.dx" && !strings.HasPrefix(got, windowOut) {
						t.Errorf("want the whole output %q, then the code:\n%s", windowOut, got)
					}
					if c.prog == "callingroup.dx" && !strings.Contains(got, "end\ncode 0 "+way) {
						t.Errorf("want the page to end with 0, %s:\n%s", way, got)
					}
					if c.prog == "callindrop.dx" && (strings.Contains(got, "without waiting") || !strings.Contains(got, "code 134 "+way)) {
						t.Errorf("want the call-in's drop refused, and the page ended with 134, %s:\n%s", way, got)
					}
					if (c.prog == "pagedeadlock.dx" || c.prog == "funcdropped.dx" || c.prog == "funcpanic.dx" || c.prog == "poisoned.dx") && !strings.Contains(got, "code 134 "+way) {
						t.Errorf("want the page ended with 134, %s:\n%s", way, got)
					}
					if c.prog == "tasks.dx" && !strings.Contains(got, way) {
						t.Errorf("want %q:\n%s", way, got)
					}
					// A page with no task to suspend runs without JSPI's
					// suspension either way: its code line says jspi false.
					if strings.HasPrefix(c.prog, "../wasmend/cell") && (!strings.Contains(got, "panic: an item's drop panics\n") || !strings.Contains(got, "code 134 jspi ")) {
						t.Errorf("want the item's panic, and the page ended with 134:\n%s", got)
					}
					if (c.prog == "boom.dx" || c.prog == "deep.dx") && !strings.Contains(got, "code 134 "+way) {
						t.Errorf("want the page ended with 134, %s:\n%s", way, got)
					}
					if jspi && c.prog == "tasks.dx" {
						if got := run(t, out, "nojspi"); !strings.Contains(got, "error: this page was built with deox web -jspi and needs WebAssembly JSPI") {
							t.Errorf("without JSPI, want the page refused with why:\n%s", got)
						}
					}
				})
			}
		}
	}
}

// chromiumMajor is the major version of the Chromium at chrome, which
// it prints; 0 when it says none.
func chromiumMajor(t *testing.T, chrome string) (int, string) {
	out, err := exec.Command(chrome, "--version").Output()
	if err != nil {
		t.Fatalf("%s --version: %v", chrome, err)
	}
	v := strings.TrimSpace(string(out))
	m := regexp.MustCompile(`(\d+)\.\d+`).FindStringSubmatch(v)
	if m == nil {
		return 0, v
	}
	n, _ := strconv.Atoi(m[1])
	return n, v
}

// jspiRefused is the page's status where a -jspi page meets a browser
// without JSPI (deox_host.js).
const jspiRefused = `<div id="status" class="err">could not run: Error: this page was built with deox web -jspi and needs WebAssembly JSPI, which this browser does not have`

// TestWebJSPIBrowser builds examples/web and examples/todo with deox web
// -jspi and runs their selftests as TestWebBrowser and TestTodoBrowser
// run their Asyncify builds: in a headless Chromium of 137 or later,
// which has JSPI, a fetch, a sleep and clicks, each page as it ends
// with Asyncify. WebKitGTK and Firefox are asked whether they have JSPI
// (webdriverJSPI), not judged by their names, which changed with
// WebKitGTK 2.54 (#1498): one that has it must run the page as
// Chromium does, one that has not must refuse it with why, where it
// would otherwise never start. Which way each went is logged. Safari is
// tested nowhere here.
func TestWebJSPIBrowser(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen")
	}
	pages := []struct {
		name, src string
		check     func(t *testing.T, dom string)
	}{
		{"web", "../../examples/web", checkPage},
		{"todo", "../../examples/todo", func(t *testing.T, dom string) {
			if status := regexp.MustCompile(`<div id="status">[^<]*</div>`).FindString(dom); status != `<div id="status">exited with status 0</div>` {
				t.Errorf("the page's status: %s\nthe whole DOM:\n%s", status, dom)
			}
			checkTodo(t, regexp.MustCompile(`(?s)<main id="app"[^>]*>.*?</main>`).FindString(dom), dom)
		}},
	}
	for _, p := range pages {
		t.Run(p.name, func(t *testing.T) {
			dir := t.TempDir()
			src, err := filepath.Abs(p.src)
			if err != nil {
				t.Fatal(err)
			}
			site := filepath.Join(dir, "site")
			if o, errs, code := cli(t, t.TempDir(), dir, "", "web", "-jspi", "-o", site, src); code != 0 {
				t.Fatalf("deox web -jspi: exit %d\n%s%s", code, o, errs)
			}
			if err := os.WriteFile(filepath.Join(site, "greeting.txt"), []byte("hello from the server\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.FileServer(http.Dir(site)))
			defer srv.Close()
			url := srv.URL + "/?arg=selftest"
			t.Run("chromium", func(t *testing.T) {
				chrome := browser(t)
				major, version := chromiumMajor(t, chrome)
				t.Logf("Chromium: %s", version)
				if major < 137 {
					t.Skipf("%s has no JSPI, which Chromium has from 137", version)
				}
				dom, logged := drive(t, chrome, filepath.Join(dir, "profile"), url)
				p.check(t, dom)
				if t.Failed() {
					t.Logf("the page logged:\n%s", logged)
				}
			})
			t.Run("webkitgtk", func(t *testing.T) {
				wd := startWebDriver(t, webkitDriver(t), func(port int) []string { return []string{fmt.Sprintf("--port=%d", port)} }, map[string]any{}, true)
				defer wd.stop()
				webdriverJSPI(t, wd, srv.URL, url, "WebKitGTK", p.check)
			})
			t.Run("firefox", func(t *testing.T) {
				caps := map[string]any{"browserName": "firefox", "moz:firefoxOptions": map[string]any{"args": []string{"-headless"}}}
				wd := startWebDriver(t, firefoxDriver(t), func(port int) []string { return []string{"--port", fmt.Sprint(port)} }, caps, false)
				defer wd.stop()
				webdriverJSPI(t, wd, srv.URL, url, "Firefox", p.check)
			})
		})
	}
}

// jspiProbe says whether the page's engine has what deox_host.js needs
// to run a -jspi module, as the host itself asks.
const jspiProbe = `return String(typeof WebAssembly === "object" && typeof WebAssembly.Suspending === "function" && typeof WebAssembly.promising === "function");`

// webdriverJSPI asks the browser of wd, on a page of the test's server
// (origin), whether it has JSPI, then loads url, the -jspi page: with
// JSPI, check holds the page to what its selftest leaves; without, the
// page must be refused with why.
func webdriverJSPI(t *testing.T, wd *webDriver, origin, url, browser string, check func(t *testing.T, dom string)) {
	t.Helper()
	if err := wd.navigate(origin + "/"); err != nil {
		t.Fatalf("navigate: %v\n%s", err, wd.logged())
	}
	has, err := wd.script(jspiProbe)
	if err != nil || (has != "true" && has != "false") {
		t.Fatalf("asking %s whether it has JSPI: %q %v\n%s", browser, has, err, wd.logged())
	}
	dom, logged := driveWebDriver(t, wd, url)
	if has == "true" {
		t.Logf("%s has JSPI: the page must run", browser)
		check(t, dom)
		if t.Failed() {
			t.Logf("%s", logged)
		}
		return
	}
	t.Logf("%s has no JSPI: the page must be refused", browser)
	if !strings.Contains(dom, jspiRefused) {
		t.Errorf("%s, which has no JSPI: want the page refused with why\n%s\nthe whole DOM:\n%s\n%s", browser, jspiRefused, dom, logged)
	}
}
