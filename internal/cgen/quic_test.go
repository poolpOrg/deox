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

// aioquic's echo server: every stream sent back whole once it ends.
const aioquicServerPy = `
import asyncio, sys
from aioquic.asyncio import serve, QuicConnectionProtocol
from aioquic.quic.configuration import QuicConfiguration
from aioquic.quic.events import StreamDataReceived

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

async def main():
    cfg = QuicConfiguration(is_client=False, alpn_protocols=["deox-test"])
    cfg.load_cert_chain(sys.argv[2], sys.argv[3])
    await serve("127.0.0.1", int(sys.argv[1]), configuration=cfg, create_protocol=Echo)
    print("ready", flush=True)
    await asyncio.Future()

asyncio.run(main())
`

// aioquic's client: four streams through the server, each checked.
const aioquicClientPy = `
import asyncio, sys
from aioquic.asyncio import connect
from aioquic.quic.configuration import QuicConfiguration

async def main():
    cfg = QuicConfiguration(is_client=True, alpn_protocols=["deox-test"], server_name="localhost")
    cfg.load_verify_locations(sys.argv[3])
    async with connect(sys.argv[1], int(sys.argv[2]), configuration=cfg) as client:
        async def one(i):
            reader, writer = await client.create_stream()
            msg = bytes((j * 7 + i) % 251 for j in range(20000 + 1000 * i))
            writer.write(msg)
            writer.write_eof()
            back = await reader.read()
            assert back == msg, (i, len(back), len(msg))
        await asyncio.wait_for(asyncio.gather(*(one(i) for i in range(4))), 30)
    print("ok", flush=True)

asyncio.run(main())
`

// TestQuicInterop checks std/net/quic against aioquic in both
// directions: its client against testdata/quic.dx's server, and the
// program's client against its server, over the loopback with a
// certificate for localhost made here. Skipped, saying so, where
// python3 has no aioquic.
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
		if strings.Contains(out, "FAIL") || strings.Count(out, "ok ") != 4 {
			t.Errorf("the client against aioquic's server:\n%s", out)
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
