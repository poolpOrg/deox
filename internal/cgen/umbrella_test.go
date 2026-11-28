package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestUmbrellaHeader imports testdata/umbrella's game/game.h, the
// headers internal/bind tests laid out as SDL3's are, as a package:
// its directory is bound with it, its event union is declared, filled
// by C through a pointer, read through pointers to its members, passed
// and returned by value and held in a struct, and its flags are
// constants. Under both backends, linked with the C that implements
// the header.
func TestUmbrellaHeader(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "game"), 0o755); err != nil {
		t.Fatal(err)
	}
	headers, _ := filepath.Glob("../bind/testdata/umbrella/game/*.h")
	for _, h := range headers {
		if err := copyFile(h, filepath.Join(dir, "game", filepath.Base(h))); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyFile("testdata/umbrella/main.dx", filepath.Join(dir, "main.dx")); err != nil {
		t.Fatal(err)
	}
	impl, err := os.ReadFile("testdata/umbrella/game.c")
	if err != nil {
		t.Fatal(err)
	}
	// The implementation joins the generated unit, which declares the
	// header's functions under names of its own and so does not clash.
	cImpl := strings.Replace("\n"+string(impl), `"game/game.h"`, `"`+filepath.Join(dir, "game", "game.h")+`"`, 1)
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, dir)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bins := map[string]string{"c": compileC(t, c+cImpl)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("the LLVM backend refuses the program: %v", err)
		}
		bins["llvm"] = compileLLVM(t, bc+cImpl, ll)
	}
	const want = "key 65\nkey 66\nmove 3 -4 1\nbound 207 48 1099511627776\n"
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(out) != want {
				t.Errorf("got %q, %v; want %q", out, err, want)
			}
		})
	}
}
