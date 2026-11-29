package main

import (
	"debug/pe"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestWindowsGUI: deox build -gui links a Windows program for the GUI
// subsystem, and a program built without it is a console one, as the
// PE header says.
func TestWindowsGUI(t *testing.T) {
	t.Parallel()
	var args []string
	if target.Host().OS != "windows" {
		mingwGCC(t)
		args = []string{"-target", "windows/amd64"}
	}
	src, err := filepath.Abs("../../examples/hello/hello.dx")
	if err != nil {
		t.Fatal(err)
	}
	cache := sharedCache(t)
	for _, c := range []struct {
		flags []string
		want  uint16
	}{
		{nil, pe.IMAGE_SUBSYSTEM_WINDOWS_CUI},
		{[]string{"-gui"}, pe.IMAGE_SUBSYSTEM_WINDOWS_GUI},
	} {
		exe := filepath.Join(t.TempDir(), "hello.exe")
		cmd := exec.Command(driver(t), append(append(append([]string{"build"}, c.flags...), args...), "-o", exe, src)...)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "CC=")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("deox build %v: %v\n%s", c.flags, err, out)
		}
		f, err := pe.Open(exe)
		if err != nil {
			t.Fatal(err)
		}
		var got uint16
		switch h := f.OptionalHeader.(type) {
		case *pe.OptionalHeader64:
			got = h.Subsystem
		case *pe.OptionalHeader32:
			got = h.Subsystem
		}
		f.Close()
		if got != c.want {
			t.Errorf("deox build %v: subsystem %d, want %d", c.flags, got, c.want)
		}
	}
}

// TestGUILibraryRefused: a library has no subsystem of its own.
func TestGUILibraryRefused(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"c-archive", "c-shared"} {
		out, err := exec.Command(driver(t), "build", "-gui", "-buildmode="+mode, "testdata/carchive/greet").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "-gui links a program, and -buildmode="+mode+" builds a library") {
			t.Errorf("-gui -buildmode=%s: %v\n%s", mode, err, out)
		}
	}
}

// skipGTKExample skips examples/gtk in a test that builds every example
// for target: it is a GTK 4 window over a module fetched by deox get
// (docs/gui.md, step 6), which no Windows, Android or iOS toolchain
// here has. internal/cgen's TestGTKSample builds and drives it.
func skipGTKExample(t *testing.T, name, target string) {
	t.Helper()
	if name == "gtk" {
		t.Skipf("a GTK 4 window, which %s has no GTK for", target)
	}
}
