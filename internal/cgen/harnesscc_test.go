package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestHarnessHonoursCC: the harness builds with $CC when it is set, as
// the driver does, and with cc from PATH when it is not (#1708): a fake
// cc and a fake $CC, each a script that notes its name and runs the
// real compiler, show which one compiled the program.
func TestHarnessHonoursCC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fakes are shell scripts")
	}
	needCC(t)
	real := target.HostCCEnv(target.OnPath)
	realPath, err := lookPathFrom(real)
	if err != nil {
		t.Skip("no C compiler")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	fake := func(name string) string {
		p := filepath.Join(dir, name)
		script := "#!/bin/sh\necho " + name + " >> " + log + "\nexec " + realPath + " \"$@\"\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fake("cc")
	fakeCC := fake("thecc")
	src := `fn main() => println("hi")`
	build := func(t *testing.T) string {
		os.Remove(log)
		// A program of its own each time, so that no build the run
		// shares already holds it.
		c := generateFile(t, "cc.dx", "", []byte(src+"\n// "+t.Name()+"\n"))
		compileC(t, c)
		data, _ := os.ReadFile(log)
		return strings.TrimSpace(string(data))
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Run("CC set", func(t *testing.T) {
		t.Setenv("CC", fakeCC)
		got := build(t)
		if !strings.Contains(got, "thecc") || strings.Contains(got, "\ncc") || strings.HasPrefix(got, "cc") {
			t.Errorf("with CC set, the calls were %q: want $CC's alone", got)
		}
	})
	t.Run("CC unset", func(t *testing.T) {
		t.Setenv("CC", "")
		got := build(t)
		if !strings.HasPrefix(got, "cc") || strings.Contains(got, "thecc") {
			t.Errorf("with CC unset, the calls were %q: want cc's from PATH", got)
		}
	})
}

// lookPathFrom is the absolute path of the compiler named, before PATH
// is changed.
func lookPathFrom(name string) (string, error) {
	if filepath.IsAbs(name) {
		return name, nil
	}
	return exec.LookPath(name)
}
