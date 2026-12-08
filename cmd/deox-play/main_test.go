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
)

// fakeDeox stands in for the compiler: `web -o DIR main.dx` fails on a
// program that says BAD, sleeps on one that says SLOW, and otherwise
// writes a module of known bytes; `web -test -o DIR ex` does the same
// over the package's files and writes the names it was given as its
// module; `fmt -` echoes its input. Enough to drive every answer the
// service gives without a toolchain.
const fakeDeox = `#!/bin/sh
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
	src=$(cat "$4")
	case "$src" in *SLOW*) sleep 10 ;; esac
	case "$src" in *BAD*) echo "main.dx:1:1: bad program" >&2; exit 1 ;; esac
	mkdir -p "$3" && printf 'fake wasm' > "$3/app.wasm"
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

// TestHealthSelfUpdate: the updater's self-update, its log of the
// disk and its weekly count are stated, each only when its file says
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
	for _, word := range []string{"deploy_failed", "deploy_pinned", "free_mib_day_ago", "disk_report"} {
		if body := get(); strings.Contains(body, word) {
			t.Errorf("%s with no file: %q", word, body)
		}
	}
	const c = "6b09f13b47dea39a768b56c72f79b5da5b9de827"
	write("SELFUPDATE_FAILED", c+"\n")
	write("PIN", "")
	write("DISKREPORT", "old_kernels 2 var_log_mib 310\n")
	now := time.Now().Unix()
	write("DISKLOG", fmt.Sprintf("%d 4100\n%d 3900\n%d 3500\n", now-30*3600, now-24*3600, now-3600))
	body := get()
	for _, want := range []string{"\ndeploy_failed " + c + "\n", "\ndeploy_pinned\n", "\nfree_mib_day_ago 3900\n",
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
