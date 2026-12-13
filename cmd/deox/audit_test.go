package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateAudit = flag.Bool("update-audit", false, "rewrite testdata/audit/*.golden from what deox audit prints")

// TestAudit runs deox audit over testdata/audit/app, whose dependencies
// call C, one of them in an unsafe block of a _linux.dx file, and dial,
// and compares the report and its -json form with the golden files.
// Every hosted target is checked whatever the host, so the report is
// the same on every machine.
func TestAudit(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		golden string
		json   bool
	}{{"audit.golden", false}, {"audit.json.golden", true}} {
		var out, errs bytes.Buffer
		if code := audit(std, "testdata/audit/app", c.json, &out, &errs); code != 0 {
			t.Fatalf("deox audit (json %v): exit %d\n%s", c.json, code, errs.String())
		}
		path := filepath.Join("testdata", "audit", c.golden)
		if *updateAudit {
			if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if out.String() != string(want) {
			t.Errorf("deox audit (json %v) differs from %s (go test ./cmd/deox -run TestAudit -update-audit rewrites it):\n%s", c.json, path, out.String())
		}
	}
	// The lines a reader looks for, so that a golden rewritten without
	// reading it cannot lose them.
	want, _ := os.ReadFile(filepath.Join("testdata", "audit", "audit.golden"))
	for _, line := range []string{
		"example.com/app (the root)",
		"fs      main.dx:8:34   os.read_file",
		"example.com/fast ../fast",
		"in fast.sum, 4 lines (android, linux)",
		"extern \"c\" fn strlen",
		"calls   fast.dx:10:22",
		"net     fetch.dx:6:26  net.dial",
		"not audited for wasi/wasm32",
	} {
		if !strings.Contains(string(want), line) {
			t.Errorf("the audit has no %q", line)
		}
	}

	var out, errs bytes.Buffer
	if code := audit(std, "testdata/audit/app/main.dx", false, &out, &errs); code != 2 || !strings.Contains(errs.String(), "name the directory") {
		t.Errorf("deox audit FILE: exit %d, %s", code, errs.String())
	}
	if code := auditCommand([]string{"-x", "."}, &out, &errs); code != 2 || !strings.Contains(errs.String(), "unknown flag -x") {
		t.Errorf("deox audit -x: exit %d, %s", code, errs.String())
	}
}

// TestAuditGrants runs deox audit over a copy of testdata/audit whose
// manifest grants fast what it uses and fetch nothing: each module is
// shown with its grant, the root as not checked and not charged what
// fast is trusted with, and fetch's dial is refused on standard error
// with an exit status of 1.
func TestAuditGrants(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(filepath.Join("testdata", "audit"))); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "app", "deox.mod")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, append(data, "allow example.com/fast ffi unsafe\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := audit(std, filepath.Join(root, "app"), false, &out, &errs); code != 1 {
		t.Fatalf("deox audit: exit %d, want 1\n%s", code, errs.String())
	}
	for _, want := range []string{"example.com/app (the root, not checked)", "example.com/fast ../fast (allowed: ffi unsafe)", "example.com/fetch ../fetch (allowed: none)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report has no %q:\n%s", want, out.String())
		}
	}
	// fast is trusted with C and unsafe, so the root is not charged them.
	if strings.Contains(out.String(), "fast.sum (") || strings.Contains(out.String(), "ffi     main.dx") {
		t.Errorf("the root is charged what fast is trusted with:\n%s", out.String())
	}
	for _, want := range []string{"example.com/fetch reaches the network, and deox.mod allows it nothing: no allow line names it", "1 grant(s) of deox.mod exceeded"} {
		if !strings.Contains(errs.String(), want) {
			t.Errorf("standard error has no %q:\n%s", want, errs.String())
		}
	}
}

// TestAuditJS audits a page program (docs/js.md): its extern "js"
// function is listed for wasi/wasm32 alone, with the file the page
// loads it from, and std/dom is charged ffi where it is named.
func TestAuditJS(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := audit(std, "testdata/audit/page", false, &out, &errs); code != 0 {
		t.Fatalf("deox audit: exit %d\n%s", code, errs.String())
	}
	path := filepath.Join("testdata", "audit", "page.golden")
	if *updateAudit {
		if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != string(want) {
		t.Errorf("deox audit differs from %s (go test ./cmd/deox -run TestAuditJS -update-audit rewrites it):\n%s", path, out.String())
	}
	for _, line := range []string{
		`extern "js" fn now_ms, from example.com/page/page_wasi.js (wasi)`,
		"dom.body (wasi)",
	} {
		if !strings.Contains(string(want), line) {
			t.Errorf("the audit has no %q", line)
		}
	}
}

// TestAuditWeb audits a page that fetches with std/web, both through
// web.get and through a request a client sends, and opens a WebSocket
// (docs/web-client.md):
// the audit charges net at each call that sends, for wasi/wasm32, the
// target that has a page to fetch from, and not at http.request, which
// only builds the request. A page that fetches is never shown without
// net.
func TestAuditWeb(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := audit(std, "testdata/audit/webfetch", false, &out, &errs); code != 0 {
		t.Fatalf("deox audit: exit %d\n%s", code, errs.String())
	}
	for _, want := range []string{
		"net     webfetch.dx:8:18   web.get (wasi)",
		"webfetch.dx:14:28  web.Client.send (wasi)",
		"webfetch.dx:18:19  web.dial (wasi)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the audit has no %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "http.request") {
		t.Errorf("the audit charges http.request, which sends nothing:\n%s", out.String())
	}
}
