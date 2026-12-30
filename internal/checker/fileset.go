package checker

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/token"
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
// more each with its own main (a fn main, or a script's statements)
// and built for every target. Such files are checked and fixed one by
// one: as one package their declarations would collide. A package may
// have a main for each system, main_linux.dx and main_windows.dx, or
// under @build conditions: those are one program, so a main with a
// condition does not count towards the two, and a directory with fewer
// is one package and gives nil. In a directory of programs, though, a
// main with a condition is a program too, and is among those returned:
// each file is checked alone there, so a program split by system is
// each of its files on the targets they are for, and a lone one, a
// program for some targets only, is read on those (#2366; before, every
// conditioned main was left out, and so checked on no target at all).
func ProgramFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var mains []string
	plain := 0 // the mains with no condition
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
		if !hasMain(f) {
			continue
		}
		mains = append(mains, p)
		if !forSomeTargets(name, f) {
			plain++
		}
	}
	if plain < 2 {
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
	_, ok := mainAt(f)
	return ok
}

// mainAt is where the file declares its main, if it does: its fn main,
// or its first statement, a script's statements being its main.
func mainAt(f *ast.File) (token.Pos, bool) {
	if len(f.Stmts) > 0 {
		return f.Stmts[0].Pos(), true
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name == "main" && fd.Receiver == nil && fd.Owner == nil {
			return fd.Pos(), true
		}
	}
	return token.Pos{}, false
}

// mainDecl is a file's main: the file, and where in it.
type mainDecl struct {
	file string
	pos  token.Pos
}

// mainsOf lists the mains of a package's files that every target
// builds, in the files' order, as ProgramFiles counts them: two or more
// say the files are programs of their own. A main for some targets
// only, in main_linux.dx or under @build, is not counted: beside
// another it is the package's main declared twice.
func mainsOf(files []*ast.File) []mainDecl {
	var out []mainDecl
	for _, f := range files {
		if forSomeTargets(filepath.Base(f.Name), f) {
			continue
		}
		if pos, ok := mainAt(f); ok {
			out = append(out, mainDecl{f.Name, pos})
		}
	}
	return out
}
