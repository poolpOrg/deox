package aljunalang

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// maxGoSource bounds a Go file the test reads; the largest in the tree
// is a small fraction of it.
const maxGoSource = 8 << 20

// TestGofmt fails listing every Go file of the repository that gofmt
// would change, so an unformatted file is caught by go test and not by
// whoever next runs gofmt -l. Agent worktrees under .claude, vendored
// code and testdata are not ours to format.
func TestGofmt(t *testing.T) {
	var unformatted []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".claude", ".git", "vendor", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxGoSource {
			t.Errorf("%s: %d bytes, too large to check", path, info.Size())
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out, err := format.Source(src)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		if !bytes.Equal(src, out) {
			unformatted = append(unformatted, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the repository: %v", err)
	}
	if len(unformatted) > 0 {
		t.Errorf("not gofmt-formatted; run gofmt -w on:\n  %s", strings.Join(unformatted, "\n  "))
	}
}
