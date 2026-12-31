package target

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestPlaceCached: the first entry put at a name stays, whatever a second
// build puts after it, and the second's file goes; an empty entry is
// replaced; a name with nothing at it takes the file (#2415). Where the
// file system makes no hard link, the file is renamed into place.
func TestPlaceCached(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	dst := filepath.Join(dir, "entry.o")
	if err := PlaceCached(put("a.tmp", "first, the longer"), dst); err != nil {
		t.Fatal(err)
	}
	if got := read(dst); got != "first, the longer" {
		t.Fatalf("a name with nothing at it holds %q", got)
	}
	held, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := PlaceCached(put("b.tmp", "second"), dst); err != nil {
		t.Fatal(err)
	}
	if got := read(dst); got != "first, the longer" {
		t.Errorf("the second build's file replaced the first's: the entry holds %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.tmp")); !os.IsNotExist(err) {
		t.Errorf("the second build's file is left beside the entry: %v", err)
	}
	st, _ := held.Stat()
	named, _ := os.Stat(dst)
	if !os.SameFile(st, named) {
		t.Errorf("the file a reader holds is no longer the one named %s", dst)
	}
	empty := put("empty.o", "")
	if err := PlaceCached(put("c.tmp", "filled"), empty); err != nil {
		t.Fatal(err)
	}
	if got := read(empty); got != "filled" {
		t.Errorf("an empty entry was kept: it holds %q", got)
	}
	// No hard links (FAT, some network and FUSE file systems): renamed
	// into place, over what is there, as before #2415.
	linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: errors.ErrUnsupported} }
	defer func() { linkFile = os.Link }()
	nolink := filepath.Join(dir, "nolink.o")
	if err := PlaceCached(put("d.tmp", "renamed"), nolink); err != nil {
		t.Fatal(err)
	}
	if got := read(nolink); got != "renamed" {
		t.Errorf("without hard links, the entry holds %q", got)
	}
	if err := PlaceCached(put("e.tmp", "over it"), nolink); err != nil {
		t.Fatal(err)
	}
	if got := read(nolink); got != "over it" {
		t.Errorf("without hard links, a second file is renamed over the first; the entry holds %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "e.tmp")); !os.IsNotExist(err) {
		t.Errorf("the renamed file is left under its own name: %v", err)
	}
}
