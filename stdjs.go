package deox

import (
	"embed"
	"io/fs"
	"strings"
)

// The standard library's JavaScript, the `_wasi.js` files beside its
// packages, embedded on their own so that a program that needs only
// them (cmd/deox-play) does not carry the whole library.
//
//go:embed std/*/*_wasi.js
var stdJS embed.FS

// StdJS returns the standard library's JavaScript files by the path a
// page build writes each under js/, its path under std
// (`dom/dom_wasi.js`): what a web build of this toolchain copies for
// the standard library's extern "js" functions.
func StdJS() map[string][]byte {
	files := map[string][]byte{}
	fs.WalkDir(stdJS, "std", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if data, err := stdJS.ReadFile(p); err == nil {
			files[strings.TrimPrefix(p, "std/")] = data
		}
		return nil
	})
	return files
}
