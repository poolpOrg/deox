package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// browser is a Chromium for TestWebBrowser: DEOX_BROWSER, which a CI
// job sets and the test then requires, or one found by its usual name.
func browser(t *testing.T) string {
	if b := os.Getenv("DEOX_BROWSER"); b != "" {
		if _, err := os.Stat(b); err != nil {
			t.Fatalf("DEOX_BROWSER is %s: %v", b, err)
		}
		return b
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	if p := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"; fileExists(p) {
		return p
	}
	t.Skip("no Chromium: set DEOX_BROWSER")
	return ""
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// webkitDriver is WebKitGTK's WebDriver for TestWebBrowser:
// DEOX_WEBKIT_DRIVER, which the CI job sets and the test then
// requires, or WebKitWebDriver on the PATH.
func webkitDriver(t *testing.T) string {
	if d := os.Getenv("DEOX_WEBKIT_DRIVER"); d != "" {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("DEOX_WEBKIT_DRIVER is %s: %v", d, err)
		}
		return d
	}
	if p, err := exec.LookPath("WebKitWebDriver"); err == nil {
		return p
	}
	t.Skip("no WebKitWebDriver: set DEOX_WEBKIT_DRIVER")
	return ""
}

// firefoxDriver is Firefox's WebDriver, geckodriver, for
// TestWebBrowser: DEOX_FIREFOX_DRIVER, which the test then requires, or
// geckodriver on the PATH, as GitHub's Ubuntu image has it beside
// Firefox. The driver job allows no skip of it, so that a runner without
// it fails rather than tests one browser fewer.
func firefoxDriver(t *testing.T) string {
	if d := os.Getenv("DEOX_FIREFOX_DRIVER"); d != "" {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("DEOX_FIREFOX_DRIVER is %s: %v", d, err)
		}
		return d
	}
	if p, err := exec.LookPath("geckodriver"); err == nil {
		return p
	}
	t.Skip("no geckodriver: set DEOX_FIREFOX_DRIVER")
	return ""
}

// safariDriver is Safari's WebDriver for TestWebBrowser, only where
// DEOX_SAFARI_DRIVER names it: safaridriver answers only once
// `safaridriver --enable` has allowed remote automation, which the
// macOS CI job does and a developer's Mac usually has not.
func safariDriver(t *testing.T) string {
	d := os.Getenv("DEOX_SAFARI_DRIVER")
	if d == "" {
		t.Skip("Safari runs where DEOX_SAFARI_DRIVER names safaridriver, after safaridriver --enable")
	}
	if _, err := os.Stat(d); err != nil {
		t.Fatalf("DEOX_SAFARI_DRIVER is %s: %v", d, err)
	}
	return d
}

// copyTree copies the files of a directory into another, made.
func copyTree(t *testing.T, from, to string) {
	err := filepath.WalkDir(from, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if e.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestWebBrowser builds examples/web with deox web, serves it with a
// greeting beside it, and loads it in a headless Chromium, in WebKitGTK,
// in a headless Firefox and in Safari, which run it to its end with ?arg=selftest: it fetches
// the greeting and counts three clicks on its button, and the page's
// final DOM is what that leaves (docs/js.md, step 6; #467).
//
// DEOX_WEB_SITE names a site already built, with its greeting, which is
// served instead: the macOS job has no WebAssembly toolchain, and runs
// Safari against the page the driver job built, which
// DEOX_WEB_SITE_OUT asks the test to copy out.
func TestWebBrowser(t *testing.T) {
	dir := t.TempDir()
	site := os.Getenv("DEOX_WEB_SITE")
	if site == "" {
		wasmReady(t)
		if _, err := exec.LookPath("wasm-opt"); err != nil {
			t.Skip("no binaryen, for Asyncify")
		}
		src, err := filepath.Abs("../../examples/web")
		if err != nil {
			t.Fatal(err)
		}
		cache := t.TempDir()
		site = filepath.Join(dir, "site")
		if o, errs, code := cli(t, cache, dir, "", "web", "-o", site, src); code != 0 {
			t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
		}
		if err := os.WriteFile(filepath.Join(site, "greeting.txt"), []byte("hello from the server\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if out := os.Getenv("DEOX_WEB_SITE_OUT"); out != "" {
			copyTree(t, site, out)
		}
	} else if _, err := os.Stat(filepath.Join(site, "greeting.txt")); err != nil {
		t.Fatalf("DEOX_WEB_SITE is %s, with no greeting.txt: %v", site, err)
	}
	// What the page asked for, and what it logged: all a page that
	// never ran leaves to go on.
	var mu sync.Mutex
	var asked []string
	files := http.FileServer(http.Dir(site))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusOf{ResponseWriter: w, code: http.StatusOK}
		files.ServeHTTP(rec, r)
		mu.Lock()
		asked = append(asked, fmt.Sprintf("%s %d %s", r.URL.RequestURI(), rec.code, w.Header().Get("Content-Type")))
		mu.Unlock()
	}))
	defer srv.Close()
	url := srv.URL + "/?arg=selftest"
	report := func(t *testing.T, logged string) {
		if t.Failed() {
			mu.Lock()
			defer mu.Unlock()
			t.Logf("the page asked for:\n%s\nthe page logged:\n%s", strings.Join(asked, "\n"), logged)
		}
	}
	t.Run("chromium", func(t *testing.T) {
		chrome := browser(t)
		// Chromium runs the page under DevTools, and the test waits in
		// real time for its status to say how the program ended: a
		// virtual time budget may run out while the page waits on what
		// it does not count.
		dom, logged := drive(t, chrome, filepath.Join(dir, "profile"), url)
		defer report(t, logged)
		checkPage(t, dom)
	})
	t.Run("safari", func(t *testing.T) {
		wd := startWebDriver(t, safariDriver(t), func(port int) []string { return []string{"--port", fmt.Sprint(port)} }, map[string]any{"browserName": "safari"}, false)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		defer report(t, logged)
		checkPage(t, dom)
	})
	t.Run("webkitgtk", func(t *testing.T) {
		wd := startWebDriver(t, webkitDriver(t), func(port int) []string { return []string{fmt.Sprintf("--port=%d", port)} }, map[string]any{}, true)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		defer report(t, logged)
		checkPage(t, dom)
	})
	t.Run("firefox", func(t *testing.T) {
		// Headless: Firefox needs no display, and the driver job has
		// none of its own.
		caps := map[string]any{"browserName": "firefox", "moz:firefoxOptions": map[string]any{"args": []string{"-headless"}}}
		wd := startWebDriver(t, firefoxDriver(t), func(port int) []string { return []string{"--port", fmt.Sprint(port)} }, caps, false)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		defer report(t, logged)
		checkPage(t, dom)
	})
}

// checkPage holds the page's final DOM to what the selftest leaves: the
// greeting fetched with its Content-Type, a request on a cancelled
// context refused, three clicks counted, and the program's status 0.
func checkPage(t *testing.T, dom string) {
	app := regexp.MustCompile(`<div id="app">.*?</div>`).FindString(dom)
	want := `<div id="app"><h1>A counter</h1><p id="greeting">hello from the server</p><p id="kind">text/plain; charset=utf-8</p><p id="count">3</p><button id="more">more</button></div>`
	if app != want {
		t.Errorf("the page's app:\n%s\nwant:\n%s\nthe whole DOM:\n%s", app, want, dom)
	}
	if status := regexp.MustCompile(`<div id="status">[^<]*</div>`).FindString(dom); status != `<div id="status">exited with status 0</div>` {
		t.Errorf("the page's status: %s\nthe whole DOM:\n%s", status, dom)
	}
}

// drive opens url in a headless chrome over DevTools (a pipe), waits
// up to a minute for the page's status to say how its program ended,
// and returns the page's DOM then and what it logged: its console, its
// exceptions and Chromium's own stderr.
func drive(t *testing.T, chrome, profile, url string) (string, string) {
	toChrome, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, fromChrome, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(chrome, "--headless", "--disable-gpu", "--no-sandbox", "--no-first-run",
		"--user-data-dir="+profile, "--remote-debugging-pipe", "about:blank")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome} // its fds 3 and 4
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
	r := bufio.NewReader(out)
	id := 0
	// call sends a command and reads up to its answer, keeping the
	// console's lines and the exceptions it passes on the way.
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
	must(call(s, "Page.navigate", map[string]any{"url": url}))

	// The DOM once the status no longer says "running…", or as it is
	// when the minute is up. An evaluation in the context the navigation
	// tore down fails, and is tried again.
	eval := func(expr string) string {
		res, err := call(s, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true})
		var v struct{ Result struct{ Value any } }
		if err == nil {
			json.Unmarshal(res, &v)
		}
		dom, _ := v.Result.Value.(string)
		return dom
	}
	const html = "document.documentElement.outerHTML"
	dom := ""
	for deadline := time.Now().Add(time.Minute); dom == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		dom = eval(`location.href !== "about:blank" && document.getElementById("status")?.textContent.startsWith("running") === false ? ` + html + ` : ""`)
	}
	if dom == "" {
		dom = eval(html)
	}
	return dom, logged.String() + "Chromium logged:\n" + stderr.String()
}

// statusOf keeps the status a handler answered with.
type statusOf struct {
	http.ResponseWriter
	code int
}

func (s *statusOf) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}
