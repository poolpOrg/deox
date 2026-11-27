package checker

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestTreeHashIsTheSameEverywhere: the hash of a tree is defined over
// slash-separated paths in their own order, and a link's target with
// slashes, so a module fetched on Windows hashes as it does on Linux.
// The expected value is computed here from that definition, with the
// order written out by hand: a system that orders by its own
// separator (a backslash sorts after "0" and "A", a slash before) or
// hashes a link's target as it stores it gets another.
func TestTreeHashIsTheSameEverywhere(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a-b/x":     "dash\n",
		"a/x":       "slash\n",
		"a0":        "digit\n",
		"a/b/deep":  "",
		"z.dx":      "fn main() { }\n",
		"a/b0":      "sibling of a directory\n",
		"a/b-1/y.z": "before the directory\n",
		// A capital that sorts after a slash and before a backslash;
		// not A/x beside a/x, which are one file on a disk that folds
		// case, as macOS's and Windows's do by default.
		"aZ": "capital\n",
	}
	for rel, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	order := []string{"a-b/x", "a/b-1/y.z", "a/b/deep", "a/b0", "a/x", "a0", "aZ"}
	links := true
	// The target is written as the system writes paths, and hashed
	// with slashes.
	if err := os.Symlink(filepath.FromSlash("a/b/deep"), filepath.Join(dir, "link")); err != nil {
		links = false
		t.Logf("no symbolic links here (%v): the tree is hashed without one", err)
	}
	h := sha256.New()
	for _, rel := range order {
		fmt.Fprintf(h, "%s\x00%d\x00%s", rel, len(files[rel]), files[rel])
	}
	if links {
		fmt.Fprintf(h, "link\x00link\x00a/b/deep\x00")
	}
	fmt.Fprintf(h, "z.dx\x00%d\x00%s", len(files["z.dx"]), files["z.dx"])
	want := "h1:" + hex.EncodeToString(h.Sum(nil))
	got, err := TreeHash(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("TreeHash = %s, want %s", got, want)
	}
}
