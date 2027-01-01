// Package deox carries the standard library inside the toolchain:
// the std tree is embedded in the deox binary and unpacked once per
// version into the user's cache, so a built compiler needs no source
// tree beside it (SPEC §8.2).
package deox

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

//go:embed std
var std embed.FS

// StdRoot returns a directory holding this toolchain's standard library,
// unpacking the embedded copy into cacheDir on first use. The directory
// is named by a hash of the contents, so a new toolchain never reads an
// old library and two toolchains can share a cache.
//
// It may be called by several goroutines and by several processes at
// once: within a process the first call for a cache directory does the
// work and the others wait for its answer, and each process unpacks
// into a directory of its own before the rename.
func StdRoot(cacheDir string) (string, error) {
	rootsMu.Lock()
	defer rootsMu.Unlock()
	if root, ok := roots[cacheDir]; ok {
		return root, nil
	}
	root, err := unpackStd(cacheDir)
	if err == nil {
		roots[cacheDir] = root
	}
	return root, err
}

var (
	rootsMu sync.Mutex
	roots   = map[string]string{}
)

// StdUnpacked is where StdRoot unpacks the embedded library in
// cacheDir, and whether it is there, without unpacking it: `deox cache
// why`, which writes nothing into the cache, reads a build's keys only
// where a build has run (#2506).
func StdUnpacked(cacheDir string) (string, bool) {
	root, _, _ := stdPlace(cacheDir)
	st, err := os.Stat(filepath.Join(root, "prelude"))
	return root, err == nil && st.IsDir()
}

// stdPlace is the embedded library's directory in cacheDir, named by
// its contents, with its files and that name.
func stdPlace(cacheDir string) (root string, paths []string, key string) {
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
	key = hex.EncodeToString(h.Sum(nil))[:16]
	return filepath.Join(cacheDir, "std", key), paths, key
}

func unpackStd(cacheDir string) (string, error) {
	root, paths, key := stdPlace(cacheDir)
	if st, err := os.Stat(filepath.Join(root, "prelude")); err == nil && st.IsDir() {
		return root, nil
	}
	// Unpack beside the final name and rename into place, so a concurrent
	// build never sees a half-written tree.
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(root), key+".*")
	if err != nil {
		return "", err
	}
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
	// MkdirTemp's directory is the user's alone; the library is as
	// readable as any directory of the cache.
	if err := os.Chmod(tmp, 0o755); err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	if err := os.Rename(tmp, root); err != nil {
		if st, err2 := os.Stat(filepath.Join(root, "prelude")); err2 == nil && st.IsDir() {
			os.RemoveAll(tmp) // another process won the race
			return root, nil
		}
		os.RemoveAll(tmp)
		return "", err
	}
	return root, nil
}
