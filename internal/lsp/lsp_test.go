package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/poolpOrg/deox"
	"github.com/poolpOrg/deox/internal/format"
)

// The tests drive a server in this process through a pair of pipes, as
// an editor would through its standard streams: scripted sessions of
// frames in, frames out.

const timeout = 20 * time.Second

// reply is a message from the server.
type reply struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type client struct {
	t      *testing.T
	in     *io.PipeWriter // the server's input
	msgs   chan reply
	done   chan error
	log    *bytes.Buffer
	nextID int
	held   []reply // notifications read while waiting for something else
	srv    *Server
}

func stdRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// start runs a server and returns the client end. The server's log is
// kept and shown when the test fails.
func start(t *testing.T, std string) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &client{t: t, in: inW, msgs: make(chan reply, 64), done: make(chan error, 1), log: &bytes.Buffer{}}
	srv := New(Options{StdRoot: std, Debounce: 5 * time.Millisecond, Log: c.log})
	c.srv = srv
	go func() {
		err := srv.Run(inR, outW)
		outW.Close()
		c.done <- err
	}()
	go func() {
		defer close(c.msgs)
		rd := newConn(outR, io.Discard)
		for {
			body, err := rd.read()
			if err != nil {
				if err != io.EOF {
					t.Errorf("the server wrote something that is not a frame: %v", err)
				}
				// Keep the server from blocking on a write nobody reads.
				io.Copy(io.Discard, outR)
				return
			}
			var r reply
			if err := json.Unmarshal(body, &r); err != nil {
				t.Errorf("the server wrote a frame that is not JSON: %v: %s", err, body)
				continue
			}
			c.msgs <- r
		}
	}()
	t.Cleanup(func() {
		inW.Close()
		if t.Failed() && c.log.Len() > 0 {
			t.Logf("server log:\n%s", c.log)
		}
	})
	return c
}

// raw writes bytes to the server as they are.
func (c *client) raw(b []byte) {
	c.t.Helper()
	if _, err := c.in.Write(b); err != nil {
		c.t.Fatalf("writing to the server: %v", err)
	}
}

func (c *client) send(v any) {
	c.t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		c.t.Fatal(err)
	}
	c.raw([]byte(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)))
}

func (c *client) notify(method string, params any) {
	c.t.Helper()
	c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// next reads the next message from the server.
func (c *client) next() reply {
	c.t.Helper()
	select {
	case r, ok := <-c.msgs:
		if !ok {
			c.t.Fatal("the server closed its output")
		}
		return r
	case <-time.After(timeout):
		c.t.Fatal("timed out waiting for the server")
	}
	return reply{}
}

// response reads up to the next response, keeping notifications.
func (c *client) response() reply {
	c.t.Helper()
	for {
		r := c.next()
		if r.Method == "" {
			return r
		}
		c.held = append(c.held, r)
	}
}

// call sends a request and decodes its result; it returns the error the
// server answered with, if any.
func (c *client) call(method string, params, result any) *rpcError {
	c.t.Helper()
	c.nextID++
	id := c.nextID
	c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	r := c.response()
	if string(r.ID) != fmt.Sprint(id) {
		c.t.Fatalf("%s: response id %s, want %d", method, r.ID, id)
	}
	if r.Error != nil {
		return r.Error
	}
	if len(r.Result) == 0 {
		c.t.Fatalf("%s: a response with neither result nor error", method)
	}
	if result != nil {
		if err := json.Unmarshal(r.Result, result); err != nil {
			c.t.Fatalf("%s: result %s: %v", method, r.Result, err)
		}
	}
	return nil
}

// must is call for a request that has to succeed.
func (c *client) must(method string, params, result any) {
	c.t.Helper()
	if err := c.call(method, params, result); err != nil {
		c.t.Fatalf("%s: %v", method, err)
	}
}

// diagnostics waits for the next diagnostics published for a path.
func (c *client) diagnostics(path string) []Diagnostic {
	c.t.Helper()
	match := func(r reply) ([]Diagnostic, bool) {
		if r.Method != "textDocument/publishDiagnostics" {
			return nil, false
		}
		var p PublishDiagnosticsParams
		if err := json.Unmarshal(r.Params, &p); err != nil {
			c.t.Fatalf("publishDiagnostics params: %v", err)
		}
		if p.URI != uriOf(path) {
			return nil, false
		}
		if p.Diagnostics == nil {
			c.t.Fatalf("publishDiagnostics for %s has no diagnostics array", path)
		}
		return p.Diagnostics, true
	}
	for i, r := range c.held {
		if ds, ok := match(r); ok {
			c.held = append(c.held[:i], c.held[i+1:]...)
			return ds
		}
	}
	for {
		r := c.next()
		if ds, ok := match(r); ok {
			return ds
		}
		c.held = append(c.held, r)
	}
}

func (c *client) initialize() map[string]any {
	c.t.Helper()
	var res struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	c.must("initialize", map[string]any{"processId": nil, "rootUri": nil, "capabilities": map[string]any{}}, &res)
	c.notify("initialized", map[string]any{})
	return res.Capabilities
}

// finish shuts the server down and checks it leaves cleanly.
func (c *client) finish() {
	c.t.Helper()
	c.must("shutdown", nil, nil)
	c.notify("exit", nil)
	select {
	case err := <-c.done:
		if err != nil {
			c.t.Fatalf("Run returned %v after shutdown and exit", err)
		}
	case <-time.After(timeout):
		c.t.Fatal("the server did not exit")
	}
}

func (c *client) open(path, text string) {
	c.t.Helper()
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uriOf(path), "languageId": "deox", "version": 1, "text": text}})
}

func (c *client) change(path string, version int, text string) {
	c.t.Helper()
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uriOf(path), "version": version},
		"contentChanges": []any{map[string]any{"text": text}},
	})
}

// at is the protocol position of the n-th (from zero) marker in text,
// plus delta characters, computed apart from the server's own
// conversion: lines by counting, columns with unicode/utf16.
func at(t *testing.T, text, marker string, n, delta int) Position {
	t.Helper()
	off := -1
	for i := 0; i <= n; i++ {
		j := strings.Index(text[off+1:], marker)
		if j < 0 {
			t.Fatalf("marker %q #%d not in text", marker, n)
		}
		off += 1 + j
	}
	line := strings.Count(text[:off], "\n")
	start := strings.LastIndex(text[:off], "\n") + 1
	return Position{Line: line, Character: len(utf16.Encode([]rune(text[start:off]))) + delta}
}

func where(path string, pos Position) map[string]any {
	return map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "position": pos}
}

// write puts files under a fresh directory and returns it.
func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLifecycle(t *testing.T) {
	c := start(t, stdRoot(t))
	if err := c.call("textDocument/hover", where("/nowhere.dx", Position{}), nil); err == nil || err.Code != codeNotInitialized {
		t.Fatalf("a request before initialize: got %v, want code %d", err, codeNotInitialized)
	}
	caps := c.initialize()
	// What is advertised is what is implemented, and nothing else.
	var got []string
	for k := range caps {
		got = append(got, k)
	}
	sort.Strings(got)
	want := "codeActionProvider completionProvider definitionProvider documentFormattingProvider documentHighlightProvider documentRangeFormattingProvider documentSymbolProvider foldingRangeProvider hoverProvider inlayHintProvider positionEncoding referencesProvider renameProvider semanticTokensProvider signatureHelpProvider textDocumentSync typeDefinitionProvider workspace workspaceSymbolProvider"
	if strings.Join(got, " ") != want {
		t.Errorf("capabilities %v, want %s", got, want)
	}
	sync, _ := caps["textDocumentSync"].(map[string]any)
	if sync["change"] != float64(1) || sync["openClose"] != true {
		t.Errorf("textDocumentSync %v, want full documents with open and close", sync)
	}
	if err := c.call("initialize", map[string]any{}, nil); err == nil || err.Code != codeInvalidRequest {
		t.Errorf("a second initialize: got %v, want code %d", err, codeInvalidRequest)
	}
	if err := c.call("textDocument/prepareCallHierarchy", map[string]any{}, nil); err == nil || err.Code != codeMethodNotFound {
		t.Errorf("an unimplemented method: got %v, want code %d", err, codeMethodNotFound)
	}
	c.notify("$/setTrace", map[string]any{"value": "off"}) // ignored, not answered
	var null any = "unset"
	c.must("shutdown", nil, &null)
	if null != nil {
		t.Errorf("shutdown result %v, want null", null)
	}
	if err := c.call("textDocument/hover", where("/nowhere.dx", Position{}), nil); err == nil || err.Code != codeInvalidRequest {
		t.Errorf("a request after shutdown: got %v, want code %d", err, codeInvalidRequest)
	}
	c.notify("exit", nil)
	if err := <-c.done; err != nil {
		t.Errorf("Run returned %v after shutdown and exit", err)
	}
}

func TestExitWithoutShutdown(t *testing.T) {
	c := start(t, stdRoot(t))
	c.initialize()
	c.notify("exit", nil)
	if err := <-c.done; !errors.Is(err, ErrNoShutdown) {
		t.Errorf("Run returned %v, want ErrNoShutdown", err)
	}
	c = start(t, stdRoot(t))
	c.initialize()
	c.in.Close()
	if err := <-c.done; !errors.Is(err, ErrNoShutdown) {
		t.Errorf("Run returned %v at end of input, want ErrNoShutdown", err)
	}
}

// The line with the error carries a two-byte and a four-byte character
// before it: 28 bytes precede `nope`, which are 25 UTF-16 code units.
const broken = "fn main() {\n    let s = \"é𝄞\"; println(nope)\n    println(s)\n}\n"
const fixed = "fn main() {\n    let s = \"é𝄞\"; println(\"ok\")\n    println(s)\n}\n"

func TestDiagnostics(t *testing.T) {
	dir := write(t, map[string]string{"main.dx": broken})
	path := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()

	c.open(path, broken)
	ds := c.diagnostics(path)
	if len(ds) != 1 {
		t.Fatalf("diagnostics %+v, want one", ds)
	}
	want := Range{Start: Position{Line: 1, Character: 27}, End: Position{Line: 1, Character: 31}}
	if ds[0].Range != want {
		t.Errorf("range %+v, want %+v: columns are UTF-16 code units", ds[0].Range, want)
	}
	if ds[0].Message != "undefined: nope" || ds[0].Severity != 1 {
		t.Errorf("diagnostic %+v, want the checker's message as an error", ds[0])
	}
	if want.Start != at(t, broken, "nope", 0, 0) {
		t.Fatalf("the test's own arithmetic is off: %+v", at(t, broken, "nope", 0, 0))
	}

	// Fixed in the buffer, not on disk: the buffer is what is checked.
	c.change(path, 2, fixed)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Errorf("diagnostics after the fix %+v, want none", ds)
	}
	if disk, _ := os.ReadFile(path); string(disk) != broken {
		t.Fatal("the file on disk changed")
	}

	// A syntax error is reported where the parser found it.
	c.change(path, 3, "fn main() {\n    let = 1\n}\n")
	ds = c.diagnostics(path)
	if len(ds) != 1 || ds[0].Range.Start != (Position{Line: 1, Character: 8}) {
		t.Errorf("diagnostics for a syntax error %+v, want one at 1:8", ds)
	}

	// A warning is a diagnostic of its own severity.
	lint := "import \"os/process\"\n\nfn main() -> Result[(), Error] {\n    let x = \"ls\"\n    process.command(\"sh -c {x}\").run()?\n    return Ok\n}\n"
	c.change(path, 4, lint)
	ds = c.diagnostics(path)
	if len(ds) != 1 || ds[0].Severity != 2 || ds[0].Range.Start != at(t, lint, "{x}", 0, 0) || !strings.Contains(ds[0].Message, "process.quote(x)") {
		t.Errorf("diagnostics for a shell within %+v, want one warning at {x}", ds)
	}
	c.finish()
}

// TestConcurrentSessions runs several servers at once in one process,
// each checking as its buffer changes: no lock is shared between
// sessions, so the checker itself must allow it. Run it under -race.
func TestConcurrentSessions(t *testing.T) {
	std := stdRoot(t)
	for i := 0; i < 4; i++ {
		t.Run(fmt.Sprintf("session%d", i), func(t *testing.T) {
			t.Parallel()
			dir := write(t, map[string]string{"main.dx": broken})
			path := filepath.Join(dir, "main.dx")
			c := start(t, std)
			c.initialize()
			c.open(path, broken)
			for version := 2; version < 8; version += 2 {
				if ds := c.diagnostics(path); len(ds) != 1 || ds[0].Message != "undefined: nope" {
					t.Fatalf("diagnostics %+v, want undefined: nope", ds)
				}
				c.change(path, version, fixed)
				if ds := c.diagnostics(path); len(ds) != 0 {
					t.Fatalf("diagnostics after the fix %+v, want none", ds)
				}
				c.change(path, version+1, broken)
			}
			c.finish()
		})
	}
}

// TestPackageDiagnostics checks that a package is checked as a whole
// from the buffers: an unsaved change to one file is an error in
// another, which is cleared when the change is undone.
func TestPackageDiagnostics(t *testing.T) {
	util := "fn helper() -> int {\n    return 1\n}\n"
	main := "fn main() {\n    println(f\"{helper()}\")\n}\n"
	dir := write(t, map[string]string{"main.dx": main, "util.dx": util})
	mainPath, utilPath := filepath.Join(dir, "main.dx"), filepath.Join(dir, "util.dx")
	c := start(t, stdRoot(t))
	c.initialize()

	c.open(utilPath, util)
	if ds := c.diagnostics(utilPath); len(ds) != 0 {
		t.Fatalf("diagnostics for a clean package %+v", ds)
	}
	renamed := strings.Replace(util, "helper", "helper2", 1)
	c.change(utilPath, 2, renamed)
	ds := c.diagnostics(mainPath) // not open: reported all the same
	if len(ds) != 1 || ds[0].Message != "undefined: helper" || ds[0].Range.Start != at(t, main, "helper", 0, 0) {
		t.Fatalf("diagnostics for main.dx %+v, want undefined: helper at its use", ds)
	}
	c.change(utilPath, 3, util)
	if ds := c.diagnostics(mainPath); len(ds) != 0 {
		t.Errorf("diagnostics for main.dx after the undo %+v, want none", ds)
	}

	// A file that exists only in the editor belongs to the package.
	extra := filepath.Join(dir, "extra.dx")
	c.open(extra, "fn extra() -> int {\n    return helper() + missing\n}\n")
	ds = c.diagnostics(extra)
	if len(ds) != 1 || ds[0].Message != "undefined: missing" {
		t.Errorf("diagnostics for an unsaved new file %+v, want undefined: missing", ds)
	}
	c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uriOf(extra)}})
	if ds := c.diagnostics(extra); len(ds) != 0 {
		t.Errorf("diagnostics for a closed file %+v, want them cleared", ds)
	}
	c.finish()
}

const shapes = `/// A point in the plane.
pub struct Point {
    pub x: f64
    pub y: f64
}

pub enum Shape {
    Circle(r: f64)
    Empty
}

/// The squared norm.
/// Of a point.
fn (p: Point) norm2() -> f64 {
    return p.x * p.x + p.y * p.y
}

/// Twice n.
fn double(n: int) -> int {
    return n * 2
}

/// The point at zero.
pub fn Point.origin() -> Point {
    return Point{ x: 0.0, y: 0.0 }
}
`

const prog = `import "encoding/hex"

fn main() {
    let p = Point{ x: 1.0, y: 2.0 }
    let d = double(21)
    let s = Shape.Circle(r: 2.0)
    let h = hex.encode("é𝄞")
    let pair = (d, "one")
    println(f"é𝄞 {p.norm2()} {d} {h}")
    println(f"{pair.1} {Point.origin().x} {u8.max}")
    match s {
        Circle(r) => println(f"{r}")
        Empty => println("none")
    }
}
`

// session opens the two-file package the feature tests share.
func session(t *testing.T, std string) (c *client, mainPath, shapesPath string) {
	t.Helper()
	dir := write(t, map[string]string{"main.dx": prog, "shapes.dx": shapes})
	mainPath, shapesPath = filepath.Join(dir, "main.dx"), filepath.Join(dir, "shapes.dx")
	c = start(t, std)
	c.initialize()
	c.open(mainPath, prog)
	if ds := c.diagnostics(mainPath); len(ds) != 0 {
		t.Fatalf("the test package does not check: %+v", ds)
	}
	return c, mainPath, shapesPath
}

func TestHover(t *testing.T) {
	c, mainPath, _ := session(t, stdRoot(t))
	hover := func(marker string, n, delta int) (string, Range) {
		t.Helper()
		var h *Hover
		c.must("textDocument/hover", where(mainPath, at(t, prog, marker, n, delta)), &h)
		if h == nil {
			t.Fatalf("no hover at %q #%d", marker, n)
		}
		if h.Contents.Kind != "markdown" || h.Range == nil {
			t.Fatalf("hover %+v, want markdown with a range", h)
		}
		return h.Contents.Value, *h.Range
	}
	for _, tc := range []struct {
		marker   string
		n, delta int
		want     []string
	}{
		{"double", 0, 2, []string{"fn double(n: int) -> int", "Twice n."}},                          // a function: signature and doc
		{"d =", 0, 0, []string{"let d: int"}},                                                       // a local at its declaration
		{"{d}", 0, 1, []string{"let d: int"}},                                                       // and at a use inside an f-string
		{"p.norm2", 0, 0, []string{"let p: Point"}},                                                 // after non-ASCII text on the line
		{"norm2", 0, 0, []string{"fn (p: Point) norm2() -> f64", "The squared norm.\nOf a point."}}, // a method
		{"Point", 0, 0, []string{"pub struct Point {", "pub y: f64", "A point in the plane."}},
		{"x:", 0, 0, []string{"Point.x: f64"}},
		{"Circle(r:", 0, 0, []string{"Shape.Circle(r: f64)"}},
		{"encode", 0, 0, []string{"pub fn encode(s: string) -> string", "Two lowercase hex digits per byte."}},
		{"hex.", 0, 0, []string{`import "encoding/hex"`}},
		{"21", 0, 0, []string{"21: int"}},
		{"r) =>", 0, 0, []string{"let r: f64"}},
		{"pair.1", 0, 5, []string{"(int, string).1: string"}},                              // a tuple's element, by position
		{"origin", 0, 0, []string{"pub fn Point.origin() -> Point", "The point at zero."}}, // a function declared on a type
		{"u8.max", 0, 3, []string{"u8.max: u8"}},                                           // a constant of a numeric type
	} {
		got, _ := hover(tc.marker, tc.n, tc.delta)
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("hover at %q: %q does not contain %q", tc.marker, got, w)
			}
		}
	}
	// The range is the name's, in UTF-16 units: `p` in the f-string
	// follows é and 𝄞.
	_, r := hover("p.norm2", 0, 0)
	start := at(t, prog, "p.norm2", 0, 0)
	if r.Start != start || r.End != (Position{Line: start.Line, Character: start.Character + 1}) {
		t.Errorf("hover range %+v, want one character at %+v", r, start)
	}
	// Nothing under the cursor is null, not an error.
	var h *Hover
	c.must("textDocument/hover", where(mainPath, Position{Line: 1, Character: 0}), &h)
	if h != nil {
		t.Errorf("hover on an empty line: %+v", h)
	}
	c.finish()
}

func TestDefinition(t *testing.T) {
	cache := t.TempDir()
	std, err := deox.StdRoot(cache) // the embedded library, unpacked as the binary does
	if err != nil {
		t.Fatal(err)
	}
	c, mainPath, shapesPath := session(t, std)
	hexPath := filepath.Join(std, "encoding", "hex", "hex.dx")
	hexSrc, err := os.ReadFile(hexPath)
	if err != nil {
		t.Fatalf("the standard library was not unpacked to a real file: %v", err)
	}
	c.open(shapesPath, shapes)
	for _, tc := range []struct {
		what        string
		from        string // file the cursor is in
		marker      string
		n, delta    int
		to, in      string // file and text the definition is in
		toMarker    string
		toN, length int
	}{
		{"a local, from an f-string after non-ASCII text", mainPath, "p.norm2", 0, 0, mainPath, prog, "p =", 0, 1},
		{"a local", mainPath, "match s", 0, 6, mainPath, prog, "s =", 0, 1},
		{"a pattern binding", mainPath, "{r}", 0, 1, mainPath, prog, "r) =>", 0, 1},
		{"a parameter", shapesPath, "n * 2", 0, 0, shapesPath, shapes, "n: int", 0, 1},
		{"a receiver", shapesPath, "p.x", 0, 0, shapesPath, shapes, "p: Point", 0, 1},
		{"a function in another file", mainPath, "double", 0, 0, shapesPath, shapes, "double", 0, 6},
		{"a method", mainPath, "norm2", 0, 0, shapesPath, shapes, "norm2", 0, 5},
		{"a type", mainPath, "Point", 0, 0, shapesPath, shapes, "Point", 0, 5},
		{"a type in a signature", shapesPath, "Point) norm2", 0, 0, shapesPath, shapes, "Point", 0, 5},
		{"a field in a literal", mainPath, "x: 1.0", 0, 0, shapesPath, shapes, "x: f64", 0, 1},
		{"a field read", shapesPath, "p.y", 0, 2, shapesPath, shapes, "y: f64", 0, 1},
		{"an enum", mainPath, "Shape", 0, 0, shapesPath, shapes, "Shape", 0, 5},
		{"a variant constructed", mainPath, "Circle", 0, 0, shapesPath, shapes, "Circle", 0, 6},
		{"a variant in a pattern", mainPath, "Circle", 1, 0, shapesPath, shapes, "Circle", 0, 6},
		{"a bare variant in a pattern", mainPath, "Empty", 0, 0, shapesPath, shapes, "Empty", 0, 5},
		{"a function of the standard library", mainPath, "encode", 0, 0, hexPath, string(hexSrc), "encode(s:", 0, 6},
	} {
		src := prog
		if tc.from == shapesPath {
			src = shapes
		}
		var loc *Location
		c.must("textDocument/definition", where(tc.from, at(t, src, tc.marker, tc.n, tc.delta)), &loc)
		if loc == nil {
			t.Errorf("%s: no definition", tc.what)
			continue
		}
		start := at(t, tc.in, tc.toMarker, tc.toN, 0)
		want := Location{URI: uriOf(tc.to), Range: Range{Start: start, End: Position{Line: start.Line, Character: start.Character + tc.length}}}
		if *loc != want {
			t.Errorf("%s: definition %+v, want %+v", tc.what, *loc, want)
		}
	}
	// A builtin has no place to go to.
	var loc *Location
	c.must("textDocument/definition", where(mainPath, at(t, prog, "print", 0, 0)), &loc)
	if loc == nil || !strings.HasSuffix(loc.URI, "/prelude/prelude.dx") {
		t.Errorf("definition of print %+v, want its declaration in the prelude", loc)
	}
	c.must("textDocument/definition", where(mainPath, at(t, prog, "fn main", 0, 0)), &loc)
	if loc != nil {
		t.Errorf("definition of a keyword %+v, want null", loc)
	}
	c.finish()
}

func TestReferences(t *testing.T) {
	c, mainPath, shapesPath := session(t, stdRoot(t))
	c.open(shapesPath, shapes)
	refs := func(path, src, marker string, n int, decl bool) []Location {
		t.Helper()
		var locs []Location
		p := where(path, at(t, src, marker, n, 0))
		p["context"] = map[string]any{"includeDeclaration": decl}
		c.must("textDocument/references", p, &locs)
		return locs
	}
	one := func(path, src, marker string, n int) Location {
		start := at(t, src, marker, n, 0)
		word := strings.IndexFunc(marker, func(r rune) bool { return !isIdentByte(byte(r)) })
		if word < 0 {
			word = len(marker)
		}
		return Location{URI: uriOf(path), Range: Range{Start: start, End: Position{Line: start.Line, Character: start.Character + word}}}
	}
	same := func(what string, got, want []Location) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s:\n got %+v\nwant %+v", what, got, want)
		}
	}
	// A function, asked from its use: its declaration and its use, in
	// two files.
	same("double, with its declaration", refs(mainPath, prog, "double", 0, true),
		[]Location{one(mainPath, prog, "double", 0), one(shapesPath, shapes, "double", 0)})
	same("double, without", refs(shapesPath, shapes, "double", 0, false),
		[]Location{one(mainPath, prog, "double", 0)})
	// A field: its declaration, the literals, and the reads, one of
	// them of the result of a function declared on the type.
	same("the field x", refs(shapesPath, shapes, "x: f64", 0, true), []Location{
		one(mainPath, prog, "x: 1.0", 0), one(mainPath, prog, "x} {u8", 0),
		one(shapesPath, shapes, "x: f64", 0), one(shapesPath, shapes, "x * p.x", 0), one(shapesPath, shapes, "x +", 0),
		one(shapesPath, shapes, "x: 0.0", 0),
	})
	// A function declared on a type: its declaration and its call.
	same("Point.origin", refs(mainPath, prog, "origin", 0, true),
		[]Location{one(mainPath, prog, "origin", 0), one(shapesPath, shapes, "origin", 0)})
	// A local: the receiver p of norm2 is not main's p.
	same("the receiver p", refs(shapesPath, shapes, "p: Point", 0, false), []Location{
		one(shapesPath, shapes, "p.x", 0), one(shapesPath, shapes, "p.x", 1), one(shapesPath, shapes, "p.y", 0), one(shapesPath, shapes, "p.y", 1),
	})
	c.finish()
}

func TestSymbols(t *testing.T) {
	c, _, shapesPath := session(t, stdRoot(t))
	c.open(shapesPath, shapes)
	var syms []DocumentSymbol
	c.must("textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": uriOf(shapesPath)}}, &syms)
	var got []string
	for _, s := range syms {
		line := fmt.Sprintf("%s/%d", s.Name, s.Kind)
		for _, ch := range s.Children {
			line += fmt.Sprintf(" %s/%d", ch.Name, ch.Kind)
		}
		got = append(got, line)
	}
	want := []string{"Point/23 x/8 y/8", "Shape/10 Circle/22 Empty/22", "Point.norm2/6", "double/12", "Point.origin/12"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("outline:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The struct spans its braces and selects its name.
	pt := syms[0]
	start := at(t, shapes, "Point", 0, 0)
	if pt.SelectionRange.Start != start || pt.Range.Start != at(t, shapes, "pub struct", 0, 0) || pt.Range.End != at(t, shapes, "}", 0, 1) {
		t.Errorf("Point: range %+v, selection %+v", pt.Range, pt.SelectionRange)
	}
	// A function spans its body.
	fn := syms[3]
	if fn.Range.Start != at(t, shapes, "fn double", 0, 0) || fn.Range.End != at(t, shapes, "}", 3, 1) || fn.SelectionRange.Start != at(t, shapes, "double", 0, 0) {
		t.Errorf("double: range %+v, selection %+v", fn.Range, fn.SelectionRange)
	}
	// The outline needs no more than syntax, and survives a broken file.
	c.change(shapesPath, 2, shapes+"fn broken( {\n")
	c.must("textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": uriOf(shapesPath)}}, &syms)
	if len(syms) < 4 {
		t.Errorf("outline of a file with a syntax error has %d symbols, want the four that parse", len(syms))
	}
	c.finish()
}

func TestCompletion(t *testing.T) {
	c, mainPath, _ := session(t, stdRoot(t))
	// complete inserts a line after `let h = ...` and asks at its end.
	complete := func(line string) map[string]CompletionItem {
		t.Helper()
		anchor := "    println(f"
		text := strings.Replace(prog, anchor, line+"\n"+anchor, 1)
		c.change(mainPath, 2, text)
		var list CompletionList
		c.must("textDocument/completion", where(mainPath, at(t, text, line+"\n", 0, len(utf16.Encode([]rune(line))))), &list)
		items := map[string]CompletionItem{}
		for _, it := range list.Items {
			if _, dup := items[it.Label]; dup {
				t.Errorf("%q proposed twice", it.Label)
			}
			items[it.Label] = it
		}
		return items
	}
	check := func(what string, items map[string]CompletionItem, has, hasNot []string) {
		t.Helper()
		for _, name := range has {
			if _, ok := items[name]; !ok {
				t.Errorf("%s: %q is missing from %v", what, name, labels(items))
			}
		}
		for _, name := range hasNot {
			if _, ok := items[name]; ok {
				t.Errorf("%s: %q should not be proposed", what, name)
			}
		}
	}

	items := complete("    hex.")
	check("after a package", items, []string{"encode", "decode", "digit"}, []string{"digits", "main", "p", "print"})
	if it := items["encode"]; it.Kind != itemFunction || !strings.Contains(it.Detail, "string") {
		t.Errorf("encode proposed as %+v, want a function with its signature", it)
	}

	items = complete("    let n = pair.")
	check("after a tuple", items, []string{"0", "1", "copy"}, []string{"2", "x", "len"})
	if it := items["1"]; it.Kind != itemField || it.Detail != "string" {
		t.Errorf("1 proposed as %+v, want a field of type string", it)
	}

	items = complete("    let n = p.")
	check("after a value", items, []string{"x", "y", "norm2", "copy"}, []string{"double", "p", "len"})
	if it := items["x"]; it.Kind != itemField || it.Detail != "f64" {
		t.Errorf("x proposed as %+v, want a field of type f64", it)
	}
	if it := items["norm2"]; it.Kind != itemMethod {
		t.Errorf("norm2 proposed as %+v, want a method", it)
	}

	items = complete("    let n = h.")
	check("after a string", items, []string{"len", "copy"}, []string{"x", "norm2"})

	items = complete("    let n = p.no") // a name half typed
	check("after a value and a prefix", items, []string{"x", "norm2"}, []string{"double"})

	items = complete("    let e = Shape.")
	check("after an enum", items, []string{"Circle", "Empty"}, []string{"x", "double"})

	items = complete("    let o = Point.")
	check("after a type", items, []string{"origin"}, []string{"x", "norm2", "double"})
	if it := items["origin"]; it.Kind != itemFunction || !strings.Contains(it.Detail, "Point") {
		t.Errorf("origin proposed as %+v, want a function with its signature", it)
	}

	items = complete("    let n = do")
	check("in scope", items, []string{"p", "d", "s", "h", "double", "main", "Point", "Shape", "hex", "print", "Some", "int"},
		[]string{"n", "r", "x", "norm2", "encode"})
	if it := items["p"]; it.Kind != itemVariable || it.Detail != "Point" {
		t.Errorf("p proposed as %+v, want a variable of type Point", it)
	}

	// Inside a match arm the arm's binding is in scope; a local declared
	// further down is not.
	text := strings.Replace(prog, `println(f"{r}")`, "{\n            let q = r\n            println(f\"{q}\")\n        }", 1)
	text = strings.Replace(text, "let d = double(21)", "let d = double(21)\n    let early = d", 1)
	c.change(mainPath, 3, text)
	var list CompletionList
	c.must("textDocument/completion", where(mainPath, at(t, text, "= r\n", 0, 3)), &list)
	items = map[string]CompletionItem{}
	for _, it := range list.Items {
		items[it.Label] = it
	}
	check("in a match arm", items, []string{"r", "s", "p", "early"}, []string{"q"})
	c.must("textDocument/completion", where(mainPath, at(t, text, "= d\n", 0, 3)), &list)
	items = map[string]CompletionItem{}
	for _, it := range list.Items {
		items[it.Label] = it
	}
	check("before later locals", items, []string{"p", "d"}, []string{"early", "s", "h", "r"})
	c.finish()
}

func labels(items map[string]CompletionItem) []string {
	var out []string
	for k := range items {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// apply applies one edit to text, with its own position arithmetic.
func apply(t *testing.T, text string, e TextEdit) string {
	t.Helper()
	offset := func(p Position) int {
		lines := strings.SplitAfter(text, "\n")
		off := 0
		for i := 0; i < p.Line; i++ {
			off += len(lines[i])
		}
		units := 0
		for _, r := range lines[p.Line] {
			if units >= p.Character {
				break
			}
			units += len(utf16.Encode([]rune{r}))
			off += len(string(r))
		}
		return off
	}
	return text[:offset(e.Range.Start)] + e.NewText + text[offset(e.Range.End):]
}

func TestFormatting(t *testing.T) {
	// The second function is the one out of style; the first, with
	// non-ASCII text, and the last are left alone.
	messy := "fn first() {\n    println(\"é𝄞\")\n    println(\"a\")\n}\n\nfn second( ) {\nprintln( \"é𝄞\" )\n      println(\"b\")\n}\n\nfn third() {\n    println(\"c\")\n    println(\"d\")\n}\n"
	dir := write(t, map[string]string{"main.dx": messy})
	path := filepath.Join(dir, "main.dx")
	want, err := format.Source(path, []byte(messy))
	if err != nil || string(want) == messy {
		t.Fatalf("the test input is not out of style: %v", err)
	}
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, messy)
	params := map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}, "options": map[string]any{"tabSize": 4, "insertSpaces": true}}
	var edits []TextEdit
	c.must("textDocument/formatting", params, &edits)
	if len(edits) != 1 {
		t.Fatalf("edits %+v, want one", edits)
	}
	if got := apply(t, messy, edits[0]); got != string(want) {
		t.Errorf("the edit gives:\n%s\nwant what deox fmt gives:\n%s", got, want)
	}
	// The edit is the lines that change, not the document.
	if r := edits[0].Range; r.Start != (Position{Line: 5, Character: 0}) || r.End != (Position{Line: 8, Character: 0}) {
		t.Errorf("edit range %+v, want lines 5 to 8", r)
	}
	// Canonical already: nothing to do.
	c.change(path, 2, string(want))
	c.must("textDocument/formatting", params, &edits)
	if edits == nil || len(edits) != 0 {
		t.Errorf("edits for a canonical file %+v, want an empty list", edits)
	}
	// A syntax error: no edit, and no error either.
	c.change(path, 3, "fn second( {\nprintln( \"a\" )\n}\n")
	c.must("textDocument/formatting", params, &edits)
	if edits == nil || len(edits) != 0 {
		t.Errorf("edits for a file with a syntax error %+v, want an empty list", edits)
	}
	c.finish()
}

func TestUnopenedFile(t *testing.T) {
	dir := write(t, map[string]string{"main.dx": fixed})
	path := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	for _, method := range []string{"textDocument/hover", "textDocument/definition", "textDocument/completion", "textDocument/references", "textDocument/documentSymbol", "textDocument/formatting"} {
		err := c.call(method, where(path, Position{}), nil)
		if err == nil || err.Code != codeInvalidParams || !strings.Contains(err.Message, "not open") {
			t.Errorf("%s on a file that is not open: got %v, want an invalid-params error saying so", method, err)
		}
	}
	if err := c.call("textDocument/hover", where("untitled:Untitled-1", Position{}), nil); err == nil || err.Code != codeInvalidParams {
		t.Errorf("hover on a URI that is not a file: got %v", err)
	}
	// A file that is not source is left alone: nothing is published for
	// it and a request about it is answered with null.
	notes := filepath.Join(dir, "notes.txt")
	c.open(notes, "fn main( {")
	var h *Hover
	c.must("textDocument/hover", where(notes, Position{}), &h)
	if h != nil {
		t.Errorf("hover in a text file: %+v, want null", h)
	}
	// Notifications about it are dropped, and the server is still there.
	c.change(path, 2, broken)
	c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}})
	c.open(path, broken)
	if ds := c.diagnostics(path); len(ds) != 1 {
		t.Errorf("diagnostics after opening %+v, want one", ds)
	}
	for _, r := range c.held {
		if strings.Contains(string(r.Params), "notes.txt") {
			t.Errorf("something was published for a text file: %s", r.Params)
		}
	}
	c.finish()
}

func TestBadFrames(t *testing.T) {
	// A body that is not JSON is answered and the session goes on.
	c := start(t, stdRoot(t))
	c.raw([]byte("Content-Length: 3\r\n\r\n{{{"))
	r := c.response()
	if r.Error == nil || r.Error.Code != codeParseError || string(r.ID) != "null" {
		t.Errorf("a body that is not JSON: %+v, want a parse error with a null id", r)
	}
	c.initialize()

	// So does a frame over the limit: it is skipped, not read into memory.
	huge := bytes.Repeat([]byte{' '}, MaxMessageSize+1)
	c.raw([]byte(fmt.Sprintf("Content-Length: %d\r\n\r\n", len(huge))))
	c.raw(huge)
	r = c.response()
	if r.Error == nil || r.Error.Code != codeInvalidRequest || !strings.Contains(r.Error.Message, "limit") {
		t.Errorf("an oversized frame: %+v, want an error naming the limit", r)
	}
	// Extra headers and any case are fine.
	body := `{"jsonrpc":"2.0","id":99,"method":"shutdown"}`
	c.raw([]byte(fmt.Sprintf("Content-Type: application/vscode-jsonrpc; charset=utf-8\r\ncontent-length: %d\r\n\r\n%s", len(body), body)))
	if r = c.response(); string(r.ID) != "99" || r.Error != nil {
		t.Errorf("a request after the oversized frame: %+v", r)
	}
	c.notify("exit", nil)
	if err := <-c.done; err != nil {
		t.Errorf("Run returned %v", err)
	}

	// Headers that make no sense end the session with an error, after
	// saying why.
	for _, bad := range []string{
		"Content-Length: many\r\n\r\n{}",
		"Content-Length: -1\r\n\r\n",
		"Content-Type: text/plain\r\n\r\n{}",
		"no colon here\r\n\r\n",
		"Content-Length: 2\r\n" + strings.Repeat("X-Padding: 1\r\n", 40) + "\r\n{}",
		"X-Long: " + strings.Repeat("x", 3*maxHeaderLine) + "\r\n\r\n",
	} {
		c := start(t, stdRoot(t))
		go c.in.Write([]byte(bad)) // the server may stop reading part way
		r := c.response()
		if r.Error == nil || r.Error.Code != codeParseError {
			t.Errorf("%.30q: %+v, want a parse error", bad, r)
		}
		select {
		case err := <-c.done:
			if err == nil || !strings.Contains(err.Error(), "malformed frame") {
				t.Errorf("%.30q: Run returned %v, want a malformed frame error", bad, err)
			}
		case <-time.After(timeout):
			t.Fatalf("%.30q: the server did not stop", bad)
		}
		c.in.Close()
	}
}

// TestPanicRecovery makes a handler panic: the request is answered with
// an error, the panic is logged, and the next request is served.
func TestPanicRecovery(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var logged bytes.Buffer
	srv := New(Options{StdRoot: stdRoot(t), Log: &logged})
	srv.hook = func(req *request) {
		if req.Method == "textDocument/hover" {
			panic("boom")
		}
	}
	done := make(chan error, 1)
	go func() { done <- srv.Run(inR, outW) }()
	rd := newConn(outR, io.Discard)
	ask := func(id int, method string) reply {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":{}}`, id, method)
		fmt.Fprintf(inW, "Content-Length: %d\r\n\r\n%s", len(body), body)
		raw, err := rd.read()
		if err != nil {
			t.Fatal(err)
		}
		var r reply
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	ask(1, "initialize")
	r := ask(2, "textDocument/hover")
	if r.Error == nil || r.Error.Code != codeInternalError || !strings.Contains(r.Error.Message, "boom") || string(r.ID) != "2" {
		t.Errorf("a panicking handler: %+v, want an internal error for request 2", r)
	}
	if !strings.Contains(logged.String(), "panic in textDocument/hover: boom") || !strings.Contains(logged.String(), "goroutine") {
		t.Errorf("the panic was not logged with its stack: %q", logged.String())
	}
	if r := ask(3, "shutdown"); r.Error != nil || string(r.ID) != "3" {
		t.Errorf("the request after the panic: %+v", r)
	}
	body := `{"jsonrpc":"2.0","method":"exit"}`
	fmt.Fprintf(inW, "Content-Length: %d\r\n\r\n%s", len(body), body)
	if err := <-done; err != nil {
		t.Errorf("Run returned %v", err)
	}
}

// TestOneFilePrograms checks that a directory of independent programs,
// each with its own main, is not taken for one package.
func TestOneFilePrograms(t *testing.T) {
	a := "fn helper() -> int {\n    return 1\n}\n\nfn main() {\n    println(f\"{helper()}\")\n}\n"
	b := "fn helper() -> string {\n    return \"b\"\n}\n\nfn main() {\n    println(helper())\n}\n"
	dir := write(t, map[string]string{"a.dx": a, "b.dx": b})
	path := filepath.Join(dir, "a.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, a)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Errorf("diagnostics %+v: a.dx and b.dx are two programs, not one package declaring main twice", ds)
	}
	var loc *Location
	c.must("textDocument/definition", where(path, at(t, a, "helper", 1, 0)), &loc)
	if loc == nil || loc.URI != uriOf(path) || loc.Range.Start != at(t, a, "helper", 0, 0) {
		t.Errorf("definition of helper %+v, want the one in a.dx", loc)
	}
	c.finish()
}

func TestTextPositions(t *testing.T) {
	src := "a\né𝄞x\r\n\nlast"
	tx := newText([]byte(src))
	for off := 0; off <= len(src); off++ {
		if off > 0 && off < len(src) && !isBoundary(src, off) {
			continue
		}
		p := tx.position(off)
		// Check against an independent count.
		line := strings.Count(src[:off], "\n")
		start := strings.LastIndex(src[:off], "\n") + 1
		want := Position{Line: line, Character: len(utf16.Encode([]rune(src[start:off])))}
		if p != want {
			t.Errorf("position(%d) = %+v, want %+v", off, p, want)
		}
		if src[off:] != "" && src[off] == '\r' || off > 0 && src[off-1] == '\r' {
			continue // the terminator is not a column
		}
		if back := tx.offset(p); back != off {
			t.Errorf("(%+v) as offset = %d, want %d", p, back, off)
		}
	}
	for _, tc := range []struct {
		p    Position
		want int
	}{
		{Position{Line: 1, Character: 2}, 4},   // inside the surrogate pair of 𝄞: before it
		{Position{Line: 1, Character: 3}, 8},   // after it
		{Position{Line: 1, Character: 99}, 9},  // past the end of the line: its end, before \r\n
		{Position{Line: 99, Character: 0}, 16}, // past the last line: the end
		{Position{Line: 2, Character: 5}, 11},  // an empty line
	} {
		if got := tx.offset(tc.p); got != tc.want {
			t.Errorf("(%+v) as offset = %d, want %d", tc.p, got, tc.want)
		}
	}
}

func isBoundary(s string, off int) bool {
	return s[off]&0xC0 != 0x80
}

// TestBrokenFile checks that a syntax error in one function does not
// silence the rest of the file: only the syntax error is reported, and
// the functions that parse still answer.
func TestBrokenFile(t *testing.T) {
	src := "fn half( {\n}\n\nfn double(n: int) -> int {\n    return n * 2\n}\n\nfn main() {\n    let d = double(21)\n    println(f\"{d}\")\n}\n"
	dir := write(t, map[string]string{"main.dx": src})
	path := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	ds := c.diagnostics(path)
	if len(ds) != 1 || ds[0].Range.Start.Line != 0 || !strings.Contains(ds[0].Message, "expected") {
		t.Fatalf("diagnostics %+v, want the syntax error on the first line and nothing else", ds)
	}
	var h *Hover
	c.must("textDocument/hover", where(path, at(t, src, "d =", 0, 0)), &h)
	if h == nil || !strings.Contains(h.Contents.Value, "let d: int") {
		t.Errorf("hover past the syntax error: %+v, want let d: int", h)
	}
	var loc *Location
	c.must("textDocument/definition", where(path, at(t, src, "double", 1, 0)), &loc)
	if loc == nil || loc.Range.Start != at(t, src, "double", 0, 0) {
		t.Errorf("definition past the syntax error: %+v", loc)
	}
	c.finish()
}

// TestHoverKeeps checks that hovering a function says which
// parameters it keeps when its body says so and its declaration does
// not, with the line that keeps each; that a parameter's own hover
// says it too; and that a function that only reads, and a mode that is
// written, are shown as they are.
func TestHoverKeeps(t *testing.T) {
	const src = `struct Conn {
    id: int
}

fn (c: own Conn) drop() => println(f"closed {c.id}")

struct Holder {
    c: Conn
}

fn holds(conn: Conn, n: int) -> Holder {
    println(n)
    return Holder{ c: conn }
}

fn reads(seen: Conn) -> int => seen.id

fn (taken: Conn) held() -> Holder => Holder{ c: taken }

fn main() {
    let a = Conn{ id: 1 }
    println(reads(a))
    let h = holds(a, 2)
    let k = Conn{ id: 3 }.held()
    println(h.c.id + k.c.id)
}
`
	dir := write(t, map[string]string{"main.dx": src})
	path := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("the program does not check: %+v", ds)
	}
	for _, tc := range []struct {
		marker string
		want   string
		not    string
	}{
		{"holds(a", "Keeps `conn` (line 13): the caller's value moves into the call.", "own"},
		{"held()", "Keeps `taken` (line 18): the caller's value moves into the call.", "own"},
		{"reads(a", "", "Keeps"},
		{"conn }", "conn: Conn // parameter, kept (line 13 keeps it)", "own"},
		{"seen.id", "seen: Conn // parameter", "kept"},
		{"c.id}", "c: own Conn // parameter", "kept"},
	} {
		var h *Hover
		c.must("textDocument/hover", where(path, at(t, src, tc.marker, 0, 0)), &h)
		if h == nil {
			t.Fatalf("no hover at %q", tc.marker)
		}
		got := h.Contents.Value
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.not) {
			t.Errorf("hover at %q: %q, want %q and no %q", tc.marker, got, tc.want, tc.not)
		}
	}
	c.finish()
}

// TestHoverAsks checks that hovering a function that is not pub says
// which marker bounds its body asks of its type parameters, with the
// line that asks for each, beside a declaration shown as written, a
// bound its signature asks included; and that a pub function, which
// states its bounds, has nothing added.
func TestHoverAsks(t *testing.T) {
	const src = `fn twice[T](x: T) -> (T, T) => (x, x)

fn both[T](x: T, y: T) -> (T, T) {
    if x == y { return (y, y) }
    return (x, x)
}

pub fn two[T: copyable](x: T) -> (T, T) => twice(x)

fn keys[K, V](m: Map[K, V]) -> int => m.len()

struct Cache[K, V] {
    m: Map[K, V]
}

fn main() {
    println(f"{two(1).0} {both(1, 2).0} {keys([int, int]{})}")
    println(f"{Cache[int, int]{ m: [int, int]{} }.m.len()}")
}
`
	dir := write(t, map[string]string{"main.dx": src})
	path := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("the program does not check: %+v", ds)
	}
	for _, tc := range []struct {
		marker string
		want   string
		not    string
	}{
		{"twice(x)", "Asks `T: copyable` (line 1): read from the body, and a call's type must meet it.", "[T: copyable]"},
		{"both(1", "Asks `T: equatable` (line 4), `T: copyable` (line 4): read from the body", "[T: "},
		{"two(1)", "pub fn two[T: copyable]", "Asks"},
		{"keys([", "Asks `K: hashable` (line 10), `K: equatable` (line 10): read from the declaration", "[K: "},
		// A private type's parameters, asked by its fields (Q3).
		{"Cache[int", "Asks `K: hashable` (line 13), `K: equatable` (line 13): read from its fields, and an instance's type must meet it.", "[K: "},
	} {
		var h *Hover
		c.must("textDocument/hover", where(path, at(t, src, tc.marker, 0, 0)), &h)
		if h == nil {
			t.Fatalf("no hover at %q", tc.marker)
		}
		got := h.Contents.Value
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.not) {
			t.Errorf("hover at %q: %q, want %q and no %q", tc.marker, got, tc.want, tc.not)
		}
	}
	c.finish()
}

// TestHoverUses checks that hovering a function says what it uses of
// the world outside the program, its own or the standard library's,
// and says nothing for one that uses nothing.
func TestHoverUses(t *testing.T) {
	const src = `import "os"

fn home() -> string {
    return match os.env("HOME") {
        Some(h) => h
        None => ""
    }
}

fn main() {
    let text = match os.read_file("notes.txt") {
        Ok(s) => s
        Err(_) => ""
    }
    println(f"{home()} {os.args().len()} {text}")
}
`
	dir := write(t, map[string]string{"main.dx": src})
	path := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("the program does not check: %+v", ds)
	}
	for _, tc := range []struct {
		marker string
		want   string
	}{
		{"read_file", "Uses `fs`."},
		{"home()", "Uses `env`."},
		{"args", ""},
	} {
		var h *Hover
		c.must("textDocument/hover", where(path, at(t, src, tc.marker, 0, 0)), &h)
		if h == nil {
			t.Fatalf("no hover at %q", tc.marker)
		}
		got := h.Contents.Value
		if tc.want == "" && strings.Contains(got, "Uses") || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("hover at %q: %q, want %q", tc.marker, got, tc.want)
		}
	}
	c.finish()
}
