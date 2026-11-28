package cgen

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/checker"
)

// wsClientPy is the Python `websockets` library as a client of the
// echo on /ws: text, binary, fragments, a ping, sizes around the
// three forms of a length, compression as asked, and close codes.
const wsClientPy = `
import asyncio, os, sys
from websockets.asyncio.client import connect

async def main(url, comp):
    async with connect(url, compression=comp, max_size=None) as ws:
        assert (len(ws.protocol.extensions) == 1) == (comp is not None), ws.protocol.extensions
        await ws.send("hello, κόσμε"); assert await ws.recv() == "hello, κόσμε"
        await ws.send(b"\x00\x01\xff"); assert await ws.recv() == b"\x00\x01\xff"
        await ws.send(""); assert await ws.recv() == ""
        await ws.send(["frag", "men", "ted κόσ", "με"]); assert await ws.recv() == "fragmented κόσμε"
        await asyncio.wait_for(await ws.ping(b"probe"), 10)
        for n in (125, 126, 65535, 65536, 3 << 20):
            data = os.urandom(n // 2) + b"z" * (n - n // 2)
            await ws.send(data); assert await ws.recv() == data, n
        for i in range(100):
            await ws.send("m%d" % i)
        assert [await ws.recv() for _ in range(100)] == ["m%d" % i for i in range(100)]
        await ws.close(4000, "bye"); assert ws.close_code == 4000, ws.close_code
    async with connect(url, compression=comp) as ws:
        await ws.close(1001); assert ws.close_code == 1001, ws.close_code

for comp in ("deflate", None):
    asyncio.run(main(sys.argv[1], comp))
`

// wsServerPy is the same library as an echo server, which says
// "ready PORT" once it listens.
const wsServerPy = `
import asyncio, sys
from websockets.asyncio.server import serve

async def echo(ws):
    async for message in ws:
        await ws.send(message)

async def main():
    async with serve(echo, "127.0.0.1", 0, max_size=None) as server:
        print("ready", server.sockets[0].getsockname()[1], flush=True)
        await server.serve_forever()

asyncio.run(main())
`

// h2ClientPy opens twenty streams at once with the Python `h2`
// library over cleartext, each an upload that must come back.
const h2ClientPy = `
import socket, sys
import h2.config, h2.connection, h2.events

host, port = sys.argv[1].split(":")
s = socket.create_connection((host, int(port)), timeout=20)
conn = h2.connection.H2Connection(config=h2.config.H2Configuration(client_side=True, header_encoding="utf-8"))
conn.initiate_connection()
s.sendall(conn.data_to_send())
want, got, status, done = {}, {}, {}, set()
for i in range(20):
    sid = conn.get_next_available_stream_id()
    want[sid] = (b"stream %d " % sid) * (i * 30 + 1)
    got[sid] = b""
    conn.send_headers(sid, [(":method", "POST"), (":scheme", "http"), (":authority", sys.argv[1]), (":path", "/echo")])
    conn.send_data(sid, want[sid], end_stream=True)
    s.sendall(conn.data_to_send())
while len(done) < 20:
    data = s.recv(65536)
    assert data, "the server closed the connection"
    for ev in conn.receive_data(data):
        if isinstance(ev, h2.events.ResponseReceived):
            status[ev.stream_id] = dict(ev.headers)[":status"]
        elif isinstance(ev, h2.events.DataReceived):
            got[ev.stream_id] += ev.data
            conn.acknowledge_received_data(ev.flow_controlled_length, ev.stream_id)
        elif isinstance(ev, h2.events.StreamEnded):
            done.add(ev.stream_id)
        elif isinstance(ev, (h2.events.StreamReset, h2.events.ConnectionTerminated)):
            raise SystemExit("unexpected %r" % ev)
    s.sendall(conn.data_to_send())
assert got == want and set(status.values()) == {"200"}, status
`

// pythonWith returns the path of python3 when it can import module,
// and "" otherwise.
func pythonWith(module string) string {
	path, err := exec.LookPath("python3")
	if err != nil {
		return ""
	}
	if exec.Command(path, "-c", "import "+module).Run() != nil {
		return ""
	}
	return path
}

// startLine starts cmd and returns the rest of the first line it
// prints that begins with prefix, or fails the test when none comes
// in ten seconds. The process is killed when the test ends.
func startLine(t *testing.T, cmd *exec.Cmd, prefix string) string {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting %s: %v", filepath.Base(cmd.Path), err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	line := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if rest, ok := strings.CutPrefix(sc.Text(), prefix); ok {
				line <- strings.TrimSpace(rest)
				break
			}
		}
		close(line)
		// Whatever else it prints is read and dropped, so that it
		// never waits on a full pipe.
		for sc.Scan() {
		}
	}()
	select {
	case got, ok := <-line:
		if !ok {
			t.Fatalf("%s ended without printing %q\n%s", filepath.Base(cmd.Path), prefix, stderr.String())
		}
		return got
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not print %q in 10 seconds", filepath.Base(cmd.Path), prefix)
	}
	return ""
}

// TestWebInterop checks std/net/websocket and std/net/http2 against other
// implementations, in both directions: the Python `websockets` and
// `h2` libraries, curl, and nghttp2's client and server. One cleartext
// port of testdata/web.dx serves HTTP/1.1, WebSocket and HTTP/2; each
// tool's half is skipped when the tool is absent.
func TestWebInterop(t *testing.T) {
	slow(t, "talks HTTP with curl, nghttp2 and python")
	needCC(t)
	src, err := os.ReadFile("testdata/web.dx")
	if err != nil {
		t.Fatal(err)
	}
	// websocket and http2 are http's kind: a program that speaks them
	// in cleartext links no TLS library.
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "web.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	if libs := Links(info); slices.Contains(libs, "ssl") || slices.Contains(libs, "crypto") {
		t.Errorf("a program that imports websocket and http2 links %v", libs)
	}
	bin := compile(t, "web.dx", src)
	addr := startLine(t, exec.Command(bin, "serve"), "listening ")
	dir := t.TempDir()
	rng := rand.New(rand.NewSource(9113))
	upload := make([]byte, 3<<20)
	rng.Read(upload)
	uploadPath := filepath.Join(dir, "upload.bin")
	if err := os.WriteFile(uploadPath, upload, 0o644); err != nil {
		t.Fatal(err)
	}
	// A whole run of one tool, bounded: a peer that waits for ever is
	// a failure, not a hung test.
	run := func(name string, args ...string) ([]byte, error) {
		cmd := exec.Command(name, args...)
		done := time.AfterFunc(60*time.Second, func() { cmd.Process.Kill() })
		defer done.Stop()
		out, err := cmd.CombinedOutput()
		if err != nil {
			return out, fmt.Errorf("%s: %w\n%s", filepath.Base(name), err, out)
		}
		return out, nil
	}

	t.Run("websockets-client", func(t *testing.T) {
		python := pythonWith("websockets.asyncio.client")
		if python == "" {
			t.Skip("python3 with the websockets module is not installed")
		}
		if _, err := run(python, "-c", wsClientPy, "ws://"+addr+"/ws"); err != nil {
			t.Error(err)
		}
	})
	t.Run("websockets-server", func(t *testing.T) {
		python := pythonWith("websockets.asyncio.server")
		if python == "" {
			t.Skip("python3 with the websockets module is not installed")
		}
		port := startLine(t, exec.Command(python, "-c", wsServerPy), "ready ")
		out, err := run(bin, "ws", "ws://127.0.0.1:"+port+"/")
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(out), "\nok ") + 1; strings.Contains(string(out), "FAIL") || n != 7 {
			t.Errorf("the client against websockets' server:\n%s", out)
		}
	})

	curl, _ := exec.LookPath("curl")
	if curl != "" {
		if v, err := exec.Command(curl, "-V").Output(); err != nil || !strings.Contains(string(v), "HTTP2") {
			curl = ""
		}
	}
	t.Run("curl", func(t *testing.T) {
		if curl == "" {
			t.Skip("curl with HTTP/2 is not installed")
		}
		for _, c := range []struct{ flag, version string }{{"--http2-prior-knowledge", "2"}, {"--http1.1", "1.1"}} {
			back := filepath.Join(dir, "curl.out")
			out, err := run(curl, "-sS", c.flag, "-o", back, "-w", "%{http_version} %{http_code}", "--data-binary", "@"+uploadPath, "http://"+addr+"/echo")
			if err != nil {
				t.Errorf("curl %s: %v", c.flag, err)
				continue
			}
			if string(out) != c.version+" 200" {
				t.Errorf("curl %s: version and status %q, want %q", c.flag, out, c.version+" 200")
			}
			if got, _ := os.ReadFile(back); !bytes.Equal(got, upload) {
				t.Errorf("curl %s: %d bytes came back, not the %d sent", c.flag, len(got), len(upload))
			}
		}
		// Four at once on one connection.
		out, err := run(curl, "-sS", "--http2-prior-knowledge", "-Z", "-w", "%{http_version} %{http_code} %{size_download}\n",
			"-o", os.DevNull, "-o", os.DevNull, "-o", os.DevNull, "-o", os.DevNull,
			"http://"+addr+"/bytes/100000", "http://"+addr+"/bytes/7", "http://"+addr+"/echo", "http://"+addr+"/missing")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"2 200 100000", "2 200 7", "2 200 0", "2 404 13"} {
			if !strings.Contains(string(out), want+"\n") {
				t.Errorf("curl -Z: no %q in\n%s", want, out)
			}
		}
	})
	t.Run("nghttp", func(t *testing.T) {
		nghttp, err := exec.LookPath("nghttp")
		if err != nil {
			t.Skip("nghttp is not installed")
		}
		// Three streams, one an upload; then a download through a
		// window of 1 KiB, which is 300 window updates.
		out, err := run(nghttp, "-n", "--stat", "-d", uploadPath, "http://"+addr+"/echo", "http://"+addr+"/bytes/2000000", "http://"+addr+"/bytes/1")
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(out), " 200 "); n != 3 {
			t.Errorf("nghttp: %d of 3 streams answered 200\n%s", n, out)
		}
		out, err = run(nghttp, "-n", "--stat", "-w", "10", "-W", "10", "http://"+addr+"/bytes/300000")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), " 200 ") {
			t.Errorf("nghttp with a small window:\n%s", out)
		}
	})
	t.Run("python-h2", func(t *testing.T) {
		python := pythonWith("h2.connection")
		if python == "" {
			t.Skip("python3 with the h2 module is not installed")
		}
		if _, err := run(python, "-c", h2ClientPy, addr); err != nil {
			t.Error(err)
		}
	})
	t.Run("nghttpd", func(t *testing.T) {
		nghttpd, err := exec.LookPath("nghttpd")
		if err != nil {
			t.Skip("nghttpd is not installed")
		}
		root := filepath.Join(dir, "root")
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatal(err)
		}
		big := make([]byte, 2<<20)
		rng.Read(big)
		sum := sha256.Sum256(big)
		for name, data := range map[string][]byte{"small.txt": []byte("hello from the other side\n"), "big.bin": big} {
			if err := os.WriteFile(filepath.Join(root, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// nghttpd takes a port and says nothing: a free one is found
		// by asking the system for one and giving it back.
		port := freePort(t)
		srv := exec.Command(nghttpd, "-d", root, "--no-tls", port)
		if err := srv.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			srv.Process.Kill()
			srv.Wait()
		})
		var out []byte
		for try := 0; try < 50; try++ {
			if out, err = run(bin, "h2", "127.0.0.1:"+port); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		text := string(out)
		if strings.Contains(text, "FAIL") || strings.Count(text, "ok ") != 4 || !strings.Contains(text, "digest "+hex.EncodeToString(sum[:])+"\n") {
			t.Errorf("the client against nghttpd:\n%s", text)
		}
	})
}

// freePort returns a TCP port on the loopback that was free a moment
// ago.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("no free port: %v", err)
	}
	defer l.Close()
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatalf("the listener's address: %v", err)
	}
	return port
}
