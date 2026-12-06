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

// uiPage builds the page program in testdata/NAME with deox web, serves
// it with a greeting beside it, runs it in a headless Chromium until
// its program ends, and returns the component it shows, <main
// id="app">, as the document then holds it. The page's status must say
// that the program exited with 0.
func uiPage(t *testing.T, name string) string {
	chrome := browser(t)
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	dir := t.TempDir()
	src, err := filepath.Abs(filepath.Join("testdata", name))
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
	if status := regexp.MustCompile(`<div id="status">[^<]*</div>`).FindString(dom); status != `<div id="status">exited with status 0</div>` {
		t.Errorf("the page's status: %s\nthe page logged:\n%s\nthe whole DOM:\n%s", status, logged, dom)
	}
	app := regexp.MustCompile(`(?s)<main id="app">.*?</main>`).FindString(dom)
	if app == "" {
		t.Errorf("the page shows no <main id=\"app\">; it logged:\n%s\nthe whole DOM:\n%s", logged, dom)
	}
	return app
}

// TestUIBrowser builds testdata/uipage with deox web and runs it in a
// headless Chromium (docs/components.md, step 4): a component shown by
// ui.run, and a task of the page that uses it as a person would. It
// types in an input and presses Enter, clicks, reverses a keyed list
// and checks that a row that moved is the element it was, with the
// text typed in its input, removes a row, and asks for a file whose
// answer comes back as a message. Its verdict is the component's last
// message, and the page's final document is compared here.
func TestUIBrowser(t *testing.T) {
	app := uiPage(t, "uipage")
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
		t.Errorf("the page's component:\n%s\nwant:\n%s", app, want)
	}
}

// TestUINestedBrowser runs testdata/uinested (docs/components.md, step
// 5): a board of teams of counters, three components each inside the
// other, a child's view mapped into its parent's messages with ui.map.
// The page's task clicks a counter, renames a team and adds a member
// to it, and checks after each that the message reached its own
// component and no other, and that every click rose to the board.
func TestUINestedBrowser(t *testing.T) {
	app := uiPage(t, "uinested")
	// The second counter of the first team was clicked up twice and the
	// first of the second down once; the second team was renamed, once,
	// and gained a member, clicked once; the board counted the five
	// clicks.
	const want = `<main id="app"><div id="teams">` +
		`<section id="t0"><input id="t0-name" value="red"><button id="t0-join">join</button><p id="t0-total">red: 2 in 0 edits</p><ul>` +
		`<li><span id="t0-m0" class="counter"><button id="t0-m0-less">-</button><span id="t0-m0-n">0</span><button id="t0-m0-more">+</button></span></li>` +
		`<li><span id="t0-m1" class="counter"><button id="t0-m1-less">-</button><span id="t0-m1-n">2</span><button id="t0-m1-more">+</button></span></li>` +
		`</ul></section>` +
		`<section id="t1"><input id="t1-name" value="navy"><button id="t1-join">join</button><p id="t1-total">navy: 0 in 1 edits</p><ul>` +
		`<li><span id="t1-m0" class="counter"><button id="t1-m0-less">-</button><span id="t1-m0-n">-1</span><button id="t1-m0-more">+</button></span></li>` +
		`<li><span id="t1-m1" class="counter"><button id="t1-m1-less">-</button><span id="t1-m1-n">1</span><button id="t1-m1-more">+</button></span></li>` +
		`</ul></section>` +
		`</div><p id="clicks">5 clicks</p><input id="verdict"><p id="report">ok</p></main>`
	if app != want {
		t.Errorf("the page's component:\n%s\nwant:\n%s", app, want)
	}
}
