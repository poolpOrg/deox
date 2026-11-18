// Package aljunalang carries the standard library inside the toolchain:
// the std tree is embedded in the aljuna binary and unpacked once per
// version into the user's cache, so a built compiler needs no source
// tree beside it (SPEC §8.2).
package aljunalang

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

//go:embed std
var std embed.FS

// StdRoot returns a directory holding this toolchain's standard library,
// unpacking the embedded copy into cacheDir on first use. The directory
// is named by a hash of the contents, so a new toolchain never reads an
// old library and two toolchains can share a cache.
func StdRoot(cacheDir string) (string, error) {
	var paths []string
	fs.WalkDir(std, "std", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, p)
		}
		return nil
	})
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		data, _ := std.ReadFile(p)
		fmt.Fprintf(h, "%s\x00%d\x00", p, len(data))
		h.Write(data)
	}
	key := hex.EncodeToString(h.Sum(nil))[:16]
	root := filepath.Join(cacheDir, "std", key)
	if st, err := os.Stat(filepath.Join(root, "prelude")); err == nil && st.IsDir() {
		return root, nil
	}
	// Unpack beside the final name and rename into place, so a concurrent
	// build never sees a half-written tree.
	tmp := fmt.Sprintf("%s.%d", root, os.Getpid())
	for _, p := range paths {
		rel, _ := filepath.Rel("std", filepath.FromSlash(p))
		dst := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		data, _ := std.ReadFile(p)
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, root); err != nil {
		if st, err2 := os.Stat(filepath.Join(root, "prelude")); err2 == nil && st.IsDir() {
			os.RemoveAll(tmp) // another process won the race
			return root, nil
		}
		return "", err
	}
	return root, nil
}
