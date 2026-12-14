package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// wsProgram is a page that uses std/web's WebSocket against wsServer:
// a subprotocol, text and binary echoed, a read cancelled by a context
// that loses nothing, a write from another task through a sender, a
// close code the browser refuses, its own close and the server's, a
// handshake that times out, a port that refuses, its second
// argument: a port no server listens on, which the test picks, since a
// browser refuses some ports itself (port 1, among the Fetch standard's
// "bad ports", never settles in WebKitGTK), and port 1 itself, whose
// dial its timeout must end. It prints what it sees; a
// page shows that in its #out.
const wsProgram = `import "context"
import "os"
import "strings"
import "task"
import "time"
import "web"

fn shown(m: web.Message) -> string {
    return match m {
        Text(s)   => f"text {s}"
        Binary(b) => {
            let mut out = f"binary {b.len()}:"
            for i in 0..b.len() { out.push(f" {b[i]}") }
            out
        }
    }
}

fn main() -> Result[(), Error] {
    let base = os.args().get(1) or ""
    let mut opts = web.options()
    opts.subprotocols = ["echo.v2", "chat"]
    let mut conn = web.dial(base + "/ws", opts)?
    println(f"open {conn.subprotocol()}")
    conn.write_text("héllo")?
    println(shown(conn.read()?))
    let mut raw = ""
    raw.push_byte(0)
    raw.push_byte(1)
    raw.push_byte(255)
    conn.write_binary(raw)?
    println(shown(conn.read()?))
    let ctx = context.with_timeout(context.background(), time.milliseconds(100))
    match conn.read_ctx(ctx) {
        Ok(m)  => println(f"a message nobody sent: {shown(m)}")
        Err(e) => println(f"cancelled {web.is_cancelled(e)}")
    }
    conn.write_text("after")?
    println(shown(conn.read()?))
    let tx = conn.sender()
    let g = task.group()
    g.start(fn() {
        discard tx.write_text("from a task")
    })
    println(shown(conn.read()?))
    match conn.sender().close(1001, "") {
        Ok(_)  => println("1001 was sent")
        Err(e) => println(e.message())
    }
    conn.close(web.normal, "bye")?
    println("closed")

    let mut ended = web.dial(base + "/bye", web.options())?
    println(shown(ended.read()?))
    match ended.read() {
        Ok(m)  => println(f"after the close: {shown(m)}")
        Err(e) => println(e.message())
    }
    match ended.write_text("late") {
        Ok(_)  => println("a write after the close")
        Err(e) => println(e.message())
    }

    let mut slow = web.options()
    slow.handshake_timeout = time.milliseconds(300)
    match web.dial(base + "/silent", slow) {
        Ok(_)  => println("a silent server answered")
        Err(e) => println(f"timeout {web.is_timeout(e)}")
    }
    match web.dial(os.args().get(2) or "ws://127.0.0.1:9/", web.options()) {
        Ok(_)  => println("a closed port answered")
        Err(e) => println(f"refused {strings.ends_with(e.message(), "the page could not open it")}")
    }
    // Port 1, which browsers refuse to dial: WebKitGTK fires nothing for
    // it, so only the handshake's timeout ends the dial there, and it
    // must, within the timeout; a browser that refuses at once ends it
    // sooner, with the error that says so.
    let mut bad = web.options()
    bad.handshake_timeout = time.milliseconds(1500)
    let t0 = time.now()
    match web.dial("ws://127.0.0.1:1/", bad) {
        Ok(_)  => println("a bad port answered")
        Err(e) => {
            let timed_out = web.is_timeout(e) || strings.ends_with(e.message(), "the page could not open it")
            println(f"bad port ended {timed_out} {time.since(t0) < time.milliseconds(3000)}")
        }
    }
    return Ok
}
`

// wsWant is what wsProgram prints, the same under node with and
// without JSPI and in every browser.
const wsWant = `open echo.v2
text héllo
binary 3: 0 1 255
cancelled true
text after
text from a task
web: malformed close code 1001: a page closes with 1000 or one of 3000 to 4999
closed
text bye
web: closed (4000: done)
web: closed (1006)
timeout true
refused true
bad port ended true true
`

// wsServer answers WebSocket handshakes (RFC 6455) by hand, the
// repository having no WebSocket library of its own for Go: /ws echoes
// each text and binary message and answers a close with the same code
// and reason, picking the subprotocol echo.v2 when offered; /bye sends
// "bye" and closes with 4000 "done"; /silent never answers the
// handshake. Anything else is a file of dir.
func wsServer(t *testing.T, dir string) *httptest.Server {
	files := http.FileServer(http.Dir(dir))
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws", "/bye", "/silent":
		default:
			files.ServeHTTP(w, r)
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer conn.Close()
		if r.URL.Path == "/silent" {
			io.Copy(io.Discard, conn) // until the page gives up
			return
		}
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n", base64.StdEncoding.EncodeToString(sum[:]))
		for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
			if strings.TrimSpace(p) == "echo.v2" {
				fmt.Fprintf(rw, "Sec-WebSocket-Protocol: echo.v2\r\n")
				break
			}
		}
		fmt.Fprintf(rw, "\r\n")
		rw.Flush()
		if r.URL.Path == "/bye" {
			wsWrite(rw, 0x1, []byte("bye"))
			wsWrite(rw, 0x8, append([]byte{0x0f, 0xa0}, "done"...)) // 4000
		}
		for {
			op, payload, err := wsRead(rw.Reader)
			if err != nil {
				return
			}
			switch op {
			case 0x1, 0x2:
				wsWrite(rw, op, payload)
			case 0x9:
				wsWrite(rw, 0xa, payload)
			case 0x8:
				if r.URL.Path == "/ws" {
					wsWrite(rw, 0x8, payload)
				}
				return
			}
		}
	}))
}

// wsRead reads one frame from a client, which masks every frame, and
// returns its opcode and its unmasked payload. A message is taken to
// be one frame, which is what the browsers send for short ones.
func wsRead(r *bufio.Reader) (byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := uint64(head[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	if head[1]&0x80 != 0 {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return head[0] & 0x0f, payload, nil
}

// wsWrite writes one unmasked frame, as a server does.
func wsWrite(w *bufio.ReadWriter, op byte, payload []byte) {
	w.WriteByte(0x80 | op)
	switch n := len(payload); {
	case n < 126:
		w.WriteByte(byte(n))
	case n < 1<<16:
		w.WriteByte(126)
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], uint16(n))
		w.Write(b[:])
	default:
		w.WriteByte(127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		w.Write(b[:])
	}
	w.Write(payload)
	w.Flush()
}

// closedPort is a ws:// URL of a loopback port nothing listens on: one
// the system gave a listener, closed again.
func closedPort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return "ws://" + addr + "/"
}

// wsSite builds wsProgram with deox web into a directory of its own,
// with node's runners beside it.
func wsSite(t *testing.T, backend string) string {
	t.Helper()
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "ws.dx")
	if err := os.WriteFile(src, []byte(wsProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	site := filepath.Join(dir, "site")
	if o, errs, code := cli(t, t.TempDir(), dir, "", "web", "-backend="+backend, "-o", site, src); code != 0 {
		t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
	}
	for name, text := range map[string]string{"run.mjs": nodeRunner, "nojspi.mjs": nodeRunnerNoJSPI} {
		if err := os.WriteFile(filepath.Join(site, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return site
}

// TestWebSocket runs wsProgram under node, as a page with JSPI and as
// one without, on both backends: a read parks its task as a fetch does.
func TestWebSocket(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) {
			site := wsSite(t, backend)
			srv := wsServer(t, site)
			defer srv.Close()
			base := "ws" + strings.TrimPrefix(srv.URL, "http")
			closed := closedPort(t)
			for _, runner := range []string{"run.mjs", "nojspi.mjs"} {
				cmd := exec.Command("node", runner, "app.wasm", base, closed)
				cmd.Dir = site
				out, err := cmd.CombinedOutput()
				if err != nil || string(out) != wsWant {
					t.Errorf("under node, %s: %v\n%s\nwant:\n%s", runner, err, out, wsWant)
				}
			}
		})
	}
}

// TestWebSocketBrowser loads wsProgram's page in Chromium over
// DevTools and in Firefox, WebKitGTK and Safari over WebDriver, as
// TestWebBrowser does examples/web, with the server's ws:// address as
// its argument: each browser's own WebSocket, and the same lines.
//
// The page is copied under $DEOX_WEB_SITE_OUT/websocket when that is
// set, and taken from $DEOX_WEB_SITE/websocket instead of built when
// that is, as the component tests do: the safari job, on macOS, has no
// WebAssembly toolchain and runs the page the driver job built.
func TestWebSocketBrowser(t *testing.T) {
	var site string
	if have := os.Getenv("DEOX_WEB_SITE"); have != "" {
		site = filepath.Join(have, "websocket")
		if _, err := os.Stat(filepath.Join(site, "app.wasm")); err != nil {
			t.Fatalf("DEOX_WEB_SITE is %s, with no websocket page: %v", have, err)
		}
	} else {
		site = wsSite(t, "c")
		if out := os.Getenv("DEOX_WEB_SITE_OUT"); out != "" {
			copyTree(t, site, filepath.Join(out, "websocket"))
		}
	}
	srv := wsServer(t, site)
	defer srv.Close()
	url := srv.URL + "/?arg=" + "ws" + strings.TrimPrefix(srv.URL, "http") + "&arg=" + closedPort(t)
	check := func(t *testing.T, dom, logged string) {
		// The page shows each line in a span of its own.
		out := regexp.MustCompile(`(?s)<pre id="out">(.*?)</pre>`).FindStringSubmatch(dom)
		printed := ""
		if out != nil {
			printed = html.UnescapeString(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(out[1], ""))
		}
		if printed != wsWant {
			t.Errorf("the page printed:\n%s\nwant:\n%s\nthe page logged:\n%s", printed, wsWant, logged)
		}
		if status := regexp.MustCompile(`<div id="status">[^<]*</div>`).FindString(dom); status != `<div id="status">exited with status 0</div>` {
			t.Errorf("the page's status: %s", status)
		}
	}
	t.Run("chromium", func(t *testing.T) {
		dom, logged := drive(t, browser(t), filepath.Join(t.TempDir(), "profile"), url)
		check(t, dom, logged)
	})
	t.Run("firefox", func(t *testing.T) {
		caps := map[string]any{"browserName": "firefox", "moz:firefoxOptions": map[string]any{"args": []string{"-headless"}}}
		wd := startWebDriver(t, firefoxDriver(t), func(port int) []string { return []string{"--port", fmt.Sprint(port)} }, caps, false)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		check(t, dom, logged)
	})
	t.Run("webkitgtk", func(t *testing.T) {
		wd := startWebDriver(t, webkitDriver(t), func(port int) []string { return []string{fmt.Sprintf("--port=%d", port)} }, map[string]any{}, true)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		check(t, dom, logged)
	})
	t.Run("safari", func(t *testing.T) {
		wd := startWebDriver(t, safariDriver(t), func(port int) []string { return []string{"--port", fmt.Sprint(port)} }, map[string]any{"browserName": "safari"}, false)
		defer wd.stop()
		dom, logged := driveWebDriver(t, wd, url)
		check(t, dom, logged)
	})
}
