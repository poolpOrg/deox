package cgen

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// aioquic's echo server: every stream sent back whole once it ends,
// and every datagram as it comes; it gives tickets and takes them back,
// each once, for a resumption.
const aioquicServerPy = `
import asyncio, sys
from aioquic.asyncio import serve, QuicConnectionProtocol
from aioquic.quic.configuration import QuicConfiguration
from aioquic.quic.events import StreamDataReceived, DatagramFrameReceived

class Echo(QuicConnectionProtocol):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.bufs = {}
    def quic_event_received(self, event):
        if isinstance(event, StreamDataReceived):
            buf = self.bufs.setdefault(event.stream_id, bytearray())
            buf += event.data
            if event.end_stream:
                self._quic.send_stream_data(event.stream_id, bytes(buf), end_stream=True)
                self.transmit()
        if isinstance(event, DatagramFrameReceived):
            self._quic.send_datagram_frame(event.data)
            self.transmit()

class Tickets:
    def __init__(self):
        self.held = {}
    def add(self, ticket):
        self.held[ticket.ticket] = ticket
    def pop(self, label):
        return self.held.pop(label, None)

async def main():
    cfg = QuicConfiguration(is_client=False, alpn_protocols=["deox-test"], max_datagram_frame_size=65536)
    cfg.load_cert_chain(sys.argv[2], sys.argv[3])
    tickets = Tickets()
    await serve("127.0.0.1", int(sys.argv[1]), configuration=cfg, create_protocol=Echo, session_ticket_fetcher=tickets.pop, session_ticket_handler=tickets.add)
    print("ready", flush=True)
    await asyncio.Future()

asyncio.run(main())
`

// aioquic's client: four streams through the server, each checked, a
// datagram that comes back, and a stream after the client is rebound to
// a new socket, as a NAT would rebind it, which the server follows.
const aioquicClientPy = `
import asyncio, socket, sys
from aioquic.asyncio import connect, QuicConnectionProtocol
from aioquic.quic.configuration import QuicConfiguration
from aioquic.quic.events import DatagramFrameReceived

class Client(QuicConnectionProtocol):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.datagrams = asyncio.Queue()
    def quic_event_received(self, event):
        if isinstance(event, DatagramFrameReceived):
            self.datagrams.put_nowait(event.data)
        super().quic_event_received(event)

async def main():
    cfg = QuicConfiguration(is_client=True, alpn_protocols=["deox-test"], server_name="localhost", max_datagram_frame_size=65536)
    cfg.load_verify_locations(sys.argv[3])
    async with connect(sys.argv[1], int(sys.argv[2]), configuration=cfg, create_protocol=Client) as client:
        async def one(i):
            reader, writer = await client.create_stream()
            msg = bytes((j * 7 + i) % 251 for j in range(20000 + 1000 * i))
            writer.write(msg)
            writer.write_eof()
            back = await reader.read()
            assert back == msg, (i, len(back), len(msg))
        await asyncio.wait_for(asyncio.gather(*(one(i) for i in range(4))), 30)
        # Datagrams may be lost: a few go, and one back will do.
        for _ in range(5):
            client._quic.send_datagram_frame(b"a datagram")
        client.transmit()
        back = await asyncio.wait_for(client.datagrams.get(), 10)
        assert back == b"a datagram", back
        # Rebound to a new socket, of the family of connect's own: aioquic
        # before 1.9 binds an IPv6 dual-stack socket and sends to IPv6
        # addresses, 1.9 and later an IPv4 one for an IPv4 host, and a
        # socket of the other family sends nothing. The server sees a new
        # address.
        loop = asyncio.get_running_loop()
        family = client._transport.get_extra_info("socket").family
        sock = socket.socket(family, socket.SOCK_DGRAM)
        if family == socket.AF_INET6:
            sock.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
            sock.bind(("::", 0))
        else:
            sock.bind(("127.0.0.1", 0))
        await loop.create_datagram_endpoint(lambda: client, sock=sock)
        await asyncio.wait_for(one(4), 30)
    print("ok", flush=True)

asyncio.run(main())
`

// aioquic's client resuming: a connection that keeps the ticket the
// server gives, then one that offers it, a stream through each, and
// the second resumed.
const aioquicResumeClientPy = `
import asyncio, sys
from aioquic.asyncio import connect
from aioquic.quic.configuration import QuicConfiguration

async def once(ticket, tickets):
    cfg = QuicConfiguration(is_client=True, alpn_protocols=["deox-test"], server_name="localhost")
    cfg.load_verify_locations(sys.argv[3])
    cfg.session_ticket = ticket
    async with connect(sys.argv[1], int(sys.argv[2]), configuration=cfg, session_ticket_handler=tickets.append) as client:
        reader, writer = await client.create_stream()
        msg = b"resumed?" * 100
        writer.write(msg)
        writer.write_eof()
        back = await asyncio.wait_for(reader.read(), 20)
        assert back == msg, len(back)
        return client._quic.tls.session_resumed

async def main():
    tickets = []
    assert not await once(None, tickets), "the first connection resumed"
    assert tickets, "no ticket from the server"
    assert await once(tickets[-1], tickets), "the second connection did not resume"
    print("ok", flush=True)

asyncio.run(main())
`

// aioquic's client sending early data (0-RTT): a connection for a
// ticket, then one that sends its stream before the handshake ends. In
// "taken", against a server that takes early data, the early data must
// be taken, and the same ticket's early flight sent again must be
// declined with its request answered all the same. In "rejected", the
// ticket is offered to another server, of a key of its own, which
// cannot open it: the early data is declined and the request goes again
// in 1-RTT.
const aioquicEarlyClientPy = `
import asyncio, sys
from aioquic.asyncio import connect
from aioquic.quic.configuration import QuicConfiguration

async def once(host, port, ticket, tickets, early):
    cfg = QuicConfiguration(is_client=True, alpn_protocols=["deox-test"], server_name="localhost")
    cfg.load_verify_locations(sys.argv[3])
    cfg.session_ticket = ticket
    async with connect(host, port, configuration=cfg, session_ticket_handler=tickets.append, wait_connected=not early) as client:
        reader, writer = await client.create_stream()
        msg = b"early?" * 100
        writer.write(msg)
        writer.write_eof()
        back = await asyncio.wait_for(reader.read(), 20)
        assert back == msg, len(back)
        # Not client.wait_connected(): aioquic marks the protocol connected
        # only when a waiter is there as the handshake completes, and with
        # early data it completes before the answer is read, so a waiter
        # made after it is never woken. The connection's own flag says.
        for _ in range(400):
            if client._quic._handshake_complete:
                break
            await asyncio.sleep(0.05)
        assert client._quic._handshake_complete, "the handshake did not complete"
        return client._quic.tls.session_resumed, client._quic.tls.early_data_accepted

async def main():
    host, port, mode = sys.argv[1], int(sys.argv[2]), sys.argv[4]
    tickets = []
    await once(host, port, None, tickets, False)
    assert tickets, "no ticket from the server"
    t = tickets[-1]
    assert t.max_early_data_size is not None, "a ticket that allows no early data"
    if mode == "taken":
        resumed, accepted = await once(host, port, t, tickets, True)
        assert resumed and accepted, ("the early data", resumed, accepted)
        resumed, accepted = await once(host, port, t, tickets, True)
        assert resumed and not accepted, ("the same ticket's early flight again", resumed, accepted)
    else:
        resumed, accepted = await once(host, int(sys.argv[5]), t, tickets, True)
        assert not resumed and not accepted, ("a ticket another server opened", resumed, accepted)
    print("ok", flush=True)

asyncio.run(main())
`

// TestQuicInterop checks std/net/quic against aioquic in both
// directions: its client against testdata/quic.dx's server, and the
// program's client against its server, over the loopback with a
// certificate for localhost made here; and a resumption by a ticket each
// way. Skipped, saying so, where python3 has no aioquic.
func TestQuicInterop(t *testing.T) {
	slow(t, "talks QUIC with aioquic")
	needCC(t)
	python := pythonWith("aioquic.asyncio")
	if python == "" {
		t.Skip("python3 with the aioquic module is not installed")
	}
	src, err := os.ReadFile("testdata/quic.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "quic.dx", src)
	dir := t.TempDir()
	cert, key := localhostCert(t, dir)
	run := func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		done := time.AfterFunc(60*time.Second, func() { cmd.Process.Kill() })
		defer done.Stop()
		out, err := cmd.CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("%s: %w\n%s", filepath.Base(name), err, out)
		}
		return string(out), nil
	}

	t.Run("aioquic-client", func(t *testing.T) {
		addr := startLine(t, exec.Command(bin, "serve", "127.0.0.1:0", cert, key), "listening ")
		host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
		if err != nil {
			t.Fatal(err)
		}
		out, err := run(python, "-c", aioquicClientPy, host, port, cert)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "ok") {
			t.Errorf("aioquic's client against the server:\n%s", out)
		}
	})
	t.Run("aioquic-server", func(t *testing.T) {
		port := freeUDPPort(t)
		startLine(t, exec.Command(python, "-c", aioquicServerPy, port, cert, key), "ready")
		out, err := run(bin, "echo", "127.0.0.1:"+port, cert, "localhost")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "FAIL") || strings.Count(out, "ok ") != 6 {
			t.Errorf("the client against aioquic's server:\n%s", out)
		}
	})
	t.Run("aioquic-client-resumes", func(t *testing.T) {
		addr := startLine(t, exec.Command(bin, "serve", "127.0.0.1:0", cert, key), "listening ")
		host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
		if err != nil {
			t.Fatal(err)
		}
		out, err := run(python, "-c", aioquicResumeClientPy, host, port, cert)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "ok") {
			t.Errorf("aioquic's client resuming against the server:\n%s", out)
		}
	})
	t.Run("aioquic-client-early", func(t *testing.T) {
		addr := startLine(t, exec.Command(bin, "serve-early", "127.0.0.1:0", cert, key), "listening ")
		host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
		if err != nil {
			t.Fatal(err)
		}
		out, err := run(python, "-c", aioquicEarlyClientPy, host, port, cert, "taken")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "ok") {
			t.Errorf("aioquic's client sending early data:\n%s", out)
		}
	})
	t.Run("aioquic-client-early-rejected", func(t *testing.T) {
		a := startLine(t, exec.Command(bin, "serve-early", "127.0.0.1:0", cert, key), "listening ")
		b := startLine(t, exec.Command(bin, "serve-early", "127.0.0.1:0", cert, key), "listening ")
		host, port, err := net.SplitHostPort(strings.TrimSpace(a))
		if err != nil {
			t.Fatal(err)
		}
		_, other, err := net.SplitHostPort(strings.TrimSpace(b))
		if err != nil {
			t.Fatal(err)
		}
		out, err := run(python, "-c", aioquicEarlyClientPy, host, port, cert, "rejected", other)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "ok") {
			t.Errorf("aioquic's client, its early data rejected:\n%s", out)
		}
	})
	t.Run("aioquic-server-early", func(t *testing.T) {
		port := freeUDPPort(t)
		startLine(t, exec.Command(python, "-c", aioquicServerPy, port, cert, key), "ready")
		out, err := run(bin, "resume-early", "127.0.0.1:"+port, cert, "localhost")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "FAIL") || !strings.Contains(out, "ok early") {
			t.Errorf("the client sending early data to aioquic's server:\n%s", out)
		}
	})
	t.Run("aioquic-server-resumes", func(t *testing.T) {
		port := freeUDPPort(t)
		startLine(t, exec.Command(python, "-c", aioquicServerPy, port, cert, key), "ready")
		out, err := run(bin, "resume", "127.0.0.1:"+port, cert, "localhost")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "FAIL") || !strings.Contains(out, "ok resumed") {
			t.Errorf("the client resuming against aioquic's server:\n%s", out)
		}
	})
}

// localhostCert writes a self-signed P-256 certificate for localhost
// and 127.0.0.1, and its key, as PEM files in dir.
func localhostCert(t *testing.T, dir string) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(9000),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cert, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), 0o600); err != nil {
		t.Fatal(err)
	}
	return cert, keyPath
}

// freeUDPPort returns a UDP port on the loopback that was free a moment
// ago.
func freeUDPPort(t *testing.T) string {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("no free port: %v", err)
	}
	defer c.Close()
	_, port, err := net.SplitHostPort(c.LocalAddr().String())
	if err != nil {
		t.Fatalf("the socket's address: %v", err)
	}
	return port
}

// aioquic's HTTP/3 client: a GET and a POST, each answered with the
// method, the path and the body; and a POST to /stream that sends a
// line at a time, each once the one before has come back, which only a
// server that reads and answers as the body arrives can serve.
const aioquicH3ClientPy = `
import asyncio, sys
from aioquic.asyncio import connect
from aioquic.asyncio.protocol import QuicConnectionProtocol
from aioquic.h3.connection import H3_ALPN, H3Connection
from aioquic.h3.events import HeadersReceived, DataReceived
from aioquic.quic.configuration import QuicConfiguration

class Client(QuicConnectionProtocol):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.h3 = H3Connection(self._quic)
        self.waiting = {}
        self.got = {}
        self.more = None
    def quic_event_received(self, event):
        for ev in self.h3.handle_event(event):
            r = self.got.setdefault(ev.stream_id, {"headers": None, "body": b""})
            if isinstance(ev, HeadersReceived) and r["headers"] is None:
                r["headers"] = dict(ev.headers)
            elif isinstance(ev, DataReceived):
                r["body"] += ev.data
                if self.more is not None and not self.more.done():
                    self.more.set_result(None)
            if getattr(ev, "stream_ended", False) and ev.stream_id in self.waiting:
                self.waiting.pop(ev.stream_id).set_result(r)
    async def request(self, method, path, body=b""):
        sid = self._quic.get_next_available_stream_id()
        self.h3.send_headers(sid, [(b":method", method), (b":scheme", b"https"), (b":authority", b"localhost"), (b":path", path)], end_stream=not body)
        if body:
            self.h3.send_data(sid, body, end_stream=True)
        fut = self._loop.create_future()
        self.waiting[sid] = fut
        self.transmit()
        return await asyncio.wait_for(fut, 20)
    async def stream(self, path, lines):
        sid = self._quic.get_next_available_stream_id()
        self.h3.send_headers(sid, [(b":method", b"POST"), (b":scheme", b"https"), (b":authority", b"localhost"), (b":path", path)])
        fut = self._loop.create_future()
        self.waiting[sid] = fut
        sent = b""
        for line in lines:
            sent += line
            self.h3.send_data(sid, line, end_stream=False)
            self.transmit()
            while self.got.get(sid, {"body": b""})["body"] != sent:
                self.more = self._loop.create_future()
                await asyncio.wait_for(self.more, 20)
        self.h3.send_data(sid, b"", end_stream=True)
        self.transmit()
        return await asyncio.wait_for(fut, 20)

async def main():
    cfg = QuicConfiguration(is_client=True, alpn_protocols=H3_ALPN, server_name="localhost")
    cfg.load_verify_locations(sys.argv[3])
    async with connect(sys.argv[1], int(sys.argv[2]), configuration=cfg, create_protocol=Client) as c:
        r = await c.request(b"GET", b"/hello")
        assert r["headers"][b":status"] == b"200", r["headers"]
        assert r["body"] == b"GET /hello ", r["body"]
        body = b"y" * 30000
        r = await c.request(b"POST", b"/echo", body)
        assert r["body"] == b"POST /echo " + body, len(r["body"])
        lines = [b"line %d\n" % i for i in range(1, 4)]
        r = await c.stream(b"/stream", lines)
        assert r["headers"][b":status"] == b"200", r["headers"]
        assert r["body"] == b"".join(lines), r["body"]
    print("ok", flush=True)

asyncio.run(main())
`

// aioquic's HTTP/3 server: every request answered with its method, its
// path and its body, and /stream's body sent back as it arrives.
const aioquicH3ServerPy = `
import asyncio, sys
from aioquic.asyncio import serve, QuicConnectionProtocol
from aioquic.h3.connection import H3_ALPN, H3Connection
from aioquic.h3.events import HeadersReceived, DataReceived
from aioquic.quic.configuration import QuicConfiguration
from aioquic.quic.events import ProtocolNegotiated

class Server(QuicConnectionProtocol):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.h3 = None
        self.reqs = {}
    def quic_event_received(self, event):
        if isinstance(event, ProtocolNegotiated):
            self.h3 = H3Connection(self._quic)
        if self.h3 is None:
            return
        for ev in self.h3.handle_event(event):
            if isinstance(ev, HeadersReceived):
                self.reqs[ev.stream_id] = [dict(ev.headers), b""]
                if dict(ev.headers)[b":path"] == b"/stream":
                    self.h3.send_headers(ev.stream_id, [(b":status", b"200"), (b"content-type", b"text/plain")])
                    self.transmit()
            elif isinstance(ev, DataReceived):
                if self.reqs[ev.stream_id][0][b":path"] == b"/stream":
                    self.h3.send_data(ev.stream_id, ev.data, end_stream=ev.stream_ended)
                    self.transmit()
                    if ev.stream_ended:
                        self.reqs.pop(ev.stream_id)
                    continue
                self.reqs[ev.stream_id][1] += ev.data
            if getattr(ev, "stream_ended", False) and ev.stream_id in self.reqs:
                h, body = self.reqs.pop(ev.stream_id)
                out = h[b":method"] + b" " + h[b":path"] + b" " + body
                self.h3.send_headers(ev.stream_id, [(b":status", b"200"), (b"content-type", b"text/plain"), (b"content-length", str(len(out)).encode())])
                self.h3.send_data(ev.stream_id, out, end_stream=True)
                self.transmit()

async def main():
    cfg = QuicConfiguration(is_client=False, alpn_protocols=H3_ALPN)
    cfg.load_cert_chain(sys.argv[2], sys.argv[3])
    await serve("127.0.0.1", int(sys.argv[1]), configuration=cfg, create_protocol=Server)
    print("ready", flush=True)
    await asyncio.Future()

asyncio.run(main())
`

// TestHTTP3Interop checks std/net/http3 against aioquic's HTTP/3 in
// both directions, and against curl's client where curl has HTTP/3,
// over the loopback with a certificate for localhost made here. Each
// half is skipped, saying so, where its tool is missing.
func TestHTTP3Interop(t *testing.T) {
	slow(t, "talks HTTP/3 with aioquic and curl")
	needCC(t)
	src, err := os.ReadFile("testdata/http3.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "http3.dx", src)
	dir := t.TempDir()
	cert, key := localhostCert(t, dir)
	run := func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		done := time.AfterFunc(60*time.Second, func() { cmd.Process.Kill() })
		defer done.Stop()
		out, err := cmd.CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("%s: %w\n%s", filepath.Base(name), err, out)
		}
		return string(out), nil
	}
	addr := strings.TrimSpace(startLine(t, exec.Command(bin, "serve", "127.0.0.1:0", cert, key), "listening "))
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	python := pythonWith("aioquic.h3.connection")

	t.Run("aioquic-client", func(t *testing.T) {
		if python == "" {
			t.Skip("python3 with the aioquic module is not installed")
		}
		out, err := run(python, "-c", aioquicH3ClientPy, host, port, cert)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "ok") {
			t.Errorf("aioquic's HTTP/3 client against the server:\n%s", out)
		}
	})
	t.Run("aioquic-server", func(t *testing.T) {
		if python == "" {
			t.Skip("python3 with the aioquic module is not installed")
		}
		p := freeUDPPort(t)
		startLine(t, exec.Command(python, "-c", aioquicH3ServerPy, p, cert, key), "ready")
		out, err := run(bin, "get", "127.0.0.1:"+p, cert, "localhost")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "FAIL") || strings.Count(out, "ok ") != 3 {
			t.Errorf("the client against aioquic's HTTP/3 server:\n%s", out)
		}
	})
	t.Run("curl", func(t *testing.T) {
		curl, err := exec.LookPath("curl")
		if err == nil {
			if v, verr := exec.Command(curl, "-V").Output(); verr != nil || !strings.Contains(string(v), "HTTP3") {
				err = fmt.Errorf("no HTTP/3")
			}
		}
		if err != nil {
			t.Skip("curl with HTTP/3 is not installed")
		}
		out, err := run(curl, "-sS", "--http3-only", "--cacert", cert, "--resolve", "localhost:"+port+":127.0.0.1", "https://localhost:"+port+"/hello")
		if err != nil {
			t.Fatal(err)
		}
		if out != "GET /hello " {
			t.Errorf("curl's GET: %q", out)
		}
		// A response whose body is made as it is sent.
		out, err = run(curl, "-sS", "--http3-only", "--cacert", cert, "--resolve", "localhost:"+port+":127.0.0.1", "https://localhost:"+port+"/count")
		if err != nil {
			t.Fatal(err)
		}
		if out != "1\n2\n3\n" {
			t.Errorf("curl's GET of a streamed body: %q", out)
		}
	})
}
