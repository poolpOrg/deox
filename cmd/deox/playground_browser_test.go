package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestPlaygroundPage runs a page program in the playground as deox.cc
// serves it (docs/playground-pages.md, steps 3 and 4): deox-play with
// -htdocs, the htdocs of this tree and this deox, and examples/web
// given as a shared address, its two files in tabs as the menu opens
// it, with its greeting as a file and the selftest argument, so that it clicks its own button three times and
// ends. Run is clicked in a headless Chromium, over DevTools as
// TestWebBrowser drives it, and the test reads the page the program
// drew inside the frame, the playground's status and text pane, and,
// from the program's own world, that the frame cannot read the
// playground's document, has an origin of its own and a store in
// memory for localStorage.
func TestPlaygroundPage(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	chrome := browser(t)
	deox := driver(t)
	dir := t.TempDir()

	play := filepath.Join(dir, "deox-play")
	if out, err := exec.Command("go", "build", "-o", play, "../deox-play").CombinedOutput(); err != nil {
		t.Fatalf("go build deox-play: %v\n%s", err, out)
	}
	htdocs, err := filepath.Abs("../../htdocs")
	if err != nil {
		t.Fatal(err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	srv := exec.Command(play, "-addr", addr, "-htdocs", htdocs, "-deox", deox, "-timeout", "2m")
	srv.Env = append(os.Environ(), "DEOX_CACHE="+t.TempDir())
	srvLog := &lockedBuffer{}
	srv.Stdout, srv.Stderr = srvLog, srvLog
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		srv.Process.Kill()
		srv.Wait()
		if t.Failed() {
			t.Logf("deox-play logged:\n%s", srvLog.String())
		}
	}()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		r, err := http.Get("http://" + addr + "/api/health")
		if err == nil {
			r.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("deox-play did not answer: %v", err)
		}
	}

	// examples/web as the menu opens it: a program of its two files,
	// a tab each, sent to the service as one package.
	var sources []map[string]string
	for _, name := range []string{"page_wasi.dx", "page.dx"} {
		src, err := os.ReadFile(filepath.Join("../../examples/web", name))
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, map[string]string{"name": name, "text": string(src)})
	}
	state, _ := json.Marshal(map[string]any{
		"pkg": map[string]any{"name": "web", "files": sources}, "args": "selftest", "stdin": "",
		"files": map[string]string{"greeting.txt": "hello from the server\n"},
	})
	url := "http://" + addr + "/playground.html#state=" + base64.RawURLEncoding.EncodeToString(state)

	got, logged := drivePlayground(t, chrome, filepath.Join(dir, "profile"), url, "http://"+addr)
	defer func() {
		if t.Failed() {
			t.Logf("the page logged:\n%s", logged)
		}
	}()
	if !strings.HasPrefix(got.Status, "compiled in ") || !strings.Contains(got.Status, "exited with status 0") {
		t.Errorf("the playground's status: %q, the text pane: %q", got.Status, got.Out)
	}
	if got.Tabs != "page_wasi.dx,page.dx" {
		t.Errorf("the editor's tabs: %q, want page_wasi.dx,page.dx", got.Tabs)
	}
	if got.Out != "" {
		t.Errorf("the text pane holds %q; examples/web prints nothing", got.Out)
	}
	if got.Sandbox != "allow-scripts" || got.Hidden {
		t.Errorf("the frame: sandbox=%q, hidden %v; want allow-scripts, shown", got.Sandbox, got.Hidden)
	}
	want := `<div id="app"><h1>A counter</h1><p id="greeting">hello from the server</p><p id="kind">text/plain; charset=utf-8</p><p id="count">3</p><button id="more">more</button></div>`
	if got.App != want {
		t.Errorf("the page in the frame:\n%s\nwant:\n%s", got.App, want)
	}
	if got.Parent != "SecurityError" {
		t.Errorf("the frame read parent.document: %q", got.Parent)
	}
	if got.Origin != "null" {
		t.Errorf("the frame's origin is %q, not an opaque one", got.Origin)
	}
	if got.Storage != "kept in memory" {
		t.Errorf("the frame's localStorage: %q", got.Storage)
	}

	// What the policy and the sandbox keep the frame from, each tried
	// from the program's own world at an address of the service that
	// deox-play logs: none of those requests may reach it.
	for probe, answer := range got.Probes {
		t.Logf("%s: %s", probe, answer)
	}
	// The frame's fetch answers from the program's files and refuses
	// the rest; no request leaves it either way (the log below).
	for probe, want := range map[string]string{
		"fetch": "answered 404",
		"fetch, the program's file by its absolute address": "answered 200 hello from the server",
		"fetch, dot segments":                               "answered 404",
		"fetch, encoded dot segments":                       "answered 404",
		"fetch, userinfo":                                   "failed",
		"fetch, another host":                               "failed",
	} {
		if got.Probes[probe] != want {
			t.Errorf("%s: %q, want %q", probe, got.Probes[probe], want)
		}
	}
	if got.Probes["inline script"] != "did not run" {
		t.Errorf("an inline script without the nonce: %q", got.Probes["inline script"])
	}
	if got.Probes["page after"] != "the playground" {
		t.Errorf("after the form and the top navigations the window shows %q", got.Probes["page after"])
	}
	if got.Probes["frame after"] != "the program's page" {
		t.Errorf("after the form post the frame shows %q", got.Probes["frame after"])
	}
	log := srvLog.String()
	for _, path := range []string{"probe-xhr", "probe-fetch", "probe-dots", "probe-encdots", "probe-userinfo", "probe-img", "probe-form", "probe-top", "probe-link"} {
		if strings.Contains(log, "/api/"+path) {
			t.Errorf("the frame reached the service at /api/%s", path)
		}
	}
	if got.Forged != "" {
		t.Errorf("the playground took a message from a previous Run's frame: %s", got.Forged)
	}
	if got.SelfNav != "no frame, stopped: the program's page navigated away" {
		t.Errorf("after the program's page navigated its frame: %q", got.SelfNav)
	}
	// What no browser stops: that one request leaves. Said, not held.
	if strings.Contains(srvLog.String(), "/api/probe-self") {
		t.Logf("the frame's navigation reached the service before the frame was dropped, as docs/playground-pages.md says")
	} else {
		t.Logf("the frame's navigation did not reach the service")
	}
}

// lockedBuffer is a buffer a process writes while the test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// playgroundSeen is what drivePlayground reads: from the playground,
// its status, its text pane and its frame's attributes; from inside
// the frame, the program's page and what its own world may reach.
type playgroundSeen struct {
	Status, Out, Sandbox string
	// Tabs is the editor's tabs, by name.
	Tabs                string
	Hidden              bool
	App, Parent, Origin string
	Storage             string
	// Probes is what each attempt the policy forbids came to.
	Probes map[string]string
	// Forged is what the playground took from a previous Run's frame,
	// or "" when it took nothing.
	Forged string
	// SelfNav is the playground after the program's page navigated its
	// own frame: whether the frame is still there, and the status.
	SelfNav string
}

// drivePlayground opens url in a headless Chromium over DevTools,
// clicks Run, waits up to two minutes for the status to say how the
// program ended, and reads the playground and the frame. The frame is
// kept in the page's process (no site isolation for the test) so that
// its contexts are the page session's; the program's own world is the
// frame's default context.
func drivePlayground(t *testing.T, chrome, profile, url, service string) (playgroundSeen, string) {
	toChrome, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, fromChrome, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(chrome, "--headless", "--disable-gpu", "--no-sandbox", "--no-first-run",
		"--disable-features=IsolateOrigins,site-per-process,IsolateSandboxedIframes",
		"--user-data-dir="+profile, "--remote-debugging-pipe", "about:blank")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	toChrome.Close()
	fromChrome.Close()
	defer func() {
		in.Close()
		cmd.Process.Kill()
		cmd.Wait()
		out.Close()
	}()

	var logged strings.Builder
	// The frame's default context, from Runtime.executionContextCreated.
	frameContexts := map[string]int{}
	r := bufio.NewReader(out)
	id := 0
	call := func(session, method string, params any) (json.RawMessage, error) {
		id++
		msg := map[string]any{"id": id, "method": method, "params": params}
		if session != "" {
			msg["sessionId"] = session
		}
		b, _ := json.Marshal(msg)
		if _, err := in.Write(append(b, 0)); err != nil {
			return nil, err
		}
		for {
			line, err := r.ReadBytes(0)
			if err != nil {
				return nil, fmt.Errorf("%s: %v", method, err)
			}
			var m struct {
				ID     int
				Method string
				Params struct {
					Type             string
					Args             []struct{ Value any }
					ExceptionDetails struct {
						Text      string
						Exception struct{ Description string }
					}
					Context struct {
						ID      int
						AuxData struct {
							FrameID   string
							IsDefault bool
						}
					}
					Entry struct{ Text, URL string }
				}
				Result json.RawMessage
				Error  *struct{ Message string }
			}
			if err := json.Unmarshal(line[:len(line)-1], &m); err != nil {
				return nil, err
			}
			switch m.Method {
			case "Runtime.consoleAPICalled":
				fmt.Fprintf(&logged, "console.%s:", m.Params.Type)
				for _, a := range m.Params.Args {
					fmt.Fprintf(&logged, " %v", a.Value)
				}
				logged.WriteString("\n")
			case "Runtime.exceptionThrown":
				e := m.Params.ExceptionDetails
				fmt.Fprintf(&logged, "thrown: %s %s\n", e.Text, e.Exception.Description)
			case "Log.entryAdded":
				fmt.Fprintf(&logged, "log: %s %s\n", m.Params.Entry.Text, m.Params.Entry.URL)
			case "Runtime.executionContextCreated":
				if c := m.Params.Context; c.AuxData.IsDefault {
					frameContexts[c.AuxData.FrameID] = c.ID
				}
			}
			if m.ID != id {
				continue
			}
			if m.Error != nil {
				return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
			}
			return m.Result, nil
		}
	}
	must := func(res json.RawMessage, err error) json.RawMessage {
		if err != nil {
			t.Fatalf("%s: %v\n%s", chrome, err, stderr.String())
		}
		return res
	}
	var target struct{ TargetID string }
	json.Unmarshal(must(call("", "Target.createTarget", map[string]any{"url": "about:blank"})), &target)
	var attached struct{ SessionID string }
	json.Unmarshal(must(call("", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true})), &attached)
	s := attached.SessionID
	must(call(s, "Runtime.enable", map[string]any{}))
	must(call(s, "Log.enable", map[string]any{}))
	must(call(s, "Page.enable", map[string]any{}))
	must(call(s, "Page.navigate", map[string]any{"url": url}))

	// eval runs expr in a context (0: the page's) and returns its value
	// as a string; promises are awaited.
	eval := func(context int, expr string) string {
		params := map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true}
		if context != 0 {
			params["contextId"] = context
		}
		res, err := call(s, "Runtime.evaluate", params)
		var v struct{ Result struct{ Value any } }
		if err == nil {
			json.Unmarshal(res, &v)
		}
		switch x := v.Result.Value.(type) {
		case string:
			return x
		case bool:
			return fmt.Sprint(x)
		}
		return ""
	}
	// The playground is ready once its source is in the editor.
	for deadline := time.Now().Add(30 * time.Second); eval(0, `location.href !== "about:blank" && document.getElementById("src")?.value.includes("A counter")`) != "true"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the playground did not load the program\n%s", logged.String())
		}
	}
	eval(0, `document.getElementById("run").click(), ""`)
	var seen playgroundSeen
	ended := regexp.MustCompile(`exited with status|could not|refused|did not start|failed|not reachable`)
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		seen.Status = eval(0, `document.getElementById("status").textContent`)
		if ended.MatchString(seen.Status) {
			break
		}
	}
	seen.Out = eval(0, `document.getElementById("out").textContent`)
	seen.Tabs = eval(0, `[...document.querySelectorAll(".play-editor .tab")].map((b) => b.textContent).join(",")`)
	seen.Sandbox = eval(0, `document.querySelector("#page iframe")?.getAttribute("sandbox") ?? ""`)
	seen.Hidden = eval(0, `document.getElementById("page").hidden`) == "true"

	var tree struct {
		FrameTree struct {
			ChildFrames []struct{ Frame struct{ ID string } }
		}
	}
	json.Unmarshal(must(call(s, "Page.getFrameTree", map[string]any{})), &tree)
	if len(tree.FrameTree.ChildFrames) != 1 {
		t.Fatalf("the playground has %d frames, not one; status %q\n%s", len(tree.FrameTree.ChildFrames), seen.Status, logged.String())
	}
	ctx, ok := frameContexts[tree.FrameTree.ChildFrames[0].Frame.ID]
	if !ok {
		t.Fatalf("no context for the frame\n%s", logged.String())
	}
	seen.App = eval(ctx, `document.getElementById("app")?.outerHTML ?? document.body.outerHTML`)
	seen.Parent = eval(ctx, `(() => { try { return "read: " + parent.document.title } catch (e) { return e.name } })()`)
	seen.Origin = eval(ctx, `self.origin`)
	seen.Storage = eval(ctx, `(() => { try { localStorage.setItem("k", "v"); return localStorage.getItem("k") === "v" && !(localStorage instanceof Storage) ? "kept in memory" : "a real Storage" } catch (e) { return "threw " + e.name } })()`)

	// The probes, from the program's world, at the service's address.
	at := func(path string) string { return fmt.Sprintf("%q", service+"/api/"+path) }
	// What a fetch from the program's world came to: "failed", or
	// "answered" with the status, and the text of a 200.
	const fetchProbe = `((u) => fetch(u).then(async (r) => "answered " + r.status + (r.status === 200 ? " " + (await r.text()).trim() : ""), () => "failed"))`
	seen.Probes = map[string]string{
		"xhr":   eval(ctx, `new Promise((r) => { const x = new XMLHttpRequest(); x.open("GET", `+at("probe-xhr")+`); x.onload = () => r("loaded " + x.status); x.onerror = () => r("failed"); try { x.send() } catch (e) { r("threw " + e.name) } })`),
		"fetch": eval(ctx, fetchProbe+`(`+at("probe-fetch")+`)`),
		// std/web makes a relative path absolute against the page's
		// address, the playground's: under its directory, at its origin,
		// with no userinfo, it is the program's file again; any other
		// address is refused.
		"fetch, the program's file by its absolute address": eval(ctx, fetchProbe+`(`+fmt.Sprintf("%q", service+"/greeting.txt")+`)`),
		"fetch, dot segments":                               eval(ctx, fetchProbe+`(`+fmt.Sprintf("%q", service+"/x/../api/probe-dots")+`)`),
		"fetch, encoded dot segments":                       eval(ctx, fetchProbe+`(`+fmt.Sprintf("%q", service+"/x/%2e%2e/api/probe-encdots")+`)`),
		"fetch, userinfo":                                   eval(ctx, fetchProbe+`(`+fmt.Sprintf("%q", strings.Replace(service, "://", "://user:pw@", 1)+"/api/probe-userinfo")+`)`),
		"fetch, another host":                               eval(ctx, fetchProbe+`("http://example.invalid/api/probe-other")`),
		"inline script":                                     eval(ctx, `(() => { const s = document.createElement("script"); s.textContent = "window.ranInline = true"; document.body.append(s); return window.ranInline === true ? "ran" : "did not run" })()`),
		"img":                                               eval(ctx, `new Promise((r) => { const i = new Image(); i.onload = () => r("loaded"); i.onerror = () => r("failed"); i.src = `+at("probe-img")+`; setTimeout(() => r("neither"), 5000) })`),
		"form":                                              eval(ctx, `(() => { const f = document.createElement("form"); f.method = "post"; f.action = `+at("probe-form")+`; document.body.append(f); try { f.submit(); return "submitted" } catch (e) { return e.name } })()`),
		"top":                                               eval(ctx, `(() => { try { window.top.location = `+at("probe-top")+`; return "assigned" } catch (e) { return e.name } })()`),
		"link":                                              eval(ctx, `(() => { const a = document.createElement("a"); a.href = `+at("probe-link")+`; a.target = "_top"; document.body.append(a); a.click(); return "clicked" })()`),
	}
	time.Sleep(time.Second)
	seen.Probes["page after"] = eval(0, `location.pathname === "/playground.html" ? "the playground" : location.href`)
	seen.Probes["frame after"] = eval(ctx, `document.getElementById("app") ? "the program's page" : document.body.outerHTML`)

	// A previous Run's frame: kept aside, Run again, then put back, it
	// loads its bootstrap again and says it is ready; and from its own
	// world it sends what a program prints and how it ended. The
	// playground must take none of it.
	eval(0, `window.oldFrame = document.querySelector("#page iframe"), ""`)
	eval(0, `document.getElementById("run").click(), ""`)
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if eval(0, `document.querySelector("#page iframe") !== window.oldFrame && /exited with status/.test(document.getElementById("status").textContent)`) == "true" {
			break
		}
	}
	before := eval(0, `document.getElementById("status").textContent + "|" + document.getElementById("out").textContent`)
	eval(0, `window.oldFrame.style.display = "none", document.body.append(window.oldFrame), ""`)
	var old int
	for deadline := time.Now().Add(10 * time.Second); old == 0 && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		json.Unmarshal(must(call(s, "Page.getFrameTree", map[string]any{})), &tree)
		for _, f := range tree.FrameTree.ChildFrames {
			if c, ok := frameContexts[f.Frame.ID]; ok && eval(c, `document.getElementById("app") ? "app" : "none"`) == "none" {
				old = c
			}
		}
	}
	if old == 0 {
		t.Fatalf("the previous Run's frame did not load again\n%s", logged.String())
	}
	eval(old, `parent.postMessage({ kind: "stdout", text: "forged\n" }, "*"), parent.postMessage({ kind: "done", code: 7, files: {} }, "*"), ""`)
	time.Sleep(time.Second)
	if after := eval(0, `document.getElementById("status").textContent + "|" + document.getElementById("out").textContent`); after != before {
		seen.Forged = fmt.Sprintf("before %q, after %q", before, after)
	}

	// The program's page navigates its own frame, which no policy and
	// no sandbox token stops: the playground must drop the frame and
	// say so. Last, since it ends the frame.
	var current int
	json.Unmarshal(must(call(s, "Page.getFrameTree", map[string]any{})), &tree)
	for _, f := range tree.FrameTree.ChildFrames {
		if c, ok := frameContexts[f.Frame.ID]; ok && eval(c, `document.getElementById("app") ? "app" : "none"`) == "app" {
			current = c
		}
	}
	if current == 0 {
		t.Fatalf("no frame of the second Run\n%s", logged.String())
	}
	eval(current, `location.href = `+at("probe-self")+`, ""`)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		seen.SelfNav = eval(0, `(document.querySelector("#page iframe") ? "a frame, " : "no frame, ") + document.getElementById("status").textContent`)
		if strings.HasPrefix(seen.SelfNav, "no frame") {
			break
		}
	}
	return seen, logged.String() + "Chromium logged:\n" + stderr.String()
}
