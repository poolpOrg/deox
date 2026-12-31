package checker

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/bind"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

// A C header imported as a package, `import "zlib.h"` (SPEC §9): clang
// reads it when the program is checked, internal/bind writes what it
// declares as deox, every name pub, and that is checked as the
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
	text, in, err := boundHeader(header, dir, clang, flags)
	if err != nil {
		return nil, err
	}
	c.info.Headers = append(c.info.Headers, in)
	name := header + " (as deox)"
	f, err := parser.ParseFile(name, text)
	if err != nil {
		return nil, fmt.Errorf("what %s declares does not read as deox: %v", path, err)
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
// runs: a language server checks on every edit, and a REPL on every
// input, and clang reads a header in tens of milliseconds. An entry is
// kept by the header, the directory bound with it, the compiler, its
// flags and the compiler's include variables, and holds the files clang
// read for it, the header and every one it includes (bind's Deps), with
// what they were (target.InputState): it is taken while they are the
// same, and bound again when one of them was written, an edit that keeps
// its size and time included, or a header came to be ahead of one along
// the flags' directories (#2426). Before, the key held the header's own
// size and time, and an edit of a header it includes was not seen until
// the process started again.
var bound sync.Map

// boundEntry is a header's binding and what it was bound from.
type boundEntry struct {
	text []byte
	in   HeaderInputs
}

// HeaderInputs are the files a header's binding was read from, the
// directories a header among them could be found ahead of it in, and
// what the files were then (target.InputState).
type HeaderInputs struct {
	Files, Dirs []string
	State       string
}

// Current says whether the files are still what they were.
func (h HeaderInputs) Current() bool {
	return target.InputState(h.Files, h.Dirs) == h.State
}

// HeadersCurrent says whether every header the check bound would bind
// the same now: a process that keeps the check's answer, as the language
// server keeps a snapshot, checks again when one was edited on disk
// (#2426).
func (info *Info) HeadersCurrent() bool {
	for _, h := range info.Headers {
		if !h.Current() {
			return false
		}
	}
	return true
}

func boundHeader(header, dir, clang string, flags []string) ([]byte, HeaderInputs, error) {
	var env strings.Builder
	for _, v := range target.IncludeEnv {
		env.WriteString(v + "=" + os.Getenv(v) + "\x00")
	}
	key := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", header, dir, clang, strings.Join(flags, "\x00"), env.String())
	if e, ok := bound.Load(key); ok {
		if e := e.(*boundEntry); e.in.Current() {
			return e.text, e.in, nil
		}
	}
	var src bytes.Buffer
	var files []string
	start := time.Now()
	if err := bind.Bind(bind.Options{Header: header, Dir: dir, Clang: clang, Flags: flags, Export: true, Deps: &files}, &src); err != nil {
		return nil, HeaderInputs{}, err
	}
	dirs := target.HeaderSearchDirs(flags)
	e := &boundEntry{text: src.Bytes(), in: HeaderInputs{Files: files, Dirs: dirs, State: target.InputState(files, dirs)}}
	if target.ChangedSince(files, start) {
		// Written while, or just before, clang read it: the state may
		// be of the edit and the text of the file before it. Not kept,
		// and its State made one no set of files has, an empty one
		// included, so that a holder of this check (the language
		// server) checks again (DepCache's rule; rename's review).
		e.in.State = "\x00unkept"
		return e.text, e.in, nil
	}
	bound.Store(key, e)
	return e.text, e.in, nil
}
