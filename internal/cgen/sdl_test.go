package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestSDLMainThread imports SDL3's own SDL3/SDL.h and makes a window
// inside runtime.main_thread (testdata/sdl/window), under both
// backends: on macOS a hidden Cocoa window, which AppKit takes on the
// first thread only, elsewhere SDL's offscreen driver. On macOS the
// same SDL_Init outside main_thread (testdata/sdl/worker) runs on a
// worker and SDL refuses it. It skips where SDL3 is not installed:
// clang finds SDL3/SDL.h through $CPATH and the linker libSDL3 through
// $LIBRARY_PATH, or Homebrew's prefix on macOS.
func TestSDLMainThread(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	findSDL(t)
	run := func(t *testing.T, dir, want string) {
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
		for backend, bin := range bins {
			t.Run(backend, func(t *testing.T) {
				cmd := exec.Command(bin)
				if runtime.GOOS != "darwin" {
					cmd.Env = append(os.Environ(), "SDL_VIDEO_DRIVER=offscreen")
				}
				out, err := cmd.CombinedOutput()
				if err != nil || !strings.HasPrefix(string(out), want) {
					t.Errorf("got %q, %v; want %q", out, err, want)
				}
			})
		}
	}
	driver := "offscreen"
	if runtime.GOOS == "darwin" {
		driver = "cocoa"
	}
	t.Run("window", func(t *testing.T) { run(t, "testdata/sdl/window", "window "+driver+"\n") })
	if runtime.GOOS == "darwin" {
		t.Run("worker", func(t *testing.T) { run(t, "testdata/sdl/worker", "refused: ") })
	}
}

// findSDL skips the test unless clang finds SDL3/SDL.h, looking in
// Homebrew's prefix on macOS when the environment does not say where.
func findSDL(t *testing.T) {
	t.Helper()
	has := func() bool {
		cmd := exec.Command("clang", "-x", "c", "-E", "-o", os.DevNull, "-")
		cmd.Stdin = strings.NewReader("#include <SDL3/SDL.h>\n")
		return cmd.Run() == nil
	}
	if has() {
		return
	}
	if runtime.GOOS == "darwin" {
		for _, prefix := range []string{"/opt/homebrew", "/usr/local"} {
			if _, err := os.Stat(filepath.Join(prefix, "include", "SDL3", "SDL.h")); err == nil {
				t.Setenv("CPATH", joinPath(os.Getenv("CPATH"), filepath.Join(prefix, "include")))
				t.Setenv("LIBRARY_PATH", joinPath(os.Getenv("LIBRARY_PATH"), filepath.Join(prefix, "lib")))
				if has() {
					return
				}
			}
		}
	}
	t.Skip("no SDL3: clang does not find SDL3/SDL.h (set $CPATH and $LIBRARY_PATH)")
}

func joinPath(list, dir string) string {
	if list == "" {
		return dir
	}
	return list + string(os.PathListSeparator) + dir
}
