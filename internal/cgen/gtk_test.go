package cgen

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/modget"
)

// TestGTKSample drives examples/gtk, docs/gui.md's sample, over the
// github.com/poolpOrg/deox-gtk module its deox.lock pins: three clicks
// through gtk_widget_activate, then a URL fetched from an in-process
// server in a task and posted back to the main thread, each read back
// from a label, under both backends. It needs GTK 4 and a display (CI
// runs it under xvfb-run), and the network to fetch the module.
func TestGTKSample(t *testing.T) {
	if testing.Short() {
		t.Skip("fetches github.com/poolpOrg/deox-gtk")
	}
	needCC(t)
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	if exec.Command("pkg-config", "--exists", "gtk4").Run() != nil {
		t.Skip("the sample imports gtk/gtk.h, and pkg-config knows no gtk4 here")
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("the sample opens a window, and there is no display (run it under xvfb-run)")
	}
	t.Setenv("DEOX_CACHE", t.TempDir())
	dir, err := filepath.Abs("../../examples/gtk")
	if err != nil {
		t.Fatal(err)
	}
	if err := modget.Download(dir, io.Discard); err != nil {
		t.Fatalf("deox mod download: %v", err)
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, dir)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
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
		bins["llvm"] = compileLLVM(t, bc, ll, Links(info)...)
	}
	const want = "count: 3 clicks\nanswer: 200 hello from /deox\ntitle: deox counter\n"
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			out, err := exec.Command(bin, "selftest").CombinedOutput()
			if err != nil || string(out) != want {
				t.Errorf("got %q, %v; want %q", out, err, want)
			}
		})
	}
}
