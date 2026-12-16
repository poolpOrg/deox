package testrun

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Observe the real drivers in a temporary std tree. Only test observers
// are inserted: no ownership, secret types, cleanup or runtime changes.
func connectionLifetimeStd(t *testing.T) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "std")
	if err := os.CopyFS(dst, os.DirFS("../../std")); err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile("testdata/connection_lifetimes/probe.dx")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dst, "internal/connectionprobe")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probe.dx"), probe, 0644); err != nil {
		t.Fatal(err)
	}
	edit := func(path string, change func(string) string) {
		t.Helper()
		file := filepath.Join(dst, path)
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		s := change(string(b))
		if s == string(b) {
			t.Fatalf("observer anchor missing in %s", path)
		}
		// Place the import after existing build guards, next to another import.
		at := strings.Index(s, "import ")
		if at < 0 {
			t.Fatalf("no imports in %s", path)
		}
		s = s[:at] + "import lifetimeprobe \"internal/connectionprobe\"\n" + s[at:]
		if err := os.WriteFile(file, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	tags := map[string]map[string]string{
		"net/quic/endpoint.dx": {"fn socket_task(": "quic socket", "fn conn_task(": "quic connection", "fn listen_task(": "quic listener"},
		"net/http/server.dx":   {"pub fn (s: Server) serve_conn[": "http serve", "fn connection[": "http connection"},
		"net/https/https.dx":   {"fn connection[": "https connection"},
		"net/http2/client.dx":  {"fn client_task[": "http2 client"},
		"net/http2/server.dx":  {"fn (cfg: Server) serve_with[": "http2 server"},
		"net/http3/server.dx":  {"fn serve_conn_with[": "http3 server"},
		"net/http3/conn.dx":    {"fn qpack_writer(": "http3 qpack writer", "fn uni_streams(": "http3 uni", "fn control_stream(": "http3 control", "fn qpack_stream(": "http3 qpack reader"},
	}
	for path, roles := range tags {
		edit(path, func(s string) string {
			for prefix, role := range roles {
				re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(prefix) + `[^\n]*\{\n`)
				if len(re.FindAllStringIndex(s, -1)) != 1 {
					t.Fatalf("expected one %s in %s", prefix, path)
				}
				s = re.ReplaceAllStringFunc(s, func(line string) string { return line + "    lifetimeprobe.tag(\"" + role + "\")\n" })
			}
			return s
		})
	}
	edit("net/quic/conn.dx", func(s string) string {
		before := "                m.spaces[i].read = Some(keys(suite, read))"
		if strings.Count(s, before) != 1 {
			t.Fatal("QUIC secret observer anchor")
		}
		return strings.Replace(s, before, "                lifetimeprobe.quic_secret(read, suite.key_len(), i)\n                lifetimeprobe.quic_secret(write, suite.key_len(), i)\n"+before, 1)
	})
	edit("crypto/tls/tls.dx", func(s string) string {
		before := "        let p = SSL_new(ctx.raw)"
		if strings.Count(s, before) != 1 {
			t.Fatal("TLS observer anchor")
		}
		s = strings.Replace(s, before, `        SSL_CTX_set_keylog_callback(ctx.raw, lifetime_keylog)
        let suites = ffi.to_cstring("TLS_AES_128_GCM_SHA256")
        assert(SSL_CTX_set_ciphersuites(ctx.raw, suites.ptr()) == 1 as ffi.c_int, "test cipher suite")
`+before, 1)
		for _, role := range []struct{ prefix, name string }{
			{"pub fn (c: mut Conn) handshake()", "tls handshake"},
			{"pub fn (c: mut Conn) read(", "tls read"},
			{"pub fn (c: mut Conn) write(", "tls write"},
		} {
			re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(role.prefix) + `[^\n]*\{\n`)
			if len(re.FindAllStringIndex(s, -1)) != 1 {
				t.Fatalf("TLS observer %s", role.name)
			}
			s = re.ReplaceAllStringFunc(s, func(line string) string { return line + "    lifetimeprobe.tag(\"" + role.name + "\")\n" })
		}
		return s + `
extern "c" fn SSL_CTX_set_keylog_callback(ctx: *mut SSL_CTX, cb: extern "c" fn(*SSL, *ffi.c_char))
extern "c" fn SSL_CTX_set_ciphersuites(ctx: *mut SSL_CTX, suites: *ffi.c_char) -> ffi.c_int
fn lifetime_keylog(ssl: *SSL, line: *ffi.c_char) {
    unsafe { lifetimeprobe.keylog(ffi.from_cstring(line)) }
}
`
	})
	return dst
}

func TestConnectionLifetimeFrames(t *testing.T) {
	if testing.Short() {
		t.Skip("builds crypto frame probes on both backends and CPU paths")
	}
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("the read below a call is of Linux or macOS on amd64 or arm64")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_CPU", "")
	t.Setenv("DEOX_WORKERS", "1")
	t.Setenv("DEOX_STACK", "262144")
	t.Setenv("DEOX_TCC", "")
	std := connectionLifetimeStd(t)
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"fast", "release"} {
			t.Run(fmt.Sprintf("%s/%s", backend, mode), func(t *testing.T) {
				var out strings.Builder
				res, err := Run(Options{StdRoot: std, Backend: backend, Mode: mode, With: []string{"connection_frames"}, Timeout: 2 * time.Minute, Verbose: true, Run: regexp.MustCompile(`^connection_lifetime_`)}, filepath.Join(std, "net/https"), &out)
				t.Log(out.String())
				if err != nil {
					t.Fatalf("run: %v", err)
				}
				if res.Failed != 0 || res.Passed != 2 {
					t.Fatalf("%v: %d passed, %d failed", err, res.Passed, res.Failed)
				}
				rows := regexp.MustCompile(`(?m)^\s*LIFETIME (.+): stacks (\d+) references (\d+) pieces (\d+)$`).FindAllStringSubmatch(out.String(), -1)
				want := map[string]bool{"control": true, "http closed": true}
				for _, protocol := range []string{"quic", "http/1.1", "h2", "h3"} {
					want[protocol+" closed"] = true
					want[protocol+" cancelled"] = true
				}
				for _, row := range rows {
					if !want[row[1]] {
						t.Errorf("unexpected or repeated row %q", row[1])
					}
					delete(want, row[1])
					pieces := "0"
					if row[1] == "control" {
						pieces = "4"
					}
					if row[4] != pieces {
						t.Errorf("%s: %s pieces, want %s", row[1], row[4], pieces)
					}
				}
				if len(want) != 0 {
					t.Errorf("missing rows: %v", want)
				}

			})
		}
	}
}
