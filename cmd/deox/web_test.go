package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// nodeRunner is a script that runs a module with deox_host.js under
// node, as a page would: its output to the process's, its status the
// process's.
const nodeRunner = `import { run } from "./deox_host.js";
import { readFileSync } from "node:fs";
const [wasm, ...args] = process.argv.slice(2);
const r = await run(readFileSync(wasm), {
  args: ["prog", ...args],
  stdout: (t) => process.stdout.write(t),
  stderr: (t) => process.stderr.write(t),
  files: { "/data/in.txt": "from the page\n" },
});
process.exitCode = r.code;
`

// hideJSPI makes node a browser without JavaScript Promise Integration,
// as far as a host imported after it can tell.
const hideJSPI = "delete WebAssembly.Suspending;\ndelete WebAssembly.promising;\n"

// nodeRunnerHidden is nodeRunner in a browser without JSPI.
var nodeRunnerHidden = hideJSPI + strings.Replace(nodeRunner,
	`import { run } from "./deox_host.js";`, `const { run } = await import("./deox_host.js");`, 1)

// nodeRunnerNoJSPI runs a module as nodeRunner does, in a page without
// JavaScript Promise Integration as far as the host can tell, and
// counts the ticks of a page timer while it runs: none means the
// module held the page.
var nodeRunnerNoJSPI = hideJSPI + `const { run } = await import("./deox_host.js");
import { readFileSync } from "node:fs";
const [wasm, ...args] = process.argv.slice(2);
let ticks = 0;
const timer = setInterval(() => ticks++, 5);
const r = await run(readFileSync(wasm), {
  args: ["prog", ...args],
  stdout: (t) => process.stdout.write(t),
  stderr: (t) => process.stderr.write(t),
  files: { "/data/in.txt": "from the page\n" },
});
clearInterval(timer);
if (ticks === 0) throw new Error("the page's timer never ran");
process.exitCode = r.code;
`

// jsExportsRunner starts a module with deox_host.js under node and
// calls its exports while it runs (TestWeb's js exports case).
const jsExportsRunner = `import { readFileSync } from "node:fs";
import { start } from "./deox_host.js";
globalThis.bus = new EventTarget();
const app = await start(readFileSync(process.argv[2]), { stdout: (t) => process.stdout.write(t), stderr: (t) => process.stderr.write(t) });
const x = app.exports;
console.log(x.greet("ada"), x.add(2, 3), x.pick({ a: "b" }, "a"), x.size(new Uint8Array(7)));
console.log(await x.later("x"));
try { await x.fails(); } catch (e) { console.log("rejected", e.message); }
console.log("twice", globalThis.twice(21));
for (let i = 1; i <= 5; i++) bus.dispatchEvent(new CustomEvent("ping", { detail: i }));
await new Promise((r) => setTimeout(r, 20));
bus.dispatchEvent(new CustomEvent("ping", { detail: 6 }));
await new Promise((r) => setTimeout(r, 20));
globalThis.openGate("gate open");
const r = await app.done;
try { x.greet("late"); } catch (e) { console.log(e.message); }
process.exitCode = r.code;
`

// TestWeb builds with deox web and runs the module under node with the
// host it writes: an example's selftest prints what it prints under
// wasmtime, and a program with tasks sleeps, reads the files the page
// gave it, writes others, and fetches from a server.
func TestWeb(t *testing.T) {
	wasmReady(t)
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) { testWeb(t, backend) })
	}
}

func testWeb(t *testing.T, backend string) {
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	cache, dir := t.TempDir(), t.TempDir()
	site := func(t *testing.T, src, name string) string {
		t.Helper()
		out := filepath.Join(dir, name)
		// The Asyncify module alone: TestWebJSPI runs the JSPI one, and a
		// page of both modules is the browser tests'.
		if o, errs, code := cli(t, cache, dir, "", "web", "-asyncify", "-backend="+backend, "-o", out, src); code != 0 {
			t.Fatalf("deox web %s: exit %d\n%s%s", name, code, o, errs)
		}
		for _, f := range []string{"app.wasm", "deox_host.js", "index.html"} {
			if _, err := os.Stat(filepath.Join(out, f)); err != nil {
				t.Fatalf("deox web wrote no %s", f)
			}
		}
		if err := os.WriteFile(filepath.Join(out, "run.mjs"), []byte(nodeRunner), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "nojspi.mjs"), []byte(nodeRunnerNoJSPI), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "hidden.mjs"), []byte(nodeRunnerHidden), 0o644); err != nil {
			t.Fatal(err)
		}
		// A browser without JSPI (docs/web-event-loop.md, step 4): the
		// host has one way to wait, the page's event loop, and does not
		// look for JSPI to pick another. A page built without -jspi has
		// none of the -jspi run loop either (#1463): no name of JSPI's
		// and no dx_jspi_ export, only the line that tells a -jspi
		// module by its import of dx.park, to refuse it.
		host, err := os.ReadFile(filepath.Join(out, "deox_host.js"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(host), `const jspi = WebAssembly.Module.imports(module).some((i) => i.module === "dx" && i.name === "park");`) {
			t.Errorf("deox_host.js does not tell a -jspi module by its import of dx.park")
		}
		for _, name := range []string{"Suspending", "promising", "dx_jspi_", "jspiPark", "// jspi"} {
			if strings.Contains(string(host), name) {
				t.Errorf("a page built without -jspi has %q in its deox_host.js: the -jspi run loop is downloaded by a page that cannot use it", name)
			}
		}
		return out
	}
	nodeWith := func(runner, site string, args ...string) (string, error) {
		cmd := exec.Command("node", append([]string{runner, "app.wasm"}, args...)...)
		cmd.Dir = site
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// node runs a module as a page with JSPI and as one without, and
	// fails a test where the two print differently, but for the line of
	// a stack that names the runner.
	node := func(site string, args ...string) (string, error) {
		got, err := nodeWith("run.mjs", site, args...)
		hidden, herr := nodeWith("hidden.mjs", site, args...)
		runnerless := func(s string) string {
			var keep []string
			for _, l := range strings.Split(s, "\n") {
				if !strings.Contains(l, ".mjs:") {
					keep = append(keep, l)
				}
			}
			return strings.Join(keep, "\n")
		}
		if runnerless(hidden) != runnerless(got) || (herr == nil) != (err == nil) {
			t.Errorf("without JSPI: %v\n%s\nwith JSPI: %v\n%s", herr, hidden, err, got)
		}
		return got, err
	}
	t.Run("diff", func(t *testing.T) {
		src, _ := filepath.Abs(filepath.Join("..", "..", "examples", "diff.dx"))
		s := site(t, src, "diff")
		want, err := exec.Command("wasmtime", "run", filepath.Join(s, "app.wasm"), "selftest").CombinedOutput()
		if err != nil {
			t.Fatalf("under wasmtime: %v\n%s", err, want)
		}
		got, err := node(s, "selftest")
		if err != nil || got != string(want) {
			t.Errorf("under node: %v\n%s\nwant, as under wasmtime:\n%s", err, got, want)
		}
	})
	t.Run("page", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			switch r.URL.Path {
			case "/missing":
				http.NotFound(w, r)
				return
			case "/slow":
				// Longer than the program waits: its timeout, its
				// context or its stop channel ends the request first.
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
				return
			case "/moved":
				http.Redirect(w, r, "/hello", http.StatusFound)
				return
			case "/headers":
				w.Header().Set("X-Reply", "got "+r.Header.Get("X-Token"))
				w.Header().Add("X-Many", "one")
				w.Header().Add("X-Many", "two")
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, "%s %s", r.Method, body)
				return
			}
			fmt.Fprintf(w, "%s %s %s %s", r.Method, r.URL.Path, r.Header.Get("Content-Type"), body)
		}))
		defer srv.Close()
		src := filepath.Join(dir, "page.dx")
		text := `import "context"
import "net/http"
import "os"
import "strings"
import "task"
import "time"
import "web"

fn main() -> Result[(), Error] {
    let c = chan int()
    let g = task.group()
    // Each task wakes a fixed time after one instant, 300, 200 and
    // 100 ms for 0, 1 and 2, whenever it started: a task the runner
    // starts late sleeps that much less, so the order is the deadlines'
    // and not the start times' (it once read 201 on a loaded runner
    // when each slept 20 ms steps from its own start). The 100 ms steps
    // leave a task that much room to start late.
    let start = time.now()
    for i in 0..3 {
        let tx = c
        g.start(fn() {
            let wake = time.milliseconds(100 * (3 - i)) - time.since(start)
            if wake > time.milliseconds(0) { time.sleep(wake) }
            tx <- i
        })
    }
    let mut order = 0
    for _ in 0..3 { order = order * 10 + (<-c or 9) }
    println(f"woke in order {order}")
    println(f"given: {strings.trim_space(os.read_file("/data/in.txt")?)}")
    os.write_file("/data/out.txt", "written")?
    println(f"listed: {os.list_dir("/data")?.len()}")
    let args = os.args()
    let base = args.get(1) or ""
    let got = web.get(base + "/hello")?
    println(f"get: {got.status} {got.body}")
    let sent = web.post(base + "/echo", "application/json", "{}")?
    println(f"post: {sent.status} {sent.body}")
    println(f"missing: {web.get(base + "/missing")?.status}")
    match web.get("http://127.0.0.1:1/") {
        Ok(_)  => println("a closed port answered")
        Err(e) => println(f"refused: {e.message()}")
    }
    // Any method, headers both ways, the status and the URL that answered.
    let mut req = http.request("put", base + "/headers", "payload")?
    req.headers.set("X-Token", "t1")
    let r = web.client().send(req)?
    println(f"put: {r.status} {r.ok()} {r.body} {r.headers.get("x-reply") or "none"} {r.headers.get_all("X-Many").len()}")
    let h = web.client().head(base + "/hello")?
    println(f"head: {h.status} {h.body.len()}")
    let moved = web.get(base + "/moved")?
    println(f"moved: {moved.status} {strings.ends_with(moved.url, "/hello")}")
    let mut strict = web.client()
    strict.follow_redirects = false
    match strict.get(base + "/moved") {
        Ok(_)  => println("a refused redirect was followed")
        Err(e) => println(f"not followed: {web.is_cancelled(e)} {web.is_timeout(e)}")
    }
    match web.client().send(http.request("GET", base + "/hello", "a body")?) {
        Ok(_)  => println("a GET with a body was sent")
        Err(e) => println(e.message())
    }
    // Ended three ways: the client's timeout, a context, a stop channel.
    let mut quick = web.client()
    quick.timeout = time.milliseconds(100)
    match quick.get(base + "/slow") {
        Ok(_)  => println("the slow one answered")
        Err(e) => println(f"timeout: {web.is_timeout(e)} {e.message()}")
    }
    let ctx = context.with_timeout(context.background(), time.milliseconds(100))
    match web.get_ctx(ctx, base + "/slow") {
        Ok(_)  => println("the slow one answered")
        Err(e) => println(f"context: {web.is_cancelled(e)} {e.message()}")
    }
    let stop = chan ()()
    let g2 = task.group()
    let closer = stop
    g2.start(fn() {
        time.sleep(time.milliseconds(100))
        close(closer)
    })
    match web.client().send_until(http.request("GET", base + "/slow", "")?, stop) {
        Ok(_)  => println("the slow one answered")
        Err(e) => println(f"stopped: {web.is_cancelled(e)}")
    }
    return Ok
}
`
		if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		s := site(t, src, "page")
		want := "woke in order 210\ngiven: from the page\nlisted: 2\nget: 200 GET /hello  \npost: 200 POST /echo application/json {}\nmissing: 404\nrefused: web: GET http://127.0.0.1:1/: the page could not fetch it\n" +
			"put: 201 true PUT payload got t1 1\nhead: 200 0\nmoved: 200 true\nnot followed: false false\n" +
			"web: malformed request: a GET has no body\ntimeout: true web: timeout\ncontext: true web: cancelled\nstopped: true\n"
		for _, runner := range []string{"run.mjs", "nojspi.mjs"} {
			got, err := nodeWith(runner, s, srv.URL)
			if err != nil || got != want {
				t.Errorf("under node, %s: %v\n%s\nwant:\n%s", runner, err, got, want)
			}
			if strings.Contains(got, "a closed port") {
				t.Errorf("%s: a fetch to a closed port succeeded", runner)
			}
		}
	})
	// A fetch parks its task, not the module (docs/web-event-loop.md,
	// step 2): two tasks fetch from a server that answers neither until
	// both requests are in, which a module waiting whole on the first
	// cannot get past. The main task, which fetches nothing, waits on
	// them with nothing to run and no sleeper: the scheduler waits on
	// the page. With and without JSPI.
	t.Run("parks", func(t *testing.T) {
		var mu sync.Mutex
		arrived := 0
		both := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			wait := both
			if arrived++; arrived%2 == 0 {
				close(both)
				both = make(chan struct{})
			}
			mu.Unlock()
			select {
			case <-wait:
			case <-time.After(10 * time.Second):
				http.Error(w, "alone", http.StatusGatewayTimeout)
				return
			}
			// Long enough for the page's own timer to tick meanwhile.
			time.Sleep(30 * time.Millisecond)
			fmt.Fprintf(w, "%s", r.URL.Path)
		}))
		defer srv.Close()
		src := filepath.Join(dir, "parks.dx")
		text := `import "os"
import "task"
import "web"

fn main() {
    let args = os.args()
    let base = args.get(1) or ""
    let c = chan string()
    let g = task.group()
    for name in ["/a", "/b"] {
        let url = base + name
        let tx = c
        g.start(fn() {
            match web.get(url) {
                Ok(r)  => tx <- f"{r.status} {r.body}"
                Err(e) => tx <- f"{e}"
            }
        })
    }
    for _ in 0..2 { println(<-c or "closed") }
}
`
		if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		s := site(t, src, "parks")
		for _, runner := range []string{"run.mjs", "nojspi.mjs"} {
			got, err := nodeWith(runner, s, srv.URL)
			if err != nil || (got != "200 /a\n200 /b\n" && got != "200 /b\n200 /a\n") {
				t.Errorf("under node, %s: %v\n%s\nwant 200 /a and 200 /b, in either order", runner, err, got)
			}
		}
	})
	// extern "js" (docs/js.md, step 1): numbers and bools across, from
	// the file beside the declaring one, which deox web copies under js/.
	t.Run("js", func(t *testing.T) {
		pkg := filepath.Join(dir, "jsapp")
		if err := os.MkdirAll(pkg, 0o755); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(pkg, "app_wasi.dx")
		text := `extern "js" fn add(a: i32, b: i32) -> i32
extern "js" fn twice(x: int) -> int
extern "js" fn half(x: f64) -> f32
extern "js" fn is_big(x: f64) -> bool
extern "js" fn wrap(x: i32) -> u8
extern "js" fn neg(x: i32) -> i8
extern "js" fn note(x: u64)

fn main() {
    unsafe {
        note(18446744073709551615)
        println(f"{add(2, 3)} {twice(1 << 40)} {half(3.0)} {is_big(3.5)} {is_big(0.5)} {wrap(300)} {neg(200)}")
    }
}
`
		js := `export function add(a, b) { return a + b; }
export function twice(x) { return x * 2n; }
export function half(x) { return x / 2; }
export function is_big(x) { return x > 1; }
export function wrap(x) { return x; }
export function neg(x) { return x; }
export function note(x) { console.log("note " + x); }
`
		for name, content := range map[string]string{src: text, filepath.Join(pkg, "app_wasi.js"): js} {
			if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s := site(t, src, "js")
		if _, err := os.Stat(filepath.Join(s, "js", "main", "app_wasi.js")); err != nil {
			t.Fatalf("deox web did not copy the JS: %v", err)
		}
		// A u64 crosses as a bigint, raised unsigned by the host's
		// wrapper; a result narrower than an i32 is narrowed on the way in.
		got, err := node(s)
		want := "note 18446744073709551615\n5 2199023255552 1.5 true false 44 -56\n"
		if err != nil || got != want {
			t.Errorf("under node: %v\n%s\nwant:\n%s", err, got, want)
		}
		// An export the program needs and the file lacks stops the
		// module before it starts, naming both.
		if err := os.WriteFile(filepath.Join(s, "js", "main", "app_wasi.js"), []byte(strings.Replace(js, "export function neg", "function neg", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err = node(s)
		if err == nil || !strings.Contains(got, `main/app_wasi.js has no exported function neg, which the program declares extern "js"`) {
			t.Errorf("without the export: %v\n%s", err, got)
		}
	})
	// Tasks that sleep, in a page without JSPI: the scheduler returns to
	// the page's event loop, which resumes it, and the page's own timer
	// ticks meanwhile. Where the page has JSPI it prints the same.
	t.Run("nojspi", func(t *testing.T) {
		src := filepath.Join(dir, "sleeps.dx")
		text := `import "task"
import "time"

fn main() {
    let c = chan int()
    let g = task.group()
    // Each task wakes a fixed time after one instant, 300, 200 and
    // 100 ms for 0, 1 and 2, whenever it started: a task the runner
    // starts late sleeps that much less, so the order is the deadlines'
    // and not the start times' (it once read 201 on a loaded runner
    // when each slept 20 ms steps from its own start). The 100 ms steps
    // leave a task that much room to start late.
    let start = time.now()
    for i in 0..3 {
        let tx = c
        g.start(fn() {
            let wake = time.milliseconds(100 * (3 - i)) - time.since(start)
            if wake > time.milliseconds(0) { time.sleep(wake) }
            tx <- i
        })
    }
    let mut order = 0
    for _ in 0..3 { order = order * 10 + (<-c or 9) }
    time.sleep(time.milliseconds(30))
    println(f"woke in order {order}")
}
`
		if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		s := site(t, src, "sleeps")
		const want = "woke in order 210\n"
		for _, runner := range []string{"run.mjs", "nojspi.mjs"} {
			got, err := nodeWith(runner, s)
			if err != nil || got != want {
				t.Errorf("under node, %s: %v\n%s\nwant:\n%s", runner, err, got, want)
			}
		}
	})
	// Strings, byte slices and throws (docs/js.md, step 2): the host's
	// wrappers, from the module's deox.js section.
	t.Run("js strings", func(t *testing.T) {
		pkg := filepath.Join(dir, "jsstrings")
		if err := os.MkdirAll(pkg, 0o755); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(pkg, "app_wasi.dx")
		text := `import "js"

extern "js" fn echo(s: string) -> string
extern "js" fn units(s: string) -> u32
extern "js" fn sum(b: []u8) -> u32
extern "js" fn fill(b: mut []u8)
extern "js" fn raised(b: bool, u: u32, w: u64) -> string
extern "js" fn parse(s: string) -> Result[f64, js.Error]
extern "js" fn named(ok: bool) -> Result[string, js.Error]
extern "js" fn check(ok: bool) -> Result[(), js.Error]
extern "js" fn top() -> Result[u64, js.Error]
extern "js" fn wrong() -> Result[i64, js.Error]
extern "js" fn boom()

fn num(r: Result[f64, js.Error]) -> string {
    return match r { Ok(v) => f"ok {v}", Err(e) => f"err {e.message()}" }
}

fn text(r: Result[string, js.Error]) -> string {
    return match r { Ok(v) => f"ok {v}", Err(e) => f"err {e.message()}" }
}

fn big(r: Result[u64, js.Error]) -> string {
    return match r { Ok(v) => f"ok {v}", Err(e) => f"err {e.message()}" }
}

fn int64(r: Result[i64, js.Error]) -> string {
    return match r { Ok(v) => f"ok {v}", Err(e) => f"err {e.message()}" }
}

fn main() {
    unsafe {
        // Every length of a UTF-8 sequence, and nothing at all: each
        // comes back as it went, and JS sees characters, not bytes.
        for s in ["", "a", "é", "€", "😀", "a€😀é"] {
            let back = echo(s)
            println(f"{back == s} {back.len()} {units(s)}")
        }
        let mut buf = [u8][]
        for i in 0..32 {
            buf.push(i as u8)
        }
        println(f"{sum(buf[..])}")
        fill(&buf[..])
        let mut zeros = 0
        for b in buf {
            if b == 0 {
                zeros += 1
            }
        }
        println(f"filled {zeros < 8}")
        println(raised(true, 4294967295, 18446744073709551615))
        println(num(parse("1.5")))
        println(num(parse("{")))
        println(text(named(true)))
        println(text(named(false)))
        match check(true) {
            Ok(_)  => println("checked")
            Err(e) => println(e.message())
        }
        match check(false) {
            Ok(_)  => println("checked")
            Err(e) => println(e.message())
        }
        println(big(top()))
        println(int64(wrong()))
        boom()
    }
    println("not reached")
}
`
		js := `export function echo(s) { return s; }
export function units(s) { return s.length; }
export function sum(b) { return b.reduce((a, x) => a + x, 0); }
export function fill(b) { crypto.getRandomValues(b); }
export function raised(b, u, w) { return typeof b + " " + b + " " + u + " " + w; }
export function parse(s) { return JSON.parse(s); }
export function named(ok) { if (!ok) throw new RangeError("no name"); return "ada"; }
export function check(ok) { if (!ok) throw "a string"; }
export function top() { return 2n ** 64n - 1n; }
export function wrong() { return 1; }
export function boom() { throw new Error("kaboom"); }
`
		for name, content := range map[string]string{src: text, filepath.Join(pkg, "app_wasi.js"): js} {
			if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s := site(t, src, "jsstrings")
		got, err := node(s)
		want := `true 0 0
true 1 1
true 2 1
true 3 1
true 4 2
true 10 5
496
filled true
boolean true 4294967295 18446744073709551615
ok 1.5
err SyntaxError: `
		if err == nil || !strings.HasPrefix(got, want) {
			t.Fatalf("under node: %v\n%s\nwant a failure, beginning:\n%s", err, got, want)
		}
		for _, line := range []string{
			"\nok ada\nerr RangeError: no name\nchecked\na string\nok 18446744073709551615\nerr TypeError: wrong returned number, and the program declares i64, a bigint\n",
			"panic: boom threw Error: kaboom",
		} {
			if !strings.Contains(got, line) {
				t.Errorf("under node, want %q in:\n%s", line, got)
			}
		}
		if strings.Contains(got, "not reached") {
			t.Errorf("the program went on after a throw it does not catch:\n%s", got)
		}
	})
	// js.Value and std/js (docs/js.md, step 3): values across both ways,
	// the dynamic API, a throw of a call as its error, and a million
	// values made, copied and dropped, which leave the host's table as
	// it was.
	t.Run("js values", func(t *testing.T) {
		pkg := filepath.Join(dir, "jsvalues")
		if err := os.MkdirAll(pkg, 0o755); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(pkg, "app_wasi.dx")
		text := `import "js"

extern "js" fn make(n: f64) -> js.Value
extern "js" fn total(v: js.Value) -> f64
extern "js" fn maybe(ok: bool) -> Result[js.Value, js.Error]

fn num(v: js.Value) -> f64 {
    return v.as_f64() or -1.0
}

fn show(r: Result[js.Value, js.Error]) -> string {
    return match r { Ok(v) => f"ok {v.kind()} {num(v)}", Err(e) => f"err {e.message()}" }
}

fn main() {
    let none = [js.Value][]
    let mut o = js.null()
    unsafe {
        o = make(3.0)
        println(f"{total(o)} {o.kind()}")
        println(show(maybe(true)))
        println(show(maybe(false)))
    }
    let m = js.global().get("Math")
    println(show(m.call("max", [js.Value.from_f64(2.0), js.Value.from_f64(7.0)])))
    println(show(m.call("nope", none[..])))
    match js.global().get("Date").new([js.Value.from_f64(5.0)]) {
        Ok(d) => println(show(d.call("getTime", none[..])))
        Err(e) => println(e.message())
    }
    let s = js.Value.from_string("héllo")
    let text = s.as_string() or ""
    println(f"{text} {s.as_f64() == None} {s.as_bool() == None} {js.Value.from_bool(true).as_bool() or false}")
    let back = js.Value.from_bytes([1 as u8, 2, 3]).bytes() or [u8][]
    println(f"{back.len()} {back[2]} {s.bytes() == None}")
    let a = js.array()
    a.push(o.copy())
    a.push(js.Value.from_f64(4.0))
    o.set("n", js.Value.from_f64(5.0))
    println(f"{num(a.index(0).get("n"))} {num(a.index(1))} {num(a.get("length"))}")
    println(f"{js.null().kind()} {js.undefined().kind()} {a.kind()} {m.get("max").kind()} {js.global().kind()}")
    let before = js.live_values()
    for i in 0..1000000 {
        let v = js.Value.from_f64(i as f64)
        let w = v.copy()
        a.push(w)
        let _ = a.call("pop", none[..])
    }
    println(f"live {js.live_values() - before} of {before}")
}
`
		js := `export function make(n) { return { n, items: [1, 2, 3] }; }
export function total(v) { return v.items.reduce((a, x) => a + x, 0) * v.n; }
export function maybe(ok) { if (!ok) throw new RangeError("not ok"); return 1; }
`
		for name, content := range map[string]string{src: text, filepath.Join(pkg, "app_wasi.js"): js} {
			if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s := site(t, src, "jsvalues")
		if _, err := os.Stat(filepath.Join(s, "js", "js", "js_wasi.js")); err != nil {
			t.Fatalf("deox web did not copy std/js's JavaScript: %v", err)
		}
		got, err := node(s)
		want := `18 object
ok number 1
err RangeError: not ok
ok number 7
err TypeError: nope is not a function
ok number 5
héllo true true true
3 3 true
5 4 2
null undefined array function object
live 0 of 4
`
		if err != nil || got != want {
			t.Fatalf("under node: %v\n%s\nwant:\n%s", err, got, want)
		}
	})
	// js.Promise (docs/js.md, step 4): a wait parks its task alone, so
	// the other task runs and opens the gate the first waits on; a
	// rejection, and a value of another type than the one declared, are
	// errors; a promise that settled before its wait, one of (), one of
	// a js.Value and one dropped unwaited leave nothing held.
	t.Run("js promises", func(t *testing.T) {
		pkg := filepath.Join(dir, "jspromises")
		if err := os.MkdirAll(pkg, 0o755); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(pkg, "app_wasi.dx")
		text := `import "js"
import "task"
import "time"

extern "js" fn gate() -> js.Promise[string]
extern "js" fn open(s: string)
extern "js" fn refuse(ms: f64) -> js.Promise[f64]
extern "js" fn resolved() -> js.Promise[f64]
extern "js" fn wrong() -> js.Promise[i64]
extern "js" fn nothing(ms: f64) -> js.Promise[()]
extern "js" fn object() -> js.Promise[js.Value]

fn text(r: Result[string, js.Error]) -> string {
    return match r { Ok(v) => f"ok {v}", Err(e) => f"err {e.message()}" }
}

fn num(r: Result[f64, js.Error]) -> string {
    return match r { Ok(v) => f"ok {v}", Err(e) => f"err {e.message()}" }
}

fn main() {
    let done = chan int()
    let tx = done
    let tasks = task.group()
    unsafe {
        let g = gate()
        tasks.start(fn() {
            println("the other task runs")
            unsafe { open("opened by the other task") }
            tx <- 1
        })
        println(text(g.wait()))
        let _ = <-done
        println(num(refuse(5.0).wait()))
        let early = resolved()
        time.sleep(time.milliseconds(5))
        println(num(early.wait()))
        match wrong().wait() {
            Ok(v) => println(f"ok {v}")
            Err(e) => println(f"err {e.message()}")
        }
        match nothing(1.0).wait() {
            Ok(_) => println("ok ()")
            Err(e) => println(f"err {e.message()}")
        }
        let _ = refuse(1.0)
        match object().wait() {
            Ok(v) => println(f"ok {v.get("a").as_f64() or 0.0}")
            Err(e) => println(f"err {e.message()}")
        }
    }
    println(f"live {js.live_values()}")
}
`
		js := `let opened;
const gated = new Promise((r) => { opened = r; });
export function gate() { return gated; }
export function open(s) { opened(s); }
export function refuse(ms) { return new Promise((_, no) => setTimeout(() => no(new RangeError("refused")), ms)); }
export function resolved() { return Promise.resolve(2.5); }
export function wrong() { return 7; }
export function nothing(ms) { return new Promise((r) => setTimeout(r, ms)); }
export function object() { return Promise.resolve({ a: 3 }); }
`
		for name, content := range map[string]string{src: text, filepath.Join(pkg, "app_wasi.js"): js} {
			if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		got, err := node(site(t, src, "jspromises"))
		want := `the other task runs
ok opened by the other task
err RangeError: refused
ok 2.5
err TypeError: the promise returned number, and the program declares i64, a bigint
ok ()
ok 3
live 0
`
		if err != nil || got != want {
			t.Fatalf("under node: %v\n%s\nwant:\n%s", err, got, want)
		}
	})
	// Exports (docs/js.md, step 5): JavaScript calls the program's
	// functions while its main task waits on events, with strings,
	// numbers, values and bytes across; awaits an async export and sees
	// another reject; calls a js.Func; dispatches events faster than
	// they are read, the oldest dropped; and calls an export once the
	// program has ended.
	t.Run("js exports", func(t *testing.T) {
		pkg := filepath.Join(dir, "jsexports")
		if err := os.MkdirAll(pkg, 0o755); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(pkg, "app_wasi.dx")
		text := `import "js"
import "io"
import "time"

extern "js" fn gate() -> js.Promise[string]
@noblock extern "js" fn note(s: string)

@export("greet") fn greet(name: string) -> string {
    return f"hello, {name}"
}

@export("add") fn add(a: i32, b: i32) -> i32 {
    return a + b
}

@export("pick") fn pick(v: js.Value, key: string) -> js.Value {
    return v.get(key)
}

@export("size") fn size(b: []u8) -> int {
    return b.len() as int
}

@export("later") fn later(s: string) -> js.Promise[string] {
    let t = s
    return js.promise(fn() -> Result[string, Error] {
        time.sleep(time.milliseconds(5))
        return Ok(f"later {t}")
    })
}

@export("fails") fn fails() -> js.Promise[()] {
    return js.promise(fn() -> Result[(), Error] {
        return Err(io.Error.data("it failed"))
    })
}

fn main() {
    let f = js.func(fn(args: js.Value) -> js.Value {
        let n = args.index(0).as_f64() or 0.0
        return js.Value.from_f64(n * 2.0)
    })
    js.global().set("twice", f.value())
    let bus = js.global().get("bus")
    let mut seen = 0
    for ev in js.events(bus, "ping", 2) {
        let d = ev.get("detail").as_f64() or -1.0
        println(f"event {d}")
        seen += 1
        if seen == 3 { break }
    }
    unsafe {
        match gate().wait() {
            Ok(s) => println(s)
            Err(e) => println(e.message())
        }
    }
    println(f"live {js.live_values()}")
}
`
		js := `let open;
const g = new Promise((r) => { open = r; });
export function gate() { return g; }
export function note(s) { globalThis.notes = (globalThis.notes ?? []).concat(s); }
globalThis.openGate = (s) => open(s);
`
		for name, content := range map[string]string{src: text, filepath.Join(pkg, "app_wasi.js"): js} {
			if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s := site(t, src, "jsexports")
		if err := os.WriteFile(filepath.Join(s, "exports.mjs"), []byte(jsExportsRunner), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := nodeWith("exports.mjs", s)
		want := `hello, ada 5 b 7n
later x
rejected it failed
twice 42
event 1
event 4
event 5
gate open
live 2
greet: the program has ended
`
		if err != nil || got != want {
			t.Fatalf("under node: %v\n%s\nwant:\n%s", err, got, want)
		}
	})
	// A program with no tasks that sleeps and fetches (step 3): deox web
	// links it with the scheduler, whose waits are the page's, so it
	// runs without JSPI and the page's timer ticks meanwhile. Built for
	// wasi/wasm32 without a page, the same program has no scheduler, and
	// the host refuses its sleep with an error that says what to do.
	t.Run("plain", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "%s", r.URL.Path)
		}))
		defer srv.Close()
		src := filepath.Join(dir, "plain.dx")
		text := `import "os"
import "time"
import "web"

fn main() {
    time.sleep(time.milliseconds(30))
    let args = os.args()
    let base = args.get(1) or ""
    match web.get(base + "/hi") {
        Ok(r)  => println(f"{r.status} {r.body}")
        Err(e) => println(f"{e}")
    }
}
`
		if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		s := site(t, src, "plain")
		for _, runner := range []string{"run.mjs", "nojspi.mjs"} {
			got, err := nodeWith(runner, s, srv.URL)
			if err != nil || got != "200 /hi\n" {
				t.Errorf("under node, %s: %v\n%s\nwant: 200 /hi", runner, err, got)
			}
		}
		sleeps := filepath.Join(dir, "sleeps_only.dx")
		if err := os.WriteFile(sleeps, []byte("import \"time\"\n\nfn main() {\n    time.sleep(time.milliseconds(30))\n    println(\"slept\")\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		page := site(t, sleeps, "sleeps_only")
		bare := filepath.Join(page, "bare.wasm")
		if o, errs, code := cli(t, cache, dir, "", "build", "-target", "wasi/wasm32", "-o", bare, sleeps); code != 0 {
			t.Fatalf("deox build: exit %d\n%s%s", code, o, errs)
		}
		got, err := nodeWith("nojspi.mjs", page)
		if err != nil || got != "slept\n" {
			t.Errorf("deox web, under node: %v\n%s", err, got)
		}
		cmd := exec.Command("node", "run.mjs", "bare.wasm")
		cmd.Dir = page
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "build it with deox web") {
			t.Errorf("deox build's module under node: %v\n%s\nwant the host's refusal to sleep", err, out)
		}
		a, _ := os.Stat(filepath.Join(page, "app.wasm"))
		b, _ := os.Stat(bare)
		t.Logf("a program that sleeps: %d bytes with the scheduler (deox web), %d without (deox build)", a.Size(), b.Size())
	})
}
