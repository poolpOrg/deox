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
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/checker"
)

const postgresSessionWant = `inserted 1 and 1
the same name again: constraint 23505: duplicate key value violates unique constraint "item_name_key"
a syntax error: database 42601: syntax error at or near "selec"
too few arguments: arguments : the statement takes 1 parameters and 0 were given
a text with a NUL: arguments : a text with a NUL byte, which PostgreSQL does not store
1 lamp at 19.99, stock 3, photo 6 bytes, added 2026-11-19T18:30:15Z, tags {"a": [1, 2]}
2 désk'; drop table item; -- at 250.00, stock none, photo 0 bytes, added 2026-11-19T18:30:15Z, tags none
true -32768 2147483647 -9223372036854775808 1.5 0.1 -12345678901234567890.123456789
héllo 🇫🇷 varchar 3 2026-02-28T00:00:00Z 2026-11-19T18:30:15Z 2026-11-19T18:30:15Z
a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11 {"k": null} {1,2,3}
true true NaN 10000000000000000000000000000000000000000 infinity true 0
a savepoint that fails: constraint 23505: duplicate key value violates unique constraint "item_name_key"
a transaction that fails: norows : the query returned no row
2 items, 3 in stock
20000 rows, sum 200010000
a statement past its deadline: cancelled 57014: canceling statement due to user request
stopped early: true
and the connection still answers: 2
`

// postgresBin finds the directory of the server's programs: on PATH,
// or where Debian and Ubuntu keep them.
func postgresBin() string {
	if p, err := exec.LookPath("initdb"); err == nil {
		return filepath.Dir(p)
	}
	found, _ := filepath.Glob("/usr/lib/postgresql/*/bin/initdb")
	if len(found) == 0 {
		return ""
	}
	return filepath.Dir(found[len(found)-1])
}

// startPostgres runs a private server in a temporary directory, on a
// loopback port, with a certificate made here; it is stopped and
// removed when the test ends. The server refuses to run as root, so a
// root test runs it as the system's postgres user through runuser(1).
// It returns the port and the path of the certificate, which is its
// own authority.
func startPostgres(t *testing.T) (port int, rootCert string) {
	t.Helper()
	bin := postgresBin()
	if bin == "" {
		t.Skip("no PostgreSQL server here (apt-get install postgresql): std/database/postgres is tested against a real one")
	}
	dir, err := os.MkdirTemp("", "deox-pg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var as []string
	if os.Geteuid() == 0 {
		u, err := user.Lookup("postgres")
		runuser, lookErr := exec.LookPath("runuser")
		if err != nil || lookErr != nil {
			t.Skip("running as root without a postgres user and runuser(1) to run the server as")
		}
		as = []string{runuser, "-u", "postgres", "--"}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		t.Cleanup(func() {})
		defer func() {
			// Everything written below belongs to the server's user.
			filepath.Walk(dir, func(p string, _ os.FileInfo, _ error) error { return os.Chown(p, uid, gid) })
		}()
		if err := os.Chown(dir, uid, gid); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	command := func(name string, args ...string) *exec.Cmd {
		full := append(append([]string{}, as...), append([]string{filepath.Join(bin, name)}, args...)...)
		cmd := exec.Command(full[0], full[1:]...)
		cmd.Dir = dir
		return cmd
	}

	// A certificate for localhost, signed by itself.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	rootCert = filepath.Join(dir, "server.crt")
	keyFile := filepath.Join(dir, "server.key")
	pwFile := filepath.Join(dir, "pw")
	for name, data := range map[string][]byte{
		rootCert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyFile:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		pwFile:   []byte("s3cret-pw\n"),
	} {
		mode := os.FileMode(0o644)
		if name == keyFile {
			mode = 0o600
		}
		if err := os.WriteFile(name, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	if len(as) > 0 {
		u, _ := user.Lookup("postgres")
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		for _, f := range []string{rootCert, keyFile, pwFile} {
			if err := os.Chown(f, uid, gid); err != nil {
				t.Fatal(err)
			}
		}
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port = l.Addr().(*net.TCPAddr).Port
	l.Close()

	data := filepath.Join(dir, "data")
	if out, err := command("initdb", "-D", data, "-U", "app", "--pwfile="+pwFile, "--auth-host=scram-sha-256", "--auth-local=trust").CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v\n%s", err, out)
	}
	// initdb stored the password for SCRAM. The md5 method in pg_hba.conf
	// takes a password stored either way, so that the role made below,
	// stored as MD5, is asked for MD5 and the first one for SCRAM.
	hba := filepath.Join(data, "pg_hba.conf")
	rules, err := os.ReadFile(hba)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hba, []byte(strings.ReplaceAll(string(rules), "scram-sha-256", "md5")), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := fmt.Sprintf("-p %d -c listen_addresses=127.0.0.1 -c unix_socket_directories=%s -c ssl=on -c ssl_cert_file=%s -c ssl_key_file=%s -c fsync=off",
		port, dir, rootCert, keyFile)
	if out, err := command("pg_ctl", "-D", data, "-l", filepath.Join(dir, "log"), "-w", "-o", opts, "start").CombinedOutput(); err != nil {
		log, _ := os.ReadFile(filepath.Join(dir, "log"))
		t.Fatalf("pg_ctl start: %v\n%s\n%s", err, out, log)
	}
	t.Cleanup(func() { command("pg_ctl", "-D", data, "-m", "immediate", "-w", "stop").Run() })
	sql := "set password_encryption = 'md5'; create role legacy login password 'old-pw';"
	if out, err := command("psql", "-h", dir, "-p", strconv.Itoa(port), "-U", "app", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-c", sql).CombinedOutput(); err != nil {
		t.Fatalf("psql: %v\n%s", err, out)
	}
	return port, rootCert
}

// TestPostgresProgram starts a PostgreSQL server and runs
// testdata/postgres.dx against it under both backends: SCRAM-SHA-256
// in clear and over TLS, with and without checking the certificate,
// a wrong password, MD5 refused unless allowed, every common type both
// ways, a constraint violation with its SQLSTATE, a transaction and a
// savepoint rolled back, twenty thousand rows, and a statement
// cancelled at its deadline.
func TestPostgresProgram(t *testing.T) {
	slow(t, "starts a PostgreSQL server")
	needCC(t)
	if !haveLibrary(t, "ssl") || !haveLibrary(t, "crypto") {
		t.Skip("std/database/postgres imports std/crypto/tls, which binds OpenSSL, and this machine has none to link")
	}
	port, rootCert := startPostgres(t)
	src, err := os.ReadFile("testdata/postgres.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "postgres.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bins := map[string]string{"c": compileC(t, c, Links(info)...)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("the LLVM backend refuses the program: %v", err)
		}
		bins["llvm"] = compileLLVMWith(t, bc, ll, Links(info)...)
	}
	url := func(user, password, host, query string) string {
		return fmt.Sprintf("postgres://%s:%s@%s:%d/postgres%s", user, password, host, port, query)
	}
	for backend, bin := range bins {
		t.Run("session/"+backend, func(t *testing.T) {
			out, err := exec.Command(bin, "session", url("app", "s3cret-pw", "localhost", "?sslmode=verify-full&sslrootcert="+rootCert)).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if string(out) != postgresSessionWant {
				t.Errorf("got:\n%s\nwant:\n%s", out, postgresSessionWant)
			}
		})
	}
	bin := bins["c"]
	for _, tc := range []struct {
		name, mode, url string
		want            string // a part of the one line printed
	}{
		{"scram in clear", "connect", url("app", "s3cret-pw", "127.0.0.1", ""), "connected as app: 42"},
		{"scram over tls, unverified", "connect", url("app", "s3cret-pw", "127.0.0.1", "?sslmode=require"), "connected as app: 42"},
		{"scram over tls, verified", "connect", url("app", "s3cret-pw", "localhost", "?sslmode=verify-full&sslrootcert="+rootCert), "connected as app: 42"},
		{"an authority that is not trusted", "connect", url("app", "s3cret-pw", "localhost", "?sslmode=verify-full"), "connection : the TLS handshake"},
		{"a wrong password", "connect", url("app", "wrong", "127.0.0.1", ""), "connection 28P01: password authentication failed"},
		{"a role that does not exist", "connect", url("nobody", "x", "127.0.0.1", ""), "connection 28P01"},
		{"md5 refused unless allowed", "connect", url("legacy", "old-pw", "127.0.0.1", ""), "hashed with MD5, which the options do not allow"},
		{"md5 when allowed", "md5", url("legacy", "old-pw", "127.0.0.1", ""), "connected as legacy: 42"},
		{"a database that does not exist", "connect", fmt.Sprintf("postgres://app:s3cret-pw@127.0.0.1:%d/nowhere", port), "database 3D000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, _ := exec.Command(bin, tc.mode, tc.url).CombinedOutput()
			if !strings.Contains(string(out), tc.want) || strings.Count(string(out), "\n") != 1 {
				t.Errorf("got %q, want a line with %q", out, tc.want)
			}
		})
	}
}
