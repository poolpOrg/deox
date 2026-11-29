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

// TestLlamaCpp runs examples/llamacpp (docs/tensors.md, step 8), which
// binds llama.h when it is checked and generates through llama.cpp's
// own library, on TestLlama's two models: its prompt tokens and greedy
// tokens are examples/llama's, llamaWant and llamaQ8Want. Skipped,
// saying so, when clang does not find llama.h.
func TestLlamaCpp(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	findLlama(t)
	dir := t.TempDir()
	models := map[string]string{"f32": filepath.Join(dir, "tiny.gguf"), "q8": filepath.Join(dir, "tiny-q8.gguf")}
	for kind, path := range models {
		if err := os.WriteFile(path, llamaGGUF(kind == "q8"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, "../../examples/llamacpp")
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
			for kind, want := range map[string]string{"f32": llamaWant, "q8": llamaQ8Want} {
				out, err := exec.Command(bin, models[kind], llamaPrompt).CombinedOutput()
				if err != nil {
					t.Fatalf("llamacpp %s: %v\n%s", kind, err, out)
				}
				if string(out) != want {
					t.Errorf("%s model:\n%s\nwant, examples/llama's:\n%s", kind, out, want)
				}
			}
		})
	}
}

// findLlama skips the test unless clang finds llama.h, looking in
// Homebrew's prefix on macOS when the environment does not say where.
func findLlama(t *testing.T) {
	t.Helper()
	has := func() bool {
		cmd := exec.Command("clang", "-x", "c", "-E", "-o", os.DevNull, "-")
		cmd.Stdin = strings.NewReader("#include <llama.h>\n")
		return cmd.Run() == nil
	}
	if has() {
		return
	}
	if runtime.GOOS == "darwin" {
		for _, prefix := range []string{"/opt/homebrew", "/usr/local"} {
			if _, err := os.Stat(filepath.Join(prefix, "include", "llama.h")); err == nil {
				t.Setenv("CPATH", joinPath(os.Getenv("CPATH"), filepath.Join(prefix, "include")))
				t.Setenv("LIBRARY_PATH", joinPath(os.Getenv("LIBRARY_PATH"), filepath.Join(prefix, "lib")))
				if has() {
					return
				}
			}
		}
	}
	t.Skip("no llama.cpp: clang does not find llama.h (set $CPATH and $LIBRARY_PATH)")
}
