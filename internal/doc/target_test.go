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
		"sep.aj":         "// Path separators.\n\n/// Everywhere.\npub fn join() -> string\n",
		"sep_windows.aj": "/// A backslash.\npub fn windows_only() -> string\n",
		"sep_linux.aj":   "/// A slash.\npub fn linux_only() -> string\n",
		"bsd.aj":         "@build(os == \"openbsd\" || os == \"freebsd\")\n\n/// Either BSD.\npub fn bsd_only() -> string\n",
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
			t.Fatalf("aljuna doc -target %s: status %d, stderr %q", tc.target, status, errs)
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
	t.Setenv("ALJUNA_OS", "windows")
	if out, _, status := run(t, dir); status != 0 || !strings.Contains(out, "windows_only") {
		t.Errorf("with ALJUNA_OS=windows: status %d:\n%s", status, out)
	}
	if out, _, status := run(t, "-target", "linux/amd64", dir); status != 0 || !strings.Contains(out, "linux_only") {
		t.Errorf("-target over ALJUNA_OS: status %d:\n%s", status, out)
	}
	// A target that is none is refused, with the ones there are.
	if _, errs, status := run(t, "-target", "plan9/mips", dir); status != 2 || !strings.Contains(errs, "plan9") {
		t.Errorf("-target plan9/mips: status %d, stderr %q", status, errs)
	}
}
