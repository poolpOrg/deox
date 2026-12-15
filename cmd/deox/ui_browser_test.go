package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// uiBrowsers builds the page program in the directory from with deox
// web, serves it with a greeting beside it, and opens it, with query
// after its address, in each browser TestWebBrowser uses: a headless
// Chromium over DevTools, and WebKitGTK, a headless Firefox and Safari
// through their WebDrivers. The page drives itself (a task of the
// program uses the component as a person would), so each browser is
// only waited on until the page's status says how the program ended,
// which must be with 0; check then gets the component it shows, <main
// id="app">, and the whole document.
//
// Chromium is driven over DevTools rather than chromedriver, as in
// TestWebBrowser: the runners have Chrome but no chromedriver to match
// it, and DevTools hands back the page's console and exceptions, which
// say why a page that failed did. A WebDriver gives its own log only.
//
// The site is copied under $DEOX_WEB_SITE_OUT/ui/NAME when that is set,
// and taken from $DEOX_WEB_SITE/ui/NAME instead of built when that is:
// the safari job, on macOS, has no WebAssembly toolchain and runs the
// pages the driver job built.
func uiBrowsers(t *testing.T, name, from, query string, check func(t *testing.T, app, dom string)) {
	dir := t.TempDir()
	var site string
	if have := os.Getenv("DEOX_WEB_SITE"); have != "" {
		site = filepath.Join(have, "ui", name)
		if _, err := os.Stat(filepath.Join(site, "greeting.txt")); err != nil {
			t.Fatalf("DEOX_WEB_SITE is %s, with no page %s: %v", have, name, err)
		}
	} else {
		wasmReady(t)
		if _, err := exec.LookPath("wasm-opt"); err != nil {
			t.Skip("no binaryen, for Asyncify")
		}
		src, err := filepath.Abs(from)
		if err != nil {
			t.Fatal(err)
		}
		site = filepath.Join(dir, "site")
		if o, errs, code := cli(t, t.TempDir(), dir, "", "web", "-o", site, src); code != 0 {
			t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
		}
		if err := os.WriteFile(filepath.Join(site, "greeting.txt"), []byte("hello from the server\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if out := os.Getenv("DEOX_WEB_SITE_OUT"); out != "" {
			copyTree(t, site, filepath.Join(out, "ui", name))
		}
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	uiBrowsersAt(t, dir, srv.URL+"/"+query, check)
}

// uiBrowsersAt is uiBrowsers for a page already served at url: each
// browser loads it, and check is given the component and the document.
func uiBrowsersAt(t *testing.T, dir, url string, check func(t *testing.T, app, dom string)) {
	look := func(t *testing.T, dom, logged string) {
		if status := regexp.MustCompile(`<div id="status">[^<]*</div>`).FindString(dom); status != `<div id="status">exited with status 0</div>` {
			t.Errorf("the page's status: %s\nthe page logged:\n%s\nthe whole DOM:\n%s", status, logged, dom)
		}
		app := regexp.MustCompile(`(?s)<main id="app"[^>]*>.*?</main>`).FindString(dom)
		if app == "" {
			t.Errorf("the page shows no <main id=\"app\">; it logged:\n%s\nthe whole DOM:\n%s", logged, dom)
		}
		check(t, app, dom)
	}
	t.Run("chromium", func(t *testing.T) {
		chrome := browser(t)
		dom, logged := drive(t, chrome, filepath.Join(dir, "profile"), url)
		look(t, dom, logged)
	})
	// The page's other module: a browser with JSPI is given
	// app.jspi.wasm, and ?module=asyncify asks for app.wasm, which the
	// browsers without JSPI run (deox_host.js, runPicked).
	t.Run("chromium-asyncify", func(t *testing.T) {
		chrome := browser(t)
		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
		dom, logged := drive(t, chrome, filepath.Join(dir, "profile-asyncify"), url+sep+"module=asyncify")
		look(t, dom, logged)
	})
	t.Run("safari", func(t *testing.T) {
		wd := startWebDriver(t, safariDriver(t), func(port int) []string { return []string{"--port", fmt.Sprint(port)} }, map[string]any{"browserName": "safari"}, false)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		look(t, dom, logged)
	})
	t.Run("webkitgtk", func(t *testing.T) {
		wd := startWebDriver(t, webkitDriver(t), func(port int) []string { return []string{fmt.Sprintf("--port=%d", port)} }, map[string]any{}, true)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		look(t, dom, logged)
	})
	t.Run("firefox", func(t *testing.T) {
		caps := map[string]any{"browserName": "firefox", "moz:firefoxOptions": map[string]any{"args": []string{"-headless"}}}
		wd := startWebDriver(t, firefoxDriver(t), func(port int) []string { return []string{"--port", fmt.Sprint(port)} }, caps, false)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		look(t, dom, logged)
	})
}

// wantApp is a check of uiBrowsers that the component is want.
func wantApp(want string) func(t *testing.T, app, dom string) {
	return func(t *testing.T, app, dom string) {
		if app != want {
			t.Errorf("the page's component:\n%s\nwant:\n%s", app, want)
		}
	}
}

// TestUIBrowser builds testdata/uipage with deox web and runs it in
// each browser of uiBrowsers (docs/components.md, step 4): a component shown by
// ui.run, and a task of the page that uses it as a person would. It
// types in an input and presses Enter, clicks, reverses a keyed list
// and checks that a row that moved is the element it was, with the
// text typed in its input, removes a row, and asks for a file whose
// answer comes back as a message. Its verdict is the component's last
// message, and the page's final document is compared here.
func TestUIBrowser(t *testing.T) {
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
	uiBrowsers(t, "uipage", filepath.Join("testdata", "uipage"), "", wantApp(want))
}

// TestUISVGBrowser runs testdata/uisvg in each browser of uiBrowsers
// (#1102): a component whose tree holds an svg. A page makes an element SVG's
// when it is an svg or stands in one, and HTML's again inside a
// foreignObject, so that a drawing draws; the page's task reads each
// element's namespace when the tree is built, when a shape is added
// and when one is replaced, and its verdict is the last message. The
// document compared here says it too: an element made as HTML's would
// have its name and its attributes' in lower case, foreignobject and
// viewbox.
func TestUISVGBrowser(t *testing.T) {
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
	uiBrowsers(t, "uisvg", filepath.Join("testdata", "uisvg"), "", wantApp(want))
}

// TestUIRouteBrowser runs testdata/uiroute in each browser of
// uiBrowsers (#1102): a component whose state follows the page's address. It goes
// to an address with ui.push_url and refines one with ui.replace_url,
// and ui.on_address tells it of every change, its own and the
// reader's. The page's task clicks, goes back and forward through the
// history, and after each move compares the address the page has with
// the one the component shows; its verdict is the last message. At the
// end it has gone back to where it started, having heard seven moves.
func TestUIRouteBrowser(t *testing.T) {
	const want = `<main id="app">` +
		`<button id="items">items</button>` +
		`<button id="item">item 3</button>` +
		`<button id="refine">files</button>` +
		`<p id="at">/</p>` +
		`<p id="moves">7</p>` +
		`<input id="verdict">` +
		`<p id="report">ok</p>` +
		`</main>`
	uiBrowsers(t, "uiroute", filepath.Join("testdata", "uiroute"), "", wantApp(want))
}

// TestUILinkBrowser runs testdata/uilink in each browser of
// uiBrowsers (#1102): ui.link is an a element the page follows by
// changing its address. The page's task clicks a link, clicks inside
// one, goes back, and then sends a click with the control key held and
// a click on a link that names a target, which are the browser's: the
// page must stop neither, and the address must stay. A mark on the
// window shows that no page was loaded.
func TestUILinkBrowser(t *testing.T) {
	const want = `<main id="app">` +
		`<a href="/items" data-ui-link="" id="items">items</a>` +
		`<a href="/items/3?tab=notes" data-ui-link="" id="item" class="row"><span id="label">item 3</span></a>` +
		`<a href="/elsewhere" data-ui-link="" id="tab" target="_blank">in a tab</a>` +
		`<p id="at">/</p>` +
		`<p id="moves">4</p>` +
		`<input id="verdict">` +
		`<p id="report">ok</p>` +
		`</main>`
	uiBrowsers(t, "uilink", filepath.Join("testdata", "uilink"), "", wantApp(want))
}

// TestUIEventsBrowser runs testdata/uievents in each browser of
// uiBrowsers (#1102, docs/web-events.md): a handler that asks for the
// event, ui.on_pointer_down, is given where the pointer was, in the
// window and in the element, the button and the keys held; a handler of
// the same event that asks for nothing still hears it, and each hears a
// press once. The page's task presses and compares what the component
// shows.
func TestUIEventsBrowser(t *testing.T) {
	const want = `<main id="app">` +
		`<div id="pad" style="position: fixed; left: 40px; top: 60px; width: 100px; height: 80px" data-ui-on-pointerdown=""><span id="ink">pad</span></div>` +
		`<p id="last">41,61 1,1 b2 [sa]</p>` +
		`<p id="presses">2</p>` +
		`<p id="heard">3</p>` +
		`<form id="form" data-ui-on-submit=""><input id="field"></form>` +
		`<p id="submits">1</p>` +
		`<div id="scroller" style="line-height: 20px" data-ui-on-wheel="">wheel</div>` +
		`<p id="wheels"> 0,5 0,60 W,0</p>` +
		`<input id="verdict">` +
		`<p id="report">ok</p>` +
		`</main>`
	uiBrowsers(t, "uievents", filepath.Join("testdata", "uievents"), "", wantApp(want))
}

// TestUIHydrateBrowser runs testdata/uihydrate in each browser of
// uiBrowsers (docs/hydration.md, step 1): ui.hydrate takes over a
// mount that holds ui.html of the view, texts side by side and an
// empty one among it, keeping a property set on an element, the text
// typed in a field, a box unticked and an extension's attribute, and
// patches it as run would; the text and the untick reach the view's
// on_input and on_change handlers (step 2); given HTML of another
// state, it builds the view anew. The page's task checks each and
// reports.
func TestUIHydrateBrowser(t *testing.T) {
	uiBrowsers(t, "uihydrate", filepath.Join("testdata", "uihydrate"), "", func(t *testing.T, app, dom string) {
		m := regexp.MustCompile(`<p id="report">([^<]*)</p>`).FindStringSubmatch(dom)
		if m == nil {
			t.Fatalf("the page gave no report:\n%s", dom)
		}
		if m[1] != "ok" {
			t.Errorf("the page found: %s", m[1])
		}
	})
}

// TestUIDropBrowser runs testdata/uidrop in each browser of
// uiBrowsers (#1102): a drop's and a paste's data, address and files
// reach ui.Event, and std/dom's typed properties read and set an
// input, a checkbox, a select, a file input and a scrolled box. The
// page's task sends the events, reads the properties, and reports.
func TestUIDropBrowser(t *testing.T) {
	uiBrowsers(t, "uidrop", filepath.Join("testdata", "uidrop"), "", func(t *testing.T, app, dom string) {
		m := regexp.MustCompile(`<p id="report">([^<]*)</p>`).FindStringSubmatch(dom)
		if m == nil {
			t.Fatalf("the page gave no report:\n%s", dom)
		}
		if m[1] != "ok" {
			t.Errorf("the page found: %s", m[1])
		}
	})
}

// TestUIDefaultsBrowser runs testdata/uidefaults in each browser of
// uiBrowsers (docs/web-events.md, step 2): ui.prevent and
// ui.prevent_keys stop the default of the events and keys they name, as
// the view sets them, and ui.stop_propagation keeps a click from the
// handlers around the element. The page's task sends the events and
// reads whether their default was stopped.
func TestUIDefaultsBrowser(t *testing.T) {
	const want = `<main id="app">` +
		`<form id="form" data-ui-prevent-submit=""><input id="field"></form>` +
		`<input id="editor" data-ui-keys="Mod+s ArrowUp Space">` +
		`<div id="menu">menu</div>` +
		`<button id="guard">guard</button>` +
		`<ul><li id="row"><span id="name">row</span><button id="delete" data-ui-stop-click="">x</button></li></ul>` +
		`<p id="opened">1</p>` +
		`<p id="deleted">1</p>` +
		`<input id="verdict">` +
		`<p id="report">ok</p>` +
		`</main>`
	uiBrowsers(t, "uidefaults", filepath.Join("testdata", "uidefaults"), "", wantApp(want))
}

// TestUIFocusBrowser runs testdata/uifocus in each browser of
// uiBrowsers (docs/web-events.md, step 3): ui.focus gives the focus to
// a field the same update makes, ui.blur takes it, an id not in the
// document is passed over, a batch's commands are done in order, and
// ui.scroll_into_view scrolls a list to the row just added. The page's
// task reads where the focus and the scroll are.
func TestUIFocusBrowser(t *testing.T) {
	uiBrowsers(t, "uifocus", filepath.Join("testdata", "uifocus"), "", func(t *testing.T, app, dom string) {
		m := regexp.MustCompile(`<p id="report">([^<]*)</p>`).FindStringSubmatch(dom)
		if m == nil {
			t.Fatalf("the page gave no report:\n%s", dom)
		}
		if m[1] != "ok" {
			t.Errorf("the page found: %s", m[1])
		}
	})
}

// TestUINestedBrowser runs testdata/uinested in each browser of
// uiBrowsers (docs/components.md, step 5): a board of teams of
// counters, three components each inside the other, a child's view
// mapped into its parent's messages with ui.map. The page's task
// clicks a counter, renames a team and adds a member to it, and checks
// after each that the message reached its own component and no other,
// and that every click rose to the board.
func TestUINestedBrowser(t *testing.T) {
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
	uiBrowsers(t, "uinested", filepath.Join("testdata", "uinested"), "", wantApp(want))
}

// TestUIOpsBrowser runs testdata/uiops in each browser of uiBrowsers
// (docs/components.md, the patch list): a component steps through trees
// whose changes are every kind of patch, an SVG subtree, markup in a
// text and in a value, and a frame larger than the list's buffer, and
// the page's task holds the document after each frame to what ui.html
// writes for the tree, and the form properties to what its attributes
// say; then a second component on the same mount, with other names, is
// held to its own tree. The verdict is the last component's report.
func TestUIOpsBrowser(t *testing.T) {
	uiBrowsers(t, "uiops", filepath.Join("testdata", "uiops"), "", func(t *testing.T, app, dom string) {
		if report := regexp.MustCompile(`<p id="report">[^<]*</p>`).FindString(app); report != `<p id="report">ok</p>` {
			t.Errorf("the page's verdict: %s", report)
		}
	})
}

// TestUIFloodBrowser: messages from tasks of their own, a thousand
// posted to the window at once, faster than frames, cost a render a
// frame at most (docs/components.md, step 10). The loop renders a
// click's message at once, but not again before a frame has passed:
// one render for each message would be a view and a diff each, most
// of them never painted.
func TestUIFloodBrowser(t *testing.T) {
	uiBrowsers(t, "uiflood", filepath.Join("testdata", "uiflood"), "", func(t *testing.T, app, dom string) {
		m := regexp.MustCompile(`<p id="report">(\d+) renders=(\d+) frames=(\d+) ms=(\d+)</p>`).FindStringSubmatch(dom)
		if m == nil {
			t.Fatalf("the page gave no report:\n%s", dom)
		}
		n, _ := strconv.Atoi(m[1])
		renders, _ := strconv.Atoi(m[2])
		frames, _ := strconv.Atoi(m[3])
		t.Logf("%d messages: %d renders in %d frames, %s ms", n, renders, frames, m[4])
		if n != 1000 {
			t.Errorf("the component counted %d messages of 1000", n)
		}
		if renders > frames+1 {
			t.Errorf("%d messages from tasks of their own cost %d renders in %d frames: more than one a frame", n, renders, frames)
		}
	})
}

// TestUIBurstBrowser: a thousand clicks in one turn of the page, a
// script clicking a button in a loop, each click's listener run before
// std/ui's loop can take one, are a thousand messages: none is dropped.
func TestUIBurstBrowser(t *testing.T) {
	uiBrowsers(t, "uiburst", filepath.Join("testdata", "uiburst"), "", func(t *testing.T, app, dom string) {
		m := regexp.MustCompile(`<p id="report">(\d+)</p>`).FindStringSubmatch(dom)
		if m == nil {
			t.Fatalf("the page gave no report:\n%s", dom)
		}
		if m[1] != "1000" {
			t.Errorf("a thousand clicks in one turn: the component counted %s", m[1])
		}
	})
}

// TestUIOrderBrowser: the page's events, of the mount, of the window
// and the address's, dispatched in one turn, reach the component in
// the order they happened, and a command's message after them, as it
// was sent after them.
func TestUIOrderBrowser(t *testing.T) {
	uiBrowsers(t, "uiorder", filepath.Join("testdata", "uiorder"), "", func(t *testing.T, app, dom string) {
		m := regexp.MustCompile(`<p id="report">([^<]*)</p>`).FindStringSubmatch(dom)
		if m == nil {
			t.Fatalf("the page gave no report:\n%s", dom)
		}
		if want := "click window address click task"; m[1] != want {
			t.Errorf("the messages came as %q, want %q", m[1], want)
		}
	})
}

// TestUILiveBrowser: what a reader changes in an element (an input's
// value, a box's checked, an option's selected) is put back to what the
// component holds, though the component's own value went there and
// back with no render between, and a value sent that the field already
// holds is not written to it, which would move the caret in some
// browsers (testdata/uilive counts the writes, which bites in each). Each act
// of the page is one turn: a letter and Enter, a paste and Enter, a
// click on a box held off, a pick in a select held on "a", a letter
// typed in the middle of a field.
func TestUILiveBrowser(t *testing.T) {
	uiBrowsers(t, "uilive", filepath.Join("testdata", "uilive"), "", func(t *testing.T, app, dom string) {
		m := regexp.MustCompile(`<p id="report">([^<]*)</p>`).FindStringSubmatch(dom)
		if m == nil {
			t.Fatalf("the page gave no report:\n%s", dom)
		}
		if want := "typed=[] pasted=[] box=false pick=a note=abXcd caret=3 writes=0 added=x|pasted text"; m[1] != want {
			t.Errorf("the page reports\n%s\nwant\n%s", m[1], want)
		}
	})
}

// TestUIInputsBrowser times a page of 200 rows, each with a box and a
// field (testdata/uiinputs): a click on a box, to the row showing it, a
// hundred times. Every render sends each live attribute, 400 here, so
// this is where holding them costs most; the time is logged, and only a
// page that did not finish fails.
func TestUIInputsBrowser(t *testing.T) {
	uiBrowsers(t, "uiinputs", filepath.Join("testdata", "uiinputs"), "", func(t *testing.T, app, dom string) {
		m := regexp.MustCompile(`<p id="report">([^<]*)</p>`).FindStringSubmatch(dom)
		if m == nil || !strings.HasPrefix(m[1], "mean=") {
			t.Fatalf("the page gave no times:\n%s", dom)
		}
		t.Logf("200 rows of inputs, a click to its render: %s", m[1])
	})
}

// TestTodoBrowser runs examples/todo's selftest in each browser of
// uiBrowsers (docs/components.md, step 6): a task of the page adds, ticks, filters
// by the address's fragment, edits with a double click (Enter, Escape,
// leaving the field, an empty title), ticks all and clears what is
// done, checking the list shown and what localStorage keeps after
// each; its verdict is written below the component.
func TestTodoBrowser(t *testing.T) {
	uiBrowsers(t, "todo", "../../examples/todo", "?arg=selftest", checkTodo)
}

// checkTodo holds examples/todo's page to what its selftest leaves: its
// verdict ok, and one todo left, not done, with nothing to clear.
func checkTodo(t *testing.T, app, dom string) {
	if verdict := regexp.MustCompile(`<p id="selftest">[^<]*</p>`).FindString(dom); verdict != `<p id="selftest">ok</p>` {
		t.Errorf("the selftest's verdict: %s", verdict)
	}
	const want = `<main id="app" class="todoapp">` +
		`<header class="header"><h1>todos</h1><input class="new-todo" id="new-todo" placeholder="What needs to be done?" value=""></header>` +
		`<section class="main"><input class="toggle-all" id="toggle-all" type="checkbox"><label for="toggle-all">Mark all as complete</label>` +
		`<ul class="todo-list" id="todo-list"><li><div class="view"><input class="toggle" id="toggle-1" type="checkbox"><label id="title-1">bread</label><button class="destroy" id="destroy-1"></button></div></li></ul></section>` +
		`<footer class="footer"><span class="todo-count" id="todo-count"><strong>1</strong> item left</span>` +
		`<ul class="filters"><li><a href="#/" class="selected">All</a></li><li><a href="#/active">Active</a></li><li><a href="#/completed">Completed</a></li></ul></footer>` +
		`</main>`
	wantApp(want)(t, app, dom)
}

// TestUITodoServedBrowser runs examples/todo as its own server sends it
// (page_other.dx, docs/hydration.md step 3): the page comes with the
// list's first render, which the page takes over with ui.hydrate, its
// selftest checking the server's elements were kept, and then does what
// TestTodoBrowser does. The server is the example built for this
// machine, serving the site deox web built. Where DEOX_WEB_SITE names
// the pages another job built (the Safari job, whose runner has no
// WebAssembly toolchain), the site is TestTodoBrowser's from there, and
// only the server is built here: a skip there would count as no run.
func TestUITodoServedBrowser(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	src, err := filepath.Abs("../../examples/todo")
	if err != nil {
		t.Fatal(err)
	}
	site, bin := filepath.Join(dir, "site"), filepath.Join(dir, "todo")
	if have := os.Getenv("DEOX_WEB_SITE"); have != "" {
		site = filepath.Join(have, "ui", "todo")
		if _, err := os.Stat(filepath.Join(site, "index.html")); err != nil {
			t.Fatalf("DEOX_WEB_SITE is %s, with no page todo: %v", have, err)
		}
	} else {
		wasmReady(t)
		if _, err := exec.LookPath("wasm-opt"); err != nil {
			t.Skip("no binaryen, for Asyncify")
		}
		if o, errs, code := cli(t, cache, dir, "", "web", "-o", site, src); code != 0 {
			t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
		}
	}
	if o, errs, code := cli(t, cache, dir, "", "build", "-o", bin, src); code != 0 {
		t.Fatalf("deox build: exit %d\n%s%s", code, o, errs)
	}
	cmd := exec.Command(bin, "serve", site, "127.0.0.1:0")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("the server said nothing: %v", err)
	}
	m := regexp.MustCompile(`at (http://\S+/)`).FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("the server's first line: %q", line)
	}
	// The page as the server sends it holds the list's first render.
	resp, err := http.Get(m[1])
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(page), `<div id="todo-mount"><main id="app" class="todoapp">`) {
		t.Fatalf("the served page has no first render:\n%s", page)
	}
	// No path reaches a file outside the site: a secret beside it, asked
	// for every way a path could climb out, sent as written (Go's own
	// client would clean the path first).
	secret := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(secret, []byte("the secret beside the site"), 0o644); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimSuffix(strings.TrimPrefix(m[1], "http://"), "/")
	for _, target := range []string{"/../secret.txt", "/%2e%2e/secret.txt", "/%2E%2E%2Fsecret.txt", "/js/../../secret.txt", "/..%5csecret.txt", "/\\..\\secret.txt", "//" + strings.TrimPrefix(secret, "/"), secret} {
		conn, err := net.Dial("tcp", host)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", target, host)
		answer, _ := io.ReadAll(conn)
		conn.Close()
		if strings.Contains(string(answer), "the secret beside the site") || strings.HasPrefix(string(answer), "HTTP/1.1 200") {
			t.Errorf("GET %s reached a file outside the site:\n%s", target, answer)
		}
	}
	uiBrowsersAt(t, dir, m[1]+"?arg=selftest", checkTodo)
}

// TestTodoExample runs examples/todo's own tests: its update and its
// view, without a page.
func TestTodoExample(t *testing.T) {
	out, errs, code := cli(t, t.TempDir(), "../..", "", "test", "examples/todo")
	if code != 0 || !strings.Contains(out, "ok: 8 passed") {
		t.Errorf("deox test examples/todo: exit %d\n%s%s", code, out, errs)
	}
}

// TestWebPageLoadsItsJS: deox web gives a page the JavaScript modules
// it loads and no others (pageJS): a std/ui page that never hydrates
// has std/ui's applier and std/dom's, which the applier imports, and
// no hydrate_wasi.js; the page that hydrates has it. The browser tests
// run both pages, so a module left out would stop one. examples/web
// draws with std/dom and calls none of its JavaScript: its page keeps
// std/dom's module, which the playground reads as a page that draws
// (TestPlaygroundPage).
func TestWebPageLoadsItsJS(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	cache, dir := t.TempDir(), t.TempDir()
	for _, c := range []struct {
		src     string
		hydrate bool
	}{{"testdata/uibench", false}, {"testdata/uihydrate", true}, {"../../examples/web", false}} {
		src, err := filepath.Abs(c.src)
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, filepath.Base(c.src))
		if o, errs, code := cli(t, cache, dir, "", "web", "-o", out, src); code != 0 {
			t.Fatalf("deox web %s: exit %d\n%s%s", c.src, code, o, errs)
		}
		for _, f := range []string{"ui/ui_wasi.js", "dom/dom_wasi.js"} {
			if f == "ui/ui_wasi.js" && strings.HasSuffix(c.src, "web") {
				continue // examples/web has no std/ui
			}
			if _, err := os.Stat(filepath.Join(out, "js", f)); err != nil {
				t.Errorf("%s: js/%s is not written: %v", c.src, f, err)
			}
		}
		_, err = os.Stat(filepath.Join(out, "js", "ui", "hydrate_wasi.js"))
		if has := err == nil; has != c.hydrate {
			t.Errorf("%s: js/ui/hydrate_wasi.js written: %v, want %v", c.src, has, c.hydrate)
		}
	}
}

// TestJSImportForms: pageJS follows a module's imports of the other
// modules it needs by each form a relative one is written in, and every
// relative import of std's JavaScript is one of them, so a module std
// adds is not left off a page.
func TestJSImportForms(t *testing.T) {
	src := `import { a } from "./a.js";
import * as b from '../b/b.js';
import "./c.js";
const d = await import("./d.js");
import { x } from "x";
`
	var got []string
	for _, m := range jsImport.FindAllStringSubmatch(src, -1) {
		got = append(got, m[1])
	}
	if want := []string{"./a.js", "../b/b.js", "./c.js", "./d.js"}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("jsImport found %q, want %q", got, want)
	}
	relative := regexp.MustCompile(`["'](\.\.?/[^"']+\.js)["']`)
	err := filepath.WalkDir("../../std", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".js") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		found := map[string]bool{}
		for _, m := range jsImport.FindAllStringSubmatch(string(b), -1) {
			found[m[1]] = true
		}
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.Contains(line, "import") {
				continue
			}
			for _, m := range relative.FindAllStringSubmatch(line, -1) {
				if !found[m[1]] {
					t.Errorf("%s imports %s in a form pageJS does not follow: %s", path, m[1], strings.TrimSpace(line))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestLoadedJSFollowsKeptPackages: a module kept because its package
// had none on the page is followed like any other, so a module it
// imports from a package that is on the page is kept too (#1572's
// review).
func TestLoadedJSFollowsKeptPackages(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a/one.js": "export function one() {}\n",
		"a/two.js": "export function two() {}\n",
		"b/x.js":   "import { two } from \"../a/two.js\";\nexport function x() { two(); }\n",
		"c/y.js":   "export function y() {}\n",
	}
	js := map[string]string{}
	for mod, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(mod))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		js[mod] = p
	}
	kept, err := loadedJS(map[string]bool{"a/one.js": true}, js)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for mod := range kept {
		got = append(got, mod)
	}
	sort.Strings(got)
	// a/one.js is imported; b and c have none on the page and are kept
	// whole; a/two.js is what b/x.js imports.
	if want := "a/one.js a/two.js b/x.js c/y.js"; strings.Join(got, " ") != want {
		t.Errorf("kept %q, want %q", got, want)
	}
	kept, err = loadedJS(map[string]bool{"a/one.js": true, "b/x.js": true}, map[string]string{"a/one.js": js["a/one.js"], "a/two.js": js["a/two.js"]})
	if err != nil || len(kept) != 1 {
		t.Errorf("a module neither imported nor of a package off the page was kept: %v %v", kept, err)
	}
}

// TestWebModuleFallback: a page with both modules, in a browser with
// JSPI, runs app.wasm when app.jspi.wasm fails before the program starts
// (deox_host.js, runPicked): once when it does not compile, bytes that
// are no module, and once when it does not instantiate, a module that
// imports a global the host gives no module. The page runs to its end
// both times, and says on the console that it fell back.
func TestWebModuleFallback(t *testing.T) {
	chrome := browser(t)
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	dir := t.TempDir()
	src, err := filepath.Abs("../../examples/web")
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
	for name, jspi := range map[string][]byte{
		"compile":     []byte("not a module"),
		"instantiate": {0, 'a', 's', 'm', 1, 0, 0, 0, 2, 10, 1, 3, 'e', 'n', 'v', 1, 'g', 3, 0x7f, 0},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(site, "app.jspi.wasm"), jspi, 0o644); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.FileServer(http.Dir(site)))
			defer srv.Close()
			dom, logged := drive(t, chrome, filepath.Join(dir, "profile-"+name), srv.URL+"/?arg=selftest")
			if !strings.Contains(dom, `<div id="status">exited with status 0</div>`) {
				t.Errorf("the page did not run to its end on app.wasm:\n%s\n%s", logged, dom)
			}
			if !strings.Contains(logged, "running app.wasm instead") {
				t.Errorf("the page did not say it fell back to app.wasm:\n%s", logged)
			}
		})
	}
}
