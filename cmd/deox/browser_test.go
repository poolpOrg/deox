package main

import (
	"bytes"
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

// TestWebBrowser builds examples/web with deox web, serves it with a
// greeting beside it, and loads it in a headless Chromium, which runs
// it to its end with ?arg=selftest: it fetches the greeting and counts
// three clicks on its button, and the page's final DOM is what that
// leaves (docs/js.md, step 6).
func TestWebBrowser(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	chrome := browser(t)
	src, err := filepath.Abs("../../examples/web")
	if err != nil {
		t.Fatal(err)
	}
	cache, dir := t.TempDir(), t.TempDir()
	site := filepath.Join(dir, "site")
	if o, errs, code := cli(t, cache, dir, "", "web", "-o", site, src); code != 0 {
		t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
	}
	if err := os.WriteFile(filepath.Join(site, "greeting.txt"), []byte("hello from the server\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// What the page asked for, and what Chromium logged, its console
	// included: all a page that never ran leaves to go on.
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
	cmd := exec.Command(chrome, "--headless", "--disable-gpu", "--no-sandbox", "--no-first-run",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--virtual-time-budget=20000",
		"--enable-logging=stderr", "--v=0",
		"--dump-dom", srv.URL+"/?arg=selftest")
	var logged bytes.Buffer
	cmd.Stderr = &logged
	out, err := cmd.Output()
	defer func() {
		if t.Failed() {
			mu.Lock()
			defer mu.Unlock()
			t.Logf("the page asked for:\n%s\nChromium logged:\n%s", strings.Join(asked, "\n"), logged.String())
		}
	}()
	// Chromium may exit nonzero after a dump it completed (a profile it
	// could not write back, say): the DOM is what counts.
	if len(out) == 0 {
		t.Fatalf("%s printed no DOM: %v", chrome, err)
	}
	dom := string(out)
	app := regexp.MustCompile(`<div id="app">.*?</div>`).FindString(dom)
	want := `<div id="app"><h1>A counter</h1><p id="greeting">hello from the server</p><p id="count">3</p><button id="more">more</button></div>`
	if app != want {
		t.Errorf("the page's app:\n%s\nwant:\n%s\nthe whole DOM:\n%s", app, want, dom)
	}
	if status := regexp.MustCompile(`<div id="status">[^<]*</div>`).FindString(dom); status != `<div id="status">exited with status 0</div>` {
		t.Errorf("the page's status: %s\nthe whole DOM:\n%s", status, dom)
	}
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
