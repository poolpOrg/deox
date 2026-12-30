package lsp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/parser"
	platform "github.com/poolpOrg/deox/internal/target"
)

// TestRepositorySources indexes real programs and library packages and
// resolves every name in them. Each must check cleanly under the
// server's own view of it, nearly every name must resolve, and every
// definition must be a place in a file where that very name is written.
// A file a build for this host does not take, by its name's system or
// architecture or by its @build conditions (checker.FileBuiltFor), is
// not part of its package here, and is passed over: std/ffi's long32.dx
// and size32.dx are built for 32-bit targets alone (#2294).
func TestRepositorySources(t *testing.T) {
	std := stdRoot(t)
	root := filepath.Dir(std)
	var paths []string
	for _, pattern := range []string{"examples/*.dx", "std/*/*.dx", "internal/checker/testdata/ok/*.dx", "internal/checker/testdata/modules/app/greet/*.dx", "internal/checker/testdata/modules/lib/util/*.dx"} {
		m, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil || len(m) == 0 {
			t.Fatalf("no files match %s", pattern)
		}
		paths = append(paths, m...)
	}
	names, resolved := 0, 0
	for _, path := range paths {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !checker.FileBuiltFor(platform.Host(), path, src) {
			continue // a file for another platform is not part of the package here
		}
		srv := New(Options{StdRoot: std})
		doc := &document{uri: uriOf(path), path: path, text: src}
		srv.docs[path] = doc
		sn := srv.snapshot(srv.viewOf(doc))
		rel, _ := filepath.Rel(root, path)
		if runtime.GOOS == "darwin" && filepath.Base(path) == "layout.dx" {
			continue // its @section names are ELF's, refused for darwin
		}
		if len(sn.errs) > 0 {
			t.Errorf("%s does not check as the server sees it: %v", rel, sn.errs[0])
			continue
		}
		fi := sn.index(path)
		if len(fi.occs) == 0 {
			if f, err := parser.ParseFile(path, src); err == nil && len(f.Decls) == 0 && len(f.Stmts) == 0 {
				continue // only the package's doc comment (std/dom/dom.dx)
			}
			t.Errorf("%s: no names indexed", rel)
			continue
		}
		missing := map[string]int{}
		for i := range fi.occs {
			occ := &fi.occs[i]
			name := string(fi.text.src[occ.lo:occ.hi])
			if name[0] >= '0' && name[0] <= '9' {
				continue // a literal: hover only
			}
			names++
			tg := occ.resolve()
			if tg == nil {
				missing[name]++
				if os.Getenv("LSP_MISSING") != "" {
					t.Logf("MISSING %s %s:%v", name, rel, fi.text.position(occ.lo))
				}
				continue
			}
			resolved++
			if tg.file == "" {
				continue
			}
			dt := sn.text(tg.file)
			if dt == nil {
				t.Errorf("%s: %s is defined in %s, which cannot be read", rel, name, tg.file)
				continue
			}
			lo := dt.offsetOf(tg.pos)
			if !strings.HasPrefix(string(dt.src[lo:]), tg.name) || lo+len(tg.name) < len(dt.src) && isIdentByte(dt.src[lo+len(tg.name)]) || lo > 0 && isIdentByte(dt.src[lo-1]) {
				t.Errorf("%s: the definition of %s is given as %s:%s, where the source has %.20q", rel, name, tg.file, tg.pos, dt.src[lo:])
			}
		}
		if len(missing)*20 > len(fi.occs) {
			t.Errorf("%s: %d of %d names do not resolve: %v", rel, len(missing), len(fi.occs), missing)
		}
	}
	t.Logf("%d files, %d names, %d resolved", len(paths), names, resolved)
	if resolved*100 < names*97 {
		t.Errorf("only %d of %d names resolve", resolved, names)
	}
}
