package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/jsstrip"
	"github.com/poolpOrg/deox/internal/wasmbuild"
)

// TestWebJSComments: deox web writes the host and the standard
// library's JavaScript without their comments (internal/jsstrip), and
// deox web -g as the repository has them. The host is the one for two
// modules (cgen.WebHostBoth); under -asyncify, the Asyncify one alone.
// Without -g it has only the WASI functions the modules import
// (cgen.WebHostOnly).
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
		name    string
		flags   []string
		host    string
		ui      string
		modules []string
	}{
		{"deox web", nil, cgen.WebHostBoth(), jsstrip.Strip(string(ui)), []string{"app.wasm", "app.jspi.wasm"}},
		{"deox web -g", []string{"-g"}, cgen.WebHostBoth(), string(ui), nil},
		{"deox web -asyncify", []string{"-asyncify"}, cgen.WebHostFor(false), jsstrip.Strip(string(ui)), []string{"app.wasm"}},
	} {
		out := filepath.Join(dir, c.name)
		args := append(append([]string{"web"}, c.flags...), "-o", out, src)
		if o, errs, code := cli(t, cache, dir, "", args...); code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", c.name, code, o, errs)
		}
		if c.modules != nil {
			var modules []string
			for _, m := range c.modules {
				modules = append(modules, filepath.Join(out, m))
			}
			imported, err := pageWASI(modules)
			if err != nil {
				t.Fatal(err)
			}
			c.host = jsstrip.Strip(cgen.WebHostOnly(c.host, keptWASI(imported)))
			// Every WASI function a module imports that the host has
			// is in the page's: none is ENOSYS for the trim.
			got, err := os.ReadFile(filepath.Join(out, "deox_host.js"))
			if err != nil {
				t.Fatal(err)
			}
			has := map[string]bool{}
			for _, name := range cgen.HostWASINames() {
				has[name] = true
			}
			for _, m := range modules {
				data, err := os.ReadFile(m)
				if err != nil {
					t.Fatal(err)
				}
				names, err := wasmbuild.ImportedFuncs(data, "wasi_snapshot_preview1")
				if err != nil {
					t.Fatal(err)
				}
				if !names["fd_write"] {
					t.Errorf("%s: %s imports no fd_write: the check reads no imports", c.name, filepath.Base(m))
				}
				for name := range names {
					if has[name] && !strings.Contains(string(got), name+"(") && !strings.Contains(string(got), name+":") {
						t.Errorf("%s: %s imports %s, which the page's host does not define", c.name, filepath.Base(m), name)
					}
				}
			}
			if strings.Contains(string(got), "path_open") {
				t.Errorf("%s: the page's host has path_open, which no module of the page imports", c.name)
			}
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

// TestKeptWASI: a page's host keeps the WASI functions of the host's
// that a module imports, in the host's order, and nothing for a name
// the host has no function for, which stays ENOSYS (deox_host.js).
func TestKeptWASI(t *testing.T) {
	got := keptWASI(map[string]bool{"proc_exit": true, "fd_write": true, "sock_accept": true})
	if strings.Join(got, " ") != "proc_exit fd_write" {
		t.Errorf("keptWASI = %v, want [proc_exit fd_write]", got)
	}
	if got := keptWASI(nil); len(got) != 0 {
		t.Errorf("keptWASI of no imports = %v", got)
	}
}

// TestTrimLost: deox web refuses a page whose cut host lost a WASI
// function a module imports and the whole host defines, a bug of the
// cut's; a function the host has none of (sock_accept) is not lost,
// being ENOSYS either way.
func TestTrimLost(t *testing.T) {
	imported := map[string]bool{"fd_write": true, "proc_exit": true, "sock_accept": true}
	whole := cgen.WebHostBoth()
	_, kept := cgen.WebHostCut(whole, keptWASI(imported))
	if lost := trimLost(kept, imported); len(lost) != 0 {
		t.Errorf("the right cut lost %v", lost)
	}
	_, kept = cgen.WebHostCut(whole, []string{"proc_exit"})
	if lost := trimLost(kept, imported); strings.Join(lost, " ") != "fd_write" {
		t.Errorf("a cut without fd_write lost %v, want [fd_write]", lost)
	}
}
