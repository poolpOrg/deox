package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// uiPage builds the page program in testdata/NAME with deox web, serves
// it with a greeting beside it, runs it in a headless Chromium until
// its program ends, and returns the component it shows, <main
// id="app">, as the document then holds it. The page's status must say
// that the program exited with 0.
func uiPage(t *testing.T, name string) string {
	app, _ := uiSite(t, filepath.Join("testdata", name), "")
	return app
}

// uiSite is uiPage for the page program in the directory src, opened
// with query after its address; it returns the whole document too.
func uiSite(t *testing.T, from, query string) (string, string) {
	chrome := browser(t)
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	dir := t.TempDir()
	src, err := filepath.Abs(from)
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
	dom, logged := drive(t, chrome, filepath.Join(dir, "profile"), srv.URL+"/"+query)
	if status := regexp.MustCompile(`<div id="status">[^<]*</div>`).FindString(dom); status != `<div id="status">exited with status 0</div>` {
		t.Errorf("the page's status: %s\nthe page logged:\n%s\nthe whole DOM:\n%s", status, logged, dom)
	}
	app := regexp.MustCompile(`(?s)<main id="app"[^>]*>.*?</main>`).FindString(dom)
	if app == "" {
		t.Errorf("the page shows no <main id=\"app\">; it logged:\n%s\nthe whole DOM:\n%s", logged, dom)
	}
	return app, dom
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

// TestUISVGBrowser runs testdata/uisvg in a headless Chromium (#1102):
// a component whose tree holds an svg. A page makes an element SVG's
// when it is an svg or stands in one, and HTML's again inside a
// foreignObject, so that a drawing draws; the page's task reads each
// element's namespace when the tree is built, when a shape is added
// and when one is replaced, and its verdict is the last message. The
// document compared here says it too: an element made as HTML's would
// have its name and its attributes' in lower case, foreignobject and
// viewbox.
func TestUISVGBrowser(t *testing.T) {
	app := uiPage(t, "uisvg")
	const want = `<main id="app">` +
		`<button id="more">more</button>` +
		`<svg id="drawing" viewBox="0 0 10 10" class="sketch">` +
		`<rect id="first" width="2" height="2"></rect>` +
		`<circle id="dot-1" cx="2" r="1"></circle>` +
		`<circle id="dot-2" cx="4" r="1"></circle>` +
		`<circle id="dot-3" cx="6" r="1"></circle>` +
		`<foreignObject id="fo" width="10" height="4"><p id="inside">in a drawing</p></foreignObject>` +
		`</svg>` +
		`<input id="verdict">` +
		`<p id="report">ok</p>` +
		`</main>`
	if app != want {
		t.Errorf("the page's component:\n%s\nwant:\n%s", app, want)
	}
}

// TestUIRouteBrowser runs testdata/uiroute in a headless Chromium
// (#1102): a component whose state follows the page's address. It goes
// to an address with ui.push_url and refines one with ui.replace_url,
// and ui.on_address tells it of every change, its own and the
// reader's. The page's task clicks, goes back and forward through the
// history, and after each move compares the address the page has with
// the one the component shows; its verdict is the last message. At the
// end it has gone back to where it started, having heard seven moves.
func TestUIRouteBrowser(t *testing.T) {
	app := uiPage(t, "uiroute")
	const want = `<main id="app">` +
		`<button id="items">items</button>` +
		`<button id="item">item 3</button>` +
		`<button id="refine">files</button>` +
		`<p id="at">/</p>` +
		`<p id="moves">7</p>` +
		`<input id="verdict">` +
		`<p id="report">ok</p>` +
		`</main>`
	if app != want {
		t.Errorf("the page's component:\n%s\nwant:\n%s", app, want)
	}
}

// TestUILinkBrowser runs testdata/uilink in a headless Chromium
// (#1102): ui.link is an a element the page follows by changing its
// address. The page's task clicks a link, clicks inside one, goes
// back, and then sends a click with the control key held and a click
// on a link that names a target, which are the browser's: the page
// must stop neither, and the address must stay. A mark on the window
// shows that no page was loaded.
func TestUILinkBrowser(t *testing.T) {
	app := uiPage(t, "uilink")
	const want = `<main id="app">` +
		`<a href="/items" data-ui-link="" id="items">items</a>` +
		`<a href="/items/3?tab=notes" data-ui-link="" id="item" class="row"><span id="label">item 3</span></a>` +
		`<a href="/elsewhere" data-ui-link="" id="tab" target="_blank">in a tab</a>` +
		`<p id="at">/</p>` +
		`<p id="moves">4</p>` +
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

// TestTodoBrowser runs examples/todo's selftest in a headless Chromium
// (docs/components.md, step 6): a task of the page adds, ticks, filters
// by the address's fragment, edits with a double click (Enter, Escape,
// leaving the field, an empty title), ticks all and clears what is
// done, checking the list shown and what localStorage keeps after
// each; its verdict is written below the component.
func TestTodoBrowser(t *testing.T) {
	app, dom := uiSite(t, "../../examples/todo", "?arg=selftest")
	if verdict := regexp.MustCompile(`<p id="selftest">[^<]*</p>`).FindString(dom); verdict != `<p id="selftest">ok</p>` {
		t.Errorf("the selftest's verdict: %s", verdict)
	}
	// One todo is left, not done, with nothing to clear: what the
	// selftest ends on.
	const want = `<main id="app" class="todoapp">` +
		`<header class="header"><h1>todos</h1><input class="new-todo" id="new-todo" placeholder="What needs to be done?" value=""></header>` +
		`<section class="main"><input class="toggle-all" id="toggle-all" type="checkbox"><label for="toggle-all">Mark all as complete</label>` +
		`<ul class="todo-list" id="todo-list"><li><div class="view"><input class="toggle" id="toggle-1" type="checkbox"><label id="title-1">bread</label><button class="destroy" id="destroy-1"></button></div></li></ul></section>` +
		`<footer class="footer"><span class="todo-count" id="todo-count"><strong>1</strong> item left</span>` +
		`<ul class="filters"><li><a href="#/" class="selected">All</a></li><li><a href="#/active">Active</a></li><li><a href="#/completed">Completed</a></li></ul></footer>` +
		`</main>`
	if app != want {
		t.Errorf("the page's component:\n%s\nwant:\n%s", app, want)
	}
}

// TestTodoExample runs examples/todo's own tests: its update and its
// view, without a page.
func TestTodoExample(t *testing.T) {
	out, errs, code := cli(t, t.TempDir(), "../..", "", "test", "examples/todo")
	if code != 0 || !strings.Contains(out, "ok: 8 passed") {
		t.Errorf("deox test examples/todo: exit %d\n%s%s", code, out, errs)
	}
}
