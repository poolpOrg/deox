package main

import (
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestHTTPSender runs testdata/sender, one library over http.Sender
// (docs/http-one-client.md, step 3), with each client: http.Client
// against a plain server and https.Client against a TLS one on the
// host, and web.Client in a page under node. Its generic function
// fetches the same answer with each, and a caller that knows the client
// matches the client's own error through it.
func TestHTTPSender(t *testing.T) {
	hello := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "hello")
	})
	plain := httptest.NewServer(hello)
	defer plain.Close()
	secure := httptest.NewTLSServer(hello)
	defer secure.Close()
	// A port where nothing answers: one that was listened on and closed.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + l.Addr().String()
	l.Close()

	src, err := filepath.Abs(filepath.Join("testdata", "sender"))
	if err != nil {
		t.Fatal(err)
	}
	cache, dir := t.TempDir(), t.TempDir()

	t.Run("host", func(t *testing.T) {
		roots := filepath.Join(dir, "ca.pem")
		cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw})
		if err := os.WriteFile(roots, cert, 0o644); err != nil {
			t.Fatal(err)
		}
		out, errs, code := cli(t, cache, dir, "", "run", src, plain.URL, secure.URL, roots, closed)
		want := "200 hello\n200 hello\nhttp: Io\nhttps: Io\n"
		if code != 0 || out != want {
			t.Errorf("deox run: exit %d\n%s%s\nwant:\n%s", code, out, errs, want)
		}
	})

	t.Run("page", func(t *testing.T) {
		wasmReady(t)
		if _, err := exec.LookPath("wasm-opt"); err != nil {
			t.Skip("no binaryen, for Asyncify")
		}
		if _, err := exec.LookPath("node"); err != nil {
			t.Skip("no node")
		}
		site := filepath.Join(dir, "site")
		if o, errs, code := cli(t, cache, dir, "", "web", "-o", site, src); code != 0 {
			t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
		}
		if err := os.WriteFile(filepath.Join(site, "run.mjs"), []byte(nodeRunner), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("node", "run.mjs", "app.wasm", plain.URL, closed)
		cmd.Dir = site
		got, err := cmd.CombinedOutput()
		want := "200 hello\nweb: Io\n"
		if err != nil || string(got) != want {
			t.Errorf("under node: %v\n%s\nwant:\n%s", err, got, want)
		}
	})
}
