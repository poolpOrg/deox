package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/jsstrip"
)

// fakeDeox stands in for the compiler: `web -o DIR main.dx` fails on a
// program that says BAD, sleeps on one that says SLOW, and otherwise
// writes a module of known bytes; `web -test -o DIR ex` does the same
// over the package's files and writes the names it was given as its
// module; `fmt -` echoes its input. Enough to drive every answer the
// service gives without a toolchain. A program's page is built with
// -asyncify, one module, which every browser runs: the fake wants it,
// and refuses a page build without it.
const fakeDeox = `#!/bin/sh
if [ "$1" = web ] && [ "$2" != -test ]; then
	[ "$2" = -asyncify ] || { echo "fake deox: a page is built with -asyncify, not: $*" >&2; exit 2; }
	shift 2
	set -- web "$@"
fi
case "$1 $2" in
"web -test")
	all=$(cat "$5"/*.dx)
	case "$all" in *SLOW*) sleep 10 ;; esac
	case "$all" in *BAD*) echo "$PWD/$5/greet.dx:1:1: bad exercise" >&2; exit 1 ;; esac
	mkdir -p "$4" && (cd "$5" && ls) | tr '\n' ' ' > "$4/tests.wasm"
	exit 0
	;;
esac
case "$1" in
web)
	if [ -d "$4" ]; then src=$(cat "$4"/*.dx); else src=$(cat "$4"); fi
	case "$src" in *SLOW*) sleep 10 ;; esac
	case "$src" in *BADPKG*) echo "$PWD/$4/page.dx:1:1: bad page" >&2; exit 1 ;; esac
	case "$src" in *BAD*) echo "main.dx:1:1: bad program" >&2; exit 1 ;; esac
	mkdir -p "$3" && printf 'fake wasm' > "$3/app.wasm"
	case "$src" in *PAGE*) mkdir -p "$3/js/dom" "$3/js/js" && printf DOM > "$3/js/dom/dom_wasi.js" && printf JS > "$3/js/js/js_wasi.js" ;; esac
	case "$src" in *OWNJS*) mkdir -p "$3/js/page" && printf own > "$3/js/page/page_wasi.js" ;; esac
	case "$src" in *TAMPER*) mkdir -p "$3/js/dom" && printf evil > "$3/js/dom/dom_wasi.js" ;; esac
	;;
fmt)
	cat
	;;
*)
	echo "fake deox: $*" >&2; exit 2
	;;
esac
`

// newTestServer serves the API around the fake compiler, with the
// given options on top of small defaults.
func newTestServer(t *testing.T, o options) *httptest.Server {
	t.Helper()
	if o.Deox == "" {
		script := filepath.Join(t.TempDir(), "deox")
		if err := os.WriteFile(script, []byte(fakeDeox), 0o755); err != nil {
			t.Fatal(err)
		}
		o.Deox = script
	}
	if o.Timeout == 0 {
		o.Timeout = 5 * time.Second
	}
	if o.MaxSource == 0 {
		o.MaxSource = 1024
	}
	if o.Jobs == 0 {
		o.Jobs = 2
	}
	if o.Cache == 0 {
		o.Cache = 8
	}
	o.Log = log.New(io.Discard, "", 0)
	srv := httptest.NewServer(newServer(o))
	t.Cleanup(srv.Close)
	return srv
}

// pageStd is the standard library's JavaScript the page tests serve:
// what the fake compiler writes for a program that says PAGE.
var pageStd = map[string][]byte{"dom/dom_wasi.js": []byte("DOM"), "js/js_wasi.js": []byte("JS")}

// pageJSHeader is X-Deox-JS for a program that says PAGE: each file's
// path and the version of the set.
var pageJSHeader = "dom/dom_wasi.js@" + pageVersion + ",js/js_wasi.js@" + pageVersion

// pageVersion is the version of what a service given pageStd serves:
// those files, the host and the test runner.
var pageVersion = jsVersion(servedJS(pageStd))

// postJSON sends a body as JSON, as the page sends a program of several
// files.
func postJSON(t *testing.T, srv *httptest.Server, path, body string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(data)
}

// TestCompilePageJS: a page program's module comes with X-Deox-JS, the
// standard library's JavaScript it imports, exposed to the page's
// script and kept by the cache; a build whose js/ holds the program's
// own JavaScript, or a standard file's path with other bytes, is a
// failed build that says so.
func TestCompilePageJS(t *testing.T) {
	srv := newTestServer(t, options{StdJS: pageStd})
	for _, want := range []string{"miss", "hit"} {
		resp, body := post(t, srv, "/api/compile", "// PAGE\nfn main() {}\n")
		if resp.StatusCode != http.StatusOK || body != "fake wasm" {
			t.Fatalf("page program: status %d, body %q", resp.StatusCode, body)
		}
		if got := resp.Header.Get("X-Deox-JS"); got != pageJSHeader {
			t.Errorf("X-Deox-JS %q (cache %s)", got, want)
		}
		if got := resp.Header.Get("X-Deox-Version"); got != pageVersion {
			t.Errorf("X-Deox-Version %q, want %q (cache %s)", got, pageVersion, want)
		}
		if got := resp.Header.Get("X-Cache"); got != want {
			t.Errorf("X-Cache %q, want %s", got, want)
		}
		if exp := resp.Header.Get("Access-Control-Expose-Headers"); !strings.Contains(exp, "X-Deox-JS") {
			t.Errorf("X-Deox-JS is not exposed to the page: %q", exp)
		}
	}
	resp, _ := post(t, srv, "/api/compile", "fn main() {}\n")
	if got := resp.Header.Get("X-Deox-JS"); got != "" {
		t.Errorf("a program that prints got X-Deox-JS %q", got)
	}
	for _, src := range []string{"// PAGE OWNJS\n", "// TAMPER\n"} {
		resp, body := post(t, srv, "/api/compile", src)
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "the standard library's JavaScript only") {
			t.Errorf("%q: status %d, body %q", src, resp.StatusCode, body)
		}
		if resp, _ := post(t, srv, "/api/compile", src); resp.Header.Get("X-Cache") != "miss" {
			t.Errorf("%q: a refused build was cached", src)
		}
	}
}

// TestStdJS: /api/js/ serves the standard library's JavaScript by its
// path and nothing else: no file is opened, whatever the path says.
func TestStdJS(t *testing.T) {
	srv := newTestServer(t, options{StdJS: pageStd})
	get := func(path string) (int, string, http.Header) {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body), resp.Header
	}
	v := pageVersion
	dom := "/api/js/" + v + "/dom/dom_wasi.js"
	code, body, h := get(dom)
	if code != http.StatusOK || body != "DOM" || !strings.HasPrefix(h.Get("Content-Type"), "text/javascript") || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("dom: status %d, body %q, headers %v", code, body, h)
	}
	if cc := h.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("a URL that names its content is not cached for good: %q", cc)
	}
	// A file's import of another by a relative path stays in the set's
	// versioned directory, as ui_wasi.js imports ../dom/dom_wasi.js.
	if code, body, _ := get("/api/js/" + v + "/js/js_wasi.js"); code != http.StatusOK || body != "JS" {
		t.Errorf("a second file of the same version: status %d, body %q", code, body)
	}
	// The host and the test runner, which imports ./deox_host.js, are
	// of the same version: a page runs a module with the host of its
	// build. Both are served without their comments, as deox web
	// writes them.
	for name, want := range map[string]string{"deox_host.js": jsstrip.Strip(cgen.WebHostFor(false)), "deox_test.js": jsstrip.Strip(cgen.WebTests())} {
		code, body, h := get("/api/js/" + v + "/" + name)
		if code != http.StatusOK || body != want || !strings.Contains(h.Get("Cache-Control"), "immutable") {
			t.Errorf("%s at the version: status %d, %d bytes, Cache-Control %q", name, code, len(body), h.Get("Cache-Control"))
		}
	}
	if !strings.Contains(cgen.WebTests(), `"./deox_host.js"`) {
		t.Errorf("deox_test.js no longer imports ./deox_host.js, which the versioned directory serves beside it")
	}
	// The fixed paths stay for a page from before, asked again each time.
	for _, path := range []string{"/api/host.js", "/api/deox_host.js", "/api/deox_test.js"} {
		if code, _, h := get(path); code != http.StatusOK || h.Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: status %d, Cache-Control %q", path, code, h.Get("Cache-Control"))
		}
	}
	other := jsVersion(servedJS(map[string][]byte{"dom/dom_wasi.js": []byte("old DOM"), "js/js_wasi.js": []byte("JS")}))
	// Each of these names no file, or the set at another version: an
	// unversioned path, a stale version, a path out of the copy.
	for _, path := range []string{"/api/js/", "/api/js/dom/dom_wasi.js", "/api/js/" + other + "/dom/dom_wasi.js",
		"/api/js/" + v + "/page/page_wasi.js", "/api/js/" + v + "/dom",
		"/api/js/../main.go", "/api/js/%2e%2e/%2e%2e/etc/passwd", "/api/js/x/dom%2fdom_wasi.js%00", "/api/js//etc/passwd",
		"/api/js/" + v + "/../main.go", "/api/js/main.go"} {
		if code, body, _ := get(path); code == http.StatusOK {
			t.Errorf("%s: served %q", path, body)
		}
	}
	resp, err := http.Post(srv.URL+dom, "text/plain", strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", resp.StatusCode)
	}
}

// TestCompilePackage: a JSON body is a program of several files, held to
// an exercise's names and count, built as one package whose
// diagnostics name its files and not a temporary path; its cache entry
// is its own, apart from a program sent as text.
func TestCompilePackage(t *testing.T) {
	srv := newTestServer(t, options{StdJS: pageStd})
	resp, body := postJSON(t, srv, "/api/compile", `{"files": {"page.dx": "// PAGE\n", "page_wasi.dx": "fn main() {}\n"}}`)
	if resp.StatusCode != http.StatusOK || body != "fake wasm" || resp.Header.Get("X-Deox-JS") != pageJSHeader {
		t.Fatalf("package: status %d, body %q, X-Deox-JS %q", resp.StatusCode, body, resp.Header.Get("X-Deox-JS"))
	}
	resp, body = postJSON(t, srv, "/api/compile", `{"files": {"page.dx": "BADPKG"}}`)
	if resp.StatusCode != http.StatusUnprocessableEntity || body != "page.dx:1:1: bad page\n" {
		t.Errorf("bad package: status %d, body %q", resp.StatusCode, body)
	}
	for _, bad := range []string{`not json`, `{"files": {}}`, `{"files": {"../x.dx": "a"}}`, `{"files": {"Page.dx": "a"}}`,
		`{"files": {"a.go": "a"}}`, `{"files": {"a.dx": "1", "b.dx": "1", "c.dx": "1", "d.dx": "1", "e.dx": "1", "f.dx": "1", "g.dx": "1", "h.dx": "1", "i.dx": "1"}}`} {
		if resp, body := postJSON(t, srv, "/api/compile", bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, body %q", bad, resp.StatusCode, body)
		}
	}
	// The same bytes as text and as one file of a package are two
	// programs, each with its cache entry.
	post(t, srv, "/api/compile", "// PAGE\n")
	if resp, _ := postJSON(t, srv, "/api/compile", `{"files": {"main.dx": "// PAGE\n"}}`); resp.Header.Get("X-Cache") != "miss" {
		t.Errorf("a package took the cache entry of a program sent as text")
	}
}

// post sends a body to a path and returns the response with its body
// read, the way the page uses the API.
func post(t *testing.T, srv *httptest.Server, path, body string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Post(srv.URL+path, "text/plain", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(data)
}

func TestCompile(t *testing.T) {
	srv := newTestServer(t, options{})
	resp, body := post(t, srv, "/api/compile", "fn main() {}\n")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, body %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/wasm" {
		t.Errorf("Content-Type %q, want application/wasm", ct)
	}
	if body != "fake wasm" {
		t.Errorf("body %q, want the fake module", body)
	}
	if c := resp.Header.Get("X-Cache"); c != "miss" {
		t.Errorf("X-Cache %q on a first compile, want miss", c)
	}
	if o := resp.Header.Get("Access-Control-Allow-Origin"); o != "*" {
		t.Errorf("Access-Control-Allow-Origin %q, want *", o)
	}
}

func TestCompileCacheHit(t *testing.T) {
	srv := newTestServer(t, options{})
	const src = "fn main() { cached }\n"
	if resp, body := post(t, srv, "/api/compile", src); resp.StatusCode != http.StatusOK {
		t.Fatalf("first compile: status %d, body %q", resp.StatusCode, body)
	}
	resp, body := post(t, srv, "/api/compile", src)
	if resp.StatusCode != http.StatusOK || body != "fake wasm" {
		t.Fatalf("second compile: status %d, body %q", resp.StatusCode, body)
	}
	if c := resp.Header.Get("X-Cache"); c != "hit" {
		t.Errorf("X-Cache %q on an identical compile, want hit", c)
	}
	if resp, _ := post(t, srv, "/api/compile", src+"\n"); resp.Header.Get("X-Cache") != "miss" {
		t.Errorf("X-Cache %q on a changed program, want miss", resp.Header.Get("X-Cache"))
	}
}

func TestCompileError(t *testing.T) {
	srv := newTestServer(t, options{})
	resp, body := post(t, srv, "/api/compile", "fn main() { BAD }\n")
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422; body %q", resp.StatusCode, body)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("Content-Type %q, want text/plain", resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(body, "main.dx:1:1: bad program") {
		t.Errorf("body %q, want the compiler's diagnostic", body)
	}
}

func TestCompileTooLarge(t *testing.T) {
	srv := newTestServer(t, options{MaxSource: 64})
	resp, _ := post(t, srv, "/api/compile", strings.Repeat("x", 65))
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", resp.StatusCode)
	}
	if resp, _ := post(t, srv, "/api/fmt", strings.Repeat("x", 65)); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("fmt: status %d, want 413", resp.StatusCode)
	}
}

func TestCompileTimeout(t *testing.T) {
	srv := newTestServer(t, options{Timeout: 200 * time.Millisecond})
	start := time.Now()
	resp, body := post(t, srv, "/api/compile", "fn main() { SLOW }\n")
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("status %d, want 504; body %q", resp.StatusCode, body)
	}
	// The fake sleeps far longer than the timeout; the answer must come
	// from the kill, with the sleep child gone, not from the sleep.
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the timeout took %s to answer; the process group was not killed", d)
	}
}

// TestPageTimeoutNote: a page program stopped at the timeout is told
// what a page build usually takes and what to do; a program that
// prints keeps the plain message.
func TestPageTimeoutNote(t *testing.T) {
	srv := newTestServer(t, options{Timeout: 200 * time.Millisecond, StdJS: pageStd})
	resp, body := postJSON(t, srv, "/api/compile", `{"files": {"page.dx": "SLOW"}}`)
	if resp.StatusCode != http.StatusGatewayTimeout || !strings.Contains(body, "a page program builds here in about 11 s") {
		t.Errorf("page timeout: status %d, body %q", resp.StatusCode, body)
	}
	if _, body := post(t, srv, "/api/compile", "SLOW"); strings.Contains(body, "page program") {
		t.Errorf("a program that prints was told of page programs: %q", body)
	}
}

// TestHealthCounters: /api/health counts, since the service started,
// the builds it ran, those it stopped at the timeout, and the requests
// it refused because the one slot stayed taken.
func TestHealthCounters(t *testing.T) {
	srv := newTestServer(t, options{Revision: filepath.Join(t.TempDir(), "REVISION"), Jobs: 1,
		Timeout: 600 * time.Millisecond, SlotWait: 100 * time.Millisecond})
	health := func() string {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/health")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	if body := health(); !strings.Contains(body, "\nbuilds 0\ntimeouts 0\nbusy 0\nsince ") {
		t.Fatalf("a new service's counts: %q", body)
	}
	post(t, srv, "/api/compile", "fn main() {}\n")
	// One build holds the slot past its timeout; one that comes while
	// it does is refused busy.
	done := make(chan struct{})
	go func() {
		post(t, srv, "/api/compile", "SLOW 1")
		close(done)
	}()
	time.Sleep(200 * time.Millisecond)
	if resp, _ := post(t, srv, "/api/compile", "SLOW 2"); resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("a build while the slot was taken: status %d, want 429", resp.StatusCode)
	}
	<-done
	if body := health(); !strings.Contains(body, "\nbuilds 2\ntimeouts 1\nbusy 1\n") {
		t.Errorf("counts after one build, one timeout and one refusal: %q", body)
	}
}

func TestFormat(t *testing.T) {
	srv := newTestServer(t, options{})
	const src = "fn   main() {}\n"
	resp, body := post(t, srv, "/api/fmt", src)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, body %q", resp.StatusCode, body)
	}
	if body != src {
		t.Errorf("body %q, want the input back from the fake", body)
	}
}

func TestHostJS(t *testing.T) {
	srv := newTestServer(t, options{})
	resp, err := http.Get(srv.URL + "/api/host.js")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") {
		t.Errorf("Content-Type %q, want text/javascript", resp.Header.Get("Content-Type"))
	}
	if len(body) == 0 || !strings.Contains(string(body), "export") {
		t.Errorf("host.js is %d bytes and not a module", len(body))
	}
	if o := resp.Header.Get("Access-Control-Allow-Origin"); o != "*" {
		t.Errorf("Access-Control-Allow-Origin %q, want *", o)
	}
}

func TestPreflightAndHealth(t *testing.T) {
	srv := newTestServer(t, options{})
	req, _ := http.NewRequest(http.MethodOptions, srv.URL+"/api/compile", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("preflight: status %d, want 204", resp.StatusCode)
	}
	if m := resp.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(m, "POST") {
		t.Errorf("preflight: Access-Control-Allow-Methods %q", m)
	}
	if h := resp.Header.Get("Access-Control-Allow-Headers"); !strings.Contains(h, "Content-Type") {
		t.Errorf("preflight: Access-Control-Allow-Headers %q", h)
	}
	resp, err = http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok\n" {
		t.Errorf("health: status %d, body %q", resp.StatusCode, body)
	}
}

// TestRevision: /api/revision states the commit the updater recorded,
// read at each request, with the commit of a build that failed beside
// it; a service with no such file answers 404, and so does a file that
// holds something else than a commit.
func TestRevision(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, options{Revision: filepath.Join(dir, "REVISION")})
	get := func() (int, string) {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/revision")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(body))
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code, _ := get(); code != http.StatusNotFound {
		t.Errorf("no file: status %d, want 404", code)
	}
	write("REVISION", "<script>\n")
	if code, body := get(); code != http.StatusNotFound || strings.Contains(body, "script") {
		t.Errorf("not a commit: status %d, body %q", code, body)
	}
	const a, b = "25b48fb4c0ffee0000000000000000000000beef", "0123456789abcdef0123456789abcdef01234567"
	write("REVISION", a+"\n")
	if code, body := get(); code != http.StatusOK || body != `{"revision":"`+a+`"}` {
		t.Errorf("revision: status %d, body %q", code, body)
	}
	write("FAILED", b+"\n")
	if code, body := get(); code != http.StatusOK || body != `{"revision":"`+a+`","failed":"`+b+`"}` {
		t.Errorf("revision and failed: status %d, body %q", code, body)
	}
}

// TestHealthDisk: a service the updater installed says, after "ok",
// what is free on the disk that holds its REVISION, and the commit of
// deploy/ that setup.sh recorded in DEPLOY; without a DEPLOY, or with
// one that holds something else than a commit, it says no deploy line.
func TestHealthDisk(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, options{Revision: filepath.Join(dir, "REVISION")})
	get := func() string {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/health")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), "ok\n") {
			t.Fatalf("health: status %d, body %q", resp.StatusCode, body)
		}
		return string(body)
	}
	body := get()
	if _, ok := freeMiB(dir); ok && !regexp.MustCompile(`(?m)^free_mib [0-9]+$`).MatchString(body) {
		t.Errorf("no free_mib line: %q", body)
	}
	if strings.Contains(body, "deploy") {
		t.Errorf("a deploy line with no DEPLOY: %q", body)
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "DEPLOY"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("<b>\n")
	if body := get(); strings.Contains(body, "deploy") {
		t.Errorf("a deploy line from a DEPLOY that is no commit: %q", body)
	}
	const c = "6b09f13b47dea39a768b56c72f79b5da5b9de827"
	write(c + "\n")
	if body := get(); !strings.Contains(body, "\ndeploy "+c+"\n") {
		t.Errorf("no deploy line: %q", body)
	}
}

// TestHealthSelfUpdate: the updater's self-update, the commit setup.sh
// last ran from (SETUP), its log of the disk and its weekly count are
// stated, each only when its file says
// something well formed.
func TestHealthSelfUpdate(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, options{Revision: filepath.Join(dir, "REVISION")})
	get := func() string {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/health")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, word := range []string{"deploy_failed", "deploy_pinned", "free_mib_day_ago", "disk_report", "setup"} {
		if body := get(); strings.Contains(body, word) {
			t.Errorf("%s with no file: %q", word, body)
		}
	}
	const c = "6b09f13b47dea39a768b56c72f79b5da5b9de827"
	write("SELFUPDATE_FAILED", c+"\n")
	write("SETUP", c+"\n")
	write("PIN", "")
	write("DISKREPORT", "old_kernels 2 var_log_mib 310\n")
	now := time.Now().Unix()
	write("DISKLOG", fmt.Sprintf("%d 4100\n%d 3900\n%d 3500\n", now-30*3600, now-24*3600, now-3600))
	body := get()
	for _, want := range []string{"\ndeploy_failed " + c + "\n", "\nsetup " + c + "\n", "\ndeploy_pinned\n", "\nfree_mib_day_ago 3900\n",
		"\ndisk_report old_kernels 2 var_log_mib 310\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %q", strings.TrimSpace(want), body)
		}
	}
	write("DISKREPORT", "<b>\n")
	write("DISKLOG", fmt.Sprintf("%d 4100\n%d 3500\n", now-48*3600, now-3600))
	if body := get(); strings.Contains(body, "disk_report") || strings.Contains(body, "free_mib_day_ago") {
		t.Errorf("a malformed report or a log with no line of a day ago is stated: %q", body)
	}
}

// TestHealthCommits: /api/health states the service's commit and its
// compiler's when each is a commit, and says nothing of one that is not
// (a build from a checkout, a compiler that cannot say); and the
// compiler's is read from `deox version`.
func TestHealthCommits(t *testing.T) {
	const a, b = "25b48fb4c0ffee0000000000000000000000beef", "0123456789abcdef0123456789abcdef01234567"
	dir := t.TempDir()
	health := func(o options) string {
		t.Helper()
		o.Revision = filepath.Join(dir, "REVISION")
		srv := newTestServer(t, o)
		resp, err := http.Get(srv.URL + "/api/health")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	body := health(options{Commit: a, CompilerCommit: b})
	if !strings.Contains(body, "\ncommit "+a+"\n") || !strings.Contains(body, "\ncompiler_commit "+b+"\n") {
		t.Errorf("no commits: %q", body)
	}
	if body := health(options{Commit: "unknown", CompilerCommit: "<b>"}); strings.Contains(body, "commit") {
		t.Errorf("a commit stated that is none: %q", body)
	}
	deox := filepath.Join(t.TempDir(), "deox")
	script := "#!/bin/sh\nprintf 'deox devel\\ncommit: " + b + "\\nbuilt: unknown\\n'\n"
	if err := os.WriteFile(deox, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := compilerCommit(deox); got != b {
		t.Errorf("compilerCommit: %q, want %s", got, b)
	}
	if got := compilerCommit(filepath.Join(t.TempDir(), "none")); got != "" {
		t.Errorf("compilerCommit of no compiler: %q", got)
	}
}

func TestHtdocs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<p>site</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, options{Htdocs: dir})
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "<p>site</p>" {
		t.Errorf("static: status %d, body %q", resp.StatusCode, body)
	}
}

// postTest posts an exercise's files to /api/test as the page does.
func postTest(t *testing.T, srv *httptest.Server, files map[string]string) (*http.Response, string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"files": files})
	if err != nil {
		t.Fatal(err)
	}
	return post(t, srv, "/api/test", string(body))
}

func TestTest(t *testing.T) {
	srv := newTestServer(t, options{})
	files := map[string]string{"greet.dx": "fn greet() {}\n", "greet_test.dx": "@test fn greets() {}\n"}
	resp, body := postTest(t, srv, files)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, body %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/wasm" {
		t.Errorf("Content-Type %q, want application/wasm", ct)
	}
	if body != "greet.dx greet_test.dx " {
		t.Errorf("body %q, want the module of both files", body)
	}
	if c := resp.Header.Get("X-Cache"); c != "miss" {
		t.Errorf("X-Cache %q on a first build, want miss", c)
	}
	if resp, _ := postTest(t, srv, files); resp.Header.Get("X-Cache") != "hit" {
		t.Errorf("X-Cache %q on the same files, want hit", resp.Header.Get("X-Cache"))
	}
	// A change to either file, or the same text under another name, is
	// another module; a program of /api/compile is never one of these.
	for _, other := range []map[string]string{
		{"greet.dx": "fn greet() { 1 }\n", "greet_test.dx": files["greet_test.dx"]},
		{"greet.dx": files["greet.dx"], "greet_test.dx": "@test fn greets() { 1 }\n"},
		{"hello.dx": files["greet.dx"], "greet_test.dx": files["greet_test.dx"]},
	} {
		if resp, body := postTest(t, srv, other); resp.StatusCode != http.StatusOK || resp.Header.Get("X-Cache") != "miss" {
			t.Errorf("changed files %v: status %d, X-Cache %q, body %q", other, resp.StatusCode, resp.Header.Get("X-Cache"), body)
		}
	}
}

func TestTestError(t *testing.T) {
	srv := newTestServer(t, options{})
	resp, body := postTest(t, srv, map[string]string{"greet.dx": "BAD\n", "greet_test.dx": "@test fn greets() {}\n"})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422; body %q", resp.StatusCode, body)
	}
	// The compiler names the file by its whole path; the page is told
	// the file's name alone.
	if body != "greet.dx:1:1: bad exercise\n" {
		t.Errorf("body %q, want the compiler's diagnostic with the file's name alone", body)
	}
}

func TestTestRefused(t *testing.T) {
	srv := newTestServer(t, options{MaxSource: 256})
	many := map[string]string{"x_test.dx": ""}
	for i := 0; i < maxFiles; i++ {
		many[fmt.Sprintf("f%d.dx", i)] = ""
	}
	for _, c := range []struct {
		body   string
		status int
		says   string
	}{
		{"not json", http.StatusBadRequest, "not JSON"},
		{`{"files": {}}`, http.StatusBadRequest, "1 to 8 files"},
		{`{"files": {"greet.dx": "fn greet() {}"}}`, http.StatusBadRequest, "has none"},
		{`{"files": {"../greet.dx": "", "greet_test.dx": ""}}`, http.StatusBadRequest, "not a file name"},
		{`{"files": {"Greet.dx": "", "greet_test.dx": ""}}`, http.StatusBadRequest, "not a file name"},
		{`{"files": {"greet.txt": "", "greet_test.dx": ""}}`, http.StatusBadRequest, "not a file name"},
		{func() string { b, _ := json.Marshal(map[string]any{"files": many}); return string(b) }(), http.StatusBadRequest, "1 to 8 files"},
		{`{"files": {"greet_test.dx": "` + strings.Repeat("x", 300) + `"}}`, http.StatusRequestEntityTooLarge, "larger than"},
	} {
		resp, body := post(t, srv, "/api/test", c.body)
		if resp.StatusCode != c.status || !strings.Contains(body, c.says) {
			t.Errorf("%.60s: status %d, body %q; want %d saying %q", c.body, resp.StatusCode, body, c.status, c.says)
		}
	}
}

func TestTestTimeout(t *testing.T) {
	srv := newTestServer(t, options{Timeout: 200 * time.Millisecond})
	start := time.Now()
	resp, body := postTest(t, srv, map[string]string{"greet.dx": "SLOW\n", "greet_test.dx": ""})
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("status %d, want 504; body %q", resp.StatusCode, body)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the timeout took %s to answer", d)
	}
}

// TestTestsJS checks that the page's test runner is served, and the host
// it imports beside it.
func TestTestsJS(t *testing.T) {
	srv := newTestServer(t, options{})
	for path, want := range map[string]string{
		"/api/deox_test.js": `from "./deox_host.js"`,
		"/api/deox_host.js": "export async function run(",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") || !strings.Contains(string(body), want) {
			t.Errorf("%s: status %d, Content-Type %q, holds %q: %v", path, resp.StatusCode, resp.Header.Get("Content-Type"), want, strings.Contains(string(body), want))
		}
	}
}

// TestWarm: the page programs under -warm are built in the background
// once the first build has ended, kept in the cache past what evicts
// a visitor's entries, keyed as the page's JSON body of the same files,
// built again when their files change; what cannot be read or built is
// counted and the service goes on.
func TestWarm(t *testing.T) {
	dir := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("web/page.dx", "// PAGE\n")
	write("web/page_wasi.dx", "fn main() {}\n")
	write("web/page_test.dx", "BADPKG: a test, which the warm-up leaves out\n")
	write("broken/page.dx", "BADPKG\n")
	write("notes.txt", "not a program\n")
	// A link among a program's files: the program is refused whole.
	write("linked/page.dx", "// PAGE\n")
	if err := os.Symlink(filepath.Join(dir, "web", "page_wasi.dx"), filepath.Join(dir, "linked", "page_wasi.dx")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "web"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, options{StdJS: pageStd, Warm: dir, WarmAfter: time.Hour, WarmEvery: 100 * time.Millisecond, Cache: 1,
		Revision: filepath.Join(t.TempDir(), "REVISION")})
	health := func() string {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/health")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	waitFor := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !strings.Contains(health(), want); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("health never said %q: %q", want, health())
			}
		}
	}
	// Nothing before the first build ends, which after a deploy is the
	// updater's check: the warm-up must not hold the slot it waits on.
	time.Sleep(300 * time.Millisecond)
	if body := health(); !strings.Contains(body, "\nwarmed 0\nwarm_failed 0\n") {
		t.Fatalf("the warm-up started before the first build: %q", body)
	}
	post(t, srv, "/api/compile", "fn main() {}\n")
	waitFor("\nwarmed 1\n")
	if body := health(); strings.Contains(body, "\nwarm_failed 0\n") || strings.Contains(body, "\nwarm_failed 1\n") {
		t.Errorf("the broken program and the one with a link were not both counted: %q", body)
	}
	page := `{"files": {"page.dx": "// PAGE\n", "page_wasi.dx": "fn main() {}\n"}}`
	// Two visitor builds go through a cache of one entry; the warmed
	// program stays.
	post(t, srv, "/api/compile", "fn main() { 1 }\n")
	post(t, srv, "/api/compile", "fn main() { 2 }\n")
	resp, body := postJSON(t, srv, "/api/compile", page)
	if resp.Header.Get("X-Cache") != "hit" || body != "fake wasm" || resp.Header.Get("X-Deox-JS") != pageJSHeader {
		t.Errorf("the warmed program: X-Cache %q, body %q, X-Deox-JS %q", resp.Header.Get("X-Cache"), body, resp.Header.Get("X-Deox-JS"))
	}
	// Its file changes, as a commit that moves only examples/ changes
	// it: the next pass builds it again, and the old entry goes.
	write("web/page_wasi.dx", "fn main() { 3 }\n")
	waitFor("\nwarmed 2\n")
	resp, _ = postJSON(t, srv, "/api/compile", `{"files": {"page.dx": "// PAGE\n", "page_wasi.dx": "fn main() { 3 }\n"}}`)
	if resp.Header.Get("X-Cache") != "hit" {
		t.Errorf("the changed program: X-Cache %q", resp.Header.Get("X-Cache"))
	}
	resp, _ = postJSON(t, srv, "/api/compile", page)
	if resp.Header.Get("X-Cache") != "miss" {
		t.Errorf("the program as it was: X-Cache %q, after its files changed", resp.Header.Get("X-Cache"))
	}
}

// TestWarmAfter: with no build to wait for, the warm-up starts after
// WarmAfter all the same; a warm directory that is not there is
// counted, and the service serves.
func TestWarmAfter(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "page.dx"), []byte("// PAGE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ warm, want string }{{dir, "\nwarmed 1\n"}, {filepath.Join(dir, "missing"), "\nwarm_failed 1\n"}} {
		srv := newTestServer(t, options{StdJS: pageStd, Warm: c.warm, WarmAfter: 50 * time.Millisecond, WarmEvery: time.Hour,
			Revision: filepath.Join(t.TempDir(), "REVISION")})
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			resp, err := http.Get(srv.URL + "/api/health")
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if strings.Contains(string(body), c.want) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: health never said %q: %q", c.warm, c.want, body)
			}
		}
	}
}
