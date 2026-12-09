package checker

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
)

// What a directory's files are, read without checking them: which a
// build for a target takes, and whether the directory is one package or
// a set of programs (#1511).

// FileBuiltFor reports whether a build for t takes the file at path,
// whose text is src: its name's system and architecture, and its
// file-level @build conditions. A test file counts as its build would
// take it. A condition that does not evaluate keeps the file, as a
// build does, which reports it.
func FileBuiltFor(t target.Target, path string, src []byte) bool {
	name := filepath.Base(path)
	if strings.HasSuffix(name, "_test.dx") {
		if !TestFileSelectedFor(t, name) {
			return false
		}
	} else if !FileSelectedFor(t, name) {
		return false
	}
	f, err := parser.ParseFile(path, src)
	if err != nil || f == nil {
		return true
	}
	for _, a := range f.Attrs {
		if a.Name != "build" || len(a.Args) != 1 {
			continue
		}
		if ok, e := EvalBuild(t, nil, a.Args[0]); e == nil && !ok {
			return false
		}
	}
	return true
}

// ProgramFiles reports the files of dir that are programs of their own,
// when dir is a directory of programs, as examples/ is: two files or
// more each with its own main (a fn main, or a script's statements),
// built for every target. Such files are checked and fixed one by one:
// as one package their declarations would collide. A package may have a
// main for each system, main_linux.dx and main_windows.dx, or under
// @build conditions: those are one program, and are not counted. A
// directory that is one package gives nil.
func ProgramFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var mains []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".dx") || strings.HasSuffix(name, "_test.dx") {
			continue
		}
		p := filepath.Join(dir, name)
		src, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		f, err := parser.ParseFile(p, src)
		if err != nil || f == nil {
			continue
		}
		if hasMain(f) && !forSomeTargets(name, f) {
			mains = append(mains, p)
		}
	}
	if len(mains) < 2 {
		return nil
	}
	sort.Strings(mains)
	return mains
}

// forSomeTargets says whether the file is built for some targets only:
// a system or an architecture in its name, or an @build condition.
func forSomeTargets(name string, f *ast.File) bool {
	parts := strings.Split(strings.TrimSuffix(name, ".dx"), "_")
	if last := parts[len(parts)-1]; len(parts) > 1 && (target.KnownOS(last) || target.KnownArch(last)) {
		return true
	}
	for _, a := range f.Attrs {
		if a.Name == "build" {
			return true
		}
	}
	return false
}

// hasMain says whether f is a program's main file.
func hasMain(f *ast.File) bool {
	if len(f.Stmts) > 0 {
		return true
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name == "main" && fd.Receiver == nil && fd.Owner == nil {
			return true
		}
	}
	return false
}
