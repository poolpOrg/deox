package doc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCommandTarget documents a package for another platform: the
// files its name suffixes and its @build conditions select there.
func TestCommandTarget(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sep")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"sep.dx":         "// Path separators.\n\n/// Everywhere.\npub fn join() -> string\n",
		"sep_windows.dx": "/// A backslash.\npub fn windows_only() -> string\n",
		"sep_linux.dx":   "/// A slash.\npub fn linux_only() -> string\n",
		"bsd.dx":         "@build(os == \"openbsd\" || os == \"freebsd\")\n\n/// Either BSD.\npub fn bsd_only() -> string\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		target string
		has    string
		lacks  []string
	}{
		{"windows/amd64", "windows_only", []string{"linux_only", "bsd_only"}},
		{"linux/arm64", "linux_only", []string{"windows_only", "bsd_only"}},
		{"openbsd/amd64", "bsd_only", []string{"windows_only", "linux_only"}},
	} {
		out, errs, status := run(t, "-target", tc.target, dir)
		if status != 0 || errs != "" {
			t.Fatalf("deox doc -target %s: status %d, stderr %q", tc.target, status, errs)
		}
		if !strings.Contains(out, tc.has) || !strings.Contains(out, "join") {
			t.Errorf("-target %s lacks %s or join:\n%s", tc.target, tc.has, out)
		}
		for _, name := range tc.lacks {
			if strings.Contains(out, name) {
				t.Errorf("-target %s documents %s:\n%s", tc.target, name, out)
			}
		}
	}
	// The environment names the default, and the flag wins over it.
	t.Setenv("DEOX_OS", "windows")
	if out, _, status := run(t, dir); status != 0 || !strings.Contains(out, "windows_only") {
		t.Errorf("with DEOX_OS=windows: status %d:\n%s", status, out)
	}
	if out, _, status := run(t, "-target", "linux/amd64", dir); status != 0 || !strings.Contains(out, "linux_only") {
		t.Errorf("-target over DEOX_OS: status %d:\n%s", status, out)
	}
	// A target that is none is refused, with the ones there are.
	if _, errs, status := run(t, "-target", "plan9/mips", dir); status != 2 || !strings.Contains(errs, "plan9") {
		t.Errorf("-target plan9/mips: status %d, stderr %q", status, errs)
	}
}

// TestCommandTargetStd documents the whole standard library for
// targets where @build conditions, not file names, leave packages out:
// a package that no file of is built for the target is not listed, and
// the rest are documented (std/audio has no file for wasi/wasm32 or
// none/*, by @build alone). Before, a file with no platform suffix whose
// @build leaves the target out (std/audio's audio.dx) made the directory
// a package, and the run stopped at it.
func TestCommandTargetStd(t *testing.T) {
	for _, tc := range []struct {
		target, lacks string
	}{
		{"wasi/wasm32", "audio.html"},
		{"none/amd64", "audio.html"},
		{"none/arm", "audio.html"},
		{"linux/arm", "gpu.html"},
	} {
		out := t.TempDir()
		_, errs, status := run(t, "-target", tc.target, "-html", "-o", out, "std")
		if status != 0 || errs != "" {
			t.Errorf("deox doc -target %s -html std: status %d, stderr %q", tc.target, status, errs)
			continue
		}
		if _, err := os.Stat(filepath.Join(out, "ffi.html")); err != nil {
			t.Errorf("-target %s: no page for ffi: %v", tc.target, err)
		}
		if _, err := os.Stat(filepath.Join(out, tc.lacks)); err == nil {
			t.Errorf("-target %s: a page %s, for a package not built there", tc.target, tc.lacks)
		}
	}
}

// TestCommandTestFilesOnly: deox doc of a directory whose .dx files are
// all tests says that is why there is nothing to document, where it
// said "no .dx file is selected there" (#2331).
func TestCommandTestFilesOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "only")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "only_test.dx"), []byte("@test fn t() { }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs, status := run(t, dir)
	const want = "holds only test files (1, only_test.dx), which deox doc does not document"
	if status == 0 || !strings.Contains(errs, want) {
		t.Errorf("deox doc %s: status %d, want %q in:\n%s", dir, status, want, errs)
	}
}
