package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/jsstrip"
)

// TestWebJSComments: deox web writes the host and the standard
// library's JavaScript without their comments (internal/jsstrip), and
// deox web -g as the repository has them. The host is the one for two
// modules (cgen.WebHostBoth); under -asyncify, the Asyncify one alone.
func TestWebJSComments(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	src, err := filepath.Abs(filepath.Join("testdata", "uiburst"))
	if err != nil {
		t.Fatal(err)
	}
	ui, err := os.ReadFile(filepath.Join("..", "..", "std", "ui", "ui_wasi.js"))
	if err != nil {
		t.Fatal(err)
	}
	cache, dir := t.TempDir(), t.TempDir()
	for _, c := range []struct {
		name  string
		flags []string
		host  string
		ui    string
	}{
		{"deox web", nil, jsstrip.Strip(cgen.WebHostBoth()), jsstrip.Strip(string(ui))},
		{"deox web -g", []string{"-g"}, cgen.WebHostBoth(), string(ui)},
		{"deox web -asyncify", []string{"-asyncify"}, jsstrip.Strip(cgen.WebHostFor(false)), jsstrip.Strip(string(ui))},
	} {
		out := filepath.Join(dir, c.name)
		args := append(append([]string{"web"}, c.flags...), "-o", out, src)
		if o, errs, code := cli(t, cache, dir, "", args...); code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", c.name, code, o, errs)
		}
		for file, want := range map[string]string{"deox_host.js": c.host, filepath.Join("js", "ui", "ui_wasi.js"): c.ui} {
			got, err := os.ReadFile(filepath.Join(out, file))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Errorf("%s wrote %s of %d bytes, want %d", c.name, file, len(got), len(want))
			}
		}
	}
}
