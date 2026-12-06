package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// TestUIBrowser builds testdata/uipage with deox web and runs it in a
// headless Chromium (docs/components.md, step 4): a component shown by
// ui.run, and a task of the page that uses it as a person would. It
// types in an input and presses Enter, clicks, reverses a keyed list
// and checks that a row that moved is the element it was, with the
// text typed in its input, removes a row, and asks for a file whose
// answer comes back as a message. Its verdict is the component's last
// message, and the page's final document is compared here.
func TestUIBrowser(t *testing.T) {
	chrome := browser(t)
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	dir := t.TempDir()
	src, err := filepath.Abs("testdata/uipage")
	if err != nil {
		t.Fatal(err)
	}
	site := filepath.Join(dir, "site")
	if o, errs, code := cli(t, t.TempDir(), dir, "", "web", "-o", site, src); code != 0 {
		t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
	}
	if err := os.WriteFile(filepath.Join(site, "greeting.txt"), []byte("hello from the server\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	dom, logged := drive(t, chrome, filepath.Join(dir, "profile"), srv.URL+"/")
	defer func() {
		if t.Failed() {
			t.Logf("the page logged:\n%s", logged)
		}
	}()
	app := regexp.MustCompile(`(?s)<main id="app">.*?</main>`).FindString(dom)
	// Two rows are left, in the order the reversal gave them, each the
	// element it was; the draft is empty again, so add is disabled; the
	// greeting was fetched and the later message counted.
	const want = `<main id="app">` +
		`<input id="draft" value="">` +
		`<button id="add" disabled="">add</button>` +
		`<button id="reverse">reverse</button>` +
		`<button id="load">load</button>` +
		`<p id="greeting">hello from the server</p>` +
		`<p id="ticks">1</p>` +
		`<ul id="rows">` +
		`<li id="row-1"><span>bread</span><input id="note-1"><button id="remove-1">×</button></li>` +
		`<li id="row-0"><span>milk</span><input id="note-0"><button id="remove-0">×</button></li>` +
		`</ul>` +
		`<input id="verdict">` +
		`<p id="report">ok</p>` +
		`</main>`
	if app != want {
		t.Errorf("the page's component:\n%s\nwant:\n%s\nthe whole DOM:\n%s", app, want, dom)
	}
	if status := regexp.MustCompile(`<div id="status">[^<]*</div>`).FindString(dom); status != `<div id="status">exited with status 0</div>` {
		t.Errorf("the page's status: %s\nthe whole DOM:\n%s", status, dom)
	}
}
