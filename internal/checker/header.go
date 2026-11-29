package checker

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/bind"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

// A C header imported as a package, `import "zlib.h"` (SPEC §9): clang
// reads it when the program is checked, internal/bind writes what it
// declares as deoxlang, every name pub, and that is checked as the
// package. It is named after the header, zlib, or by the import's alias.
// A call into it is a call of C, in unsafe like any (SPEC §9); the
// library is linked with link "z", as for a binding written by hand.

// isHeader reports whether an import path names a C header.
func isHeader(path string) bool { return strings.HasSuffix(path, ".h") }

// headerName is the package name of a header: its file name without
// .h, the characters a name cannot hold made underscores.
func headerName(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), ".h")
	var b strings.Builder
	for i, r := range base {
		switch {
		case r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// loadHeader binds the header an import names and checks it as a
// package: looked for beside the importing package first, then where
// the C compiler finds #include <path>.
func (c *Checker) loadHeader(path, importer string) (*pkg, error) {
	clang := os.Getenv("DEOX_CLANG")
	if clang == "" {
		clang = "clang"
	}
	var near string
	var flags []string
	if ip := c.pkgs[importer]; ip != nil {
		near = ip.Dir
		if near != "" {
			flags = append(flags, "-I", near)
		}
		// Where the header is, for a library that keeps it in a
		// directory of its own, is what pkg-config says of the
		// packages the importer links (checkLink reports the error).
		flags = append(flags, pkgConfigCFlags(ip.files)...)
	}
	header := ""
	if near != "" {
		if _, err := os.Stat(filepath.Join(near, filepath.FromSlash(path))); err == nil {
			header = filepath.Join(near, filepath.FromSlash(path))
		}
	}
	if header == "" {
		found, err := systemHeader(clang, path, flags)
		if err != nil {
			return nil, err
		}
		header = found
	}
	// A header in a directory, SDL3/SDL.h, binds the directory with it:
	// an umbrella header declares little itself.
	dir := ""
	if strings.Contains(path, "/") {
		dir = filepath.Dir(header)
	}
	text, err := boundHeader(header, dir, clang, flags)
	if err != nil {
		return nil, err
	}
	name := header + " (as deoxlang)"
	f, err := parser.ParseFile(name, text)
	if err != nil {
		return nil, fmt.Errorf("what %s declares does not read as deoxlang: %v", path, err)
	}
	p := &pkg{Package: &types.Package{Path: path, Name: headerName(path), Dir: filepath.Dir(header)}, loading: true}
	p.Scope = types.NewScope(c.universe)
	c.pkgs[path] = p
	p.files = []*ast.File{f}
	saved := c.file
	c.checkPackage(p)
	c.file = saved
	p.loading = false
	return p, nil
}

// systemHeader asks the C compiler where #include <path> leads: the
// first file it reports including, with -H.
func systemHeader(clang, path string, flags []string) (string, error) {
	cmd := exec.Command(clang, append(append([]string{"-x", "c"}, flags...), "-E", "-H", "-o", os.DevNull, "-")...)
	cmd.Stdin = strings.NewReader("#include <" + path + ">\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if _, lookErr := exec.LookPath(clang); lookErr != nil {
			msg = fmt.Sprintf("%s, which reads C headers, is not installed (set $DEOX_CLANG to another)", clang)
		}
		return "", fmt.Errorf("no header %s, beside the package or where %s looks: %s", path, clang, msg)
	}
	if found := includedHeader(stderr.String(), path); found != "" {
		return found, nil
	}
	return "", fmt.Errorf("%s includes %s and does not say from where", clang, path)
}

// includedHeader is the file clang's -H output says #include <path>
// led to: the first at depth one that is the path, since Xcode's clang
// reports the SDK's SDKSettings.json before it.
func includedHeader(out, path string) string {
	for _, line := range strings.Split(out, "\n") {
		if found, ok := strings.CutPrefix(line, ". "); ok {
			found = strings.TrimSpace(found)
			if slash := filepath.ToSlash(found); slash == path || strings.HasSuffix(slash, "/"+path) {
				return found
			}
		}
	}
	return ""
}

// pkgConfigCFlags are the compiler flags of the pkg-config packages
// that files link.
func pkgConfigCFlags(files []*ast.File) []string {
	var out []string
	for _, f := range files {
		for _, d := range f.Decls {
			if l, ok := d.(*ast.LinkDecl); ok {
				if prefix, name := target.SplitLink(l.Lib); prefix == "pkg-config" {
					if cflags, _, err := target.PkgConfig(name); err == nil {
						out = append(out, cflags...)
					}
				}
			}
		}
	}
	return out
}

// bound keeps what a header was bound to, for as long as the process
// runs: a language server checks on every edit, and clang reads a header
// in tens of milliseconds. The key holds the header's size and time, so
// a header that changes is bound again.
var bound sync.Map

func boundHeader(header, dir, clang string, flags []string) ([]byte, error) {
	st, err := os.Stat(header)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s\x00%s", header, dir, st.Size(), st.ModTime().UnixNano(), clang, strings.Join(flags, "\x00"))
	if text, ok := bound.Load(key); ok {
		return text.([]byte), nil
	}
	var src bytes.Buffer
	if err := bind.Bind(bind.Options{Header: header, Dir: dir, Clang: clang, Flags: flags, Export: true}, &src); err != nil {
		return nil, err
	}
	bound.Store(key, src.Bytes())
	return src.Bytes(), nil
}
